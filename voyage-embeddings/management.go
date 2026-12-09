package main

import (
	"embed"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

const (
	resourcePath   = "/v0/resource/plugins/" + pluginID
	managementPath = "/v0/management/plugins/" + pluginID
)

//go:embed web/settings.html web/settings.js web/settings.css
var settingsAssets embed.FS

type managementRequest struct {
	Method         string
	Path           string
	Body           []byte
	HostCallbackID string `json:"host_callback_id"`
}

type managementResponse struct {
	StatusCode int
	Headers    http.Header
	Body       []byte
}

func managementRegistration() envelope {
	return success(map[string]any{
		"resources": []map[string]string{
			{"Path": "/settings.html", "Menu": "Voyage Embeddings", "Description": "Configure Voyage API credentials and embedding models."},
			{"Path": "/settings.css"},
			{"Path": "/settings.js"},
		},
		"routes": []map[string]string{
			{"Method": http.MethodGet, "Path": managementPath + "/settings-status"},
			{"Method": http.MethodPost, "Path": managementPath + "/test-connection"},
		},
	})
}

func (p *voyagePlugin) handleManagement(raw []byte, send sendHTTP) envelope {
	var request managementRequest
	if json.Unmarshal(raw, &request) != nil {
		return managementJSON(http.StatusBadRequest, map[string]string{"error": "Invalid management request"})
	}
	switch request.Path {
	case resourcePath + "/settings.html":
		return settingsAsset("settings.html", "text/html; charset=utf-8")
	case resourcePath + "/settings.css":
		return settingsAsset("settings.css", "text/css; charset=utf-8")
	case resourcePath + "/settings.js":
		return settingsAsset("settings.js", "text/javascript; charset=utf-8")
	case managementPath + "/settings-status":
		if request.Method == http.MethodGet {
			config := p.settings()
			return managementJSON(http.StatusOK, map[string]any{
				"base_url": config.baseURL(), "models": config.Models, "fallback_model": envOr("VOYAGE_MODEL", defaultModel),
				"api_key_configured": config.apiKey() != "", "connection_disabled": config.Disabled,
			})
		}
	case managementPath + "/test-connection":
		if request.Method == http.MethodPost {
			return p.testConnection(request, send)
		}
	}
	return managementJSON(http.StatusNotFound, map[string]string{"error": "Voyage route not found"})
}

func (p *voyagePlugin) testConnection(request managementRequest, send sendHTTP) envelope {
	var input struct {
		APIKey  string `json:"api_key"`
		BaseURL string `json:"base_url"`
		Model   string `json:"model"`
	}
	if len(request.Body) > 16*1024 || json.Unmarshal(request.Body, &input) != nil {
		return managementJSON(http.StatusBadRequest, map[string]string{"error": "Invalid connection test request"})
	}
	config := p.settings()
	input.APIKey = strings.TrimSpace(input.APIKey)
	if input.BaseURL != "" {
		baseURL, err := normalizeBaseURL(input.BaseURL)
		if err != nil {
			return managementJSON(http.StatusBadRequest, map[string]string{"error": err.Error()})
		}
		if baseURL != config.baseURL() && input.APIKey == "" {
			return managementJSON(http.StatusBadRequest, map[string]string{"error": "Enter the API key for the new Base URL"})
		}
		config.BaseURL = baseURL
	}
	if input.APIKey != "" {
		config.APIKey = input.APIKey
	}
	model := strings.TrimSpace(input.Model)
	if model == "" || model == modelID {
		model = config.defaultModel()
	}
	vector, _, problem := config.embed(request.HostCallbackID, model, "Voyage connection test", "", send)
	if problem != nil {
		return managementJSON(problem.HTTPStatus, map[string]string{"error": problem.Message})
	}
	var values []float64
	if err := json.Unmarshal(vector, &values); err != nil {
		return managementJSON(http.StatusBadGateway, map[string]string{"error": "Invalid embedding response"})
	}
	return managementJSON(http.StatusOK, map[string]any{"model": model, "dimensions": len(values)})
}

func settingsAsset(name, contentType string) envelope {
	body, err := settingsAssets.ReadFile("web/" + name)
	if err != nil {
		return managementJSON(http.StatusInternalServerError, map[string]string{"error": "Could not load the Voyage settings page"})
	}
	return managementBody(http.StatusOK, contentType, body)
}

func managementJSON(status int, payload any) envelope {
	body, err := json.Marshal(payload)
	if err != nil {
		return failure(http.StatusInternalServerError, "serialization_error", "Could not encode Voyage settings")
	}
	return managementBody(status, "application/json; charset=utf-8", body)
}

func managementBody(status int, contentType string, body []byte) envelope {
	return success(managementResponse{
		StatusCode: status,
		Headers:    http.Header{"Content-Type": {contentType}, "Cache-Control": {"no-store"}},
		Body:       body,
	})
}

func normalizeBaseURL(raw string) (string, error) {
	normalized := strings.TrimRight(strings.TrimSpace(raw), "/")
	parsed, err := url.Parse(normalized)
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Hostname() == "" ||
		parsed.User != nil || parsed.ForceQuery || parsed.RawQuery != "" || strings.Contains(normalized, "#") ||
		strings.HasSuffix(parsed.Path, "/embeddings") {
		return "", errors.New("Base URL must be an HTTP(S) API root, such as https://api.voyageai.com/v1")
	}
	return normalized, nil
}
