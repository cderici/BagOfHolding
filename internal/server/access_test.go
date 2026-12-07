package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

// samplePath fills a route pattern with values that reach its handler.
func samplePath(pattern string) string {
	r := strings.NewReplacer("{id}", "1", "{file}", "1.jpg", "{name}", "x", "{$}", "")
	return r.Replace(pattern)
}

// TestRouteAccessRules walks the routing table: session routes answer 401
// without a session, changing routes 403 without the right Origin, and
// pages serve the page to anyone.
func TestRouteAccessRules(t *testing.T) {
	a := newApp(t)
	anon := a.client()
	c := a.signedIn("Ada")
	for _, rt := range routes {
		if rt.method == "" {
			continue
		}
		path := samplePath(rt.pattern)
		if rt.changing() {
			for _, origin := range []string{"", "https://evil.example.com", "http://depot.example.com"} {
				c.origin = origin
				if res := c.do(rt.method, path, "application/json", "{}"); res.code != 403 || res.apiError(t).Code != "forbidden" {
					t.Errorf("%s with Origin %q: %d %s", rt.name(), origin, res.code, res.body)
				}
			}
			c.origin = testOrigin
		}
		res := anon.do(rt.method, path, "", "")
		switch {
		case rt.access == session:
			if res.code != 401 || res.apiError(t) != (apiError{Code: "unauthorized", Message: "not signed in"}) {
				t.Errorf("%s without a session: %d %s", rt.name(), res.code, res.body)
			}
		case rt.handle == nil:
			t.Errorf("%s has no handler", rt.name())
		}
		if strings.HasPrefix(rt.pattern, "/api/") || strings.HasPrefix(rt.pattern, "/media/") || rt.pattern == "/auth/logout" {
			if rt.access != session {
				t.Errorf("%s doesn't need a session", rt.name())
			}
		}
	}
	for _, path := range []string{"/", "/items/new", "/items/42", "/items/42/edit", "/enroll", "/items/42?from=qr"} {
		res := anon.get(path)
		if res.code != 200 || res.body != testIndex || res.header.Get("Content-Type") != "text/html; charset=utf-8" || res.header.Get("Cache-Control") != "no-cache" {
			t.Errorf("page %s: %d %q %v", path, res.code, res.body, res.header)
		}
	}
	// An invalid or expired session cookie is cleared.
	a.clock.Advance(31 * 24 * time.Hour)
	res := c.get("/api/me")
	if ck := findCookie(res.cookies, sessionCookie); res.code != 401 || ck == nil || ck.MaxAge >= 0 {
		t.Errorf("expired session: %d, cookie %v", res.code, ck)
	}
}

// TestSecurityHeaders checks the headers on every route, the catch-all and
// the 421 answer.
func TestSecurityHeaders(t *testing.T) {
	a := newApp(t)
	c := a.signedIn("Ada")
	check := func(what string, res response) {
		t.Helper()
		for k, v := range securityHeaders {
			if got := res.header.Get(k); got != v {
				t.Errorf("%s: %s = %q", what, k, got)
			}
		}
	}
	// Logout runs last, so every other route answers a signed-in client
	// with its own answer.
	var logout route
	for _, rt := range routes {
		switch {
		case rt.pattern == "/auth/logout":
			logout = rt
			continue
		case rt.method == "":
			res := c.get("/nothing")
			if res.code != 404 {
				t.Fatalf("the catch-all: %d", res.code)
			}
			check("the catch-all", res)
			continue
		}
		res := c.do(rt.method, samplePath(rt.pattern), "", "")
		if rt.access == session && res.code == 401 {
			t.Fatalf("%s: signed out before its turn", rt.name())
		}
		check(rt.name(), res)
	}
	if res := c.postJSON(logout.pattern, ""); res.code != 204 {
		t.Fatalf("logout: %d", res.code)
	} else {
		check(logout.name(), res)
	}
	req := c.request("GET", "/api/me", "", nil)
	req.Header.Del("X-Forwarded-Proto")
	res := c.send(req)
	if res.code != 421 {
		t.Fatalf("plain http: %d", res.code)
	}
	check("421", res)
	if got := securityHeaders["Content-Security-Policy"]; !strings.HasPrefix(got, "default-src 'self'; script-src 'self';") || !strings.Contains(got, "img-src 'self';") {
		t.Errorf("CSP %q", got)
	}
}

func TestSchemeMismatchGets421(t *testing.T) {
	a := newApp(t)
	cases := []struct {
		name   string
		remote string
		header map[string]string
		code   int
	}{
		{"client direct over http", "192.168.1.50:5000", nil, 421},
		{"untrusted peer claims https", "192.168.1.50:5000", map[string]string{"X-Forwarded-Proto": "https"}, 421},
		{"trusted proxy says http", "10.0.0.1:5000", map[string]string{"X-Forwarded-Proto": "http"}, 421},
		{"trusted proxy without header", "10.0.0.1:5000", nil, 421},
		{"trusted proxy says https", "10.0.0.1:5000", map[string]string{"X-Forwarded-Proto": "https"}, 401},
	}
	for _, tc := range cases {
		req, _ := http.NewRequest("GET", "/api/me", nil)
		req.RemoteAddr = tc.remote
		for k, v := range tc.header {
			req.Header.Set(k, v)
		}
		res := a.client().send(req)
		if res.code != tc.code {
			t.Errorf("%s: %d, want %d", tc.name, res.code, tc.code)
		}
		if tc.code == 421 && res.apiError(t) != (apiError{Code: "misdirected", Message: "this server answers only https requests through its public address"}) {
			t.Errorf("%s: %s", tc.name, res.body)
		}
	}
	for _, path := range []string{"/healthz", "/readyz"} {
		req, _ := http.NewRequest("GET", path, nil)
		req.RemoteAddr = "192.168.1.50:5000"
		if res := a.client().send(req); res.code != 200 {
			t.Errorf("%s over plain http: %d", path, res.code)
		}
	}
}

func TestHealthAndReadiness(t *testing.T) {
	down := errors.New("database down")
	ready := error(nil)
	a := newApp(t, func(d *Deps) { d.Ready = func(context.Context) error { return ready } })
	c := a.client()
	if res := c.get("/healthz"); res.code != 200 || res.body != "ok" {
		t.Errorf("healthz: %d %q", res.code, res.body)
	}
	if res := c.get("/readyz"); res.code != 200 || res.body != "ready" {
		t.Errorf("readyz: %d %q", res.code, res.body)
	}
	ready = down
	if res := c.get("/readyz"); res.code != 503 || res.body != "not ready" {
		t.Errorf("readyz when down: %d %q", res.code, res.body)
	}
	if res := c.get("/healthz"); res.code != 200 {
		t.Errorf("healthz when not ready: %d", res.code)
	}
	if !strings.Contains(a.logs.String(), "database down") {
		t.Errorf("the readiness failure isn't logged: %s", a.logs.String())
	}
	// The real check: the store's ping.
	b := newApp(t)
	if res := b.client().get("/readyz"); res.code != 200 {
		t.Errorf("readyz with the store: %d", res.code)
	}
	b.st.Close()
	if res := b.client().get("/readyz"); res.code != 503 {
		t.Errorf("readyz with a closed store: %d", res.code)
	}
}

func TestSignInRateLimit(t *testing.T) {
	a := newApp(t)
	c := a.client()
	for i := range 10 {
		if res := c.postJSON("/auth/webauthn/login/begin", ""); res.code != 200 {
			t.Fatalf("attempt %d: %d %s", i+1, res.code, res.body)
		}
	}
	res := c.postJSON("/auth/webauthn/login/begin", "")
	if res.code != 429 || res.header.Get("Retry-After") != "6" || res.apiError(t).Code != "rate_limited" {
		t.Fatalf("11th attempt: %d %v %s", res.code, res.header, res.body)
	}
	// Each sign-in route takes from the same bucket.
	if res := c.postJSON("/auth/webauthn/register/begin", `{"token":"x","label":"y"}`); res.code != 429 {
		t.Fatalf("register after the limit: %d", res.code)
	}
	other := a.client()
	other.ip = "203.0.113.99"
	if res := other.postJSON("/auth/webauthn/login/begin", ""); res.code != 200 {
		t.Fatalf("another address: %d", res.code)
	}
	a.clock.Advance(6 * time.Second)
	if res := c.postJSON("/auth/webauthn/login/begin", ""); res.code != 200 {
		t.Fatalf("after 6 seconds: %d", res.code)
	}
}

// TestLogs checks the request log line and that no log line holds item
// contents, a query or the text of a refused request.
func TestLogs(t *testing.T) {
	a := newApp(t)
	c := a.signedIn("Ada")
	const marker = "zebracrossing"
	it := c.create(`{"contents":"` + marker + `"}`)
	c.get("/api/items?q=" + marker)
	c.get("/api/items?q=" + marker + "&owner=%FF")
	c.postJSON("/api/items", `{"contents":"`+marker+`","colour":"`+marker+`"}`)
	c.do("PATCH", "/api/items/"+itoa(it.ID), "application/json", `{"version":9,"contents":"`+marker+`"}`)
	logs := a.logs.String()
	if strings.Contains(logs, marker) {
		t.Fatalf("a log line holds the marker:\n%s", logs)
	}
	want := `"msg":"request","method":"GET","path":"/api/items","status":200,"duration_ms":0,"ip":"203.0.113.7"}`
	if !strings.Contains(logs, want) {
		t.Fatalf("no request line %s in:\n%s", want, logs)
	}
}

// TestSessionCheckFailure breaks the sessions table: a session route
// answers 500 and keeps the cookie, rather than letting the request
// through or signing the user out.
func TestSessionCheckFailure(t *testing.T) {
	a := newApp(t)
	c := a.signedIn("Ada")
	a.exec("DROP TABLE sessions CASCADE")
	res := c.get("/api/me")
	if res.code != 500 || res.apiError(t) != (apiError{Code: "internal", Message: "internal error"}) || len(res.cookies) != 0 {
		t.Fatalf("%d %s, cookies %v", res.code, res.body, res.cookies)
	}
}

// TestInternalErrorsDontLeak breaks the database: the answer is a bare
// 500 and the log has the error.
func TestInternalErrorsDontLeak(t *testing.T) {
	a := newApp(t)
	c := a.signedIn("Ada")
	a.exec("DROP VIEW live_items CASCADE")
	res := c.get("/api/items")
	if res.code != 500 || res.apiError(t) != (apiError{Code: "internal", Message: "internal error"}) {
		t.Fatalf("%d %s", res.code, res.body)
	}
	if !strings.Contains(a.logs.String(), `"msg":"request failed","route":"GET /api/items"`) {
		t.Fatalf("not logged: %s", a.logs.String())
	}
}
