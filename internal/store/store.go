// Package store keeps Depot's data in Postgres. It implements the Store
// interface of package items.
package store

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// Store is a connection pool to Depot's database.
type Store struct {
	pool *pgxpool.Pool
	// holder finds the item that has a number; tests replace it.
	holder func(ctx context.Context, number int) (id int64, found bool, err error)
}

// Open connects to the database at url and applies the migrations that
// the database doesn't have yet.
func Open(ctx context.Context, url string) (*Store, error) {
	ms, err := migrations(migrationFiles)
	if err != nil {
		return nil, err
	}
	return open(ctx, url, ms)
}

// open connects to the database at url and applies the migrations of ms
// that the database doesn't have yet.
func open(ctx context.Context, url string, ms []migration) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		// A file error that pgx passes on, such as for an unreadable
		// sslrootcert, sslcert or sslkey, is shown with its path. pgx's
		// other messages can quote parts of the URL, such as query values
		// that hold a password, so they aren't shown.
		var pe *fs.PathError
		if errors.As(err, &pe) {
			return nil, fmt.Errorf("database URL: %w", pe)
		}
		return nil, errors.New("database URL: pgx refuses it; its message isn't shown because it can quote the password")
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	s := &Store{pool: pool}
	s.holder = s.liveHolder
	if err := s.migrate(ctx, ms); err != nil {
		pool.Close()
		return nil, err
	}
	return s, nil
}

// Close closes every connection.
func (s *Store) Close() { s.pool.Close() }

// Ping checks that the database answers.
func (s *Store) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

type migration struct {
	version int
	name    string
	sql     string
}

var migrationName = regexp.MustCompile(`^([0-9]{3})_[a-z0-9_]+\.sql$`)

// migrations returns the migrations in the directory "migrations" of
// fsys, in order. Their versions must run 1, 2, 3, … without gaps.
func migrations(fsys fs.FS) ([]migration, error) {
	entries, err := fs.ReadDir(fsys, "migrations")
	if err != nil {
		return nil, err
	}
	var ms []migration
	for _, e := range entries {
		m := migrationName.FindStringSubmatch(e.Name())
		if m == nil {
			return nil, fmt.Errorf("migration file %q: name must look like 001_name.sql", e.Name())
		}
		v, _ := strconv.Atoi(m[1])
		data, err := fs.ReadFile(fsys, "migrations/"+e.Name())
		if err != nil {
			return nil, err
		}
		ms = append(ms, migration{version: v, name: e.Name(), sql: string(data)})
	}
	slices.SortFunc(ms, func(a, b migration) int { return a.version - b.version })
	for i, m := range ms {
		if m.version != i+1 {
			return nil, fmt.Errorf("migration %s: expected version %d", m.name, i+1)
		}
	}
	return ms, nil
}

// migrationLock is the key of the advisory lock that keeps two starting
// instances from migrating at the same time.
const migrationLock = 0x6465706f74 // "depot"

// migrate applies the migrations of ms that the database doesn't have yet,
// in one transaction.
func (s *Store) migrate(ctx context.Context, ms []migration) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, migrationLock); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
			version    integer PRIMARY KEY,
			applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
			return err
		}
		var current int
		if err := tx.QueryRow(ctx, `SELECT coalesce(max(version), 0) FROM schema_migrations`).Scan(&current); err != nil {
			return err
		}
		if current > len(ms) {
			return fmt.Errorf("the database schema has version %d, newer than this program's %d; run a newer Depot", current, len(ms))
		}
		for _, m := range ms[current:] {
			if _, err := tx.Exec(ctx, m.sql); err != nil {
				return fmt.Errorf("migration %s: %w", m.name, err)
			}
			if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (version) VALUES ($1)`, m.version); err != nil {
				return err
			}
		}
		return nil
	})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "42501" { // insufficient_privilege
		return fmt.Errorf("the database role can't create Depot's tables; it must own the database, because since PostgreSQL 15 only the owner may create tables in the public schema: %w", err)
	}
	return err
}
