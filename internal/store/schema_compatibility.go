package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// ErrUnsupportedSchema prevents an older binary from initializing a database it
// does not understand. Database upgrades are offline operations, not hot DDL.
var ErrUnsupportedSchema = errors.New("database schema is not supported by this version; use a matching binary or restore a compatible backup")

// Migration 3 is a semantic downgrade fence for provider admission guards.
// The portable backup frame format remains version 2; the migration history
// carries the minimum reader capability independently of that envelope.
const maxSchemaMigrationVersion = 3
const providerSuspensionMigrationVersion = 3

type schemaQuerier interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func validateMigrationVersions(ctx context.Context, q schemaQuerier) error {
	rows, err := q.QueryContext(ctx, `SELECT version FROM schema_migrations ORDER BY version`)
	if err != nil {
		return err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var version int
		if err = rows.Scan(&version); err != nil {
			return err
		}
		n++
		if version != n || version > maxSchemaMigrationVersion {
			return fmt.Errorf("unsupported migration version %d", version)
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if n == 0 {
		return errors.New("missing migration history")
	}
	if n < maxSchemaMigrationVersion {
		return fmt.Errorf("schema migration version %d requires upgrade to version %d", n, maxSchemaMigrationVersion)
	}
	return nil
}

// Only empty databases and the explicitly supported migrated shapes can be
// initialized. Missing arbitrary tables is not a repair strategy.
func validateExistingSchema(ctx context.Context, q schemaQuerier) error {
	rows, err := q.QueryContext(ctx, `SELECT name FROM sqlite_schema WHERE type='table' AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		return err
	}
	var tables []string
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			rows.Close()
			return err
		}
		tables = append(tables, name)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if len(tables) == 0 {
		return nil
	}
	if err = validateBackupSchema(ctx, q); err != nil {
		return err
	}
	return validateMigrationVersions(ctx, q)
}

func unsupportedSchema(err error) error {
	return fmt.Errorf("%w: %v", ErrUnsupportedSchema, err)
}
