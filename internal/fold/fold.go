// Package fold holds Depot's text rules: the checks every text input
// passes, the normal form of list values, the key that decides when two
// values are the same, and the folding that search compares.
package fold

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// MaxValueLen is the most characters (code points) a list value may have.
const MaxValueLen = 60

var (
	ErrInvalidUTF8 = errors.New("is not valid UTF-8")
	ErrControl     = errors.New("contains a control character")
	ErrSeparator   = errors.New(`contains a tab, a line break or ";"`)
	ErrTooLong     = fmt.Errorf("is longer than %d characters", MaxValueLen)
)

// Input applies the rules for every text input: valid UTF-8, CRLF becomes
// LF, no control characters other than tab and line feed, and Unicode NFC.
func Input(s string) (string, error) {
	if !utf8.ValidString(s) {
		return "", ErrInvalidUTF8
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	for _, r := range s {
		if unicode.IsControl(r) && r != '\t' && r != '\n' {
			return "", ErrControl
		}
	}
	return norm.NFC.String(s), nil
}

// Value returns the stored form of a list value (an owner, tag, category
// or location): Input's rules, no tab, line break or ";", whitespace
// trimmed and collapsed to single spaces, at most MaxValueLen characters.
// The spelling is kept. An empty result means "none".
func Value(s string) (string, error) {
	s, err := Input(s)
	if err != nil {
		return "", err
	}
	if strings.ContainsAny(s, "\t\n;") {
		return "", ErrSeparator
	}
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > MaxValueLen {
		return "", ErrTooLong
	}
	return s, nil
}

var dotlessI = strings.NewReplacer("ı", "i", "İ", "i")

// Key returns the key of a value in normal form: two values are the same
// when their keys are equal. It replaces ı and İ with i, lowercases, and
// replaces final sigma with sigma. testdata/keys.json holds the cases
// that any other implementation of the key, such as the web page's, must
// also pass.
func Key(s string) string {
	return strings.ReplaceAll(strings.ToLower(dotlessI.Replace(s)), "ς", "σ")
}

// byHand maps the letters that have no decomposition into a base letter.
var byHand = map[rune]string{
	'ı': "i", 'ß': "ss", 'æ': "ae", 'œ': "oe", 'ø': "o", 'ł': "l", 'đ': "d",
}

// Search folds text into lowercase ASCII words for search: it lowercases,
// decomposes (NFD) and drops combining marks, maps the letters in byHand,
// turns every character other than a–z and 0–9 into a space, and
// collapses the spaces. Letters of other scripts become spaces.
func Search(s string) string {
	var b strings.Builder
	gap := false // a space is due before the next word character
	emit := func(word string) {
		if gap && b.Len() > 0 {
			b.WriteByte(' ')
		}
		gap = false
		b.WriteString(word)
	}
	for _, r := range norm.NFD.String(strings.ToLower(s)) {
		switch {
		case unicode.Is(unicode.M, r):
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			emit(string(r))
		case byHand[r] != "":
			emit(byHand[r])
		default:
			gap = true
		}
	}
	return b.String()
}
