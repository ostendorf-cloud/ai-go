// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func capabilityOperator() *Credentials {
	return &Credentials{Model{OpenAI, "https://marker.example/v1", "marker"}, NewSecret("marker")}
}

func TestCapabilityResults(t *testing.T) {
	t.Parallel()
	tool := func(name, args string) Result {
		return Result{Finish: ToolRequested, ToolCalls: []ToolCall{{ID: "marker", Name: name, Arguments: json.RawMessage(args)}}}
	}
	multiple := tool("record_value", `{"value":7}`)
	multiple.ToolCalls = append(multiple.ToolCalls, ToolCall{"second", "record_value", json.RawMessage(`{"value":7}`)})
	for _, tc := range []struct {
		name               string
		feature            Capability
		result             Result
		failure, errorWant error
	}{
		{"formatted", CapabilityJSONSchema, Result{Finish: Finished, Answer: ` { "value" : 7 } `}, nil, nil},
		{"wrong", CapabilityJSONSchema, Result{Finish: Finished, Answer: `{"value":6}`}, nil, ErrAnswer},
		{"malformed", CapabilityJSONSchema, Result{Finish: Finished, Answer: "marker"}, nil, ErrAnswer},
		{"wrong tool", CapabilityTools, tool("marker", `{"value":7}`), nil, ErrAnswer},
		{"wrong argument", CapabilityTools, tool("record_value", `{"value":8}`), nil, ErrAnswer},
		{"extra field", CapabilityTools, tool("record_value", `{"value":7,"marker":true}`), nil, ErrAnswer},
		{"multiple", CapabilityTools, multiple, nil, ErrAnswer},
		{"missing", CapabilityTools, Result{Finish: Finished, Answer: "marker"}, nil, ErrAnswer},
		{"refused", CapabilityTools, Result{Finish: Refused, Answer: "marker"}, nil, ErrRefused},
		{"short", CapabilityJSONSchema, Result{Finish: Truncated, Answer: "marker"}, nil, ErrTruncated},
		{"private", CapabilityTools, Result{}, errors.New("marker"), ErrProvider},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			zero, n := 0, int64(5000)
			r := tc.result
			r.Usage = Usage{&zero, &zero}
			script := &Script{Steps: []Step{{r, tc.failure}}}
			l := &ledger{settleErr: errors.New("marker")}
			s, err := NewWithAdmission(Config{Operator: capabilityOperator(), Executor: script}, nil, Secret{}, Admission{OperatorLimit: &n, Store: l})
			must(t, err)
			d, err := s.CheckCapability(t.Context(), "a", tc.feature, 0)
			want := Inconclusive
			if tc.errorWant == nil {
				want = Supported
			} else if !errors.Is(err, tc.errorWant) {
				t.Fatal(err)
			}
			if d.Status != want || !errors.Is(err, ErrAccounting) || d.ReservationID != "hold" || d.Usage != r.Usage || l.settlements != 1 || len(script.Calls) != 1 || strings.Contains(fmt.Sprintf("%+v %v", d, err), "marker") {
				t.Fatal(d, err)
			}
		})
	}
}

func TestCapabilityPreflight(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	expired, stop := context.WithDeadline(ctx, time.Time{})
	t.Cleanup(stop)
	n := int64(1000)
	for _, tc := range []struct {
		name     string
		ctx      context.Context
		feature  Capability
		limit    int
		operator *Credentials
		policy   Admission
		want     error
	}{
		{"unknown", ctx, "marker", 0, capabilityOperator(), Admission{}, ErrInvalid},
		{"negative", ctx, CapabilityTools, -1, capabilityOperator(), Admission{}, ErrInvalid},
		{"missing", ctx, CapabilityTools, 1, nil, Admission{}, ErrNoModel},
		{"cancel", canceled, CapabilityTools, 0, capabilityOperator(), Admission{}, context.Canceled},
		{"deadline", expired, CapabilityTools, 0, capabilityOperator(), Admission{}, context.DeadlineExceeded},
		{"denied", ctx, CapabilityTools, 0, capabilityOperator(), Admission{OperatorSubjects: []string{}}, ErrOperatorDenied},
		{"budget", ctx, CapabilityTools, 0, capabilityOperator(), Admission{OperatorLimit: &n, Store: &ledger{reserveErr: ErrOperatorLimit}}, ErrOperatorLimit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := &Script{}
			s, err := NewWithAdmission(Config{Operator: tc.operator, Executor: f}, nil, Secret{}, tc.policy)
			must(t, err)
			d, err := s.CheckCapability(tc.ctx, "a", tc.feature, tc.limit)
			if !errors.Is(err, tc.want) || d.Status != Inconclusive || len(f.Calls) != 0 || strings.Contains(fmt.Sprint(d), "marker") {
				t.Fatal(d, err)
			}
		})
	}
}

type countedStore struct {
	Store
	reads int
}

func (s *countedStore) Read(ctx context.Context, id string) (*Record, error) {
	s.reads++
	return s.Store.Read(ctx, id)
}

func TestCapabilitySelection(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	p := emptyDatabase(t)
	must(t, Migrate(ctx, p))
	db := Postgres{runtimePool(t, p, 2)}
	store := &countedStore{Store: db}
	script := &Script{Steps: []Step{{Err: ErrTransport}, {Result: Result{Finish: Finished, Answer: `{"value":7}`}}}}
	s, err := New(Config{AllowOwn: true, Operator: capabilityOperator(), Executor: script}, store, NewSecret(strings.Repeat("x", 32)))
	must(t, err)
	must(t, s.Save(ctx, "a", Credentials{Model{Claude, "https://127.0.0.1/v1", "demo"}, NewSecret("fixture")}))
	d, err := s.CheckCapability(ctx, "a", CapabilityTools, 0)
	if !errors.Is(err, ErrTransport) || d.Source != Own || d.Provider != Claude || store.reads != 1 || len(script.Calls) != 1 {
		t.Fatal(d, err)
	}
	local, err := New(Config{AllowOwn: true, AllowLocalOperator: true}, store, NewSecret(strings.Repeat("x", 32)))
	must(t, err)
	if _, err = local.CheckCapability(ctx, "a", CapabilityTools, 0); !errors.Is(err, ErrTransport) {
		t.Fatal(err)
	}
	zero := int64(0)
	limited, err := NewWithAdmission(Config{AllowOwn: true, Operator: capabilityOperator(), Executor: script}, db, NewSecret(strings.Repeat("x", 32)), Admission{OwnLimit: &zero, InstallationLimit: &zero, Store: db})
	must(t, err)
	d, err = limited.CheckCapability(ctx, "a", CapabilityTools, 0)
	if !errors.Is(err, ErrOwnLimit) || d.Source != Own || len(script.Calls) != 1 {
		t.Fatal(d, err)
	}
	must(t, s.Remove(ctx, "a"))
	d, err = limited.CheckCapability(ctx, "a", CapabilityTools, 0)
	if !errors.Is(err, ErrInstallationLimit) || d.Source != Operator || len(script.Calls) != 1 {
		t.Fatal(d, err)
	}
	d, err = s.CheckCapability(ctx, "a", CapabilityJSONSchema, 0)
	if err != nil || d.Source != Operator || d.Provider != OpenAI || store.reads != 3 || len(script.Calls) != 2 {
		t.Fatal(d, err)
	}
}
