-- SPDX-License-Identifier: Apache-2.0

-- name: Scope :exec
SELECT set_config('ai.subject_id', sqlc.arg(subject)::text, true);

-- name: LockSubject :exec
SELECT pg_advisory_xact_lock(hashtextextended(sqlc.arg(subject)::text, 0));

-- name: Read :one
SELECT provider, endpoint, model, sealed_key FROM public.ai_models WHERE subject_id = $1;

-- name: Save :exec
INSERT INTO public.ai_models(subject_id, provider, endpoint, model, sealed_key)
VALUES ($1,$2,$3,$4,$5)
ON CONFLICT(subject_id) DO UPDATE SET provider = excluded.provider,
endpoint = excluded.endpoint, model = excluded.model, sealed_key = excluded.sealed_key,
updated_at = clock_timestamp() WHERE ai_models.subject_id = $1;

-- name: Remove :exec
DELETE FROM public.ai_models WHERE subject_id = $1;
