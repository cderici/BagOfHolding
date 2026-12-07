package store

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Pool gives the tests of this package direct access to the database.
func (s *Store) Pool() *pgxpool.Pool { return s.pool }

var SearchText = searchText

// HolderLookup finds the item that has a number.
type HolderLookup = func(ctx context.Context, number int) (id int64, found bool, err error)

// WrapHolder replaces the store's lookup of the item that has a number
// with wrap applied to the current lookup.
func WrapHolder(s *Store, wrap func(HolderLookup) HolderLookup) { s.holder = wrap(s.holder) }

var Migrations = migrations

// MigrationVersions returns the versions of the embedded migrations.
func MigrationVersions() []int {
	ms, err := migrations(migrationFiles)
	if err != nil {
		panic(err)
	}
	var vs []int
	for _, m := range ms {
		vs = append(vs, m.version)
	}
	return vs
}
