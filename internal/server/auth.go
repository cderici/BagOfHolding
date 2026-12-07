package server

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/cderici/depot/internal/auth"
	"github.com/cderici/depot/internal/items"
)

const (
	sessionCookie  = "__Host-depot_session"
	ceremonyCookie = "__Host-depot_ceremony"
)

// cookie returns a host-only, HTTPS-only cookie that scripts can't read
// and that browsers send only on same-site requests.
func cookie(name, value string) *http.Cookie {
	return &http.Cookie{
		Name: name, Value: value, Path: "/",
		HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode,
	}
}

func clearCookie(w http.ResponseWriter, name string) {
	c := cookie(name, "")
	c.MaxAge = -1
	http.SetCookie(w, c)
}

// EnrollLink returns the page address that registers a passkey with the
// enrollment token. The token is in the fragment, so browsers never send
// it to a server or in a Referer.
func EnrollLink(origin, token string) string { return origin + "/enroll#t=" + token }

// authError answers an error of the sign-in service.
func (s *srv) authError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, auth.ErrInvalidToken):
		writeInvalid(w, &items.InvalidError{Field: "token", Reason: "is invalid, used or expired"})
	case errors.Is(err, auth.ErrInvalidLabel):
		writeInvalid(w, &items.InvalidError{Field: "label", Reason: "must be 1 to 64 characters, without control characters"})
	case errors.Is(err, auth.ErrNoCeremony):
		writeInvalid(w, &items.InvalidError{Field: "ceremony", Reason: "is unknown or expired; start again"})
	case errors.Is(err, auth.ErrPasskeyExists):
		writeError(w, http.StatusConflict, apiError{Code: "passkey_exists", Message: "this passkey is already registered"})
	case errors.Is(err, auth.ErrVerification), errors.Is(err, auth.ErrCloneWarning):
		// The error can carry a failed audit write, so it is logged.
		s.Log.Warn("passkey not verified", "route", info(r).route, "err", err)
		writeError(w, http.StatusUnauthorized, apiError{Code: "unauthorized", Message: "the passkey could not be verified"})
	case errors.Is(err, auth.ErrInvalidSession):
		clearCookie(w, sessionCookie)
		writeUnauthorized(w)
	case errors.Is(err, auth.ErrBusy):
		writeError(w, http.StatusServiceUnavailable, apiError{Code: "busy", Message: "too many sign-ins in progress; try again later"})
	default:
		s.internal(w, r, err)
	}
}

func (s *srv) registerBegin(w http.ResponseWriter, r *http.Request) {
	ms, ok := s.readObjectBody(w, r)
	if !ok {
		return
	}
	var token, label string
	for _, m := range ms {
		var err *items.InvalidError
		switch m.key {
		case "token":
			token, err = text(m)
		case "label":
			label, err = text(m)
		default:
			err = &items.InvalidError{Field: m.key, Reason: "is not a field of this request"}
		}
		if err != nil {
			writeInvalid(w, err)
			return
		}
	}
	c, err := s.Auth.BeginRegistration(r.Context(), token, label)
	if err != nil {
		s.authError(w, r, err)
		return
	}
	writeCeremony(w, c)
}

// writeCeremony sets the ceremony cookie for as long as the server keeps
// the ceremony and sends the options to the browser.
func writeCeremony(w http.ResponseWriter, c auth.Ceremony) {
	ck := cookie(ceremonyCookie, c.ID)
	ck.MaxAge = int(c.TTL / time.Second)
	http.SetCookie(w, ck)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(c.Options)
}

func (s *srv) registerFinish(w http.ResponseWriter, r *http.Request) {
	s.finish(w, r, s.Auth.FinishRegistration)
}

func (s *srv) loginBegin(w http.ResponseWriter, r *http.Request) {
	c, err := s.Auth.BeginLogin(r.Context())
	if err != nil {
		s.authError(w, r, err)
		return
	}
	writeCeremony(w, c)
}

func (s *srv) loginFinish(w http.ResponseWriter, r *http.Request) {
	s.finish(w, r, s.Auth.FinishLogin)
}

type finishFunc func(ctx context.Context, ceremonyID string, body io.Reader, userAgent, ip string) (auth.NewSession, error)

// finish completes the ceremony that the ceremony cookie names and, on
// success, sets the session cookie.
func (s *srv) finish(w http.ResponseWriter, r *http.Request, f finishFunc) {
	c, err := r.Cookie(ceremonyCookie)
	if err != nil {
		s.authError(w, r, auth.ErrNoCeremony)
		return
	}
	clearCookie(w, ceremonyCookie)
	body, ok := s.readBody(w, r)
	if !ok {
		return
	}
	sess, err := f(r.Context(), c.Value, bytes.NewReader(body), r.UserAgent(), clientIP(r))
	if err != nil {
		s.authError(w, r, err)
		return
	}
	sc := cookie(sessionCookie, sess.Token)
	sc.MaxAge = int(sess.TTL / time.Second) // used by browsers; immune to a wrong device clock
	sc.Expires = sess.ExpiresAt             // for clients that only know Expires
	http.SetCookie(w, sc)
	w.WriteHeader(http.StatusNoContent)
}

func (s *srv) logout(w http.ResponseWriter, r *http.Request) {
	c, _ := r.Cookie(sessionCookie) // present: requireSession checked it
	if err := s.Auth.Logout(r.Context(), c.Value, clientIP(r)); err != nil {
		s.authError(w, r, err)
		return
	}
	clearCookie(w, sessionCookie)
	w.WriteHeader(http.StatusNoContent)
}

func (s *srv) me(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"name": sessionFrom(r.Context()).UserName, "title": s.Title})
}

func (s *srv) createEnrollment(w http.ResponseWriter, r *http.Request) {
	token, expires, err := s.Auth.CreateEnrollmentFor(r.Context(), sessionFrom(r.Context()).UserID, clientIP(r))
	if err != nil {
		s.authError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{
		"link":       EnrollLink(s.Origin, token),
		"expires_at": expires.UTC().Format(time.RFC3339),
	})
}
