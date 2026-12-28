-- SPDX-License-Identifier: Apache-2.0

-- name: Scope :exec
SELECT set_config('ai.subject_id', sqlc.arg(subject)::text, true);

-- name: LockSubject :exec
SELECT pg_advisory_xact_lock(hashtextextended(sqlc.arg(subject)::text, 0));

-- name: Read :one
SELECT provider, endpoint, model, sealed_key, supplier_id FROM public.ai_models WHERE subject_id = $1;

-- name: ReadForEdit :one
SELECT provider, endpoint, model, sealed_key, supplier_id FROM public.ai_models WHERE subject_id = $1 FOR UPDATE;

-- name: RemoveForSupplier :exec
DELETE FROM public.ai_models WHERE subject_id = $1 AND supplier_id = sqlc.arg(supplier)::text;

-- name: RemoveAllForSupplier :exec
DELETE FROM public.ai_models WHERE supplier_id = sqlc.arg(supplier)::text;

-- name: DisableFiltering :exec
SELECT set_config('row_security', 'off', true);

-- name: Save :exec
INSERT INTO public.ai_models(subject_id, provider, endpoint, model, sealed_key, supplier_id)
VALUES ($1,$2,$3,$4,$5,$6)
ON CONFLICT(subject_id) DO UPDATE SET provider = excluded.provider,
endpoint = excluded.endpoint, model = excluded.model, sealed_key = excluded.sealed_key,
supplier_id = excluded.supplier_id, updated_at = clock_timestamp() WHERE ai_models.subject_id = $1;

-- name: Remove :exec
DELETE FROM public.ai_models WHERE subject_id = $1;

-- name: EnsureOperator :exec
INSERT INTO public.ai_operator_totals(day) VALUES ($1) ON CONFLICT DO NOTHING;

-- name: EnsureSubject :exec
INSERT INTO public.ai_subject_totals(subject_id,source,day) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING;

-- name: LockOperatorTotal :one
SELECT tokens FROM public.ai_operator_totals WHERE day=$1 FOR UPDATE;

-- name: LockSubjectTotal :one
SELECT tokens FROM public.ai_subject_totals WHERE subject_id=$1 AND source=$2 AND day=$3 FOR UPDATE;

-- name: UpdateOperatorTotal :one
UPDATE public.ai_operator_totals SET tokens=$2, updated_at=clock_timestamp()
WHERE day=$1 RETURNING tokens;

-- name: UpdateSubjectTotal :one
UPDATE public.ai_subject_totals SET tokens=$4, updated_at=clock_timestamp()
WHERE subject_id=$1 AND source=$2 AND day=$3 RETURNING tokens;

-- name: Hold :one
INSERT INTO public.ai_reservations(subject_id,source,day,estimate)
VALUES ($1,$2,$3,$4) RETURNING id;

-- name: LockHold :one
SELECT source,day,estimate,input_tokens,output_tokens FROM public.ai_reservations
WHERE subject_id=$1 AND id=$2 FOR UPDATE;

-- name: Settle :one
UPDATE public.ai_reservations SET input_tokens=$3, output_tokens=$4, updated_at=clock_timestamp()
WHERE subject_id=$1 AND id=$2 RETURNING id;
