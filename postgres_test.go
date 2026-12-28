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

func TestMigration(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	p := emptyDatabase(t)
	must(t, Migrate(ctx, p))
	snapshot := func() string {
		var s string
		must(t, p.QueryRow(ctx, `SELECT jsonb_build_array(
(SELECT jsonb_agg(c) FROM information_schema.columns c WHERE table_schema='public' AND table_name='ai_models'),
(SELECT jsonb_agg(indexdef ORDER BY indexname) FROM pg_indexes WHERE tablename='ai_models'),
(SELECT jsonb_agg(pg_get_constraintdef(oid) ORDER BY conname) FROM pg_constraint WHERE conrelid='public.ai_models'::regclass),
(SELECT jsonb_agg(p) FROM pg_policies p WHERE tablename='ai_models'),
(SELECT jsonb_agg(m ORDER BY subject_id) FROM public.ai_models m))::text`).Scan(&s))
		return s
	}
	for _, populated := range []bool{false, true} {
		if populated {
			_, err := p.Exec(ctx, `INSERT INTO ai_models(subject_id,provider,endpoint,model,sealed_key) VALUES('a','openai','https://example.org','one','x')`)
			must(t, err)
		}
		before := snapshot()
		must(t, Down(ctx, p))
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
	for _, stmt := range []string{"UPDATE ai_models SET provider='unknown'", "UPDATE ai_models SET subject_id=' '", "UPDATE ai_models SET model=''", "UPDATE ai_models SET endpoint=''", "UPDATE ai_models SET sealed_key=''"} {
		_, err := p.Exec(ctx, stmt)
		sqlError(t, err, "23514")
	}
	_, err := p.Exec(ctx, "CREATE SCHEMA ai_rollback")
	must(t, err)
	if Down(ctx, p) == nil {
		t.Fatal("accepted collision")
	}
}
