-- SPDX-License-Identifier: Apache-2.0

-- +goose Up
ALTER TABLE public.ai_models ADD COLUMN supplier_id text;
ALTER TABLE public.ai_models ADD CONSTRAINT ai_models_supplier_id_check
    CHECK (supplier_id ~ '[^[:space:]]' AND supplier_id !~ '^[[:space:]]|[[:space:]]$') NOT VALID;
ALTER TABLE public.ai_models VALIDATE CONSTRAINT ai_models_supplier_id_check;

-- +goose StatementBegin
DO $$
BEGIN
    IF to_regnamespace('ai_supplier_rollback') IS NOT NULL THEN
        IF NOT EXISTS (SELECT FROM pg_namespace WHERE nspname = 'ai_supplier_rollback'
            AND nspowner = current_user::regrole AND obj_description(oid, 'pg_namespace') = 'ai-go supplier rollback v1')
            OR NOT EXISTS (SELECT FROM pg_class WHERE relnamespace = 'ai_supplier_rollback'::regnamespace
                AND relname = 'suppliers' AND relkind = 'r' AND relowner = current_user::regrole
                AND obj_description(oid, 'pg_class') = 'ai-go suppliers v1') THEN
            RAISE EXCEPTION 'rollback namespace in use';
        END IF;
        ALTER TABLE public.ai_models NO FORCE ROW LEVEL SECURITY;
        UPDATE public.ai_models AS m SET supplier_id = s.supplier_id
        FROM ai_supplier_rollback.suppliers AS s
        WHERE m.id = s.id AND sha256(m.sealed_key) = s.key_hash;
        ALTER TABLE public.ai_models FORCE ROW LEVEL SECURITY;
        DROP TABLE ai_supplier_rollback.suppliers;
        DROP SCHEMA ai_supplier_rollback;
    END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
CREATE SCHEMA ai_supplier_rollback;
REVOKE ALL ON SCHEMA ai_supplier_rollback FROM PUBLIC;
COMMENT ON SCHEMA ai_supplier_rollback IS 'ai-go supplier rollback v1';
CREATE TABLE ai_supplier_rollback.suppliers (
    id uuid PRIMARY KEY,
    supplier_id text NOT NULL CHECK (supplier_id ~ '[^[:space:]]' AND supplier_id !~ '^[[:space:]]|[[:space:]]$'),
    key_hash bytea NOT NULL CHECK (octet_length(key_hash) = 32),
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);
COMMENT ON TABLE ai_supplier_rollback.suppliers IS 'ai-go suppliers v1';

-- Hold the exclusive lock until FORCE is back in effect.
ALTER TABLE public.ai_models NO FORCE ROW LEVEL SECURITY;
INSERT INTO ai_supplier_rollback.suppliers(id, supplier_id, key_hash, created_at, updated_at)
SELECT id, supplier_id, sha256(sealed_key), created_at, updated_at
FROM public.ai_models WHERE supplier_id IS NOT NULL;
ALTER TABLE public.ai_models FORCE ROW LEVEL SECURITY;
ALTER TABLE public.ai_models DROP COLUMN supplier_id;
