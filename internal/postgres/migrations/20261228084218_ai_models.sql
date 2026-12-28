-- SPDX-License-Identifier: Apache-2.0

-- +goose Up
CREATE TABLE public.ai_models (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    subject_id text NOT NULL UNIQUE CHECK (subject_id ~ '[^[:space:]]' AND subject_id !~ '^[[:space:]]|[[:space:]]$'),
    provider text NOT NULL CHECK (provider IN ('openai','claude')),
    endpoint text NOT NULL CHECK (endpoint ~ '[^[:space:]]'),
    model text NOT NULL CHECK (model ~ '[^[:space:]]'),
    sealed_key bytea NOT NULL CHECK (octet_length(sealed_key) > 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
COMMENT ON TABLE public.ai_models IS 'ai-go models v1';
ALTER TABLE public.ai_models ENABLE ROW LEVEL SECURITY;
ALTER TABLE public.ai_models FORCE ROW LEVEL SECURITY;
CREATE POLICY subject_scope ON public.ai_models
    USING (subject_id = NULLIF(current_setting('ai.subject_id', true), ''))
    WITH CHECK (subject_id = NULLIF(current_setting('ai.subject_id', true), ''));

-- +goose StatementBegin
DO $$
BEGIN
    IF to_regnamespace('ai_rollback') IS NOT NULL THEN
        IF NOT EXISTS (SELECT FROM pg_namespace WHERE nspname = 'ai_rollback'
            AND nspowner = current_user::regrole AND obj_description(oid, 'pg_namespace') = 'ai-go rollback v1')
            OR NOT EXISTS (SELECT FROM pg_class WHERE relnamespace = 'ai_rollback'::regnamespace
                AND relname = 'ai_models' AND relowner = current_user::regrole
                AND obj_description(oid, 'pg_class') = 'ai-go models v1') THEN
            RAISE EXCEPTION 'rollback namespace in use';
        END IF;
        DROP TABLE public.ai_models;
        ALTER TABLE ai_rollback.ai_models SET SCHEMA public;
        DROP SCHEMA ai_rollback;
    END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
CREATE SCHEMA ai_rollback;
REVOKE ALL ON SCHEMA ai_rollback FROM PUBLIC;
COMMENT ON SCHEMA ai_rollback IS 'ai-go rollback v1';
COMMENT ON TABLE public.ai_models IS 'ai-go models v1';
ALTER TABLE public.ai_models SET SCHEMA ai_rollback;
