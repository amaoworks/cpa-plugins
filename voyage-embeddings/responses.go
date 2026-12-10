package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

func embeddingInput(payload []byte) (text, inputType string, err error) {
	var req struct {
		Input              json.RawMessage   `json:"input"`
		PreviousResponseID string            `json:"previous_response_id"`
		Conversation       json.RawMessage   `json:"conversation"`
		Background         bool              `json:"background"`
		Metadata           map[string]string `json:"metadata"`
	}
	if err := json.Unmarshal(payload, &req); err != nil {
		return "", "", errors.New("Expected a valid Responses request")
	}
	if req.Background || req.PreviousResponseID != "" ||
		(len(req.Conversation) != 0 && !bytes.Equal(req.Conversation, []byte("null"))) {
		return "", "", errors.New("Send a self-contained input for the embedding")
	}
	if json.Unmarshal(req.Input, &text) != nil {
		text, err = lastUserMessage(req.Input, "input_text")
		if err != nil {
			return "", "", err
		}
	}
	return validateEmbeddingInput(text, req.Metadata["voyage_input_type"])
}

func validateEmbeddingInput(text, inputType string) (string, string, error) {
	switch inputType {
	case "", "query", "document":
	default:
		return "", "", errors.New("metadata.voyage_input_type must be query or document")
	}
	if strings.TrimSpace(text) == "" {
		return "", "", errors.New("input must contain non-empty user text")
	}
	return text, inputType, nil
}

func lastUserMessage(input json.RawMessage, partType string) (string, error) {
	var items []struct {
		Type    string          `json:"type"`
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(input, &items); err != nil {
		return "", errors.New("Expected a message array")
	}
	for i := len(items) - 1; i >= 0; i-- {
		item := items[i]
		if item.Role != "user" || (item.Type != "" && item.Type != "message") {
			continue
		}
		var text string
		if json.Unmarshal(item.Content, &text) == nil {
			return text, nil
		}
		var parts []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if err := json.Unmarshal(item.Content, &parts); err != nil {
			return "", fmt.Errorf("User content must be a string or %s parts", partType)
		}
		texts := make([]string, 0, len(parts))
		for _, part := range parts {
			if part.Type != partType {
				return "", fmt.Errorf("User content supports %s parts only", partType)
			}
			texts = append(texts, part.Text)
		}
		return strings.Join(texts, "\n"), nil
	}
	return "", errors.New("input must include a user message")
}

type textPart struct {
	Type        string `json:"type"`
	Text        string `json:"text"`
	Annotations []any  `json:"annotations"`
	Logprobs    []any  `json:"logprobs"`
}

type message struct {
	ID      string     `json:"id"`
	Type    string     `json:"type"`
	Role    string     `json:"role"`
	Status  string     `json:"status"`
	Content []textPart `json:"content"`
}

type responseUsage struct {
	InputTokens         int64            `json:"input_tokens"`
	InputTokensDetails  map[string]int64 `json:"input_tokens_details"`
	OutputTokens        int64            `json:"output_tokens"`
	OutputTokensDetails map[string]int64 `json:"output_tokens_details"`
	TotalTokens         int64            `json:"total_tokens"`
}

type response struct {
	ID                string            `json:"id"`
	Object            string            `json:"object"`
	CreatedAt         int64             `json:"created_at"`
	Model             string            `json:"model"`
	Status            string            `json:"status"`
	Output            []message         `json:"output"`
	Usage             *responseUsage    `json:"usage"`
	Error             *rpcError         `json:"error"`
	IncompleteDetails any               `json:"incomplete_details"`
	Metadata          map[string]string `json:"metadata"`
	ToolChoice        string            `json:"tool_choice"`
	Tools             []any             `json:"tools"`
	ParallelToolCalls bool              `json:"parallel_tool_calls"`
	Store             bool              `json:"store"`
}

func newResponse(model, text string, tokens int64) response {
	return response{
		ID: "resp_" + strings.ToLower(rand.Text()), Object: "response", CreatedAt: time.Now().Unix(),
		Model: model, Status: "completed",
		Output: []message{{
			ID: "msg_" + strings.ToLower(rand.Text()), Type: "message", Role: "assistant", Status: "completed",
			Content: []textPart{{Type: "output_text", Text: text, Annotations: []any{}, Logprobs: []any{}}},
		}},
		Usage: &responseUsage{
			InputTokens: tokens, TotalTokens: tokens,
			InputTokensDetails: map[string]int64{"cached_tokens": 0}, OutputTokensDetails: map[string]int64{"reasoning_tokens": 0},
		},
		Metadata: map[string]string{}, ToolChoice: "none", Tools: []any{},
	}
}

func (r response) stream() (streamResponse, error) {
	initial := r
	initial.Status = "in_progress"
	initial.Output = []message{}
	initial.Usage = nil
	item := r.Output[0]
	addedItem := item
	addedItem.Status = "in_progress"
	addedItem.Content = []textPart{}
	part := item.Content[0]
	addedPart := part
	addedPart.Text = ""

	events := []map[string]any{
		{"type": "response.created", "response": initial},
		{"type": "response.in_progress", "response": initial},
		{"type": "response.output_item.added", "output_index": 0, "item": addedItem},
		{"type": "response.content_part.added", "item_id": item.ID, "output_index": 0, "content_index": 0, "part": addedPart},
		{"type": "response.output_text.delta", "item_id": item.ID, "output_index": 0, "content_index": 0, "delta": part.Text, "logprobs": []any{}},
		{"type": "response.output_text.done", "item_id": item.ID, "output_index": 0, "content_index": 0, "text": part.Text, "logprobs": []any{}},
		{"type": "response.content_part.done", "item_id": item.ID, "output_index": 0, "content_index": 0, "part": part},
		{"type": "response.output_item.done", "output_index": 0, "item": item},
		{"type": "response.completed", "response": r},
	}
	result := streamResponse{Headers: http.Header{"Content-Type": {"text/event-stream"}}, Chunks: make([]streamChunk, 0, len(events))}
	for sequence, event := range events {
		event["sequence_number"] = sequence
		body, err := json.Marshal(event)
		if err != nil {
			return streamResponse{}, err
		}
		result.Chunks = append(result.Chunks, streamChunk{Payload: fmt.Appendf(nil, "event: %s\ndata: %s\n\n", event["type"], body)})
	}
	return result, nil
}
