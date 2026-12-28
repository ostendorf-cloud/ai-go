// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"strings"
	"unicode/utf8"
)

type object = map[string]any

func (s *Schema) definition() object {
	properties := object{}
	var required []string
	for k, v := range s.Fields {
		properties[k] = object{"type": v}
		required = append(required, k)
	}
	sort.Strings(required)
	return object{"type": "object", "properties": properties, "required": required, "additionalProperties": false}
}

func payload(m Model, r Request) (string, object) {
	body := object{"model": m.Name, "messages": r.Messages}
	if m.Provider == Claude {
		body["max_tokens"] = r.MaxTokens
		if r.Messages[0].Role == "system" {
			body["system"] = r.Messages[0].Content
			body["messages"] = r.Messages[1:]
		}
		if r.Schema != nil {
			body["output_config"] = object{"format": object{"type": "json_schema", "schema": r.Schema.definition()}}
		}
		return "/messages", body
	}
	body["max_completion_tokens"] = r.MaxTokens
	if r.Schema != nil {
		body["response_format"] = object{"type": "json_schema", "json_schema": object{"name": r.Schema.Name, "strict": true, "schema": r.Schema.definition()}}
	}
	return "/chat/completions", body
}

func failure(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	return ErrTransport
}

func send(ctx context.Context, m Model, k Secret, r Request, n network) (Result, error) {
	suffix, body := payload(m, r)
	data, err := json.Marshal(body)
	if err != nil {
		return Result{}, ErrInvalid
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(m.Endpoint, "/")+suffix, bytes.NewReader(data))
	if err != nil {
		return Result{}, ErrInvalid
	}
	req.Header.Set("Content-Type", "application/json")
	if m.Provider == Claude {
		req.Header.Set("x-api-key", k.value())
		req.Header.Set("anthropic-version", "2023-06-01")
	} else {
		req.Header.Set("Authorization", "Bearer "+k.value())
	}
	n.plaintext = req.URL.Scheme == "http"
	resp, err := n.client().Do(req)
	if err != nil {
		return Result{}, failure(ctx, err)
	}
	defer func() { _ = resp.Body.Close() }()
	const limit = 4 << 20
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return Result{}, failure(ctx, err)
	}
	result, err := decode(m.Provider, b)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Result{Usage: result.Usage}, ErrProvider
	}
	if len(b) > limit {
		return Result{}, ErrAnswer
	}
	return result, err
}

func count(raw json.RawMessage) *int {
	var value *int
	if json.Unmarshal(raw, &value) != nil || value == nil || *value < 0 {
		return nil
	}
	return value
}

func decode(p Provider, b []byte) (Result, error) {
	var envelope struct {
		Usage struct {
			Input      json.RawMessage `json:"input_tokens"`
			Output     json.RawMessage `json:"output_tokens"`
			Prompt     json.RawMessage `json:"prompt_tokens"`
			Completion json.RawMessage `json:"completion_tokens"`
		}
	}
	if !utf8.Valid(b) || json.Unmarshal(b, &envelope) != nil {
		return Result{}, ErrAnswer
	}
	u := envelope.Usage
	if p == Claude {
		r := Result{Usage: Usage{count(u.Input), count(u.Output)}}
		var a struct {
			Stop    string `json:"stop_reason"`
			Content []struct{ Type, Text string }
		}
		if json.Unmarshal(b, &a) != nil {
			return r, ErrAnswer
		}
		switch a.Stop {
		case "max_tokens", "model_context_window_exceeded":
			r.Finish = Truncated
		case "refusal":
			r.Finish = Refused
		case "end_turn", "stop_sequence":
			r.Finish = Finished
			var text strings.Builder
			for _, part := range a.Content {
				if part.Type != "text" {
					return r, ErrAnswer
				}
				text.WriteString(part.Text)
			}
			r.Answer = text.String()
		default:
			return r, ErrAnswer
		}
		return r, nil
	}
	r := Result{Usage: Usage{count(u.Prompt), count(u.Completion)}}
	var a struct {
		Choices []struct {
			Finish  string `json:"finish_reason"`
			Message struct{ Content, Refusal string }
		}
	}
	if json.Unmarshal(b, &a) != nil || len(a.Choices) != 1 {
		return r, ErrAnswer
	}
	v := a.Choices[0]
	switch {
	case v.Message.Refusal != "" || v.Finish == "content_filter":
		r.Finish = Refused
	case v.Finish == "length":
		r.Finish = Truncated
	case v.Finish == "stop":
		r.Finish = Finished
		r.Answer = v.Message.Content
	default:
		return r, ErrAnswer
	}
	return r, nil
}
