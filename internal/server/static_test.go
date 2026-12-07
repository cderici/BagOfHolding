package server

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/cderici/depot/internal/clock"
)

// staticOrigin is a development origin, which plain HTTP requests reach.
const staticOrigin = "http://localhost:8080"

// staticServer is the server without a database: the page's routes don't
// use one.
func staticServer(t *testing.T, title string, assets fstest.MapFS) http.Handler {
	t.Helper()
	return New(Deps{Origin: staticOrigin, Title: title, Assets: assets, Clock: clock.Real{}, Log: slog.New(slog.DiscardHandler)})
}

func get(h http.Handler, path string, header ...string) *http.Response {
	r := httptest.NewRequest("GET", staticOrigin+path, nil)
	for i := 0; i+1 < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Result()
}

func body(t *testing.T, res *http.Response) string {
	t.Helper()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestStaticFiles(t *testing.T) {
	h := staticServer(t, "Test Depot", testAssets())
	for _, c := range []struct{ path, body, contentType, cache string }{
		{"/app.js", "console.log(1)", "text/javascript; charset=utf-8", "no-cache"},
		{"/app.js?v=2", "console.log(1)", "text/javascript; charset=utf-8", "no-cache"},
		{"/style.css", "body{}", "text/css; charset=utf-8", "no-cache"},
		{"/favicon.svg", "<svg></svg>", "image/svg+xml", "no-cache"},
		{"/icons/icon-192.png", "png192", "image/png", "no-cache"},
		{"/icons/icon-maskable-512.png", "pngmask", "image/png", "no-cache"},
		{"/fonts/inter-latin-wght-normal.woff2", "woff2", "font/woff2", "public, max-age=31536000, immutable"},
		{"/", testIndex, "text/html; charset=utf-8", "no-cache"},
	} {
		res := get(h, c.path)
		if got := body(t, res); res.StatusCode != 200 || got != c.body || res.Header.Get("Content-Type") != c.contentType ||
			res.Header.Get("Cache-Control") != c.cache || res.Header.Get("ETag") == "" {
			t.Errorf("%s: %d %q %v", c.path, res.StatusCode, got, res.Header)
		}
	}
}

// TestStaticRevalidation checks that a browser revalidating a file it
// holds gets 304 without the body, and the new file after a change.
func TestStaticRevalidation(t *testing.T) {
	h := staticServer(t, "Test Depot", testAssets())
	etag := get(h, "/app.js").Header.Get("ETag")
	if res := get(h, "/app.js", "If-None-Match", etag); res.StatusCode != 304 || body(t, res) != "" {
		t.Errorf("same file: %d", res.StatusCode)
	}
	changed := testAssets()
	changed["dist/app.js"] = &fstest.MapFile{Data: []byte("console.log(2)")}
	res := get(staticServer(t, "Test Depot", changed), "/app.js", "If-None-Match", etag)
	if got := body(t, res); res.StatusCode != 200 || got != "console.log(2)" {
		t.Errorf("changed file: %d %q", res.StatusCode, got)
	}
	if get(h, "/", "If-None-Match", get(h, "/").Header.Get("ETag")).StatusCode != 304 {
		t.Error("the page is not revalidated")
	}
}

func TestStaticNotFound(t *testing.T) {
	h := staticServer(t, "Test Depot", testAssets())
	for _, path := range []string{
		"/fonts/missing.woff2",
		"/fonts/OFL-Inter.txt", // in fonts/, but not a font
		"/fonts/..%2fstyle.css",
		"/fonts/Inter.WOFF2",
		"/icons/other.png",
		"/icons/..%2ffavicon.svg",
		"/dist/app.js",
		"/index.html",
	} {
		res := get(h, path)
		var e apiError
		if err := json.Unmarshal([]byte(body(t, res)), &e); res.StatusCode != 404 || err != nil || e.Code != "not_found" {
			t.Errorf("%s: %d %v %v", path, res.StatusCode, e, err)
		}
	}
}

func TestManifest(t *testing.T) {
	title := `Ada's "Depot" <home>`
	res := get(staticServer(t, title, testAssets()), "/manifest.webmanifest")
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "application/manifest+json" || res.Header.Get("Cache-Control") != "no-cache" {
		t.Fatalf("%d %v", res.StatusCode, res.Header)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(body(t, res)), &m); err != nil {
		t.Fatal(err)
	}
	icon := func(src, sizes, purpose string) any {
		return map[string]any{"src": src, "sizes": sizes, "type": "image/png", "purpose": purpose}
	}
	want := map[string]any{
		"id": "/", "name": title, "short_name": title, "start_url": "/", "scope": "/", "display": "standalone",
		"background_color": "#0d1422", "theme_color": "#0d1422",
		"icons": []any{
			icon("/icons/icon-192.png", "192x192", "any"),
			icon("/icons/icon-512.png", "512x512", "any"),
			icon("/icons/icon-maskable-512.png", "512x512", "maskable"),
		},
	}
	if !reflect.DeepEqual(m, want) {
		t.Errorf("manifest:\n%v\nwant\n%v", m, want)
	}
}

func TestPageTitleIsEscaped(t *testing.T) {
	res := get(staticServer(t, `<script>alert("x")</script> & co`, testAssets()), "/items/7")
	want := "<!doctype html><title>&lt;script&gt;alert(&#34;x&#34;)&lt;/script&gt; &amp; co</title>"
	if got := body(t, res); got != want {
		t.Errorf("page %q, want %q", got, want)
	}
}

// TestBrokenAssetsPanic checks that New refuses incomplete page files or
// a broken template at startup.
func TestBrokenAssetsPanic(t *testing.T) {
	for name, change := range map[string]func(fstest.MapFS){
		"no index.html":    func(m fstest.MapFS) { delete(m, "index.html") },
		"no bundle":        func(m fstest.MapFS) { delete(m, "dist/app.js") },
		"no maskable icon": func(m fstest.MapFS) { delete(m, "icons/icon-maskable-512.png") },
		"broken template":  func(m fstest.MapFS) { m["index.html"] = &fstest.MapFile{Data: []byte("<title>{{.Title</title>")} },
		"unknown field":    func(m fstest.MapFS) { m["index.html"] = &fstest.MapFile{Data: []byte("<title>{{.Name}}</title>")} },
	} {
		assets := testAssets()
		change(assets)
		func() {
			defer func() {
				if r := recover(); r == nil || !strings.HasPrefix(r.(string), "server: ") {
					t.Errorf("%s: recovered %v", name, r)
				}
			}()
			staticServer(t, "Test Depot", assets)
		}()
	}
}
