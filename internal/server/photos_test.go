package server

import (
	"bytes"
	"errors"
	"fmt"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/cderici/depot/internal/photos"
)

func TestPhotosOverHTTP(t *testing.T) {
	a := newApp(t)
	c := a.signedIn("Ada")
	it := c.create(`{"number":1}`)
	jpg := testJPEG(t, 64, 48)
	res := c.upload(it.ID, jpg)
	var up struct {
		Photo   photoJSON
		Version int
	}
	res.json(t, &up)
	if res.code != 201 || res.body != fmt.Sprintf(`{"photo":{"id":%d,"width":64,"height":48},"version":2}`+"\n", up.Photo.ID) {
		t.Fatalf("upload: %d %s", res.code, res.body)
	}
	var got itemJSON
	c.get("/api/items/"+itoa(it.ID)).json(t, &got)
	if got.Version != 2 || len(got.Photos) != 1 || got.Photos[0] != up.Photo {
		t.Fatalf("item after upload: %+v", got)
	}
	var page struct{ Items []entryJSON }
	c.get("/api/items").json(t, &page)
	if e := page.Items[0]; e.CoverPhoto == nil || *e.CoverPhoto != up.Photo.ID || e.PhotoCount != 1 {
		t.Fatalf("list entry: %+v", e)
	}

	full := c.get("/media/" + itoa(up.Photo.ID) + ".jpg")
	thumb := c.get("/media/" + itoa(up.Photo.ID) + ".thumb.jpg")
	for _, r := range []response{full, thumb} {
		if r.code != 200 || r.header.Get("Content-Type") != "image/jpeg" ||
			r.header.Get("Cache-Control") != "private, max-age=31536000, immutable" ||
			r.header.Get("Content-Length") != itoa(int64(len(r.body))) {
			t.Fatalf("media: %d %v", r.code, r.header)
		}
	}
	if full.body != string(jpg) {
		t.Fatal("the full photo isn't the uploaded bytes")
	}
	if cfg, err := jpeg.DecodeConfig(strings.NewReader(thumb.body)); err != nil || cfg.Width != 64 || cfg.Height != 48 || thumb.body == full.body {
		t.Fatalf("thumbnail: %+v, %v", cfg, err)
	}
	for _, path := range []string{"/media/x.jpg", "/media/1.png", "/media/01.jpg", "/media/" + itoa(up.Photo.ID) + ".thumb.png"} {
		if res := c.get(path); res.code != 404 {
			t.Errorf("%s: %d", path, res.code)
		}
	}

	res = c.do("DELETE", "/api/photos/"+itoa(up.Photo.ID), "", "")
	if res.code != 200 || res.body != `{"version":3}`+"\n" {
		t.Fatalf("delete photo: %d %s", res.code, res.body)
	}
	for _, path := range []string{"/media/" + itoa(up.Photo.ID) + ".jpg", "/media/" + itoa(up.Photo.ID) + ".thumb.jpg"} {
		if res := c.get(path); res.code != 404 || res.apiError(t).Code != "not_found" {
			t.Errorf("%s after delete: %d", path, res.code)
		}
	}
	if res := c.do("DELETE", "/api/photos/"+itoa(up.Photo.ID), "", ""); res.code != 404 {
		t.Errorf("delete the photo again: %d", res.code)
	}
}

func TestPhotoUploadErrors(t *testing.T) {
	jpg := testJPEG(t, 64, 48)
	limit := int64(len(jpg) + 100)
	// pad fills a JPEG with bytes after its end to n bytes in all.
	pad := func(n int64) []byte { return append(append([]byte{}, jpg...), make([]byte, n-int64(len(jpg)))...) }
	a := newApp(t, func(d *Deps) { d.MaxPhotoBytes = limit })
	c := a.signedIn("Ada")
	it := c.create(`{"number":1}`)
	path := "/api/items/" + itoa(it.ID) + "/photos"
	refused := func(what string, res response, msg string) {
		t.Helper()
		if res.code != 400 || res.apiError(t) != (apiError{Code: "invalid", Message: msg, Field: "photo", Reason: msg}) {
			t.Errorf("%s: %d %s", what, res.code, res.body)
		}
	}
	shape := `the photo must be the only part of a multipart/form-data body, named "photo", of type image/jpeg`
	tooLarge := fmt.Sprintf("the photo is too large: the limit is %d bytes", limit)
	refused("a turned photo", c.upload(it.ID, turnedJPEG(t)), "the photo is marked as turned (an EXIF orientation other than 1)")
	refused("text", c.upload(it.ID, []byte("hello")), "the photo is not a JPEG")
	refused("one byte over the limit", c.upload(it.ID, pad(limit+1)), tooLarge)
	huge := make([]byte, limit+multipartAllowance)
	body, ct := multipartBody(t, part{"photo", "image/jpeg", huge})
	refused("a body over the limit", c.do("POST", path, ct, body), tooLarge)
	req := c.request("POST", path, ct, io.MultiReader(strings.NewReader(body)))
	refused("a body over the limit, without a length", c.send(req), tooLarge)
	// Bodies without a length that go over the limit outside the photo:
	// in the preamble, and in a second part's header.
	body, ct = multipartBody(t, part{"photo", "image/jpeg", jpg})
	req = c.request("POST", path, ct, io.MultiReader(strings.NewReader(strings.Repeat("x\r\n", 25000)+body)))
	refused("a long preamble", c.send(req), tooLarge)
	boundary := ct[strings.Index(ct, "boundary=")+len("boundary="):]
	second := "\r\n--" + boundary + "\r\nContent-Disposition: form-data; name=\"x\"\r\n" +
		strings.Repeat("X-Pad: "+strings.Repeat("p", 60)+"\r\n", 1200)
	withSecond := strings.Replace(body, "\r\n--"+boundary+"--", second, 1)
	req = c.request("POST", path, ct, io.MultiReader(strings.NewReader(withSecond)))
	refused("a second part with a long header", c.send(req), tooLarge)
	body, ct = multipartBody(t, part{"file", "image/jpeg", jpg})
	refused("another part name", c.do("POST", path, ct, body), shape)
	body, ct = multipartBody(t, part{"photo", "image/png", jpg})
	refused("another type", c.do("POST", path, ct, body), shape)
	body, ct = multipartBody(t, part{"photo", "", jpg})
	refused("no type", c.do("POST", path, ct, body), shape)
	body, ct = multipartBody(t, part{"photo", "image/jpeg", jpg}, part{"photo", "image/jpeg", jpg})
	refused("two parts", c.do("POST", path, ct, body), shape)
	body, ct = multipartBody(t)
	refused("no part", c.do("POST", path, ct, body), shape)
	refused("not multipart", c.postJSON(path, `{}`), shape)
	body, ct = multipartBody(t, part{"photo", "image/jpeg", jpg})
	refused("cut off", c.do("POST", path, ct, body[:len(body)/2]), "the photo broke off before its end")

	if res := c.upload(it.ID, pad(limit)); res.code != 201 {
		t.Fatalf("exactly at the limit: %d %s", res.code, res.body)
	}
	body, ct = multipartBody(t, part{"photo", "image/jpeg; charset=binary", jpg})
	if res := c.do("POST", path, ct, body); res.code != 201 {
		t.Fatalf("a type with a parameter: %d %s", res.code, res.body)
	}
	var got itemJSON
	c.get("/api/items/"+itoa(it.ID)).json(t, &got)
	if len(got.Photos) != 2 || got.Version != 3 {
		t.Fatalf("refused uploads stored something: %+v", got)
	}
}

func TestPhotoRuleError(t *testing.T) {
	for _, err := range []error{photos.ErrNotJPEG, photos.ErrUnreadable, photos.ErrTooLarge, photos.ErrBadSize, photos.ErrOrientation} {
		if !photoRuleError(fmt.Errorf("x: %w", err)) {
			t.Errorf("%v is not a photo rule error", err)
		}
	}
	if photoRuleError(fmt.Errorf("photos: encoding the thumbnail: %w", errors.New("disk full"))) || photoRuleError(nil) {
		t.Error("a failure of Depot counts as a photo rule error")
	}
}

// TestDeletedItemAnd404s checks every route that names a deleted item or
// photo.
func TestDeletedItemAnd404s(t *testing.T) {
	a := newApp(t)
	c := a.signedIn("Ada")
	it := c.create(`{"number":1}`)
	var up struct{ Photo photoJSON }
	c.upload(it.ID, testJPEG(t, 8, 8)).json(t, &up)
	if res := c.do("DELETE", "/api/items/"+itoa(it.ID)+"?version=2", "", ""); res.code != 204 {
		t.Fatalf("delete: %d %s", res.code, res.body)
	}
	id, pid := itoa(it.ID), itoa(up.Photo.ID)
	body, ct := multipartBody(t, part{"photo", "image/jpeg", testJPEG(t, 8, 8)})
	for _, r := range []struct{ method, path, ct, body string }{
		{"GET", "/api/items/" + id, "", ""},
		{"PATCH", "/api/items/" + id, "application/json", `{"version":3,"contents":"x"}`},
		{"PATCH", "/api/items/" + id, "application/json", `{"version":2,"contents":"x"}`},
		{"DELETE", "/api/items/" + id + "?version=3", "", ""},
		{"POST", "/api/items/" + id + "/photos", ct, body},
		{"DELETE", "/api/photos/" + pid, "", ""},
		{"GET", "/media/" + pid + ".jpg", "", ""},
		{"GET", "/media/" + pid + ".thumb.jpg", "", ""},
	} {
		if res := c.do(r.method, r.path, r.ct, r.body); res.code != 404 || res.apiError(t).Code != "not_found" {
			t.Errorf("%s %s: %d %s", r.method, r.path, res.code, res.body)
		}
	}
}

// TestPhotoSlots fills the only slot with an upload that never finishes:
// another upload waits PhotoWait and gets 503; once the slot is free,
// uploads work again.
func TestPhotoSlots(t *testing.T) {
	a := newApp(t, func(d *Deps) { d.PhotoSlots = 1; d.PhotoWait = 50 * time.Millisecond })
	c := a.signedIn("Ada")
	it := c.create(`{"number":1}`)
	path := "/api/items/" + itoa(it.ID) + "/photos"
	body, ct := multipartBody(t, part{"photo", "image/jpeg", testJPEG(t, 8, 8)})

	pr, pw := io.Pipe()
	first := make(chan response, 1)
	go func() { first <- c.send(c.request("POST", path, ct, pr)) }()
	// A pipe write returns once the handler has read it, so the handler
	// holds the slot after this.
	if _, err := pw.Write([]byte(body[:200])); err != nil {
		t.Fatal(err)
	}
	if res := c.do("POST", path, ct, body); res.code != 503 || res.apiError(t) != (apiError{Code: "busy", Message: "too many photo uploads at once; try again"}) {
		t.Fatalf("second upload: %d %s", res.code, res.body)
	}
	pw.Close()
	if res := <-first; res.code != 400 {
		t.Fatalf("the cut-off upload: %d %s", res.code, res.body)
	}
	if res := c.do("POST", path, ct, body); res.code != 201 {
		t.Fatalf("after the slot is free: %d %s", res.code, res.body)
	}
}

// slowReader returns its data in four pieces, waiting before each one.
type slowReader struct {
	data  []byte
	pause time.Duration
	sent  int
}

func (r *slowReader) Read(p []byte) (int, error) {
	if r.sent == len(r.data) {
		return 0, io.EOF
	}
	time.Sleep(r.pause)
	n := min(len(p), len(r.data)/4+1, len(r.data)-r.sent)
	copy(p, r.data[r.sent:r.sent+n])
	r.sent += n
	return n, nil
}

// TestPhotoDeadlines runs the server with read and write timeouts of
// 100 ms: a photo that takes 300 ms to arrive still gets its answer,
// while a JSON body that slow fails; an upload that waits 150 ms for a
// slot gets its 503.
func TestPhotoDeadlines(t *testing.T) {
	a := newApp(t, func(d *Deps) {
		d.TrustedProxies = append(d.TrustedProxies, netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("::1/128"))
		d.PhotoSlots = 1
		d.PhotoWait = 150 * time.Millisecond
	})
	c := a.signedIn("Ada")
	it := c.create(`{"number":1}`)
	srv := httptest.NewUnstartedServer(a.handler)
	srv.Config.ReadTimeout = 100 * time.Millisecond
	srv.Config.WriteTimeout = 100 * time.Millisecond
	srv.Start()
	defer srv.Close()
	send := func(path, ct string, body io.Reader, length int64) (*http.Response, error) {
		req, err := http.NewRequest("POST", srv.URL+path, body)
		if err != nil {
			t.Fatal(err)
		}
		req.ContentLength = length
		req.Header.Set("Content-Type", ct)
		req.Header.Set("Origin", testOrigin)
		req.Header.Set("X-Forwarded-Proto", "https")
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: c.cookies[sessionCookie].Value})
		return srv.Client().Do(req)
	}
	slow := func(s string) (io.Reader, int64) {
		return &slowReader{data: []byte(s), pause: 75 * time.Millisecond}, int64(len(s))
	}
	photoPath := "/api/items/" + itoa(it.ID) + "/photos"
	body, ct := multipartBody(t, part{"photo", "image/jpeg", testJPEG(t, 8, 8)})
	r, n := slow(body)
	res, err := send(photoPath, ct, r, n)
	if err != nil {
		t.Fatalf("slow photo: %v", err)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 201 || !bytes.Contains(b, []byte(`"version":2`)) {
		t.Fatalf("slow photo: %d %s", res.StatusCode, b)
	}
	r, n = slow(`{"contents":"` + strings.Repeat("a", 100) + `"}`)
	res, err = send("/api/items", "application/json", r, n)
	if err == nil {
		res.Body.Close()
		if res.StatusCode == 201 {
			t.Fatal("a slow JSON body was accepted: the timeouts don't apply")
		}
	}

	// An upload that never ends holds the only slot: the handler is the
	// same, and a pipe write returns once the handler has read it.
	pr, pw := io.Pipe()
	first := make(chan response, 1)
	go func() { first <- c.send(c.request("POST", photoPath, ct, pr)) }()
	if _, err := pw.Write([]byte(body[:200])); err != nil {
		t.Fatal(err)
	}
	res, err = send(photoPath, ct, strings.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatalf("an upload without a slot: %v", err)
	}
	b, _ = io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 503 || !bytes.Contains(b, []byte(`"code":"busy"`)) {
		t.Fatalf("an upload without a slot: %d %s", res.StatusCode, b)
	}
	pw.Close()
	<-first
}
