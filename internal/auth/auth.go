// Package auth handles passkey registration and sign-in, one-time
// enrollment links, and sessions, for several users. It knows nothing
// about HTTP: callers pass request bodies as readers and carry tokens in
// whatever way they like.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/cderici/depot/internal/clock"
	"github.com/cderici/depot/internal/fold"
	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

// Errors returned to callers. ErrVerification wraps the library's reason.
var (
	ErrInvalidToken   = errors.New("auth: invalid, used or expired enrollment link")
	ErrNoCeremony     = errors.New("auth: unknown or expired ceremony")
	ErrBusy           = errors.New("auth: too many ceremonies in progress")
	ErrVerification   = errors.New("auth: passkey verification failed")
	ErrCloneWarning   = errors.New("auth: passkey signature counter went backwards")
	ErrInvalidSession = errors.New("auth: invalid or expired session")
	ErrInvalidLabel   = errors.New("auth: a passkey label is 1 to 64 characters, without control characters")
	ErrInvalidName    = errors.New(`auth: a user name is 1 to 60 characters, without control characters, tabs, line breaks or ";"`)
	ErrPasskeyExists  = errors.New("auth: this passkey is already registered")
	ErrBadPrefix      = errors.New("auth: a passkey id prefix is one or more hex digits")
	ErrAmbiguous      = errors.New("auth: the passkey id prefix matches more than one passkey")
	ErrNotFound       = errors.New("auth: not found")
)

// Audit event names.
const (
	EventLoginOK         = "login.ok"
	EventLoginFail       = "login.fail"
	EventUserCreated     = "user.created"
	EventPasskeyAdded    = "passkey.added"
	EventEnrollCreated   = "enroll.created"
	EventEnrollUsed      = "enroll.used"
	EventLogout          = "logout"
	EventCloneWarning    = "clone.warning"
	EventPasskeyDeleted  = "passkey.deleted"
	EventSessionsRevoked = "sessions.revoked"
)

// User is a stored user.
type User struct {
	ID     int64
	Name   string
	Handle []byte // the WebAuthn user handle
}

// Passkey is a stored credential. Credential holds the library's
// credential record as JSON.
type Passkey struct {
	ID         []byte
	UserID     int64
	UserName   string
	Credential []byte
	Label      string
	CreatedAt  time.Time
	LastUsedAt time.Time // zero: never
}

// Session is a stored session. ID is the SHA-256 of the token.
type Session struct {
	ID        []byte
	UserID    int64
	UserName  string
	PasskeyID []byte
	CreatedAt time.Time
	ExpiresAt time.Time
	UserAgent string
}

// Enrollment is a stored one-time link that adds a passkey to a user. ID
// is the SHA-256 of the token.
type Enrollment struct {
	ID        []byte
	UserID    int64
	CreatedAt time.Time
	ExpiresAt time.Time
	UsedAt    time.Time // zero: unused
}

// Repo is the storage auth needs outside a transaction. Lookups that find
// nothing return ErrNotFound.
type Repo interface {
	WithTx(ctx context.Context, fn func(TxRepo) error) error
	User(ctx context.Context, id int64) (User, error)
	Enrollment(ctx context.Context, id []byte) (Enrollment, error)
	UserByHandle(ctx context.Context, handle []byte) (User, error)
	PasskeysOfUser(ctx context.Context, userID int64) ([]Passkey, error)
	// Session returns the session with this ID if it expires after now.
	Session(ctx context.Context, id []byte, now time.Time) (Session, error)
}

// TxRepo is the storage auth needs inside one write transaction.
// Lookups that find nothing return ErrNotFound.
type TxRepo interface {
	User(id int64) (User, error)
	// EnsureUser returns the user whose name has the key, creating it
	// with name and handle when there is none; created reports which.
	EnsureUser(name, key string, handle []byte, now time.Time) (u User, created bool, err error)
	InsertEnrollment(e Enrollment) error
	// UseEnrollment marks an unused enrollment that expires after now as
	// used and returns its user. When there is no such enrollment (it
	// never existed, is used, expired or pruned), it returns ErrNotFound.
	UseEnrollment(id []byte, now time.Time) (userID int64, err error)
	// InsertPasskey stores a passkey; it returns ErrPasskeyExists when a
	// passkey with the same ID is stored.
	InsertPasskey(p Passkey) error
	// RecordPasskeyUse stores the updated credential and the time of use;
	// it reports false when the passkey no longer exists.
	RecordPasskeyUse(id, credential []byte, now time.Time) (bool, error)
	InsertSession(s Session) error
	DeleteSession(id []byte) error
	AllPasskeys() ([]Passkey, error)
	// DeletePasskey removes a passkey; its sessions go with it.
	DeletePasskey(id []byte) error
	// DeleteAllSessions removes every session and returns how many had
	// not expired at now.
	DeleteAllSessions(now time.Time) (int64, error)
	Audit(ts time.Time, userID int64, event, ip string) error
	DeleteExpiredSessions(now time.Time) error
	// DeleteSpentEnrollments removes enrollments that are used or expire
	// at or before now.
	DeleteSpentEnrollments(now time.Time) error
	DeleteAuditBefore(t time.Time) error
}

// Config holds the relying party identity and lifetimes.
type Config struct {
	RPID          string
	Origin        string
	DisplayName   string // the name passkey prompts show
	SessionTTL    time.Duration
	EnrollTTL     time.Duration
	CeremonyTTL   time.Duration
	MaxCeremonies int
	AuditRetain   time.Duration
}

// DefaultConfig returns the lifetimes of the design for the given relying
// party.
func DefaultConfig(rpID, origin, displayName string) Config {
	return Config{
		RPID: rpID, Origin: origin, DisplayName: displayName,
		SessionTTL:    30 * 24 * time.Hour,
		EnrollTTL:     15 * time.Minute,
		CeremonyTTL:   5 * time.Minute,
		MaxCeremonies: 10000,
		AuditRetain:   90 * 24 * time.Hour,
	}
}

// Service runs the ceremonies and manages sessions.
type Service struct {
	repo       Repo
	clock      clock.Clock
	cfg        Config
	wa         *webauthn.WebAuthn
	ceremonies *ceremonies
}

// New returns a service.
func New(repo Repo, c clock.Clock, cfg Config) (*Service, error) {
	wa, err := webauthn.New(&webauthn.Config{
		RPID:          cfg.RPID,
		RPDisplayName: cfg.DisplayName,
		RPOrigins:     []string{cfg.Origin},
	})
	if err != nil {
		return nil, err
	}
	return &Service{
		repo: repo, clock: c, cfg: cfg, wa: wa,
		ceremonies: newCeremonies(cfg.MaxCeremonies),
	}, nil
}

// newToken returns 32 random bytes, base64url encoded without padding.
func newToken() string {
	b := make([]byte, 32)
	rand.Read(b) // crypto/rand.Read never fails
	return base64.RawURLEncoding.EncodeToString(b)
}

// hashToken returns the SHA-256 of a token, the form stored in the database.
func hashToken(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// CreateEnrollment makes a one-time link token for the admin command. It
// adds a passkey to the user called name; when no user has that name (by
// value key, so "ırmak" and "Irmak" are one name), it creates the user.
func (s *Service) CreateEnrollment(ctx context.Context, name, ip string) (string, time.Time, error) {
	name, err := fold.Value(name)
	if err != nil || name == "" {
		return "", time.Time{}, ErrInvalidName
	}
	now := s.clock.Now()
	handle := make([]byte, 32)
	rand.Read(handle)
	token := newToken()
	var expires time.Time
	err = s.repo.WithTx(ctx, func(tx TxRepo) error {
		u, created, err := tx.EnsureUser(name, fold.Key(name), handle, now)
		if err != nil {
			return err
		}
		if created {
			if err := audit(tx, now, u.ID, EventUserCreated, ip); err != nil {
				return err
			}
		}
		expires, err = s.insertEnrollment(tx, token, u.ID, ip, now)
		return err
	})
	if err != nil {
		return "", time.Time{}, err
	}
	return token, expires, nil
}

// validLabel accepts 1 to 64 characters without control characters.
func validLabel(s string) bool {
	n := utf8.RuneCountInString(s)
	return utf8.ValidString(s) && n >= 1 && n <= 64 && !strings.ContainsFunc(s, unicode.IsControl)
}

// CreateEnrollmentFor makes a one-time link token that adds a passkey to
// userID (the admin command, or "Add another device" on a signed-in
// device).
func (s *Service) CreateEnrollmentFor(ctx context.Context, userID int64, ip string) (string, time.Time, error) {
	now := s.clock.Now()
	token := newToken()
	var expires time.Time
	err := s.repo.WithTx(ctx, func(tx TxRepo) error {
		if _, err := tx.User(userID); err != nil {
			return err
		}
		var err error
		expires, err = s.insertEnrollment(tx, token, userID, ip, now)
		return err
	})
	if err != nil {
		return "", time.Time{}, err
	}
	return token, expires, nil
}

// insertEnrollment stores the enrollment of token for userID and returns
// when it expires.
func (s *Service) insertEnrollment(tx TxRepo, token string, userID int64, ip string, now time.Time) (time.Time, error) {
	e := Enrollment{ID: hashToken(token), UserID: userID, CreatedAt: now, ExpiresAt: now.Add(s.cfg.EnrollTTL)}
	if err := tx.InsertEnrollment(e); err != nil {
		return time.Time{}, err
	}
	return e.ExpiresAt, audit(tx, now, userID, EventEnrollCreated, ip)
}

// waUser adapts a user and its passkeys to the library's User interface.
type waUser struct {
	handle []byte
	name   string
	creds  []webauthn.Credential
}

func (u waUser) WebAuthnID() []byte                         { return u.handle }
func (u waUser) WebAuthnName() string                       { return u.name }
func (u waUser) WebAuthnDisplayName() string                { return u.name }
func (u waUser) WebAuthnCredentials() []webauthn.Credential { return u.creds }

func decodeCreds(pks []Passkey) ([]webauthn.Credential, error) {
	out := make([]webauthn.Credential, 0, len(pks))
	for _, p := range pks {
		var c webauthn.Credential
		if err := json.Unmarshal(p.Credential, &c); err != nil {
			return nil, fmt.Errorf("auth: stored credential %x: %w", p.ID, err)
		}
		out = append(out, c)
	}
	return out, nil
}

// waUserOf loads a user with its passkeys.
func (s *Service) waUserOf(ctx context.Context, u User) (waUser, error) {
	pks, err := s.repo.PasskeysOfUser(ctx, u.ID)
	if err != nil {
		return waUser{}, err
	}
	creds, err := decodeCreds(pks)
	if err != nil {
		return waUser{}, err
	}
	return waUser{handle: u.Handle, name: u.Name, creds: creds}, nil
}

// Ceremony is a started registration or sign-in: the caller keeps ID for
// the finish step, gives Options to the browser, and may keep ID for at
// most TTL.
type Ceremony struct {
	ID      string
	Options []byte
	TTL     time.Duration
}

// BeginRegistration starts adding a passkey with an enrollment token. The
// options are for navigator.credentials.create.
func (s *Service) BeginRegistration(ctx context.Context, token, label string) (Ceremony, error) {
	label, err := fold.Input(label)
	label = strings.TrimSpace(label)
	if err != nil || !validLabel(label) {
		return Ceremony{}, ErrInvalidLabel
	}
	now := s.clock.Now()
	e, err := s.repo.Enrollment(ctx, hashToken(token))
	if errors.Is(err, ErrNotFound) || (err == nil && (!e.UsedAt.IsZero() || !e.ExpiresAt.After(now))) {
		return Ceremony{}, ErrInvalidToken
	}
	if err != nil {
		return Ceremony{}, err
	}
	u, err := s.repo.User(ctx, e.UserID)
	if err != nil {
		return Ceremony{}, err
	}
	user, err := s.waUserOf(ctx, u)
	if err != nil {
		return Ceremony{}, err
	}
	exclusions := make([]protocol.CredentialDescriptor, 0, len(user.creds))
	for _, c := range user.creds {
		exclusions = append(exclusions, c.Descriptor())
	}
	creation, data, err := s.wa.BeginRegistration(user,
		webauthn.WithAuthenticatorSelection(protocol.AuthenticatorSelection{
			ResidentKey:        protocol.ResidentKeyRequirementRequired,
			RequireResidentKey: protocol.ResidentKeyRequired(),
			UserVerification:   protocol.VerificationRequired,
		}),
		webauthn.WithConveyancePreference(protocol.PreferNoAttestation),
		webauthn.WithExclusions(exclusions),
	)
	if err != nil {
		return Ceremony{}, err
	}
	return s.startCeremony(creation, ceremony{
		kind: kindRegister, data: *data, enrollID: e.ID, label: label, user: user,
	}, now)
}

func (s *Service) startCeremony(options any, c ceremony, now time.Time) (Ceremony, error) {
	opts, err := json.Marshal(options)
	if err != nil {
		return Ceremony{}, err
	}
	c.expires = now.Add(s.cfg.CeremonyTTL)
	id, err := s.ceremonies.put(c, now)
	if err != nil {
		return Ceremony{}, err
	}
	return Ceremony{ID: id, Options: opts, TTL: s.cfg.CeremonyTTL}, nil
}

// NewSession is a created session: the token goes to the client, which
// may keep it for TTL (until ExpiresAt).
type NewSession struct {
	Token     string
	ExpiresAt time.Time
	TTL       time.Duration
	UserID    int64
}

// FinishRegistration verifies the authenticator's response, stores the
// passkey, uses up the enrollment, and signs the device in.
func (s *Service) FinishRegistration(ctx context.Context, ceremonyID string, body io.Reader, userAgent, ip string) (NewSession, error) {
	now := s.clock.Now()
	c, err := s.ceremonies.take(ceremonyID, kindRegister, now)
	if err != nil {
		return NewSession{}, err
	}
	parsed, err := protocol.ParseCredentialCreationResponseBody(body)
	if err != nil {
		return NewSession{}, fmt.Errorf("%w: %w", ErrVerification, err)
	}
	cred, err := s.wa.CreateCredential(c.user, c.data, parsed)
	if err != nil {
		return NewSession{}, fmt.Errorf("%w: %w", ErrVerification, err)
	}
	credJSON, err := json.Marshal(cred)
	if err != nil {
		return NewSession{}, err
	}
	var sess NewSession
	err = s.repo.WithTx(ctx, func(tx TxRepo) error {
		userID, err := tx.UseEnrollment(c.enrollID, now)
		if errors.Is(err, ErrNotFound) {
			return ErrInvalidToken
		}
		if err != nil {
			return err
		}
		if err := tx.InsertPasskey(Passkey{
			ID: cred.ID, UserID: userID, Credential: credJSON, Label: c.label, CreatedAt: now,
		}); err != nil {
			return err
		}
		if sess, err = s.insertSession(tx, userID, cred.ID, userAgent, now); err != nil {
			return err
		}
		if err := audit(tx, now, userID, EventEnrollUsed, ip); err != nil {
			return err
		}
		return audit(tx, now, userID, EventPasskeyAdded, ip)
	})
	if err != nil {
		return NewSession{}, err
	}
	return sess, nil
}

// BeginLogin starts a usernameless passkey sign-in. The options are for
// navigator.credentials.get.
func (s *Service) BeginLogin(ctx context.Context) (Ceremony, error) {
	now := s.clock.Now()
	assertion, data, err := s.wa.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		return Ceremony{}, err
	}
	return s.startCeremony(assertion, ceremony{kind: kindLogin, data: *data}, now)
}

// FinishLogin verifies the assertion and creates a session. Failures are
// written to the audit log.
func (s *Service) FinishLogin(ctx context.Context, ceremonyID string, body io.Reader, userAgent, ip string) (NewSession, error) {
	now := s.clock.Now()
	sess, userID, err := s.finishLogin(ctx, ceremonyID, body, userAgent, ip, now)
	// An unknown ceremony costs no verification work, so it isn't audited;
	// a clone warning has its own audit event.
	if err != nil && !errors.Is(err, ErrCloneWarning) && !errors.Is(err, ErrNoCeremony) {
		auditErr := s.repo.WithTx(ctx, func(tx TxRepo) error { return audit(tx, now, userID, EventLoginFail, ip) })
		err = errors.Join(err, auditErr)
	}
	return sess, err
}

func (s *Service) finishLogin(ctx context.Context, ceremonyID string, body io.Reader, userAgent, ip string, now time.Time) (NewSession, int64, error) {
	c, err := s.ceremonies.take(ceremonyID, kindLogin, now)
	if err != nil {
		return NewSession{}, 0, err
	}
	parsed, err := protocol.ParseCredentialRequestResponseBody(body)
	if err != nil {
		return NewSession{}, 0, fmt.Errorf("%w: %w", ErrVerification, err)
	}
	var userID int64
	var lookupErr error // a storage failure inside the handler
	handler := func(rawID, handle []byte) (webauthn.User, error) {
		u, err := s.repo.UserByHandle(ctx, handle)
		if errors.Is(err, ErrNotFound) {
			// A fresh error: the library wraps it into its verification
			// error, which must not count as ErrNotFound.
			return nil, errors.New("no user has this passkey's user handle")
		}
		if err != nil {
			lookupErr = err
			return nil, err
		}
		userID = u.ID
		wu, err := s.waUserOf(ctx, u)
		if err != nil {
			lookupErr = err
			return nil, err
		}
		return wu, nil
	}
	_, cred, err := s.wa.ValidatePasskeyLogin(handler, c.data, parsed)
	if lookupErr != nil {
		return NewSession{}, userID, lookupErr
	}
	if err != nil {
		return NewSession{}, userID, fmt.Errorf("%w: %w", ErrVerification, err)
	}
	if cred.Authenticator.CloneWarning {
		auditErr := s.repo.WithTx(ctx, func(tx TxRepo) error { return audit(tx, now, userID, EventCloneWarning, ip) })
		return NewSession{}, userID, errors.Join(ErrCloneWarning, auditErr)
	}
	credJSON, err := json.Marshal(cred)
	if err != nil {
		return NewSession{}, userID, err
	}
	var sess NewSession
	err = s.repo.WithTx(ctx, func(tx TxRepo) error {
		ok, err := tx.RecordPasskeyUse(cred.ID, credJSON, now)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("%w: passkey was deleted", ErrVerification)
		}
		if sess, err = s.insertSession(tx, userID, cred.ID, userAgent, now); err != nil {
			return err
		}
		return audit(tx, now, userID, EventLoginOK, ip)
	})
	return sess, userID, err
}

const (
	maxUserAgent = 256
	maxIP        = 64
)

// cleanText cuts s to at most max bytes and drops what Postgres text
// can't hold (invalid UTF-8 and NUL) along with every other control
// character.
func cleanText(s string, max int) string {
	if len(s) > max {
		s = s[:max]
	}
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))
}

// audit writes an audit row; the client address is cleaned like a user
// agent.
func audit(tx TxRepo, ts time.Time, userID int64, event, ip string) error {
	return tx.Audit(ts, userID, event, cleanText(ip, maxIP))
}

func (s *Service) insertSession(tx TxRepo, userID int64, passkeyID []byte, userAgent string, now time.Time) (NewSession, error) {
	userAgent = cleanText(userAgent, maxUserAgent)
	token := newToken()
	expires := now.Add(s.cfg.SessionTTL)
	err := tx.InsertSession(Session{
		ID: hashToken(token), UserID: userID, PasskeyID: passkeyID,
		CreatedAt: now, ExpiresAt: expires, UserAgent: userAgent,
	})
	if err != nil {
		return NewSession{}, err
	}
	return NewSession{Token: token, ExpiresAt: expires, TTL: s.cfg.SessionTTL, UserID: userID}, nil
}

// ValidateSession returns the live session of a token.
func (s *Service) ValidateSession(ctx context.Context, token string) (Session, error) {
	sess, err := s.repo.Session(ctx, hashToken(token), s.clock.Now())
	if errors.Is(err, ErrNotFound) {
		return Session{}, ErrInvalidSession
	}
	return sess, err
}

// Logout deletes the session of a token.
func (s *Service) Logout(ctx context.Context, token, ip string) error {
	sess, err := s.ValidateSession(ctx, token)
	if err != nil {
		return err
	}
	now := s.clock.Now()
	return s.repo.WithTx(ctx, func(tx TxRepo) error {
		if err := tx.DeleteSession(sess.ID); err != nil {
			return err
		}
		return audit(tx, now, sess.UserID, EventLogout, ip)
	})
}

// Prune deletes expired sessions, used or expired enrollments, audit rows
// older than AuditRetain, and expired ceremonies.
func (s *Service) Prune(ctx context.Context) error {
	now := s.clock.Now()
	s.ceremonies.prune(now)
	return s.repo.WithTx(ctx, func(tx TxRepo) error {
		if err := tx.DeleteExpiredSessions(now); err != nil {
			return err
		}
		if err := tx.DeleteSpentEnrollments(now); err != nil {
			return err
		}
		return tx.DeleteAuditBefore(now.Add(-s.cfg.AuditRetain))
	})
}

// ListPasskeys returns every stored passkey, oldest first.
func (s *Service) ListPasskeys(ctx context.Context) ([]Passkey, error) {
	var out []Passkey
	err := s.repo.WithTx(ctx, func(tx TxRepo) (err error) {
		out, err = tx.AllPasskeys()
		return err
	})
	return out, err
}

// DeletePasskey deletes the passkey whose hex ID is prefix, or else the
// one passkey whose ID starts with prefix, together with its sessions. It
// returns the passkey and how many are left. A prefix that matches no
// passkey or several deletes nothing; the error then names the matches.
func (s *Service) DeletePasskey(ctx context.Context, prefix, ip string) (deleted Passkey, left int, err error) {
	prefix = strings.ToLower(prefix)
	if prefix == "" || strings.Trim(prefix, "0123456789abcdef") != "" {
		return Passkey{}, 0, ErrBadPrefix
	}
	now := s.clock.Now()
	err = s.repo.WithTx(ctx, func(tx TxRepo) error {
		all, err := tx.AllPasskeys()
		if err != nil {
			return err
		}
		var matches []Passkey
		for _, p := range all {
			h := hex.EncodeToString(p.ID)
			if h == prefix {
				matches = []Passkey{p}
				break
			}
			if strings.HasPrefix(h, prefix) {
				matches = append(matches, p)
			}
		}
		switch len(matches) {
		case 0:
			return fmt.Errorf("%w: no passkey id starts with %s", ErrNotFound, prefix)
		case 1:
		default:
			ids := make([]string, len(matches))
			for i, p := range matches {
				ids[i] = hex.EncodeToString(p.ID)
			}
			return fmt.Errorf("%w: %s", ErrAmbiguous, strings.Join(ids, ", "))
		}
		deleted, left = matches[0], len(all)-1
		if err := tx.DeletePasskey(deleted.ID); err != nil {
			return err
		}
		return audit(tx, now, deleted.UserID, EventPasskeyDeleted, ip)
	})
	if err != nil {
		return Passkey{}, 0, err
	}
	return deleted, left, nil
}

// RevokeAllSessions ends every session, so every device must sign in
// again, and returns how many were still valid.
func (s *Service) RevokeAllSessions(ctx context.Context, ip string) (int, error) {
	now := s.clock.Now()
	var n int64
	err := s.repo.WithTx(ctx, func(tx TxRepo) (err error) {
		if n, err = tx.DeleteAllSessions(now); err != nil {
			return err
		}
		return audit(tx, now, 0, EventSessionsRevoked, ip)
	})
	return int(n), err
}
