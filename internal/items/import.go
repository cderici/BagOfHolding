package items

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/cderici/depot/internal/fold"
)

// ImportRow is one row of an import file: the line where it starts, for
// messages, and its fields as the file gives them.
type ImportRow struct {
	Line   int
	Fields Fields
}

// Problem is a reason to refuse an import file, with the lines it
// concerns, in ascending order.
type Problem struct {
	Lines   []int
	Message string
}

// String gives the problem with its lines, as in "lines 4, 9: …".
func (p Problem) String() string {
	return lineList(p.Lines) + ": " + p.Message
}

// lineList writes "line 4" or "lines 4, 9".
func lineList(lines []int) string {
	if len(lines) == 1 {
		return "line " + strconv.Itoa(lines[0])
	}
	parts := make([]string, len(lines))
	for i, l := range lines {
		parts[i] = strconv.Itoa(l)
	}
	return "lines " + strings.Join(parts, ", ")
}

// sortProblems sorts problems by their first line, then by message.
func sortProblems(ps []Problem) {
	slices.SortStableFunc(ps, func(a, b Problem) int {
		return cmp.Or(cmp.Compare(a.Lines[0], b.Lines[0]), strings.Compare(a.Message, b.Message))
	})
}

// Import is an import file that passed CheckImport. Only CheckImport
// makes one, so Service.Import gets checked files only.
type Import struct {
	checked bool
	items   []Valid
}

// Len returns the number of items in the file.
func (im Import) Len() int { return len(im.items) }

// Values returns the list values of the file's items, with the number of
// items that have each one, every list sorted by key.
func (im Import) Values() Values {
	count := func(values func(Fields) []string) []ValueCount {
		type entry struct {
			key string
			vc  ValueCount
		}
		byKey := map[string]*entry{}
		for _, v := range im.items {
			for _, s := range values(*v.f) {
				if s == "" {
					continue
				}
				k := fold.Key(s)
				if e, ok := byKey[k]; ok {
					e.vc.Count++
				} else {
					byKey[k] = &entry{k, ValueCount{s, 1}}
				}
			}
		}
		es := make([]*entry, 0, len(byKey))
		for _, e := range byKey {
			es = append(es, e)
		}
		slices.SortFunc(es, func(a, b *entry) int { return strings.Compare(a.key, b.key) })
		out := make([]ValueCount, len(es))
		for i, e := range es {
			out[i] = e.vc
		}
		return out
	}
	return Values{
		Owners:     count(func(f Fields) []string { return f.Owners }),
		Categories: count(func(f Fields) []string { return []string{f.Category} }),
		Tags:       count(func(f Fields) []string { return f.Tags }),
		Locations:  count(func(f Fields) []string { return []string{f.Location} }),
	}
}

// listKinds are the kinds of list values, each with its values in a row.
var listKinds = []struct {
	name   string
	values func(Fields) []string
}{
	{"owner", func(f Fields) []string { return f.Owners }},
	{"category", func(f Fields) []string { return []string{f.Category} }},
	{"tag", func(f Fields) []string { return f.Tags }},
	{"location", func(f Fields) []string { return []string{f.Location} }},
}

// CheckImport checks the rows of an import file, given the problems that
// reading the file found. It adds each row's first broken rule (see
// Normalize), every number that several rows have, and every list value
// of one kind spelled more than one way, also within one row; a row that
// breaks a rule still counts in the last two checks. With no problems at
// all it returns the checked file; otherwise it returns every problem,
// sorted, and the zero Import.
func CheckImport(rows []ImportRow, parsed []Problem) (Import, []Problem) {
	problems := slices.Clone(parsed)
	valid := make([]Valid, 0, len(rows))
	numbers := map[int][]int{} // number -> lines
	for _, r := range rows {
		v, err := Normalize(r.Fields)
		if err != nil {
			problems = append(problems, Problem{[]int{r.Line}, err.Error()})
		} else {
			valid = append(valid, v)
		}
		if n := r.Fields.Number; n != nil && *n >= 0 && *n <= MaxNumber {
			numbers[*n] = append(numbers[*n], r.Line)
		}
	}
	for n, lines := range numbers {
		if len(lines) > 1 {
			problems = append(problems, Problem{lines, fmt.Sprintf("number %d is on more than one row", n)})
		}
	}
	for _, kind := range listKinds {
		problems = append(problems, spellings(rows, kind.name, kind.values)...)
	}
	if len(problems) > 0 {
		sortProblems(problems)
		return Import{}, problems
	}
	return Import{checked: true, items: valid}, nil
}

// spellings returns a problem for every key of one kind of list value
// that the rows spell more than one way. It reads each row's values as
// given, so two spellings in one row count; values that break the value
// rules are left out, and their rows have a problem of their own.
func spellings(rows []ImportRow, kind string, values func(Fields) []string) []Problem {
	type spelling struct {
		value string
		lines []int
	}
	byKey := map[string][]*spelling{} // in order of first appearance
	byValue := map[string]*spelling{} // the stored form is unique per spelling
	var keys []string                 // in order of first appearance
	for _, r := range rows {
		for _, raw := range values(r.Fields) {
			v, err := fold.Value(raw)
			if err != nil || v == "" {
				continue
			}
			s, ok := byValue[v]
			if !ok {
				k := fold.Key(v)
				if _, seen := byKey[k]; !seen {
					keys = append(keys, k)
				}
				s = &spelling{value: v}
				byKey[k] = append(byKey[k], s)
				byValue[v] = s
			}
			if len(s.lines) == 0 || s.lines[len(s.lines)-1] != r.Line {
				s.lines = append(s.lines, r.Line)
			}
		}
	}
	var problems []Problem
	for _, k := range keys {
		ss := byKey[k]
		if len(ss) < 2 {
			continue
		}
		var all []int
		parts := make([]string, len(ss))
		for i, s := range ss {
			all = append(all, s.lines...)
			parts[i] = fmt.Sprintf("%q (%s)", s.value, lineList(s.lines))
		}
		slices.Sort(all)
		problems = append(problems, Problem{slices.Compact(all),
			fmt.Sprintf("one %s is spelled %d ways: %s", kind, len(ss), strings.Join(parts, ", "))})
	}
	return problems
}

// Import stores the items of a checked import file as imported items. It
// returns ErrNotEmpty when there are items already. It panics on an
// Import that CheckImport didn't make.
func (s *Service) Import(ctx context.Context, im Import) error {
	if !im.checked {
		panic("items: Import not made by CheckImport")
	}
	return s.store.ImportItems(ctx, im.items, s.now())
}
