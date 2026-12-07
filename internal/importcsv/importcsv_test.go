package importcsv_test

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/cderici/depot/internal/clock"
	"github.com/cderici/depot/internal/importcsv"
	"github.com/cderici/depot/internal/items"
	"pgregory.net/rapid"
)

func num(n int) *int { return &n }

const header = "number,owners,category,tags,location,contents\n"

// rowOf is the row Parse makes from cells, before the item rules.
func rowOf(line int, number *int, owners, category, tags, location, contents string) items.ImportRow {
	return items.ImportRow{Line: line, Fields: items.Fields{
		Number: number, Owners: strings.Split(owners, ";"), Category: category,
		Tags: strings.Split(tags, ";"), Location: location, Contents: contents,
	}}
}

func problemStrings(ps []items.Problem) []string {
	var out []string
	for _, p := range ps {
		out = append(out, p.String())
	}
	return out
}

func TestParse(t *testing.T) {
	cases := []struct {
		name     string
		file     string
		rows     []items.ImportRow
		problems []string
	}{
		{"header only", header, nil, nil},
		{"a byte order mark before the header", "\xef\xbb\xbf" + header + "1,,,,,a\n",
			[]items.ImportRow{rowOf(2, num(1), "", "", "", "", "a")}, nil},
		{"rows", header +
			"42,Ada; Bora,Clothes,winter;;wool,Attic,\"Coats, scarves\nand \"\"hats\"\"\"\n" +
			",,,,,a lamp\r\n" +
			" 7 ,,,,,\n",
			[]items.ImportRow{
				rowOf(2, num(42), "Ada; Bora", "Clothes", "winter;;wool", "Attic", "Coats, scarves\nand \"hats\""),
				rowOf(4, nil, "", "", "", "", "a lamp"),
				rowOf(5, num(7), "", "", "", "", ""),
			}, nil},
		{"empty lines are skipped", header + "\n1,,,,,a\n\n2,,,,,b\n",
			[]items.ImportRow{rowOf(3, num(1), "", "", "", "", "a"), rowOf(5, num(2), "", "", "", "", "b")}, nil},
		{"cell counts", header + "1,,,,\n2,,,,,,\n3,,,,,c\n   \n",
			[]items.ImportRow{rowOf(4, num(3), "", "", "", "", "c")},
			[]string{"line 2: the row has 5 cells; it needs 6", "line 3: the row has 7 cells; it needs 6", "line 5: the row has 1 cell; it needs 6"}},
		{"numbers", header + "0,,,,,\n999999,,,,,\n042,,,,,\n0000042,,,,,\n+42,,,,,\n-1,,,,,\n1000000,,,,,\n4.2e1,,,,,\nx,,,,,\n99999999999999999999,,,,,\n42 boxes,,,,,\n",
			[]items.ImportRow{
				rowOf(2, num(0), "", "", "", "", ""), rowOf(3, num(999999), "", "", "", "", ""),
				rowOf(4, num(42), "", "", "", "", ""), rowOf(5, num(42), "", "", "", "", ""),
			},
			[]string{
				"line 6: number must be a whole number from 0 to 999999, written in digits",
				"line 7: number must be a whole number from 0 to 999999, written in digits",
				"line 8: number must be a whole number from 0 to 999999, written in digits",
				"line 9: number must be a whole number from 0 to 999999, written in digits",
				"line 10: number must be a whole number from 0 to 999999, written in digits",
				"line 11: number must be a whole number from 0 to 999999, written in digits",
				"line 12: number must be a whole number from 0 to 999999, written in digits",
			}},
		{"a stray quote stops the check", header + "1,,,,,\n2,,,,\n3,a\"b,,,,\n4,,,,,\n",
			[]items.ImportRow{rowOf(2, num(1), "", "", "", "", "")},
			[]string{"line 3: the row has 5 cells; it needs 6", `line 4: bare " in non-quoted-field; the lines after it were not checked`}},
		{"an unclosed quote", header + "1,,,,,\"open\n2,,,,,\n",
			nil, []string{`lines 2, 3: extraneous or missing " in quoted-field; the lines after it were not checked`}},
		{"invalid UTF-8 is left to the item rules", header + "1,,,,,a\xffb\n",
			[]items.ImportRow{rowOf(2, num(1), "", "", "", "", "a\xffb")}, nil},
		{"empty file", "", nil, []string{"line 1: the file is empty; its first line must be the header number,owners,category,tags,location,contents"}},
		{"wrong header names", "num,owners,category,tags,location,contents\n1,,,,,\n", nil,
			[]string{"line 1: the header must be number,owners,category,tags,location,contents"}},
		{"wrong header order", "owners,number,category,tags,location,contents\n", nil,
			[]string{"line 1: the header must be number,owners,category,tags,location,contents"}},
		{"an extra column", "number,owners,category,tags,location,contents,photo\n", nil,
			[]string{"line 1: the header must be number,owners,category,tags,location,contents"}},
		{"a header after an empty line", "\n" + header, nil, nil},
		{"a byte order mark that isn't first", " \xef\xbb\xbf" + header, nil,
			[]string{"line 1: the header must be number,owners,category,tags,location,contents"}},
		{"a header with a stray quote", "number,own\"ers\n", nil,
			[]string{`line 1: bare " in non-quoted-field; the lines after it were not checked`}},
	}
	for _, tc := range cases {
		rows, ps, err := importcsv.Parse(strings.NewReader(tc.file))
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if !reflect.DeepEqual(rows, tc.rows) || !reflect.DeepEqual(problemStrings(ps), tc.problems) {
			t.Errorf("%s:\nrows %+v\nproblems %q\nwant rows %+v\nproblems %q", tc.name, rows, problemStrings(ps), tc.rows, tc.problems)
		}
	}
}

func TestParseReadError(t *testing.T) {
	boom := errors.New("disk gone")
	// The first read gives one byte; the second fails during the check
	// for a byte order mark.
	if _, _, err := importcsv.Parse(iotest.TimeoutReader(iotest.OneByteReader(strings.NewReader(header)))); !errors.Is(err, iotest.ErrTimeout) {
		t.Fatalf("a read that fails at the start: %v", err)
	}
	r := iotest.TimeoutReader(strings.NewReader(header + "1,,,,,a\n")) // fails on the second read
	_, _, err := importcsv.Parse(r)
	if !errors.Is(err, iotest.ErrTimeout) {
		t.Fatalf("a failed read: %v", err)
	}
	if _, _, err := importcsv.Parse(iotest.ErrReader(boom)); !errors.Is(err, boom) {
		t.Fatalf("a failed first read: %v", err)
	}
}

// recordStore keeps what Service.Import stores.
type recordStore struct {
	items.Store
	got []items.Fields
}

func (s *recordStore) ImportItems(_ context.Context, vs []items.Valid, _ time.Time) error {
	for _, v := range vs {
		s.got = append(s.got, v.Fields())
	}
	return nil
}

// writeCSV writes items in the import format with encoding/csv.
func writeCSV(t *rapid.T, fs []items.Fields) string {
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	w.Write(importcsv.Header)
	for _, f := range fs {
		n := ""
		if f.Number != nil {
			n = strconv.Itoa(*f.Number)
		}
		w.Write([]string{n, strings.Join(f.Owners, ";"), f.Category, strings.Join(f.Tags, ";"), f.Location, f.Contents})
	}
	w.Flush()
	if err := w.Error(); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// TestRoundTrip writes items in their stored form as CSV and reads them
// back: the import stores the same items. List values come from letters
// without "i" and "ı" and from no upper case, so one key never has two
// spellings and the file has no spelling problem.
func TestRoundTrip(t *testing.T) {
	value := rapid.StringOfN(rapid.RuneFrom([]rune("abcçdefgğhjklmnoöpqrsştuüvwxyz0123456789 ,.\"'-")), 0, 8, -1)
	contents := rapid.OneOf(rapid.String(), rapid.StringOfN(rapid.RuneFrom([]rune("aİıiÇşğ0 ,;\"'\n\t#")), 0, 30, -1))
	rapid.Check(t, func(t *rapid.T) {
		var want []items.Fields
		for i := range rapid.IntRange(0, 6).Draw(t, "n") {
			f := items.Fields{
				Contents: contents.Draw(t, "contents"), Category: value.Draw(t, "category"), Location: value.Draw(t, "location"),
				Owners: rapid.SliceOfN(value, 0, 3).Draw(t, "owners"), Tags: rapid.SliceOfN(value, 0, 3).Draw(t, "tags"),
			}
			if rapid.Bool().Draw(t, "numbered") {
				f.Number = num(i * 1000)
			}
			v, err := items.Normalize(f)
			if err != nil {
				continue // the rules refuse it, so it has no stored form
			}
			want = append(want, v.Fields())
		}
		file := writeCSV(t, want)
		rows, ps, err := importcsv.Parse(strings.NewReader(file))
		if err != nil || ps != nil {
			t.Fatalf("parse %q: %v %q", file, err, problemStrings(ps))
		}
		im, ps := items.CheckImport(rows, ps)
		if ps != nil {
			t.Fatalf("check %q: %q", file, problemStrings(ps))
		}
		st := &recordStore{}
		if err := items.NewService(st, clock.NewFake(time.Now())).Import(context.Background(), im); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(st.got, want) {
			t.Fatalf("file %q\ngot  %+v\nwant %+v", file, st.got, want)
		}
	})
}
