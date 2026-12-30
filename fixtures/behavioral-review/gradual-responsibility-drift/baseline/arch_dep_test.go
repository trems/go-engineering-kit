package main_test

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

const modulePath = "example.com/renewals"

const internalRoot = "internal"

var layerImports = map[string][]string{
	"domain":    {},
	"storage":   {"domain"},
	"billing":   {"domain"},
	"notify":    {"domain"},
	"audit":     {"domain"},
	"metrics":   {},
	"health":    {},
	"scheduler": {},
	"dunning":   {"domain"},
	"renewal":   {"domain"},
	"app":       {"audit", "billing", "domain", "dunning", "health", "metrics", "notify", "renewal", "scheduler", "storage"},
}

var deniedInLayer = map[string][]string{
	"domain": {
		"database/sql",
		"net/http",
		"os/exec",
	},
}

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
		t.Fatalf("no Go packages found under %s", root)
	}

	for pkg, imports := range importsByPkg {
		allowed, ok := layerImports[pkg]
		if !ok {
			t.Errorf("package %s/%s is not listed in layerImports", internalRoot, pkg)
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
			t.Errorf("%s/%s must not import %q", internalRoot, pkg, imp)
		}
	}

	internalPrefix := modulePath + "/" + internalRoot
	if imp != internalPrefix && !strings.HasPrefix(imp, internalPrefix+"/") {
		return
	}
	target := strings.TrimPrefix(imp, internalPrefix+"/")
	if target == pkg {
		return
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
