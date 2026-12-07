// Package archtest checks the import rules between Depot's packages.
package archtest

import (
	"maps"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

const module = "github.com/cderici/depot"

type pkg struct {
	imports []string // direct imports
}

// listPackages runs go list over the module and returns packages keyed by
// their path relative to the module ("internal/store", "cmd/depot").
// Imports inside the module are relative too.
func listPackages(t *testing.T) map[string]pkg {
	t.Helper()
	out, err := exec.Command("go", "list", "-f",
		`{{.ImportPath}}|{{join .Imports ","}}`, module+"/...").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	pkgs := map[string]pkg{}
	for line := range strings.Lines(strings.TrimSpace(string(out))) {
		parts := strings.Split(strings.TrimSpace(line), "|")
		var p pkg
		for _, imp := range splitNonEmpty(parts[1]) {
			p.imports = append(p.imports, strings.TrimPrefix(imp, module+"/"))
		}
		pkgs[strings.TrimPrefix(parts[0], module+"/")] = p
	}
	return pkgs
}

func splitNonEmpty(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, ",")
}

// allowed lists every package with the packages of the module it may
// import directly, as the table in DESIGN.md says. A package missing
// from this map fails the test, so each new package gets a deliberate
// rule. cmd/depot wires everything together and may import anything.
var allowed = map[string][]string{
	"cmd/depot":          nil,
	"internal/archtest":  {},
	"internal/fold":      {},
	"internal/photos":    {},
	"internal/config":    {},
	"internal/clock":     {},
	"web":                {},
	"deploy":             {},
	"internal/items":     {"internal/fold", "internal/clock"},
	"internal/auth":      {"internal/fold", "internal/clock"},
	"internal/importcsv": {"internal/items"},
	"internal/store":     {"internal/items", "internal/auth", "internal/fold", "internal/clock"},
	// storetest gives tests a database; only test files may import it.
	"internal/store/storetest": {"internal/store"},
	"internal/server":          {"internal/items", "internal/auth", "internal/photos", "internal/config", "web"},
	"internal/admin":           {"internal/items", "internal/auth", "internal/importcsv"},
}

// database lists import path roots of database access. Only the store
// and its test helper may import them; go-webauthn reaches
// database/sql/driver through a dependency, so the rule covers direct
// imports.
var database = []string{"database/sql", "github.com/jackc/pgx"}

var databaseAllowed = []string{"internal/store", "internal/store/storetest"}

// core packages hold the rules and must not reach HTTP either.
var core = []string{"internal/items", "internal/auth", "internal/fold", "internal/photos"}

func hasRoot(path, root string) bool {
	return path == root || strings.HasPrefix(path, root+"/")
}

func isModule(path string) bool {
	_, ok := allowed[path]
	return ok || strings.HasPrefix(path, "internal/") || strings.HasPrefix(path, "cmd/") || path == "web"
}

// rules checks pkgs against the rules of the design and returns the
// violations, sorted.
func rules(pkgs map[string]pkg) []string {
	var bad []string
	for _, path := range slices.Sorted(maps.Keys(pkgs)) {
		ok, known := allowed[path]
		if !known {
			bad = append(bad, "unknown package "+path)
			continue
		}
		for _, imp := range pkgs[path].imports {
			switch {
			case imp == "internal/store/storetest":
				bad = append(bad, path+" imports "+imp+" outside tests")
			case path != "cmd/depot" && isModule(imp) && !slices.Contains(ok, imp):
				bad = append(bad, path+" imports "+imp)
			}
			for _, root := range database {
				if hasRoot(imp, root) && !slices.Contains(databaseAllowed, path) {
					bad = append(bad, path+" imports "+imp)
				}
			}
			if slices.Contains(core, path) && hasRoot(imp, "net/http") {
				bad = append(bad, path+" imports "+imp)
			}
		}
	}
	slices.Sort(bad)
	return bad
}

func TestImportRules(t *testing.T) {
	pkgs := listPackages(t)
	for _, want := range []string{"internal/archtest", "internal/fold", "internal/items"} {
		if _, ok := pkgs[want]; !ok {
			t.Fatalf("go list did not report %s; got %v", want, slices.Sorted(maps.Keys(pkgs)))
		}
	}
	if bad := rules(pkgs); len(bad) > 0 {
		t.Fatalf("import rule violations:\n%s", strings.Join(bad, "\n"))
	}
}

// TestRulesCatchViolations feeds rules a hand-made package graph that
// breaks every rule once, so a rule that silently stops working fails here.
func TestRulesCatchViolations(t *testing.T) {
	pkgs := map[string]pkg{
		"internal/items":     {imports: []string{"net/http", "net/http/httptest", "internal/store", "internal/fold"}},
		"internal/auth":      {imports: []string{"database/sql/driver", "internal/items"}},
		"internal/fold":      {imports: []string{"github.com/jackc/pgx/v5", "internal/clock"}},
		"internal/photos":    {imports: []string{"image/jpeg"}},
		"internal/importcsv": {imports: []string{"internal/items", "internal/fold"}},
		"internal/store":     {imports: []string{"internal/items", "github.com/jackc/pgx/v5", "internal/server"}},
		"internal/server":    {imports: []string{"internal/items", "net/http", "database/sql", "internal/clock"}},
		"internal/admin":     {imports: []string{"internal/importcsv", "database/sql/driver", "internal/store/storetest"}},
		"web":                {imports: []string{"embed", "internal/config"}},
		"internal/extra":     {},
		"cmd/depot":          {imports: []string{"internal/server", "internal/store", "github.com/jackc/pgx/v5", "internal/store/storetest"}},
	}
	want := []string{
		"cmd/depot imports github.com/jackc/pgx/v5",
		"cmd/depot imports internal/store/storetest outside tests",
		"internal/admin imports database/sql/driver",
		"internal/admin imports internal/store/storetest outside tests",
		"internal/auth imports database/sql/driver",
		"internal/auth imports internal/items",
		"internal/fold imports github.com/jackc/pgx/v5",
		"internal/fold imports internal/clock",
		"internal/importcsv imports internal/fold",
		"internal/items imports internal/store",
		"internal/items imports net/http",
		"internal/items imports net/http/httptest",
		"internal/server imports database/sql",
		"internal/server imports internal/clock",
		"internal/store imports internal/server",
		"unknown package internal/extra",
		"web imports internal/config",
	}
	if got := rules(pkgs); !slices.Equal(got, want) {
		t.Fatalf("violations:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if got := rules(map[string]pkg{"internal/fold": {}}); len(got) != 0 {
		t.Fatalf("missing packages must be skipped, got %v", got)
	}
}
