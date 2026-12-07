package admin

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/cderici/depot/internal/importcsv"
	"github.com/cderici/depot/internal/items"
)

// Importer stores a checked import file.
type Importer interface {
	Import(ctx context.Context, im items.Import) error
}

// ProblemsError lists the problems of a refused import file.
type ProblemsError struct {
	Problems []items.Problem
}

func (e *ProblemsError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "the file has %d %s; nothing was imported:", len(e.Problems), plural(len(e.Problems), "problem", "problems"))
	for _, p := range e.Problems {
		b.WriteString("\n  " + p.String())
	}
	return b.String()
}

// ErrNotEmpty is the answer to an import into a database with items.
var ErrNotEmpty = errors.New("the database already has items; the import only fills a database without items")

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// Import reads an import file from in and stores its items through im.
// With dryRun it only checks the file and prints what it would store; im
// may then be nil. A file with problems returns a *ProblemsError, and
// nothing is stored.
func Import(ctx context.Context, im Importer, in io.Reader, dryRun bool, out io.Writer) error {
	rows, problems, err := importcsv.Parse(in)
	if err != nil {
		return fmt.Errorf("reading the file: %w", err)
	}
	checked, problems := items.CheckImport(rows, problems)
	if len(problems) > 0 {
		return &ProblemsError{problems}
	}
	n := fmt.Sprintf("%d %s", checked.Len(), plural(checked.Len(), "item", "items"))
	if dryRun {
		return printValues(out, "The file holds "+n+". Nothing was imported (dry run).", checked.Values())
	}
	if err := im.Import(ctx, checked); err != nil {
		if errors.Is(err, items.ErrNotEmpty) {
			return ErrNotEmpty
		}
		return err
	}
	_, err = fmt.Fprintf(out, "Imported %s.\n", n)
	return err
}

// printValues prints head, then each kind of list value with its counts.
func printValues(out io.Writer, head string, v items.Values) error {
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, head)
	for _, kind := range []struct {
		name   string
		values []items.ValueCount
	}{{"owners", v.Owners}, {"categories", v.Categories}, {"tags", v.Tags}, {"locations", v.Locations}} {
		if len(kind.values) == 0 {
			fmt.Fprintf(w, "%s: none\n", kind.name)
			continue
		}
		fmt.Fprintf(w, "%s:\n", kind.name)
		for _, vc := range kind.values {
			fmt.Fprintf(w, "  %s\t%d\n", vc.Value, vc.Count)
		}
	}
	return w.Flush()
}
