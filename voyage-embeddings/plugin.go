package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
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

var version = "0.1.1"

type voyagePlugin struct {
	apiKey atomic.Pointer[string]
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
			"metadata": map[string]any{
				"Name": "Voyage Embeddings", "Version": version, "Author": "amaoworks",
				"GitHubRepository": "https://github.com/amaoworks/cpa-plugins",
				"ConfigFields": []map[string]string{{
					"Name": "api-key", "Type": "string", "Description": "Voyage AI API key",
				}},
			},
			"capabilities": map[string]any{
				"model_registrar":         true,
				"model_router":            true,
				"executor":                true,
				"executor_model_scope":    "static",
				"executor_input_formats":  []string{"responses"},
				"executor_output_formats": []string{"responses"},
			},
		})
	case "model.register":
		return success(map[string]any{
			"Provider": pluginID,
			"Models": []map[string]any{{
				"ID": modelID, "Object": "model", "OwnedBy": pluginID,
				"DisplayName": "Voyage Embeddings", "UserDefined": true,
				"SupportedInputModalities": []string{"text"},
			}},
		})
	case "model.route":
		var req struct {
			RequestedModel string
			SourceFormat   string
			Alt            string
		}
		if json.Unmarshal(raw, &req) == nil && req.RequestedModel == modelID && responsesFormat(req.SourceFormat) && req.Alt == "" {
			return success(map[string]any{"Handled": true, "TargetKind": "self"})
		}
		return success(map[string]bool{"Handled": false})
	case "executor.identifier":
		return success(map[string]string{"identifier": pluginID})
	case "executor.execute", "executor.execute_stream":
		return p.execute(raw, method == "executor.execute_stream", send)
	default:
		return failure(http.StatusNotImplemented, "unsupported_method", "Unsupported plugin method")
	}
}

func (p *voyagePlugin) configure(raw []byte) *rpcError {
	var request struct {
		ConfigYAML []byte `json:"config_yaml"`
	}
	var config struct {
		APIKey string `yaml:"api-key"`
	}
	if json.Unmarshal(raw, &request) != nil || yaml.Unmarshal(request.ConfigYAML, &config) != nil {
		return newError(http.StatusBadRequest, "invalid_config", "Invalid Voyage plugin configuration")
	}
	key := strings.TrimSpace(config.APIKey)
	p.apiKey.Store(&key)
	return nil
}

func (p *voyagePlugin) execute(raw []byte, stream bool, send sendHTTP) envelope {
	var req executorRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return failure(http.StatusBadRequest, "invalid_request", "Invalid executor request")
	}
	if !responsesFormat(req.SourceFormat) || !responsesFormat(req.Format) || hasChatMessages(req.OriginalRequest) {
		return failure(http.StatusBadRequest, "unsupported_format", "Use /v1/responses for voyage-embed")
	}
	if req.Model != modelID {
		return failure(http.StatusNotFound, "model_not_found", "Use the voyage-embed model")
	}
	text, inputType, err := embeddingInput(req.Payload)
	if err != nil {
		return failure(http.StatusBadRequest, "invalid_input", err.Error())
	}
	vector, tokens, embedErr := p.embed(req.HostCallbackID, text, inputType, send)
	if embedErr != nil {
		return envelope{Error: embedErr}
	}
	result := newResponse(req.Model, vector, tokens)
	if stream {
		response, err := result.stream()
		if err == nil {
			return success(response)
		}
	} else {
		payload, err := json.Marshal(result)
		if err == nil {
			return success(executorResponse{Payload: payload, Headers: http.Header{"Content-Type": {"application/json"}}})
		}
	}
	return failure(http.StatusInternalServerError, "serialization_error", "Could not encode the embedding response")
}

func responsesFormat(format string) bool {
	return format == "openai-response" || format == "responses"
}

func hasChatMessages(raw []byte) bool {
	var body struct{ Messages json.RawMessage }
	return json.Unmarshal(raw, &body) == nil && len(body.Messages) > 0
}

func (p *voyagePlugin) embed(callbackID, text, inputType string, send sendHTTP) (json.RawMessage, int64, *rpcError) {
	var key string
	if configured := p.apiKey.Load(); configured != nil {
		key = *configured
	}
	if key == "" {
		key = strings.TrimSpace(os.Getenv("VOYAGE_API_KEY"))
	}
	if key == "" {
		return nil, 0, newError(http.StatusServiceUnavailable, "voyage_unconfigured", "Enter the Voyage AI API key in the Voyage Embeddings plugin settings")
	}
	body, _ := json.Marshal(struct {
		Model      string `json:"model"`
		Input      string `json:"input"`
		InputType  string `json:"input_type,omitempty"`
		Truncation bool   `json:"truncation"`
	}{
		Model: envOr("VOYAGE_MODEL", defaultModel), Input: text, InputType: inputType,
		Truncation: false,
	})
	upstream, err := send(httpRequest{
		HostCallbackID: callbackID, Method: http.MethodPost,
		URL:     strings.TrimRight(envOr("VOYAGE_BASE_URL", defaultURL), "/") + "/embeddings",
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

func success(result any) envelope { return envelope{OK: true, Result: result} }

func failure(status int, code, message string) envelope {
	return envelope{Error: newError(status, code, message)}
}

func newError(status int, code, message string) *rpcError {
	return &rpcError{Code: code, Message: message, HTTPStatus: status}
}
