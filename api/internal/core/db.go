// Package core holds what every feature shares: the database, models, HTTP helpers, events and jobs.
package core

import (
	"context"
	_ "embed"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed schema.sql
var schema string

// All times in Nightjar are UTC, including those pgx scans into the local zone.
func init() { time.Local = time.UTC }

// Q is satisfied by both the pool and a transaction. Begin on a transaction opens a savepoint.
type Q interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Open connects and creates missing tables.
func Open(ctx context.Context, url string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	cfg.MaxConns = 4
	cfg.ConnConfig.RuntimeParams["timezone"] = "UTC" // casts between date and timestamptz follow the session zone
	db, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	err = Tx(ctx, db, func(tx Q) error {
		// The lock stops replicas that start together from racing each other.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(6768)"); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, schema)
		return err
	})
	if err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// Tx commits when fn returns nil and rolls back otherwise.
func Tx(ctx context.Context, q Q, fn func(Q) error) error {
	return pgx.BeginFunc(ctx, q, func(tx pgx.Tx) error { return fn(tx) })
}

// All reads every row into T by column name (`db` tags). It returns [] and never nil, so JSON gets a list.
func All[T any](ctx context.Context, q Q, sql string, args ...any) ([]T, error) {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[T])
}

// One reads a single row into T. It returns pgx.ErrNoRows when there is none.
func One[T any](ctx context.Context, q Q, sql string, args ...any) (T, error) {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		var zero T
		return zero, err
	}
	return pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[T])
}

// Now is the current time at the precision Postgres stores.
func Now() time.Time { return time.Now().UTC().Truncate(time.Microsecond) }

// Clip makes s storable as Postgres text of at most max characters.
func Clip(s string, max int) string {
	r := []rune(strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), ""))
	return string(r[:min(len(r), max)])
}

func Env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func EnvInt(name string, fallback int) int {
	if n, err := strconv.Atoi(os.Getenv(name)); err == nil {
		return n
	}
	return fallback
}
