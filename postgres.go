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
	err := p.transaction(ctx, id, false, func(q *postgres.Queries) error {
		row, err := q.Read(ctx, id)
		result, err = record(row, err)
		return err
	})
	return result, err
}

func record(row postgres.ReadRow, err error) (*Record, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r := &Record{model: Model{Provider(row.Provider), row.Endpoint, row.Model}, sealed: NewSecret(string(row.SealedKey))}
	if row.SupplierID != nil {
		r.supplier = *row.SupplierID
	}
	return r, nil
}

// Edit serializes changes for one subject and rolls back on callback errors.
func (p Postgres) Edit(ctx context.Context, id string, edit func(*Record) (*Record, error)) error {
	return p.transaction(ctx, id, true, func(q *postgres.Queries) error {
		// Account cleanup takes no subject lock. Keep it from deleting a key
		// between an omitted-key read and the upsert.
		row, err := q.ReadForEdit(ctx, id)
		r, err := record(postgres.ReadRow(row), err)
		if err != nil {
			return err
		}
		next, err := edit(r)
		if err != nil {
			return err
		}
		if next == nil {
			return q.Remove(ctx, id)
		}
		var supplier *string
		if next.supplier != "" {
			supplier = &next.supplier
		}
		return q.Save(ctx, postgres.SaveParams{
			SubjectID: id, Provider: string(next.model.Provider), Endpoint: next.model.Endpoint,
			Model: next.model.Name, SealedKey: []byte(next.sealed.value()), SupplierID: supplier,
		})
	})
}

// RemoveForSupplier deletes only the matching subject and supplier pair.
// It succeeds if absent and works even when own selection is disabled.
func (p Postgres) RemoveForSupplier(ctx context.Context, id, supplier string) error {
	if !validText(supplier) {
		return ErrInvalid
	}
	return p.transaction(ctx, id, true, func(q *postgres.Queries) error {
		return q.RemoveForSupplier(ctx, postgres.RemoveForSupplierParams{SubjectID: id, Supplier: supplier})
	})
}

func (p Postgres) transaction(ctx context.Context, id string, write bool, run func(*postgres.Queries) error) error {
	if !validText(id) {
		return ErrInvalid
	}
	if p.Pool == nil {
		return ErrStorage
	}
	return safeStore(ctx, pgx.BeginTxFunc(ctx, p.Pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		q := postgres.New(tx)
		if err := q.Scope(ctx, id); err != nil {
			return err
		}
		if write {
			// Serialize creation too. A row lock alone cannot lock an absent row.
			if err := q.LockSubject(ctx, id); err != nil {
				return err
			}
		}
		return run(q)
	}))
}

// PostgresCleanup requires a dedicated BYPASSRLS pool with DELETE and
// SELECT(supplier_id) on ai_models. Keep it separate from the runtime pool.
type PostgresCleanup struct{ Pool *pgxpool.Pool }

// RemoveAllForSupplier deletes this supplier's models across subjects.
// Authorize account deletion and stop further saves first. No match succeeds.
func (p PostgresCleanup) RemoveAllForSupplier(ctx context.Context, supplier string) error {
	if !validText(supplier) {
		return ErrInvalid
	}
	if p.Pool == nil {
		return ErrStorage
	}
	return safeStore(ctx, pgx.BeginFunc(ctx, p.Pool, func(tx pgx.Tx) error {
		q := postgres.New(tx)
		if err := q.DisableFiltering(ctx); err != nil {
			return err
		}
		return q.RemoveAllForSupplier(ctx, supplier)
	}))
}
