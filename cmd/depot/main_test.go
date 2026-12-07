package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/cderici/depot/internal/auth"
	"github.com/cderici/depot/internal/clock"
	"github.com/cderici/depot/internal/store"
	"github.com/cderici/depot/internal/store/storetest"
)

var ctx = context.Background()

// testEnv returns a valid environment whose database URL file names a
// new, empty database.
func testEnv(t *testing.T) map[string]string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "db")
	if err := os.WriteFile(file, []byte(storetest.URL(t)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return map[string]string{
		"DEPOT_PUBLIC_URL":        "https://depot.example.com",
		"DEPOT_DATABASE_URL_FILE": file,
	}
}

func getenv(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

// runCmd runs the command line and returns its exit code, standard output
// and standard error.
func runCmd(env map[string]string, stdin string, args ...string) (int, string, string) {
	var out, errOut bytes.Buffer
	code := run(ctx, args, getenv(env), strings.NewReader(stdin), &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestUsageErrors(t *testing.T) {
	env := testEnv(t)
	for _, args := range [][]string{
		nil,
		{"admin"},
		{"admin", "bogus"},
		{"admin", "passkey"},
		{"admin", "passkey", "list", "extra"},
		{"admin", "passkey", "delete"},
		{"admin", "passkey", "delete", "ab", "cd"},
		{"admin", "sessions"},
		{"admin", "sessions", "revoke", "now"},
		{"admin", "enroll"},
		{"admin", "enroll", "Ada"},
		{"admin", "enroll", "--name"},
		{"admin", "enroll", "--name", "Ada", "extra"},
		{"admin", "enroll", "--bogus", "--name", "Ada"},
		{"admin", "passkey", "list", "--name", "Ada"},
		{"admin", "import"},
		{"admin", "import", "a.csv", "b.csv"},
		{"admin", "import", "--name", "Ada", "a.csv"},
		{"serve", "x"},
	} {
		code, out, errOut := runCmd(env, "", args...)
		if code != 2 || out != "" || !strings.HasSuffix(errOut, usage) {
			t.Errorf("%q: code %d, stdout %q, stderr %q", args, code, out, errOut)
		}
	}
	code, _, errOut := runCmd(env, "", "bogus")
	if code != 2 || errOut != `depot: unknown command "bogus"`+"\n"+usage {
		t.Errorf("bogus: code %d, stderr %q", code, errOut)
	}
}

// databaseURL returns the URL in the environment's URL file.
func databaseURL(t *testing.T, env map[string]string) string {
	t.Helper()
	b, err := os.ReadFile(env["DEPOT_DATABASE_URL_FILE"])
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

// countItems returns the number of rows in the items table of the
// environment's database, or -1 when the table doesn't exist.
func countItems(t *testing.T, env map[string]string) int {
	t.Helper()
	conn, err := pgx.Connect(ctx, databaseURL(t, env))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	var exists bool
	if err := conn.QueryRow(ctx, `SELECT to_regclass('items') IS NOT NULL`).Scan(&exists); err != nil {
		t.Fatal(err)
	}
	if !exists {
		return -1
	}
	var n int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM items`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

const csvFile = "number,owners,category,tags,location,contents\n1,Ada,,,Attic,coats\n2,,,,,\n"

func TestImport(t *testing.T) {
	// Go's flags stop at the file name, so a flag after it is a second
	// argument: a usage error, and nothing is imported.
	env := testEnv(t)
	code, _, errOut := runCmd(env, csvFile, "admin", "import", "-", "--dry-run")
	if code != 2 || !strings.HasSuffix(errOut, usage) || countItems(t, env) != -1 {
		t.Fatalf("a flag after the file: %d %q", code, errOut)
	}

	// A dry run needs no configuration and no database.
	code, out, errOut := runCmd(nil, csvFile, "admin", "import", "--dry-run", "-")
	if code != 0 || errOut != "" || !strings.HasPrefix(out, "The file holds 2 items. Nothing was imported (dry run).\n") {
		t.Fatalf("dry run: %d %q %q", code, out, errOut)
	}

	file := filepath.Join(t.TempDir(), "items.csv")
	if err := os.WriteFile(file, []byte(csvFile), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = runCmd(env, "", "admin", "import", file)
	if code != 0 || errOut != "" || out != "Imported 2 items.\n" || countItems(t, env) != 2 {
		t.Fatalf("import from a file: %d %q %q", code, out, errOut)
	}
	code, out, errOut = runCmd(env, csvFile, "admin", "import", "-")
	if code != 1 || out != "" || errOut != "depot: the database already has items; the import only fills a database without items\n" {
		t.Fatalf("a second import: %d %q %q", code, out, errOut)
	}

	env = testEnv(t)
	code, out, errOut = runCmd(env, csvFile, "admin", "import", "-")
	if code != 0 || out != "Imported 2 items.\n" || countItems(t, env) != 2 {
		t.Fatalf("import from standard input: %d %q %q", code, out, errOut)
	}
}

// TestDevItems checks that the made-up items of "make dev" import, with a
// dry run.
func TestDevItems(t *testing.T) {
	b, err := os.ReadFile("testdata/dev-items.csv")
	if err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runCmd(nil, string(b), "admin", "import", "--dry-run", "-")
	if code != 0 || errOut != "" || !strings.HasPrefix(out, "The file holds 20 items. Nothing was imported (dry run).\n") {
		t.Errorf("%d %q %q", code, out, errOut)
	}
}

func TestImportFailures(t *testing.T) {
	env := testEnv(t)
	bad := "number,owners,category,tags,location,contents\n1,,,,,a\n1,,,,,b\n"
	code, out, errOut := runCmd(env, bad, "admin", "import", "-")
	want := "depot: the file has 1 problem; nothing was imported:\n  lines 2, 3: number 1 is on more than one row\n"
	if code != 1 || out != "" || errOut != want || countItems(t, env) != 0 {
		t.Fatalf("a file with problems: %d %q %q", code, out, errOut)
	}
	code, out, errOut = runCmd(env, "", "admin", "import", filepath.Join(t.TempDir(), "missing.csv"))
	if code != 1 || out != "" || !strings.HasPrefix(errOut, "depot: open ") || !strings.HasSuffix(errOut, "missing.csv: no such file or directory\n") {
		t.Fatalf("a missing file: %d %q %q", code, out, errOut)
	}
	code, _, errOut = runCmd(map[string]string{}, csvFile, "admin", "import", "-")
	if code != 1 || !strings.HasPrefix(errOut, "depot: DEPOT_PUBLIC_URL: required") {
		t.Fatalf("an import without configuration: %d %q", code, errOut)
	}
}

func TestConfigErrors(t *testing.T) {
	env := testEnv(t)
	delete(env, "DEPOT_PUBLIC_URL")
	code, out, errOut := runCmd(env, "", "admin", "sessions", "revoke")
	if code != 1 || out != "" || errOut != "depot: DEPOT_PUBLIC_URL: required\n" {
		t.Fatalf("no public URL: %d %q %q", code, out, errOut)
	}
	env = testEnv(t)
	env["DEPOT_DATABASE_URL_FILE"] = filepath.Join(t.TempDir(), "missing")
	code, _, errOut = runCmd(env, "", "admin", "sessions", "revoke")
	if code != 1 || !strings.HasPrefix(errOut, "depot: DEPOT_DATABASE_URL_FILE: open ") {
		t.Fatalf("missing URL file: %d %q", code, errOut)
	}
	// A URL that can't be parsed: the error doesn't show the password.
	env = testEnv(t)
	if err := os.WriteFile(env["DEPOT_DATABASE_URL_FILE"], []byte("postgres://depot:s3cretpw@db.example:99999/depot\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = runCmd(env, "", "admin", "sessions", "revoke")
	if code != 1 || out != "" || errOut != "depot: database URL: pgx refuses it; its message isn't shown because it can quote the password\n" {
		t.Fatalf("a malformed URL: %d %q %q", code, out, errOut)
	}
	// An "@" in the password that isn't percent-encoded.
	if err := os.WriteFile(env["DEPOT_DATABASE_URL_FILE"], []byte("postgres://depot:s3cr@tpw@127.0.0.1:1/depot\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = runCmd(env, "", "admin", "sessions", "revoke")
	if code != 1 || out != "" || !strings.HasPrefix(errOut, "depot: DEPOT_DATABASE_URL_FILE: the URL can't be read; ") ||
		strings.Contains(errOut, "s3cr") || strings.Contains(errOut, "tpw") {
		t.Fatalf("an unencoded @: %d %q %q", code, out, errOut)
	}
}

// TestAdminCommands runs the commands against a new database: the first
// applies the migrations.
func TestAdminCommands(t *testing.T) {
	env := testEnv(t)
	code, out, errOut := runCmd(env, "", "admin", "passkey", "list")
	if code != 0 || errOut != "" || out != "No passkeys. Run \"depot admin enroll --name NAME\" to add one.\n" {
		t.Fatalf("passkey list: %d %q %q", code, out, errOut)
	}
	code, out, errOut = runCmd(env, "", "admin", "enroll", "--name", "Ada")
	head, link, _ := strings.Cut(strings.TrimSuffix(out, "\n"), "\n")
	token, ok := strings.CutPrefix(link, "https://depot.example.com/enroll#t=")
	if code != 0 || errOut != "" || !strings.HasPrefix(head, "Open this link on the new device. It works once, until ") || !ok {
		t.Fatalf("enroll: %d %q %q", code, out, errOut)
	}
	// The printed token starts a registration.
	st, err := store.Open(ctx, databaseURL(t, env))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	a, err := auth.New(st.Auth(), clock.Real{}, auth.DefaultConfig("depot.example.com", "https://depot.example.com", "Depot"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.BeginRegistration(ctx, token, "laptop"); err != nil {
		t.Fatalf("the printed token: %v", err)
	}
	code, out, errOut = runCmd(env, "", "admin", "enroll", "--name=a\tb")
	if code != 1 || out != "" || !strings.HasPrefix(errOut, "depot: auth: a user name is 1 to 60 characters") {
		t.Fatalf("enroll with a bad name: %d %q %q", code, out, errOut)
	}
	code, out, errOut = runCmd(env, "", "admin", "sessions", "revoke")
	if code != 0 || errOut != "" || out != "Ended 0 sessions. Every device must sign in again.\n" {
		t.Fatalf("sessions revoke: %d %q %q", code, out, errOut)
	}
	code, out, errOut = runCmd(env, "", "admin", "passkey", "delete", "ab")
	if code != 1 || out != "" || errOut != "depot: auth: not found: no passkey id starts with ab\n" {
		t.Fatalf("passkey delete: %d %q %q", code, out, errOut)
	}
}
