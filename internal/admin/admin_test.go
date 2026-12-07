package admin_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/cderici/depot/internal/admin"
	"github.com/cderici/depot/internal/auth"
	"github.com/cderici/depot/internal/clock"
	"github.com/cderici/depot/internal/store"
	"github.com/cderici/depot/internal/store/storetest"
)

var (
	ctx = context.Background()
	t0  = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
)

const origin = "https://depot.example.com"

func link(token string) string { return origin + "/enroll#t=" + token }

// env is a migrated test database with the real services on it.
type env struct {
	t     *testing.T
	url   string
	st    *store.Store
	clock *clock.Fake
	auth  *auth.Service
}

func newEnv(t *testing.T) *env {
	t.Helper()
	url := storetest.MigratedURL(t)
	st, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	clk := clock.NewFake(t0)
	a, err := auth.New(st.Auth(), clk, auth.DefaultConfig("depot.example.com", origin, "Depot"))
	if err != nil {
		t.Fatal(err)
	}
	return &env{t: t, url: url, st: st, clock: clk, auth: a}
}

// count runs a query that returns one number.
func (e *env) count(sql string) int {
	e.t.Helper()
	conn, err := pgx.Connect(ctx, e.url)
	if err != nil {
		e.t.Fatal(err)
	}
	defer conn.Close(ctx)
	var n int
	if err := conn.QueryRow(ctx, sql).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// addPasskey stores a passkey with the given id for the user called name
// (created when new), and n sessions for it. The ceremonies that make
// real passkeys are tested in package auth.
func (e *env) addPasskey(name string, id []byte, label string, created, used time.Time, sessions int) {
	e.t.Helper()
	err := e.st.Auth().WithTx(ctx, func(tx auth.TxRepo) error {
		u, _, err := tx.EnsureUser(name, strings.ToLower(name), append([]byte("handle-"), id...), created)
		if err != nil {
			return err
		}
		if err := tx.InsertPasskey(auth.Passkey{ID: id, UserID: u.ID, Credential: []byte("{}"), Label: label, CreatedAt: created}); err != nil {
			return err
		}
		if !used.IsZero() {
			if _, err := tx.RecordPasskeyUse(id, []byte("{}"), used); err != nil {
				return err
			}
		}
		for i := range sessions {
			h := sha256.Sum256(append([]byte{byte(i)}, id...))
			s := auth.Session{ID: h[:], UserID: u.ID, PasskeyID: id, CreatedAt: created, ExpiresAt: t0.Add(24 * time.Hour)}
			if err := tx.InsertSession(s); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		e.t.Fatal(err)
	}
}

func TestEnrollPrintsAWorkingLink(t *testing.T) {
	e := newEnv(t)
	var out bytes.Buffer
	if err := admin.Enroll(ctx, e.auth, link, "İpek", &out); err != nil {
		t.Fatal(err)
	}
	head, url, ok := strings.Cut(strings.TrimSuffix(out.String(), "\n"), "\n")
	if !ok || head != "Open this link on the new device. It works once, until 2026-12-01T12:15:00Z:" {
		t.Fatalf("output %q", out.String())
	}
	token, ok := strings.CutPrefix(url, origin+"/enroll#t=")
	if !ok || token == "" {
		t.Fatalf("link %q", url)
	}
	if _, err := e.auth.BeginRegistration(ctx, token, "laptop"); err != nil {
		t.Fatalf("the printed token doesn't work: %v", err)
	}
	// The same name in other letter case is the same user.
	out.Reset()
	if err := admin.Enroll(ctx, e.auth, link, "İPEK", &out); err != nil {
		t.Fatal(err)
	}
	if n := e.count("SELECT count(*) FROM users"); n != 1 {
		t.Fatalf("%d users", n)
	}
	if err := admin.Enroll(ctx, e.auth, link, "Bora", &out); err != nil {
		t.Fatal(err)
	}
	if n := e.count("SELECT count(*) FROM users"); n != 2 {
		t.Fatalf("%d users after a new name", n)
	}
}

func TestEnrollFailures(t *testing.T) {
	e := newEnv(t)
	var out bytes.Buffer
	if err := admin.Enroll(ctx, e.auth, link, "a\tb", &out); !errors.Is(err, auth.ErrInvalidName) || out.Len() != 0 {
		t.Fatalf("invalid name: %v, printed %q", err, out.String())
	}
	e.st.Close()
	if err := admin.Enroll(ctx, e.auth, link, "Ada", &out); err == nil || out.Len() != 0 {
		t.Fatalf("closed database: %v, printed %q", err, out.String())
	}
}

func TestPasskeyList(t *testing.T) {
	e := newEnv(t)
	var out bytes.Buffer
	if err := admin.PasskeyList(ctx, e.auth, &out); err != nil {
		t.Fatal(err)
	}
	if out.String() != "No passkeys. Run \"depot admin enroll --name NAME\" to add one.\n" {
		t.Fatalf("empty list: %q", out.String())
	}
	e.addPasskey("Ada", []byte{0x3f, 0x2a, 1, 2, 3, 4, 5, 6, 7, 8}, "laptop", t0, t0.Add(90*time.Minute), 0)
	e.addPasskey("Bora Kaya", []byte{0xab, 0xcd}, "phone", t0.Add(time.Hour), time.Time{}, 0)
	out.Reset()
	if err := admin.PasskeyList(ctx, e.auth, &out); err != nil {
		t.Fatal(err)
	}
	want := "" +
		"ID            USER       LABEL   CREATED            LAST USED\n" +
		"3f2a01020304  Ada        laptop  2026-12-01 12:00Z  2026-12-01 13:30Z\n" +
		"abcd          Bora Kaya  phone   2026-12-01 13:00Z  never\n"
	if out.String() != want {
		t.Fatalf("list:\n%s\nwant\n%s", out.String(), want)
	}
}

func TestPasskeyDelete(t *testing.T) {
	e := newEnv(t)
	e.addPasskey("Ada", []byte{0x3f, 0x2a, 1}, "laptop", t0, time.Time{}, 2)
	e.addPasskey("Ada", []byte{0x3f, 0x2b, 1}, "phone", t0, time.Time{}, 1)
	var out bytes.Buffer
	if err := admin.PasskeyDelete(ctx, e.auth, "3f", &out); !errors.Is(err, auth.ErrAmbiguous) || out.Len() != 0 {
		t.Fatalf("ambiguous prefix: %v, printed %q", err, out.String())
	}
	if err := admin.PasskeyDelete(ctx, e.auth, "99", &out); !errors.Is(err, auth.ErrNotFound) || out.Len() != 0 {
		t.Fatalf("unknown prefix: %v, printed %q", err, out.String())
	}
	if err := admin.PasskeyDelete(ctx, e.auth, "xyz", &out); !errors.Is(err, auth.ErrBadPrefix) || out.Len() != 0 {
		t.Fatalf("bad prefix: %v, printed %q", err, out.String())
	}
	if n := e.count("SELECT count(*) FROM passkeys"); n != 2 {
		t.Fatalf("a refused delete removed passkeys: %d left", n)
	}
	if err := admin.PasskeyDelete(ctx, e.auth, "3F2A", &out); err != nil {
		t.Fatal(err)
	}
	if out.String() != "Deleted passkey 3f2a01 (laptop) of Ada and ended its sessions.\n" {
		t.Fatalf("delete: %q", out.String())
	}
	if n := e.count("SELECT count(*) FROM sessions"); n != 1 {
		t.Fatalf("%d sessions left, want the other passkey's 1", n)
	}
	out.Reset()
	if err := admin.PasskeyDelete(ctx, e.auth, "3f2b01", &out); err != nil {
		t.Fatal(err)
	}
	want := "Deleted passkey 3f2b01 (phone) of Ada and ended its sessions.\n" +
		"No passkeys are left. Run \"depot admin enroll --name NAME\" to add one.\n"
	if out.String() != want {
		t.Fatalf("the last delete: %q", out.String())
	}
}

func TestSessionsRevoke(t *testing.T) {
	e := newEnv(t)
	for _, tc := range []struct {
		sessions int
		want     string
	}{
		{0, "Ended 0 sessions. Every device must sign in again.\n"},
		{1, "Ended 1 session. Every device must sign in again.\n"},
		{2, "Ended 2 sessions. Every device must sign in again.\n"},
	} {
		if tc.sessions > 0 {
			e.addPasskey("Ada", []byte{byte(tc.sessions)}, "laptop", t0, time.Time{}, tc.sessions)
		}
		var out bytes.Buffer
		if err := admin.SessionsRevoke(ctx, e.auth, &out); err != nil || out.String() != tc.want {
			t.Fatalf("%d sessions: %v %q", tc.sessions, err, out.String())
		}
	}
	if n := e.count("SELECT count(*) FROM audit_log WHERE event = 'sessions.revoked' AND ip = 'local'"); n != 3 {
		t.Fatalf("%d audit rows", n)
	}
}
