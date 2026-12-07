package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"unicode/utf8"

	"github.com/cderici/depot/internal/auth"
	"github.com/cderici/depot/internal/items"
)

const (
	maxJSONBody        = 512 << 10
	multipartAllowance = 64 << 10 // the multipart framing around a photo
)

// securityHeaders are set on every response.
var securityHeaders = map[string]string{
	"Content-Security-Policy": "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self'; " +
		"connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'",
	"X-Content-Type-Options": "nosniff",
	"Referrer-Policy":        "no-referrer",
}

// reqInfo is per-request data that the outer middleware creates and the
// inner layers fill in.
type reqInfo struct {
	ip    netip.Addr
	route string // the routing table entry, e.g. "GET /api/items/{id}"
}

type reqInfoKey struct{}

func info(r *http.Request) *reqInfo {
	if ri, ok := r.Context().Value(reqInfoKey{}).(*reqInfo); ok {
		return ri
	}
	return &reqInfo{}
}

// clientIP returns the client address that the outer middleware found.
func clientIP(r *http.Request) string {
	if ip := info(r).ip; ip.IsValid() {
		return ip.String()
	}
	return ""
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	if s.status == 0 {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return s.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach the connection.
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// outer wraps the whole server: it finds the client address and scheme,
// sets the security headers, refuses a scheme that doesn't match the
// public origin (except for the health checks), and logs one line per
// request: method, path without query, status, duration and client
// address.
func (s *srv) outer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := s.Clock.Now()
		peer := peerAddr(r.RemoteAddr)
		ri := &reqInfo{ip: realClientIP(peer, r.Header.Values("X-Forwarded-For"), s.TrustedProxies)}
		r = r.WithContext(context.WithValue(r.Context(), reqInfoKey{}, ri))
		for k, v := range securityHeaders {
			w.Header().Set(k, v)
		}
		rec := &statusRecorder{ResponseWriter: w}
		if scheme := requestScheme(r, peer, s.TrustedProxies); scheme != s.scheme &&
			r.URL.Path != "/healthz" && r.URL.Path != "/readyz" {
			writeError(rec, http.StatusMisdirectedRequest, apiError{
				Code: "misdirected", Message: "this server answers only " + s.scheme + " requests through its public address",
			})
		} else {
			next.ServeHTTP(rec, r)
		}
		status := rec.status
		if status == 0 {
			status = http.StatusOK // net/http sends 200 for a handler that writes nothing
		}
		s.Log.Info("request", "method", r.Method, "path", r.URL.Path, "status", status,
			"duration_ms", s.Clock.Now().Sub(start).Milliseconds(), "ip", ri.ip.String())
	})
}

// checkQuery refuses a malformed query string, a parameter that isn't
// valid UTF-8, a parameter the route doesn't read and a repeated one, so a
// misspelt filter can't return an unfiltered list. Routes that read no
// query parameters (anyParams) don't use it.
func (s *srv) checkQuery(rt route, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vals, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			writeInvalid(w, &items.InvalidError{Field: "query", Reason: "is malformed"})
			return
		}
		keys := make([]string, 0, len(vals))
		for k := range vals {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if !utf8.ValidString(k) {
				writeInvalid(w, &items.InvalidError{Field: "query", Reason: "has a parameter name that is not valid UTF-8"})
				return
			}
			for _, v := range vals[k] {
				if !utf8.ValidString(v) {
					writeInvalid(w, &items.InvalidError{Field: k, Reason: "is not valid UTF-8"})
					return
				}
			}
			if !slices.Contains(rt.params, k) {
				writeInvalid(w, &items.InvalidError{Field: k, Reason: "is not a parameter of this request"})
				return
			}
			if len(vals[k]) > 1 {
				writeInvalid(w, &items.InvalidError{Field: k, Reason: "appears twice"})
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// limitBody refuses a body larger than the route allows: at once when its
// Content-Length says so, otherwise when it is read.
func (s *srv) limitBody(rt route, next http.Handler) http.Handler {
	var limit int64
	switch rt.body {
	case jsonBody:
		limit = maxJSONBody
	case photoBody:
		limit = s.MaxPhotoBytes + multipartAllowance
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength > limit {
			s.tooLarge(w, rt.body, limit)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		next.ServeHTTP(w, r)
	})
}

// tooLarge answers a body over its route's limit. On the photo route that
// is the photo's fault, so it is an invalid photo.
func (s *srv) tooLarge(w http.ResponseWriter, kind bodyKind, limit int64) {
	if kind == photoBody {
		writePhotoProblem(w, s.photoTooLarge())
		return
	}
	writeError(w, http.StatusRequestEntityTooLarge, apiError{
		Code: "too_large", Message: fmt.Sprintf("the request body is larger than %d bytes", limit),
	})
}

// rateLimited refuses a sign-in request with 429 when the client
// address's bucket is empty.
func (s *srv) rateLimited(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ok, retry := s.limiter.allow(ipKey(info(r).ip), s.Clock.Now()); !ok {
			w.Header().Set("Retry-After", strconv.Itoa(retry))
			writeError(w, http.StatusTooManyRequests, apiError{Code: "rate_limited", Message: "too many sign-in attempts; try again later"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

type sessionKey struct{}

// sessionFrom returns the session that requireSession stored.
func sessionFrom(ctx context.Context) auth.Session {
	return ctx.Value(sessionKey{}).(auth.Session)
}

// requireSession refuses a request without a valid session cookie with
// 401, and clears an invalid cookie.
func (s *srv) requireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookie)
		if err != nil {
			writeUnauthorized(w)
			return
		}
		sess, err := s.Auth.ValidateSession(r.Context(), c.Value)
		if errors.Is(err, auth.ErrInvalidSession) {
			clearCookie(w, sessionCookie)
			writeUnauthorized(w)
			return
		}
		if err != nil {
			s.internal(w, r, err)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), sessionKey{}, sess)))
	})
}

// requireOrigin refuses a changing request whose Origin header is missing
// or isn't the public origin, with 403.
func (s *srv) requireOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if o := r.Header.Get("Origin"); o == "" || o != s.Origin {
			writeError(w, http.StatusForbidden, apiError{Code: "forbidden", Message: "a request from another origin is refused"})
			return
		}
		next.ServeHTTP(w, r)
	})
}
