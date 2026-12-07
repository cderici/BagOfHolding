package items

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"pgregory.net/rapid"
)

func TestParseQuery(t *testing.T) {
	cases := []struct {
		in   string
		want Query
	}{
		{"", Query{}},
		{"  \t ", Query{}},
		{"42", Query{Number: num(42), Words: []string{"42"}}},
		{"Box 42", Query{Number: num(42), Words: []string{"42"}}},
		{"BOX42", Query{Number: num(42), Words: []string{"42"}}},
		{"box 42", Query{Number: num(42), Words: []string{"42"}}},
		{"#42", Query{Number: num(42), Words: []string{"42"}}},
		{"# 42", Query{Number: num(42), Words: []string{"42"}}},
		{" 007 ", Query{Number: num(7), Words: []string{"007"}}},
		{"0", Query{Number: num(0), Words: []string{"0"}}},
		{"999999", Query{Number: num(999999), Words: []string{"999999"}}},
		// Not a box number: plain words.
		{"1000000", Query{Words: []string{"1000000"}}},
		{"box 1000000", Query{Words: []string{"box", "1000000"}}},
		{"99999999999999999999999", Query{Words: []string{"99999999999999999999999"}}},
		{"42 santa", Query{Words: []string{"42", "santa"}}},
		{"boxes 42", Query{Words: []string{"boxes", "42"}}},
		{"-42", Query{Words: []string{"42"}}},
		{"Çocuk Kıyafet", Query{Words: []string{"cocuk", "kiyafet"}}},
		{"santa SANTA hat", Query{Words: []string{"santa", "hat"}}},
		{"a b c d e f g h", Query{Words: []string{"a", "b", "c", "d", "e", "f", "g", "h"}}},
		{"a a b c d e f g h", Query{Words: []string{"a", "b", "c", "d", "e", "f", "g", "h"}}},
		// MaxQueryLen characters after collapsing whitespace.
		{strings.Repeat("ç", 200), Query{Words: []string{strings.Repeat("c", 200)}}},
		{"  " + strings.Repeat("a", 99) + "   " + strings.Repeat("b", 100) + "\n", Query{Words: []string{strings.Repeat("a", 99), strings.Repeat("b", 100)}}},
		{strings.Repeat("0", 197) + "042", Query{Number: num(42), Words: []string{strings.Repeat("0", 197) + "042"}}},
	}
	for _, c := range cases {
		got, err := ParseQuery(c.in)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("ParseQuery(%q) = %+v, %v; want %+v", c.in, got, err, c.want)
		}
	}
	if q, _ := ParseQuery(""); !q.Browse() {
		t.Error("empty query is not browsing")
	}
	if q, _ := ParseQuery("42"); q.Browse() {
		t.Error("42 is browsing")
	}
}

func TestParseQueryErrors(t *testing.T) {
	cases := []struct {
		in   string
		want error
	}{
		{"!!!", ErrNoWords},
		{"Οδός", ErrNoWords},
		{"a b c d e f g h i", ErrTooManyWords},
		{strings.Repeat("ç", 201), ErrQueryTooLong},
		{strings.Repeat("a", 100) + " " + strings.Repeat("b", 100), ErrQueryTooLong},
		{strings.Repeat("0", 198) + "042", ErrQueryTooLong},
		{strings.Repeat("!", 201), ErrQueryTooLong},
	}
	for _, c := range cases {
		if _, err := ParseQuery(c.in); !errors.Is(err, c.want) {
			t.Errorf("ParseQuery(%q) error = %v, want %v", c.in, err, c.want)
		}
	}
	if ErrQueryTooLong.Error() != "the search is longer than 200 characters" {
		t.Errorf("message %q", ErrQueryTooLong)
	}
}

func TestExcerpt(t *testing.T) {
	long := strings.Repeat("word ", 100) // 500 characters
	cases := []struct {
		name     string
		contents string
		words    []string
		want     string
	}{
		{"empty", "", nil, ""},
		{"short", "lantern\nsanta  hat", nil, "lantern santa hat"},
		{"match near start", "lantern santa hat", []string{"hat"}, "lantern santa hat"},
		{"match later", "one two three four five six santa hat", []string{"santa"}, "…four five six santa hat"},
		{"folded match", "a b c d e f Çocuk kıyafetleri", []string{"cocuk"}, "…d e f Çocuk kıyafetleri"},
		{"prefix match", "a b c d e kazaklar", []string{"kazak"}, "…c d e kazaklar"},
		{"match inside punctuation", "a b c d e (red-lights)", []string{"lights"}, "…c d e (red-lights)"},
		{"no match", "a b c d e f", []string{"zzz"}, "a b c d e f"},
		{"cut at the end", long, nil, strings.Repeat("word ", 59) + "word…"},
		{"cut at both ends", "a b c d e " + long, []string{"word"}, "…c d e" + strings.Repeat(" word", 58) + "…"},
		{"match in the first words", "x " + long, []string{"word"}, "x " + strings.Repeat("word ", 58) + "word…"},
		{"one huge word", strings.Repeat("ş", 400), nil, strings.Repeat("ş", 299) + "…"},
		{"exactly the limit", strings.Repeat("ş", 300), nil, strings.Repeat("ş", 300)},
		{"leading words make room for the match", "x y " + strings.Repeat(strings.Repeat("A", 150)+" ", 3) + "santa hat", []string{"santa"},
			"…" + strings.Repeat("A", 150) + " santa hat"},
		{"a huge matching word is cut", "a b c d " + strings.Repeat("ş", 400), []string{"s"}, "…" + strings.Repeat("ş", 298) + "…"},
		{"a huge first matching word", strings.Repeat("ş", 400) + " end", []string{"s"}, strings.Repeat("ş", 299) + "…"},
		{"only whitespace", " \n\t ", []string{"a"}, ""},
	}
	for _, c := range cases {
		if got := Excerpt(c.contents, c.words); got != c.want {
			t.Errorf("%s: Excerpt = %q, want %q", c.name, got, c.want)
		}
	}
}

// TestExcerptProperties checks excerpts of contents made of tokens with
// lengths from 1 to 120, so many contents are longer than ExcerptLen.
func TestExcerptProperties(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		toks := make([]string, rapid.IntRange(0, 30).Draw(t, "n"))
		for i := range toks {
			l := rapid.IntRange(1, 120).Draw(t, "len")
			toks[i] = rapid.StringOfN(rapid.SampledFrom([]rune("abçd")), l, l, -1).Draw(t, "tok")
		}
		seps := rapid.SliceOfN(rapid.SampledFrom([]string{" ", "\n", "  \t"}), len(toks), len(toks)).Draw(t, "seps")
		var b strings.Builder
		for i, tok := range toks {
			b.WriteString(tok + seps[i])
		}
		words := rapid.SliceOfN(rapid.StringOfN(rapid.SampledFrom([]rune("abc")), 1, 3, -1), 0, 2).Draw(t, "words")
		e := Excerpt(b.String(), words)
		flat := strings.Join(toks, " ")

		if n := utf8.RuneCountInString(e); n > ExcerptLen {
			t.Fatalf("excerpt has %d characters", n)
		}
		lead, trail := strings.HasPrefix(e, "…"), strings.HasSuffix(e, "…")
		core := strings.TrimSuffix(strings.TrimPrefix(e, "…"), "…")
		if !lead && !trail && core != flat {
			t.Fatalf("excerpt %q without ellipses is not the whole %q", e, flat)
		}
		// The core is whole tokens of flat, except a single token cut short.
		padded, want := " "+flat+" ", " "+core
		if strings.Contains(core, " ") || !trail {
			want += " "
		}
		if lead && !strings.Contains(padded[1:], want) || !lead && !strings.HasPrefix(padded, want) {
			t.Fatalf("excerpt %q is not whole tokens of %q (leading ellipsis: %v)", e, flat, lead)
		}
		m := slices.IndexFunc(toks, func(tok string) bool { return matchesPrefix(tok, words) })
		if m >= 0 && utf8.RuneCountInString(toks[m]) <= ExcerptLen-2 &&
			!strings.Contains(" "+core+" ", " "+toks[m]+" ") {
			t.Fatalf("excerpt %q misses the matching word %q", e, toks[m])
		}
	})
}
