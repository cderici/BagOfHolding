// Package admin implements the "depot admin" commands. Each runs once, in
// its own process, and prints its result for the operator.
package admin

import (
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"text/tabwriter"
	"time"

	"github.com/cderici/depot/internal/auth"
)

// clientAddress is what the audit log records as the address of an admin
// command.
const clientAddress = "local"

// EnrollmentCreator makes one-time enrollment tokens.
type EnrollmentCreator interface {
	CreateEnrollment(ctx context.Context, name, ip string) (string, time.Time, error)
}

// Enroll makes a one-time link that registers a passkey for the user
// called name, creating the user when the name is new, and prints it.
// link turns a token into the page's address.
func Enroll(ctx context.Context, c EnrollmentCreator, link func(token string) string, name string, out io.Writer) error {
	token, expires, err := c.CreateEnrollment(ctx, name, clientAddress)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "Open this link on the new device. It works once, until %s:\n%s\n",
		expires.UTC().Format(time.RFC3339), link(token))
	return err
}

// PasskeyManager lists and deletes passkeys and ends sessions.
type PasskeyManager interface {
	ListPasskeys(ctx context.Context) ([]auth.Passkey, error)
	DeletePasskey(ctx context.Context, prefix, ip string) (auth.Passkey, int, error)
	RevokeAllSessions(ctx context.Context, ip string) (int, error)
}

// shortID is the first 12 hex digits of a passkey id, enough to name it.
func shortID(id []byte) string {
	h := hex.EncodeToString(id)
	return h[:min(len(h), 12)]
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return "never"
	}
	return t.UTC().Format("2006-01-02 15:04Z")
}

const noPasskeys = `Run "depot admin enroll --name NAME" to add one.`

// PasskeyList prints one line per passkey: its short id, its user, its
// label, when it was created and when it was last used.
func PasskeyList(ctx context.Context, m PasskeyManager, out io.Writer) error {
	pks, err := m.ListPasskeys(ctx)
	if err != nil {
		return err
	}
	if len(pks) == 0 {
		_, err := fmt.Fprintln(out, "No passkeys. "+noPasskeys)
		return err
	}
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tUSER\tLABEL\tCREATED\tLAST USED")
	for _, p := range pks {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", shortID(p.ID), p.UserName, p.Label, formatTime(p.CreatedAt), formatTime(p.LastUsedAt))
	}
	return w.Flush()
}

// PasskeyDelete deletes the passkey whose id starts with prefix; its
// sessions end with it.
func PasskeyDelete(ctx context.Context, m PasskeyManager, prefix string, out io.Writer) error {
	p, left, err := m.DeletePasskey(ctx, prefix, clientAddress)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(out, "Deleted passkey %s (%s) of %s and ended its sessions.\n", shortID(p.ID), p.Label, p.UserName); err != nil {
		return err
	}
	if left == 0 {
		_, err = fmt.Fprintln(out, "No passkeys are left. "+noPasskeys)
	}
	return err
}

// SessionsRevoke ends every session.
func SessionsRevoke(ctx context.Context, m PasskeyManager, out io.Writer) error {
	n, err := m.RevokeAllSessions(ctx, clientAddress)
	if err != nil {
		return err
	}
	noun := "sessions"
	if n == 1 {
		noun = "session"
	}
	_, err = fmt.Fprintf(out, "Ended %d %s. Every device must sign in again.\n", n, noun)
	return err
}
