package items

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/cderici/depot/internal/clock"
)

func row(line int, f Fields) ImportRow { return ImportRow{Line: line, Fields: f} }

func problemStrings(ps []Problem) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.String()
	}
	return out
}

func TestCheckImportRowRules(t *testing.T) {
	im, ps := CheckImport([]ImportRow{
		row(2, Fields{Number: num(1), Contents: "fine"}),
		row(3, Fields{Contents: "  "}),
		row(4, Fields{Number: num(2), Owners: []string{"a\tb"}}),
		row(5, Fields{Number: num(3), Tags: strings.Split("1;2;3;4;5;6;7;8;9;10;11;12;13;14;15;16;17;18;19;20;21", ";")}),
		row(9, Fields{Number: num(1000000)}),
	}, nil)
	want := []string{
		"line 3: contents is required for an item without a number",
		`line 4: owners value 1 contains a tab, a line break or ";"`,
		"line 5: tags has more than 20 values",
		"line 9: number must be from 0 to 999999",
	}
	if got := problemStrings(ps); !reflect.DeepEqual(got, want) || im.checked {
		t.Fatalf("problems:\n%q\nwant\n%q", got, want)
	}
}

func TestCheckImportDuplicateNumbers(t *testing.T) {
	_, ps := CheckImport([]ImportRow{
		row(2, Fields{Number: num(42), Contents: "a"}),
		row(3, Fields{Number: num(0)}),
		row(4, Fields{Contents: "no number"}),
		row(5, Fields{Number: num(42)}),
		row(6, Fields{Number: num(0)}),
		row(8, Fields{Number: num(42), Contents: "c"}),
		row(9, Fields{Contents: "no number"}),
		// Numbers out of range break a rule; they are no duplicates.
		row(10, Fields{Number: num(1000000), Contents: "d"}),
		row(11, Fields{Number: num(1000000), Contents: "e"}),
		row(12, Fields{Number: num(-1), Contents: "f"}),
		row(13, Fields{Number: num(-1), Contents: "g"}),
	}, nil)
	want := []string{
		"lines 2, 5, 8: number 42 is on more than one row",
		"lines 3, 6: number 0 is on more than one row",
		"line 10: number must be from 0 to 999999",
		"line 11: number must be from 0 to 999999",
		"line 12: number must be from 0 to 999999",
		"line 13: number must be from 0 to 999999",
	}
	if got := problemStrings(ps); !reflect.DeepEqual(got, want) {
		t.Fatalf("problems:\n%q\nwant\n%q", got, want)
	}
}

func TestCheckImportSpellings(t *testing.T) {
	_, ps := CheckImport([]ImportRow{
		row(2, Fields{Number: num(1), Location: "Garage", Owners: []string{"Ada", "ada"}}),
		row(3, Fields{Number: num(2), Location: "Garage ", Tags: []string{"garage"}}),
		row(4, Fields{Number: num(3), Location: "garage", Category: "Iğdır"}),
		row(5, Fields{Number: num(4), Location: "GARAGE", Category: "ığdır", Owners: []string{"Ada", "Ada"}}),
		row(6, Fields{Number: num(5), Category: "çocuk", Tags: []string{"cocuk"}}),
		row(7, Fields{Number: num(6), Category: "cocuk"}),
	}, nil)
	want := []string{
		`lines 2, 3, 4, 5: one location is spelled 3 ways: "Garage" (lines 2, 3), "garage" (line 4), "GARAGE" (line 5)`,
		`lines 2, 5: one owner is spelled 2 ways: "Ada" (lines 2, 5), "ada" (line 2)`,
		`lines 4, 5: one category is spelled 2 ways: "Iğdır" (line 4), "ığdır" (line 5)`,
	}
	if got := problemStrings(ps); !reflect.DeepEqual(got, want) {
		t.Fatalf("problems:\n%q\nwant\n%q", got, want)
	}
}

func TestCheckImportReportsEveryKind(t *testing.T) {
	_, ps := CheckImport([]ImportRow{
		row(2, Fields{Number: num(7), Owners: []string{"Ada"}}),
		row(3, Fields{Number: num(7), Owners: []string{"ADA"}}),
		row(4, Fields{}),
	}, nil)
	want := []string{
		`lines 2, 3: number 7 is on more than one row`,
		`lines 2, 3: one owner is spelled 2 ways: "Ada" (line 2), "ADA" (line 3)`,
		"line 4: contents is required for an item without a number",
	}
	if got := problemStrings(ps); !reflect.DeepEqual(got, want) {
		t.Fatalf("problems:\n%q\nwant\n%q", got, want)
	}
}

// TestCheckImportTakesReadProblems gives clean rows and one problem from
// reading the file: the file is refused, with every problem.
func TestCheckImportTakesReadProblems(t *testing.T) {
	read := []Problem{{[]int{4}, "the row has 5 cells; it needs 6"}}
	im, ps := CheckImport([]ImportRow{
		row(2, Fields{Number: num(1), Contents: "a"}),
		row(3, Fields{Number: num(1), Contents: "b"}),
		row(5, Fields{Number: num(2), Contents: "c"}),
	}, read)
	want := []string{"lines 2, 3: number 1 is on more than one row", "line 4: the row has 5 cells; it needs 6"}
	if got := problemStrings(ps); !reflect.DeepEqual(got, want) || im.checked {
		t.Fatalf("problems %q, checked %v", got, im.checked)
	}
	im, ps = CheckImport([]ImportRow{row(2, Fields{Number: num(1), Contents: "a"})}, read)
	if got := problemStrings(ps); !reflect.DeepEqual(got, want[1:]) || im.checked || read[0].Lines[0] != 4 {
		t.Fatalf("only a read problem: %q, checked %v", got, im.checked)
	}
}

// TestBrokenRowsCountInFileChecks checks that a row that breaks a rule
// still takes part in the number and spelling checks.
func TestBrokenRowsCountInFileChecks(t *testing.T) {
	_, ps := CheckImport([]ImportRow{
		row(2, Fields{Number: num(5), Owners: []string{"Ada"}, Contents: strings.Repeat("x", MaxContents+1)}),
		row(3, Fields{Number: num(5), Owners: []string{"ada", "a\tb"}}),
	}, nil)
	want := []string{
		"line 2: contents is longer than 20000 characters",
		"lines 2, 3: number 5 is on more than one row",
		`lines 2, 3: one owner is spelled 2 ways: "Ada" (line 2), "ada" (line 3)`,
		`line 3: owners value 2 contains a tab, a line break or ";"`,
	}
	if got := problemStrings(ps); !reflect.DeepEqual(got, want) {
		t.Fatalf("problems:\n%q\nwant\n%q", got, want)
	}
}

func TestImportValues(t *testing.T) {
	im, ps := CheckImport([]ImportRow{
		row(2, Fields{Number: num(1), Owners: []string{"Bora", "Ada"}, Category: "Clothes", Location: "Attic"}),
		row(3, Fields{Number: num(2), Owners: []string{"Ada"}, Location: "Attic", Tags: []string{"winter"}}),
		row(4, Fields{Contents: "lamp", Owners: []string{"İpek"}}),
	}, nil)
	if ps != nil || !im.checked || im.Len() != 3 {
		t.Fatalf("%v %v %d", ps, im.checked, im.Len())
	}
	want := Values{
		Owners:     []ValueCount{{"Ada", 2}, {"Bora", 1}, {"İpek", 1}},
		Categories: []ValueCount{{"Clothes", 1}},
		Tags:       []ValueCount{{"winter", 1}},
		Locations:  []ValueCount{{"Attic", 2}},
	}
	if got := im.Values(); !reflect.DeepEqual(got, want) {
		t.Fatalf("values %+v", got)
	}
	empty, ps := CheckImport(nil, nil)
	if ps != nil || !empty.checked || empty.Len() != 0 || !reflect.DeepEqual(empty.Values(), Values{Owners: []ValueCount{}, Categories: []ValueCount{}, Tags: []ValueCount{}, Locations: []ValueCount{}}) {
		t.Fatalf("an empty file: %+v %v", empty, ps)
	}
}

func TestProblemString(t *testing.T) {
	for _, tc := range []struct {
		p    Problem
		want string
	}{
		{Problem{[]int{7}, "x"}, "line 7: x"},
		{Problem{[]int{2, 10}, "y"}, "lines 2, 10: y"},
	} {
		if got := tc.p.String(); got != tc.want {
			t.Errorf("%q, want %q", got, tc.want)
		}
	}
	ps := []Problem{{[]int{9}, "b"}, {[]int{3, 20}, "z"}, {[]int{9}, "a"}}
	sortProblems(ps)
	if got := problemStrings(ps); !reflect.DeepEqual(got, []string{"lines 3, 20: z", "line 9: a", "line 9: b"}) {
		t.Errorf("sorted %q", got)
	}
}

// importStore records the import it gets.
type importStore struct {
	Store
	got []Valid
	at  time.Time
}

func (s *importStore) ImportItems(ctx context.Context, vs []Valid, at time.Time) error {
	s.got, s.at = vs, at
	return nil
}

func TestServiceImport(t *testing.T) {
	st := &importStore{}
	at := time.Date(2026, 12, 1, 12, 0, 0, 123456789, time.UTC)
	svc := NewService(st, clock.NewFake(at))
	im, _ := CheckImport([]ImportRow{row(2, Fields{Number: num(1), Contents: " a  "})}, nil)
	if err := svc.Import(context.Background(), im); err != nil {
		t.Fatal(err)
	}
	if len(st.got) != 1 || st.got[0].Fields().Contents != " a" || !st.at.Equal(at.Truncate(time.Microsecond)) {
		t.Fatalf("stored %+v at %v", st.got, st.at)
	}
	defer func() {
		if r := recover(); r != "items: Import not made by CheckImport" {
			t.Fatalf("recover %v", r)
		}
	}()
	refused, _ := CheckImport([]ImportRow{row(2, Fields{})}, nil)
	svc.Import(context.Background(), refused)
}
