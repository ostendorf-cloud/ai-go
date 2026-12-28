// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/ostendorf-cloud/ai-go/internal/postgres"
)

// Migrate applies all outstanding migrations as the database owner.
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	return postgres.Migrate(ctx, pool, false)
}

// Down rolls back one migration as the database owner.
func Down(ctx context.Context, pool *pgxpool.Pool) error { return postgres.Migrate(ctx, pool, true) }
