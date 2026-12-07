package items

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/cderici/depot/internal/fold"
	"pgregory.net/rapid"
)

func num(n int) *int { return &n }

func TestNormalize(t *testing.T) {
	in := Fields{
		Number:   num(42),
		Contents: "Lantern\r\nsanta hat  \n\n",
		Category: "  Seasonal ",
		Location: "Garage   shelf",
		Owners:   []string{"Işık", " home ", "ışık", "", "Home"},
		Tags:     []string{"xmas", "Çocuk", "lights", "XMAS"},
	}
	want := Fields{
		Number:   num(42),
		Contents: "Lantern\nsanta hat",
		Category: "Seasonal",
		Location: "Garage shelf",
		Owners:   []string{"home", "Işık"},
		Tags:     []string{"lights", "xmas", "Çocuk"},
	}
	v, err := Normalize(in)
	if err != nil {
		t.Fatal(err)
	}
	if got := v.Fields(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Normalize = %+v\nwant %+v", got, want)
	}
	// The input slices are not changed.
	if in.Owners[0] != "Işık" || in.Tags[1] != "Çocuk" {
		t.Fatalf("input changed: %+v", in)
	}
}

func TestNormalizeEmpty(t *testing.T) {
	v, err := Normalize(Fields{Number: num(0)})
	if err != nil {
		t.Fatal(err)
	}
	want := Fields{Number: num(0), Owners: []string{}, Tags: []string{}}
	if got := v.Fields(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Normalize = %+v, want %+v", got, want)
	}
}

func TestNormalizeErrors(t *testing.T) {
	many := make([]string, 21)
	for i := range many {
		many[i] = fmt.Sprintf("t%d", i)
	}
	cases := []struct {
		name  string
		f     Fields
		field string
		why   string
	}{
		{"negative number", Fields{Number: num(-1)}, "number", "must be from 0 to 999999"},
		{"large number", Fields{Number: num(1000000)}, "number", "must be from 0 to 999999"},
		{"no number, no contents", Fields{Contents: " \n "}, "contents", "is required for an item without a number"},
		{"long contents", Fields{Contents: strings.Repeat("ğ", MaxContents+1)}, "contents", "is longer than 20000 characters"},
		{"control in contents", Fields{Contents: "a\x00"}, "contents", "contains a control character"},
		{"bad UTF-8", Fields{Number: num(1), Contents: "\xff"}, "contents", "is not valid UTF-8"},
		{"category", Fields{Number: num(1), Category: "a;b"}, "category", `contains a tab, a line break or ";"`},
		{"location", Fields{Number: num(1), Location: strings.Repeat("x", 61)}, "location", "is longer than 60 characters"},
		{"owner", Fields{Number: num(1), Owners: []string{"ok", "bad\nname"}}, "owners", `value 2 contains a tab, a line break or ";"`},
		{"too many tags", Fields{Number: num(1), Tags: many}, "tags", "has more than 20 values"},
	}
	for _, c := range cases {
		_, err := Normalize(c.f)
		var inv *InvalidError
		if !errors.As(err, &inv) || inv.Field != c.field || inv.Reason != c.why {
			t.Errorf("%s: err = %v, want %s %s", c.name, err, c.field, c.why)
		}
	}
}

func TestNormalizeLimits(t *testing.T) {
	var twenty []string
	for i := range 20 {
		twenty = append(twenty, fmt.Sprintf("t%02d", i))
	}
	in := append(slices.Clone(twenty), "T05", "") // a duplicate by key and an empty value
	contents := strings.Repeat("ğ", MaxContents)
	v, err := Normalize(Fields{Number: num(MaxNumber), Contents: contents, Tags: in})
	if err != nil {
		t.Fatal(err)
	}
	want := Fields{Number: num(999999), Contents: contents, Owners: []string{}, Tags: twenty}
	if got := v.Fields(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Normalize = %+v", got)
	}
}

func TestValidFields(t *testing.T) {
	v, err := Normalize(Fields{Number: num(1), Owners: []string{"a"}})
	if err != nil {
		t.Fatal(err)
	}
	f := v.Fields()
	*f.Number, f.Owners[0] = 2, "changed"
	if g := v.Fields(); *g.Number != 1 || g.Owners[0] != "a" {
		t.Fatalf("Fields shares memory with the Valid: %+v", g)
	}
	defer func() {
		if recover() == nil {
			t.Fatal("the zero Valid gave fields")
		}
	}()
	Valid{}.Fields()
}

func TestNextNumber(t *testing.T) {
	cases := []struct {
		largest *int
		n       int
		ok      bool
	}{
		{nil, 0, true},
		{num(0), 1, true},
		{num(41), 42, true},
		{num(MaxNumber - 1), MaxNumber, true},
		{num(MaxNumber), 0, false},
	}
	for _, c := range cases {
		if n, ok := NextNumber(c.largest); n != c.n || ok != c.ok {
			t.Errorf("NextNumber(%v) = %d, %v; want %d, %v", c.largest, n, ok, c.n, c.ok)
		}
	}
}

// fieldsGen draws valid text from a small alphabet, so duplicates by key,
// whitespace and Turkish letters are common. Invalid text is the subject
// of TestNormalizeErrors.
func fieldsGen() *rapid.Generator[Fields] {
	word := rapid.StringOfN(rapid.SampledFrom([]rune("aAıIiİçÇ ")), 0, 4, -1)
	return rapid.Custom(func(t *rapid.T) Fields {
		f := Fields{
			Contents: rapid.StringOfN(rapid.SampledFrom([]rune("ab \n")), 0, 10, -1).Draw(t, "contents"),
			Category: word.Draw(t, "category"),
			Location: word.Draw(t, "location"),
			Owners:   rapid.SliceOfN(word, 0, 25).Draw(t, "owners"),
			Tags:     rapid.SliceOfN(word, 0, 25).Draw(t, "tags"),
		}
		if rapid.Bool().Draw(t, "numbered") {
			f.Number = num(rapid.IntRange(-2, MaxNumber+2).Draw(t, "number"))
		}
		return f
	})
}

// firstByKey maps the key of each non-empty normalized value of in to
// the first value with that key.
func firstByKey(t *rapid.T, in []string) map[string]string {
	m := map[string]string{}
	for _, raw := range in {
		v, err := fold.Value(raw)
		if err != nil {
			t.Fatalf("generated an invalid value %q: %v", raw, err)
		}
		if _, seen := m[fold.Key(v)]; v != "" && !seen {
			m[fold.Key(v)] = v
		}
	}
	return m
}

func TestNormalizeProperties(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		f := fieldsGen().Draw(t, "f")
		owners, tags := firstByKey(t, f.Owners), firstByKey(t, f.Tags)
		v, err := Normalize(f)
		if err != nil {
			var inv *InvalidError
			if !errors.As(err, &inv) {
				t.Fatalf("error %v", err)
			}
			ok := inv.Field == "number" && (*f.Number < 0 || *f.Number > MaxNumber) ||
				inv.Field == "contents" && f.Number == nil && strings.TrimSpace(f.Contents) == "" ||
				inv.Field == "owners" && len(owners) > MaxListLen ||
				inv.Field == "tags" && len(tags) > MaxListLen
			if !ok {
				t.Fatalf("Normalize(%+v) = %v", f, err)
			}
			return
		}
		n := v.Fields()
		again, err := Normalize(n)
		if err != nil || !reflect.DeepEqual(again.Fields(), n) {
			t.Fatalf("not idempotent: %+v -> %+v -> %v", f, n, err)
		}
		for _, c := range []struct {
			out   []string
			first map[string]string
		}{{n.Owners, owners}, {n.Tags, tags}} {
			if len(c.first) > MaxListLen || len(c.out) != len(c.first) {
				t.Fatalf("%q from %v: values lost or added", c.out, c.first)
			}
			for i, val := range c.out {
				if c.first[fold.Key(val)] != val {
					t.Fatalf("%q is not the first spelling of its key in %v", val, c.first)
				}
				if i > 0 && fold.Key(c.out[i-1]) >= fold.Key(val) {
					t.Fatalf("not sorted and unique by key: %q", c.out)
				}
			}
		}
	})
}

func TestPatchApply(t *testing.T) {
	cur := Fields{Number: num(7), Contents: "old", Category: "Books", Location: "Attic", Owners: []string{"a"}, Tags: []string{"t"}}
	cases := []struct {
		name string
		p    Patch
		want Fields
	}{
		{"nothing", Patch{}, cur},
		{"number set", Patch{Number: Set(num(8))}, Fields{Number: num(8), Contents: "old", Category: "Books", Location: "Attic", Owners: []string{"a"}, Tags: []string{"t"}}},
		{"number cleared", Patch{Number: Set[*int](nil)}, Fields{Contents: "old", Category: "Books", Location: "Attic", Owners: []string{"a"}, Tags: []string{"t"}}},
		{"contents", Patch{Contents: Set("new")}, Fields{Number: num(7), Contents: "new", Category: "Books", Location: "Attic", Owners: []string{"a"}, Tags: []string{"t"}}},
		{"category cleared", Patch{Category: Set("")}, Fields{Number: num(7), Contents: "old", Location: "Attic", Owners: []string{"a"}, Tags: []string{"t"}}},
		{"location set", Patch{Location: Set("Garage")}, Fields{Number: num(7), Contents: "old", Category: "Books", Location: "Garage", Owners: []string{"a"}, Tags: []string{"t"}}},
		{"owners", Patch{Owners: Set([]string{"b", "c"})}, Fields{Number: num(7), Contents: "old", Category: "Books", Location: "Attic", Owners: []string{"b", "c"}, Tags: []string{"t"}}},
		{"tags emptied", Patch{Tags: Set([]string{})}, Fields{Number: num(7), Contents: "old", Category: "Books", Location: "Attic", Owners: []string{"a"}, Tags: []string{}}},
	}
	for _, c := range cases {
		if got := c.p.Apply(cur); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: Apply = %+v, want %+v", c.name, got, c.want)
		}
	}
	if *cur.Number != 7 || cur.Owners[0] != "a" {
		t.Fatalf("Apply changed its input: %+v", cur)
	}
}
