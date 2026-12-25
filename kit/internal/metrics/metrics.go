// Package metrics collects structural design telemetry (--design-metrics):
// per-package implementation size, exported API surface, fan-in/fan-out, and
// the longest functions across the selected modules.
package metrics

import (
	"go/ast"
	"go/build"
	"go/parser"
	"go/scanner"
	"go/token"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"go-engineering-kit/kit/internal/modules"
	"go-engineering-kit/kit/internal/report"
)

// topFunctionsKept caps the longest-functions list.
const topFunctionsKept = 5

// pkgAccum accumulates raw per-package counters before fan resolution.
type pkgAccum struct {
	relDir   string
	files    int
	implLOC  int
	exported int
	maxIface int
	imports  map[string]bool
	fns      []report.FunctionMetric
	fanOut   int
}

// Collect walks every selected module and computes design metrics. On
// success it never returns a nil DesignMetrics: empty runs yield empty
// (non-nil) slices; on error it returns (nil, err).
func Collect(mods []modules.Module, tags []string) (*report.DesignMetrics, error) {
	dm := &report.DesignMetrics{
		Packages:     []report.PackageMetrics{},
		TopFunctions: []report.FunctionMetric{},
	}
	var top []report.FunctionMetric
	for _, m := range mods {
		pkgs, fns, err := collectModule(m, tags)
		if err != nil {
			return nil, err
		}
		dm.Packages = append(dm.Packages, pkgs...)
		top = append(top, fns...)
	}
	sortPackages(dm.Packages)
	dm.TopFunctions = topFunctions(top)
	return dm, nil
}

// collectModule walks one module directory and returns its package metrics
// (fan-in/out resolved) and its candidate top functions.
func collectModule(m modules.Module, tags []string) ([]report.PackageMetrics, []report.FunctionMetric, error) {
	bctx := build.Default
	bctx.BuildTags = tags
	bctx.Dir = m.AbsDir
	fset := token.NewFileSet()
	acc := map[string]*pkgAccum{}
	err := filepath.WalkDir(m.AbsDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !d.IsDir() {
			return nil
		}
		if path != m.AbsDir {
			if modules.IsSkipDir(d.Name()) {
				return filepath.SkipDir
			}
			// Nested modules belong to their own entry in mods, not this one.
			if _, statErr := os.Stat(filepath.Join(path, "go.mod")); statErr == nil {
				return filepath.SkipDir
			}
		}
		rel, relErr := filepath.Rel(m.AbsDir, path)
		if relErr != nil {
			return relErr
		}
		return collectDir(&bctx, m, fset, path, filepath.ToSlash(rel), acc)
	})
	if err != nil {
		return nil, nil, err
	}
	pkgs, fns := finalize(m, acc)
	return pkgs, fns, nil
}

// collectDir parses every selectable .go file in one package directory and
// folds its counters into acc.
func collectDir(bctx *build.Context, m modules.Module, fset *token.FileSet, dir, relDir string, acc map[string]*pkgAccum) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var a *pkgAccum
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		match, matchErr := bctx.MatchFile(dir, name)
		if matchErr != nil {
			return matchErr
		}
		if !match {
			continue
		}
		path := filepath.Join(dir, name)
		src, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		f, parseErr := parser.ParseFile(fset, path, src, parser.ParseComments|parser.SkipObjectResolution)
		if parseErr != nil {
			return parseErr
		}
		if ast.IsGenerated(f) {
			continue
		}
		if a == nil {
			a = &pkgAccum{relDir: relDir, imports: map[string]bool{}}
			acc[relDir] = a
		}
		a.files++
		a.implLOC += implLOC(src)
		a.exported += exportedSymbols(f)
		if im := maxInterfaceMethods(f); im > a.maxIface {
			a.maxIface = im
		}
		collectImports(f, a)
		collectFuncs(f, fset, m, path, a)
	}
	return nil
}

// collectImports records the file's import paths for fan-in/out resolution.
func collectImports(f *ast.File, a *pkgAccum) {
	for _, imp := range f.Imports {
		v := imp.Path.Value
		// Import path literals are always quoted strings.
		if len(v) >= 2 {
			a.imports[v[1:len(v)-1]] = true
		}
	}
}

// collectFuncs appends every non-test, non-generated function body of the
// file as a candidate top function.
func collectFuncs(f *ast.File, fset *token.FileSet, m modules.Module, path string, a *pkgAccum) {
	fileRel, err := filepath.Rel(m.AbsDir, path)
	if err != nil {
		return
	}
	file := filepath.ToSlash(fileRel)
	if m.RelDir != "." {
		file = m.RelDir + "/" + file
	}
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		start := fset.Position(fn.Pos()).Line
		end := fset.Position(fn.End()).Line
		a.fns = append(a.fns, report.FunctionMetric{
			Module: m.RelDir,
			File:   file,
			Line:   start,
			Name:   funcName(fn),
			Lines:  end - start + 1,
		})
	}
}

// funcName renders a function name, qualifying methods by their receiver.
// Generic receivers keep their type parameters ((*Box[T]).Get) so methods
// on generic types do not all collapse to the same display name.
func funcName(fn *ast.FuncDecl) string {
	if fn.Recv == nil || len(fn.Recv.List) == 0 {
		return fn.Name.Name
	}
	return "(" + receiverType(fn.Recv.List[0].Type) + ")." + fn.Name.Name
}

// receiverType renders a receiver type expression: plain, pointer, or
// generic (IndexExpr/IndexListExpr) forms. Receiver type parameters are
// always simple identifiers, so unhandled shapes fall back to "Recv".
func receiverType(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.StarExpr:
		return "*" + receiverType(t.X)
	case *ast.Ident:
		return t.Name
	case *ast.IndexExpr:
		return receiverType(t.X) + "[" + typeArg(t.Index) + "]"
	case *ast.IndexListExpr:
		args := make([]string, len(t.Indices))
		for i, ix := range t.Indices {
			args[i] = typeArg(ix)
		}
		return receiverType(t.X) + "[" + strings.Join(args, ", ") + "]"
	default:
		return "Recv"
	}
}

func typeArg(e ast.Expr) string {
	if id, ok := e.(*ast.Ident); ok {
		return id.Name
	}
	return receiverType(e)
}

// exportedSymbols counts exported top-level funcs, methods, types, and
// const/var value names in one file.
func exportedSymbols(f *ast.File) int {
	n := 0
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			if ast.IsExported(d.Name.Name) {
				n++
			}
		case *ast.GenDecl:
			n += exportedSpecNames(d)
		}
	}
	return n
}

// exportedSpecNames counts exported names in one type/const/var declaration.
func exportedSpecNames(d *ast.GenDecl) int {
	n := 0
	for _, spec := range d.Specs {
		switch spec := spec.(type) {
		case *ast.TypeSpec:
			if ast.IsExported(spec.Name.Name) {
				n++
			}
		case *ast.ValueSpec:
			for _, id := range spec.Names {
				if ast.IsExported(id.Name) {
					n++
				}
			}
		}
	}
	return n
}

// maxInterfaceMethods returns the widest explicit method set across the
// file's top-level interfaces (embedded interfaces contribute nothing).
func maxInterfaceMethods(f *ast.File) int {
	best := 0
	for _, d := range f.Decls {
		gd, ok := d.(*ast.GenDecl)
		if !ok || gd.Tok != token.TYPE {
			continue
		}
		for _, spec := range gd.Specs {
			ts, ok := spec.(*ast.TypeSpec)
			if !ok {
				continue
			}
			iface, ok := ts.Type.(*ast.InterfaceType)
			if !ok {
				continue
			}
			if n := explicitMethods(iface); n > best {
				best = n
			}
		}
	}
	return best
}

// explicitMethods sums explicit (named) method specs of one interface.
func explicitMethods(iface *ast.InterfaceType) int {
	n := 0
	for _, field := range iface.Methods.List {
		if _, ok := field.Type.(*ast.FuncType); ok {
			n += len(field.Names)
		}
	}
	return n
}

// implLOC counts non-empty, non-comment-only physical lines. Synthetic
// end-of-statement semicolons (lit "\n") carry no text and are skipped;
// interior lines of multi-line tokens (raw strings) count only when they
// hold text.
func implLOC(src []byte) int {
	fset := token.NewFileSet()
	file := fset.AddFile("", fset.Base(), len(src))
	var s scanner.Scanner
	// Lex errors (e.g. bad UTF-8) are ignored: parsing already validates.
	s.Init(file, src, nil, scanner.ScanComments)
	lines := strings.Split(string(src), "\n")
	marked := map[int]bool{}
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			break
		}
		if tok == token.COMMENT || (tok == token.SEMICOLON && lit == "\n") {
			continue
		}
		start := file.Position(pos).Line
		end := file.Position(file.Pos(file.Offset(pos) + len(lit))).Line
		for ln := start; ln <= end && ln <= len(lines); ln++ {
			if ln > start && strings.TrimSpace(lines[ln-1]) == "" {
				continue
			}
			marked[ln] = true
		}
	}
	return len(marked)
}

// finalize resolves intra-module fan-in/fan-out and assembles the module's
// sorted package metrics and function candidates.
func finalize(m modules.Module, acc map[string]*pkgAccum) ([]report.PackageMetrics, []report.FunctionMetric) {
	paths := make(map[string]bool, len(acc))
	for rel := range acc {
		paths[pkgImportPath(m, rel)] = true
	}
	fanIn := make(map[string]int, len(acc))
	var fns []report.FunctionMetric
	for _, a := range acc {
		own := pkgImportPath(m, a.relDir)
		for imp := range a.imports {
			// Only unique imports of packages inside this same module count.
			if imp == own || !paths[imp] {
				continue
			}
			fanIn[imp]++
			a.fanOut++
		}
		fns = append(fns, a.fns...)
	}
	pkgs := make([]report.PackageMetrics, 0, len(acc))
	for _, a := range acc {
		pkgs = append(pkgs, report.PackageMetrics{
			Package:             a.relDir,
			Module:              m.RelDir,
			Files:               a.files,
			ImplLOC:             a.implLOC,
			ExportedSymbols:     a.exported,
			DepthRatio:          depthRatio(a.implLOC, a.exported),
			InternalFanIn:       fanIn[pkgImportPath(m, a.relDir)],
			InternalFanOut:      a.fanOut,
			MaxInterfaceMethods: a.maxIface,
		})
	}
	return pkgs, fns
}

// pkgImportPath maps a package's module-relative directory to its import
// path within the module.
func pkgImportPath(m modules.Module, relDir string) string {
	if relDir == "." {
		return m.ModulePath
	}
	return m.ModulePath + "/" + relDir
}

// depthRatio is impl LOC per exported symbol, rounded to one decimal.
func depthRatio(implLOC, exported int) float64 {
	divisor := exported
	if divisor < 1 {
		divisor = 1
	}
	return math.Round(float64(implLOC)/float64(divisor)*10) / 10
}

func sortPackages(pkgs []report.PackageMetrics) {
	sort.Slice(pkgs, func(i, j int) bool {
		if pkgs[i].Module != pkgs[j].Module {
			return pkgs[i].Module < pkgs[j].Module
		}
		return pkgs[i].Package < pkgs[j].Package
	})
}

// topFunctions sorts candidates (Lines desc, then position) and keeps the
// longest topFunctionsKept; the result is always non-nil.
func topFunctions(fns []report.FunctionMetric) []report.FunctionMetric {
	out := make([]report.FunctionMetric, len(fns))
	copy(out, fns)
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Lines != b.Lines {
			return a.Lines > b.Lines
		}
		if a.Module != b.Module {
			return a.Module < b.Module
		}
		if a.File != b.File {
			return a.File < b.File
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Name < b.Name
	})
	if len(out) > topFunctionsKept {
		out = out[:topFunctionsKept]
	}
	return out
}
