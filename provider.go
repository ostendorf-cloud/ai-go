// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"
)

// Tool describes an action the caller can perform. Fields uses Schema's
// required primitive types. An empty map describes a parameterless action.
type Tool struct {
	Name, Description string
	Fields            map[string]string
}

// ToolCall requests an action. The caller must validate the arguments
// and authorize the action before execution.
type ToolCall struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

// Message carries text, assistant calls or a tool reply identified by ToolCallID.
type Message struct {
	Role       string     `json:"role"`
	Content    string     `json:"content"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

// Schema describes a closed JSON object. Every field is required.
// Values are string, integer, number or boolean.
type Schema struct {
	Name   string
	Fields map[string]string
}

// Request supplies history and the tools offered for this turn. End with
// user text or one tool reply per call in the preceding assistant batch.
// Schema applies only to the final answer.
type Request struct {
	Messages  []Message
	Schema    *Schema
	MaxTokens int
	Tools     []Tool
}

type (
	// Usage reports token counts independently. A nil count means unknown.
	Usage struct{ Input, Output *int }
	// Finish describes how generation ended.
	Finish string
)

// Completion states reported by providers.
const (
	ToolRequested Finish = "tool_calls"
	Finished      Finish = "stop"
	Refused       Finish = "refused"
	Truncated     Finish = "truncated"
)

// Result retains usage even when the answer is unusable. On ToolRequested,
// replay Answer and ToolCalls together as one assistant message.
type Result struct {
	Answer    string
	ToolCalls []ToolCall
	Finish    Finish
	Usage     Usage
}

// Executor replaces HTTP for offline execution. It never receives a key.
type Executor interface {
	Execute(context.Context, Choice, Request) (Result, error)
}

// Step supplies one scripted result and its error.
type Step struct {
	Result Result
	Err    error
}

// Script consumes steps in order. Inspect Calls after all calls finish.
type Script struct {
	mu    sync.Mutex
	Steps []Step
	Calls []Choice
}

// Execute records the choice and consumes the next step.
func (f *Script) Execute(ctx context.Context, c Choice, _ Request) (Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	f.Calls = append(f.Calls, c)
	if len(f.Steps) == 0 {
		return Result{}, ErrUnscripted
	}
	step := f.Steps[0]
	f.Steps = f.Steps[1:]
	return step.Result, step.Err
}

var schemaName = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

func (r Request) valid() bool {
	if r.MaxTokens <= 0 || len(r.Messages) == 0 {
		return false
	}
	if r.Schema != nil && (len(r.Schema.Fields) == 0 || !validDefinition(r.Schema.Name, r.Schema.Fields)) {
		return false
	}
	names := map[string]bool{}
	for _, tool := range r.Tools {
		if names[tool.Name] || !validDefinition(tool.Name, tool.Fields) || !utf8.ValidString(tool.Description) {
			return false
		}
		names[tool.Name] = true
	}
	var pending map[string]bool
	for i, m := range r.Messages {
		if !utf8.ValidString(m.Content) || (len(m.ToolCalls) == 0 && strings.TrimSpace(m.Content) == "") {
			return false
		}
		if len(pending) > 0 {
			if m.Role != "tool" || !pending[m.ToolCallID] || len(m.ToolCalls) > 0 {
				return false
			}
			delete(pending, m.ToolCallID)
			continue
		}
		if m.ToolCallID != "" {
			return false
		}
		if len(m.ToolCalls) > 0 {
			pending = callIDs(m.ToolCalls)
			if m.Role != "assistant" || pending == nil {
				return false
			}
		} else if m.Role != "user" && m.Role != "assistant" && (i != 0 || m.Role != "system") {
			return false
		}
	}
	last := r.Messages[len(r.Messages)-1].Role
	return len(pending) == 0 && (last == "user" || last == "tool")
}

// callIDs returns nil for a malformed batch. Historical calls may refer
// to tools that are no longer offered.
func callIDs(calls []ToolCall) map[string]bool {
	ids := map[string]bool{}
	for _, c := range calls {
		args := bytes.TrimSpace(c.Arguments)
		if strings.TrimSpace(c.ID) == "" || !utf8.ValidString(c.ID) || ids[c.ID] || !schemaName.MatchString(c.Name) ||
			len(args) == 0 || args[0] != '{' || !utf8.Valid(c.Arguments) || !json.Valid(c.Arguments) {
			return nil
		}
		ids[c.ID] = true
	}
	return ids
}

func validDefinition(name string, fields map[string]string) bool {
	if !schemaName.MatchString(name) {
		return false
	}
	for k, v := range fields {
		if !validText(k) {
			return false
		}
		switch v {
		case "string", "integer", "number", "boolean":
		default:
			return false
		}
	}
	return true
}

func (s *Schema) matches(answer string) bool {
	if strings.TrimSpace(answer) == "" || !utf8.ValidString(answer) {
		return false
	}
	if s == nil {
		return true
	}
	d := json.NewDecoder(strings.NewReader(answer))
	d.UseNumber()
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return false
	}
	seen := map[string]bool{}
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return false
		}
		k, ok := key.(string)
		if !ok || seen[k] {
			return false
		}
		seen[k] = true
		v, err := d.Token()
		if err != nil {
			return false
		}
		kind := s.Fields[k]
		switch n := v.(type) {
		case string:
			if kind != "string" {
				return false
			}
		case bool:
			if kind != "boolean" {
				return false
			}
		case json.Number:
			if kind != "number" && (kind != "integer" || strings.ContainsAny(n.String(), ".eE")) {
				return false
			}
		default:
			return false
		}
	}
	end, err := d.Token()
	if err != nil || end != json.Delim('}') || len(seen) != len(s.Fields) {
		return false
	}
	_, err = d.Token()
	return errors.Is(err, io.EOF)
}

// Complete resolves the model and makes one attempt. The caller authorizes
// the subject, validates and executes tools, and decides whether to continue.
// On error Complete clears text and calls but retains reported usage.
func (s *Service) Complete(ctx context.Context, id string, r Request) (Result, error) {
	result, _, err := s.CompleteWithReservation(ctx, id, r)
	return result, err
}

// CompleteWithReservation returns the known ID even if reservation commit,
// execution or settlement fails. An empty ID means no reservation was made.
func (s *Service) CompleteWithReservation(ctx context.Context, id string, r Request) (Result, string, error) {
	out, err := s.complete(ctx, id, r, nil, "")
	return out.result, out.receipt, err
}

type completion struct {
	result   Result
	source   Source
	provider Provider
	receipt  string
	reason   DiagnosticReason
	valid    bool
}

func (s *Service) complete(ctx context.Context, id string, r Request, draft *Credentials, supplier string) (completion, error) {
	if !r.valid() {
		return completion{}, ErrInvalid
	}
	var c Choice
	var key Secret
	var err error
	if draft == nil {
		c, key, err = s.selectModel(ctx, id, supplier)
	} else {
		c, key, err = s.selectDraft(ctx, id, supplier, *draft)
	}
	if err != nil {
		return completion{}, err
	}
	out := completion{source: c.Source, provider: c.Model.Provider}
	effort, n := s.options(c.Source)
	out.receipt, err = s.admission.reserve(ctx, id, c, r, effort)
	if err != nil {
		return out, err
	}
	out.result, out.reason, err = s.execute(ctx, c, key, r, effort, n)
	out.valid = err == nil
	if out.receipt != "" && out.result.Usage.complete() {
		if e := s.admission.Store.Settle(ctx, id, out.receipt, out.result.Usage); e != nil {
			err = errors.Join(err, accountingError(e))
			if errors.Is(e, ErrSettlementConflict) {
				err = errors.Join(err, ErrSettlementConflict)
			}
		}
	}
	return out, err
}

func (s *Service) options(source Source) (string, network) {
	if source == Operator {
		return s.effort, network{local: s.local}
	}
	return "", network{local: s.allowOwn && s.localOwn}
}

func (s *Service) execute(ctx context.Context, c Choice, key Secret, r Request, effort string, n network) (Result, DiagnosticReason, error) {
	var err error
	var result Result
	if s.executor != nil {
		result, err = s.executor.Execute(ctx, c, r)
	} else {
		result, err = send(ctx, c.Model, key, r, effort, n)
	}
	var evidence *wireFailure
	errors.As(err, &evidence)
	err = r.checkResult(result, err)
	var reason DiagnosticReason
	if evidence != nil {
		reason = evidence.reason
	} else if errors.Is(err, ErrProvider) || errors.Is(err, ErrAnswer) || errors.Is(err, ErrTruncated) || errors.Is(err, ErrRefused) || errors.Is(err, ErrTransport) {
		reason = ReasonUnclear
	}
	if err != nil {
		result.Answer = ""
		result.ToolCalls = nil
	}
	return result, reason, err
}

func (r Request) checkResult(result Result, err error) error {
	if err != nil {
		for _, target := range []error{context.Canceled, context.DeadlineExceeded, ErrTransport, ErrProvider, ErrAnswer, ErrTruncated, ErrRefused, ErrUnscripted} {
			if errors.Is(err, target) {
				return target
			}
		}
		return ErrProvider
	}
	switch result.Finish {
	case Truncated:
		return ErrTruncated
	case Refused:
		return ErrRefused
	case ToolRequested:
		if r.accepts(result) {
			return nil
		}
	case Finished:
		if len(result.ToolCalls) == 0 && r.Schema.matches(result.Answer) {
			return nil
		}
	}
	return ErrAnswer
}

func (r Request) accepts(result Result) bool {
	if !utf8.ValidString(result.Answer) || len(callIDs(result.ToolCalls)) == 0 {
		return false
	}
	offered := map[string]bool{}
	for _, tool := range r.Tools {
		offered[tool.Name] = true
	}
	for _, call := range result.ToolCalls {
		if !offered[call.Name] {
			return false
		}
	}
	return true
}
