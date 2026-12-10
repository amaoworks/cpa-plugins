package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"gopkg.in/yaml.v3"
)

const (
	pluginID     = "voyage-embeddings"
	modelID      = "voyage-embed"
	defaultModel = "voyage-4"
	defaultURL   = "https://api.voyageai.com/v1"
)

var version = "0.1.4"

type voyagePlugin struct {
	config atomic.Pointer[voyageConfig]
}

type voyageConfig struct {
	APIKey   string   `yaml:"api-key"`
	BaseURL  string   `yaml:"base-url"`
	Models   []string `yaml:"models"`
	Disabled bool     `yaml:"connection-disabled"`
}

func (p *voyagePlugin) settings() voyageConfig {
	if config := p.config.Load(); config != nil {
		return *config
	}
	return voyageConfig{}
}

type envelope struct {
	OK     bool      `json:"ok"`
	Result any       `json:"result,omitempty"`
	Error  *rpcError `json:"error,omitempty"`
}

type rpcError struct {
	Code              string `json:"code"`
	Message           string `json:"message"`
	HTTPStatus        int    `json:"http_status"`
	RetryAfterSeconds int    `json:"retry_after_seconds,omitempty"`
}

type executorRequest struct {
	Model           string
	SourceFormat    string
	Format          string
	Payload         []byte
	OriginalRequest []byte
	HostCallbackID  string `json:"host_callback_id"`
}

type executorResponse struct {
	Payload []byte
	Headers http.Header
}

type streamChunk struct {
	Payload []byte
}

type streamResponse struct {
	Headers http.Header   `json:"headers"`
	Chunks  []streamChunk `json:"chunks"`
}

type httpRequest struct {
	HostCallbackID string      `json:"host_callback_id"`
	Method         string      `json:"method"`
	URL            string      `json:"url"`
	Headers        http.Header `json:"headers"`
	Body           []byte      `json:"body"`
}

type httpResponse struct {
	StatusCode int
	Headers    http.Header
	Body       []byte
}

type sendHTTP func(httpRequest) (httpResponse, error)

func (p *voyagePlugin) dispatch(method string, raw []byte, send sendHTTP) envelope {
	switch method {
	case "plugin.register", "plugin.reconfigure":
		if err := p.configure(raw); err != nil {
			return envelope{Error: err}
		}
		return success(map[string]any{
			"schema_version": 1,
			"metadata": map[string]string{
				"Name": "Voyage Embeddings", "Version": version, "Author": "amaoworks",
				"GitHubRepository": "https://github.com/amaoworks/cpa-plugins",
			},
			"capabilities": map[string]any{
				"model_registrar":         true,
				"model_router":            true,
				"executor":                true,
				"executor_model_scope":    "static",
				"executor_input_formats":  []string{"responses", "chat-completions"},
				"executor_output_formats": []string{"responses", "chat-completions"},
				"management_api":          true,
			},
		})
	case "model.register":
		config := p.settings()
		models := make([]map[string]any, 0, 1+len(config.Models))
		if !config.Disabled {
			for _, id := range append([]string{modelID}, config.Models...) {
				models = append(models, map[string]any{
					"ID": id, "Object": "model", "OwnedBy": pluginID,
					"DisplayName": id, "UserDefined": true,
					"SupportedInputModalities": []string{"text"},
				})
			}
			models[0]["DisplayName"] = "Voyage Embeddings"
		}
		return success(map[string]any{
			"Provider": pluginID,
			"Models":   models,
		})
	case "model.route":
		var req struct {
			RequestedModel string
			SourceFormat   string
			Alt            string
		}
		if json.Unmarshal(raw, &req) == nil && req.Alt == "" && p.settings().canServe(req.RequestedModel) &&
			(responsesFormat(req.SourceFormat) || chatFormat(req.SourceFormat)) {
			return success(map[string]any{"Handled": true, "TargetKind": "self"})
		}
		return success(map[string]bool{"Handled": false})
	case "executor.identifier":
		return success(map[string]string{"identifier": pluginID})
	case "executor.execute", "executor.execute_stream":
		return p.execute(raw, method == "executor.execute_stream", send)
	case "management.register":
		return managementRegistration()
	case "management.handle":
		return p.handleManagement(raw, send)
	default:
		return failure(http.StatusNotImplemented, "unsupported_method", "Unsupported plugin method")
	}
}

func (p *voyagePlugin) configure(raw []byte) *rpcError {
	var request struct {
		ConfigYAML []byte `json:"config_yaml"`
	}
	var config voyageConfig
	if json.Unmarshal(raw, &request) != nil || yaml.Unmarshal(request.ConfigYAML, &config) != nil {
		return newError(http.StatusBadRequest, "invalid_config", "Invalid Voyage plugin configuration")
	}
	config.APIKey = strings.TrimSpace(config.APIKey)
	if baseURL := strings.TrimSpace(config.BaseURL); baseURL != "" {
		var err error
		config.BaseURL, err = normalizeBaseURL(baseURL)
		if err != nil {
			return newError(http.StatusBadRequest, "invalid_config", err.Error())
		}
	}
	var models []string
	seen := map[string]bool{"": true, modelID: true}
	for _, model := range config.Models {
		model = strings.TrimSpace(model)
		if !seen[model] {
			seen[model] = true
			models = append(models, model)
		}
	}
	config.Models = models
	p.config.Store(&config)
	return nil
}

func (config voyageConfig) canServe(model string) bool {
	return !config.Disabled && (model == modelID || slices.Contains(config.Models, model))
}

func (p *voyagePlugin) execute(raw []byte, stream bool, send sendHTTP) envelope {
	var req executorRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return failure(http.StatusBadRequest, "invalid_request", "Invalid executor request")
	}
	isChat := chatFormat(req.SourceFormat) && chatFormat(req.Format)
	isResponses := responsesFormat(req.SourceFormat) && responsesFormat(req.Format) && !hasChatMessages(req.OriginalRequest)
	if !isChat && !isResponses {
		return failure(http.StatusBadRequest, "unsupported_format", "Use /v1/responses or /v1/chat/completions for Voyage embeddings")
	}
	config := p.settings()
	if !config.canServe(req.Model) {
		return failure(http.StatusNotFound, "model_not_found", "The requested Voyage model is not configured")
	}
	input := embeddingInput
	var chat chatRequest
	if isChat {
		input = chat.readEmbeddingInput
	}
	text, inputType, err := input(req.Payload)
	if err != nil {
		return failure(http.StatusBadRequest, "invalid_input", err.Error())
	}
	vector, tokens, embedErr := config.embed(req.HostCallbackID, req.Model, text, inputType, send)
	if embedErr != nil {
		return envelope{Error: embedErr}
	}
	content := fmt.Sprintf(`{"embedding":%s}`, vector)
	if isChat {
		result := newChatCompletion(req.Model, content, tokens)
		if stream {
			return executorStream(result.stream(chat.StreamOptions.IncludeUsage))
		}
		return executorJSON(result)
	}
	result := newResponse(req.Model, content, tokens)
	if stream {
		return executorStream(result.stream())
	}
	return executorJSON(result)
}

func executorJSON(result any) envelope {
	payload, err := json.Marshal(result)
	if err != nil {
		return failure(http.StatusInternalServerError, "serialization_error", "Could not encode the embedding response")
	}
	return success(executorResponse{Payload: payload, Headers: http.Header{"Content-Type": {"application/json"}}})
}

func executorStream(result streamResponse, err error) envelope {
	if err != nil {
		return failure(http.StatusInternalServerError, "serialization_error", "Could not encode the embedding response")
	}
	return success(result)
}

func responsesFormat(format string) bool {
	return format == "openai-response" || format == "responses"
}

func chatFormat(format string) bool {
	return format == "openai" || format == "chat-completions"
}

func hasChatMessages(raw []byte) bool {
	var body struct{ Messages json.RawMessage }
	return json.Unmarshal(raw, &body) == nil && len(body.Messages) > 0
}

func (config voyageConfig) embed(callbackID, model, text, inputType string, send sendHTTP) (json.RawMessage, int64, *rpcError) {
	key := config.apiKey()
	if key == "" {
		return nil, 0, newError(http.StatusServiceUnavailable, "voyage_unconfigured", "Set the API key on the Voyage Embeddings plugin page or use VOYAGE_API_KEY")
	}
	if model == modelID {
		model = config.defaultModel()
	}
	body, _ := json.Marshal(struct {
		Model      string `json:"model"`
		Input      string `json:"input"`
		InputType  string `json:"input_type,omitempty"`
		Truncation bool   `json:"truncation"`
	}{
		Model: model, Input: text, InputType: inputType,
		Truncation: false,
	})
	upstream, err := send(httpRequest{
		HostCallbackID: callbackID, Method: http.MethodPost,
		URL:     config.baseURL() + "/embeddings",
		Headers: http.Header{"Authorization": {"Bearer " + key}, "Content-Type": {"application/json"}},
		Body:    body,
	})
	if err != nil {
		return nil, 0, newError(http.StatusBadGateway, "voyage_unreachable", "Could not reach the Voyage embeddings endpoint")
	}
	if upstream.StatusCode != http.StatusOK {
		status := upstream.StatusCode
		if status < 400 || status > 599 {
			status = http.StatusBadGateway
		}
		apiErr := newError(status, "voyage_error", fmt.Sprintf("Voyage embeddings returned HTTP %d", upstream.StatusCode))
		if seconds, err := strconv.Atoi(upstream.Headers.Get("Retry-After")); err == nil && seconds > 0 {
			apiErr.RetryAfterSeconds = seconds
		}
		return nil, 0, apiErr
	}
	var output struct {
		Data []struct {
			Embedding json.RawMessage `json:"embedding"`
		} `json:"data"`
		Usage struct {
			TotalTokens int64 `json:"total_tokens"`
		} `json:"usage"`
	}
	var values []*float64
	if json.Unmarshal(upstream.Body, &output) != nil || len(output.Data) != 1 ||
		json.Unmarshal(output.Data[0].Embedding, &values) != nil || len(values) == 0 || output.Usage.TotalTokens < 0 {
		return nil, 0, newError(http.StatusBadGateway, "invalid_voyage_response", "Voyage returned an invalid embedding payload")
	}
	for _, value := range values {
		if value == nil {
			return nil, 0, newError(http.StatusBadGateway, "invalid_voyage_response", "Voyage returned a non-numeric vector entry")
		}
	}
	return output.Data[0].Embedding, output.Usage.TotalTokens, nil
}

func envOr(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func (config voyageConfig) apiKey() string {
	if config.APIKey != "" {
		return config.APIKey
	}
	return strings.TrimSpace(os.Getenv("VOYAGE_API_KEY"))
}

func (config voyageConfig) defaultModel() string {
	if len(config.Models) > 0 {
		return config.Models[0]
	}
	return envOr("VOYAGE_MODEL", defaultModel)
}

func (config voyageConfig) baseURL() string {
	if config.BaseURL != "" {
		return config.BaseURL
	}
	return strings.TrimRight(envOr("VOYAGE_BASE_URL", defaultURL), "/")
}

func success(result any) envelope { return envelope{OK: true, Result: result} }

func failure(status int, code, message string) envelope {
	return envelope{Error: newError(status, code, message)}
}

func newError(status int, code, message string) *rpcError {
	return &rpcError{Code: code, Message: message, HTTPStatus: status}
}
