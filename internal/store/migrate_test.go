package store_test

import (
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/cderici/depot/internal/store"
	"github.com/cderici/depot/internal/store/storetest"
	"github.com/jackc/pgx/v5"
)

func TestMigrationFiles(t *testing.T) {
	if got := store.MigrationVersions(); !reflect.DeepEqual(got, []int{1, 2, 3}) {
		t.Fatalf("versions %v", got)
	}
	file := func(s string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(s)} }
	bad := []struct {
		files fstest.MapFS
		want  string
	}{
		{fstest.MapFS{"migrations/001_a.sql": file(""), "migrations/003_c.sql": file("")}, "migration 003_c.sql: expected version 2"},
		{fstest.MapFS{"migrations/002_b.sql": file("")}, "migration 002_b.sql: expected version 1"},
		{fstest.MapFS{"migrations/1_a.sql": file("")}, `migration file "1_a.sql": name must look like 001_name.sql`},
	}
	for _, c := range bad {
		if _, err := store.Migrations(c.files); err == nil || err.Error() != c.want {
			t.Errorf("error %v, want %q", err, c.want)
		}
	}
}

func TestOpenTwiceAndNewerSchema(t *testing.T) {
	url := storetest.URL(t)
	s, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = store.Open(ctx, url) // nothing left to migrate
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pool().Exec(ctx, `INSERT INTO schema_migrations (version) VALUES (99)`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	_, err = store.Open(ctx, url)
	want := "the database schema has version 99, newer than this program's 3; run a newer Depot"
	if err == nil || err.Error() != want {
		t.Fatalf("Open = %v, want %q", err, want)
	}
}

// roleURL creates a login role and returns the server URL for it,
// pointing at database db. The role is dropped when the test ends.
func roleURL(t *testing.T, admin *pgx.Conn, role, db string) string {
	t.Helper()
	if _, err := admin.Exec(ctx, "CREATE ROLE "+role+" LOGIN PASSWORD 'pw'"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(ctx, "DROP DATABASE IF EXISTS "+db+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
		if _, err := admin.Exec(ctx, "DROP ROLE "+role); err != nil {
			t.Error(err)
		}
	})
	u, err := url.Parse(storetest.ServerURL(t))
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword(role, "pw")
	u.Path = "/" + db
	return u.String()
}

func adminConn(t *testing.T) *pgx.Conn {
	t.Helper()
	c, err := pgx.Connect(ctx, storetest.ServerURL(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close(ctx) })
	return c
}

// unique returns prefix followed by random hex digits: roles belong to the
// whole server, so a fixed name would collide between runs.
func unique(prefix string) string {
	b := make([]byte, 8)
	rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

// TestOwnerWithoutSuperuser opens a database as its owner, a role without
// superuser rights, the way the operator guide sets it up.
func TestOwnerWithoutSuperuser(t *testing.T) {
	admin := adminConn(t)
	role, db := unique("depot_owner_"), unique("depot_owned_")
	u := roleURL(t, admin, role, db)
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+db+" OWNER "+role); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(ctx, u)
	if err != nil {
		t.Fatalf("Open as the owner: %v", err)
	}
	defer s.Close()
	var sim float64
	if err := s.Pool().QueryRow(ctx, `SELECT word_similarity('santa', 'lantern santa hat')`).Scan(&sim); err != nil || sim != 1 {
		t.Fatalf("pg_trgm: %v, %v", sim, err)
	}
}

func TestNonOwnerIsRefused(t *testing.T) {
	admin := adminConn(t)
	db := unique("depot_foreign_")
	u := roleURL(t, admin, unique("depot_guest_"), db)
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+db); err != nil {
		t.Fatal(err)
	}
	_, err := store.Open(ctx, u)
	if err == nil || !strings.HasPrefix(err.Error(), "the database role can't create Depot's tables; it must own the database") {
		t.Fatalf("Open as a role that doesn't own the database: %v", err)
	}
}

// TestConcurrentOpen starts two instances on one new database at once;
// the advisory lock lets one migrate while the other waits.
func TestConcurrentOpen(t *testing.T) {
	url := storetest.URL(t)
	var stores [2]*store.Store
	errA, errB := race(
		func() (err error) { stores[0], err = store.Open(ctx, url); return err },
		func() (err error) { stores[1], err = store.Open(ctx, url); return err },
	)
	if errA != nil || errB != nil {
		t.Fatalf("errors %v, %v", errA, errB)
	}
	defer stores[0].Close()
	defer stores[1].Close()
	var n, max int
	if err := stores[0].Pool().QueryRow(ctx, `SELECT count(*), max(version) FROM schema_migrations`).Scan(&n, &max); err != nil {
		t.Fatal(err)
	}
	if n != 3 || max != 3 {
		t.Fatalf("schema_migrations has %d rows, max version %d", n, max)
	}
}

// TestAuthMigrationGivesUsersHandles upgrades a database of schema
// version 1 that has users: each gets its own 32-byte passkey handle.
func TestAuthMigrationGivesUsersHandles(t *testing.T) {
	url := storetest.URL(t)
	old, err := store.OpenAt(ctx, url, 1)
	if err != nil {
		t.Fatal(err)
	}
	_, err = old.Pool().Exec(ctx, `INSERT INTO users (name, name_key, created_at)
		VALUES ('Ada', 'ada', now()), ('Bora', 'bora', now())`)
	old.Close()
	if err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var n, lengths, distinct int
	err = s.Pool().QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE length(webauthn_handle) = 32),
		count(DISTINCT webauthn_handle) FROM users`).Scan(&n, &lengths, &distinct)
	if err != nil || n != 2 || lengths != 2 || distinct != 2 {
		t.Fatalf("users %d, with 32-byte handles %d, distinct handles %d: %v", n, lengths, distinct, err)
	}
	_, err = s.Pool().Exec(ctx, `INSERT INTO users (name, name_key, created_at) VALUES ('Cem', 'cem', now())`)
	if err == nil || !strings.Contains(err.Error(), "webauthn_handle") {
		t.Fatalf("a user without a handle: %v", err)
	}
}

// TestOpenHidesTheURL checks that a URL pgx refuses gives an error that
// quotes no part of it: an unencoded "&" splits a password in the query
// into a password and a parameter, which pgx's message would name. A
// certificate file that the URL names and that can't be read is shown with
// its path: a missing file, a directory, or a file without read permission.
// A missing service file stays hidden: pgx doesn't pass on the file error
// for it, so Depot has no file error to show.
func TestOpenHidesTheURL(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing-ca.pem")
	key := filepath.Join(t.TempDir(), "client.key")
	if err := os.WriteFile(key, []byte("-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, url := range []string{
		"postgres://depot@127.0.0.1:1/depot?password=s3cr&tpw",
		"postgres://depot:s3cretpw@127.0.0.1:99999/depot",
		"postgres://depot:s3cretpw@127.0.0.1:1/depot?sslmode=bogus",
		"postgres://depot:s3cretpw@127.0.0.1:1/depot?service=x&servicefile=" + missing,
	} {
		_, err := store.Open(ctx, url)
		if err == nil || err.Error() != "database URL: pgx refuses it; its message isn't shown because it can quote the password" {
			t.Errorf("Open(%q): %v", url, err)
		}
	}
	for _, setting := range []string{
		"sslrootcert=" + missing,
		"sslcert=" + missing + "&sslkey=" + missing, // pgx reads the key first
		"sslcert=" + missing + "&sslkey=" + key,
	} {
		_, err := store.Open(ctx, "postgres://depot:s3cretpw@127.0.0.1:1/depot?sslmode=verify-full&"+setting)
		if err == nil || err.Error() != "database URL: open "+missing+": no such file or directory" {
			t.Errorf("%s: %v", setting, err)
		}
	}
	dir := t.TempDir()
	if _, err := store.Open(ctx, "postgres://depot:s3cretpw@127.0.0.1:1/depot?sslmode=verify-full&sslrootcert="+dir); err == nil ||
		err.Error() != "database URL: read "+dir+": is a directory" {
		t.Errorf("a directory as sslrootcert: %v", err)
	}
	t.Run("no read permission", func(t *testing.T) {
		unreadable := filepath.Join(dir, "ca.pem")
		if err := os.WriteFile(unreadable, []byte("x"), 0o000); err != nil {
			t.Fatal(err)
		}
		if f, err := os.Open(unreadable); err == nil {
			f.Close()
			t.Skip("this user reads files without read permission, like root")
		}
		_, err := store.Open(ctx, "postgres://depot:s3cretpw@127.0.0.1:1/depot?sslmode=verify-full&sslrootcert="+unreadable)
		if err == nil || err.Error() != "database URL: open "+unreadable+": permission denied" {
			t.Errorf("an unreadable sslrootcert: %v", err)
		}
	})
}
