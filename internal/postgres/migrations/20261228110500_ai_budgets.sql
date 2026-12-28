-- SPDX-License-Identifier: Apache-2.0

-- +goose Up
CREATE TABLE public.ai_operator_totals (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    day date NOT NULL,
    tokens bigint NOT NULL DEFAULT 0 CHECK (tokens >= 0),
    UNIQUE (day),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
COMMENT ON TABLE public.ai_operator_totals IS 'ai-go ai_operator_totals v1';

CREATE TABLE public.ai_subject_totals (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    day date NOT NULL,
    subject_id text NOT NULL CHECK (subject_id ~ '[^[:space:]]' AND subject_id !~ '^[[:space:]]|[[:space:]]$'),
    source text NOT NULL CHECK (source IN ('operator','own')),
    tokens bigint NOT NULL DEFAULT 0 CHECK (tokens >= 0),
    UNIQUE (subject_id, source, day),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
COMMENT ON TABLE public.ai_subject_totals IS 'ai-go ai_subject_totals v1';
ALTER TABLE public.ai_subject_totals ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.ai_subject_totals FORCE ROW LEVEL SECURITY;
CREATE POLICY subject_scope ON public.ai_subject_totals
    USING (subject_id = NULLIF(current_setting('ai.subject_id', true), ''))
    WITH CHECK (subject_id = NULLIF(current_setting('ai.subject_id', true), ''));

CREATE TABLE public.ai_reservations (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    day date NOT NULL,
    subject_id text NOT NULL CHECK (subject_id ~ '[^[:space:]]' AND subject_id !~ '^[[:space:]]|[[:space:]]$'),
    source text NOT NULL CHECK (source IN ('operator','own')),
    estimate bigint NOT NULL CHECK (estimate > 0),
    input_tokens bigint,
    output_tokens bigint,
    CHECK ((input_tokens IS NULL AND output_tokens IS NULL) OR
           (input_tokens IS NOT NULL AND output_tokens IS NOT NULL AND input_tokens >= 0 AND output_tokens >= 0)),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
COMMENT ON TABLE public.ai_reservations IS 'ai-go ai_reservations v1';
ALTER TABLE public.ai_reservations ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.ai_reservations FORCE ROW LEVEL SECURITY;
CREATE POLICY subject_scope ON public.ai_reservations
    USING (subject_id = NULLIF(current_setting('ai.subject_id', true), ''))
    WITH CHECK (subject_id = NULLIF(current_setting('ai.subject_id', true), ''));

-- +goose StatementBegin
DO $$
BEGIN
    IF to_regnamespace('ai_budget_rollback') IS NOT NULL THEN
        IF NOT EXISTS (SELECT FROM pg_namespace WHERE nspname = 'ai_budget_rollback'
            AND nspowner = current_user::regrole AND obj_description(oid, 'pg_namespace') = 'ai-go budgets v1')
            OR 3 <> (SELECT count(*) FROM pg_class WHERE relnamespace = 'ai_budget_rollback'::regnamespace
                AND relname IN ('ai_operator_totals','ai_subject_totals','ai_reservations')
                AND relkind = 'r' AND relowner = current_user::regrole
                AND obj_description(oid, 'pg_class') = 'ai-go ' || relname || ' v1') THEN
            RAISE EXCEPTION 'rollback namespace in use';
        END IF;
        DROP TABLE public.ai_operator_totals, public.ai_subject_totals, public.ai_reservations;
        ALTER TABLE ai_budget_rollback.ai_operator_totals SET SCHEMA public;
        ALTER TABLE ai_budget_rollback.ai_subject_totals SET SCHEMA public;
        ALTER TABLE ai_budget_rollback.ai_reservations SET SCHEMA public;
        DROP SCHEMA ai_budget_rollback;
    END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
CREATE SCHEMA ai_budget_rollback;
REVOKE ALL ON SCHEMA ai_budget_rollback FROM PUBLIC;
COMMENT ON SCHEMA ai_budget_rollback IS 'ai-go budgets v1';
ALTER TABLE public.ai_operator_totals SET SCHEMA ai_budget_rollback;
ALTER TABLE public.ai_subject_totals SET SCHEMA ai_budget_rollback;
ALTER TABLE public.ai_reservations SET SCHEMA ai_budget_rollback;
