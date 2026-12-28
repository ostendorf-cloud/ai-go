// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func runtimePool(t *testing.T, owner *pgxpool.Pool, connections int32) *pgxpool.Pool {
	t.Helper()
	return rolePool(t, owner, connections, "NOBYPASSRLS; GRANT SELECT, INSERT, UPDATE, DELETE ON public.ai_models TO %ROLE%; GRANT SELECT, INSERT, UPDATE ON ai_operator_totals, ai_subject_totals, ai_reservations TO %ROLE%")
}

func rolePool(t *testing.T, owner *pgxpool.Pool, connections int32, grants string) *pgxpool.Pool {
	t.Helper()
	ctx := t.Context()
	role := "client_" + uuid.New().String()[:8]
	_, err := owner.Exec(ctx, "CREATE ROLE "+role+" "+strings.ReplaceAll(grants, "%ROLE%", role))
	must(t, err)
	t.Cleanup(func() {
		_, err := owner.Exec(context.Background(), "DROP OWNED BY "+role+"; DROP ROLE "+role)
		if err != nil {
			t.Error(err)
		}
	})
	cfg := owner.Config()
	cfg.MaxConns = connections
	cfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error { _, err := c.Exec(ctx, "SET ROLE "+role); return err }
	p, err := pgxpool.NewWithConfig(ctx, cfg)
	must(t, err)
	t.Cleanup(p.Close)
	return p
}

func TestScope(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	p := emptyDatabase(t)
	must(t, Migrate(ctx, p))
	client := runtimePool(t, p, 1)
	insert := "INSERT INTO ai_models(subject_id,provider,endpoint,model,sealed_key) VALUES('b','claude','https://example.org','one','x')"
	_, err := p.Exec(ctx, insert)
	must(t, err)
	for _, commit := range []bool{false, true} {
		tx, err := client.Begin(ctx)
		must(t, err)
		_, err = tx.Exec(ctx, "SELECT set_config('ai.subject_id',$1,true)", "a")
		must(t, err)
		for _, q := range []string{"SELECT subject_id FROM ai_models", "DELETE FROM ai_models", "UPDATE ai_models SET model='other'"} {
			tag, err := tx.Exec(ctx, q)
			must(t, err)
			if tag.RowsAffected() != 0 {
				t.Fatal("cross subject access")
			}
		}
		if commit {
			must(t, tx.Commit(ctx))
		} else {
			_, err := tx.Exec(ctx, insert)
			sqlError(t, err, "42501")
			must(t, tx.Rollback(ctx))
		}
		tag, err := client.Exec(ctx, "SELECT subject_id FROM ai_models")
		must(t, err)
		if tag.RowsAffected() != 0 {
			t.Fatal("leaked scope")
		}
		_, err = client.Exec(ctx, insert)
		sqlError(t, err, "42501")
	}
	store := Postgres{Pool: client}
	checkScope := func() {
		t.Helper()
		var scopeCleared bool
		var visible int
		must(t, client.QueryRow(ctx, "SELECT NULLIF(current_setting('ai.subject_id', true), '') IS NULL, (SELECT count(*) FROM ai_models)").Scan(&scopeCleared, &visible))
		if !scopeCleared || visible != 0 {
			t.Fatal("store left subject scope on pooled connection")
		}
	}
	must(t, store.Edit(ctx, "a", func(*Record) (*Record, error) {
		return &Record{Model{Claude, "https://example.org", "two"}, NewSecret("sealed"), ""}, nil
	}))
	checkScope()
	err = store.Edit(ctx, "b", func(r *Record) (*Record, error) {
		if r == nil || r.model.Name != "one" {
			t.Fatal("missing subject b")
		}
		return nil, ErrInvalid
	})
	if !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	checkScope()
	for _, q := range []string{"CREATE TABLE public.extra(id int)", "SELECT id FROM ai_go_version", "CREATE SCHEMA other"} {
		_, err := client.Exec(ctx, q)
		sqlError(t, err, "42501")
	}
	for range 4 {
		must(t, Down(ctx, p))
	}
	_, err = client.Exec(ctx, "SELECT subject_id FROM ai_rollback.ai_models")
	sqlError(t, err, "42501")
	must(t, Migrate(ctx, p))
}

func sample() Request {
	return Request{Messages: []Message{{Role: "user", Content: "sentinel-prompt"}}, MaxTokens: 10}
}

func TestSettings(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	p := emptyDatabase(t)
	must(t, Migrate(ctx, p))
	store := Postgres{runtimePool(t, p, 6)}
	op := Credentials{Model{OpenAI, "https://operator.example/v1", "default"}, NewSecret("sentinel-op")}
	own := Credentials{Model{Claude, "https://own.example/v1", "first"}, NewSecret("sentinel-own")}
	key := NewSecret(strings.Repeat("z", 32))
	f := &Script{Steps: []Step{{Result: Result{Answer: "ok", Finish: Finished}}, {Err: errors.New("sentinel-own")}}}
	s, err := New(Config{Operator: &op, AllowOwn: true, Executor: f}, store, key)
	must(t, err)
	if _, err = s.Resolve(ctx, " "); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	c, err := s.Resolve(ctx, "a")
	must(t, err)
	if c.Source != Operator {
		t.Fatal(c)
	}
	if err = s.Save(ctx, "a", Credentials{Model: own.Model}); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	must(t, s.Save(ctx, "a", own))
	first, err := store.Read(ctx, "a")
	must(t, err)
	must(t, s.Save(ctx, "a", own))
	second, err := store.Read(ctx, "a")
	must(t, err)
	if first.sealed.value() == second.sealed.value() {
		t.Fatal("nonce reused")
	}
	settings, err := s.Settings(ctx, "a")
	must(t, err)
	if !settings.HasKey || settings.Model != own.Model {
		t.Fatal(settings)
	}
	for _, value := range []any{own, own.Key, s, first, settings} {
		if strings.Contains(fmt.Sprintf("%v %+v %#v", value, value, value), "sentinel") {
			t.Fatal("secret printed")
		}
	}
	own.Model.Name = "second"
	must(t, s.Save(ctx, "a", Credentials{Model: own.Model}))
	for _, m := range []Model{{OpenAI, own.Model.Endpoint, "new"}, {Claude, op.Model.Endpoint, "new"}} {
		if err = s.Save(ctx, "a", Credentials{Model: m}); !errors.Is(err, ErrInvalid) {
			t.Fatal(err)
		}
	}
	res, err := s.Complete(ctx, "a", sample())
	must(t, err)
	if res.Answer != "ok" || f.Calls[0] != (Choice{own.Model, Own}) {
		t.Fatal("wrong model")
	}
	if _, err = s.Complete(ctx, "a", sample()); !errors.Is(err, ErrProvider) || len(f.Calls) != 2 {
		t.Fatal(err)
	}
	if _, err = s.Complete(ctx, "b", sample()); !errors.Is(err, ErrUnscripted) || f.Calls[2].Source != Operator {
		t.Fatal(err)
	}
	own.Key = NewSecret("replacement")
	must(t, s.Save(ctx, "a", own))
	_, k, err := s.selectModel(ctx, "a", "")
	must(t, err)
	if k.value() != "replacement" {
		t.Fatal("replacement lost")
	}
	for _, change := range []string{"provider='openai'", "endpoint='https://other.example'", "subject_id='b'", "sealed_key='x'"} {
		_, err = p.Exec(ctx, "UPDATE ai_models SET "+change)
		must(t, err)
		id := "a"
		if strings.HasPrefix(change, "subject") {
			id = "b"
		}
		if _, err = s.Complete(ctx, id, sample()); !errors.Is(err, ErrKey) || len(f.Calls) != 3 {
			t.Fatal(err)
		}
		must(t, s.Remove(ctx, id))
		must(t, s.Save(ctx, "a", own))
	}
	disabled, err := New(Config{Operator: &op}, store, Secret{})
	must(t, err)
	if !errors.Is(disabled.Save(ctx, "a", own), ErrForbidden) {
		t.Fatal("policy")
	}
	c, err = disabled.Resolve(ctx, "a")
	must(t, err)
	if c.Source != Operator {
		t.Fatal(c)
	}
	must(t, disabled.Remove(ctx, "a"))
	empty, err := New(Config{AllowOwn: true}, store, key)
	must(t, err)
	if _, err = empty.Resolve(ctx, "a"); !errors.Is(err, ErrNoModel) {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 10 {
		wg.Go(func() {
			v := own
			v.Model.Endpoint = fmt.Sprintf("https://m%d.example", i)
			v.Key = NewSecret(fmt.Sprint(i))
			if err := s.Save(ctx, "a", v); err != nil {
				t.Error(err)
			}
			if err := s.Save(ctx, "a", Credentials{Model: v.Model}); err != nil && !errors.Is(err, ErrInvalid) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	c, k, err = s.selectModel(ctx, "a", "")
	must(t, err)
	if c.Model.Endpoint != "https://m"+k.value()+".example" {
		t.Fatal("mixed edits")
	}
	for range 4 {
		must(t, Down(ctx, p))
	}
	if _, err = s.Complete(ctx, "a", sample()); !errors.Is(err, ErrStorage) || len(f.Calls) != 3 {
		t.Fatal(err)
	}
}

func TestOperatorSettings(t *testing.T) {
	t.Parallel()
	key := NewSecret("offline")
	for _, tc := range []struct {
		name  string
		p     Provider
		k     Secret
		level string
		ok    bool
	}{
		{"default", OpenAI, Secret{}, "", true},
		{"empty", OpenAI, NewSecret(""), "", false},
		{"required", Claude, Secret{}, "", false},
		{"none", OpenAI, key, "none", true},
		{"minimal", OpenAI, key, "minimal", true},
		{"unknown", OpenAI, key, "HIGH", false},
		{"claude none", Claude, key, "none", false},
		{"claude max", Claude, key, "max", true},
		{"claude xhigh", Claude, key, "xhigh", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := New(Config{Operator: &Credentials{Model{tc.p, "https://model.example", "demo"}, tc.k}, OperatorReasoningEffort: tc.level}, nil, Secret{})
			if tc.ok && err != nil || !tc.ok && !errors.Is(err, ErrInvalid) {
				t.Fatal(err)
			}
		})
	}
	if _, err := New(Config{OperatorReasoningEffort: "low"}, nil, Secret{}); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}

// opaqueStore keeps immutable records without inspecting their fields.
type opaqueStore struct {
	mu      sync.Mutex
	records map[string]*Record
}

func (o *opaqueStore) Read(_ context.Context, id string) (*Record, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.records[id], nil
}

func (o *opaqueStore) Edit(_ context.Context, id string, edit func(*Record) (*Record, error)) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	next, err := edit(o.records[id])
	if err == nil {
		o.records[id] = next
	}
	return err
}

func checkSaved(t *testing.T, s *Service, id, supplier string, c Credentials) {
	t.Helper()
	ctx := t.Context()
	settings, got, err := s.SettingsWithSupplier(ctx, id)
	must(t, err)
	if got != supplier || settings != (Settings{c.Model, true}) {
		t.Fatal("wrong settings or supplier")
	}
	choice, key, err := s.selectModel(ctx, id, "")
	must(t, err)
	if choice != (Choice{c.Model, Own}) || key.value() != c.Key.value() {
		t.Fatal("wrong selected credential")
	}
}

func TestSupplierSettings(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	p := emptyDatabase(t)
	must(t, Migrate(ctx, p))
	for name, store := range map[string]Store{"postgres": Postgres{runtimePool(t, p, 1)}, "opaque": &opaqueStore{records: make(map[string]*Record)}} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			s, err := New(Config{AllowOwn: true}, store, NewSecret(strings.Repeat("x", 32)))
			must(t, err)
			c := *capabilityOperator()
			must(t, s.SaveWithSupplier(ctx, "space", "alice", c))
			checkSaved(t, s, "space", "alice", c)
			c.Model.Name = "edited"
			must(t, s.SaveWithSupplier(ctx, "space", "bob", Credentials{Model: c.Model}))
			checkSaved(t, s, "space", "alice", c)
			c.Key = NewSecret("replacement")
			for _, bad := range []string{"", " ", " b", "b\t", "b\x00"} {
				if !errors.Is(s.SaveWithSupplier(ctx, "space", bad, c), ErrInvalid) {
					t.Fatal("accepted invalid supplier")
				}
			}
			must(t, s.SaveWithSupplier(ctx, "space", "bob", c))
			must(t, s.Save(ctx, "space", Credentials{Model: c.Model}))
			checkSaved(t, s, "space", "bob", c)
			r, err := store.Read(ctx, "space")
			must(t, err)
			if r.SupplierID() != "bob" {
				t.Fatal("wrong supplier accessor")
			}
			c.Key = NewSecret("legacy")
			must(t, s.Save(ctx, "space", c))
			checkSaved(t, s, "space", "", c)
		})
	}
}
