// SPDX-License-Identifier: Apache-2.0

// Package postgres provides migrations and queries for subject settings.
package postgres

import (
	"context"
	"embed"
	"io/fs"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Migrate applies pending migrations or rolls back one migration.
func Migrate(ctx context.Context, pool *pgxpool.Pool, down bool) error {
	files, err := fs.Sub(migrations, "migrations")
	if err != nil {
		return err
	}
	db := stdlib.OpenDBFromPool(pool)
	defer func() { _ = db.Close() }()
	p, err := goose.NewProvider(goose.DialectPostgres, db, files, goose.WithTableName("ai_go_version"), goose.WithAllowOutofOrder(true), goose.WithDisableGlobalRegistry(true))
	if err != nil {
		return err
	}
	if down {
		_, err = p.Down(ctx)
	} else {
		_, err = p.Up(ctx)
	}
	return err
}
