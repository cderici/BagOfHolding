package server

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/jpeg"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/textproto"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/descope/virtualwebauthn"
	"github.com/jackc/pgx/v5"

	"github.com/cderici/depot/internal/auth"
	"github.com/cderici/depot/internal/clock"
	"github.com/cderici/depot/internal/items"
	"github.com/cderici/depot/internal/store"
	"github.com/cderici/depot/internal/store/storetest"
)

const testOrigin = "https://depot.example.com"

var testRP = virtualwebauthn.RelyingParty{ID: "depot.example.com", Name: "Depot", Origin: testOrigin}

// testProxy is the trusted proxy every test request passes through.
const testProxy = "10.0.0.1"

// testAssets are the page's files for the tests; index.html is a
// template, and testIndex is what it gives for the title "Test Depot".
func testAssets() fstest.MapFS {
	return fstest.MapFS{
		"index.html":                          {Data: []byte("<!doctype html><title>{{.Title}}</title>")},
		"dist/app.js":                         {Data: []byte("console.log(1)")},
		"style.css":                           {Data: []byte("body{}")},
		"favicon.svg":                         {Data: []byte("<svg></svg>")},
		"icons/icon-192.png":                  {Data: []byte("png192")},
		"icons/icon-512.png":                  {Data: []byte("png512")},
		"icons/icon-maskable-512.png":         {Data: []byte("pngmask")},
		"fonts/inter-latin-wght-normal.woff2": {Data: []byte("woff2")},
		"fonts/OFL-Inter.txt":                 {Data: []byte("license")},
	}
}

const testIndex = "<!doctype html><title>Test Depot</title>"

var ctx = context.Background()

// app is the real server over a real database, with a fake clock.
type app struct {
	t       *testing.T
	url     string // the test database
	st      *store.Store
	clock   *clock.Fake
	auth    *auth.Service
	items   *items.Service
	logs    *syncBuffer
	deps    Deps
	handler http.Handler
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func newApp(t *testing.T, mod ...func(*Deps)) *app {
	t.Helper()
	return newAppWith(t, nil, mod...)
}

// newAppWith is newApp with the sign-in settings changed by authMod, when
// it isn't nil.
func newAppWith(t *testing.T, authMod func(*auth.Config), mod ...func(*Deps)) *app {
	t.Helper()
	url := storetest.MigratedURL(t)
	st, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	clk := clock.NewFake(t0)
	cfg := auth.DefaultConfig("depot.example.com", testOrigin, "Depot")
	if authMod != nil {
		authMod(&cfg)
	}
	a, err := auth.New(st.Auth(), clk, cfg)
	if err != nil {
		t.Fatal(err)
	}
	it := items.NewService(st, clk)
	logs := &syncBuffer{}
	d := Deps{
		Origin:         testOrigin,
		Title:          "Test Depot",
		TrustedProxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")},
		MaxPhotoBytes:  1 << 20,
		Assets:         testAssets(),
		Ready:          st.Ping,
		Auth:           a,
		Items:          it,
		Clock:          clk,
		Log:            slog.New(slog.NewJSONHandler(logs, nil)),
	}
	for _, m := range mod {
		m(&d)
	}
	return &app{t: t, url: url, st: st, clock: clk, auth: a, items: it, logs: logs, deps: d, handler: New(d)}
}

// exec runs SQL on the test database, beside the store.
func (a *app) exec(sql string, args ...any) {
	a.t.Helper()
	conn, err := pgx.Connect(ctx, a.url)
	if err != nil {
		a.t.Fatal(err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, sql, args...); err != nil {
		a.t.Fatal(err)
	}
}

// client is a browser: it keeps cookies and sends the Origin header.
type client struct {
	app     *app
	cookies map[string]*http.Cookie
	origin  string
	ip      string // the client address the proxy reports
	authr   virtualwebauthn.Authenticator
	cred    virtualwebauthn.Credential
}

func (a *app) client() *client {
	return &client{
		app: a, cookies: map[string]*http.Cookie{}, origin: testOrigin, ip: "203.0.113.7",
		authr: virtualwebauthn.NewAuthenticator(),
		cred:  virtualwebauthn.NewCredential(virtualwebauthn.KeyTypeEC2),
	}
}

type response struct {
	code    int
	body    string
	header  http.Header
	cookies []*http.Cookie
}

// json decodes the body into v, failing the test when it isn't JSON.
func (r response) json(t *testing.T, v any) {
	t.Helper()
	if err := json.Unmarshal([]byte(r.body), v); err != nil {
		t.Fatalf("body %q: %v", r.body, err)
	}
}

// apiError decodes an error body.
func (r response) apiError(t *testing.T) apiError {
	t.Helper()
	var e apiError
	r.json(t, &e)
	return e
}

func (c *client) send(req *http.Request) response {
	c.app.t.Helper()
	rec := httptest.NewRecorder()
	c.app.handler.ServeHTTP(rec, req)
	res := rec.Result()
	b, _ := io.ReadAll(res.Body)
	for _, ck := range res.Cookies() {
		if ck.MaxAge < 0 {
			delete(c.cookies, ck.Name)
		} else {
			c.cookies[ck.Name] = ck
		}
	}
	return response{code: rec.Code, body: string(b), header: res.Header, cookies: res.Cookies()}
}

func (c *client) do(method, path, contentType, body string) response {
	c.app.t.Helper()
	return c.send(c.request(method, path, contentType, strings.NewReader(body)))
}

// request builds a request from this client, as the proxy forwards it.
func (c *client) request(method, path, contentType string, body io.Reader) *http.Request {
	req := httptest.NewRequest(method, path, body)
	req.RemoteAddr = testProxy + ":4242"
	req.Header.Set("X-Forwarded-For", c.ip)
	req.Header.Set("X-Forwarded-Proto", "https")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if c.origin != "" {
		req.Header.Set("Origin", c.origin)
	}
	for _, ck := range c.cookies {
		req.AddCookie(&http.Cookie{Name: ck.Name, Value: ck.Value})
	}
	return req
}

func (c *client) get(path string) response {
	c.app.t.Helper()
	return c.do("GET", path, "", "")
}

func (c *client) postJSON(path, body string) response {
	c.app.t.Helper()
	return c.do("POST", path, "application/json", body)
}

// register enrolls this client's passkey with an enrollment token.
func (c *client) register(token, label string) response {
	c.app.t.Helper()
	res := c.postJSON("/auth/webauthn/register/begin", `{"token":"`+token+`","label":"`+label+`"}`)
	if res.code != 200 {
		return res
	}
	ao, err := virtualwebauthn.ParseAttestationOptions(res.body)
	if err != nil {
		c.app.t.Fatal(err)
	}
	res = c.postJSON("/auth/webauthn/register/finish", virtualwebauthn.CreateAttestationResponse(testRP, c.authr, c.cred, *ao))
	if res.code == 204 {
		c.authr.Options.UserHandle = []byte(ao.UserID)
		c.authr.AddCredential(c.cred)
	}
	return res
}

// login signs in with this client's passkey.
func (c *client) login() response {
	c.app.t.Helper()
	res := c.postJSON("/auth/webauthn/login/begin", "")
	if res.code != 200 {
		return res
	}
	ao, err := virtualwebauthn.ParseAssertionOptions(res.body)
	if err != nil {
		c.app.t.Fatal(err)
	}
	return c.postJSON("/auth/webauthn/login/finish", virtualwebauthn.CreateAssertionResponse(testRP, c.authr, c.cred, *ao))
}

// enrollToken makes an enrollment link token for the user name.
func (a *app) enrollToken(name string) string {
	a.t.Helper()
	tok, _, err := a.auth.CreateEnrollment(ctx, name, "local")
	if err != nil {
		a.t.Fatal(err)
	}
	return tok
}

// signedIn returns a client of the user name with a passkey and a session.
func (a *app) signedIn(name string) *client {
	a.t.Helper()
	c := a.client()
	if res := c.register(a.enrollToken(name), "laptop"); res.code != 204 {
		a.t.Fatalf("register: %d %s", res.code, res.body)
	}
	return c
}

// create adds an item over HTTP and returns it.
func (c *client) create(body string) itemJSON {
	c.app.t.Helper()
	res := c.postJSON("/api/items", body)
	if res.code != 201 {
		c.app.t.Fatalf("create %s: %d %s", body, res.code, res.body)
	}
	var it itemJSON
	res.json(c.app.t, &it)
	return it
}

func findCookie(cs []*http.Cookie, name string) *http.Cookie {
	for _, c := range cs {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// testJPEG returns a w×h JPEG.
func testJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// turnedJPEG returns a JPEG with an EXIF block that says orientation 6.
func turnedJPEG(t *testing.T) []byte {
	t.Helper()
	jpg := testJPEG(t, 64, 48)
	tiff := []byte("II\x2a\x00\x08\x00\x00\x00" + // header, first directory at 8
		"\x01\x00" + // one entry
		"\x12\x01\x03\x00\x01\x00\x00\x00\x06\x00\x00\x00" + // orientation, SHORT, 1, value 6
		"\x00\x00\x00\x00") // no next directory
	payload := append([]byte("Exif\x00\x00"), tiff...)
	seg := []byte{0xff, 0xe1, byte((len(payload) + 2) >> 8), byte(len(payload) + 2)}
	return append(append(append([]byte{}, jpg[:2]...), append(seg, payload...)...), jpg[2:]...)
}

// part is one part of a multipart body.
type part struct {
	name, contentType string
	data              []byte
}

// multipartBody returns a multipart/form-data body and its content type.
func multipartBody(t *testing.T, parts ...part) (string, string) {
	t.Helper()
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	for _, p := range parts {
		h := textproto.MIMEHeader{}
		h.Set("Content-Disposition", `form-data; name="`+p.name+`"; filename="p.jpg"`)
		if p.contentType != "" {
			h.Set("Content-Type", p.contentType)
		}
		w, err := mw.CreatePart(h)
		if err != nil {
			t.Fatal(err)
		}
		w.Write(p.data)
	}
	mw.Close()
	return b.String(), mw.FormDataContentType()
}

// upload sends one photo for an item.
func (c *client) upload(itemID int64, data []byte) response {
	c.app.t.Helper()
	body, ct := multipartBody(c.app.t, part{"photo", "image/jpeg", data})
	return c.do("POST", "/api/items/"+itoa(itemID)+"/photos", ct, body)
}
