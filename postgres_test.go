// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"context"
	"errors"
	"os"
	"testing"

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
