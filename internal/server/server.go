// Package server is Depot's HTTP adapter: it routes requests, applies the
// security rules, and turns requests into calls on the item and sign-in
// services.
package server

import (
	"context"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/cderici/depot/internal/auth"
	"github.com/cderici/depot/internal/items"
)

// Auth is what the server needs from the sign-in service.
type Auth interface {
	BeginRegistration(ctx context.Context, token, label string) (auth.Ceremony, error)
	FinishRegistration(ctx context.Context, ceremonyID string, body io.Reader, userAgent, ip string) (auth.NewSession, error)
	BeginLogin(ctx context.Context) (auth.Ceremony, error)
	FinishLogin(ctx context.Context, ceremonyID string, body io.Reader, userAgent, ip string) (auth.NewSession, error)
	ValidateSession(ctx context.Context, token string) (auth.Session, error)
	Logout(ctx context.Context, token, ip string) error
	CreateEnrollmentFor(ctx context.Context, userID int64, ip string) (string, time.Time, error)
}

// Items is what the server needs from the item service.
type Items interface {
	Create(ctx context.Context, by int64, f items.Fields) (items.Item, error)
	Get(ctx context.Context, id int64) (items.Item, error)
	Update(ctx context.Context, by, id int64, version int, p items.Patch) (items.Item, error)
	Delete(ctx context.Context, by, id int64, version int) error
	List(ctx context.Context, r items.ListRequest) (items.Page, error)
	Values(ctx context.Context) (items.Values, error)
	NextNumber(ctx context.Context) (n int, ok bool, err error)
	AddPhoto(ctx context.Context, by, itemID int64, p items.NewPhoto) (items.Photo, int, error)
	DeletePhoto(ctx context.Context, by, photoID int64) (int, error)
	PhotoJPEG(ctx context.Context, photoID int64, thumb bool) ([]byte, error)
}

// Clock tells the time.
type Clock interface {
	Now() time.Time
}

// Deps are the parts and settings the server uses.
type Deps struct {
	// Origin is the public origin, for example "https://depot.example.org".
	Origin string
	// Title is the installation's name, which /api/me reports.
	Title string
	// TrustedProxies are the proxies whose X-Forwarded-* headers count.
	TrustedProxies []netip.Prefix
	// MaxPhotoBytes is the largest photo upload.
	MaxPhotoBytes int64
	// PhotoSlots is how many uploads may read and process a photo at the
	// same time; 0 means 2.
	PhotoSlots int
	// PhotoWait is how long an upload waits for a slot before it answers
	// 503; 0 means 30 seconds.
	PhotoWait time.Duration
	// Assets holds the web page: index.html (a template that gets the
	// title), dist/app.js, style.css, favicon.svg, icons/ and fonts/.
	Assets fs.FS
	// Ready reports whether the server can answer requests.
	Ready func(context.Context) error
	Auth  Auth
	Items Items
	Clock Clock
	Log   *slog.Logger
}

type access int

const (
	public  access = iota // no session needed
	session               // a valid session cookie is needed
)

type bodyKind int

const (
	noBody    bodyKind = iota // the route reads no body
	jsonBody                  // a JSON body of at most maxJSONBody bytes
	photoBody                 // a multipart photo upload
)

// route is one entry of the routing table. Changing routes (POST, PATCH,
// DELETE) also need a matching Origin header.
type route struct {
	method, pattern string
	access          access
	limited         bool // the sign-in rate limit applies
	body            bodyKind
	params          []string // the query parameters an API route reads
	anyParams       bool     // the route reads no query parameters, so its query isn't checked
	handle          func(s *srv, w http.ResponseWriter, r *http.Request)
}

func (rt route) changing() bool {
	return rt.method != http.MethodGet && rt.method != "" // "" is the catch-all
}

func (rt route) name() string {
	if rt.method == "" {
		return rt.pattern
	}
	return rt.method + " " + rt.pattern
}

// routes is the whole server. Tests walk it to check the access rules.
var routes = []route{
	{method: "GET", pattern: "/healthz", anyParams: true, handle: (*srv).healthz},
	{method: "GET", pattern: "/readyz", anyParams: true, handle: (*srv).readyz},
	{method: "POST", pattern: "/auth/webauthn/register/begin", limited: true, body: jsonBody, handle: (*srv).registerBegin},
	{method: "POST", pattern: "/auth/webauthn/register/finish", limited: true, body: jsonBody, handle: (*srv).registerFinish},
	{method: "POST", pattern: "/auth/webauthn/login/begin", limited: true, handle: (*srv).loginBegin},
	{method: "POST", pattern: "/auth/webauthn/login/finish", limited: true, body: jsonBody, handle: (*srv).loginFinish},
	{method: "POST", pattern: "/auth/logout", access: session, handle: (*srv).logout},
	{method: "GET", pattern: "/api/me", access: session, handle: (*srv).me},
	{method: "POST", pattern: "/api/enrollments", access: session, handle: (*srv).createEnrollment},
	{method: "GET", pattern: "/api/items", access: session, params: []string{"q", "owner", "category", "tag", "location", "after", "limit"}, handle: (*srv).listItems},
	{method: "POST", pattern: "/api/items", access: session, body: jsonBody, handle: (*srv).createItem},
	{method: "GET", pattern: "/api/items/{id}", access: session, handle: (*srv).getItem},
	{method: "PATCH", pattern: "/api/items/{id}", access: session, body: jsonBody, handle: (*srv).updateItem},
	{method: "DELETE", pattern: "/api/items/{id}", access: session, params: []string{"version"}, handle: (*srv).deleteItem},
	{method: "POST", pattern: "/api/items/{id}/photos", access: session, body: photoBody, handle: (*srv).uploadPhoto},
	{method: "DELETE", pattern: "/api/photos/{id}", access: session, handle: (*srv).deletePhoto},
	{method: "GET", pattern: "/api/values", access: session, handle: (*srv).values},
	{method: "GET", pattern: "/api/next-number", access: session, handle: (*srv).nextNumber},
	{method: "GET", pattern: "/media/{file}", access: session, handle: (*srv).media},
	// The page's files, for anyone: the sign-in page needs them.
	{method: "GET", pattern: "/app.js", anyParams: true, handle: (*srv).script},
	{method: "GET", pattern: "/style.css", anyParams: true, handle: (*srv).styles},
	{method: "GET", pattern: "/favicon.svg", anyParams: true, handle: (*srv).favicon},
	{method: "GET", pattern: "/fonts/{name}", anyParams: true, handle: (*srv).font},
	{method: "GET", pattern: "/icons/{name}", anyParams: true, handle: (*srv).icon},
	{method: "GET", pattern: "/manifest.webmanifest", anyParams: true, handle: (*srv).manifest},
	// Page addresses: the page itself, for anyone. The page shows the
	// sign-in when there is no session.
	{method: "GET", pattern: "/{$}", anyParams: true, handle: (*srv).page},
	{method: "GET", pattern: "/items/new", anyParams: true, handle: (*srv).page},
	{method: "GET", pattern: "/items/{id}", anyParams: true, handle: (*srv).page},
	{method: "GET", pattern: "/items/{id}/edit", anyParams: true, handle: (*srv).page},
	{method: "GET", pattern: "/enroll", anyParams: true, handle: (*srv).page},
	// Everything else, with any method, is not found.
	{pattern: "/", anyParams: true, handle: (*srv).notFound},
}

type srv struct {
	Deps
	scheme  string // the scheme of Origin
	assets  map[string]asset
	limiter *limiter
	slots   chan struct{} // one value per photo upload in progress
}

// New returns the HTTP handler for the whole server. It panics when the
// page's files in d.Assets are incomplete or index.html isn't a valid
// template.
func New(d Deps) http.Handler {
	if d.Log == nil {
		d.Log = slog.New(slog.DiscardHandler)
	}
	if d.PhotoSlots == 0 {
		d.PhotoSlots = 2
	}
	if d.PhotoWait == 0 {
		d.PhotoWait = 30 * time.Second
	}
	s := &srv{
		Deps:    d,
		scheme:  strings.SplitN(d.Origin, "://", 2)[0],
		assets:  loadAssets(d.Assets, d.Title),
		limiter: newLimiter(10, 10),
		slots:   make(chan struct{}, d.PhotoSlots),
	}
	mux := http.NewServeMux()
	for _, rt := range routes {
		var h http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { rt.handle(s, w, r) })
		if rt.access == session {
			h = s.requireSession(h)
		}
		if rt.limited {
			h = s.rateLimited(h)
		}
		if rt.method != "" { // the catch-all reads no body and answers 404 to any request
			h = s.limitBody(rt, h)
		}
		if !rt.anyParams {
			h = s.checkQuery(rt, h)
		}
		if rt.changing() {
			h = s.requireOrigin(h)
		}
		inner, name := h, rt.name()
		mux.Handle(name, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			info(r).route = name
			inner.ServeHTTP(w, r)
		}))
	}
	return s.outer(mux)
}

func (s *srv) healthz(w http.ResponseWriter, r *http.Request) {
	writeText(w, http.StatusOK, "ok")
}

func (s *srv) readyz(w http.ResponseWriter, r *http.Request) {
	if err := s.Ready(r.Context()); err != nil {
		s.Log.Error("not ready", "err", err)
		writeText(w, http.StatusServiceUnavailable, "not ready")
		return
	}
	writeText(w, http.StatusOK, "ready")
}

func (s *srv) notFound(w http.ResponseWriter, r *http.Request) {
	writeError(w, http.StatusNotFound, apiError{Code: "not_found", Message: "not found"})
}
