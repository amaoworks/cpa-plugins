package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestModelRouteClaimsOnlyVoyageResponses(t *testing.T) {
	var plugin voyagePlugin
	for _, test := range []struct {
		request string
		handled bool
	}{
		{`{"RequestedModel":"voyage-embed","SourceFormat":"openai-response"}`, true},
		{`{"RequestedModel":"other","SourceFormat":"openai-response"}`, false},
		{`{"RequestedModel":"voyage-embed","SourceFormat":"openai"}`, false},
		{`{"RequestedModel":"voyage-embed","SourceFormat":"openai-response","Alt":"responses/compact"}`, false},
	} {
		result := plugin.dispatch("model.route", []byte(test.request), nil)
		encoded, err := json.Marshal(result.Result)
		if err != nil {
			t.Fatal(err)
		}
		var route struct {
			Handled    bool
			TargetKind string
		}
		if err := json.Unmarshal(encoded, &route); err != nil {
			t.Fatal(err)
		}
		if !result.OK || route.Handled != test.handled || (route.Handled && route.TargetKind != "self") {
			t.Errorf("route for %s = %+v", test.request, route)
		}
	}
}

func TestConfiguredAPIKeyReload(t *testing.T) {
	t.Setenv("VOYAGE_API_KEY", "env-key")
	var plugin voyagePlugin
	for _, test := range []struct {
		method string
		config string
		valid  bool
		key    string
	}{
		{"plugin.register", "api-key: ' panel-key '", true, "panel-key"},
		{"plugin.reconfigure", "api-key: 'rotated:# key'", true, "rotated:# key"},
		{"plugin.reconfigure", "api-key: [secret-invalid]", false, "rotated:# key"},
		{"plugin.reconfigure", "enabled: true", true, "env-key"},
	} {
		raw, err := json.Marshal(map[string][]byte{"config_yaml": []byte(test.config)})
		if err != nil {
			t.Fatal(err)
		}
		result := plugin.dispatch(test.method, raw, nil)
		if result.OK != test.valid || (!result.OK && (result.Error == nil || strings.Contains(result.Error.Message, "secret-invalid"))) {
			t.Fatalf("unexpected %s result: %+v", test.method, result)
		}
		_, _, upstreamErr := plugin.settings().embed("callback", modelID, "hello", "", func(req httpRequest) (httpResponse, error) {
			if req.Headers.Get("Authorization") != "Bearer "+test.key {
				t.Fatalf("unexpected key after %s", test.method)
			}
			return httpResponse{StatusCode: 200, Body: []byte(`{"data":[{"embedding":[0.12]}]}`)}, nil
		})
		if upstreamErr != nil {
			t.Fatal(upstreamErr)
		}
	}
}

func TestConfiguredModelsRegisterAndRoute(t *testing.T) {
	t.Setenv("VOYAGE_API_KEY", "test-key")
	var plugin voyagePlugin
	configure := func(config string) {
		t.Helper()
		raw, err := json.Marshal(map[string][]byte{"config_yaml": []byte(config)})
		if err != nil {
			t.Fatal(err)
		}
		if result := plugin.dispatch("plugin.reconfigure", raw, nil); !result.OK {
			t.Fatal(result.Error)
		}
	}
	configure("models: [voyage-code-4, ' voyage-4-lite ', voyage-code-4, voyage-embed]")
	registered := func() []map[string]any {
		result := plugin.dispatch("model.register", nil, nil)
		return result.Result.(map[string]any)["Models"].([]map[string]any)
	}
	if models := registered(); len(models) != 3 || models[0]["ID"] != modelID || models[1]["ID"] != "voyage-code-4" || models[2]["ID"] != "voyage-4-lite" {
		t.Fatalf("unexpected registered models: %+v", models)
	}
	for _, test := range []struct{ requested, upstream string }{
		{modelID, "voyage-code-4"},
		{"voyage-4-lite", "voyage-4-lite"},
	} {
		route, err := json.Marshal(map[string]string{"RequestedModel": test.requested, "SourceFormat": "openai-response"})
		if err != nil {
			t.Fatal(err)
		}
		if result := plugin.dispatch("model.route", route, nil); !result.OK || result.Result.(map[string]any)["Handled"] != true {
			t.Fatalf("route is missing for %s: %+v", test.requested, result)
		}
		_, _, upstreamErr := plugin.settings().embed("callback", test.requested, "hello", "", func(req httpRequest) (httpResponse, error) {
			var body struct{ Model string }
			if err := json.Unmarshal(req.Body, &body); err != nil || body.Model != test.upstream {
				t.Fatalf("upstream model for %s = %q, decode error: %v", test.requested, body.Model, err)
			}
			return httpResponse{StatusCode: 200, Body: []byte(`{"data":[{"embedding":[0.12]}]}`)}, nil
		})
		if upstreamErr != nil {
			t.Fatal(upstreamErr)
		}
	}
	configure("models: [voyage-code-4]\nconnection-disabled: true")
	if len(registered()) != 0 || plugin.settings().canServe(modelID) || plugin.settings().canServe("voyage-code-4") {
		t.Fatal("disabled Voyage connection still serves embeddings")
	}
}

func TestManagementConnectionSettings(t *testing.T) {
	var plugin voyagePlugin
	raw, err := json.Marshal(map[string][]byte{
		"config_yaml": []byte("api-key: fixture-saved-key\nbase-url: https://relay.example/v1/\nmodels: [voyage-4-lite]"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if result := plugin.dispatch("plugin.register", raw, nil); !result.OK {
		t.Fatal(result.Error)
	}
	call := func(method, path, body string, send sendHTTP) managementResponse {
		t.Helper()
		raw, err := json.Marshal(managementRequest{Method: method, Path: path, Body: []byte(body), HostCallbackID: "callback"})
		if err != nil {
			t.Fatal(err)
		}
		result := plugin.dispatch("management.handle", raw, send)
		if !result.OK {
			t.Fatal(result.Error)
		}
		return result.Result.(managementResponse)
	}
	settings := call(http.MethodGet, managementPath+"/settings-status", "", nil)
	if settings.StatusCode != http.StatusOK || strings.Contains(string(settings.Body), "fixture-saved-key") ||
		!strings.Contains(string(settings.Body), `"base_url":"https://relay.example/v1"`) {
		t.Fatalf("unexpected settings: %s", settings.Body)
	}
	rejected := call(http.MethodPost, managementPath+"/test-connection", `{"base_url":"https://other.example/v1"}`, nil)
	if rejected.StatusCode != http.StatusBadRequest {
		t.Fatal("saved API key could be sent to a different base URL")
	}
	blocked := call(http.MethodPost, managementPath+"/test-connection", `{"base_url":"https://relay.example/v1/embeddings"}`, nil)
	if blocked.StatusCode != http.StatusBadRequest {
		t.Fatal("test accepted an embeddings URL instead of a base URL")
	}
	probed := call(http.MethodPost, managementPath+"/test-connection", `{"model":"voyage-4-lite"}`, func(req httpRequest) (httpResponse, error) {
		if req.URL != "https://relay.example/v1/embeddings" || req.Headers.Get("Authorization") != "Bearer fixture-saved-key" ||
			req.HostCallbackID != "callback" || !strings.Contains(string(req.Body), `"model":"voyage-4-lite"`) {
			t.Fatalf("unexpected probe request: %s", req.URL)
		}
		return httpResponse{StatusCode: http.StatusOK, Body: []byte(`{"data":[{"embedding":[0.12,-0.04]}]}`)}, nil
	})
	if probed.StatusCode != http.StatusOK || !strings.Contains(string(probed.Body), `"dimensions":2`) {
		t.Fatalf("unexpected probe response: %s", probed.Body)
	}
}

func TestResponsesExecution(t *testing.T) {
	var plugin voyagePlugin
	t.Setenv("VOYAGE_API_KEY", "test-key")
	t.Setenv("VOYAGE_MODEL", "voyage-test")
	t.Setenv("VOYAGE_BASE_URL", "https://example.org/v1/")
	request := executorRequest{
		Model: modelID, Format: "openai-response", SourceFormat: "openai-response", HostCallbackID: "callback",
		Payload: []byte(`{"metadata":{"voyage_input_type":"query"},"input":[
			{"role":"user","content":"old input"},
			{"role":"user","content":[{"type":"input_text","text":"first"},{"type":"input_text","text":"second"}]}
		]}`),
	}
	raw, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	upstream := func(req httpRequest) (httpResponse, error) {
		t.Helper()
		if req.Method != http.MethodPost || req.URL != "https://example.org/v1/embeddings" ||
			req.Headers.Get("Authorization") != "Bearer test-key" || req.HostCallbackID != "callback" {
			t.Fatal("incorrect Voyage request")
		}
		const want = `{"model":"voyage-test","input":"first\nsecond","input_type":"query","truncation":false}`
		if string(req.Body) != want {
			t.Fatalf("Voyage request = %s, want %s", req.Body, want)
		}
		return httpResponse{StatusCode: 200, Body: []byte(`{"data":[{"embedding":[0.12,-0.04]}],"usage":{"total_tokens":4}}`)}, nil
	}
	result := plugin.dispatch("executor.execute", raw, upstream)
	if !result.OK {
		t.Fatalf("execute: %+v", result.Error)
	}
	var decoded response
	if err := json.Unmarshal(result.Result.(executorResponse).Payload, &decoded); err != nil {
		t.Fatal(err)
	}
	const wantText = `{"embedding":[0.12,-0.04]}`
	if decoded.Status != "completed" || decoded.Model != modelID || decoded.Usage.TotalTokens != 4 ||
		decoded.Output[0].Content[0].Text != wantText {
		t.Fatalf("unexpected response: %+v", decoded)
	}
	result = plugin.dispatch("executor.execute_stream", raw, upstream)
	if !result.OK {
		t.Fatalf("execute_stream: %+v", result.Error)
	}
	chunks := result.Result.(streamResponse).Chunks
	var delta, completed bool
	for i, chunk := range chunks {
		_, body, ok := bytes.Cut(chunk.Payload, []byte("\ndata: "))
		if !ok || !bytes.HasSuffix(body, []byte("\n\n")) {
			t.Fatalf("invalid SSE frame: %q", chunk.Payload)
		}
		var event struct {
			Type           string
			SequenceNumber int `json:"sequence_number"`
			Delta          string
			Response       response
		}
		if err := json.Unmarshal(body, &event); err != nil || event.SequenceNumber != i {
			t.Fatalf("invalid event %d: %s, %v", i, body, err)
		}
		switch event.Type {
		case "response.output_text.delta":
			delta = event.Delta == wantText
		case "response.completed":
			completed = i == len(chunks)-1 && event.Response.Output[0].Content[0].Text == wantText
		}
	}
	if !delta || !completed {
		t.Fatal("stream must contain the vector delta and completed response")
	}
}

func TestEmbeddingsUpstreamErrors(t *testing.T) {
	var plugin voyagePlugin
	t.Setenv("VOYAGE_API_KEY", "fake-secret")
	for _, test := range []struct {
		name string
		body string
		code int
		want int
	}{
		{"rate limit", `{"detail":"fake-secret"}`, 429, 429},
		{"empty data", `{"data":[]}`, 200, 502},
		{"non-numeric vector", `{"data":[{"embedding":[null]}]}`, 200, 502},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, _, err := plugin.settings().embed("callback", modelID, "hello", "", func(httpRequest) (httpResponse, error) {
				return httpResponse{StatusCode: test.code, Body: []byte(test.body), Headers: http.Header{"Retry-After": {"30"}}}, nil
			})
			if err == nil || err.HTTPStatus != test.want || strings.Contains(err.Message, "fake-secret") {
				t.Fatalf("unexpected error: %+v", err)
			}
			if test.code == 429 && err.RetryAfterSeconds != 30 {
				t.Fatal("missing Retry-After hint")
			}
		})
	}
}

func TestInvalidResponsesInput(t *testing.T) {
	for _, payload := range []string{
		`{"input":" "}`,
		`{"input":"valid","previous_response_id":"resp_123"}`,
		`{"input":[{"role":"user","content":[{"type":"input_image"}]}]}`,
		`{"input":"valid","metadata":{"voyage_input_type":"other"}}`,
	} {
		if _, _, err := embeddingInput([]byte(payload)); err == nil {
			t.Errorf("accepted invalid request %s", payload)
		}
	}
}
