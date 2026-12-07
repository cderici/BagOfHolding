package server

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/descope/virtualwebauthn"

	"github.com/cderici/depot/internal/auth"
)

func TestSignInOverHTTP(t *testing.T) {
	a := newApp(t)
	c := a.client()
	res := c.postJSON("/auth/webauthn/register/begin", `{"token":"`+a.enrollToken("Ada")+`","label":"phone"}`)
	cer := findCookie(res.cookies, ceremonyCookie)
	if res.code != 200 || cer == nil || cer.MaxAge != 300 || !cer.HttpOnly || !cer.Secure || cer.SameSite != http.SameSiteStrictMode || cer.Path != "/" {
		t.Fatalf("begin: %d, ceremony cookie %+v", res.code, cer)
	}
	ao, err := virtualwebauthn.ParseAttestationOptions(res.body)
	if err != nil {
		t.Fatal(err)
	}
	res = c.postJSON("/auth/webauthn/register/finish", virtualwebauthn.CreateAttestationResponse(testRP, c.authr, c.cred, *ao))
	sc := findCookie(res.cookies, sessionCookie)
	if res.code != 204 || sc == nil || sc.MaxAge != 30*24*3600 || !sc.HttpOnly || !sc.Secure || sc.SameSite != http.SameSiteStrictMode || sc.Path != "/" {
		t.Fatalf("finish: %d, session cookie %+v", res.code, sc)
	}
	if ck := findCookie(res.cookies, ceremonyCookie); ck == nil || ck.MaxAge >= 0 {
		t.Fatalf("the ceremony cookie isn't cleared: %+v", ck)
	}
	c.authr.Options.UserHandle = []byte(ao.UserID)
	c.authr.AddCredential(c.cred)
	if res := c.get("/api/me"); res.body != `{"name":"Ada","title":"Test Depot"}`+"\n" {
		t.Fatalf("me: %d %s", res.code, res.body)
	}

	res = c.postJSON("/auth/logout", "")
	if ck := findCookie(res.cookies, sessionCookie); res.code != 204 || ck == nil || ck.MaxAge >= 0 {
		t.Fatalf("logout: %d, cookie %+v", res.code, ck)
	}
	if res := c.get("/api/me"); res.code != 401 {
		t.Fatalf("me after logout: %d", res.code)
	}
	if res := c.login(); res.code != 204 {
		t.Fatalf("login: %d %s", res.code, res.body)
	}
	if res := c.get("/api/me"); res.code != 200 {
		t.Fatalf("me after login: %d", res.code)
	}
}

func TestAddDeviceLink(t *testing.T) {
	a := newApp(t)
	c := a.signedIn("Ada")
	res := c.postJSON("/api/enrollments", "")
	var link struct {
		Link      string `json:"link"`
		ExpiresAt string `json:"expires_at"`
	}
	res.json(t, &link)
	token, ok := strings.CutPrefix(link.Link, testOrigin+"/enroll#t=")
	if res.code != 201 || !ok || token == "" || link.ExpiresAt != "2026-12-01T12:15:00Z" {
		t.Fatalf("link: %d %s", res.code, res.body)
	}
	phone := a.client()
	if res := phone.register(token, "phone"); res.code != 204 {
		t.Fatalf("register with the link: %d %s", res.code, res.body)
	}
	if res := phone.get("/api/me"); res.body != `{"name":"Ada","title":"Test Depot"}`+"\n" {
		t.Fatalf("the new device's user: %s", res.body)
	}
}

func TestAuthErrorsOverHTTP(t *testing.T) {
	a := newAppWith(t, func(c *auth.Config) { c.MaxCeremonies = 2 })
	c := a.signedIn("Ada") // its ceremony is finished
	// Each client has its own address, so the sign-in rate limit doesn't
	// stop the test.
	anon := a.client()
	anon.ip = "203.0.113.20"
	invalid := func(what string, res response, field string) {
		t.Helper()
		if e := res.apiError(t); res.code != 400 || e.Code != "invalid" || e.Field != field {
			t.Errorf("%s: %d %s", what, res.code, res.body)
		}
	}
	invalid("a wrong token", anon.register("nonsense", "phone"), "token")
	invalid("an empty label", anon.register(a.enrollToken("Ada"), ""), "label")
	invalid("a token that isn't text", anon.postJSON("/auth/webauthn/register/begin", `{"token":5,"label":"x"}`), "token")
	invalid("an unknown field", anon.postJSON("/auth/webauthn/register/begin", `{"token":"x","label":"x","user":"x"}`), "user")
	invalid("finish without a ceremony", anon.postJSON("/auth/webauthn/login/finish", `{}`), "ceremony")
	// The finish bodies follow the text rules too.
	anon.postJSON("/auth/webauthn/login/begin", "")
	invalid("a finish body with invalid UTF-8", anon.postJSON("/auth/webauthn/login/finish", "{\"a\":\"\xff\"}"), "body")

	// The same passkey again, with a new link.
	again := a.client()
	again.ip = "203.0.113.30"
	again.authr, again.cred = c.authr, c.cred
	if res := again.register(a.enrollToken("Ada"), "again"); res.code != 409 || res.apiError(t).Code != "passkey_exists" {
		t.Errorf("a passkey registered twice: %d %s", res.code, res.body)
	}

	// A response for another origin fails verification, and is logged.
	res := c.postJSON("/auth/webauthn/login/begin", "")
	ao, _ := virtualwebauthn.ParseAssertionOptions(res.body)
	evil := virtualwebauthn.RelyingParty{ID: "depot.example.com", Name: "Depot", Origin: "https://evil.example.com"}
	res = c.postJSON("/auth/webauthn/login/finish", virtualwebauthn.CreateAssertionResponse(evil, c.authr, c.cred, *ao))
	if res.code != 401 || res.apiError(t) != (apiError{Code: "unauthorized", Message: "the passkey could not be verified"}) {
		t.Errorf("wrong origin: %d %s", res.code, res.body)
	}
	if !strings.Contains(a.logs.String(), `"msg":"passkey not verified","route":"POST /auth/webauthn/login/finish","err":"auth: passkey verification failed`) {
		t.Errorf("the failure isn't logged: %s", a.logs.String())
	}

	// Two ceremonies in progress at most.
	other := a.client()
	other.ip = "203.0.113.50"
	other.postJSON("/auth/webauthn/login/begin", "")
	other.postJSON("/auth/webauthn/login/begin", "")
	if res := other.postJSON("/auth/webauthn/login/begin", ""); res.code != 503 || res.apiError(t).Code != "busy" {
		t.Errorf("a third ceremony: %d %s", res.code, res.body)
	}
}

// revokingAuth ends every session right before a logout, as a second
// logout or "sessions revoke" can do between the session check and the
// logout.
type revokingAuth struct{ *auth.Service }

func (r revokingAuth) Logout(ctx context.Context, token, ip string) error {
	if _, err := r.RevokeAllSessions(ctx, ip); err != nil {
		return err
	}
	return r.Service.Logout(ctx, token, ip)
}

func TestLogoutAfterRevoke(t *testing.T) {
	a := newApp(t)
	b := newApp(t, func(d *Deps) { d.Auth = revokingAuth{a.auth}; d.Items = a.items })
	c := a.signedIn("Ada")
	c.app = b
	res := c.postJSON("/auth/logout", "")
	if ck := findCookie(res.cookies, sessionCookie); res.code != 401 || res.apiError(t).Code != "unauthorized" || ck == nil || ck.MaxAge >= 0 {
		t.Fatalf("logout after a revoke: %d %s, cookie %+v", res.code, res.body, ck)
	}
}
