package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
)

// The key is only ever sent here: redirects are not followed.
const nimURL = "https://integrate.api.nvidia.com/v1/chat/completions"

// nimModel speaks NVIDIA's OpenAI-compatible API. The loop keeps Anthropic's
// types, so requests and responses are translated on the way through.
type nimModel struct {
	key, url string
	http     *http.Client
	interval time.Duration // least time between two requests
	backoff  time.Duration // first wait after a 429 or 5xx, then doubled
	last     time.Time
	waited   time.Duration // pacing and backoff, left out of the time per question
}

func newNIM(key string) *nimModel {
	return &nimModel{
		key: key, url: nimURL, interval: 2 * time.Second, backoff: 5 * time.Second,
		http: &http.Client{
			Timeout:       10 * time.Minute,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// refused is an answer that stops the whole run: the key or the model is wrong,
// or the API kept turning requests away.
type refused struct {
	status int
	body   string
}

func (e *refused) Error() string { return fmt.Sprintf("NVIDIA API: status %d: %s", e.status, e.body) }

type chatMessage struct {
	Role       string     `json:"role"`
	Content    string     `json:"content"`
	ToolCalls  []toolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

type toolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type block struct {
	Type      string          `json:"type"`
	Text      string          `json:"text,omitempty"`
	ID        string          `json:"id,omitempty"`
	Name      string          `json:"name,omitempty"`
	Input     json.RawMessage `json:"input,omitempty"`
	ToolUseID string          `json:"tool_use_id,omitempty"`
	Content   json.RawMessage `json:"content,omitempty"`
}

// chatRequest rewrites a Messages request as a chat completion request.
func chatRequest(p anthropic.MessageNewParams) ([]byte, error) {
	raw, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	var in struct {
		Model     string  `json:"model"`
		MaxTokens int64   `json:"max_tokens"`
		System    []block `json:"system"`
		Tools     []struct {
			Name        string          `json:"name"`
			Description string          `json:"description"`
			Schema      json.RawMessage `json:"input_schema"`
		} `json:"tools"`
		Messages []struct {
			Role    string  `json:"role"`
			Content []block `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	var messages []chatMessage
	for _, s := range in.System {
		messages = append(messages, chatMessage{Role: "system", Content: s.Text})
	}
	for _, m := range in.Messages {
		out := chatMessage{Role: m.Role}
		var text []string
		for _, b := range m.Content {
			switch b.Type {
			case "text":
				text = append(text, b.Text)
			case "tool_use":
				c := toolCall{ID: b.ID, Type: "function"}
				c.Function.Name, c.Function.Arguments = b.Name, string(b.Input)
				out.ToolCalls = append(out.ToolCalls, c)
			case "tool_result":
				var parts []block
				if err := json.Unmarshal(b.Content, &parts); err != nil {
					return nil, fmt.Errorf("tool result: %w", err)
				}
				var result []string
				for _, part := range parts {
					result = append(result, part.Text)
				}
				messages = append(messages, chatMessage{Role: "tool", ToolCallID: b.ToolUseID, Content: strings.Join(result, "\n")})
			}
		}
		out.Content = strings.Join(text, "\n")
		if out.Content != "" || len(out.ToolCalls) > 0 {
			messages = append(messages, out)
		}
	}
	var tools []map[string]any
	for _, t := range in.Tools {
		tools = append(tools, map[string]any{"type": "function", "function": map[string]any{
			"name": t.Name, "description": t.Description, "parameters": t.Schema,
		}})
	}
	return json.Marshal(map[string]any{
		"model": in.Model, "max_tokens": in.MaxTokens, "messages": messages, "tools": tools, "temperature": 0,
	})
}

// chatResponse rewrites a chat completion as a Messages response.
func chatResponse(data []byte) (*anthropic.Message, error) {
	var in struct {
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content   string     `json:"content"`
				ToolCalls []toolCall `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			Prompt     int64 `json:"prompt_tokens"`
			Completion int64 `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(data, &in); err != nil {
		return nil, fmt.Errorf("NVIDIA API: %w", err)
	}
	if len(in.Choices) == 0 {
		return nil, errors.New("NVIDIA API: no choices in the response")
	}
	c := in.Choices[0]
	content := []map[string]any{}
	if c.Message.Content != "" {
		content = append(content, map[string]any{"type": "text", "text": c.Message.Content})
	}
	for _, call := range c.Message.ToolCalls {
		input := json.RawMessage(call.Function.Arguments)
		if !json.Valid(input) {
			input = json.RawMessage(`{}`) // the tool then says what it is missing
		}
		content = append(content, map[string]any{"type": "tool_use", "id": call.ID, "name": call.Function.Name, "input": input})
	}
	stop := c.FinishReason
	switch {
	case stop == "length":
		stop = "max_tokens"
	case len(c.Message.ToolCalls) > 0:
		stop = "tool_use"
	case stop == "stop":
		stop = "end_turn"
	}
	out, err := json.Marshal(map[string]any{
		"type": "message", "role": "assistant", "stop_reason": stop, "content": content,
		"usage": map[string]any{"input_tokens": in.Usage.Prompt, "output_tokens": in.Usage.Completion},
	})
	if err != nil {
		return nil, err
	}
	var m anthropic.Message
	return &m, json.Unmarshal(out, &m)
}

func (n *nimModel) sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	n.waited += d
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

func (n *nimModel) send(ctx context.Context, p anthropic.MessageNewParams) (*anthropic.Message, error) {
	body, err := chatRequest(p)
	if err != nil {
		return nil, err
	}
	delay := n.backoff
	for attempt := 1; ; attempt++ {
		if err := n.sleep(ctx, n.interval-time.Since(n.last)); err != nil {
			return nil, err
		}
		n.last = time.Now()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, n.url, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+n.key)
		req.Header.Set("Content-Type", "application/json")
		res, err := n.http.Do(req)
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(io.LimitReader(res.Body, 1<<24))
		res.Body.Close()
		if err != nil {
			return nil, err
		}
		if res.StatusCode == http.StatusOK {
			return chatResponse(data)
		}
		text := strings.ReplaceAll(string(data[:min(len(data), 500)]), n.key, "[key]")
		busy := res.StatusCode == http.StatusTooManyRequests || res.StatusCode >= 500
		if !busy || attempt == 6 {
			return nil, &refused{res.StatusCode, text}
		}
		wait := delay
		if s, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil && s > 0 {
			wait = min(time.Duration(s)*time.Second, 2*time.Minute)
		}
		if err := n.sleep(ctx, wait); err != nil {
			return nil, err
		}
		delay *= 2
	}
}
