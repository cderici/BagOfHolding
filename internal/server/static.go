package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"time"
)

// asset is one file of the web page, read once when the server starts.
type asset struct {
	body        []byte
	contentType string
	etag        string
}

func newAsset(body []byte, contentType string) asset {
	sum := sha256.Sum256(body)
	return asset{body, contentType, `"` + base64.RawURLEncoding.EncodeToString(sum[:12]) + `"`}
}

// serve writes the file with its ETag; a request with a matching
// If-None-Match gets 304 Not Modified.
func (a asset) serve(w http.ResponseWriter, r *http.Request, cacheControl string) {
	w.Header().Set("Content-Type", a.contentType)
	w.Header().Set("Cache-Control", cacheControl)
	w.Header().Set("ETag", a.etag)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(a.body))
}

// icons are the app icons the manifest lists, with their sizes.
var icons = []struct{ name, sizes, purpose string }{
	{"icon-192.png", "192x192", "any"},
	{"icon-512.png", "512x512", "any"},
	{"icon-maskable-512.png", "512x512", "maskable"},
}

// loadAssets reads the page's files from fsys: index.html filled in with
// the title, dist/app.js, style.css, favicon.svg, the icons and the fonts,
// and builds the manifest. It panics when a file is missing or index.html
// isn't a valid template: the files are embedded in the binary, so that is
// a broken build, and it shows at startup.
func loadAssets(fsys fs.FS, title string) map[string]asset {
	read := func(name string) []byte {
		b, err := fs.ReadFile(fsys, name)
		if err != nil {
			panic(fmt.Sprintf("server: web page file %s: %v", name, err))
		}
		return b
	}
	page, err := template.New("index.html").Parse(string(read("index.html")))
	if err != nil {
		panic(fmt.Sprintf("server: index.html: %v", err))
	}
	var html bytes.Buffer
	if err := page.Execute(&html, struct{ Title string }{title}); err != nil {
		panic(fmt.Sprintf("server: index.html: %v", err))
	}
	m := map[string]asset{
		"index.html":  newAsset(html.Bytes(), "text/html; charset=utf-8"),
		"app.js":      newAsset(read("dist/app.js"), "text/javascript; charset=utf-8"),
		"style.css":   newAsset(read("style.css"), "text/css; charset=utf-8"),
		"favicon.svg": newAsset(read("favicon.svg"), "image/svg+xml"),
		"manifest":    newAsset(manifest(title), "application/manifest+json"),
	}
	for _, ic := range icons {
		m["icons/"+ic.name] = newAsset(read("icons/"+ic.name), "image/png")
	}
	fonts, err := fs.Glob(fsys, "fonts/*.woff2")
	if err != nil {
		panic(err)
	}
	for _, f := range fonts {
		m[f] = newAsset(read(f), "font/woff2")
	}
	return m
}

// manifest returns the web app manifest that lets browsers install the
// app under the installation's title.
func manifest(title string) []byte {
	type icon struct {
		Src     string `json:"src"`
		Sizes   string `json:"sizes"`
		Type    string `json:"type"`
		Purpose string `json:"purpose"`
	}
	var is []icon
	for _, ic := range icons {
		is = append(is, icon{"/icons/" + ic.name, ic.sizes, "image/png", ic.purpose})
	}
	b, err := json.Marshal(struct {
		ID              string `json:"id"`
		Name            string `json:"name"`
		ShortName       string `json:"short_name"`
		StartURL        string `json:"start_url"`
		Scope           string `json:"scope"`
		Display         string `json:"display"`
		BackgroundColor string `json:"background_color"`
		ThemeColor      string `json:"theme_color"`
		Icons           []icon `json:"icons"`
	}{"/", title, title, "/", "/", "standalone", "#0d1422", "#0d1422", is})
	if err != nil {
		panic(err)
	}
	return b
}

// page serves the web page for every page address.
func (s *srv) page(w http.ResponseWriter, r *http.Request) {
	s.assets["index.html"].serve(w, r, "no-cache")
}

func (s *srv) script(w http.ResponseWriter, r *http.Request) {
	s.assets["app.js"].serve(w, r, "no-cache")
}

func (s *srv) styles(w http.ResponseWriter, r *http.Request) {
	s.assets["style.css"].serve(w, r, "no-cache")
}

func (s *srv) favicon(w http.ResponseWriter, r *http.Request) {
	s.assets["favicon.svg"].serve(w, r, "no-cache")
}

func (s *srv) manifest(w http.ResponseWriter, r *http.Request) {
	s.assets["manifest"].serve(w, r, "no-cache")
}

func (s *srv) icon(w http.ResponseWriter, r *http.Request) {
	a, ok := s.assets["icons/"+r.PathValue("name")]
	if !ok {
		s.notFound(w, r)
		return
	}
	a.serve(w, r, "no-cache")
}

// font serves fonts/{name}, one of the woff2 files loadAssets read. A
// font file never changes in place (a new font gets a new name), so
// browsers may keep it for a year without asking.
func (s *srv) font(w http.ResponseWriter, r *http.Request) {
	a, ok := s.assets["fonts/"+r.PathValue("name")]
	if !ok {
		s.notFound(w, r)
		return
	}
	a.serve(w, r, "public, max-age=31536000, immutable")
}
