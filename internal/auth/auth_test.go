package auth_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/descope/virtualwebauthn"
	"github.com/jackc/pgx/v5"

	"github.com/cderici/depot/internal/auth"
	"github.com/cderici/depot/internal/clock"
	"github.com/cderici/depot/internal/store"
	"github.com/cderici/depot/internal/store/storetest"
)

var (
	ctx = context.Background()
	t0  = time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
)

const origin = "https://depot.example.com"

var rp = virtualwebauthn.RelyingParty{ID: "depot.example.com", Name: "Depot", Origin: origin}

type env struct {
	st    *store.Store
	raw   *pgx.Conn // a second connection for checks the API doesn't offer
	clock *clock.Fake
	svc   *auth.Service
}

func newEnv(t *testing.T, mod ...func(*auth.Config)) *env {
	t.Helper()
	return newWrappedEnv(t, nil, mod...)
}

// newWrappedEnv is newEnv with the service's repository wrapped by wrap,
// when it isn't nil.
func newWrappedEnv(t *testing.T, wrap func(auth.Repo) auth.Repo, mod ...func(*auth.Config)) *env {
	t.Helper()
	url := storetest.MigratedURL(t)
	st, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	raw, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { raw.Close(ctx) })
	cfg := auth.DefaultConfig("depot.example.com", origin, "Depot")
	for _, m := range mod {
		m(&cfg)
	}
	clk := clock.NewFake(t0)
	var repo auth.Repo = st.Auth()
	if wrap != nil {
		repo = wrap(repo)
	}
	svc, err := auth.New(repo, clk, cfg)
	if err != nil {
		t.Fatal(err)
	}
	return &env{st: st, raw: raw, clock: clk, svc: svc}
}

// device is a software passkey holder: one authenticator with the
// credential it registered.
type device struct {
	authr virtualwebauthn.Authenticator
	cred  virtualwebauthn.Credential
}

func newDevice() *device {
	return &device{
		authr: virtualwebauthn.NewAuthenticator(),
		cred:  virtualwebauthn.NewCredential(virtualwebauthn.KeyTypeEC2),
	}
}

// begin unpacks a ceremony into its ID and options.
func begin(c auth.Ceremony, err error) (string, []byte, error) { return c.ID, c.Options, err }

// register runs a whole registration with an enrollment token.
func (e *env) register(t *testing.T, d *device, token, label string) (auth.NewSession, error) {
	t.Helper()
	id, opts, err := begin(e.svc.BeginRegistration(ctx, token, label))
	if err != nil {
		return auth.NewSession{}, err
	}
	return e.finishRegistration(t, d, id, opts)
}

func (e *env) finishRegistration(t *testing.T, d *device, id string, opts []byte) (auth.NewSession, error) {
	t.Helper()
	ao, err := virtualwebauthn.ParseAttestationOptions(string(opts))
	if err != nil {
		t.Fatal(err)
	}
	resp := virtualwebauthn.CreateAttestationResponse(rp, d.authr, d.cred, *ao)
	sess, err := e.svc.FinishRegistration(ctx, id, strings.NewReader(resp), "test-agent", "203.0.113.5")
	if err == nil {
		d.authr.Options.UserHandle = []byte(ao.UserID)
		d.authr.AddCredential(d.cred)
	}
	return sess, err
}

// login runs a whole usernameless sign-in.
func (e *env) login(t *testing.T, d *device) (auth.NewSession, error) {
	t.Helper()
	id, opts, err := begin(e.svc.BeginLogin(ctx))
	if err != nil {
		return auth.NewSession{}, err
	}
	return e.finishLogin(t, d, id, opts, rp)
}

func (e *env) finishLogin(t *testing.T, d *device, id string, opts []byte, rp virtualwebauthn.RelyingParty) (auth.NewSession, error) {
	t.Helper()
	ao, err := virtualwebauthn.ParseAssertionOptions(string(opts))
	if err != nil {
		t.Fatal(err)
	}
	resp := virtualwebauthn.CreateAssertionResponse(rp, d.authr, d.cred, *ao)
	return e.svc.FinishLogin(ctx, id, strings.NewReader(resp), "test-agent", "203.0.113.5")
}

// enrollAs makes an enrollment link for the user called name.
func (e *env) enrollAs(t *testing.T, name string) string {
	t.Helper()
	token, _, err := e.svc.CreateEnrollment(ctx, name, "local")
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func (e *env) enroll(t *testing.T) string { t.Helper(); return e.enrollAs(t, "Ada") }

func (e *env) audit(t *testing.T) []string {
	t.Helper()
	rows, err := e.raw.Query(ctx, "SELECT event FROM audit_log ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	events, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return events
}

func (e *env) count(t *testing.T, table string) int {
	t.Helper()
	var n int
	if err := e.raw.QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestEnrollThenLogin(t *testing.T) {
	e := newEnv(t)
	token, expires, err := e.svc.CreateEnrollment(ctx, "Ada", "local")
	if err != nil || !expires.Equal(t0.Add(15*time.Minute)) || len(token) != 43 {
		t.Fatalf("enrollment: %q %v %v", token, expires, err)
	}
	d := newDevice()
	sess, err := e.register(t, d, token, "laptop")
	if err != nil {
		t.Fatal(err)
	}
	if sess.UserID == 0 || !sess.ExpiresAt.Equal(t0.Add(30*24*time.Hour)) || sess.TTL != 30*24*time.Hour {
		t.Fatalf("registration session %+v", sess)
	}
	got, err := e.svc.ValidateSession(ctx, sess.Token)
	if err != nil || got.UserID != sess.UserID || got.UserName != "Ada" || got.UserAgent != "test-agent" ||
		!got.CreatedAt.Equal(t0) || !got.ExpiresAt.Equal(sess.ExpiresAt) {
		t.Fatalf("registration session not valid: %+v %v", got, err)
	}

	e.clock.Advance(time.Hour)
	login, err := e.login(t, d)
	if err != nil {
		t.Fatal(err)
	}
	if login.UserID != sess.UserID || login.Token == sess.Token {
		t.Fatalf("login session %+v", login)
	}
	pks, err := e.st.Auth().PasskeysOfUser(ctx, sess.UserID)
	if err != nil || len(pks) != 1 || pks[0].Label != "laptop" || pks[0].UserName != "Ada" ||
		!pks[0].CreatedAt.Equal(t0) || !pks[0].LastUsedAt.Equal(t0.Add(time.Hour)) {
		t.Fatalf("passkeys %+v %v", pks, err)
	}
	want := "user.created,enroll.created,enroll.used,passkey.added,login.ok"
	if got := strings.Join(e.audit(t), ","); got != want {
		t.Fatalf("audit %s, want %s", got, want)
	}
}

func TestSeveralUsers(t *testing.T) {
	e := newEnv(t)
	adaDev, boraDev := newDevice(), newDevice()
	ada, err := e.register(t, adaDev, e.enrollAs(t, "Ada"), "phone")
	if err != nil {
		t.Fatal(err)
	}
	bora, err := e.register(t, boraDev, e.enrollAs(t, "Bora"), "phone")
	if err != nil {
		t.Fatal(err)
	}
	if ada.UserID == bora.UserID {
		t.Fatalf("both passkeys went to user %d", ada.UserID)
	}
	for _, c := range []struct {
		d    *device
		id   int64
		name string
	}{{adaDev, ada.UserID, "Ada"}, {boraDev, bora.UserID, "Bora"}} {
		s, err := e.login(t, c.d)
		if err != nil || s.UserID != c.id {
			t.Fatalf("%s's login: %+v %v", c.name, s, err)
		}
		got, err := e.svc.ValidateSession(ctx, s.Token)
		if err != nil || got.UserName != c.name {
			t.Fatalf("%s's session: %+v %v", c.name, got, err)
		}
	}
	if n := e.count(t, "users"); n != 2 {
		t.Fatalf("%d users", n)
	}
}

func TestEnrollmentFindsUserByNameKey(t *testing.T) {
	e := newEnv(t)
	first, err := e.register(t, newDevice(), e.enrollAs(t, "Irmak"), "laptop")
	if err != nil {
		t.Fatal(err)
	}
	// The same name by key: another passkey for the same user, whose
	// name keeps its first spelling.
	for _, name := range []string{"ırmak", "IRMAK", "  Irmak  "} {
		s, err := e.register(t, newDevice(), e.enrollAs(t, name), "phone")
		if err != nil || s.UserID != first.UserID {
			t.Fatalf("enrollment as %q: %+v %v", name, s, err)
		}
	}
	u, err := e.st.Auth().User(ctx, first.UserID)
	if err != nil || u.Name != "Irmak" || len(u.Handle) != 32 {
		t.Fatalf("user %+v %v", u, err)
	}
	if n := e.count(t, "users"); n != 1 {
		t.Fatalf("%d users", n)
	}
	want := "user.created,enroll.created,enroll.used,passkey.added"
	if got := strings.Join(e.audit(t)[:4], ","); got != want {
		t.Fatalf("audit %s, want %s first", got, want)
	}
	if got := strings.Count(strings.Join(e.audit(t), ","), "user.created"); got != 1 {
		t.Fatalf("user.created %d times", got)
	}
}

func TestConcurrentEnrollmentsMakeOneUser(t *testing.T) {
	hooks := &hookRepo{}
	e := newWrappedEnv(t, func(r auth.Repo) auth.Repo { hooks.Repo = r; return hooks })
	// Every party holds a pooled connection while it waits at the barrier,
	// and a pool has at least 4 connections.
	hooks.beforeEnsure = newBarrier(t, 4).pass
	var wg sync.WaitGroup
	errs := make([]error, 4)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, errs[i] = e.svc.CreateEnrollment(ctx, "Cem", "local")
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if n := e.count(t, "users"); n != 1 {
		t.Fatalf("%d users", n)
	}
	if n := e.count(t, "enrollments"); n != 4 {
		t.Fatalf("%d enrollments", n)
	}
}

func TestEnrollmentNameValidation(t *testing.T) {
	e := newEnv(t)
	for _, name := range []string{"", "   ", "a;b", "a\tb", "a\nb", "a\x00b", "\xff", strings.Repeat("é", 61)} {
		if _, _, err := e.svc.CreateEnrollment(ctx, name, "local"); !errors.Is(err, auth.ErrInvalidName) {
			t.Errorf("name %q: %v", name, err)
		}
	}
	if n := e.count(t, "users"); n != 0 {
		t.Fatalf("a refused name made %d users", n)
	}
	token := e.enrollAs(t, "  Ada   Bora "+strings.Repeat("é", 49))
	s, err := e.register(t, newDevice(), token, "phone")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := e.st.Auth().User(ctx, s.UserID)
	if want := "Ada Bora " + strings.Repeat("é", 49); u.Name != want {
		t.Fatalf("stored name %q, want %q", u.Name, want)
	}
}

func TestLoginWritesBackSignCount(t *testing.T) {
	e := newEnv(t)
	d := newDevice()
	sess, err := e.register(t, d, e.enroll(t), "key")
	if err != nil {
		t.Fatal(err)
	}
	d.cred.Counter = 7
	if _, err := e.login(t, d); err != nil {
		t.Fatal(err)
	}
	pks, _ := e.st.Auth().PasskeysOfUser(ctx, sess.UserID)
	if !strings.Contains(string(pks[0].Credential), `"signCount":7`) {
		t.Fatalf("stored credential %s", pks[0].Credential)
	}
}

func TestCloneWarningFailsAndIsNotStored(t *testing.T) {
	e := newEnv(t)
	d := newDevice()
	sess, _ := e.register(t, d, e.enroll(t), "key")
	d.cred.Counter = 7
	if _, err := e.login(t, d); err != nil {
		t.Fatal(err)
	}
	d.cred.Counter = 3
	if _, err := e.login(t, d); !errors.Is(err, auth.ErrCloneWarning) {
		t.Fatalf("login with lower counter: %v", err)
	}
	pks, _ := e.st.Auth().PasskeysOfUser(ctx, sess.UserID)
	if strings.Contains(string(pks[0].Credential), "cloneWarning") || !strings.Contains(string(pks[0].Credential), `"signCount":7`) {
		t.Fatalf("stored credential changed: %s", pks[0].Credential)
	}
	d.cred.Counter = 8
	if _, err := e.login(t, d); err != nil {
		t.Fatalf("passkey locked out after a clone warning: %v", err)
	}
	if got := strings.Join(e.audit(t), ","); !strings.Contains(got, "login.ok,clone.warning,login.ok") {
		t.Fatalf("audit %s", got)
	}
}

func TestEnrollmentTokenWorksOnce(t *testing.T) {
	e := newEnv(t)
	token := e.enroll(t)
	if _, err := e.register(t, newDevice(), token, "one"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.register(t, newDevice(), token, "two"); !errors.Is(err, auth.ErrInvalidToken) {
		t.Fatalf("second use: %v", err)
	}
	if _, err := e.register(t, newDevice(), "bogus", "x"); !errors.Is(err, auth.ErrInvalidToken) {
		t.Fatalf("unknown token: %v", err)
	}
}

// barrier lets n goroutines pass only together. A party that waits
// longer than 10 seconds fails the test and goes on, so a missing party
// can't hang it.
type barrier struct {
	t    *testing.T
	wg   sync.WaitGroup
	open chan struct{}
}

func newBarrier(t *testing.T, n int) *barrier {
	b := &barrier{t: t, open: make(chan struct{})}
	b.wg.Add(n)
	go func() { b.wg.Wait(); close(b.open) }()
	return b
}

func (b *barrier) pass() {
	b.wg.Done()
	select {
	case <-b.open:
	case <-time.After(10 * time.Second):
		b.t.Error("barrier: not every party arrived within 10 seconds")
	}
}

// hookRepo calls its hooks inside the transactions of the repository it
// wraps, so tests can line transactions up or change data mid-way.
type hookRepo struct {
	auth.Repo
	beforeUse       func() // before UseEnrollment
	beforeEnsure    func() // before EnsureUser
	afterPasskeysOf func() // after PasskeysOfUser
}

type hookTx struct {
	auth.TxRepo
	r *hookRepo
}

func (r *hookRepo) WithTx(ctx context.Context, fn func(auth.TxRepo) error) error {
	return r.Repo.WithTx(ctx, func(tx auth.TxRepo) error { return fn(hookTx{tx, r}) })
}

func (r *hookRepo) PasskeysOfUser(ctx context.Context, userID int64) ([]auth.Passkey, error) {
	pks, err := r.Repo.PasskeysOfUser(ctx, userID)
	if r.afterPasskeysOf != nil {
		r.afterPasskeysOf()
	}
	return pks, err
}

func (tx hookTx) UseEnrollment(id []byte, now time.Time) (int64, error) {
	if tx.r.beforeUse != nil {
		tx.r.beforeUse()
	}
	return tx.TxRepo.UseEnrollment(id, now)
}

func (tx hookTx) EnsureUser(name, key string, handle []byte, now time.Time) (auth.User, bool, error) {
	if tx.r.beforeEnsure != nil {
		tx.r.beforeEnsure()
	}
	return tx.TxRepo.EnsureUser(name, key, handle, now)
}

// TestTwoCeremoniesFromOneTokenOnlyOneFinishes lets two registrations
// with one link reach the use of the link together: one wins, the other
// gets ErrInvalidToken.
func TestTwoCeremoniesFromOneTokenOnlyOneFinishes(t *testing.T) {
	hooks := &hookRepo{}
	e := newWrappedEnv(t, func(r auth.Repo) auth.Repo { hooks.Repo = r; return hooks })
	token := e.enroll(t)
	hooks.beforeUse = newBarrier(t, 2).pass
	id1, opts1, err := begin(e.svc.BeginRegistration(ctx, token, "one"))
	if err != nil {
		t.Fatal(err)
	}
	id2, opts2, err := begin(e.svc.BeginRegistration(ctx, token, "two"))
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, c := range []struct {
		id   string
		opts []byte
	}{{id1, opts1}, {id2, opts2}} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = e.finishRegistration(t, newDevice(), c.id, c.opts)
		}()
	}
	wg.Wait()
	ok := 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, auth.ErrInvalidToken):
		default:
			t.Fatalf("unexpected error %v", err)
		}
	}
	if ok != 1 || e.count(t, "passkeys") != 1 {
		t.Fatalf("%d finishes succeeded, %d passkeys, want 1 (%v)", ok, e.count(t, "passkeys"), errs)
	}
}

func TestExpiredEnrollmentFails(t *testing.T) {
	e := newEnv(t, func(c *auth.Config) { c.CeremonyTTL = time.Hour })
	token := e.enroll(t)
	e.clock.Advance(15 * time.Minute)
	if _, err := e.register(t, newDevice(), token, "late"); !errors.Is(err, auth.ErrInvalidToken) {
		t.Fatalf("expired token: %v", err)
	}
	// The link expiring between begin and finish also fails, even though
	// the ceremony itself is still valid.
	token = e.enroll(t)
	id, opts, err := begin(e.svc.BeginRegistration(ctx, token, "slow"))
	if err != nil {
		t.Fatal(err)
	}
	e.clock.Advance(15 * time.Minute)
	if _, err := e.finishRegistration(t, newDevice(), id, opts); !errors.Is(err, auth.ErrInvalidToken) {
		t.Fatalf("token expired during ceremony: %v", err)
	}
}

func TestAddDeviceLinkAddsPasskeyToUser(t *testing.T) {
	e := newEnv(t)
	sess, _ := e.register(t, newDevice(), e.enroll(t), "laptop")
	e.enrollAs(t, "Bora") // another user, who must not get the passkey
	token, expires, err := e.svc.CreateEnrollmentFor(ctx, sess.UserID, "203.0.113.5")
	if err != nil || !expires.Equal(t0.Add(15*time.Minute)) {
		t.Fatalf("link: %v %v", expires, err)
	}
	phone := newDevice()
	s2, err := e.register(t, phone, token, "phone")
	if err != nil || s2.UserID != sess.UserID {
		t.Fatalf("phone registration: %+v %v", s2, err)
	}
	if _, err := e.login(t, phone); err != nil {
		t.Fatalf("phone login: %v", err)
	}
	if _, _, err := e.svc.CreateEnrollmentFor(ctx, 999, "x"); !errors.Is(err, auth.ErrNotFound) {
		t.Fatalf("unknown user: %v", err)
	}
}

func TestWrongOriginFails(t *testing.T) {
	e := newEnv(t)
	d := newDevice()
	e.register(t, d, e.enroll(t), "key")
	id, opts, _ := begin(e.svc.BeginLogin(ctx))
	evil := virtualwebauthn.RelyingParty{ID: "depot.example.com", Name: "Depot", Origin: "https://evil.example.com"}
	if _, err := e.finishLogin(t, d, id, opts, evil); !errors.Is(err, auth.ErrVerification) {
		t.Fatalf("wrong origin: %v", err)
	}
	if got := e.audit(t); got[len(got)-1] != "login.fail" {
		t.Fatalf("audit %v", got)
	}
}

func TestCeremonyCannotBeReplayedOrCrossed(t *testing.T) {
	e := newEnv(t)
	d := newDevice()
	e.register(t, d, e.enroll(t), "key")
	id, opts, _ := begin(e.svc.BeginLogin(ctx))
	if _, err := e.finishLogin(t, d, id, opts, rp); err != nil {
		t.Fatal(err)
	}
	if _, err := e.finishLogin(t, d, id, opts, rp); !errors.Is(err, auth.ErrNoCeremony) {
		t.Fatalf("replayed finish: %v", err)
	}
	// A login ceremony ID can't finish a registration.
	id, _, _ = begin(e.svc.BeginLogin(ctx))
	if _, err := e.svc.FinishRegistration(ctx, id, strings.NewReader("{}"), "ua", "ip"); !errors.Is(err, auth.ErrNoCeremony) {
		t.Fatalf("crossed ceremony: %v", err)
	}
	// An expired ceremony fails.
	id, opts, _ = begin(e.svc.BeginLogin(ctx))
	e.clock.Advance(5 * time.Minute)
	if _, err := e.finishLogin(t, d, id, opts, rp); !errors.Is(err, auth.ErrNoCeremony) {
		t.Fatalf("expired ceremony: %v", err)
	}
}

func TestCeremonyCap(t *testing.T) {
	e := newEnv(t, func(c *auth.Config) { c.MaxCeremonies = 3 })
	d := newDevice()
	if _, err := e.register(t, d, e.enroll(t), "key"); err != nil {
		t.Fatal(err)
	}
	var ids []string
	var opts [][]byte
	for range 3 {
		id, o, err := begin(e.svc.BeginLogin(ctx))
		if err != nil {
			t.Fatal(err)
		}
		ids, opts = append(ids, id), append(opts, o)
	}
	if _, _, err := begin(e.svc.BeginLogin(ctx)); !errors.Is(err, auth.ErrBusy) {
		t.Fatalf("begin at cap: %v", err)
	}
	if _, err := e.finishLogin(t, d, ids[0], opts[0], rp); err != nil {
		t.Fatalf("finish of an existing ceremony at cap: %v", err)
	}
	if _, _, err := begin(e.svc.BeginLogin(ctx)); err != nil {
		t.Fatalf("begin after a finish freed a slot: %v", err)
	}
	e.clock.Advance(5 * time.Minute)
	if _, _, err := begin(e.svc.BeginLogin(ctx)); err != nil {
		t.Fatalf("begin after entries expired: %v", err)
	}
}

func TestLoginFailsWhenPasskeyDeletedDuringCeremony(t *testing.T) {
	e := newEnv(t)
	d := newDevice()
	e.register(t, d, e.enroll(t), "key")
	id, opts, _ := begin(e.svc.BeginLogin(ctx))
	if _, err := e.raw.Exec(ctx, "DELETE FROM passkeys"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.finishLogin(t, d, id, opts, rp); !errors.Is(err, auth.ErrVerification) {
		t.Fatalf("login with deleted passkey: %v", err)
	}
}

func TestSessionsExpireAndLogout(t *testing.T) {
	e := newEnv(t)
	d := newDevice()
	sess, _ := e.register(t, d, e.enroll(t), "key")
	other, _ := e.login(t, d)

	if err := e.svc.Logout(ctx, sess.Token, "ip"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ValidateSession(ctx, sess.Token); !errors.Is(err, auth.ErrInvalidSession) {
		t.Fatalf("after logout: %v", err)
	}
	if err := e.svc.Logout(ctx, sess.Token, "ip"); !errors.Is(err, auth.ErrInvalidSession) {
		t.Fatalf("second logout: %v", err)
	}
	if got := e.audit(t); got[len(got)-1] != "logout" {
		t.Fatalf("audit %v", got)
	}
	if _, err := e.svc.ValidateSession(ctx, other.Token); err != nil {
		t.Fatalf("other session ended too: %v", err)
	}
	e.clock.Advance(30*24*time.Hour - time.Microsecond)
	if _, err := e.svc.ValidateSession(ctx, other.Token); err != nil {
		t.Fatalf("session just before it expires: %v", err)
	}
	e.clock.Advance(time.Microsecond)
	if _, err := e.svc.ValidateSession(ctx, other.Token); !errors.Is(err, auth.ErrInvalidSession) {
		t.Fatalf("expired session: %v", err)
	}
}

func TestPrune(t *testing.T) {
	e := newEnv(t)
	d := newDevice()
	e.register(t, d, e.enroll(t), "key") // a used link, a session, 4 audit rows
	e.clock.Advance(time.Minute)
	e.enroll(t) // an unused link, 1 audit row
	counts := func() [4]int {
		return [4]int{e.count(t, "sessions"), e.count(t, "enrollments"), e.count(t, "audit_log"), e.count(t, "passkeys")}
	}
	if err := e.svc.Prune(ctx); err != nil {
		t.Fatal(err)
	}
	if got, want := counts(), [4]int{1, 1, 5, 1}; got != want {
		t.Fatalf("rows after pruning at once %v, want %v (only the used link goes)", got, want)
	}
	// A session and a link that expire exactly now count as expired.
	var userID int64
	if err := e.raw.QueryRow(ctx, `SELECT user_id FROM passkeys`).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	now := e.clock.Now()
	if _, err := e.raw.Exec(ctx, `INSERT INTO sessions (id, user_id, passkey_id, created_at, expires_at, user_agent)
		SELECT '\xab', user_id, id, $1, $2, 'ends now' FROM passkeys`, now.Add(-time.Hour), now); err != nil {
		t.Fatal(err)
	}
	if _, err := e.raw.Exec(ctx, `INSERT INTO enrollments (id, user_id, created_at, expires_at)
		VALUES ('\xcd', $1, $2, $3)`, userID, now.Add(-time.Hour), now); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Prune(ctx); err != nil {
		t.Fatal(err)
	}
	if got, want := counts(), [4]int{1, 1, 5, 1}; got != want {
		t.Fatalf("rows after pruning rows that expire now %v, want %v", got, want)
	}
	// 90 days after the last audit row: that row stays, older ones go.
	e.clock.Advance(90 * 24 * time.Hour)
	if err := e.svc.Prune(ctx); err != nil {
		t.Fatal(err)
	}
	if got, want := counts(), [4]int{0, 0, 1, 1}; got != want {
		t.Fatalf("rows after 90 days %v, want %v", got, want)
	}
	if n := e.count(t, "users"); n != 1 {
		t.Fatalf("%d users after pruning", n)
	}
}

func TestLabelValidation(t *testing.T) {
	e := newEnv(t)
	token := e.enroll(t)
	for _, label := range []string{"", "   ", "a\x00b", "\xff", strings.Repeat("é", 65)} {
		if _, _, err := begin(e.svc.BeginRegistration(ctx, token, label)); !errors.Is(err, auth.ErrInvalidLabel) {
			t.Errorf("label %q: %v", label, err)
		}
	}
	if _, _, err := begin(e.svc.BeginRegistration(ctx, token, strings.Repeat("é", 64))); err != nil {
		t.Fatalf("64-rune label: %v", err)
	}
}

func TestUserAgentIsCutAndCleaned(t *testing.T) {
	e := newEnv(t)
	d := newDevice()
	e.register(t, d, e.enroll(t), "key")
	for _, c := range []struct{ in, want string }{
		{strings.Repeat("a", 255) + "é" + strings.Repeat("b", 100), strings.Repeat("a", 255)},
		{"Mozilla\x00/5.0\x7f (X11)\xff", "Mozilla/5.0 (X11)"},
	} {
		id, opts, _ := begin(e.svc.BeginLogin(ctx))
		ao, _ := virtualwebauthn.ParseAssertionOptions(string(opts))
		resp := virtualwebauthn.CreateAssertionResponse(rp, d.authr, d.cred, *ao)
		sess, err := e.svc.FinishLogin(ctx, id, strings.NewReader(resp), c.in, "ip")
		if err != nil {
			t.Fatal(err)
		}
		got, _ := e.svc.ValidateSession(ctx, sess.Token)
		if got.UserAgent != c.want {
			t.Errorf("user agent %q, want %q", got.UserAgent, c.want)
		}
	}
}

func TestSecurityOptionsArePinned(t *testing.T) {
	e := newEnv(t)
	c, err := e.svc.BeginRegistration(ctx, e.enroll(t), "laptop")
	if err != nil {
		t.Fatal(err)
	}
	if c.TTL != 5*time.Minute {
		t.Fatalf("ceremony TTL %v", c.TTL)
	}
	for _, want := range []string{`"rp":{"name":"Depot","id":"depot.example.com"}`, `"name":"Ada","displayName":"Ada"`,
		`"residentKey":"required"`, `"requireResidentKey":true`, `"userVerification":"required"`, `"attestation":"none"`} {
		if !strings.Contains(string(c.Options), want) {
			t.Errorf("registration options lack %s: %s", want, c.Options)
		}
	}
	if strings.Contains(string(c.Options), "excludeCredentials") {
		t.Error("first registration excludes credentials")
	}
	d := newDevice()
	if _, err := e.finishRegistration(t, d, c.ID, c.Options); err != nil {
		t.Fatal(err)
	}
	c2, err := e.svc.BeginRegistration(ctx, e.enroll(t), "phone")
	if err != nil {
		t.Fatal(err)
	}
	if want := `"excludeCredentials":[{"type":"public-key","id":"` + base64.RawURLEncoding.EncodeToString(d.cred.ID) + `"`; !strings.Contains(string(c2.Options), want) {
		t.Errorf("second registration does not exclude the first passkey: %s", c2.Options)
	}
	// Another user's registration doesn't list Ada's passkey.
	c3, err := e.svc.BeginRegistration(ctx, e.enrollAs(t, "Bora"), "phone")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(c3.Options), "excludeCredentials") {
		t.Errorf("another user's registration excludes credentials: %s", c3.Options)
	}
	l, err := e.svc.BeginLogin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(l.Options), `"userVerification":"required"`) || l.TTL != 5*time.Minute {
		t.Errorf("login options %s, TTL %v", l.Options, l.TTL)
	}
}

func TestUserVerificationIsRequired(t *testing.T) {
	e := newEnv(t)
	noUV := newDevice()
	noUV.authr.Options.UserNotVerified = true
	if _, err := e.register(t, noUV, e.enroll(t), "no uv"); !errors.Is(err, auth.ErrVerification) {
		t.Fatalf("registration without user verification: %v", err)
	}
	d := newDevice()
	if _, err := e.register(t, d, e.enroll(t), "uv"); err != nil {
		t.Fatal(err)
	}
	d.authr.Options.UserNotVerified = true
	if _, err := e.login(t, d); !errors.Is(err, auth.ErrVerification) {
		t.Fatalf("login without user verification: %v", err)
	}
}

func TestSamePasskeyTwiceIsRefused(t *testing.T) {
	e := newEnv(t)
	d := newDevice()
	if _, err := e.register(t, d, e.enroll(t), "laptop"); err != nil {
		t.Fatal(err)
	}
	// The software authenticator ignores excludeCredentials, like a buggy
	// or hostile one would. The link stays unused.
	token := e.enroll(t)
	if _, err := e.register(t, d, token, "again"); !errors.Is(err, auth.ErrPasskeyExists) {
		t.Fatalf("second registration of the same passkey: %v", err)
	}
	if _, err := e.register(t, newDevice(), token, "other"); err != nil {
		t.Fatalf("the link after a refused passkey: %v", err)
	}
}

func TestLoginStorageFailureIsNotAVerificationError(t *testing.T) {
	e := newEnv(t)
	d := newDevice()
	e.register(t, d, e.enroll(t), "key")
	id, opts, _ := begin(e.svc.BeginLogin(ctx))
	if _, err := e.raw.Exec(ctx, "ALTER TABLE passkeys RENAME TO passkeys_gone"); err != nil {
		t.Fatal(err)
	}
	_, err := e.finishLogin(t, d, id, opts, rp)
	if err == nil || errors.Is(err, auth.ErrVerification) || errors.Is(err, auth.ErrNotFound) {
		t.Fatalf("storage failure reported as %v", err)
	}
}

func TestUnknownCeremonyIsNotAudited(t *testing.T) {
	e := newEnv(t)
	before := len(e.audit(t))
	if _, err := e.svc.FinishLogin(ctx, "made-up", strings.NewReader("{}"), "ua", "ip"); !errors.Is(err, auth.ErrNoCeremony) {
		t.Fatalf("unknown ceremony: %v", err)
	}
	if after := len(e.audit(t)); after != before {
		t.Fatalf("audit rows %d -> %d", before, after)
	}
}

func TestListAndDeletePasskeys(t *testing.T) {
	e := newEnv(t)
	laptop, phone := newDevice(), newDevice()
	lsess, _ := e.register(t, laptop, e.enroll(t), "laptop")
	e.clock.Advance(time.Minute)
	psess, _ := e.register(t, phone, e.enrollAs(t, "Bora"), "phone")
	pks, err := e.svc.ListPasskeys(ctx)
	if err != nil || len(pks) != 2 || pks[0].Label != "laptop" || pks[0].UserName != "Ada" ||
		pks[1].Label != "phone" || pks[1].UserName != "Bora" {
		t.Fatalf("list %+v %v", pks, err)
	}
	prefix := strings.ToUpper(hex.EncodeToString(pks[1].ID)[:8]) // case doesn't matter
	deleted, left, err := e.svc.DeletePasskey(ctx, prefix, "local")
	if err != nil || deleted.Label != "phone" || left != 1 {
		t.Fatalf("delete: %+v %d %v", deleted, left, err)
	}
	if _, err := e.svc.ValidateSession(ctx, psess.Token); !errors.Is(err, auth.ErrInvalidSession) {
		t.Fatalf("deleted passkey's session: %v", err)
	}
	if _, err := e.svc.ValidateSession(ctx, lsess.Token); err != nil {
		t.Fatalf("other passkey's session ended: %v", err)
	}
	if got := e.audit(t); got[len(got)-1] != "passkey.deleted" {
		t.Fatalf("audit %v", got)
	}
	if _, err := e.login(t, phone); !errors.Is(err, auth.ErrVerification) {
		t.Fatalf("login with deleted passkey: %v", err)
	}
	// Deleting a user's last passkey keeps the user; a new link adds a
	// passkey for it.
	s3, err := e.register(t, newDevice(), e.enrollAs(t, "Bora"), "new phone")
	if err != nil || s3.UserID != psess.UserID {
		t.Fatalf("recovery: %+v %v", s3, err)
	}
}

func TestDeletePasskeyPrefixRules(t *testing.T) {
	e := newEnv(t)
	sess, _ := e.register(t, newDevice(), e.enroll(t), "real")
	insert := func(id, label string) {
		t.Helper()
		if _, err := e.raw.Exec(ctx, `INSERT INTO passkeys (id, user_id, credential, label, created_at)
			VALUES (decode($1, 'hex'), $2, '{}', $3, $4)`, id, sess.UserID, label, t0.Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	// Two passkeys whose IDs share the prefix "abcd".
	insert("abcd01", "abcd01")
	insert("abcd02", "abcd02")
	cases := map[string]error{
		"":      auth.ErrBadPrefix,
		"xyz":   auth.ErrBadPrefix,
		"ab cd": auth.ErrBadPrefix,
		"ABCD":  auth.ErrAmbiguous,
		"ffff9": auth.ErrNotFound,
	}
	for prefix, want := range cases {
		if _, _, err := e.svc.DeletePasskey(ctx, prefix, "local"); !errors.Is(err, want) {
			t.Errorf("prefix %q: %v, want %v", prefix, err, want)
		}
	}
	if n := e.count(t, "passkeys"); n != 3 {
		t.Fatalf("a refused delete removed something: %d passkeys", n)
	}
	if _, _, err := e.svc.DeletePasskey(ctx, "abcd", "local"); err == nil ||
		err.Error() != "auth: the passkey id prefix matches more than one passkey: abcd01, abcd02" {
		t.Fatalf("ambiguity error should list the matches: %v", err)
	}
	// A full ID wins even when it is also a prefix of another ID.
	insert("abcd", "short")
	if p, _, err := e.svc.DeletePasskey(ctx, "abcd", "local"); err != nil || p.Label != "short" {
		t.Fatalf("exact short id: %+v %v", p, err)
	}
	if p, _, err := e.svc.DeletePasskey(ctx, "abcd02", "local"); err != nil || p.Label != "abcd02" {
		t.Fatalf("exact id: %+v %v", p, err)
	}
}

func TestRevokeAllSessions(t *testing.T) {
	e := newEnv(t)
	d, other := newDevice(), newDevice()
	s1, _ := e.register(t, d, e.enroll(t), "key")
	s2, _ := e.login(t, d)
	s3, _ := e.register(t, other, e.enrollAs(t, "Bora"), "key")
	// An expired session and one that ends exactly now don't count.
	if _, err := e.raw.Exec(ctx, `INSERT INTO sessions (id, user_id, passkey_id, created_at, expires_at, user_agent)
		SELECT '\xee', user_id, id, $1, $2, 'expired' FROM passkeys LIMIT 1`, t0.Add(-2*time.Hour), t0.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.raw.Exec(ctx, `INSERT INTO sessions (id, user_id, passkey_id, created_at, expires_at, user_agent)
		SELECT '\xef', user_id, id, $1, $2, 'ends now' FROM passkeys LIMIT 1`, t0.Add(-2*time.Hour), e.clock.Now()); err != nil {
		t.Fatal(err)
	}
	n, err := e.svc.RevokeAllSessions(ctx, "local")
	if err != nil || n != 3 {
		t.Fatalf("revoke: %d %v", n, err)
	}
	for _, tok := range []string{s1.Token, s2.Token, s3.Token} {
		if _, err := e.svc.ValidateSession(ctx, tok); !errors.Is(err, auth.ErrInvalidSession) {
			t.Fatalf("session after revoke: %v", err)
		}
	}
	if left := e.count(t, "sessions"); left != 0 {
		t.Fatalf("%d sessions left", left)
	}
	if got := e.audit(t); got[len(got)-1] != "sessions.revoked" {
		t.Fatalf("audit %v", got)
	}
	if _, err := e.login(t, d); err != nil {
		t.Fatalf("login after revoke: %v", err)
	}
}

// TestFinishAfterLinkPruned finishes a registration whose link pruning
// removed in the meantime, once after another registration used it and
// once after it expired: both answer ErrInvalidToken.
func TestFinishAfterLinkPruned(t *testing.T) {
	e := newEnv(t, func(c *auth.Config) { c.CeremonyTTL = time.Hour })
	token := e.enroll(t)
	id1, opts1, _ := begin(e.svc.BeginRegistration(ctx, token, "one"))
	id2, opts2, _ := begin(e.svc.BeginRegistration(ctx, token, "two"))
	if _, err := e.finishRegistration(t, newDevice(), id1, opts1); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Prune(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := e.finishRegistration(t, newDevice(), id2, opts2); !errors.Is(err, auth.ErrInvalidToken) {
		t.Fatalf("finish after the used link was pruned: %v", err)
	}

	e.clock.Advance(14 * time.Minute)
	id, opts, err := begin(e.svc.BeginRegistration(ctx, e.enroll(t), "late"))
	if err != nil {
		t.Fatal(err)
	}
	e.clock.Advance(16 * time.Minute)
	if err := e.svc.Prune(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := e.finishRegistration(t, newDevice(), id, opts); !errors.Is(err, auth.ErrInvalidToken) {
		t.Fatalf("finish after the expired link was pruned: %v", err)
	}
}

// TestUnknownUserHandle signs in with a passkey whose user handle no user
// has, as after restoring an older database: a verification failure, not
// "not found".
func TestUnknownUserHandle(t *testing.T) {
	e := newEnv(t)
	d := newDevice()
	if _, err := e.register(t, d, e.enroll(t), "key"); err != nil {
		t.Fatal(err)
	}
	d.authr.Options.UserHandle = bytes.Repeat([]byte{7}, 32)
	_, err := e.login(t, d)
	if !errors.Is(err, auth.ErrVerification) || errors.Is(err, auth.ErrNotFound) {
		t.Fatalf("login with an unknown handle: %v", err)
	}
}

// TestPasskeyDeletedAfterValidation deletes the passkey after the
// library has read it, before the sign-in records its use: no session.
func TestPasskeyDeletedAfterValidation(t *testing.T) {
	hooks := &hookRepo{}
	e := newWrappedEnv(t, func(r auth.Repo) auth.Repo { hooks.Repo = r; return hooks })
	d := newDevice()
	if _, err := e.register(t, d, e.enroll(t), "key"); err != nil {
		t.Fatal(err)
	}
	sessions := e.count(t, "sessions")
	hooks.afterPasskeysOf = func() {
		if _, err := e.raw.Exec(ctx, "DELETE FROM passkeys"); err != nil {
			t.Error(err)
		}
	}
	_, err := e.login(t, d)
	if !errors.Is(err, auth.ErrVerification) || !strings.Contains(err.Error(), "passkey was deleted") {
		t.Fatalf("login: %v", err)
	}
	if n := e.count(t, "sessions"); n != 0 || sessions != 1 {
		t.Fatalf("sessions %d before, %d after (the deleted passkey's session goes with it)", sessions, n)
	}
}

// TestUserLookupStorageFailure breaks the users table: the sign-in fails
// with the storage error, not as a verification failure.
func TestUserLookupStorageFailure(t *testing.T) {
	e := newEnv(t)
	d := newDevice()
	e.register(t, d, e.enroll(t), "key")
	id, opts, _ := begin(e.svc.BeginLogin(ctx))
	if _, err := e.raw.Exec(ctx, "ALTER TABLE users RENAME TO users_gone"); err != nil {
		t.Fatal(err)
	}
	_, err := e.finishLogin(t, d, id, opts, rp)
	if err == nil || errors.Is(err, auth.ErrVerification) || errors.Is(err, auth.ErrNotFound) || !strings.Contains(err.Error(), "42P01") {
		t.Fatalf("storage failure reported as %v", err)
	}
}

// TestFailedAuditIsReported breaks the audit log: a failed sign-in and a
// clone warning still report their own error, and the audit failure with
// it.
func TestFailedAuditIsReported(t *testing.T) {
	e := newEnv(t)
	d := newDevice()
	e.register(t, d, e.enroll(t), "key")
	d.cred.Counter = 7
	if _, err := e.login(t, d); err != nil {
		t.Fatal(err)
	}
	if _, err := e.raw.Exec(ctx, "ALTER TABLE audit_log RENAME TO audit_gone"); err != nil {
		t.Fatal(err)
	}
	id, opts, _ := begin(e.svc.BeginLogin(ctx))
	evil := virtualwebauthn.RelyingParty{ID: "depot.example.com", Name: "Depot", Origin: "https://evil.example.com"}
	_, err := e.finishLogin(t, d, id, opts, evil)
	if !errors.Is(err, auth.ErrVerification) || !strings.Contains(err.Error(), "audit_log") {
		t.Fatalf("login: %v", err)
	}
	d.cred.Counter = 3
	if _, err := e.login(t, d); !errors.Is(err, auth.ErrCloneWarning) || !strings.Contains(err.Error(), "audit_log") {
		t.Fatalf("login with a lower counter: %v", err)
	}
}

// TestClientAddressIsCleaned gives client addresses with a NUL, invalid
// UTF-8 or more than 64 bytes: the sign-in works and the audit row holds
// the cleaned address.
func TestClientAddressIsCleaned(t *testing.T) {
	e := newEnv(t)
	d := newDevice()
	e.register(t, d, e.enroll(t), "key")
	for _, c := range []struct{ in, want string }{
		{"203.0.113.9\x00\xff", "203.0.113.9"},
		{strings.Repeat("a", 64) + "b", strings.Repeat("a", 64)},
	} {
		id, opts, _ := begin(e.svc.BeginLogin(ctx))
		ao, _ := virtualwebauthn.ParseAssertionOptions(string(opts))
		resp := virtualwebauthn.CreateAssertionResponse(rp, d.authr, d.cred, *ao)
		if _, err := e.svc.FinishLogin(ctx, id, strings.NewReader(resp), "ua", c.in); err != nil {
			t.Fatal(err)
		}
		var ip string
		if err := e.raw.QueryRow(ctx, "SELECT ip FROM audit_log ORDER BY id DESC LIMIT 1").Scan(&ip); err != nil || ip != c.want {
			t.Fatalf("audit ip %q, %v; want %q", ip, err, c.want)
		}
	}
}

func TestLabelIsNFC(t *testing.T) {
	e := newEnv(t)
	s, err := e.register(t, newDevice(), e.enroll(t), " Cafe\u0301 phone ")
	if err != nil {
		t.Fatal(err)
	}
	pks, _ := e.st.Auth().PasskeysOfUser(ctx, s.UserID)
	if pks[0].Label != "Caf\u00e9 phone" {
		t.Fatalf("label %q", pks[0].Label)
	}
}
