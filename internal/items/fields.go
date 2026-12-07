// Package items holds Depot's rules for items: the fields people edit and
// how they are checked, how a search query is read, and the excerpts that
// list entries carry.
package items

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/cderici/depot/internal/fold"
)

const (
	MaxNumber   = 999999 // box numbers run from 0 to MaxNumber
	MaxContents = 20000  // characters (code points) of contents
	MaxListLen  = 20     // owners or tags per item
)

// Fields are the values of an item that people edit.
type Fields struct {
	Number   *int // nil for an item without a number
	Contents string
	Category string // "" means none
	Location string // "" means none
	Owners   []string
	Tags     []string
}

// InvalidError reports a field that breaks a rule. Field is the field's
// name in the API.
type InvalidError struct {
	Field  string
	Reason string
}

func (e *InvalidError) Error() string { return e.Field + " " + e.Reason }

func invalid(field, format string, args ...any) error {
	return &InvalidError{Field: field, Reason: fmt.Sprintf(format, args...)}
}

// Valid holds fields that passed Normalize. Only Normalize makes one, so
// code that takes a Valid gets checked fields. The zero Valid holds no
// fields, and its Fields method panics.
type Valid struct {
	f *Fields
}

// Fields returns a copy of the checked fields.
func (v Valid) Fields() Fields {
	if v.f == nil {
		panic("items: Valid not made by Normalize")
	}
	f := *v.f
	if f.Number != nil {
		n := *f.Number
		f.Number = &n
	}
	f.Owners = slices.Clone(f.Owners)
	f.Tags = slices.Clone(f.Tags)
	return f
}

// Normalize checks f against the value rules and returns its stored form:
// contents and list values pass the text input rules, list values are in
// normal form, and owners and tags are unique by key (the first spelling
// wins), without empty values, and sorted by key. The slices of f are not
// changed; the result's lists are never nil.
func Normalize(f Fields) (Valid, error) {
	var out Fields
	if f.Number != nil {
		if *f.Number < 0 || *f.Number > MaxNumber {
			return Valid{}, invalid("number", "must be from 0 to %d", MaxNumber)
		}
		n := *f.Number
		out.Number = &n
	}

	contents, err := fold.Input(f.Contents)
	if err != nil {
		return Valid{}, invalid("contents", "%v", err)
	}
	out.Contents = strings.TrimRightFunc(contents, unicode.IsSpace)
	if utf8.RuneCountInString(out.Contents) > MaxContents {
		return Valid{}, invalid("contents", "is longer than %d characters", MaxContents)
	}
	if out.Number == nil && out.Contents == "" {
		return Valid{}, invalid("contents", "is required for an item without a number")
	}

	if out.Category, err = fold.Value(f.Category); err != nil {
		return Valid{}, invalid("category", "%v", err)
	}
	if out.Location, err = fold.Value(f.Location); err != nil {
		return Valid{}, invalid("location", "%v", err)
	}
	if out.Owners, err = normalizeList("owners", f.Owners); err != nil {
		return Valid{}, err
	}
	if out.Tags, err = normalizeList("tags", f.Tags); err != nil {
		return Valid{}, err
	}
	return Valid{f: &out}, nil
}

// NextNumber suggests a number for a new box, given the largest number
// in use (nil when no item has a number): one more, or 0. ok is false
// when the largest number is MaxNumber, so no number can follow it.
func NextNumber(largest *int) (n int, ok bool) {
	switch {
	case largest == nil:
		return 0, true
	case *largest >= MaxNumber:
		return 0, false
	}
	return *largest + 1, true
}

func normalizeList(field string, values []string) ([]string, error) {
	type entry struct{ key, value string }
	var entries []entry
	seen := map[string]bool{}
	for i, v := range values {
		v, err := fold.Value(v)
		if err != nil {
			return nil, invalid(field, "value %d %v", i+1, err)
		}
		k := fold.Key(v)
		if v == "" || seen[k] {
			continue
		}
		if len(entries) == MaxListLen {
			return nil, invalid(field, "has more than %d values", MaxListLen)
		}
		seen[k] = true
		entries = append(entries, entry{k, v})
	}
	slices.SortFunc(entries, func(a, b entry) int { return strings.Compare(a.key, b.key) })
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.value
	}
	return out, nil
}

// Change is one field of a Patch. A Change that is not set leaves the
// field as it is.
type Change[T any] struct {
	IsSet bool
	Value T
}

// Set returns a Change that sets a field to v.
func Set[T any](v T) Change[T] { return Change[T]{IsSet: true, Value: v} }

// Patch changes some fields of an item. Setting Number to nil, or
// Category or Location to "", clears the field; Owners and Tags take the
// full new list.
type Patch struct {
	Number   Change[*int]
	Contents Change[string]
	Category Change[string]
	Location Change[string]
	Owners   Change[[]string]
	Tags     Change[[]string]
}

// Apply returns f with the set fields of p replaced. The result is
// unchecked; Normalize checks it.
func (p Patch) Apply(f Fields) Fields {
	if p.Number.IsSet {
		f.Number = p.Number.Value
	}
	if p.Contents.IsSet {
		f.Contents = p.Contents.Value
	}
	if p.Category.IsSet {
		f.Category = p.Category.Value
	}
	if p.Location.IsSet {
		f.Location = p.Location.Value
	}
	if p.Owners.IsSet {
		f.Owners = p.Owners.Value
	}
	if p.Tags.IsSet {
		f.Tags = p.Tags.Value
	}
	return f
}
