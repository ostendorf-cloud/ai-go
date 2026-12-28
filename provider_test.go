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
				r := sample()
				r.Messages = append([]Message{{"system", "instructions"}}, r.Messages...)
				if tc.name == "schema" || tc.name == "mismatch" {
					r.Schema = &Schema{"data", map[string]string{"ok": "boolean"}}
				}
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
					calls.Add(1)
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
				s, err := New(Config{Operator: &op, AllowLocalOperator: true}, nil, Secret{})
				must(t, err)
				result, err := s.Complete(t.Context(), "a", r)
				if !errors.Is(err, tc.want) || calls.Load() != 1 || strings.Contains(fmt.Sprint(err, result), "sentinel") {
					t.Fatalf("unexpected result class %v", err)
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
	r.Schema = &Schema{"test", map[string]string{"v": "array"}}
	if r.valid() {
		t.Fatal("unsupported schema")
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
			_, err := send(ctx, Model{p, "http://127.0.0.1", "test"}, NewSecret("offline"), sample(), n)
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
		_, err := send(t.Context(), Model{Claude, scheme + "://model.example:8443", "test"}, NewSecret("offline"), sample(), n)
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
