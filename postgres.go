// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/ostendorf-cloud/ai-go/internal/postgres"
)

// Migrate applies all outstanding migrations as the database owner.
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	return postgres.Migrate(ctx, pool, false)
}

// Down rolls back one migration as the database owner.
func Down(ctx context.Context, pool *pgxpool.Pool) error { return postgres.Migrate(ctx, pool, true) }

// Postgres uses a non-owner runtime pool.
type Postgres struct{ Pool *pgxpool.Pool }

// Read returns the subject record or nil if absent.
func (p Postgres) Read(ctx context.Context, id string) (*Record, error) {
	var result *Record
	err := p.transaction(ctx, id, nil, &result)
	return result, err
}

// Edit serializes changes for one subject and rolls back on callback errors.
func (p Postgres) Edit(ctx context.Context, id string, edit func(*Record) (*Record, error)) error {
	return p.transaction(ctx, id, edit, nil)
}

func (p Postgres) transaction(ctx context.Context, id string, edit func(*Record) (*Record, error), out **Record) error {
	if !validText(id) {
		return ErrInvalid
	}
	return safeStore(ctx, pgx.BeginTxFunc(ctx, p.Pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		q := postgres.New(tx)
		if err := q.Scope(ctx, id); err != nil {
			return err
		}
		if edit != nil {
			// Serialize creation too. A row lock alone cannot lock an absent row.
			if err := q.LockSubject(ctx, id); err != nil {
				return err
			}
		}
		row, err := q.Read(ctx, id)
		var r *Record
		if err == nil {
			r = &Record{Model{Provider(row.Provider), row.Endpoint, row.Model}, NewSecret(string(row.SealedKey))}
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if edit == nil {
			*out = r
			return nil
		}
		next, err := edit(r)
		if err != nil {
			return err
		}
		if next == nil {
			return q.Remove(ctx, id)
		}
		return q.Save(ctx, postgres.SaveParams{SubjectID: id, Provider: string(next.model.Provider), Endpoint: next.model.Endpoint, Model: next.model.Name, SealedKey: []byte(next.sealed.value())})
	}))
}
