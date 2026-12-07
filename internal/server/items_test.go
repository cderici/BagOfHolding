package server

import (
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/cderici/depot/internal/items"
	"pgregory.net/rapid"
)

func ptr[T any](v T) *T { return &v }

func TestItemsOverHTTP(t *testing.T) {
	a := newApp(t)
	c := a.signedIn("Ada")
	it := c.create(`{"number":42,"contents":"Winter coats\nand scarves","category":"Clothes","owners":["Bora","Ada"],"tags":["winter"],"location":"Attic"}`)
	want := fmt.Sprintf(`{"id":%d,"number":42,"contents":"Winter coats\nand scarves","category":"Clothes","owners":["Ada","Bora"],`+
		`"tags":["winter"],"location":"Attic","version":1,"created_at":"2026-12-01T12:00:00Z","created_by":"Ada",`+
		`"updated_at":"2026-12-01T12:00:00Z","updated_by":"Ada","photos":[]}`+"\n", it.ID)
	res := c.get("/api/items/" + itoa(it.ID))
	if res.code != 200 || res.body != want {
		t.Fatalf("get: %d\n%s\nwant\n%s", res.code, res.body, want)
	}
	if got := res.header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control %q", got)
	}
	bare := c.create(`{"contents":"a lamp"}`)
	if bare.Number != nil || bare.Category != nil || bare.Location != nil || len(bare.Owners) != 0 || len(bare.Tags) != 0 {
		t.Fatalf("item without values: %+v", bare)
	}

	res = c.get("/api/items")
	wantList := fmt.Sprintf(`{"items":[`+
		`{"id":%d,"number":42,"excerpt":"Winter coats and scarves","category":"Clothes","owners":["Ada","Bora"],"tags":["winter"],"location":"Attic","cover_photo":null,"photo_count":0,"updated_at":"2026-12-01T12:00:00Z","updated_by":"Ada"},`+
		`{"id":%d,"number":null,"excerpt":"a lamp","category":null,"owners":[],"tags":[],"location":null,"cover_photo":null,"photo_count":0,"updated_at":"2026-12-01T12:00:00Z","updated_by":"Ada"}`+
		`],"next":null,"more":false}`+"\n", it.ID, bare.ID)
	if res.code != 200 || res.body != wantList {
		t.Fatalf("list: %d\n%s\nwant\n%s", res.code, res.body, wantList)
	}
	var page struct {
		Items []entryJSON
		More  bool
	}
	c.get("/api/items?q=scarf").json(t, &page)
	if len(page.Items) != 1 || page.Items[0].ID != it.ID {
		t.Fatalf("search: %+v", page)
	}
	c.get("/api/items?q=lamp&location=Attic").json(t, &page)
	if len(page.Items) != 0 {
		t.Fatalf("search with a filter: %+v", page)
	}
	// A filter value is cleaned like a stored value.
	c.get("/api/items?owner=%20Ada%20%20").json(t, &page)
	if len(page.Items) != 1 || page.Items[0].ID != it.ID {
		t.Fatalf("filter with spaces: %+v", page)
	}

	if res := c.get("/api/values"); res.body != `{"categories":[{"value":"Clothes","count":1}],"locations":[{"value":"Attic","count":1}],"owners":[{"value":"Ada","count":1},{"value":"Bora","count":1}],"tags":[{"value":"winter","count":1}]}`+"\n" {
		t.Fatalf("values: %s", res.body)
	}
	if res := c.get("/api/next-number"); res.body != `{"number":43}`+"\n" {
		t.Fatalf("next number: %s", res.body)
	}
	if res := c.get("/api/me"); res.body != `{"name":"Ada","title":"Test Depot"}`+"\n" {
		t.Fatalf("me: %s", res.body)
	}

	if res := c.do("DELETE", "/api/items/"+itoa(it.ID)+"?version=1", "", ""); res.code != 204 || res.body != "" {
		t.Fatalf("delete: %d %s", res.code, res.body)
	}
	if res := c.get("/api/items/" + itoa(it.ID)); res.code != 404 || res.apiError(t).Code != "not_found" {
		t.Fatalf("get after delete: %d %s", res.code, res.body)
	}
}

func TestNoNextNumberAtTheTop(t *testing.T) {
	a := newApp(t)
	c := a.signedIn("Ada")
	c.create(`{"number":999999}`)
	if res := c.get("/api/next-number"); res.body != `{"number":null}`+"\n" {
		t.Fatalf("next number: %s", res.body)
	}
}

func TestBrowsePagesOverHTTP(t *testing.T) {
	a := newApp(t)
	c := a.signedIn("Ada")
	var ids []int64
	for _, body := range []string{`{"number":1}`, `{"number":2}`, `{"contents":"no number"}`} {
		ids = append(ids, c.create(body).ID)
	}
	var page struct {
		Items []entryJSON
		Next  *string
	}
	c.get("/api/items?limit=2").json(t, &page)
	if len(page.Items) != 2 || page.Next == nil || *page.Next != "2:"+itoa(ids[1]) {
		t.Fatalf("first page: %+v", page)
	}
	c.get("/api/items?limit=2&after="+*page.Next).json(t, &page)
	if len(page.Items) != 1 || page.Items[0].ID != ids[2] || page.Next != nil {
		t.Fatalf("second page: %+v", page)
	}
}

func TestErrorCodes(t *testing.T) {
	a := newApp(t)
	c := a.signedIn("Ada")
	it := c.create(`{"number":42}`)

	res := c.postJSON("/api/items", `{"number":42}`)
	if e := res.apiError(t); res.code != 409 || e != (apiError{Code: "number_taken", Message: fmt.Sprintf("number 42 is taken by item %d", it.ID), Field: "number", ID: it.ID}) {
		t.Fatalf("number taken: %d %s", res.code, res.body)
	}

	res = c.do("PATCH", "/api/items/"+itoa(it.ID), "application/json", `{"version":1,"contents":"new"}`)
	if res.code != 200 {
		t.Fatalf("update: %d %s", res.code, res.body)
	}
	res = c.do("PATCH", "/api/items/"+itoa(it.ID), "application/json", `{"version":1,"contents":"stale"}`)
	e := res.apiError(t)
	if res.code != 409 || e.Code != "version_conflict" || e.Item == nil || e.Item.Version != 2 || e.Item.Contents != "new" {
		t.Fatalf("conflict: %d %s", res.code, res.body)
	}
	res = c.do("DELETE", "/api/items/"+itoa(it.ID)+"?version=1", "", "")
	if e := res.apiError(t); res.code != 409 || e.Code != "version_conflict" || e.Item.Version != 2 {
		t.Fatalf("delete conflict: %d %s", res.code, res.body)
	}

	res = c.postJSON("/api/items", `{"number":-1}`)
	if e := res.apiError(t); res.code != 400 || e != (apiError{Code: "invalid", Message: "number must be from 0 to 999999", Field: "number", Reason: "must be from 0 to 999999"}) {
		t.Fatalf("invalid: %d %s", res.code, res.body)
	}

	for _, path := range []string{"/api/items/999", "/api/items/abc", "/api/items/007", "/api/items/0", "/api/nothing"} {
		res := c.get(path)
		if e := res.apiError(t); res.code != 404 || e != (apiError{Code: "not_found", Message: "not found"}) {
			t.Errorf("%s: %d %s", path, res.code, res.body)
		}
	}
	// An id that isn't a canonical number is not found on every route.
	for _, r := range []struct{ method, path, body string }{
		{"PATCH", "/api/items/abc", `{"version":1}`},
		{"DELETE", "/api/items/007?version=1", ""},
		{"POST", "/api/items/0/photos", ""},
		{"DELETE", "/api/photos/abc", ""},
	} {
		res := c.do(r.method, r.path, "application/json", r.body)
		if e := res.apiError(t); res.code != 404 || e != (apiError{Code: "not_found", Message: "not found"}) {
			t.Errorf("%s %s: %d %s", r.method, r.path, res.code, res.body)
		}
	}
	// A known path with another method reaches the catch-all.
	if res := c.do("PUT", "/api/items/"+itoa(it.ID), "application/json", `{}`); res.code != 404 {
		t.Errorf("PUT: %d %s", res.code, res.body)
	}
}

// TestPatchFieldRules sends each field missing, null and with a value.
func TestPatchFieldRules(t *testing.T) {
	a := newApp(t)
	c := a.signedIn("Ada")
	type fields struct {
		Number             *int
		Contents           string
		Category, Location *string
		Owners, Tags       []string
	}
	of := func(it itemJSON) fields {
		return fields{it.Number, it.Contents, it.Category, it.Location, it.Owners, it.Tags}
	}
	cases := []struct {
		members string          // the body's members besides "version"
		change  func(f *fields) // the expected change; nil when the patch is refused
		invalid string          // the field of a refused patch
	}{
		{"", func(f *fields) {}, ""},
		{`"number":null`, func(f *fields) { f.Number = nil }, ""},
		{`"number":6`, func(f *fields) { f.Number = ptr(6) }, ""},
		{`"contents":null`, nil, "contents"},
		{`"contents":"d"`, func(f *fields) { f.Contents = "d" }, ""},
		{`"category":null`, func(f *fields) { f.Category = nil }, ""},
		{`"category":"K2"`, func(f *fields) { f.Category = ptr("K2") }, ""},
		{`"location":null`, func(f *fields) { f.Location = nil }, ""},
		{`"location":"L2"`, func(f *fields) { f.Location = ptr("L2") }, ""},
		{`"owners":null`, nil, "owners"},
		{`"owners":["P","Q"]`, func(f *fields) { f.Owners = []string{"P", "Q"} }, ""},
		{`"owners":[]`, func(f *fields) { f.Owners = []string{} }, ""},
		{`"tags":null`, nil, "tags"},
		{`"tags":["U"]`, func(f *fields) { f.Tags = []string{"U"} }, ""},
	}
	for i, tc := range cases {
		// Each case changes a new item, with its own number.
		it := c.create(fmt.Sprintf(`{"number":%d,"contents":"c","category":"K","location":"L","owners":["O"],"tags":["T"]}`, 100+i))
		before := of(it)
		body := `{"version":1`
		if tc.members != "" {
			body += "," + tc.members
		}
		body += "}"
		res := c.do("PATCH", "/api/items/"+itoa(it.ID), "application/json", body)
		if tc.change == nil {
			var got itemJSON
			c.get("/api/items/"+itoa(it.ID)).json(t, &got)
			if e := res.apiError(t); res.code != 400 || e.Field != tc.invalid || got.Version != 1 || !reflect.DeepEqual(of(got), before) {
				t.Errorf("%s: %d %s, then %+v", body, res.code, res.body, got)
			}
			continue
		}
		want := before
		want.Number = ptr(*before.Number) // a copy, so the case can't change before
		tc.change(&want)
		var got itemJSON
		res.json(t, &got)
		if res.code != 200 || !reflect.DeepEqual(of(got), want) || got.Version != 2 {
			t.Errorf("%s: %d %+v version %d, want %+v", body, res.code, of(got), got.Version, want)
		}
	}
}

func TestStrictJSON(t *testing.T) {
	a := newApp(t)
	c := a.signedIn("Ada")
	it := c.create(`{"contents":"x"}`)
	cases := []struct {
		method, body string
		field        string
		reason       string
	}{
		{"POST", `{"contents":"x"} x`, "body", "must be one JSON object"},
		{"POST", `{"contents":"x"}{}`, "body", "must be one JSON object"},
		{"POST", `[]`, "body", "must be one JSON object"},
		{"POST", ``, "body", "must be one JSON object"},
		{"POST", `{"contents":5}`, "contents", "must be text"},
		{"POST", `{"category":5}`, "category", "must be text or null"},
		{"POST", `{"number":"5"}`, "number", "must be a whole number or null"},
		{"POST", `{"number":1.5}`, "number", "must be a whole number or null"},
		{"POST", `{"number":1e30}`, "number", "must be a whole number or null"},
		{"POST", `{"owners":"Ada"}`, "owners", "must be a list of text"},
		{"POST", `{"owners":[null]}`, "owners", "must be a list of text"},
		{"POST", `{"contents":"x","contents":"y"}`, "contents", "appears twice"},
		{"POST", `{"colour":"red"}`, "colour", "is not a field of an item"},
		{"POST", `{"CONTENTS":"x"}`, "CONTENTS", "is not a field of an item"},
		{"POST", `{"version":1,"contents":"x"}`, "version", "is not a field of a new item"},
		{"POST", `{"contents":"\ud800"}`, "body", `holds a lone UTF-16 surrogate escape (\ud800 to \udfff)`},
		{"POST", "{\"contents\":\"\xff\"}", "body", "is not valid UTF-8"},
		{"POST", "{\"contents\":\"a\x00b\"}", "body", "must be one JSON object"}, // a raw control character isn't JSON
		{"POST", `{"contents":"a\u0000b"}`, "contents", "contains a control character"},
		{"PATCH", `{"contents":"y"}`, "version", "is missing"},
		{"PATCH", `[]`, "body", "must be one JSON object"},
		{"PATCH", "{\"version\":1,\"contents\":\"\xff\"}", "body", "is not valid UTF-8"},
		{"PATCH", `{"version":null}`, "version", "must be a whole number from 1 to 2147483647"},
		{"PATCH", `{"version":0}`, "version", "must be a whole number from 1 to 2147483647"},
		{"PATCH", `{"version":2147483648}`, "version", "must be a whole number from 1 to 2147483647"},
		{"PATCH", `{"version":"1"}`, "version", "must be a whole number from 1 to 2147483647"},
	}
	for _, tc := range cases {
		path := "/api/items"
		if tc.method == "PATCH" {
			path += "/" + itoa(it.ID)
		}
		res := c.do(tc.method, path, "application/json", tc.body)
		if e := res.apiError(t); res.code != 400 || e.Code != "invalid" || e.Field != tc.field || e.Reason != tc.reason {
			t.Errorf("%s %s: %d %s", tc.method, tc.body, res.code, res.body)
		}
	}
	// Whitespace around values and null is fine.
	res := c.postJSON("/api/items", " {\n\"contents\" : \"y\" , \"number\" : null }\n")
	if res.code != 201 {
		t.Fatalf("spaced body: %d %s", res.code, res.body)
	}
	res = c.do("PATCH", "/api/items/"+itoa(it.ID), "application/json", `{"version":2147483647,"contents":"y"}`)
	if res.code != 409 || res.apiError(t).Code != "version_conflict" {
		t.Fatalf("the top version: %d %s", res.code, res.body)
	}
}

func TestQueryRules(t *testing.T) {
	a := newApp(t)
	c := a.signedIn("Ada")
	it := c.create(`{"number":1}`)
	del := "/api/items/" + itoa(it.ID) + "?version="
	cases := []struct {
		method, path  string
		field, reason string
	}{
		{"GET", "/api/items?owner=%FF", "owner", "is not valid UTF-8"},
		{"GET", "/api/items?colour=red", "colour", "is not a parameter of this request"},
		{"GET", "/api/items?owner=a&owner=b", "owner", "appears twice"},
		{"GET", "/api/items?q=%zz", "query", "is malformed"},
		{"GET", "/api/items?q=a;b", "query", "is malformed"},
		{"GET", "/api/items?%FF=1", "query", "has a parameter name that is not valid UTF-8"},
		{"GET", "/api/items?q=lamp%00", "q", "contains a control character"},
		{"GET", "/api/items?q=!!!", "q", "the search has no letters or digits"},
		{"GET", "/api/items?q=" + strings.Repeat("a", 201), "q", "the search is longer than 200 characters"},
		{"GET", "/api/items?owner=a%09b", "owner", `contains a tab, a line break or ";"`},
		{"GET", "/api/items?limit=0", "limit", "must be a whole number from 1 to 100"},
		{"GET", "/api/items?limit=101", "limit", "must be a whole number from 1 to 100"},
		{"GET", "/api/items?limit=05", "limit", "must be a whole number from 1 to 100"},
		{"GET", "/api/items?limit=x", "limit", "must be a whole number from 1 to 100"},
		{"GET", "/api/items?q=a&limit=5", "limit", "applies only to browsing"},
		{"GET", "/api/items?after=nonsense", "after", "is not a cursor from a previous page"},
		{"GET", "/api/me?x=1", "x", "is not a parameter of this request"},
		{"DELETE", del + "0", "version", "must be a whole number from 1 to 2147483647"},
		{"DELETE", del + "2147483648", "version", "must be a whole number from 1 to 2147483647"},
		{"DELETE", del + "01", "version", "must be a whole number from 1 to 2147483647"},
		{"DELETE", del + "x", "version", "must be a whole number from 1 to 2147483647"},
		{"DELETE", "/api/items/" + itoa(it.ID), "version", "must be a whole number from 1 to 2147483647"},
		{"DELETE", del + "1&x=1", "x", "is not a parameter of this request"},
	}
	for _, tc := range cases {
		res := c.do(tc.method, tc.path, "", "")
		if e := res.apiError(t); res.code != 400 || e.Code != "invalid" || e.Field != tc.field || e.Reason != tc.reason {
			t.Errorf("%s %s: %d %s", tc.method, tc.path, res.code, res.body)
		}
	}
	if res := c.do("DELETE", del+"2147483647", "", ""); res.code != 409 || res.apiError(t).Code != "version_conflict" {
		t.Errorf("the top version: %d %s", res.code, res.body)
	}
	// Pages and health checks read no parameters, so they take any query,
	// even one the API refuses.
	for _, path := range []string{"/items/42?from=qr&x=1", "/?a=1&a=2", "/healthz?probe=1", "/items/42?a=1;b=2", "/items/42?a=%", "/?owner=%FF", "/healthz?%zz"} {
		if res := c.get(path); res.code != 200 {
			t.Errorf("%s: %d %s", path, res.code, res.body)
		}
	}
}

func TestBodyLimits(t *testing.T) {
	a := newApp(t)
	c := a.signedIn("Ada")
	// Exactly at the limit: the body is read, and the item rules refuse it.
	pad := maxJSONBody - len(`{"contents":""}`)
	res := c.postJSON("/api/items", `{"contents":"`+strings.Repeat("a", pad)+`"}`)
	if e := res.apiError(t); res.code != 400 || e.Field != "contents" {
		t.Fatalf("body at the limit: %d %s", res.code, res.body)
	}
	over := `{"contents":"` + strings.Repeat("a", pad+1) + `"}`
	tooLarge := apiError{Code: "too_large", Message: "the request body is larger than 524288 bytes"}
	res = c.postJSON("/api/items", over)
	if res.code != 413 || res.apiError(t) != tooLarge {
		t.Fatalf("by Content-Length: %d %s", res.code, res.body)
	}
	// Without a Content-Length, the body is cut off while it is read.
	req := c.request("POST", "/api/items", "application/json", io.MultiReader(strings.NewReader(over)))
	if req.ContentLength != -1 {
		t.Fatalf("Content-Length %d", req.ContentLength)
	}
	if res := c.send(req); res.code != 413 || res.apiError(t) != tooLarge {
		t.Fatalf("chunked: %d %s", res.code, res.body)
	}
	res = c.do("POST", "/api/enrollments", "text/plain", "x")
	if e := res.apiError(t); res.code != 413 || e != (apiError{Code: "too_large", Message: "the request body is larger than 0 bytes"}) {
		t.Fatalf("a body on a route without one: %d %s", res.code, res.body)
	}
}

func TestCursor(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		c := items.Cursor{ID: rapid.Int64Min(1).Draw(t, "id")}
		if rapid.Bool().Draw(t, "numbered") {
			c.Number = ptr(rapid.IntRange(0, items.MaxNumber).Draw(t, "number"))
		}
		got, err := parseCursor(formatCursor(c))
		if err != nil || !reflect.DeepEqual(got, c) {
			t.Fatalf("%+v: %+v, %v", c, got, err)
		}
	})
	if s := formatCursor(items.Cursor{Number: ptr(7), ID: 12}); s != "7:12" {
		t.Errorf("format %q", s)
	}
	if s := formatCursor(items.Cursor{ID: 12}); s != ":12" {
		t.Errorf("format %q", s)
	}
	for _, s := range []string{"", ":", "1", "1:", ":0", ":-1", "01:5", "1:05", "+1:5", "-1:5", "1000000:5",
		":9223372036854775808", "1:2:3", " 1:2", "1:2 ", "1:+2"} {
		if _, err := parseCursor(s); err == nil {
			t.Errorf("parseCursor(%q) accepted", s)
		}
	}
}
