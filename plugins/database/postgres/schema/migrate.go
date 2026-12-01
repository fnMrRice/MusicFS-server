// Package schema 保存并应用 PostgreSQL 原生建库与迁移 SQL。
package schema

import (
	"context"
	"database/sql"
	"embed"
	"fmt"

	"github.com/fnMrRice/MusicFS-server/plugins/database/migrationfiles"
)

const Version = 13

//go:embed *.sql
var migrations embed.FS

// Migrate 在持有同一数据库的事务锁后检查版本，避免多个实例同时建表。
func Migrate(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(1978594171, 1)"); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS postgres_schema_migrations(version BIGINT PRIMARY KEY)"); err != nil {
		return err
	}
	var current int
	if err := tx.QueryRowContext(ctx, "SELECT coalesce(max(version),0) FROM postgres_schema_migrations").Scan(&current); err != nil {
		return err
	}
	if current < 0 || current > Version {
		return fmt.Errorf("database schema version %d is outside supported versions 0 to %d", current, Version)
	}
	steps, err := migrationfiles.LoadFrom(migrations)
	if err != nil {
		return err
	}
	if len(steps) != Version {
		return fmt.Errorf("expected %d PostgreSQL migrations, found %d", Version, len(steps))
	}
	for _, step := range steps[current:] {
		if _, err := tx.ExecContext(ctx, step.SQL); err != nil {
			return fmt.Errorf("applying PostgreSQL migration %03d: %w", step.Version, err)
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO postgres_schema_migrations(version) VALUES ($1)", step.Version); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// CheckVersion 离线维护仅读取现有结构，不创建或升级数据库。
func CheckVersion(ctx context.Context, db *sql.DB) error {
	var current int
	if err := db.QueryRowContext(ctx, "SELECT coalesce(max(version),0) FROM postgres_schema_migrations").Scan(&current); err != nil {
		return err
	}
	if current != Version {
		return fmt.Errorf("expected database schema version %d, found %d", Version, current)
	}
	return nil
}
