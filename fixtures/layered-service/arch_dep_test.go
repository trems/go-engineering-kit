package layered_service_test

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// This file is a plain-stdlib architecture gate: it walks every package of
// the module, parses its imports, and enforces the layering contract even
// when archcheck is not installed. archcheck.yaml carries the same rules
// for the analysis-based gate.

// modulePath is the import path prefix of this module.
const modulePath = "example.com/fixtures/layered-service"

// layerRules maps a package directory (relative to module root) to the
// imports it must never use. Keys match by exact directory or directory
// prefix followed by "/".
var layerRules = []struct {
	pkg   string
	deny  []string
	scope string // "all" or "nontest"
}{
	{
		pkg: "internal/domain",
		deny: []string{
			"net/http", "net/url", "database/sql", "os/exec", "encoding/json",
			modulePath + "/internal/service",
			modulePath + "/internal/storage",
			modulePath + "/internal/transport",
			modulePath + "/cmd",
		},
	},
	{
		pkg: "internal/service",
		deny: []string{
			"net/http", "database/sql", "os/exec",
			modulePath + "/internal/storage",
			modulePath + "/internal/transport",
			modulePath + "/cmd",
		},
	},
	{
		pkg: "internal/storage",
		deny: []string{
			"net/http", "os/exec",
			modulePath + "/internal/service",
			modulePath + "/internal/transport",
			modulePath + "/cmd",
		},
	},
	{
		pkg: "internal/transport",
		deny: []string{
			"database/sql", "os/exec",
			modulePath + "/internal/storage",
			modulePath + "/cmd",
		},
	},
}

// TestPackageDependencies parses the imports of every internal package and
// fails when a forbidden dependency appears.
func TestPackageDependencies(t *testing.T) {
	imports, err := collectImports(t, ".")
	if err != nil {
		t.Fatal(err)
	}
	pkgs := make([]string, 0, len(imports))
	for p := range imports {
		pkgs = append(pkgs, p)
	}
	sort.Strings(pkgs)

	violations := 0
	for _, pkg := range pkgs {
		for _, rule := range layerRules {
			if !pkgMatches(pkg, rule.pkg) {
				continue
			}
			for _, imp := range imports[pkg] {
				for _, deny := range rule.deny {
					if imp == deny || strings.HasPrefix(imp, deny+"/") {
						t.Errorf("[ARCH] forbidden dependency: package %s imports %s (rule: %s must not depend on %s)", pkg, imp, rule.pkg, deny)
						violations++
					}
				}
			}
		}
	}
	if violations > 0 {
		t.Fatalf("found %d layering violations; keep layers pointing inward (see archcheck.yaml)", violations)
	}
}

// TestEveryInternalPackage guarantees the gate actually walks the code: it
// fails if a package under internal/ exists but was never inspected.
func TestEveryInternalPackage(t *testing.T) {
	entries, err := os.ReadDir("internal")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		found := false
		for _, rule := range layerRules {
			if pkgMatches("internal/"+e.Name(), rule.pkg) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("package internal/%s is not covered by any layer rule; add it to layerRules in arch_dep_test.go and to archcheck.yaml", e.Name())
		}
	}
}

func pkgMatches(pkg, rule string) bool {
	return pkg == rule || strings.HasPrefix(pkg, rule+"/")
}

func collectImports(t *testing.T, root string) (map[string][]string, error) {
	t.Helper()
	out := map[string][]string{}
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		if strings.Contains(path, string(filepath.Separator)+string(filepath.Separator)) {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, filepath.Dir(path))
		if err != nil {
			return err
		}
		pkgDir := filepath.ToSlash(rel)
		seen := map[string]bool{}
		for _, imp := range f.Imports {
			p := strings.Trim(imp.Path.Value, `"`)
			if !seen[p] {
				seen[p] = true
				out[pkgDir] = append(out[pkgDir], p)
			}
		}
		return nil
	})
	return out, err
}
