package server

import (
	"strings"
	"testing"
	"unicode/utf16"

	"pgregory.net/rapid"
)

func TestLoneSurrogate(t *testing.T) {
	cases := map[string]bool{
		`{"a":"x"}`:                  false,
		`{"a":"\ud83d\ude00"}`:       false, // a pair
		`{"a":"\uD83D\uDE00"}`:       false, // a pair in capitals
		`{"a":"\u00e9\n\\"}`:         false,
		`{"a":"\\ud800"}`:            false, // a backslash, then the text "ud800"
		`{"a":"\\\ud83d\ude00"}`:     false,
		`{"a":"\ud800"}`:             true,
		`{"a":"\udc00"}`:             true, // a low half alone
		`{"a":"\ud800x"}`:            true,
		`{"a":"\ud800xudc00"}`:       true, // the text "udc00" after x is no escape
		`{"a":"\ud800\u0041"}`:       true,
		`{"a":"\ude00\ud83d"}`:       true, // halves in the wrong order
		`{"a":"\ud83d\ude00\ud83d"}`: true,
		`{"a":"\\\ud800"}`:           true,
		`{"a":"\ud800`:               true, // cut off
	}
	for in, want := range cases {
		if got := loneSurrogate([]byte(in)); got != want {
			t.Errorf("loneSurrogate(%s) = %v, want %v", in, got, want)
		}
	}
}

// loneSurrogateUnits is the plain rule on UTF-16 code units: a high half
// must be followed by a low half, and a low half must follow a high half.
func loneSurrogateUnits(units []uint16) bool {
	for i := 0; i < len(units); i++ {
		switch u := units[i]; {
		case utf16.IsSurrogate(rune(u)) && u < 0xdc00:
			if i+1 < len(units) && units[i+1] >= 0xdc00 && units[i+1] < 0xe000 {
				i++
				continue
			}
			return true
		case utf16.IsSurrogate(rune(u)):
			return true
		}
	}
	return false
}

// TestLoneSurrogateMatchesUnits writes random code units as a JSON string
// and compares the scan with the plain rule on the units. A surrogate is
// always written as an escape, a backslash as an escaped backslash, and
// any other unit as itself or as an escape. Backslashes followed by "u",
// "d", "8" and "0" make text that looks like an escape but isn't.
func TestLoneSurrogateMatchesUnits(t *testing.T) {
	unit := rapid.OneOf(
		rapid.Uint16Range(0xd800, 0xdfff),
		rapid.SampledFrom([]uint16{'\\', 'a', 'u', 'd', 'c', '8', '0', 0xe9, 0x4e2d}),
	)
	rapid.Check(t, func(t *rapid.T) {
		units := rapid.SliceOfN(unit, 0, 10).Draw(t, "units")
		var b strings.Builder
		b.WriteString(`{"a":"`)
		for _, u := range units {
			switch {
			case u == '\\':
				b.WriteString(`\\`)
			case utf16.IsSurrogate(rune(u)) || rapid.Bool().Draw(t, "escape"):
				hex := "0123456789abcdef"
				if rapid.Bool().Draw(t, "upper") {
					hex = "0123456789ABCDEF"
				}
				b.WriteString(`\u`)
				for s := 12; s >= 0; s -= 4 {
					b.WriteByte(hex[u>>s&0xf])
				}
			default:
				b.WriteRune(rune(u))
			}
		}
		b.WriteString(`"}`)
		if got, want := loneSurrogate([]byte(b.String())), loneSurrogateUnits(units); got != want {
			t.Fatalf("%s: %v, want %v", b.String(), got, want)
		}
	})
}

func TestReadObject(t *testing.T) {
	ms, err := readObject([]byte(` {"b": [1, {"c": 2}], "a": null, "x": "\u00e9"} `))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range ms {
		got = append(got, m.key+"="+string(m.value))
	}
	if strings.Join(got, " ") != `b=[1, {"c": 2}] a=null x="\u00e9"` {
		t.Fatalf("members %q", got)
	}
	if ms, err := readObject([]byte(`{}`)); err != nil || len(ms) != 0 {
		t.Fatalf("empty object: %v, %v", ms, err)
	}
	for _, in := range []string{``, `[]`, `"x"`, `null`, `{`, `{"a":1}{}`, `{"a":1} x`, `{"a":}`, `{"a" 1}`, `{"a":1,}`, `{a:1}`} {
		if _, err := readObject([]byte(in)); err == nil || err.Field != "body" {
			t.Errorf("readObject(%q) = %v, want invalid body", in, err)
		}
	}
	if _, err := readObject([]byte(`{"a":1,"b":2,"a":3}`)); err == nil || err.Field != "a" || err.Reason != "appears twice" {
		t.Fatalf("repeated key: %v", err)
	}
}

func TestCheckText(t *testing.T) {
	for in, want := range map[string]string{
		`{"a":"x"}`:        "",
		"{\"a\":\"\xff\"}": "body is not valid UTF-8",
		`{"a":"\ud800"}`:   `body holds a lone UTF-16 surrogate escape (\ud800 to \udfff)`,
	} {
		err := checkText([]byte(in))
		got := ""
		if err != nil {
			got = err.Error()
		}
		if got != want {
			t.Errorf("checkText(%q) = %q, want %q", in, got, want)
		}
	}
}
