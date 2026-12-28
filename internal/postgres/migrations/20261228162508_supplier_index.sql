-- SPDX-License-Identifier: Apache-2.0

-- +goose NO TRANSACTION
-- +goose Up
-- A failed concurrent build can leave an invalid index.
DROP INDEX CONCURRENTLY IF EXISTS public.ai_models_supplier_idx;
CREATE INDEX CONCURRENTLY ai_models_supplier_idx ON public.ai_models (supplier_id)
    WHERE supplier_id IS NOT NULL;

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS public.ai_models_supplier_idx;
