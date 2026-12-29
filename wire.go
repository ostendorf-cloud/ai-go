// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"
)

type object = map[string]any

func (s *Schema) definition() object {
	properties := object{}
	required := make([]string, 0, len(s.Fields))
	for k, v := range s.Fields {
		properties[k] = object{"type": v}
		required = append(required, k)
	}
	sort.Strings(required)
	return object{"type": "object", "properties": properties, "required": required, "additionalProperties": false}
}

func payload(m Model, r Request, effort string) (string, object) {
	body := object{"model": m.Name}
	var tools []object
	for _, tool := range r.Tools {
		def := object{"name": tool.Name, "description": tool.Description}
		schema := (&Schema{Fields: tool.Fields}).definition()
		if m.Provider == Claude {
			def["input_schema"] = schema
			tools = append(tools, def)
		} else {
			def["parameters"] = schema
			tools = append(tools, object{"type": "function", "function": def})
		}
	}
	if len(tools) > 0 {
		body["tools"] = tools
	}
	if m.Provider == Claude {
		body["max_tokens"] = r.MaxTokens
		if r.Messages[0].Role == "system" {
			body["system"] = r.Messages[0].Content
			r.Messages = r.Messages[1:]
		}
		body["messages"] = claudeMessages(r.Messages)
		config := object{}
		if r.Schema != nil {
			config["format"] = object{"type": "json_schema", "schema": r.Schema.definition()}
		}
		if effort != "" {
			config["effort"] = effort
		}
		if len(config) > 0 {
			body["output_config"] = config
		}
		return "/messages", body
	}
	if effort != "" {
		body["reasoning_effort"] = effort
	}
	body["messages"] = openAIMessages(r.Messages)
	body["max_completion_tokens"] = r.MaxTokens
	if r.Schema != nil {
		body["response_format"] = object{"type": "json_schema", "json_schema": object{"name": r.Schema.Name, "strict": true, "schema": r.Schema.definition()}}
	}
	return "/chat/completions", body
}

func openAIMessages(history []Message) []object {
	var messages []object
	for _, m := range history {
		msg := object{"role": m.Role, "content": m.Content}
		if m.Role == "tool" {
			msg["tool_call_id"] = m.ToolCallID
		}
		var calls []object
		for _, c := range m.ToolCalls {
			calls = append(calls, object{"type": "function", "id": c.ID, "function": object{"name": c.Name, "arguments": string(c.Arguments)}})
		}
		if len(calls) > 0 {
			msg["tool_calls"] = calls
		}
		messages = append(messages, msg)
	}
	return messages
}

func claudeMessages(history []Message) []object {
	var messages []object
	for len(history) > 0 {
		m := history[0]
		history = history[1:]
		msg := object{"role": m.Role, "content": m.Content}
		var blocks []object
		if m.Role == "tool" {
			msg["role"] = "user"
			for {
				blocks = append(blocks, object{"type": "tool_result", "tool_use_id": m.ToolCallID, "content": m.Content})
				if len(history) == 0 || history[0].Role != "tool" {
					break
				}
				m, history = history[0], history[1:]
			}
			if len(history) > 0 && history[0].Role == "user" {
				blocks = append(blocks, object{"type": "text", "text": history[0].Content})
				history = history[1:]
			}
		} else if len(m.ToolCalls) > 0 {
			if m.Content != "" {
				blocks = append(blocks, object{"type": "text", "text": m.Content})
			}
			for _, c := range m.ToolCalls {
				blocks = append(blocks, object{"type": "tool_use", "id": c.ID, "name": c.Name, "input": c.Arguments})
			}
		}
		if len(blocks) > 0 {
			msg["content"] = blocks
		}
		messages = append(messages, msg)
	}
	return messages
}

func failure(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		if errors.Is(err, errUnreachable) {
			return &wireFailure{context.DeadlineExceeded, ReasonUnreachable}
		}
		return context.DeadlineExceeded
	}
	if errors.Is(err, errDestination) {
		return &wireFailure{ErrTransport, ""}
	}
	if errors.Is(err, errUnreachable) {
		return &wireFailure{ErrTransport, ReasonUnreachable}
	}
	return ErrTransport
}

// address returns the base of the requests. The Claude API lives below /v1, and people know its
// address without a path. An endpoint with a path stays as it is.
func address(m Model) string {
	base := strings.TrimRight(m.Endpoint, "/")
	if u, err := url.Parse(base); m.Provider == Claude && err == nil && u.Path == "" {
		return base + "/v1"
	}
	return base
}

func send(ctx context.Context, m Model, k Secret, r Request, effort string, n network) (Result, error) {
	suffix, body := payload(m, r, effort)
	data, err := json.Marshal(body)
	if err != nil {
		return Result{}, ErrInvalid
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address(m)+suffix, bytes.NewReader(data))
	if err != nil {
		return Result{}, ErrInvalid
	}
	req.Header.Set("Content-Type", "application/json")
	if m.Provider == Claude {
		req.Header.Set("x-api-key", k.value())
		req.Header.Set("anthropic-version", "2023-06-01")
	} else if k.get != nil {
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
		reason := ReasonUnclear
		if len(b) <= limit {
			reason = r.rejection(m.Provider, resp.StatusCode, b)
		}
		return Result{Usage: result.Usage}, &wireFailure{ErrProvider, reason}
	}
	if len(b) > limit {
		return Result{}, ErrAnswer
	}
	return result, err
}

type wireFailure struct {
	error
	reason DiagnosticReason
}

func (e *wireFailure) Unwrap() error { return e.error }

// Require the status, type and code to agree. Never inspect error prose.
func (r Request) rejection(provider Provider, status int, body []byte) DiagnosticReason {
	var response struct {
		Error struct{ Type, Code, Param string }
	}
	if len(body) > 0 && (!utf8.Valid(body) || json.Unmarshal(body, &response) != nil) {
		return ReasonUnclear
	}
	e := response.Error
	matches := func(value string, allowed ...string) bool { return value == "" || slices.Contains(allowed, value) }
	switch status {
	case http.StatusUnauthorized:
		if matches(e.Type, "authentication_error", "invalid_request_error") && matches(e.Code, "invalid_api_key") && matches(e.Param, "api_key") {
			return ReasonKeyRefused
		}
	case http.StatusNotFound:
		if matches(e.Type, "invalid_request_error", "not_found_error") && e.Code == "model_not_found" && matches(e.Param, "model") {
			return ReasonModelUnknown
		}
	case http.StatusTooManyRequests, http.StatusPaymentRequired, http.StatusForbidden, http.StatusBadRequest:
		if status == http.StatusBadRequest && provider == OpenAI && e.Type == "invalid_request_error" && r.featureRejected(e.Code, e.Param) {
			return ReasonFeatureUnsupported
		}
		if !matches(e.Param, "tokens", "requests") {
			return ReasonUnclear
		}
		if (e.Code == "insufficient_quota" || e.Code == "quota_exceeded") && matches(e.Type, "insufficient_quota", "invalid_request_error", "quota_exceeded") {
			return ReasonProviderLimit
		}
		if status == http.StatusTooManyRequests && matches(e.Code, "rate_limit_exceeded") && matches(e.Type, "rate_limit_error", "rate_limit_exceeded", "insufficient_quota", "tokens", "requests") {
			return ReasonProviderLimit
		}
	}
	return ReasonUnclear
}

func (r Request) featureRejected(code, param string) bool {
	switch code {
	case "unsupported_parameter":
		return r.Schema != nil && param == "response_format" || len(r.Tools) > 0 && param == "tools"
	case "unsupported_value":
		return r.Schema != nil && param == "response_format.type"
	}
	return false
}

func count(raw json.RawMessage) *int {
	var value *int
	if json.Unmarshal(raw, &value) != nil || value == nil || *value < 0 {
		return nil
	}
	return value
}

func claudeInput(base json.RawMessage, cached ...json.RawMessage) *int {
	total := count(base)
	if total == nil {
		return nil
	}
	for _, raw := range cached {
		if raw == nil {
			continue
		}
		n := count(raw)
		if n == nil || *n > math.MaxInt-*total {
			return nil
		}
		*total += *n
	}
	return total
}

func decode(p Provider, b []byte) (Result, error) {
	var envelope struct {
		Usage struct {
			Input      json.RawMessage `json:"input_tokens"`
			Creation   json.RawMessage `json:"cache_creation_input_tokens"`
			Read       json.RawMessage `json:"cache_read_input_tokens"`
			Output     json.RawMessage `json:"output_tokens"`
			Prompt     json.RawMessage `json:"prompt_tokens"`
			Completion json.RawMessage `json:"completion_tokens"`
		}
	}
	if json.Unmarshal(b, &envelope) != nil {
		return Result{}, ErrAnswer
	}
	u := envelope.Usage
	if p == Claude {
		r := Result{Usage: Usage{claudeInput(u.Input, u.Creation, u.Read), count(u.Output)}}
		var a struct {
			Stop    string `json:"stop_reason"`
			Content json.RawMessage
		}
		if !utf8.Valid(b) || json.Unmarshal(b, &a) != nil {
			return r, ErrAnswer
		}
		switch a.Stop {
		case "max_tokens", "model_context_window_exceeded":
			r.Finish = Truncated
		case "refusal":
			r.Finish = Refused
		case "end_turn", "stop_sequence", "tool_use":
			r.Finish = Finished
			if a.Stop == "tool_use" {
				r.Finish = ToolRequested
			}
			var parts []struct {
				Type, Text, ID, Name string
				Input                json.RawMessage
			}
			if json.Unmarshal(a.Content, &parts) != nil {
				return r, ErrAnswer
			}
			var text strings.Builder
			for _, part := range parts {
				if part.Type == "thinking" || part.Type == "redacted_thinking" {
					continue
				}
				if part.Type == "tool_use" {
					r.ToolCalls = append(r.ToolCalls, ToolCall{ID: part.ID, Name: part.Name, Arguments: part.Input})
					continue
				}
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
			Message struct {
				Content json.RawMessage
				Refusal string
				Calls   json.RawMessage `json:"tool_calls"`
			}
		}
	}
	if !utf8.Valid(b) || json.Unmarshal(b, &a) != nil || len(a.Choices) != 1 {
		return r, ErrAnswer
	}
	v := a.Choices[0]
	switch {
	case v.Finish == "length":
		r.Finish = Truncated
	case v.Message.Refusal != "" || v.Finish == "content_filter":
		r.Finish = Refused
	case v.Finish == "stop" || v.Finish == "tool_calls":
		r.Finish = Finished
		if v.Message.Content != nil && json.Unmarshal(v.Message.Content, &r.Answer) != nil {
			return r, ErrAnswer
		}
		if v.Finish == "tool_calls" {
			r.Finish = ToolRequested
		}
		var calls []struct {
			ID, Type string
			Function struct{ Name, Arguments string }
		}
		if v.Message.Calls != nil && json.Unmarshal(v.Message.Calls, &calls) != nil {
			return r, ErrAnswer
		}
		for _, call := range calls {
			if call.Type != "function" {
				return r, ErrAnswer
			}
			r.ToolCalls = append(r.ToolCalls, ToolCall{ID: call.ID, Name: call.Function.Name, Arguments: json.RawMessage(call.Function.Arguments)})
		}
	default:
		return r, ErrAnswer
	}
	return r, nil
}
