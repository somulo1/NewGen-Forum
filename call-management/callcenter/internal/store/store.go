// Package store opens the databases and runs work inside a transaction scoped to one organisation.
package store

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"callcenter/internal/httpx"
)

//go:embed migrations/*.sql
var migrations embed.FS

type Store struct {
	App   *pgxpool.Pool // application role: row-level security applies
	Owner *pgxpool.Pool // owner role: migrations, partitions and operator changes only
}

func Open(ctx context.Context, appURL, ownerURL string) (*Store, error) {
	app, err := pgxpool.New(ctx, appURL)
	if err != nil {
		return nil, fmt.Errorf("app database: %w", err)
	}
	owner, err := pgxpool.New(ctx, ownerURL)
	if err != nil {
		app.Close()
		return nil, fmt.Errorf("owner database: %w", err)
	}
	return &Store{App: app, Owner: owner}, nil
}

func (s *Store) Close() { s.App.Close(); s.Owner.Close() }

// WithOrg runs fn in a transaction that sees only org's rows.
func (s *Store) WithOrg(ctx context.Context, org uuid.UUID, fn func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, s.App, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `select set_config('cc.org', $1, true)`, org.String()); err != nil {
			return err
		}
		return fn(tx)
	})
}

// Migrate applies the embedded migrations in order, once each, under a lock so replicas starting together do not race.
func (s *Store) Migrate(ctx context.Context) error {
	names, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return err
	}
	sort.Strings(names)
	return pgx.BeginFunc(ctx, s.Owner, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(7700101)`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `create table if not exists public.cc_migrations (name text primary key, applied_at timestamptz not null default now())`); err != nil {
			return err
		}
		for _, n := range names {
			name := strings.TrimPrefix(n, "migrations/")
			var done bool
			if err := tx.QueryRow(ctx, `select exists (select 1 from public.cc_migrations where name = $1)`, name).Scan(&done); err != nil {
				return err
			}
			if done {
				continue
			}
			sql, err := migrations.ReadFile(n)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, string(sql)); err != nil {
				return fmt.Errorf("migration %s: %w", name, err)
			}
			if _, err := tx.Exec(ctx, `insert into public.cc_migrations (name) values ($1)`, name); err != nil {
				return err
			}
		}
		return nil
	})
}

// Upkeep creates the coming months' partitions; it runs at start-up and daily.
func (s *Store) Upkeep(ctx context.Context) error {
	_, err := s.Owner.Exec(ctx, `select cc.ensure_partitions(3)`)
	return err
}

// Taken turns a unique-constraint violation into a 409 with msg; other errors pass through.
func Taken(err error, msg string) error {
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		return httpx.Err(409, "taken", msg)
	}
	return err
}
