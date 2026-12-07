package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"unicode/utf8"

	"github.com/cderici/depot/internal/items"
)

// checkText applies the text rules to a raw request body before JSON
// decoding: valid UTF-8, and no escaped lone surrogate. Go's decoder would
// silently turn either into U+FFFD.
func checkText(b []byte) *items.InvalidError {
	if !utf8.Valid(b) {
		return &items.InvalidError{Field: "body", Reason: "is not valid UTF-8"}
	}
	if loneSurrogate(b) {
		return &items.InvalidError{Field: "body", Reason: `holds a lone UTF-16 surrogate escape (\ud800 to \udfff)`}
	}
	return nil
}

// loneSurrogate reports whether b holds an escape of a UTF-16 surrogate
// that is not part of a high-low pair. In valid JSON a backslash appears
// only in strings, where it starts an escape, so the scan doesn't track
// strings. On invalid JSON its answer doesn't matter: decoding fails.
func loneSurrogate(b []byte) bool {
	for i := 0; i < len(b); i++ {
		if b[i] != '\\' {
			continue
		}
		i++ // the escaped character; "\\" skips the second backslash
		u, ok := escapedUnit(b, i)
		if !ok {
			continue
		}
		i += 4
		switch {
		case u >= 0xd800 && u < 0xdc00:
			if lo, ok := escapedUnit(b, i+2); ok && b[i+1] == '\\' && lo >= 0xdc00 && lo < 0xe000 {
				i += 6
				continue
			}
			return true
		case u >= 0xdc00 && u < 0xe000:
			return true
		}
	}
	return false
}

// escapedUnit reads "uXXXX" at b[i:] and returns the code unit.
func escapedUnit(b []byte, i int) (uint16, bool) {
	if i < 1 || i+5 > len(b) || b[i] != 'u' {
		return 0, false
	}
	var u uint16
	for _, c := range b[i+1 : i+5] {
		switch {
		case c >= '0' && c <= '9':
			c -= '0'
		case c >= 'a' && c <= 'f':
			c -= 'a' - 10
		case c >= 'A' && c <= 'F':
			c -= 'A' - 10
		default:
			return 0, false
		}
		u = u<<4 | uint16(c)
	}
	return u, true
}

// member is one key and its raw value in a JSON object.
type member struct {
	key   string
	value json.RawMessage
}

var errMalformed = &items.InvalidError{Field: "body", Reason: "must be one JSON object"}

// readObject reads b as exactly one JSON object and returns its members
// in order. A repeated key is refused, where Go's decoder would keep the
// last value.
func readObject(b []byte) ([]member, *items.InvalidError) {
	dec := json.NewDecoder(bytes.NewReader(b))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, errMalformed
	}
	var out []member
	seen := map[string]bool{}
	for dec.More() {
		tok, err := dec.Token()
		key, ok := tok.(string)
		if err != nil || !ok {
			return nil, errMalformed
		}
		if seen[key] {
			return nil, &items.InvalidError{Field: key, Reason: "appears twice"}
		}
		seen[key] = true
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, errMalformed
		}
		out = append(out, member{key, raw})
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') {
		return nil, errMalformed
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errMalformed
	}
	return out, nil
}
