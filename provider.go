// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"
)

// Message pairs a conversation role with text.
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Schema describes a closed JSON object. Every field is required.
// Values are string, integer, number or boolean.
type Schema struct {
	Name   string
	Fields map[string]string
}

// Request contains ordered messages, an optional schema and an output limit.
type Request struct {
	Messages  []Message
	Schema    *Schema
	MaxTokens int
}

type (
	// Usage reports token counts independently. A nil count means unknown.
	Usage struct{ Input, Output *int }
	// Finish describes how generation ended.
	Finish string
)

// Completion states reported by providers.
const (
	Finished  Finish = "stop"
	Refused   Finish = "refused"
	Truncated Finish = "truncated"
)

// Result retains usage even when the answer is unusable.
type Result struct {
	Answer string
	Finish Finish
	Usage  Usage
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
	for i, m := range r.Messages {
		if m.Role != "user" && m.Role != "assistant" && (i != 0 || m.Role != "system") || strings.TrimSpace(m.Content) == "" || !utf8.ValidString(m.Content) {
			return false
		}
	}
	if r.Messages[len(r.Messages)-1].Role != "user" {
		return false
	}
	if r.Schema == nil {
		return true
	}
	if !schemaName.MatchString(r.Schema.Name) || len(r.Schema.Fields) == 0 {
		return false
	}
	for k, v := range r.Schema.Fields {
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

// Complete makes one attempt and retains reported usage on unusable answers.
func (s *Service) Complete(ctx context.Context, id string, r Request) (Result, error) {
	if !r.valid() {
		return Result{}, ErrInvalid
	}
	c, key, err := s.selectModel(ctx, id)
	if err != nil {
		return Result{}, err
	}
	var result Result
	if s.executor != nil {
		result, err = s.executor.Execute(ctx, c, r)
	} else {
		result, err = send(ctx, c.Model, key, r, network{local: c.Source == Operator && s.local})
	}
	if err != nil {
		result.Answer = ""
		for _, target := range []error{context.Canceled, context.DeadlineExceeded, ErrTransport, ErrProvider, ErrAnswer, ErrTruncated, ErrRefused, ErrUnscripted} {
			if errors.Is(err, target) {
				return result, target
			}
		}
		return result, ErrProvider
	}
	switch result.Finish {
	case Truncated:
		err = ErrTruncated
	case Refused:
		err = ErrRefused
	case Finished:
		if !r.Schema.matches(result.Answer) {
			err = ErrAnswer
		}
	default:
		err = ErrAnswer
	}
	if err != nil {
		result.Answer = ""
	}
	return result, err
}
