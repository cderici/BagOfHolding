package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/cderici/depot/internal/items"
)

type photoJSON struct {
	ID     int64 `json:"id"`
	Width  int   `json:"width"`
	Height int   `json:"height"`
}

// itemJSON is one item with its full contents. An empty category or
// location, and the author of an imported item, are null.
type itemJSON struct {
	ID        int64       `json:"id"`
	Number    *int        `json:"number"`
	Contents  string      `json:"contents"`
	Category  *string     `json:"category"`
	Owners    []string    `json:"owners"`
	Tags      []string    `json:"tags"`
	Location  *string     `json:"location"`
	Version   int         `json:"version"`
	CreatedAt time.Time   `json:"created_at"`
	CreatedBy *string     `json:"created_by"`
	UpdatedAt time.Time   `json:"updated_at"`
	UpdatedBy *string     `json:"updated_by"`
	Photos    []photoJSON `json:"photos"`
}

// entryJSON is one item of a list.
type entryJSON struct {
	ID         int64     `json:"id"`
	Number     *int      `json:"number"`
	Excerpt    string    `json:"excerpt"`
	Category   *string   `json:"category"`
	Owners     []string  `json:"owners"`
	Tags       []string  `json:"tags"`
	Location   *string   `json:"location"`
	CoverPhoto *int64    `json:"cover_photo"`
	PhotoCount int       `json:"photo_count"`
	UpdatedAt  time.Time `json:"updated_at"`
	UpdatedBy  *string   `json:"updated_by"`
}

// orNull returns nil for "" and &s otherwise.
func orNull(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// list returns xs, or an empty list for nil, so JSON shows [] and not null.
func list[T any](xs []T) []T {
	if xs == nil {
		return []T{}
	}
	return xs
}

func toItemJSON(it items.Item) itemJSON {
	ps := make([]photoJSON, len(it.Photos))
	for i, p := range it.Photos {
		ps[i] = photoJSON{p.ID, p.Width, p.Height}
	}
	return itemJSON{
		ID: it.ID, Number: it.Number, Contents: it.Contents,
		Category: orNull(it.Category), Owners: list(it.Owners), Tags: list(it.Tags), Location: orNull(it.Location),
		Version:   it.Version,
		CreatedAt: it.CreatedAt.UTC(), CreatedBy: orNull(it.CreatedBy),
		UpdatedAt: it.UpdatedAt.UTC(), UpdatedBy: orNull(it.UpdatedBy),
		Photos: ps,
	}
}

func toEntryJSON(e items.Entry) entryJSON {
	return entryJSON{
		ID: e.ID, Number: e.Number, Excerpt: e.Excerpt,
		Category: orNull(e.Category), Owners: list(e.Owners), Tags: list(e.Tags), Location: orNull(e.Location),
		CoverPhoto: e.CoverPhoto, PhotoCount: e.PhotoCount,
		UpdatedAt: e.UpdatedAt.UTC(), UpdatedBy: orNull(e.UpdatedBy),
	}
}

// formatCursor writes a browsing cursor as "<number>:<id>", or ":<id>"
// for an item without a number.
func formatCursor(c items.Cursor) string {
	n := ""
	if c.Number != nil {
		n = strconv.Itoa(*c.Number)
	}
	return n + ":" + strconv.FormatInt(c.ID, 10)
}

// parseCursor reads a cursor that formatCursor wrote; any other text,
// including another way to write the same numbers, is refused.
func parseCursor(s string) (items.Cursor, *items.InvalidError) {
	bad := &items.InvalidError{Field: "after", Reason: "is not a cursor from a previous page"}
	n, id, ok := strings.Cut(s, ":")
	if !ok {
		return items.Cursor{}, bad
	}
	var c items.Cursor
	if n != "" {
		v, err := strconv.Atoi(n)
		if err != nil || v < 0 || v > items.MaxNumber {
			return items.Cursor{}, bad
		}
		c.Number = &v
	}
	var err error
	if c.ID, err = strconv.ParseInt(id, 10, 64); err != nil || c.ID < 1 || formatCursor(c) != s {
		return items.Cursor{}, bad
	}
	return c, nil
}

// parseID reads a canonical decimal id of at least 1.
func parseID(s string) (int64, bool) {
	id, err := strconv.ParseInt(s, 10, 64)
	return id, err == nil && id >= 1 && strconv.FormatInt(id, 10) == s
}

// readBody reads the whole body, which limitBody bounds, and applies the
// text rules to it.
func (s *srv) readBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	b, err := io.ReadAll(r.Body)
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		s.tooLarge(w, jsonBody, tooBig.Limit)
		return nil, false
	}
	if err != nil {
		writeInvalid(w, &items.InvalidError{Field: "body", Reason: "could not be read"})
		return nil, false
	}
	if err := checkText(b); err != nil {
		writeInvalid(w, err)
		return nil, false
	}
	return b, true
}

// readObjectBody reads a body that must be one JSON object.
func (s *srv) readObjectBody(w http.ResponseWriter, r *http.Request) ([]member, bool) {
	b, ok := s.readBody(w, r)
	if !ok {
		return nil, false
	}
	ms, err := readObject(b)
	if err != nil {
		writeInvalid(w, err)
		return nil, false
	}
	return ms, true
}

const maxVersion = math.MaxInt32 // versions are Postgres integers

func isNull(v json.RawMessage) bool { return bytes.Equal(v, []byte("null")) }

// text decodes a JSON string; null and other types are refused.
func text(m member) (string, *items.InvalidError) {
	var p *string
	if err := json.Unmarshal(m.value, &p); err != nil || p == nil {
		return "", &items.InvalidError{Field: m.key, Reason: "must be text"}
	}
	return *p, nil
}

// textList decodes a list of JSON strings; null, a null element and other
// types are refused.
func textList(m member) ([]string, *items.InvalidError) {
	bad := &items.InvalidError{Field: m.key, Reason: "must be a list of text"}
	var ps []*string
	if err := json.Unmarshal(m.value, &ps); err != nil || ps == nil {
		return nil, bad
	}
	out := make([]string, len(ps))
	for i, p := range ps {
		if p == nil {
			return nil, bad
		}
		out[i] = *p
	}
	return out, nil
}

// decodeItem reads the members of an item body into a Patch. With
// withVersion, the body must also hold "version".
func decodeItem(ms []member, withVersion bool) (p items.Patch, version int, err *items.InvalidError) {
	hasVersion := false
	for _, m := range ms {
		switch m.key {
		case "number":
			if isNull(m.value) {
				p.Number = items.Set[*int](nil)
				continue
			}
			var n int
			if json.Unmarshal(m.value, &n) != nil {
				return p, 0, &items.InvalidError{Field: m.key, Reason: "must be a whole number or null"}
			}
			p.Number = items.Set(&n)
		case "contents":
			v, err := text(m)
			if err != nil {
				return p, 0, err
			}
			p.Contents = items.Set(v)
		case "category", "location":
			v := ""
			if !isNull(m.value) {
				if v, err = text(m); err != nil {
					return p, 0, &items.InvalidError{Field: m.key, Reason: "must be text or null"}
				}
			}
			if m.key == "category" {
				p.Category = items.Set(v)
			} else {
				p.Location = items.Set(v)
			}
		case "owners", "tags":
			v, err := textList(m)
			if err != nil {
				return p, 0, err
			}
			if m.key == "owners" {
				p.Owners = items.Set(v)
			} else {
				p.Tags = items.Set(v)
			}
		case "version":
			if !withVersion {
				return p, 0, &items.InvalidError{Field: m.key, Reason: "is not a field of a new item"}
			}
			if isNull(m.value) || json.Unmarshal(m.value, &version) != nil || version < 1 || version > maxVersion {
				return p, 0, badVersion
			}
			hasVersion = true
		default:
			return p, 0, &items.InvalidError{Field: m.key, Reason: "is not a field of an item"}
		}
	}
	if withVersion && !hasVersion {
		return p, 0, &items.InvalidError{Field: "version", Reason: "is missing"}
	}
	return p, version, nil
}

var badVersion = &items.InvalidError{Field: "version", Reason: fmt.Sprintf("must be a whole number from 1 to %d", maxVersion)}

func (s *srv) listItems(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	req := items.ListRequest{
		Query:  q.Get("q"),
		Filter: items.Filter{Owner: q.Get("owner"), Category: q.Get("category"), Tag: q.Get("tag"), Location: q.Get("location")},
	}
	if q.Has("after") {
		c, err := parseCursor(q.Get("after"))
		if err != nil {
			writeInvalid(w, err)
			return
		}
		req.After = &c
	}
	if q.Has("limit") {
		// 0 means "the default" to items.List, so it is refused here.
		n, err := strconv.Atoi(q.Get("limit"))
		if err != nil || n < 1 || n > items.MaxPageSize || strconv.Itoa(n) != q.Get("limit") {
			writeInvalid(w, &items.InvalidError{Field: "limit", Reason: fmt.Sprintf("must be a whole number from 1 to %d", items.MaxPageSize)})
			return
		}
		req.Limit = n
	}
	page, err := s.Items.List(r.Context(), req)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := struct {
		Items []entryJSON `json:"items"`
		Next  *string     `json:"next"`
		More  bool        `json:"more"`
	}{Items: make([]entryJSON, len(page.Entries)), More: page.More}
	for i, e := range page.Entries {
		out.Items[i] = toEntryJSON(e)
	}
	if page.Next != nil {
		c := formatCursor(*page.Next)
		out.Next = &c
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *srv) createItem(w http.ResponseWriter, r *http.Request) {
	ms, ok := s.readObjectBody(w, r)
	if !ok {
		return
	}
	p, _, bad := decodeItem(ms, false)
	if bad != nil {
		writeInvalid(w, bad)
		return
	}
	it, err := s.Items.Create(r.Context(), sessionFrom(r.Context()).UserID, p.Apply(items.Fields{}))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, toItemJSON(it))
}

func (s *srv) getItem(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		s.notFound(w, r)
		return
	}
	it, err := s.Items.Get(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toItemJSON(it))
}

func (s *srv) updateItem(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		s.notFound(w, r)
		return
	}
	ms, ok := s.readObjectBody(w, r)
	if !ok {
		return
	}
	p, version, bad := decodeItem(ms, true)
	if bad != nil {
		writeInvalid(w, bad)
		return
	}
	it, err := s.Items.Update(r.Context(), sessionFrom(r.Context()).UserID, id, version, p)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toItemJSON(it))
}

func (s *srv) deleteItem(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		s.notFound(w, r)
		return
	}
	text := r.URL.Query().Get("version")
	version, err := strconv.Atoi(text)
	if err != nil || version < 1 || version > maxVersion || strconv.Itoa(version) != text {
		writeInvalid(w, badVersion)
		return
	}
	if err := s.Items.Delete(r.Context(), sessionFrom(r.Context()).UserID, id, version); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *srv) values(w http.ResponseWriter, r *http.Request) {
	v, err := s.Items.Values(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	type valueJSON struct {
		Value string `json:"value"`
		Count int    `json:"count"`
	}
	conv := func(vs []items.ValueCount) []valueJSON {
		out := make([]valueJSON, len(vs))
		for i, x := range vs {
			out[i] = valueJSON{x.Value, x.Count}
		}
		return out
	}
	writeJSON(w, http.StatusOK, map[string][]valueJSON{
		"owners": conv(v.Owners), "categories": conv(v.Categories), "tags": conv(v.Tags), "locations": conv(v.Locations),
	})
}

func (s *srv) nextNumber(w http.ResponseWriter, r *http.Request) {
	n, ok, err := s.Items.NextNumber(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := struct {
		Number *int `json:"number"`
	}{}
	if ok {
		out.Number = &n
	}
	writeJSON(w, http.StatusOK, out)
}
