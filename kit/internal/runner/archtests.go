package runner

import (
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/trems/go-engineering-kit/kit/internal/modules"
)

// archTestNameRe mirrors the go test -run pattern used for architecture
// tests: unanchored match against the test function name.
var archTestNameRe = regexp.MustCompile(archTestPattern)

// FindArchTestPackages walks modDir (skipping .git/vendor/testdata/
// node_modules and nested modules) and returns sorted go test package
// patterns (".", "./internal/arch", ...) of packages declaring a top-level
// func Test...(*testing.T) whose name matches archTestPattern. Only files
// matching the given build tags (empty = default build) are considered.
func FindArchTestPackages(modDir string, tags []string) ([]string, error) {
	bctx := build.Default
	bctx.BuildTags = tags
	bctx.Dir = modDir
	seen := map[string]bool{}
	var pkgs []string
	err := filepath.WalkDir(modDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if path != modDir && (modules.IsSkipDir(d.Name()) || hasOwnGoMod(path)) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		match, err := bctx.MatchFile(filepath.Dir(path), filepath.Base(path))
		if err != nil {
			return err
		}
		if !match {
			return nil
		}
		ok, err := fileHasArchTest(path)
		if err != nil {
			return err
		}
		if !ok {
			return nil
		}
		rel, err := filepath.Rel(modDir, filepath.Dir(path))
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		pkg := "."
		if rel != "." {
			pkg = "./" + strings.TrimPrefix(rel, "./")
		}
		if !seen[pkg] {
			seen[pkg] = true
			pkgs = append(pkgs, pkg)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(pkgs)
	return pkgs, nil
}

func hasOwnGoMod(dir string) bool {
	fi, err := os.Stat(filepath.Join(dir, "go.mod"))
	return err == nil && !fi.IsDir()
}

// fileHasArchTest parses a test file and reports whether it declares a
// top-level arch test function.
func fileHasArchTest(path string) (bool, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
	if err != nil {
		return false, fmt.Errorf("parse %s: %w", path, err)
	}
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil {
			continue
		}
		if !strings.HasPrefix(fn.Name.Name, "Test") || !archTestNameRe.MatchString(fn.Name.Name) {
			continue
		}
		if isTestingTSignature(f, fn) {
			return true, nil
		}
	}
	return false, nil
}

func isTestingTSignature(f *ast.File, fn *ast.FuncDecl) bool {
	if fn.Type.Results != nil && len(fn.Type.Results.List) > 0 {
		return false
	}
	if fn.Type.Params == nil || fn.Type.Params.NumFields() != 1 {
		return false
	}
	star, ok := fn.Type.Params.List[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	sel, ok := star.X.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "T" {
		return false
	}
	ident, ok := sel.X.(*ast.Ident)
	if !ok {
		return false
	}
	// Resolve the selector's package through the file's imports so a local
	// package aliasing "testing" cannot fake the signature.
	for _, imp := range f.Imports {
		if strings.Trim(imp.Path.Value, `"`) != "testing" {
			continue
		}
		name := "testing"
		if imp.Name != nil {
			name = imp.Name.Name
		}
		if name == ident.Name {
			return true
		}
	}
	return false
}
