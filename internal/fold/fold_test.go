package fold

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"unicode"

	"golang.org/x/text/unicode/norm"
	"pgregory.net/rapid"
)

func TestSearch(t *testing.T) {
	cases := []struct{ in, want string }{
		{"ISTANBUL", "istanbul"},
		{"İstanbul", "istanbul"},
		{"istanbul", "istanbul"},
		{"ŁÓDŹ", "lodz"},
		{"Çocuk kıyafetleri", "cocuk kiyafetleri"},
		{"ÇĞİÖŞÜ çğıöşü âîû", "cgiosu cgiosu aiu"},
		{"Straße STRASSE ẞ", "strasse strasse ss"},
		{"Æble Œuvre Øl Đak", "aeble oeuvre ol dak"},
		{"naïve café", "naive cafe"},
		{"c\u0327ocuk", "cocuk"}, // decomposed input
		{"Box #42, (red)!", "box 42 red"},
		{"  a\tb\nc  ", "a b c"},
		{"kitap-defter/kalem", "kitap defter kalem"},
		{"", ""},
		{"!!!", ""},
		{"\xff\xfe", ""}, // invalid UTF-8 folds to nothing
		// Other scripts become spaces, so they are not searchable.
		{"Οδός", ""},
		{"Москва box", "box"},
		{"箱子 7", "7"},
	}
	for _, c := range cases {
		if got := Search(c.in); got != c.want {
			t.Errorf("Search(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// arbitraryString draws valid UTF-8 from all of Unicode, or arbitrary bytes.
func arbitraryString() *rapid.Generator[string] {
	return rapid.OneOf(
		rapid.String(),
		rapid.Map(rapid.SliceOf(rapid.Byte()), func(b []byte) string { return string(b) }),
	)
}

func TestSearchProperties(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		s := arbitraryString().Draw(t, "s")
		f := Search(s)
		if again := Search(f); again != f {
			t.Fatalf("not idempotent: Search(%q) = %q, Search of that = %q", s, f, again)
		}
		if strings.HasPrefix(f, " ") || strings.HasSuffix(f, " ") || strings.Contains(f, "  ") {
			t.Fatalf("Search(%q) = %q has stray spaces", s, f)
		}
		for _, r := range f {
			if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == ' ') {
				t.Fatalf("Search(%q) = %q contains %q", s, f, r)
			}
		}
	})
}

// caseLetters are the letters whose upper and lower forms Search must
// treat alike: ASCII, Turkish, and the letters Search maps by hand.
const caseLetters = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789 " +
	"çğıöşüâîûÇĞİÖŞÜÂÎÛ" + "ßẞæÆœŒøØłŁđĐ"

func TestSearchIgnoresCase(t *testing.T) {
	letters := []rune(caseLetters)
	rapid.Check(t, func(t *rapid.T) {
		s := string(rapid.SliceOfN(rapid.SampledFrom(letters), 0, 40).Draw(t, "s"))
		if up, f := Search(strings.ToUpper(s)), Search(s); up != f {
			t.Fatalf("Search(ToUpper(%q)) = %q, Search(%q) = %q", s, up, s, f)
		}
	})
}

func TestKeySharedTable(t *testing.T) {
	data, err := os.ReadFile("testdata/keys.json")
	if err != nil {
		t.Fatal(err)
	}
	var table [][2]string
	if err := json.Unmarshal(data, &table); err != nil {
		t.Fatal(err)
	}
	if len(table) < 10 {
		t.Fatalf("table has %d cases", len(table))
	}
	for _, c := range table {
		if got := Key(c[0]); got != c[1] {
			t.Errorf("Key(%q) = %q, want %q", c[0], got, c[1])
		}
	}
}

func TestKeyProperties(t *testing.T) {
	letters := []rune(caseLetters + "σςΣοδΟΔ")
	rapid.Check(t, func(t *rapid.T) {
		s := rapid.String().Draw(t, "s")
		if k := Key(s); Key(k) != k {
			t.Fatalf("not idempotent: Key(%q) = %q, Key of that = %q", s, k, Key(k))
		}
		w := string(rapid.SliceOfN(rapid.SampledFrom(letters), 0, 30).Draw(t, "w"))
		if Key(strings.ToUpper(w)) != Key(w) {
			t.Fatalf("Key(ToUpper(%q)) = %q, Key(%q) = %q", w, Key(strings.ToUpper(w)), w, Key(w))
		}
	})
}

func TestInput(t *testing.T) {
	cases := []struct {
		in, want string
		err      error
	}{
		{"plain", "plain", nil},
		{"a\r\nb\r\n", "a\nb\n", nil},
		{"tab\tand\nnewline", "tab\tand\nnewline", nil},
		{"e\u0301", "é", nil}, // NFC
		{"", "", nil},
		{"a\rb", "", ErrControl}, // a lone CR is a control character
		{"nul\x00", "", ErrControl},
		{"esc\x1b[1m", "", ErrControl},
		{"del\x7f", "", ErrControl},
		{"nel\u0085", "", ErrControl},
		{"bad\xff", "", ErrInvalidUTF8},
	}
	for _, c := range cases {
		got, err := Input(c.in)
		if !errors.Is(err, c.err) || got != c.want {
			t.Errorf("Input(%q) = %q, %v; want %q, %v", c.in, got, err, c.want, c.err)
		}
	}
}

func TestInputProperties(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		s := arbitraryString().Draw(t, "s")
		out, err := Input(s)
		if err != nil {
			if out != "" {
				t.Fatalf("Input(%q) returned %q with error %v", s, out, err)
			}
			return
		}
		if again, err := Input(out); err != nil || again != out {
			t.Fatalf("not idempotent: Input(%q) = %q, then %q, %v", s, out, again, err)
		}
		if !norm.NFC.IsNormalString(out) {
			t.Fatalf("Input(%q) = %q is not NFC", s, out)
		}
		for _, r := range out {
			if unicode.IsControl(r) && r != '\t' && r != '\n' {
				t.Fatalf("Input(%q) = %q keeps control character %q", s, out, r)
			}
		}
	})
}

func TestValue(t *testing.T) {
	cases := []struct {
		in, want string
		err      error
	}{
		{"Garage", "Garage", nil},
		{"  Garage  ", "Garage", nil},
		{"Kids   room", "Kids room", nil},
		{"a\u00a0\u2003b", "a b", nil}, // no-break and em spaces
		{"Çocuk", "Çocuk", nil},        // stored as typed
		{"c\u0327ocuk", "çocuk", nil},  // NFC
		{"", "", nil},
		{"   ", "", nil},
		{strings.Repeat("ş", 60), strings.Repeat("ş", 60), nil},
		{strings.Repeat("ş", 61), "", ErrTooLong},
		{" " + strings.Repeat("a", 60) + " ", strings.Repeat("a", 60), nil},
		{"a;b", "", ErrSeparator},
		{"a\tb", "", ErrSeparator},
		{"a\nb", "", ErrSeparator},
		{"a\r\nb", "", ErrSeparator},
		{"a\x00b", "", ErrControl},
		{"\xff", "", ErrInvalidUTF8},
	}
	for _, c := range cases {
		got, err := Value(c.in)
		if !errors.Is(err, c.err) || got != c.want {
			t.Errorf("Value(%q) = %q, %v; want %q, %v", c.in, got, err, c.want, c.err)
		}
	}
}

func TestValueIdempotent(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		s := arbitraryString().Draw(t, "s")
		v, err := Value(s)
		if err != nil {
			return
		}
		if again, err := Value(v); err != nil || again != v {
			t.Fatalf("Value(%q) = %q, then %q, %v", s, v, again, err)
		}
	})
}
