package rogue_test

// Package dependency architecture test, instantiated from
// templates/arch_dep_test.go.tmpl (go-engineering-kit). It parses imports
// with go/parser and fails when an internal package imports a layer it is
// not allowed to import.

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// ----------------------------- CONFIG ---------------------------------------

const modulePath = "example.com/rogue"

const internalRoot = "internal"

var layerImports = map[string][]string{
	"domain":  {},
	"storage": {"domain"},
	"service": {"domain"},
	"cli":     {"domain", "service", "storage"},
}

var deniedInLayer = map[string][]string{
	"domain": {
		"database/sql",
		"net/http",
		"os/exec",
	},
}

// ----------------------------------------------------------------------------

func TestArchitectureInternalPackageDependencies(t *testing.T) {
	root := internalDir(t)
	fset := token.NewFileSet()
	importsByPkg := map[string]map[string]bool{}

	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".go") {
			return nil
		}
		file, perr := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if perr != nil {
			return perr
		}
		relDir, rerr := filepath.Rel(root, filepath.Dir(path))
		if rerr != nil {
			return rerr
		}
		pkg := filepath.ToSlash(relDir)
		if importsByPkg[pkg] == nil {
			importsByPkg[pkg] = map[string]bool{}
		}
		for _, spec := range file.Imports {
			ip, uerr := strconv.Unquote(spec.Path.Value)
			if uerr != nil {
				return uerr
			}
			importsByPkg[pkg][ip] = true
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}

	if len(importsByPkg) == 0 {
		t.Fatalf("no Go packages found under %s; check internalRoot", root)
	}

	for pkg, imports := range importsByPkg {
		allowed, ok := layerImports[pkg]
		if !ok {
			t.Errorf("package %s/%s is not listed in layerImports; declare its allowed imports", internalRoot, pkg)
			continue
		}
		for imp := range imports {
			assertImportAllowed(t, pkg, imp, allowed)
		}
	}
}

func assertImportAllowed(t *testing.T, pkg, imp string, allowed []string) {
	t.Helper()

	for _, prefix := range deniedInLayer[pkg] {
		if imp == prefix || strings.HasPrefix(imp, prefix+"/") {
			t.Errorf("%s/%s must not import %q (denied by deniedInLayer)", internalRoot, pkg, imp)
		}
	}

	internalPrefix := modulePath + "/" + internalRoot
	if imp != internalPrefix && !strings.HasPrefix(imp, internalPrefix+"/") {
		return // stdlib or third-party import
	}
	target := strings.TrimPrefix(imp, internalPrefix+"/")
	if target == pkg {
		return // same package or external _test package
	}
	if slices.Contains(allowed, target) {
		return
	}
	t.Errorf("%s/%s must not import %s/%s (allowed: %v)", internalRoot, pkg, internalRoot, target, allowed)
}

func internalDir(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	for {
		if _, statErr := os.Stat(filepath.Join(dir, "go.mod")); statErr == nil {
			root := filepath.Join(dir, internalRoot)
			if _, statErr := os.Stat(root); statErr != nil {
				t.Fatalf("internalRoot %q not found relative to %s", internalRoot, dir)
			}
			return root
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("go.mod not found above %s", dir)
		}
		dir = parent
	}
}
