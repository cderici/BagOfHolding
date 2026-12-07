package admin_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/cderici/depot/internal/admin"
	"github.com/cderici/depot/internal/items"
)

const header = "number,owners,category,tags,location,contents\n"

func (e *env) items() *items.Service { return items.NewService(e.st, e.clock) }

func TestImport(t *testing.T) {
	e := newEnv(t)
	file := header +
		"1,Ada;Bora,Clothes,,Attic,winter coats\n" +
		"2,Ada,,,Attic,\n" +
		",,,,,\"a lamp, with \"\"shade\"\"\"\n"
	var out bytes.Buffer
	if err := admin.Import(ctx, nil, strings.NewReader(file), true, &out); err != nil {
		t.Fatal(err)
	}
	want := "" +
		"The file holds 3 items. Nothing was imported (dry run).\n" +
		"owners:\n" +
		"  Ada   2\n" +
		"  Bora  1\n" +
		"categories:\n" +
		"  Clothes  1\n" +
		"tags: none\n" +
		"locations:\n" +
		"  Attic  2\n"
	if out.String() != want {
		t.Fatalf("dry run:\n%s\nwant\n%s", out.String(), want)
	}
	if n := e.count("SELECT count(*) FROM items"); n != 0 {
		t.Fatalf("the dry run wrote %d items", n)
	}
	out.Reset()
	if err := admin.Import(ctx, e.items(), strings.NewReader(file), false, &out); err != nil || out.String() != "Imported 3 items.\n" {
		t.Fatalf("import: %v %q", err, out.String())
	}
	if n := e.count("SELECT count(*) FROM items WHERE created_by IS NULL"); n != 3 {
		t.Fatalf("%d imported items", n)
	}
	// Every import needs a database without items, also one of no rows.
	for _, f := range []string{file, header} {
		out.Reset()
		if err := admin.Import(ctx, e.items(), strings.NewReader(f), false, &out); !errors.Is(err, admin.ErrNotEmpty) || out.Len() != 0 {
			t.Fatalf("a second import: %v %q", err, out.String())
		}
	}
	if admin.ErrNotEmpty.Error() != "the database already has items; the import only fills a database without items" {
		t.Fatalf("message %q", admin.ErrNotEmpty)
	}
}

func TestImportOneItem(t *testing.T) {
	e := newEnv(t)
	file := header + "7,,,,,box\n"
	var out bytes.Buffer
	if err := admin.Import(ctx, nil, strings.NewReader(file), true, &out); err != nil {
		t.Fatal(err)
	}
	want := "The file holds 1 item. Nothing was imported (dry run).\nowners: none\ncategories: none\ntags: none\nlocations: none\n"
	if out.String() != want {
		t.Fatalf("dry run %q", out.String())
	}
	out.Reset()
	if err := admin.Import(ctx, e.items(), strings.NewReader(file), false, &out); err != nil || out.String() != "Imported 1 item.\n" {
		t.Fatalf("import: %v %q", err, out.String())
	}
}

func TestImportProblems(t *testing.T) {
	e := newEnv(t)
	for _, tc := range []struct {
		file, want string
	}{
		{header +
			"1,Ada,,,Garage,a\n" +
			"1,ada,,,garage,b\n" +
			",,,,,\n" +
			"x,,,,,\n",
			"the file has 5 problems; nothing was imported:\n" +
				"  lines 2, 3: number 1 is on more than one row\n" +
				"  lines 2, 3: one location is spelled 2 ways: \"Garage\" (line 2), \"garage\" (line 3)\n" +
				"  lines 2, 3: one owner is spelled 2 ways: \"Ada\" (line 2), \"ada\" (line 3)\n" +
				"  line 4: contents is required for an item without a number\n" +
				"  line 5: number must be a whole number from 0 to 999999, written in digits"},
		// The only problem is one that reading the file finds.
		{header + "1,,,,,a\n1000000,,,,,b\n",
			"the file has 1 problem; nothing was imported:\n" +
				"  line 3: number must be a whole number from 0 to 999999, written in digits"},
		{header + "1,,,,,a\n2,,,,\n",
			"the file has 1 problem; nothing was imported:\n" +
				"  line 3: the row has 5 cells; it needs 6"},
		// The lines before a syntax error are checked too.
		{header + "1,,,,,a\n1,,,,,b\n,,,,,\n4,a\"b,,,,\n",
			"the file has 3 problems; nothing was imported:\n" +
				"  lines 2, 3: number 1 is on more than one row\n" +
				"  line 4: contents is required for an item without a number\n" +
				"  line 5: bare \" in non-quoted-field; the lines after it were not checked"},
	} {
		var out bytes.Buffer
		err := admin.Import(ctx, e.items(), strings.NewReader(tc.file), false, &out)
		var pe *admin.ProblemsError
		if !errors.As(err, &pe) || err.Error() != tc.want || out.Len() != 0 {
			t.Errorf("import:\n%v\nwant\n%s", err, tc.want)
		}
		if err := admin.Import(ctx, nil, strings.NewReader(tc.file), true, &out); err == nil || err.Error() != tc.want {
			t.Errorf("dry run: %v", err)
		}
	}
	if n := e.count("SELECT count(*) FROM items"); n != 0 {
		t.Fatalf("a refused file wrote %d items", n)
	}
}

func TestImportReadFailure(t *testing.T) {
	boom := errors.New("disk gone")
	err := admin.Import(ctx, nil, iotest.ErrReader(boom), true, &bytes.Buffer{})
	if !errors.Is(err, boom) || err.Error() != "reading the file: disk gone" {
		t.Fatalf("%v", err)
	}
}
