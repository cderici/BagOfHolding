// Package storetest gives each test its own Postgres database with Depot's
// schema. It needs DEPOT_TEST_DATABASE_URL, a URL of a throwaway Postgres
// server with a superuser (make test starts one); without it, tests fail.
package storetest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"os"
	"sync"
	"testing"

	"github.com/cderici/depot/internal/store"
	"github.com/jackc/pgx/v5"
)

var (
	templateOnce sync.Once
	templateName string
	templateErr  error
)

func randomName(prefix string) string {
	b := make([]byte, 8)
	rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

// ServerURL returns DEPOT_TEST_DATABASE_URL, the URL of the test
// server's superuser.
func ServerURL(t testing.TB) string {
	t.Helper()
	return serverURL(t).String()
}

// serverURL returns DEPOT_TEST_DATABASE_URL, failing the test without it.
func serverURL(t testing.TB) *url.URL {
	t.Helper()
	raw := os.Getenv("DEPOT_TEST_DATABASE_URL")
	if raw == "" {
		t.Fatal("DEPOT_TEST_DATABASE_URL is not set; run the tests with make test")
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("DEPOT_TEST_DATABASE_URL: %v", err)
	}
	return u
}

func withDatabase(u *url.URL, name string) string {
	c := *u
	c.Path = "/" + name
	return c.String()
}

// URL creates an empty database and returns its URL. The database is
// dropped when the test ends.
func URL(t testing.TB) string {
	t.Helper()
	return create(t, "")
}

// create makes a database, copied from template when it isn't "".
func create(t testing.TB, template string) string {
	t.Helper()
	u := serverURL(t)
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, u.String())
	if err != nil {
		t.Fatalf("connect to the test server: %v", err)
	}
	defer admin.Close(ctx)
	name := randomName("depot_test_")
	sql := "CREATE DATABASE " + name
	if template != "" {
		sql += " TEMPLATE " + template
	}
	if _, err := admin.Exec(ctx, sql); err != nil {
		t.Fatalf("create database: %v", err)
	}
	t.Cleanup(func() {
		ctx := context.Background()
		admin, err := pgx.Connect(ctx, u.String())
		if err != nil {
			t.Errorf("connect to the test server: %v", err)
			return
		}
		defer admin.Close(ctx)
		if _, err := admin.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Errorf("drop database: %v", err)
		}
	})
	return withDatabase(u, name)
}

// template returns a database with every migration applied, made once
// per test binary. Test databases are copied from it, which is much
// faster than migrating each one.
func template(t testing.TB) string {
	t.Helper()
	u := serverURL(t)
	templateOnce.Do(func() {
		ctx := context.Background()
		admin, err := pgx.Connect(ctx, u.String())
		if err != nil {
			templateErr = err
			return
		}
		defer admin.Close(ctx)
		name := randomName("depot_template_")
		if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
			templateErr = err
			return
		}
		s, err := store.Open(ctx, withDatabase(u, name))
		if err != nil {
			templateErr = err
			return
		}
		s.Close()
		templateName = name
	})
	if templateErr != nil {
		t.Fatalf("template database: %v", templateErr)
	}
	return templateName
}

// MigratedURL creates a database with Depot's schema and returns its URL.
// The database is dropped when the test ends.
func MigratedURL(t testing.TB) string {
	t.Helper()
	return create(t, template(t))
}

// Open returns a store on a new database with Depot's schema. The store
// is closed and the database dropped when the test ends.
func Open(t testing.TB) *store.Store {
	t.Helper()
	s, err := store.Open(context.Background(), MigratedURL(t))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(s.Close)
	return s
}
