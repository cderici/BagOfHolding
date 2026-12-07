package items

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/cderici/depot/internal/fold"
)

const (
	MaxWords    = 8   // the most distinct words a search may have
	MaxQueryLen = 200 // the most characters of a search, after its whitespace is collapsed
)

var (
	ErrNoWords      = errors.New("the search has no letters or digits")
	ErrTooManyWords = fmt.Errorf("the search has more than %d words", MaxWords)
	ErrQueryTooLong = fmt.Errorf("the search is longer than %d characters", MaxQueryLen)
)

// Query is a parsed search. A Query without Number and Words means
// browsing.
type Query struct {
	// Number is the box number to put first, for a query that is one
	// integer, optionally after "box" or "#".
	Number *int
	// Words are the distinct folded words; every one must match.
	Words []string
}

// Browse reports whether q lists items instead of searching.
func (q Query) Browse() bool { return q.Number == nil && len(q.Words) == 0 }

var numberQuery = regexp.MustCompile(`(?i)^(?:box ?|# ?)?([0-9]+)$`)

// ParseQuery reads the text of the search box. An empty text means
// browsing. A text that is a box number gives that number, and its digits
// as typed as the only word, so the fuzzy matches of the digits follow
// the box. Any other text gives its folded words, without repeats. A
// text longer than MaxQueryLen after collapsing whitespace is refused, so
// the work of a search per item stays bounded.
func ParseQuery(text string) (Query, error) {
	text = strings.Join(strings.Fields(text), " ")
	if text == "" {
		return Query{}, nil
	}
	if utf8.RuneCountInString(text) > MaxQueryLen {
		return Query{}, ErrQueryTooLong
	}
	if m := numberQuery.FindStringSubmatch(text); m != nil {
		if n, err := strconv.Atoi(m[1]); err == nil && n <= MaxNumber {
			return Query{Number: &n, Words: []string{m[1]}}, nil
		}
	}
	var words []string
	for _, w := range strings.Fields(fold.Search(text)) {
		if !slices.Contains(words, w) {
			words = append(words, w)
		}
		if len(words) > MaxWords {
			return Query{}, ErrTooManyWords
		}
	}
	if len(words) == 0 {
		return Query{}, ErrNoWords
	}
	return Query{Words: words}, nil
}

const (
	ExcerptLen  = 300 // the most characters of an excerpt, ellipses included
	excerptLead = 3   // words shown before the first matching word
	ellipsis    = "…"
)

// Excerpt returns a piece of contents for a list entry, with whitespace
// collapsed to single spaces, at most ExcerptLen characters, cut at word
// boundaries and marked with "…" where it was cut. It starts excerptLead
// words before the first matching word: a word of contents with a folded
// part that starts with one of words (folded query words). It starts
// later when the matching word wouldn't fit otherwise, and cuts the
// matching word itself when it alone is too long. Without a matching
// word it starts at the beginning.
func Excerpt(contents string, words []string) string {
	toks := strings.Fields(contents)
	m := slices.IndexFunc(toks, func(tok string) bool { return matchesPrefix(tok, words) })
	if m < 0 {
		e, _ := layout(toks, false)
		return e
	}
	for start := max(0, m-excerptLead); start < m; start++ {
		if e, whole := layout(toks[start:], start > 0); whole > m-start {
			return e
		}
	}
	e, _ := layout(toks[m:], m > 0)
	return e
}

// layout joins as many of toks as fit, after a leading ellipsis when lead
// is true, and ends with an ellipsis when some don't fit. When not even
// the first token fits, it cuts that token. whole is the number of
// tokens in full.
func layout(toks []string, lead bool) (e string, whole int) {
	var b strings.Builder
	budget := ExcerptLen
	if lead {
		b.WriteString(ellipsis)
		budget--
	}
	if len(toks) == 0 {
		return b.String(), 0
	}
	if len(toks)-1+runeLen(toks) <= budget {
		b.WriteString(strings.Join(toks, " "))
		return b.String(), len(toks)
	}
	budget-- // room for the closing ellipsis
	for i, tok := range toks {
		need := utf8.RuneCountInString(tok)
		if i > 0 {
			need++
		}
		if need > budget {
			if i == 0 {
				b.WriteString(prefixRunes(tok, budget))
			}
			break
		}
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(tok)
		budget -= need
		whole++
	}
	b.WriteString(ellipsis)
	return b.String(), whole
}

// matchesPrefix reports whether a folded part of tok starts with one of
// words.
func matchesPrefix(tok string, words []string) bool {
	if len(words) == 0 {
		return false
	}
	for _, f := range strings.Fields(fold.Search(tok)) {
		for _, w := range words {
			if strings.HasPrefix(f, w) {
				return true
			}
		}
	}
	return false
}

func runeLen(toks []string) int {
	n := 0
	for _, t := range toks {
		n += utf8.RuneCountInString(t)
	}
	return n
}

// prefixRunes returns the first n characters of s.
func prefixRunes(s string, n int) string {
	i := 0
	for j := range s {
		if i == n {
			return s[:j]
		}
		i++
	}
	return s
}
