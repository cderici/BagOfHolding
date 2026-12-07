-- Passkey sign-in: passkeys, sessions, enrollment links and the audit log.

ALTER TABLE users ADD COLUMN webauthn_handle bytea UNIQUE;
-- A user handle is 32 bytes from two random UUIDs; package auth makes
-- 32 random bytes.
UPDATE users SET webauthn_handle = uuid_send(gen_random_uuid()) || uuid_send(gen_random_uuid());
ALTER TABLE users ALTER COLUMN webauthn_handle SET NOT NULL;

CREATE TABLE passkeys (
    id           bytea PRIMARY KEY,
    user_id      bigint NOT NULL REFERENCES users (id),
    -- The credential record of the WebAuthn library, as JSON.
    credential   bytea NOT NULL,
    label        text NOT NULL,
    created_at   timestamptz NOT NULL,
    last_used_at timestamptz
);
CREATE INDEX passkeys_user ON passkeys (user_id);

-- A session's id is the SHA-256 of its token; the token itself is never
-- stored.
CREATE TABLE sessions (
    id         bytea PRIMARY KEY,
    user_id    bigint NOT NULL REFERENCES users (id),
    passkey_id bytea NOT NULL REFERENCES passkeys (id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    user_agent text NOT NULL
);
CREATE INDEX sessions_expires_at ON sessions (expires_at);
-- Deleting a passkey deletes its sessions.
CREATE INDEX sessions_passkey ON sessions (passkey_id);

-- An enrollment's id is the SHA-256 of the token in its link.
CREATE TABLE enrollments (
    id         bytea PRIMARY KEY,
    user_id    bigint NOT NULL REFERENCES users (id),
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    used_at    timestamptz
);

CREATE TABLE audit_log (
    id      bigserial PRIMARY KEY,
    ts      timestamptz NOT NULL,
    user_id bigint REFERENCES users (id),
    event   text NOT NULL,
    ip      text NOT NULL
);
CREATE INDEX audit_log_ts ON audit_log (ts);
