// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/ostendorf-cloud/ai-go/internal/postgres"
)

func (p Postgres) accounting(ctx context.Context, id string, fn func(*postgres.Queries) error) error {
	if !validText(id) || p.Pool == nil {
		return ErrAccounting
	}
	return pgx.BeginTxFunc(ctx, p.Pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		q := postgres.New(tx)
		if err := q.Scope(ctx, id); err != nil {
			return err
		}
		return fn(q)
	})
}

// Reserve charges an estimate to the current UTC day and returns a hold ID.
func (p Postgres) Reserve(ctx context.Context, id string, source Source, estimate int64, limits Limits) (string, error) {
	return p.reserveAt(ctx, id, source, estimate, limits, time.Now())
}

func (p Postgres) reserveAt(ctx context.Context, id string, source Source, estimate int64, limits Limits, now time.Time) (string, error) {
	if estimate <= 0 || source != Operator && source != Own || source == Own && limits.Installation != nil ||
		limits.Installation != nil && *limits.Installation < 0 || limits.Subject != nil && *limits.Subject < 0 {
		return "", ErrAccounting
	}
	day := pgtype.Date{Time: now.UTC().Truncate(24 * time.Hour), Valid: true}
	var receipt string
	err := p.accounting(ctx, id, func(q *postgres.Queries) error {
		key := postgres.LockSubjectTotalParams{SubjectID: id, Source: string(source), Day: day}
		if err := adjust(ctx, q, key, estimate, limits, true); err != nil {
			return err
		}
		rid, err := q.Hold(ctx, postgres.HoldParams{SubjectID: id, Source: key.Source, Day: day, Estimate: estimate})
		if err == nil {
			receipt = rid.String()
		}
		return err
	})
	return reservationOutcome(receipt, err)
}

// After Hold succeeds only COMMIT remains. A lost reply can hide a durable hold.
func reservationOutcome(receipt string, err error) (string, error) {
	if err == nil {
		return receipt, nil
	}
	var rejection *pgconn.PgError
	if errors.Is(err, pgx.ErrTxCommitRollback) || pgconn.SafeToRetry(err) ||
		errors.As(err, &rejection) && rejection.Severity == "ERROR" {
		return "", accountingError(err)
	}
	return receipt, budgetError(err)
}

// Settle replaces a hold with reported counts, even above the original limits.
func (p Postgres) Settle(ctx context.Context, id, receipt string, u Usage) error {
	rid, err := uuid.Parse(receipt)
	if err != nil || !u.complete() {
		return ErrAccounting
	}
	in, out := int64(*u.Input), int64(*u.Output)
	if in > math.MaxInt64-out {
		return ErrAccounting
	}
	err = p.accounting(ctx, id, func(q *postgres.Queries) error {
		row, err := q.LockHold(ctx, postgres.LockHoldParams{SubjectID: id, ID: rid})
		if err != nil {
			return err
		}
		if row.InputTokens != nil {
			if *row.InputTokens != in || *row.OutputTokens != out {
				return ErrSettlementConflict
			}
			return nil
		}
		key := postgres.LockSubjectTotalParams{SubjectID: id, Source: row.Source, Day: row.Day}
		if err := adjust(ctx, q, key, in+out-row.Estimate, Limits{}, false); err != nil {
			return err
		}
		_, err = q.Settle(ctx, postgres.SettleParams{SubjectID: id, ID: rid, InputTokens: &in, OutputTokens: &out})
		return err
	})
	if err != nil {
		return budgetError(err)
	}
	return nil
}

func balance(total, delta int64, limit *int64, denied error) (int64, error) {
	if limit != nil && delta > *limit-total {
		return 0, denied
	}
	if delta > math.MaxInt64-total || delta < -total {
		return 0, ErrAccounting
	}
	return total + delta, nil
}

// Both operations lock the shared row first. Only new holds can create counters.
func adjust(ctx context.Context, q *postgres.Queries, key postgres.LockSubjectTotalParams, delta int64, limits Limits, create bool) error {
	denied := ErrOwnLimit
	if key.Source == string(Operator) {
		denied = ErrOperatorLimit
		if create {
			if err := q.EnsureOperator(ctx, key.Day); err != nil {
				return err
			}
		}
		total, err := q.LockOperatorTotal(ctx, key.Day)
		if err != nil {
			return err
		}
		next, err := balance(total, delta, limits.Installation, ErrInstallationLimit)
		if err != nil {
			return err
		}
		if _, err = q.UpdateOperatorTotal(ctx, postgres.UpdateOperatorTotalParams{Day: key.Day, Tokens: next}); err != nil {
			return err
		}
	}
	if create {
		if err := q.EnsureSubject(ctx, postgres.EnsureSubjectParams(key)); err != nil {
			return err
		}
	}
	total, err := q.LockSubjectTotal(ctx, key)
	if err != nil {
		return err
	}
	next, err := balance(total, delta, limits.Subject, denied)
	if err != nil {
		return err
	}
	_, err = q.UpdateSubjectTotal(ctx, postgres.UpdateSubjectTotalParams{SubjectID: key.SubjectID, Source: key.Source, Day: key.Day, Tokens: next})
	return err
}
