// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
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

func TestOwnDraft(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	p := emptyDatabase(t)
	must(t, Migrate(ctx, p))
	db := Postgres{runtimePool(t, p, 2)}
	store := &countedStore{Store: db}
	key := NewSecret(strings.Repeat("x", 32))
	draft := Credentials{Model{OpenAI, "https://demo.example", "draft"}, NewSecret("replacement")}
	zero, limit := int64(0), int64(5000)
	tokens := 1
	ok := Step{Result: Result{Finish: Finished, Answer: `{"value":7}`, Usage: Usage{&tokens, &tokens}}}
	script := &Script{Steps: []Step{ok, ok, {Err: ErrProvider}}}
	config := Config{AllowOwn: true, Operator: capabilityOperator(), OperatorReasoningEffort: "high", Executor: script}
	s, err := NewWithAdmission(config, store, key, Admission{Store: db, InstallationLimit: &zero, OwnLimit: &limit})
	must(t, err)
	d, err := s.CheckOwnCapability(ctx, "a", draft, CapabilityJSONSchema, 0)
	if err != nil || d.Status != Supported || d.Source != Own || d.ReservationID == "" || store.reads != 0 {
		t.Fatal(d, err)
	}
	record, err := db.Read(ctx, "a")
	must(t, err)
	if record != nil {
		t.Fatal("draft persisted")
	}
	saved := Credentials{Model{OpenAI, draft.Model.Endpoint, "saved"}, NewSecret("original")}
	must(t, s.Save(ctx, "a", saved))
	before, err := db.Read(ctx, "a")
	must(t, err)
	retained := Credentials{Model: draft.Model}
	_, k, err := s.selectDraft(ctx, "a", "", retained)
	if err != nil || k.value() != saved.Key.value() {
		t.Fatal("wrong retained key")
	}
	_, k, err = s.selectDraft(ctx, "a", "", draft)
	if err != nil || k.value() != draft.Key.value() {
		t.Fatal("wrong replacement key")
	}
	d, err = s.CheckOwnCapability(ctx, "a", retained, CapabilityJSONSchema, 42)
	if err != nil || d.Status != Supported {
		t.Fatal(d, err)
	}
	d, err = s.CheckOwnCapability(ctx, "a", draft, CapabilityTools, 42)
	if !errors.Is(err, ErrProvider) || d.ReservationID == "" || d.Usage.complete() {
		t.Fatal(d, err)
	}
	disabled, err := New(Config{Operator: capabilityOperator(), Executor: script}, db, key)
	must(t, err)
	limited, err := NewWithAdmission(config, db, key, Admission{Store: db, OwnLimit: &zero})
	must(t, err)
	for _, tc := range []struct {
		name    string
		s       *Service
		id      string
		c       Credentials
		feature Capability
		cap     int
		want    error
	}{
		{"disabled", disabled, "a", draft, CapabilityTools, 0, ErrForbidden},
		{"budget", limited, "a", draft, CapabilityTools, 0, ErrOwnLimit},
		{"subject", s, " ", draft, CapabilityTools, 0, ErrInvalid},
		{"missing", s, "b", retained, CapabilityTools, 0, ErrInvalid},
		{"endpoint", s, "a", Credentials{Model: capabilityOperator().Model}, CapabilityTools, 0, ErrInvalid},
		{"provider", s, "a", Credentials{Model: Model{Claude, draft.Model.Endpoint, "demo"}}, CapabilityTools, 0, ErrInvalid},
		{"empty", s, "a", Credentials{draft.Model, NewSecret("")}, CapabilityTools, 0, ErrInvalid},
		{"feature", s, "a", draft, "unknown", 0, ErrInvalid},
		{"limit", s, "a", draft, CapabilityTools, -1, ErrInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := tc.s.CheckOwnCapability(ctx, tc.id, tc.c, tc.feature, tc.cap); !errors.Is(err, tc.want) {
				t.Fatal(err)
			}
		})
	}
	after, err := db.Read(ctx, "a")
	must(t, err)
	if before.model != after.model || before.sealed.value() != after.sealed.value() || len(script.Calls) != 3 {
		t.Fatal("draft changed storage or attempt count")
	}
	for _, c := range script.Calls {
		if c != (Choice{draft.Model, Own}) {
			t.Fatal("draft substituted")
		}
	}
}

func TestDocumentedReasons(t *testing.T) {
	t.Parallel()
	english, err := os.ReadFile("docs/design.md")
	must(t, err)
	german, err := os.ReadFile("docs/design.de.md")
	must(t, err)
	for path, b := range map[string][]byte{"English": english, "German": german} {
		for _, reason := range []DiagnosticReason{ReasonKeyRefused, ReasonModelUnknown, ReasonUnreachable, ReasonFeatureUnsupported, ReasonProviderLimit, ReasonUnclear} {
			if strings.Count(string(b), "| `"+string(reason)+"` |") != 1 {
				t.Errorf("%s: check %s", path, reason)
			}
		}
	}
}

type supplierFixture struct{ calls int }

func (f *supplierFixture) Execute(_ context.Context, c Choice, r Request) (Result, error) {
	f.calls++
	path, body := payload(c.Model, r, "")
	data, err := json.Marshal(body)
	if err != nil || strings.Contains(fmt.Sprint(c, path, string(data)), "supplier-") {
		return Result{}, ErrInvalid
	}
	return Result{Finish: Finished, Answer: `{"value":7}`}, nil
}

func TestSupplierCapabilities(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := &countedStore{Store: &opaqueStore{records: make(map[string]*Record)}}
	fixture := &supplierFixture{}
	budget := &ledger{own: true}
	limit := int64(10000)
	s, err := NewWithAdmission(Config{AllowOwn: true, Operator: capabilityOperator(), Executor: fixture}, store, NewSecret(strings.Repeat("x", 32)), Admission{Store: budget, OwnLimit: &limit})
	must(t, err)
	c := *capabilityOperator()
	draft := Credentials{Model: c.Model}
	const alice, bob = "supplier-alice", "supplier-bob"
	check := func(supplier string, want error) {
		t.Helper()
		for _, reuse := range []bool{false, true} {
			reads, calls := store.reads, fixture.calls
			budget.estimate = 0
			var d Diagnostic
			var err error
			if reuse {
				d, err = s.CheckOwnCapabilityForSupplier(ctx, "a", supplier, draft, CapabilityJSONSchema, 0)
			} else {
				d, err = s.CheckCapabilityForSupplier(ctx, "a", supplier, CapabilityJSONSchema, 0)
			}
			if !errors.Is(err, want) || strings.Contains(fmt.Sprint(d, err), "supplier-") {
				t.Fatal("unexpected diagnostic or error")
			}
			if !errors.Is(want, ErrInvalid) {
				reads++
			}
			if store.reads != reads {
				t.Fatal("unexpected lookup count")
			}
			if want != nil {
				if d.Status != Inconclusive || d.Reason != "" || d.Source != "" || d.ReservationID != "" || budget.estimate != 0 || fixture.calls != calls {
					t.Fatal("denied check reached admission or dispatch")
				}
			} else if d.Status != Supported || d.Source != Own || budget.estimate == 0 || fixture.calls != calls+1 {
				t.Fatal("missing own request")
			}
		}
	}
	check("", ErrInvalid)
	check(" padded", ErrInvalid)
	must(t, s.Save(ctx, "a", c))
	check(alice, ErrForbidden)
	must(t, s.SaveWithSupplier(ctx, "a", alice, c))
	check(bob, ErrForbidden)
	check(alice, nil)
	c.Key = NewSecret("replacement")
	must(t, s.SaveWithSupplier(ctx, "a", bob, c))
	check(alice, ErrForbidden)
	check(bob, nil)
	reads := store.reads
	d, err := s.CheckOwnCapabilityForSupplier(ctx, "a", alice, c, CapabilityJSONSchema, 0)
	must(t, err)
	if d.Status != Supported || store.reads != reads {
		t.Fatal("explicit draft read stored key")
	}
	d, err = s.CheckCapabilityForSupplier(ctx, "other", alice, CapabilityJSONSchema, 0)
	must(t, err)
	if d.Source != Operator || d.Status != Supported {
		t.Fatal("operator check failed")
	}
}
