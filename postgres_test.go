// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func emptyDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx := t.Context()
	cfg, err := pgxpool.ParseConfig(os.Getenv("AI_TEST_DATABASE"))
	must(t, err)
	admin, err := pgxpool.NewWithConfig(ctx, cfg)
	must(t, err)
	t.Cleanup(admin.Close)
	name := "test_" + uuid.New().String()[:8]
	_, err = admin.Exec(ctx, "CREATE DATABASE "+name)
	must(t, err)
	t.Cleanup(func() {
		_, err := admin.Exec(context.Background(), "DROP DATABASE "+name+" WITH (FORCE)")
		if err != nil {
			t.Error(err)
		}
	})
	cfg = cfg.Copy()
	cfg.ConnConfig.Database = name
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	must(t, err)
	t.Cleanup(pool.Close)
	return pool
}

func sqlError(t *testing.T, err error, code string) {
	t.Helper()
	var e *pgconn.PgError
	if !errors.As(err, &e) || e.Code != code {
		t.Fatalf("expected %s, got %v", code, err)
	}
}

func TestMigrationUpgrade(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	p := emptyDatabase(t)
	db := stdlib.OpenDBFromPool(p)
	t.Cleanup(func() { must(t, db.Close()) })
	provider, err := goose.NewProvider(goose.DialectPostgres, db, os.DirFS("internal/postgres/migrations"), goose.WithTableName("ai_go_version"), goose.WithDisableGlobalRegistry(true))
	must(t, err)
	_, err = provider.UpByOne(ctx)
	must(t, err)
	_, err = p.Exec(ctx, "INSERT INTO ai_models(subject_id,provider,endpoint,model,sealed_key) VALUES('a','openai','https://example.org','one','x')")
	must(t, err)
	must(t, Migrate(ctx, p))
	var ok bool
	must(t, p.QueryRow(ctx, `SELECT
(SELECT model='one' AND supplier_id IS NULL FROM ai_models WHERE subject_id='a') AND
(SELECT count(*)=2 AND bool_and(relrowsecurity AND relforcerowsecurity)
 FROM pg_class WHERE oid IN ('ai_subject_totals'::regclass,'ai_reservations'::regclass)) AND
(SELECT count(*)=2 AND bool_and(qual IS NOT NULL AND with_check IS NOT NULL)
 FROM pg_policies WHERE tablename IN ('ai_subject_totals','ai_reservations'))
AND NOT EXISTS(SELECT FROM ai_operator_totals)`).Scan(&ok))
	if !ok {
		t.Fatal("upgrade lost model or budget policies")
	}
}

func TestMigration(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	p := emptyDatabase(t)
	must(t, Migrate(ctx, p))
	snapshot := func() string {
		var s string
		must(t, p.QueryRow(ctx, `SELECT jsonb_build_array(
(SELECT jsonb_agg(to_jsonb(c) - 'ordinal_position' - 'dtd_identifier' ORDER BY ordinal_position) FROM information_schema.columns c WHERE table_schema='public' AND table_name='ai_models'),
(SELECT jsonb_agg(indexdef ORDER BY indexname) FROM pg_indexes WHERE tablename='ai_models'),
(SELECT jsonb_agg(pg_get_constraintdef(oid) ORDER BY conname) FROM pg_constraint WHERE conrelid='public.ai_models'::regclass),
(SELECT jsonb_agg(p) FROM pg_policies p WHERE tablename='ai_models'),
(SELECT jsonb_agg(m ORDER BY subject_id) FROM public.ai_models m))::text`).Scan(&s))
		return s
	}
	for _, populated := range []bool{false, true} {
		if populated {
			_, err := p.Exec(ctx, `INSERT INTO ai_models(subject_id,provider,endpoint,model,sealed_key) VALUES('a','openai','https://example.org','one','x'); UPDATE ai_models SET supplier_id='alice'`)
			must(t, err)
		}
		testBudgetMigration(t, p, populated)
		before := snapshot()
		for range 4 {
			must(t, Down(ctx, p))
		}
		must(t, Migrate(ctx, p))
		if snapshot() != before {
			t.Fatal("schema or contents changed")
		}
	}
	var ok bool
	must(t, p.QueryRow(ctx, `SELECT relrowsecurity AND relforcerowsecurity AND
(SELECT count(*)=1 AND bool_and(qual IS NOT NULL AND with_check IS NOT NULL) FROM pg_policies WHERE tablename='ai_models')
AND (SELECT uuid_extract_version(id)=7 FROM ai_models) FROM pg_class WHERE oid='ai_models'::regclass`).Scan(&ok))
	if !ok {
		t.Fatal("missing policy, force or uuidv7")
	}
	for _, stmt := range []string{"UPDATE ai_models SET supplier_id=' '", "UPDATE ai_models SET supplier_id=' a'", "UPDATE ai_models SET provider='unknown'", "UPDATE ai_models SET subject_id=' '", "UPDATE ai_models SET model=''", "UPDATE ai_models SET endpoint=''", "UPDATE ai_models SET sealed_key=''"} {
		_, err := p.Exec(ctx, stmt)
		sqlError(t, err, "23514")
	}
	_, err := p.Exec(ctx, "CREATE SCHEMA ai_rollback")
	must(t, err)
	for range 3 {
		must(t, Down(ctx, p))
	}
	if Down(ctx, p) == nil {
		t.Fatal("accepted collision")
	}
}

func testBudgetMigration(t *testing.T, p *pgxpool.Pool, populated bool) {
	t.Helper()
	ctx := t.Context()
	runtime := runtimePool(t, p, 1)
	store := Postgres{runtime}
	if populated {
		id, err := store.Reserve(ctx, "a", Operator, 12, Limits{})
		must(t, err)
		one := 1
		must(t, store.Settle(ctx, "a", id, Usage{&one, &one}))
		_, err = store.Reserve(ctx, "a", Own, 3, Limits{})
		must(t, err)
		for _, stmt := range []string{
			"UPDATE ai_operator_totals SET tokens=-1",
			"UPDATE ai_subject_totals SET tokens=-1",
			"UPDATE ai_subject_totals SET source='bad'",
			"UPDATE ai_subject_totals SET subject_id=' b'",
			"UPDATE ai_reservations SET subject_id=' '",
			"UPDATE ai_reservations SET source='bad'",
			"UPDATE ai_reservations SET estimate=0",
			"UPDATE ai_reservations SET input_tokens=0,output_tokens=NULL",
			"UPDATE ai_reservations SET input_tokens=NULL,output_tokens=0",
			"UPDATE ai_reservations SET input_tokens=0,output_tokens=-1",
		} {
			_, err = p.Exec(ctx, stmt)
			sqlError(t, err, "23514")
		}
		var ok bool
		must(t, p.QueryRow(ctx, `SELECT bool_and(uuid_extract_version(id)=7) FROM
(SELECT id FROM ai_operator_totals UNION ALL SELECT id FROM ai_subject_totals UNION ALL SELECT id FROM ai_reservations) ids`).Scan(&ok))
		if !ok {
			t.Fatal("expected UUIDv7")
		}
	}
	snapshot := func() string {
		var s string
		must(t, p.QueryRow(ctx, `WITH tables AS (
SELECT oid,relname,relrowsecurity,relforcerowsecurity,relacl FROM pg_class WHERE relnamespace='public'::regnamespace
AND relname IN ('ai_operator_totals','ai_subject_totals','ai_reservations'))
SELECT jsonb_build_array(
(SELECT jsonb_agg(t ORDER BY relname) FROM tables t),
(SELECT jsonb_agg(c ORDER BY table_name,ordinal_position) FROM information_schema.columns c WHERE table_schema='public' AND table_name IN (SELECT relname FROM tables)),
(SELECT jsonb_agg(indexdef ORDER BY indexname) FROM pg_indexes WHERE tablename IN (SELECT relname FROM tables)),
(SELECT jsonb_agg(pg_get_constraintdef(oid) ORDER BY conname) FROM pg_constraint WHERE conrelid IN (SELECT oid FROM tables)),
(SELECT jsonb_agg(p ORDER BY tablename) FROM pg_policies p WHERE tablename IN (SELECT relname FROM tables)),
(SELECT jsonb_agg(m ORDER BY id) FROM ai_operator_totals m),
(SELECT jsonb_agg(m ORDER BY id) FROM ai_subject_totals m),
(SELECT jsonb_agg(m ORDER BY id) FROM ai_reservations m))::text`).Scan(&s))
		return s
	}
	before := snapshot()
	for range 2 {
		must(t, Down(ctx, p))
	}
	_, err := p.Exec(ctx, "CREATE SCHEMA ai_budget_rollback")
	must(t, err)
	if Down(ctx, p) == nil {
		t.Fatal("accepted budget schema collision")
	}
	_, err = p.Exec(ctx, "DROP SCHEMA ai_budget_rollback")
	must(t, err)
	must(t, Down(ctx, p))
	_, err = runtime.Exec(ctx, "SELECT id FROM ai_budget_rollback.ai_operator_totals")
	sqlError(t, err, "42501")
	_, err = p.Exec(ctx, "SELECT id FROM ai_models")
	must(t, err)
	_, err = p.Exec(ctx, "ALTER SCHEMA ai_budget_rollback RENAME TO saved; CREATE SCHEMA ai_budget_rollback")
	must(t, err)
	if Migrate(ctx, p) == nil {
		t.Fatal("restored unrelated schema")
	}
	_, err = p.Exec(ctx, "DROP SCHEMA ai_budget_rollback; ALTER SCHEMA saved RENAME TO ai_budget_rollback")
	must(t, err)
	must(t, Migrate(ctx, p))
	if snapshot() != before {
		t.Fatal("budget schema or contents changed")
	}
}

func TestSupplierMigration(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	admin := emptyDatabase(t)
	owner := rolePool(t, admin, 2, "NOSUPERUSER NOBYPASSRLS; GRANT CREATE ON DATABASE "+admin.Config().ConnConfig.Database+" TO %ROLE%; GRANT CREATE ON SCHEMA public TO %ROLE%")
	must(t, Migrate(ctx, owner))
	runtime := runtimePool(t, admin, 1)
	exec := func(query string) { t.Helper(); _, err := admin.Exec(ctx, query); must(t, err) }
	check := func(query string) {
		t.Helper()
		var ok bool
		must(t, admin.QueryRow(ctx, query).Scan(&ok))
		if !ok {
			t.Fatal(query)
		}
	}
	for _, populated := range []bool{false, true} {
		if populated {
			exec(`INSERT INTO ai_models(subject_id,provider,endpoint,model,sealed_key,supplier_id)
 SELECT s,'openai','https://example.org','one','x',nullif(s,'legacy') FROM unnest(ARRAY['a','b','legacy']) s`)
		}
		must(t, Down(ctx, owner))
		check("SELECT to_regclass('ai_models_supplier_idx') IS NULL")
		must(t, Migrate(ctx, owner))
		check(`SELECT indisvalid AND pg_get_expr(indpred,indrelid)='(supplier_id IS NOT NULL)' FROM pg_index WHERE indexrelid='ai_models_supplier_idx'::regclass`)
		must(t, Down(ctx, owner))
		exec("CREATE SCHEMA ai_supplier_rollback")
		if Down(ctx, owner) == nil {
			t.Fatal("accepted schema collision")
		}
		exec("DROP SCHEMA ai_supplier_rollback")
		must(t, Down(ctx, owner))
		_, err := runtime.Exec(ctx, "SELECT supplier_id FROM ai_supplier_rollback.suppliers")
		sqlError(t, err, "42501")
		if populated {
			check(`SELECT count(*)=2 AND bool_and(s.created_at=m.created_at AND s.updated_at=m.updated_at AND s.key_hash=sha256(m.sealed_key)) FROM ai_supplier_rollback.suppliers s JOIN ai_models m USING(id)`)
			exec("UPDATE ai_models SET sealed_key='y' WHERE subject_id='b'")
		}
		exec("COMMENT ON TABLE ai_supplier_rollback.suppliers IS NULL")
		if Migrate(ctx, owner) == nil {
			t.Fatal("accepted missing marker")
		}
		exec("COMMENT ON TABLE ai_supplier_rollback.suppliers IS 'ai-go suppliers v1'")
		must(t, Migrate(ctx, owner))
		check(`SELECT relforcerowsecurity AND relrowsecurity AND to_regnamespace('ai_supplier_rollback') IS NULL FROM pg_class WHERE oid='ai_models'::regclass`)
		if populated {
			check(`SELECT count(*)=3 AND count(supplier_id)=1 AND bool_or(subject_id='a' AND supplier_id='a') FROM ai_models`)
		}
	}
}

func TestSupplierCommitFailure(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	p := emptyDatabase(t)
	must(t, Migrate(ctx, p))
	s, err := New(Config{AllowOwn: true}, Postgres{runtimePool(t, p, 1)}, NewSecret(strings.Repeat("x", 32)))
	must(t, err)
	c := *capabilityOperator()
	must(t, s.SaveWithSupplier(ctx, "a", "alice", c))
	_, err = p.Exec(ctx, `CREATE FUNCTION fail_commit() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN RAISE EXCEPTION 'fixture'; END $$;
 CREATE CONSTRAINT TRIGGER fail_commit AFTER UPDATE ON ai_models
 DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION fail_commit()`)
	must(t, err)
	if err = s.SaveWithSupplier(ctx, "a", "bob", Credentials{c.Model, NewSecret("new")}); !errors.Is(err, ErrStorage) {
		t.Fatal(err)
	}
	checkSaved(t, s, "a", "alice", c)
}

func TestSupplierCleanup(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	p := emptyDatabase(t)
	must(t, Migrate(ctx, p))
	db := Postgres{runtimePool(t, p, 1)}
	pool := rolePool(t, p, 1, "BYPASSRLS; GRANT DELETE, SELECT(supplier_id) ON ai_models TO %ROLE%")
	cleanup := PostgresCleanup{pool}
	for _, query := range []string{"SELECT sealed_key FROM ai_models", "DELETE FROM ai_reservations", "UPDATE ai_subject_totals SET tokens=0"} {
		_, err := pool.Exec(ctx, query)
		sqlError(t, err, "42501")
	}
	s, err := New(Config{AllowOwn: true}, db, NewSecret(strings.Repeat("x", 32)))
	must(t, err)
	c := *capabilityOperator()
	for _, id := range []string{"a", "b", "c", "d"} {
		must(t, s.SaveWithSupplier(ctx, id, "alice", c))
	}
	must(t, s.Save(ctx, "legacy", c))
	must(t, s.SaveWithSupplier(ctx, "d", "bob", c))
	must(t, s.SaveWithSupplier(ctx, "other", "bob", c))
	_, err = db.Reserve(ctx, "a", Own, 17, Limits{})
	must(t, err)
	for _, err := range []error{db.RemoveForSupplier(ctx, " ", "alice"), db.RemoveForSupplier(ctx, "a", " alice"), cleanup.RemoveAllForSupplier(ctx, "")} {
		if !errors.Is(err, ErrInvalid) {
			t.Fatal(err)
		}
	}
	for _, bad := range []PostgresCleanup{{}, {db.Pool}} {
		if !errors.Is(bad.RemoveAllForSupplier(ctx, "alice"), ErrStorage) {
			t.Fatal("accepted missing or filtered pool")
		}
	}
	for range 2 {
		must(t, db.RemoveForSupplier(ctx, "d", "alice"))
		must(t, db.RemoveForSupplier(ctx, "a", "alice"))
	}
	if r, err := db.Read(ctx, "a"); err != nil || r != nil {
		t.Fatal("scoped deletion failed")
	}
	checkSaved(t, s, "b", "alice", c)
	checkSaved(t, s, "c", "alice", c)
	var pid int
	must(t, pool.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&pid))
	finished := make(chan error, 1)
	// Hold the same record as an omitted-key edit until cleanup waits for it.
	must(t, db.Edit(ctx, "b", func(old *Record) (*Record, error) {
		go func() { finished <- cleanup.RemoveAllForSupplier(ctx, "alice") }()
		for {
			select {
			case err := <-finished:
				if err != nil {
					return nil, err
				}
				return nil, errors.New("cleanup passed edit lock")
			default:
			}
			var waiting bool
			if err := p.QueryRow(ctx, "SELECT cardinality(pg_blocking_pids($1))>0", pid).Scan(&waiting); err != nil {
				return nil, err
			}
			if waiting {
				return old, nil
			}
		}
	}))
	must(t, <-finished)
	for _, id := range []string{"a", "b", "c"} {
		if r, err := db.Read(ctx, id); err != nil || r != nil {
			t.Fatal("account deletion failed")
		}
	}
	must(t, cleanup.RemoveAllForSupplier(ctx, "alice"))
	checkSaved(t, s, "legacy", "", c)
	checkSaved(t, s, "d", "bob", c)
	checkSaved(t, s, "other", "bob", c)
	var ok bool
	must(t, p.QueryRow(ctx, "SELECT (SELECT count(*)=1 FROM ai_reservations) AND (SELECT tokens=17 FROM ai_subject_totals)").Scan(&ok))
	if !ok {
		t.Fatal("changed budget")
	}
	must(t, db.Pool.QueryRow(ctx, "SELECT current_setting('row_security')='on' AND NOT EXISTS(SELECT FROM ai_models)").Scan(&ok))
	if !ok {
		t.Fatal("leaked scope")
	}
}

func TestConcurrentMigrate(t *testing.T) {
	t.Parallel()
	owner := emptyDatabase(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cfg := owner.Config()
	cfg.ConnConfig.RuntimeParams["application_name"] = "second_owner"
	second, err := pgxpool.NewWithConfig(ctx, cfg)
	must(t, err)
	t.Cleanup(second.Close)
	_, err = owner.Exec(ctx, `
 CREATE FUNCTION pause_models() RETURNS event_trigger LANGUAGE plpgsql AS $$
 BEGIN
 IF EXISTS (SELECT FROM pg_event_trigger_ddl_commands() WHERE object_identity='public.ai_models') THEN
 PERFORM pg_advisory_xact_lock(251);
 END IF;
 END $$;
 CREATE EVENT TRIGGER pause_models ON ddl_command_end WHEN TAG IN ('CREATE TABLE')
 EXECUTE FUNCTION pause_models()`)
	must(t, err)
	gate, err := owner.Begin(ctx)
	must(t, err)
	defer func() { _ = gate.Rollback(context.Background()) }()
	_, err = gate.Exec(ctx, "SELECT pg_advisory_xact_lock(251)")
	must(t, err)
	// A blocked CREATE waits on a transaction ID. Goose polls its session lock.
	waitFor := func(query string, done <-chan error) {
		t.Helper()
		for {
			var ready bool
			_, err := gate.Exec(ctx, "SELECT pg_stat_clear_snapshot()")
			must(t, err)
			must(t, gate.QueryRow(ctx, query).Scan(&ready))
			if ready {
				return
			}
			select {
			case err := <-done:
				t.Fatalf("migration ended before barrier: %v", err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(10 * time.Millisecond):
			}
		}
	}
	firstDone, secondDone := make(chan error, 1), make(chan error, 1)
	go func() { firstDone <- Migrate(ctx, owner) }()
	waitFor(`SELECT EXISTS(SELECT FROM pg_locks WHERE database=(SELECT oid FROM pg_database WHERE datname=current_database()) AND locktype='advisory' AND NOT granted)`, firstDone)
	go func() { secondDone <- Migrate(ctx, second) }()
	waitFor(`SELECT EXISTS(SELECT FROM pg_stat_activity WHERE datname=current_database() AND application_name='second_owner'
 AND (wait_event='transactionid' OR (state='idle' AND query LIKE '%pg_try_advisory_lock%')))`, secondDone)
	must(t, gate.Commit(ctx))
	must(t, <-firstDone)
	must(t, <-secondDone)
	snapshot := func() (string, uint32) {
		t.Helper()
		var complete bool
		var versions string
		var index uint32
		must(t, owner.QueryRow(ctx, `SELECT count(*)=4 AND count(DISTINCT version_id)=4,
 jsonb_agg(v ORDER BY id)::text, 'public.ai_models_supplier_idx'::regclass::oid
 FROM ai_go_version v WHERE version_id>0 AND is_applied`).Scan(&complete, &versions, &index))
		if !complete {
			t.Fatalf("expected one complete migration chain, got %s", versions)
		}
		return versions, index
	}
	versions, index := snapshot()
	must(t, Migrate(ctx, owner))
	if after, oid := snapshot(); after != versions || oid != index {
		t.Fatal("repeat migration changed applied versions or supplier index")
	}
}
