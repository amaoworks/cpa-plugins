package main

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

type chatRequest struct {
	Messages      json.RawMessage   `json:"messages"`
	Metadata      map[string]string `json:"metadata"`
	N             *int              `json:"n"`
	StreamOptions struct {
		IncludeUsage bool `json:"include_usage"`
	} `json:"stream_options"`
}

func (req *chatRequest) readEmbeddingInput(payload []byte) (string, string, error) {
	if err := json.Unmarshal(payload, req); err != nil {
		return "", "", errors.New("Expected a valid Chat Completions request")
	}
	if req.N != nil && *req.N != 1 {
		return "", "", errors.New("Voyage embeddings support one choice per request (n=1)")
	}
	text, err := lastUserMessage(req.Messages, "text")
	if err != nil {
		return "", "", err
	}
	return validateEmbeddingInput(text, req.Metadata["voyage_input_type"])
}

type chatMessage struct {
	Role    string `json:"role,omitempty"`
	Content string `json:"content,omitempty"`
}

type chatChoice struct {
	Index        int          `json:"index"`
	Message      *chatMessage `json:"message,omitempty"`
	Delta        *chatMessage `json:"delta,omitempty"`
	FinishReason *string      `json:"finish_reason"`
}

type chatUsage struct {
	PromptTokens     int64 `json:"prompt_tokens"`
	CompletionTokens int64 `json:"completion_tokens"`
	TotalTokens      int64 `json:"total_tokens"`
}

type chatCompletion struct {
	ID      string       `json:"id"`
	Object  string       `json:"object"`
	Created int64        `json:"created"`
	Model   string       `json:"model"`
	Choices []chatChoice `json:"choices"`
	Usage   *chatUsage   `json:"usage,omitempty"`
}

func newChatCompletion(model, content string, tokens int64) chatCompletion {
	stop := "stop"
	return chatCompletion{
		ID: "chatcmpl-" + strings.ToLower(rand.Text()), Object: "chat.completion", Created: time.Now().Unix(), Model: model,
		Choices: []chatChoice{{Message: &chatMessage{Role: "assistant", Content: content}, FinishReason: &stop}},
		Usage:   &chatUsage{PromptTokens: tokens, TotalTokens: tokens},
	}
}

func (completion chatCompletion) stream(includeUsage bool) (streamResponse, error) {
	result := streamResponse{Headers: http.Header{"Content-Type": {"text/event-stream"}}}
	choice := completion.Choices[0]
	usage := completion.Usage
	completion.Object = "chat.completion.chunk"
	completion.Usage = nil
	for _, chunk := range []chatChoice{
		{Delta: &chatMessage{Role: choice.Message.Role}},
		{Delta: &chatMessage{Content: choice.Message.Content}},
		{Delta: &chatMessage{}, FinishReason: choice.FinishReason},
	} {
		completion.Choices = []chatChoice{chunk}
		var frame any = completion
		if includeUsage {
			frame = struct {
				chatCompletion
				Usage *chatUsage `json:"usage"`
			}{chatCompletion: completion}
		}
		body, err := json.Marshal(frame)
		if err != nil {
			return streamResponse{}, err
		}
		// CPA frames Chat Completions chunks and writes the final [DONE] event.
		result.Chunks = append(result.Chunks, streamChunk{Payload: body})
	}
	if includeUsage {
		completion.Choices = []chatChoice{}
		completion.Usage = usage
		body, err := json.Marshal(completion)
		if err != nil {
			return streamResponse{}, err
		}
		result.Chunks = append(result.Chunks, streamChunk{Payload: body})
	}
	return result, nil
}
