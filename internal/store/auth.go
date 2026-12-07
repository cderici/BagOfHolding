package store

import (
	"context"
	"errors"
	"time"

	"github.com/cderici/depot/internal/auth"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// AuthRepo implements auth.Repo.
type AuthRepo struct{ s *Store }

// Auth returns the repository of package auth.
func (s *Store) Auth() AuthRepo { return AuthRepo{s} }

func (r AuthRepo) WithTx(ctx context.Context, fn func(auth.TxRepo) error) error {
	return pgx.BeginFunc(ctx, r.s.pool, func(tx pgx.Tx) error {
		return fn(authTx{ctx, tx})
	})
}

// notFound turns "no rows" into auth.ErrNotFound.
func notFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return auth.ErrNotFound
	}
	return err
}

const userSelect = `SELECT id, name, webauthn_handle FROM users`

func scanUser(row pgx.Row) (auth.User, error) {
	var u auth.User
	err := row.Scan(&u.ID, &u.Name, &u.Handle)
	return u, notFound(err)
}

const passkeySelect = `SELECT p.id, p.user_id, u.name, p.credential, p.label, p.created_at, p.last_used_at
	FROM passkeys p JOIN users u ON u.id = p.user_id`

func scanPasskeys(rows pgx.Rows) ([]auth.Passkey, error) {
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (auth.Passkey, error) {
		var p auth.Passkey
		var used *time.Time
		err := r.Scan(&p.ID, &p.UserID, &p.UserName, &p.Credential, &p.Label, &p.CreatedAt, &used)
		if used != nil {
			p.LastUsedAt = *used
		}
		return p, err
	})
}

func getEnrollment(ctx context.Context, q querier, id []byte) (auth.Enrollment, error) {
	var e auth.Enrollment
	var used *time.Time
	err := q.QueryRow(ctx, `SELECT id, user_id, created_at, expires_at, used_at FROM enrollments WHERE id = $1`, id).
		Scan(&e.ID, &e.UserID, &e.CreatedAt, &e.ExpiresAt, &used)
	if used != nil {
		e.UsedAt = *used
	}
	return e, notFound(err)
}

func (r AuthRepo) User(ctx context.Context, id int64) (auth.User, error) {
	return scanUser(r.s.pool.QueryRow(ctx, userSelect+` WHERE id = $1`, id))
}

func (r AuthRepo) Enrollment(ctx context.Context, id []byte) (auth.Enrollment, error) {
	return getEnrollment(ctx, r.s.pool, id)
}

func (r AuthRepo) UserByHandle(ctx context.Context, handle []byte) (auth.User, error) {
	return scanUser(r.s.pool.QueryRow(ctx, userSelect+` WHERE webauthn_handle = $1`, handle))
}

func (r AuthRepo) PasskeysOfUser(ctx context.Context, userID int64) ([]auth.Passkey, error) {
	rows, err := r.s.pool.Query(ctx, passkeySelect+` WHERE p.user_id = $1 ORDER BY p.created_at, p.id`, userID)
	if err != nil {
		return nil, err
	}
	return scanPasskeys(rows)
}

func (r AuthRepo) Session(ctx context.Context, id []byte, now time.Time) (auth.Session, error) {
	var s auth.Session
	err := r.s.pool.QueryRow(ctx, `SELECT s.id, s.user_id, u.name, s.passkey_id, s.created_at, s.expires_at, s.user_agent
		FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.id = $1 AND s.expires_at > $2`, id, now).
		Scan(&s.ID, &s.UserID, &s.UserName, &s.PasskeyID, &s.CreatedAt, &s.ExpiresAt, &s.UserAgent)
	return s, notFound(err)
}

type authTx struct {
	ctx context.Context
	tx  pgx.Tx
}

func (t authTx) User(id int64) (auth.User, error) {
	return scanUser(t.tx.QueryRow(t.ctx, userSelect+` WHERE id = $1`, id))
}

func (t authTx) EnsureUser(name, key string, handle []byte, now time.Time) (auth.User, bool, error) {
	tag, err := t.tx.Exec(t.ctx, `INSERT INTO users (name, name_key, webauthn_handle, created_at)
		VALUES ($1, $2, $3, $4) ON CONFLICT (name_key) DO NOTHING`, name, key, handle, now)
	if err != nil {
		return auth.User{}, false, err
	}
	u, err := scanUser(t.tx.QueryRow(t.ctx, userSelect+` WHERE name_key = $1`, key))
	return u, tag.RowsAffected() == 1, err
}

func (t authTx) InsertEnrollment(e auth.Enrollment) error {
	_, err := t.tx.Exec(t.ctx, `INSERT INTO enrollments (id, user_id, created_at, expires_at)
		VALUES ($1, $2, $3, $4)`, e.ID, e.UserID, e.CreatedAt, e.ExpiresAt)
	return err
}

func (t authTx) UseEnrollment(id []byte, now time.Time) (int64, error) {
	var userID int64
	err := t.tx.QueryRow(t.ctx, `UPDATE enrollments SET used_at = $1
		WHERE id = $2 AND used_at IS NULL AND expires_at > $1 RETURNING user_id`, now, id).Scan(&userID)
	return userID, notFound(err)
}

func (t authTx) InsertPasskey(p auth.Passkey) error {
	_, err := t.tx.Exec(t.ctx, `INSERT INTO passkeys (id, user_id, credential, label, created_at)
		VALUES ($1, $2, $3, $4, $5)`, p.ID, p.UserID, p.Credential, p.Label, p.CreatedAt)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "passkeys_pkey" {
		return auth.ErrPasskeyExists
	}
	return err
}

func (t authTx) RecordPasskeyUse(id, credential []byte, now time.Time) (bool, error) {
	tag, err := t.tx.Exec(t.ctx, `UPDATE passkeys SET credential = $1, last_used_at = $2 WHERE id = $3`,
		credential, now, id)
	return tag.RowsAffected() == 1, err
}

func (t authTx) InsertSession(s auth.Session) error {
	_, err := t.tx.Exec(t.ctx, `INSERT INTO sessions (id, user_id, passkey_id, created_at, expires_at, user_agent)
		VALUES ($1, $2, $3, $4, $5, $6)`, s.ID, s.UserID, s.PasskeyID, s.CreatedAt, s.ExpiresAt, s.UserAgent)
	return err
}

func (t authTx) DeleteSession(id []byte) error {
	_, err := t.tx.Exec(t.ctx, `DELETE FROM sessions WHERE id = $1`, id)
	return err
}

func (t authTx) AllPasskeys() ([]auth.Passkey, error) {
	rows, err := t.tx.Query(t.ctx, passkeySelect+` ORDER BY p.created_at, p.id`)
	if err != nil {
		return nil, err
	}
	return scanPasskeys(rows)
}

func (t authTx) DeletePasskey(id []byte) error {
	tag, err := t.tx.Exec(t.ctx, `DELETE FROM passkeys WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return auth.ErrNotFound
	}
	return nil
}

func (t authTx) DeleteAllSessions(now time.Time) (int64, error) {
	var live int64
	err := t.tx.QueryRow(t.ctx, `WITH gone AS (DELETE FROM sessions RETURNING expires_at)
		SELECT count(*) FILTER (WHERE expires_at > $1) FROM gone`, now).Scan(&live)
	return live, err
}

func (t authTx) Audit(ts time.Time, userID int64, event, ip string) error {
	var user *int64
	if userID != 0 {
		user = &userID
	}
	_, err := t.tx.Exec(t.ctx, `INSERT INTO audit_log (ts, user_id, event, ip) VALUES ($1, $2, $3, $4)`,
		ts, user, event, ip)
	return err
}

func (t authTx) DeleteExpiredSessions(now time.Time) error {
	_, err := t.tx.Exec(t.ctx, `DELETE FROM sessions WHERE expires_at <= $1`, now)
	return err
}

func (t authTx) DeleteSpentEnrollments(now time.Time) error {
	_, err := t.tx.Exec(t.ctx, `DELETE FROM enrollments WHERE used_at IS NOT NULL OR expires_at <= $1`, now)
	return err
}

func (t authTx) DeleteAuditBefore(before time.Time) error {
	_, err := t.tx.Exec(t.ctx, `DELETE FROM audit_log WHERE ts < $1`, before)
	return err
}
