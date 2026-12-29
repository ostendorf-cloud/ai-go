// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestProviders(t *testing.T) {
	t.Parallel()
	for _, p := range []Provider{OpenAI, Claude} {
		for _, tc := range []struct {
			name string
			want error
		}{
			{"text", nil}, {"schema", nil}, {"mismatch", ErrAnswer}, {"absent", nil}, {"short", ErrTruncated}, {"denied", ErrRefused}, {"echo", ErrProvider}, {"redirect", ErrProvider}, {"malformed", ErrAnswer}, {"large", ErrAnswer},
		} {
			t.Run(string(p)+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				var calls atomic.Int32
				var size atomic.Int64
				r := sample()
				r.Messages = append([]Message{{Role: "system", Content: "instructions"}}, r.Messages...)
				if tc.name == "schema" || tc.name == "mismatch" {
					r.Schema = &Schema{"data", map[string]string{"ok": "boolean"}}
				}
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
					calls.Add(1)
					size.Store(req.ContentLength)
					var body struct {
						Model, System string
						Messages      []Message
						Max           int             `json:"max_tokens"`
						Limit         int             `json:"max_completion_tokens"`
						Format        json.RawMessage `json:"response_format"`
						Config        json.RawMessage `json:"output_config"`
					}
					if req.Method != "POST" || json.NewDecoder(req.Body).Decode(&body) != nil || body.Model != "demo" || len(body.Messages) == 0 || body.Messages[len(body.Messages)-1].Content != "sentinel-prompt" {
						t.Error("wrong request")
					}
					answer := "hello"
					if tc.name == "schema" {
						answer = `{"ok":true}`
					}
					if tc.name == "mismatch" {
						answer = `{"ok":1}`
					}
					var response object
					if p == OpenAI {
						if req.URL.Path != "/custom/v1/chat/completions" || req.Header.Get("Authorization") != "Bearer sentinel-key" || body.Limit != 10 || len(body.Messages) != 2 || body.Messages[0].Role != "system" || (body.Format != nil) != (r.Schema != nil) {
							t.Error("chat mapping")
						}
						finish := map[string]string{"short": "length", "denied": "content_filter"}[tc.name]
						if finish == "" {
							finish = "stop"
						}
						response = object{"choices": []object{{"finish_reason": finish, "message": object{"content": answer}}}, "usage": object{"prompt_tokens": 0, "completion_tokens": 2}}
					} else {
						if req.URL.Path != "/custom/v1/messages" || req.Header.Get("x-api-key") != "sentinel-key" || req.Header.Get("anthropic-version") != "2023-06-01" || body.Max != 10 || len(body.Messages) != 1 || body.System != "instructions" || (body.Config != nil) != (r.Schema != nil) {
							t.Error("messages mapping")
						}
						stop := map[string]string{"short": "max_tokens", "denied": "refusal"}[tc.name]
						if stop == "" {
							stop = "end_turn"
						}
						response = object{"stop_reason": stop, "content": []object{{"type": "text", "text": answer}}, "usage": object{"input_tokens": 0, "output_tokens": 2}}
					}
					switch tc.name {
					case "short":
						if p == OpenAI {
							response["choices"] = []object{{"finish_reason": "length", "message": object{"reasoning": "marker", "content": nil, "tool_calls": "partial"}}}
						} else {
							response["content"] = []object{{"type": "thinking", "thinking": "marker"}, {"type": "tool_use"}}
						}
					case "absent":
						delete(response, "usage")
					case "echo":
						w.WriteHeader(400)
						response["error"] = "sentinel-prompt sentinel-key"
					case "redirect":
						http.Redirect(w, req, "/sentinel", http.StatusTemporaryRedirect)
						return
					case "malformed":
						response["choices"] = false
						response["content"] = false
					case "large":
						_, _ = fmt.Fprint(w, strings.Repeat("x", 4<<20+1))
						return
					}
					if err := json.NewEncoder(w).Encode(response); err != nil {
						t.Error(err)
					}
				}))
				t.Cleanup(srv.Close)
				op := Credentials{Model{p, srv.URL + "/custom/v1/", "demo"}, NewSecret("sentinel-key")}
				l := &ledger{}
				limit := int64(5000)
				s, err := NewWithAdmission(Config{Operator: &op, AllowLocalOperator: true}, nil, Secret{}, Admission{Store: l, InstallationLimit: &limit})
				must(t, err)
				result, err := s.Complete(t.Context(), "a", r)
				if !errors.Is(err, tc.want) || calls.Load() != 1 || strings.Contains(fmt.Sprint(err, result), "sentinel") {
					t.Fatalf("unexpected result class %v", err)
				}
				if l.estimate != size.Load()+int64(r.MaxTokens) || (l.settlements == 1) != result.Usage.complete() {
					t.Fatal("incorrect accounting", l)
				}
				if tc.name == "short" && (result.Finish != Truncated || len(result.ToolCalls) != 0) {
					t.Fatal("lost truncation")
				}
				if err != nil && result.Answer != "" {
					t.Fatal("unusable answer exposed")
				}
				if err == nil && result.Answer != "hello" && result.Answer != `{"ok":true}` {
					t.Fatal("wrong text")
				}
				switch tc.name {
				case "absent", "redirect", "large":
					if result.Usage.Input != nil || result.Usage.Output != nil {
						t.Fatal("invented usage")
					}
				default:
					if result.Usage.Input == nil || *result.Usage.Input != 0 || result.Usage.Output == nil || *result.Usage.Output != 2 {
						t.Fatal("missing usage")
					}
				}
				for _, cancel := range []bool{false, true} {
					ctx, stop := context.WithDeadline(t.Context(), time.Unix(1, 0))
					if cancel {
						stop()
						ctx, stop = context.WithCancel(t.Context())
						stop()
					}
					_, err = s.Complete(ctx, "a", r)
					stop()
					if !errors.Is(err, ctx.Err()) || calls.Load() != 1 {
						t.Fatal("ignored context")
					}
				}
			})
		}
	}
}

func TestDestinations(t *testing.T) {
	t.Parallel()
	for _, addr := range []string{"127.0.0.1", "10.0.0.1", "169.254.169.254", "0.0.0.0", "100.64.0.1", "::", "::1", "fc00::1", "fe80::1", "::ffff:127.0.0.1", "2001:db8::1", "64:ff9b::a00:1"} {
		t.Run(addr, func(t *testing.T) {
			ip := netip.MustParseAddr("8.8.8.8")
			dials := 0
			n := network{lookup: func(context.Context, string, string) ([]netip.Addr, error) { return []netip.Addr{ip}, nil }, dial: func(_ context.Context, _, a string) (net.Conn, error) {
				dials++
				if a != "8.8.8.8:443" {
					t.Fatal("unvalidated destination")
				}
				return nil, ErrProvider
			}}
			if _, err := n.connect(t.Context(), "tcp", "model.example:443"); !errors.Is(err, ErrProvider) {
				t.Fatal(err)
			}
			ip = netip.MustParseAddr(addr)
			if _, err := n.connect(t.Context(), "tcp", "model.example:443"); !errors.Is(err, ErrTransport) || dials != 1 {
				t.Fatal("changed DNS bypassed validation")
			}
		})
	}
	for _, url := range []string{"http://example.org", "https://u:p@example.org", "https://example.org?", "https://example.org/#", "https://", "https://[fe80::1%25eth0]"} {
		if validModel(Model{Claude, url, "m"}, false) {
			t.Fatal("invalid endpoint")
		}
	}
}

func TestSchema(t *testing.T) {
	t.Parallel()
	s := Schema{"test", map[string]string{"v": "integer"}}
	for _, v := range []string{`{"v":1.2}`, `{"v":1,"v":2}`, `{"v":1,"x":1}`, `{"v":null}`, `{"v":1}{}`, `[]`, `{}`} {
		if s.matches(v) {
			t.Fatal(v)
		}
	}
	r := sample()
	f := &Script{Steps: []Step{
		{Result: Result{Answer: "{}", Finish: Finished}},
		{Result: Result{Answer: `{"extra":1}`, Finish: Finished}},
	}}
	op := Credentials{Model{OpenAI, "https://operator.example/v1", "test"}, NewSecret("fixture")}
	service, err := New(Config{Operator: &op, Executor: f}, nil, Secret{})
	must(t, err)
	for _, invalid := range []Schema{{"test", map[string]string{"v": "array"}}, {"test", nil}, {"", map[string]string{}}} {
		r.Schema = &invalid
		if _, err := service.Complete(t.Context(), "a", r); !errors.Is(err, ErrInvalid) || len(f.Calls) != 0 {
			t.Fatal(invalid, err)
		}
	}
	r.Schema = &Schema{"empty", map[string]string{}}
	result, err := service.Complete(t.Context(), "a", r)
	if err != nil || result.Answer != "{}" {
		t.Fatal(result, err)
	}
	result, err = service.Complete(t.Context(), "a", r)
	if !errors.Is(err, ErrAnswer) || result.Answer != "" || len(f.Calls) != 2 {
		t.Fatal(result, err)
	}
}

func TestLocalIsolation(t *testing.T) {
	t.Parallel()
	p := emptyDatabase(t)
	must(t, Migrate(t.Context(), p))
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"content":"yes"}}]}`)
	}))
	t.Cleanup(srv.Close)
	op := Credentials{Model{OpenAI, srv.URL, "demo"}, NewSecret("offline")}
	s, err := New(Config{AllowOwn: true, Operator: &op, AllowLocalOperator: true}, Postgres{runtimePool(t, p, 1)}, NewSecret(strings.Repeat("x", 32)))
	must(t, err)
	if _, err = s.Complete(t.Context(), "a", sample()); err != nil {
		t.Fatal(err)
	}
	if err = s.Save(t.Context(), "a", op); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	op.Model.Endpoint = strings.Replace(srv.URL, "http:", "https:", 1)
	must(t, s.Save(t.Context(), "a", op))
	if _, err = s.Complete(t.Context(), "a", sample()); !errors.Is(err, ErrTransport) || hits.Load() != 1 {
		t.Fatal("own request inherited local exception")
	}
}

func TestInterrupted(t *testing.T) {
	t.Parallel()
	for _, p := range []Provider{OpenAI, Claude} {
		for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
			ctx, cancel := context.WithCancel(t.Context())
			n := network{local: true, dial: func(context.Context, string, string) (net.Conn, error) {
				if errors.Is(cause, context.Canceled) {
					cancel()
				}
				return nil, cause
			}}
			_, err := send(ctx, Model{p, "http://127.0.0.1", "test"}, NewSecret("offline"), sample(), "", n)
			cancel()
			if !errors.Is(err, cause) {
				t.Fatalf("expected %v, got %v", cause, err)
			}
		}
	}
}

func TestLocalHTTPResolution(t *testing.T) {
	t.Parallel()
	var lookups, dials atomic.Int32
	n := network{local: true, lookup: func(context.Context, string, string) ([]netip.Addr, error) {
		if lookups.Add(1) == 1 {
			return []netip.Addr{netip.MustParseAddr("10.0.0.1")}, nil
		}
		return []netip.Addr{netip.MustParseAddr("8.8.8.8")}, nil
	}, dial: func(context.Context, string, string) (net.Conn, error) { dials.Add(1); return nil, ErrTransport }}
	for _, scheme := range []string{"http", "http", "https"} {
		_, err := send(t.Context(), Model{Claude, scheme + "://model.example:8443", "test"}, NewSecret("offline"), sample(), "", n)
		if !errors.Is(err, ErrTransport) {
			t.Fatal(err)
		}
	}
	if lookups.Load() != 3 || dials.Load() != 2 {
		t.Fatalf("lookups %d, dials %d", lookups.Load(), dials.Load())
	}
}

func TestPartialUsage(t *testing.T) {
	t.Parallel()
	for _, p := range []Provider{OpenAI, Claude} {
		in, out := "prompt_tokens", "completion_tokens"
		if p == Claude {
			in, out = "input_tokens", "output_tokens"
		}
		for _, bad := range []string{`"unknown"`, "-1", "1.5"} {
			t.Run(string(p)+bad, func(t *testing.T) {
				for _, reverse := range []bool{false, true} {
					a, b := "0", bad
					if reverse {
						a, b = bad, "3"
					}
					body := fmt.Sprintf(`{"usage":{"%s":%s,"%s":%s}}`, in, a, out, b)
					r, err := decode(p, []byte(body))
					if !errors.Is(err, ErrAnswer) {
						t.Fatal(err)
					}
					valid, invalid, want := r.Usage.Input, r.Usage.Output, 0
					if reverse {
						valid, invalid, want = r.Usage.Output, r.Usage.Input, 3
					}
					if valid == nil || *valid != want || invalid != nil {
						t.Fatal("incorrect partial usage")
					}
				}
			})
		}
	}
}

func TestWrappedErrors(t *testing.T) {
	t.Parallel()
	wrap := func(err error) error { return fmt.Errorf("private detail: %w", err) }
	check := func(got, want error) {
		t.Helper()
		if !errors.Is(got, want) || got.Error() != want.Error() {
			t.Fatal("wrong classification or leaked detail")
		}
	}
	for _, want := range []error{ErrInvalid, ErrKey} {
		check(safeStore(t.Context(), wrap(want)), want)
	}
	op := Credentials{Model{Claude, "https://model.example", "test"}, NewSecret("offline")}
	for _, want := range []error{ErrRefused, ErrTransport, context.Canceled} {
		s, err := New(Config{Operator: &op, Executor: &Script{Steps: []Step{{Err: wrap(want)}}}}, nil, Secret{})
		must(t, err)
		_, err = s.Complete(t.Context(), "a", sample())
		check(err, want)
	}
}

func TestToolTurns(t *testing.T) {
	t.Parallel()
	first := ToolCall{ID: "a", Name: "ping", Arguments: json.RawMessage(`{}`)}
	second := ToolCall{ID: "b", Name: "read", Arguments: json.RawMessage(`{"n":9007199254740993}`)}
	steps := []Step{
		{Result: Result{Finish: ToolRequested, ToolCalls: []ToolCall{first}, Usage: Usage{Input: new(0)}}},
		{Result: Result{Finish: ToolRequested, Answer: "more", ToolCalls: []ToolCall{first, second}, Usage: Usage{new(3), new(1)}}},
		{Result: Result{Finish: Finished, Answer: `{"ok":true}`}},
		{Result: Result{Finish: Finished, Answer: `{"ok":1}`, Usage: Usage{Output: new(0)}}},
	}
	for _, p := range []Provider{OpenAI, Claude, "script"} {
		t.Run(string(p), func(t *testing.T) {
			op := Credentials{Model{OpenAI, "https://model.example/v1", "demo"}, NewSecret("offline")}
			script := &Script{Steps: steps}
			cfg := Config{Operator: &op, Executor: script}
			var requests atomic.Int32
			if p != "script" {
				responses := []string{
					`{"choices":[{"finish_reason":"tool_calls","message":{"content":null,"tool_calls":[{"type":"function","id":"a","function":{"name":"ping","arguments":"{}"}}]}}],"usage":{"prompt_tokens":0}}`,
					`{"choices":[{"finish_reason":"tool_calls","message":{"content":"more","tool_calls":[{"type":"function","id":"a","function":{"name":"ping","arguments":"{}"}},{"type":"function","id":"b","function":{"name":"read","arguments":"{\"n\":9007199254740993}"}}]}}],"usage":{"prompt_tokens":3,"completion_tokens":1}}`,
					`{"choices":[{"finish_reason":"stop","message":{"content":"{\"ok\":true}"}}]}`,
					`{"choices":[{"finish_reason":"stop","message":{"content":"{\"ok\":1}"}}],"usage":{"completion_tokens":0}}`,
				}
				if p == Claude {
					responses = []string{
						`{"stop_reason":"tool_use","content":[{"type":"tool_use","id":"a","name":"ping","input":{}}],"usage":{"input_tokens":0}}`,
						`{"stop_reason":"tool_use","content":[{"type":"text","text":"mo"},{"type":"tool_use","id":"a","name":"ping","input":{}},{"type":"text","text":"re"},{"type":"tool_use","id":"b","name":"read","input":{"n":9007199254740993}}],"usage":{"input_tokens":3,"output_tokens":1}}`,
						`{"stop_reason":"end_turn","content":[{"type":"text","text":"{\"ok\":true}"}]}`,
						`{"stop_reason":"end_turn","content":[{"type":"text","text":"{\"ok\":1}"}],"usage":{"output_tokens":0}}`,
					}
				}
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
					i := int(requests.Add(1)) - 1
					if i >= len(responses) {
						t.Error("unexpected attempt")
						return
					}
					var body object
					d := json.NewDecoder(req.Body)
					d.UseNumber()
					if err := d.Decode(&body); err != nil {
						t.Error(err)
						return
					}
					checkReplay(t, p, i, body)
					_, _ = fmt.Fprint(w, responses[i])
				}))
				t.Cleanup(srv.Close)
				op.Model = Model{p, srv.URL, "demo"}
				cfg.Executor = nil
				cfg.AllowLocalOperator = true
			}
			s, err := New(cfg, nil, Secret{})
			must(t, err)
			r := sample()
			r.Schema = &Schema{"answer", map[string]string{"ok": "boolean"}}
			r.Tools = []Tool{{Name: "ping", Description: "Check"}, {Name: "read", Fields: map[string]string{"n": "integer"}}}
			r.Messages = append([]Message{{Role: "system", Content: "rules"}}, r.Messages...)
			for i, step := range steps {
				got, err := s.Complete(t.Context(), "a", r)
				want := step.Result
				if i == 3 {
					if !errors.Is(err, ErrAnswer) {
						t.Fatal(err)
					}
					want.Answer = ""
				} else {
					must(t, err)
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("turn %d got %+v want %+v", i, got, want)
				}
				if got.Finish == ToolRequested {
					r.Messages = append(r.Messages, Message{Role: "assistant", Content: got.Answer, ToolCalls: got.ToolCalls})
					for j := len(got.ToolCalls) - 1; j >= 0; j-- {
						id := got.ToolCalls[j].ID
						r.Messages = append(r.Messages, Message{Role: "tool", ToolCallID: id, Content: "reply " + id})
					}
					if i == 1 {
						r.Tools = nil
						r.Messages = append(r.Messages, Message{Role: "user", Content: "finish"})
					}
				}
			}
			if len(script.Calls)+int(requests.Load()) != len(steps) {
				t.Fatal("wrong attempt count")
			}
		})
	}
}

func checkReplay(t *testing.T, p Provider, i int, body object) {
	t.Helper()
	check := func(key, want string) {
		t.Helper()
		var expected any
		d := json.NewDecoder(strings.NewReader(want))
		d.UseNumber()
		if err := d.Decode(&expected); err != nil {
			t.Error(err)
			return
		}
		if !reflect.DeepEqual(body[key], expected) {
			t.Errorf("%s got %v want %v", key, body[key], expected)
		}
	}
	if i < 2 {
		if p == Claude {
			check("tools", `[{"name":"ping","description":"Check","input_schema":{"type":"object","properties":{},"required":[],"additionalProperties":false}},{"name":"read","description":"","input_schema":{"type":"object","properties":{"n":{"type":"integer"}},"required":["n"],"additionalProperties":false}}]`)
		} else {
			check("tools", `[{"type":"function","function":{"name":"ping","description":"Check","parameters":{"type":"object","properties":{},"required":[],"additionalProperties":false}}},{"type":"function","function":{"name":"read","description":"","parameters":{"type":"object","properties":{"n":{"type":"integer"}},"required":["n"],"additionalProperties":false}}}]`)
		}
		return
	}
	if _, ok := body["tools"]; ok {
		t.Error("unexpected tools")
	}
	if p == Claude {
		check("system", `"rules"`)
		check("messages", `[
 {"role":"user","content":"sentinel-prompt"},
 {"role":"assistant","content":[{"type":"tool_use","name":"ping","id":"a","input":{}}]},
 {"role":"user","content":[{"type":"tool_result","tool_use_id":"a","content":"reply a"}]},
 {"role":"assistant","content":[{"type":"text","text":"more"},{"type":"tool_use","id":"a","name":"ping","input":{}},{"type":"tool_use","id":"b","name":"read","input":{"n":9007199254740993}}]},
 {"role":"user","content":[{"type":"tool_result","tool_use_id":"b","content":"reply b"},{"type":"tool_result","tool_use_id":"a","content":"reply a"},{"type":"text","text":"finish"}]}]`)
	} else {
		check("messages", `[
 {"role":"system","content":"rules"},{"role":"user","content":"sentinel-prompt"},
 {"role":"assistant","content":"","tool_calls":[{"id":"a","type":"function","function":{"name":"ping","arguments":"{}"}}]},
 {"role":"tool","content":"reply a","tool_call_id":"a"},
 {"role":"assistant","content":"more","tool_calls":[{"id":"a","type":"function","function":{"name":"ping","arguments":"{}"}},{"id":"b","type":"function","function":{"name":"read","arguments":"{\"n\":9007199254740993}"}}]},
 {"role":"tool","content":"reply b","tool_call_id":"b"},{"role":"tool","content":"reply a","tool_call_id":"a"},{"role":"user","content":"finish"}]`)
	}
}

func TestInvalidToolHistory(t *testing.T) {
	t.Parallel()
	script := &Script{Steps: []Step{{Result: Result{Finish: Finished, Answer: "unused"}}}}
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { attempts.Add(1) }))
	t.Cleanup(srv.Close)
	op := Credentials{Model{OpenAI, srv.URL, "demo"}, NewSecret("offline")}
	var services []*Service
	for _, exec := range []Executor{nil, script} {
		s, err := New(Config{Operator: &op, AllowLocalOperator: true, Executor: exec}, nil, Secret{})
		must(t, err)
		services = append(services, s)
	}
	user := sample().Messages[0]
	call := ToolCall{ID: "x", Name: "ping", Arguments: json.RawMessage(`{}`)}
	assistant := Message{Role: "assistant", ToolCalls: []ToolCall{call}}
	reply := Message{Role: "tool", ToolCallID: "x", Content: "ok"}
	for name, messages := range map[string][]Message{
		"orphan": {reply}, "missing": {assistant}, "interrupted": {assistant, user, reply},
		"duplicate": {assistant, reply, reply}, "unknown": {assistant, {Role: "tool", Content: "ok", ToolCallID: "y"}},
		"empty":           {assistant, {Role: "tool", ToolCallID: "x", Content: " "}},
		"misplaced":       {{Role: "user", ToolCallID: "x", Content: "ok"}},
		"user calls":      {{Role: "user", ToolCalls: assistant.ToolCalls}, reply},
		"duplicate calls": {{Role: "assistant", ToolCalls: []ToolCall{call, call}}, reply},
		"bad object":      {{Role: "assistant", ToolCalls: []ToolCall{{ID: "x", Name: "ping", Arguments: json.RawMessage(`{}{}`)}}}, reply},
		"bad role":        {{Role: "unknown", Content: "ok"}, user},
		"late system":     {user, {Role: "system", Content: "rules"}, user},
		"assistant end":   {{Role: "assistant", Content: "ok"}},
	} {
		t.Run(name, func(t *testing.T) {
			for _, s := range services {
				if _, err := s.Complete(t.Context(), "a", Request{Messages: messages, MaxTokens: 10}); !errors.Is(err, ErrInvalid) {
					t.Fatal(err)
				}
			}
		})
	}
	for name, tools := range map[string][]Tool{
		"name": {{Name: "bad name"}}, "description": {{Name: "ping", Description: "\xff"}}, "duplicate name": {{Name: "ping"}, {Name: "ping"}},
		"kind": {{Name: "ping", Fields: map[string]string{"x": "array"}}}, "key": {{Name: "ping", Fields: map[string]string{"": "integer"}}},
	} {
		t.Run(name, func(t *testing.T) {
			r := sample()
			r.Tools = tools
			for _, s := range services {
				if _, err := s.Complete(t.Context(), "a", r); !errors.Is(err, ErrInvalid) {
					t.Fatal(err)
				}
			}
		})
	}
	if attempts.Load() != 0 || len(script.Steps) != 1 {
		t.Fatal("invalid request reached provider")
	}
}

func TestUnusableCalls(t *testing.T) {
	t.Parallel()
	good := ToolCall{ID: "x", Name: "ping", Arguments: json.RawMessage(`{}`)}
	calls := []ToolCall{good}
	for _, tc := range []struct {
		name          string
		finish        Finish
		calls         []ToolCall
		failure, want error
	}{
		{"missing", ToolRequested, nil, nil, ErrAnswer},
		{"wrong finish", Finished, calls, nil, ErrAnswer},
		{"blank", ToolRequested, []ToolCall{{" ", "ping", good.Arguments}}, nil, ErrAnswer},
		{"duplicate", ToolRequested, []ToolCall{good, good}, nil, ErrAnswer},
		{"unknown", ToolRequested, []ToolCall{good, {"y", "other", good.Arguments}}, nil, ErrAnswer},
		{"array", ToolRequested, []ToolCall{{"x", "ping", json.RawMessage(`[]`)}}, nil, ErrAnswer},
		{"malformed", ToolRequested, []ToolCall{{"x", "ping", json.RawMessage(`{`)}}, nil, ErrAnswer},
		{"refused", Refused, calls, nil, ErrRefused},
		{"truncated", Truncated, calls, nil, ErrTruncated},
		{"executor", ToolRequested, calls, errors.New("private"), ErrProvider},
	} {
		t.Run(tc.name, func(t *testing.T) {
			op := Credentials{Model{Claude, "https://model.example", "demo"}, NewSecret("offline")}
			script := &Script{Steps: []Step{{Result: Result{Answer: "private", Finish: tc.finish, ToolCalls: tc.calls, Usage: Usage{Input: new(4)}}, Err: tc.failure}}}
			s, err := New(Config{Operator: &op, Executor: script}, nil, Secret{})
			must(t, err)
			r := sample()
			r.Tools = []Tool{{Name: "ping"}}
			got, err := s.Complete(t.Context(), "a", r)
			if !errors.Is(err, tc.want) || got.Answer != "" || got.ToolCalls != nil || got.Usage.Input == nil || *got.Usage.Input != 4 || got.Usage.Output != nil || strings.Contains(err.Error(), "private") {
				t.Fatal("incorrect failure", err)
			}
		})
	}
}

func TestMalformedWireCalls(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		p    Provider
		body string
	}{
		{"unsupported", OpenAI, `{"choices":[{"finish_reason":"tool_calls","message":{"content":"private","tool_calls":[{"id":"x","type":"custom","function":{"name":"ping","arguments":"{}"}}]}}],"usage":{"completion_tokens":2}}`},
		{"object", OpenAI, `{"choices":[{"finish_reason":"tool_calls","message":{"tool_calls":[{"id":"x","type":"function","function":{"name":"ping","arguments":{}}}]}}],"usage":{"completion_tokens":2}}`},
		{"block", Claude, `{"stop_reason":"tool_use","content":[{"type":"tool_use","id":"x","name":"ping","input":{}},{"type":"other"}],"usage":{"output_tokens":2}}`},
		{"invalid UTF-8", Claude, `{"stop_reason":"tool_use","content":[{"type":"tool_use","id":"` + "\xff" + `","name":"ping","input":{}}],"usage":{"output_tokens":2}}`},
		{"null", Claude, `{"stop_reason":"tool_use","content":[{"type":"tool_use","id":"x","name":"ping","input":null}],"usage":{"output_tokens":2}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = fmt.Fprint(w, tc.body) }))
			t.Cleanup(srv.Close)
			op := Credentials{Model{tc.p, srv.URL, "demo"}, NewSecret("offline")}
			s, err := New(Config{Operator: &op, AllowLocalOperator: true}, nil, Secret{})
			must(t, err)
			r := sample()
			r.Tools = []Tool{{Name: "ping"}}
			got, err := s.Complete(t.Context(), "a", r)
			if !errors.Is(err, ErrAnswer) || got.Answer != "" || got.ToolCalls != nil || got.Usage.Input != nil || got.Usage.Output == nil || *got.Usage.Output != 2 {
				t.Fatal("incorrect failure", err)
			}
		})
	}
}

func TestCapabilityHTTP(t *testing.T) {
	t.Parallel()
	const schema = `{"type":"object","properties":{"value":{"type":"integer"}},"required":["value"],"additionalProperties":false}`
	const format = `"response_format":{"type":"json_schema","json_schema":{"name":"sample","strict":true,"schema":` + schema + `}}`
	const config = `"output_config":{"format":{"type":"json_schema","schema":` + schema + `}}`
	const function = `"name":"record_value","description":"Record an integer.",`
	const tools = `"tools":[{"type":"function","function":{` + function + `"parameters":` + schema + `}}]`
	const claudeTools = `"tools":[{` + function + `"input_schema":` + schema + `}]`
	const rejection = `"error":{"type":"invalid_request_error","code":"unsupported_parameter","param":"tools","message":"marker"}`
	for _, tc := range []struct {
		name     string
		provider Provider
		feature  Capability
		code     int
		response string
		status   CapabilityStatus
		want     error
	}{
		{"schema", OpenAI, CapabilityJSONSchema, 200, `"choices":[{"finish_reason":"stop","message":{"content":"{\"value\":7}"}}]`, Supported, nil},
		{"tool", OpenAI, CapabilityTools, 200, `"choices":[{"finish_reason":"tool_calls","message":{"tool_calls":[{"id":"marker","type":"function","function":{"name":"record_value","arguments":"{\"value\":7}"}}]}}]`, Supported, nil},
		{"claude schema", Claude, CapabilityJSONSchema, 200, `"stop_reason":"end_turn","content":[{"type":"thinking","thinking":"marker"},{"type":"text","text":"{\"value\":7}"}]`, Supported, nil},
		{"claude tool", Claude, CapabilityTools, 200, `"stop_reason":"tool_use","content":[{"type":"redacted_thinking","data":"marker"},{"type":"tool_use","id":"marker","name":"record_value","input":{"value":7}}]`, Supported, nil},
		{"unsupported tools", OpenAI, CapabilityTools, 400, rejection, Unsupported, ErrProvider},
		{"unsupported schema", OpenAI, CapabilityJSONSchema, 400, `"error":{"type":"invalid_request_error","code":"unsupported_value","param":"response_format.type"}`, Unsupported, ErrProvider},
		{"other parameter", OpenAI, CapabilityJSONSchema, 400, rejection, Inconclusive, ErrProvider},
		{"unknown code", OpenAI, CapabilityTools, 400, `"error":{"type":"invalid_request_error","code":"other","param":"tools","message":"tools unsupported"}`, Inconclusive, ErrProvider},
		{"auth", OpenAI, CapabilityTools, 401, rejection, Inconclusive, ErrProvider},
		{"rate", OpenAI, CapabilityTools, 429, rejection, Inconclusive, ErrProvider},
		{"generic", Claude, CapabilityTools, 400, `"error":{"type":"invalid_request_error","message":"tools unsupported"}`, Inconclusive, ErrProvider},
		{"malformed", OpenAI, CapabilityJSONSchema, 200, `"choices":"marker"`, Inconclusive, ErrAnswer},
		{"refusal", Claude, CapabilityJSONSchema, 200, `"stop_reason":"refusal","content":"marker"`, Inconclusive, ErrRefused},
		{"partial", OpenAI, CapabilityTools, 200, `"choices":[{"finish_reason":"length","message":{"content":"marker"}}]`, Inconclusive, ErrTruncated},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			prompt := "Return a JSON object with only the integer field value set to 7."
			option, limit, requested, effective := format, "max_completion_tokens", 0, 1024
			usage := `"usage":{"prompt_tokens":0,"completion_tokens":9}`
			if tc.feature == CapabilityTools {
				prompt = "Call record_value exactly once with the integer value 7."
				option, requested, effective = tools, 315, 315
			}
			if tc.provider == Claude {
				limit = "max_tokens"
				option = config
				if tc.feature == CapabilityTools {
					option = claudeTools
				}
				usage = `"usage":{"input_tokens":0}`
			}
			effort := "none"
			if tc.provider == Claude {
				effort = "high"
				option = strings.Replace(option, `"output_config":{`, `"output_config":{"effort":"high",`, 1)
				if tc.feature == CapabilityTools {
					option += `,"output_config":{"effort":"high"}`
				}
			} else {
				option += `,"reasoning_effort":"none"`
			}
			var expected object
			must(t, json.Unmarshal([]byte(fmt.Sprintf(`{"model":"demo","messages":[{"role":"user","content":%q}],%q:%d,%s}`, prompt, limit, effective, option)), &expected))
			var calls atomic.Int32
			var size atomic.Int64
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				size.Store(r.ContentLength)
				if _, ok := r.Header["Authorization"]; ok {
					t.Error("unexpected authorization")
				}
				var got object
				if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&got) != nil || !reflect.DeepEqual(got, expected) {
					t.Error("unexpected capability payload")
				}
				w.WriteHeader(tc.code)
				_, _ = fmt.Fprintf(w, "{%s,%s}", usage, tc.response)
			}))
			t.Cleanup(srv.Close)
			n := int64(10000)
			l := &ledger{}
			if tc.status == Unsupported {
				l.settleErr = ErrSettlementConflict
			}
			op := Credentials{Model{tc.provider, srv.URL + "/v1", "demo"}, NewSecret("marker")}
			if tc.provider == OpenAI {
				op.Key = Secret{}
			}
			s, err := NewWithAdmission(Config{Operator: &op, OperatorReasoningEffort: effort, AllowLocalOperator: true}, nil, Secret{}, Admission{Store: l, OperatorLimit: &n})
			must(t, err)
			d, err := s.CheckCapability(t.Context(), "a", tc.feature, requested)
			var wantReason DiagnosticReason
			switch tc.status {
			case Supported:
				wantReason = ""
			case Inconclusive:
				wantReason = ReasonUnclear
			case Unsupported:
				wantReason = ReasonFeatureUnsupported
			}
			if d.Reason != wantReason {
				t.Fatal(d.Reason)
			}
			if tc.status == Unsupported && (!errors.Is(err, ErrAccounting) || !errors.Is(err, ErrSettlementConflict)) {
				t.Fatal(err)
			}
			if !errors.Is(err, tc.want) || d.Status != tc.status || d.Capability != tc.feature || d.Provider != tc.provider || d.Source != Operator || d.ReservationID != "hold" || calls.Load() != 1 || l.estimate != size.Load()+int64(effective) {
				t.Fatal(d, err, l.estimate)
			}
			if d.Usage.Input == nil || *d.Usage.Input != 0 || strings.Contains(fmt.Sprintf("%+v %v", d, err), "marker") {
				t.Fatal(d, err)
			}
			if tc.provider == Claude {
				if d.Usage.Output != nil || l.settlements != 0 {
					t.Fatal(d)
				}
			} else if d.Usage.Output == nil || *d.Usage.Output != 9 || l.settlements != 1 {
				t.Fatal(d)
			}
		})
	}
}

func TestProviderReasons(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		status     int
		kind, code string
		want       DiagnosticReason
	}{
		{"authentication", 401, "authentication_error", "", ReasonKeyRefused},
		{"key", 401, "invalid_request_error", "invalid_api_key", ReasonKeyRefused},
		{"model", 404, "invalid_request_error", "model_not_found", ReasonModelUnknown},
		{"route", 404, "", "", ReasonUnclear},
		{"rate", 429, "", "", ReasonProviderLimit},
		{"quota", 403, "insufficient_quota", "insufficient_quota", ReasonProviderLimit},
		{"conflict", 401, "invalid_request_error", "model_not_found", ReasonUnclear},
		{"type conflict", 429, "authentication_error", "rate_limit_exceeded", ReasonUnclear},
		{"ambiguous", 400, "invalid_request_error", "", ReasonUnclear},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = fmt.Fprintf(w, `{"error":{"type":%q,"code":%q,"message":"marker model_not_found"},"usage":{"prompt_tokens":3,"completion_tokens":0}}`, tc.kind, tc.code)
			}))
			t.Cleanup(srv.Close)
			op := Credentials{Model: Model{OpenAI, srv.URL, "marker"}}
			limit := int64(5000)
			s, err := NewWithAdmission(Config{Operator: &op, AllowLocalOperator: true}, nil, Secret{}, Admission{Store: &ledger{settleErr: errors.New("marker")}, OperatorLimit: &limit})
			must(t, err)
			d, err := s.CheckCapability(t.Context(), "a", CapabilityTools, 0)
			if !errors.Is(err, ErrProvider) || !errors.Is(err, ErrAccounting) || d.Reason != tc.want || d.Status != Inconclusive || !d.Usage.complete() || d.ReservationID != "hold" || strings.Contains(fmt.Sprint(err, d), "marker") {
				t.Fatal(d, err)
			}
		})
	}
}

func TestConnectionEvidence(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		local, own bool
		source     Source
		ips        []string
		dial       bool
	}{
		{"operator only", true, false, Own, []string{"127.0.0.1"}, false},
		{"own only", false, true, Operator, []string{"10.0.0.1"}, false},
		{"private", false, true, Own, []string{"10.0.0.1"}, true},
		{"loopback", false, true, Own, []string{"127.0.0.1"}, true},
		{"mixed", true, true, Own, []string{"10.0.0.1", "169.254.169.254"}, false},
		{"mixed public", false, false, Own, []string{"8.8.8.8", "127.0.0.1"}, false},
		{"dns", false, false, Own, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, err := New(Config{AllowOwn: true, AllowLocalOperator: tc.local, AllowLocalOwn: tc.own, Operator: capabilityOperator(), OperatorReasoningEffort: "high"}, &countedStore{}, NewSecret(strings.Repeat("x", 32)))
			must(t, err)
			effort, n := s.options(tc.source)
			if (effort == "high") != (tc.source == Operator) {
				t.Fatal("effort crossed sources")
			}
			n.lookup = func(context.Context, string, string) ([]netip.Addr, error) {
				if tc.ips == nil {
					return nil, errors.New("marker")
				}
				var ips []netip.Addr
				for _, ip := range tc.ips {
					ips = append(ips, netip.MustParseAddr(ip))
				}
				return ips, nil
			}
			var called atomic.Bool
			n.dial = func(context.Context, string, string) (net.Conn, error) {
				called.Store(true)
				return nil, errors.New("marker")
			}
			_, reason, err := s.execute(t.Context(), Choice{capabilityOperator().Model, tc.source}, NewSecret("marker"), sample(), effort, n)
			if !errors.Is(err, ErrTransport) || called.Load() != tc.dial || (reason == ReasonUnreachable) != (tc.dial || tc.ips == nil) || strings.Contains(fmt.Sprint(err), "marker") {
				t.Fatal(reason, err)
			}
		})
	}
}

func TestOwnLocalChecks(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	p := emptyDatabase(t)
	must(t, Migrate(ctx, p))
	db := Postgres{runtimePool(t, p, 2)}
	// An HTTP listener observes TCP connections without accepting a TLS request.
	var connections atomic.Int32
	srv := httptest.NewUnstartedServer(http.NotFoundHandler())
	srv.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			connections.Add(1)
		}
	}
	srv.Start()
	t.Cleanup(srv.Close)
	for _, allow := range []bool{false, true} {
		s, err := New(Config{AllowOwn: true, AllowLocalOwn: allow, AllowLocalOperator: !allow}, db, NewSecret(strings.Repeat("x", 32)))
		must(t, err)
		c := Credentials{Model{OpenAI, srv.URL, "demo"}, NewSecret("offline")}
		if _, err = s.CheckOwnCapability(ctx, "a", c, CapabilityTools, 0); !errors.Is(err, ErrInvalid) {
			t.Fatal(err)
		}
		c.Model.Endpoint = strings.Replace(srv.URL, "http:", "https:", 1)
		must(t, s.Save(ctx, "a", c))
		if _, err = s.Complete(ctx, "a", sample()); !errors.Is(err, ErrTransport) {
			t.Fatal(err)
		}
		check := func(d Diagnostic, err error) {
			t.Helper()
			var want DiagnosticReason
			if allow {
				want = ReasonUnclear
			}
			if !errors.Is(err, ErrTransport) || d.Source != Own || d.Reason != want {
				t.Fatal(d, err)
			}
		}
		check(s.CheckCapability(ctx, "a", CapabilityJSONSchema, 0))
		check(s.CheckOwnCapability(ctx, "a", c, CapabilityTools, 0))
		if connections.Load() != map[bool]int32{false: 0, true: 3}[allow] {
			t.Fatal("unexpected connection count", connections.Load())
		}
	}
}

func TestConnectionDeadlines(t *testing.T) {
	t.Parallel()
	expired, cancel := context.WithDeadline(t.Context(), time.Time{})
	t.Cleanup(cancel)
	for _, tc := range []struct {
		name string
		ctx  context.Context
		want DiagnosticReason
	}{
		{"dial", t.Context(), ReasonUnreachable},
		{"dns", t.Context(), ReasonUnreachable},
		{"caller", expired, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			timeout := fmt.Errorf("marker: %w", context.DeadlineExceeded)
			n := network{
				lookup: func(context.Context, string, string) ([]netip.Addr, error) {
					if tc.name == "dns" {
						return nil, timeout
					}
					return []netip.Addr{netip.MustParseAddr("8.8.8.8")}, nil
				},
				dial: func(context.Context, string, string) (net.Conn, error) {
					return nil, timeout
				},
			}
			op := capabilityOperator()
			s, err := New(Config{Operator: op}, nil, Secret{})
			must(t, err)
			_, reason, err := s.execute(tc.ctx, Choice{op.Model, Operator}, op.Key, sample(), "", n)
			if !errors.Is(err, context.DeadlineExceeded) || reason != tc.want || strings.Contains(fmt.Sprint(err), "marker") {
				t.Fatal(reason, err)
			}
		})
	}
}

func TestCachedInput(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		p      Provider
		fields string
		want   int
	}{
		{Claude, `"input_tokens":5`, 5},
		{Claude, `"input_tokens":5,"cache_creation_input_tokens":13`, 18},
		{Claude, `"input_tokens":5,"cache_read_input_tokens":29`, 34},
		{Claude, `"cache_read_input_tokens":29`, -1},
		{Claude, `"input_tokens":-1,"cache_read_input_tokens":29`, -1},
		{Claude, `"input_tokens":5,"cache_creation_input_tokens":"13"`, -1},
		{Claude, `"input_tokens":5,"cache_read_input_tokens":-1`, -1},
		{Claude, `"input_tokens":1,"cache_creation_input_tokens":1,"cache_read_input_tokens":9223372036854775806`, -1},
		{OpenAI, `"prompt_tokens":5,"cache_read_input_tokens":29`, 5},
	} {
		r, err := decode(tc.p, []byte(`{"usage":{`+tc.fields+`,"output_tokens":2,"completion_tokens":2}}`))
		if !errors.Is(err, ErrAnswer) || r.Usage.Output == nil || *r.Usage.Output != 2 {
			t.Fatal(tc.fields, err)
		}
		got := -1
		if r.Usage.Input != nil {
			got = *r.Usage.Input
		}
		if got != tc.want {
			t.Errorf("%s: input %d, want %d", tc.fields, got, tc.want)
		}
	}
}
