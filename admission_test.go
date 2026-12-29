// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type ledger struct {
	settled               Usage
	own                   bool
	uncertain             bool
	estimate              int64
	limits                Limits
	settlements           int
	reserveErr, settleErr error
}

func (l *ledger) Reserve(_ context.Context, id string, src Source, n int64, limits Limits) (string, error) {
	if id != "a" || !l.own && src != Operator || l.own && src != Own {
		return "", ErrInvalid
	}
	l.estimate, l.limits = n, limits
	if l.reserveErr != nil && !l.uncertain {
		return "", l.reserveErr
	}
	return "hold", l.reserveErr
}

func (l *ledger) Settle(_ context.Context, id, receipt string, u Usage) error {
	if id != "a" || receipt != "hold" || !u.complete() {
		return ErrInvalid
	}
	l.settlements++
	l.settled = u
	return l.settleErr
}

func TestAdmission(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	f := &Script{Steps: []Step{{Result: Result{Answer: "ok", Finish: Finished}}}}
	c := Config{Operator: &Credentials{Model{OpenAI, "https://example.org/v1", "test"}, NewSecret("fixture")}, Executor: f}
	l := &ledger{}
	n, negative := int64(1000), int64(-1)
	for _, a := range []Admission{{OperatorSubjects: []string{" a"}}, {OwnLimit: &negative, Store: l}, {OperatorLimit: &negative, Store: l}, {InstallationLimit: &negative, Store: l}, {OwnLimit: &n}, {OperatorLimit: &n}, {InstallationLimit: &n}} {
		if _, err := NewWithAdmission(c, nil, Secret{}, a); !errors.Is(err, ErrInvalid) {
			t.Fatal(err)
		}
	}
	for _, ids := range [][]string{{}, {"A"}, {"aa"}} {
		s, err := NewWithAdmission(c, nil, Secret{}, Admission{OperatorSubjects: ids})
		must(t, err)
		_, err = s.Resolve(ctx, "a")
		must(t, err)
		if _, err = s.Complete(ctx, "a", sample()); !errors.Is(err, ErrOperatorDenied) {
			t.Fatal(err)
		}
	}
	ids := []string{"a"}
	s, err := NewWithAdmission(c, nil, Secret{}, Admission{OperatorSubjects: ids, InstallationLimit: &n, OperatorLimit: &n, Store: l})
	must(t, err)
	ids[0] = "b"
	n = 0
	r := sample()
	r.MaxTokens = math.MaxInt
	if _, err = s.Complete(ctx, "a", r); !errors.Is(err, ErrAccounting) || l.estimate != 0 {
		t.Fatal(err)
	}
	for _, want := range []error{ErrOperatorLimit, ErrInstallationLimit, ErrAccounting} {
		l.reserveErr = want
		if errors.Is(want, ErrAccounting) {
			l.reserveErr = errors.New("private")
		}
		if _, id, err := s.CompleteWithReservation(ctx, "a", sample()); !errors.Is(err, want) || id != "" || len(f.Calls) != 0 {
			t.Fatal(id, err)
		}
	}
	if *l.limits.Subject != 1000 || *l.limits.Installation != 1000 {
		t.Fatal("limits changed")
	}
	s, err = NewWithAdmission(c, nil, Secret{}, Admission{OperatorSubjects: []string{"a"}})
	must(t, err)
	if _, id, err := s.CompleteWithReservation(ctx, "a", sample()); err != nil || id != "" || len(f.Calls) != 1 {
		t.Fatal(id, err)
	}
}

func TestUnconfirmedReservation(t *testing.T) {
	t.Parallel()
	f := &Script{Steps: []Step{{Result: Result{Answer: "ok", Finish: Finished}}}}
	c := Config{Operator: &Credentials{Model{OpenAI, "https://example.org/v1", "test"}, NewSecret("fixture")}, Executor: f}
	l := &ledger{uncertain: true, reserveErr: errors.New("private")}
	n := int64(1000)
	s, err := NewWithAdmission(c, nil, Secret{}, Admission{OperatorLimit: &n, Store: l})
	must(t, err)
	_, id, err := s.CompleteWithReservation(t.Context(), "a", sample())
	if !errors.Is(err, ErrAccounting) || err.Error() != ErrAccounting.Error() || id != "hold" || len(f.Calls) != 0 || l.settlements != 0 {
		t.Fatalf("reservation %q, error %v, calls %d, settlements %d", id, err, len(f.Calls), l.settlements)
	}
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
		l.reserveErr = fmt.Errorf("private: %w", cause)
		_, receipt, e := s.CompleteWithReservation(t.Context(), "a", sample())
		if receipt != "hold" || !errors.Is(e, ErrAccounting) || !errors.Is(e, cause) || strings.Contains(e.Error(), "private") || len(f.Calls) != 0 {
			t.Fatal(receipt, e)
		}
	}
	zero := 0
	must(t, l.Settle(t.Context(), "a", id, Usage{&zero, &zero}))
	if l.settlements != 1 || len(f.Calls) != 0 {
		t.Fatal("expected only a zero usage settlement")
	}
}

func TestSettlement(t *testing.T) {
	t.Parallel()
	zero, bad, n := 0, -1, int64(500)
	for _, tc := range []struct {
		name     string
		usage    Usage
		failure  error
		attempts int
	}{
		{"partial", Usage{Input: &zero}, nil, 0},
		{"negative", Usage{&zero, &bad}, nil, 0},
		{"transport", Usage{}, ErrTransport, 0},
		{"cancel", Usage{}, context.Canceled, 0},
		{"zero", Usage{&zero, &zero}, nil, 1},
		{"provider", Usage{&zero, &zero}, ErrProvider, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := &ledger{settleErr: fmt.Errorf("private: %w", context.DeadlineExceeded)}
			f := &Script{Steps: []Step{{Result{Answer: "ok", Finish: Finished, Usage: tc.usage}, tc.failure}}}
			c := Config{Operator: &Credentials{Model{OpenAI, "https://example.org/v1", "test"}, NewSecret("fixture")}, Executor: f}
			s, err := NewWithAdmission(c, nil, Secret{}, Admission{OperatorLimit: &n, Store: l})
			must(t, err)
			result, id, err := s.CompleteWithReservation(t.Context(), "a", sample())
			if id != "hold" || l.settlements != tc.attempts || errors.Is(err, ErrAccounting) != (tc.attempts == 1) || tc.failure != nil && !errors.Is(err, tc.failure) || tc.failure == nil && result.Answer != "ok" || result.Usage != tc.usage {
				t.Fatal(id, err)
			}
			if tc.attempts == 1 && (!errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "private")) {
				t.Fatal(err)
			}
			l.settleErr = nil
			must(t, l.Settle(t.Context(), "a", id, Usage{&zero, &zero}))
			if len(f.Calls) != 1 {
				t.Fatal("replayed")
			}
		})
	}
}

func TestDraftEstimate(t *testing.T) {
	t.Parallel()
	limit := int64(5000)
	tokens := 3
	step := Step{Result: Result{Answer: `{"value":7}`, Finish: Finished, Usage: Usage{Input: &tokens}}}
	f := &Script{Steps: []Step{step, step}}
	l := &ledger{}
	op := capabilityOperator()
	reference, err := NewWithAdmission(Config{Operator: op, Executor: f}, nil, Secret{}, Admission{Store: l, OperatorLimit: &limit})
	must(t, err)
	_, err = reference.CheckCapability(t.Context(), "a", CapabilityJSONSchema, 1024)
	must(t, err)
	own := &ledger{own: true}
	s, err := NewWithAdmission(Config{Operator: op, OperatorReasoningEffort: "high", AllowOwn: true, Executor: f}, &countedStore{}, NewSecret(strings.Repeat("x", 32)), Admission{Store: own, OwnLimit: &limit})
	must(t, err)
	d, err := s.CheckOwnCapability(t.Context(), "a", *op, CapabilityJSONSchema, 0)
	must(t, err)
	if own.estimate != l.estimate || own.limits.Installation != nil || own.limits.Subject == nil || *own.limits.Subject != limit || own.settlements != 0 || d.ReservationID != "hold" || d.Usage.Input == nil || d.Usage.Output != nil || d.Status != Supported {
		t.Fatal("draft budget or open hold changed", d)
	}
}

func TestClaudeSettlement(t *testing.T) {
	t.Parallel()
	for _, read := range []string{"29", "null"} {
		t.Run(read, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = fmt.Fprintf(w, `{"stop_reason":"end_turn","content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":5,"cache_creation_input_tokens":13,"cache_read_input_tokens":%s,"output_tokens":2}}`, read)
			}))
			t.Cleanup(srv.Close)
			op := Credentials{Model{Claude, srv.URL + "/v1", "demo"}, NewSecret("fixture")}
			l, n := &ledger{}, int64(10000)
			s, err := NewWithAdmission(Config{Operator: &op, AllowLocalOperator: true}, nil, Secret{}, Admission{Store: l, OperatorLimit: &n})
			must(t, err)
			r, id, err := s.CompleteWithReservation(t.Context(), "a", sample())
			must(t, err)
			if id != "hold" || r.Usage.Output == nil || *r.Usage.Output != 2 {
				t.Fatal("missing receipt or output")
			}
			if read == "null" {
				if r.Usage.Input != nil || l.settlements != 0 {
					t.Fatal("settled incomplete usage")
				}
				return
			}
			if l.settlements != 1 || !l.settled.complete() || !r.Usage.complete() {
				t.Fatal("missing usage")
			}
			for _, u := range []Usage{r.Usage, l.settled} {
				if *u.Input != 47 || *u.Output != 2 {
					t.Fatalf("usage %d/%d", *u.Input, *u.Output)
				}
			}
		})
	}
}
