package server

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/cderici/depot/internal/items"
)

// apiError is the body of every error answer. Code is one of
// version_conflict, number_taken, invalid, not_found, unauthorized,
// forbidden, too_large, misdirected, rate_limited, passkey_exists, busy
// and internal.
type apiError struct {
	Code    string    `json:"code"`
	Message string    `json:"message"`
	Field   string    `json:"field,omitempty"`  // invalid, number_taken
	Reason  string    `json:"reason,omitempty"` // invalid
	ID      int64     `json:"id,omitempty"`     // number_taken: the item that has the number
	Item    *itemJSON `json:"item,omitempty"`   // version_conflict: the current item
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeText(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}

func writeError(w http.ResponseWriter, status int, e apiError) {
	writeJSON(w, status, e)
}

func writeInvalid(w http.ResponseWriter, e *items.InvalidError) {
	writeError(w, http.StatusBadRequest, apiError{Code: "invalid", Message: e.Error(), Field: e.Field, Reason: e.Reason})
}

func writeUnauthorized(w http.ResponseWriter) {
	writeError(w, http.StatusUnauthorized, apiError{Code: "unauthorized", Message: "not signed in"})
}

// internal answers a failure of Depot with 500 and logs it. The answer
// holds no detail.
func (s *srv) internal(w http.ResponseWriter, r *http.Request, err error) {
	s.Log.Error("request failed", "route", info(r).route, "err", err)
	writeError(w, http.StatusInternalServerError, apiError{Code: "internal", Message: "internal error"})
}

// fail answers an error of the item service.
func (s *srv) fail(w http.ResponseWriter, r *http.Request, err error) {
	var inv *items.InvalidError
	var conflict *items.ConflictError
	var taken *items.NumberTakenError
	switch {
	case errors.As(err, &inv):
		writeInvalid(w, inv)
	case errors.As(err, &conflict):
		it := toItemJSON(conflict.Current)
		writeError(w, http.StatusConflict, apiError{
			Code: "version_conflict", Message: "the item has changed meanwhile; this is its current version", Item: &it,
		})
	case errors.As(err, &taken):
		writeError(w, http.StatusConflict, apiError{Code: "number_taken", Message: taken.Error(), Field: "number", ID: taken.ID})
	case errors.Is(err, items.ErrNotFound):
		s.notFound(w, r)
	default:
		s.internal(w, r, err)
	}
}
