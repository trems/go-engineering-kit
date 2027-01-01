package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/trems/go-engineering-kit/internal/pathmatch"
)

const digestPrefixLen = 12

type inventoryOptions struct {
	IncludeGenerated bool
	Excludes         []string
	ReturnFields     bool
}

type declarationRecord struct {
	Name    string   `json:"name"`
	File    string   `json:"file"`
	Calls   []string `json:"calls"`
	Writes  []string `json:"writes"`
	Returns []string `json:"returns,omitempty"`
}

type packageRecord struct {
	ID        string              `json:"id"`
	Path      string              `json:"path"`
	Imports   []string            `json:"imports"`
	Functions []declarationRecord `json:"functions"`
	Methods   []declarationRecord `json:"methods"`
}

type inventory struct {
	Module           string          `json:"module"`
	Digest           string          `json:"digest"`
	Packages         []packageRecord `json:"packages"`
	includeGenerated bool
	excludeCount     int
	returnFields     bool
}

type declBuilder struct {
	name    string
	file    string
	calls   map[string]struct{}
	writes  map[string]struct{}
	returns map[string]struct{}
}

type pkgBuilder struct {
	imports   map[string]struct{}
	functions []declBuilder
	methods   []declBuilder
}

func safeText(value string) bool {
	for _, r := range value {
		if r < 0x20 || r == 0x7f || r == '\u2028' || r == '\u2029' || unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func cleanErr(err error) error {
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		return pathErr.Err
	}
	return err
}

func displayPath(path string) string {
	cleaned := filepath.Clean(path)
	if !filepath.IsAbs(cleaned) {
		return filepath.ToSlash(cleaned)
	}
	base := filepath.Base(cleaned)
	if base == "." || filepath.IsAbs(base) {
		return "."
	}
	return base
}

func readModulePath(root string) (string, error) {
	goMod := filepath.Join(root, "go.mod")
	fi, err := os.Lstat(goMod)
	if err != nil {
		return "", fmt.Errorf("stat go.mod: %w", cleanErr(err))
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("go.mod must not be a symlink")
	}
	if !fi.Mode().IsRegular() {
		return "", errors.New("go.mod must be a regular file")
	}
	data, err := os.ReadFile(goMod)
	if err != nil {
		return "", fmt.Errorf("read go.mod: %w", cleanErr(err))
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[0] != "module" {
			continue
		}
		mod := fields[1]
		if strings.HasPrefix(mod, `"`) || strings.HasPrefix(mod, "`") {
			if unquoted, err := strconv.Unquote(mod); err == nil {
				mod = unquoted
			}
		}
		if mod != "" {
			return mod, nil
		}
	}
	return "", errors.New("go.mod has no module directive")
}

func relativePath(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "" {
		return "."
	}
	return filepath.ToSlash(rel)
}

func validateExclude(pattern string) error {
	if pattern == "" {
		return errors.New("invalid -exclude: pattern must not be empty")
	}
	if strings.Contains(pattern, "\\") {
		return errors.New("invalid -exclude: backslash is not allowed")
	}
	if strings.HasPrefix(pattern, "/") || (len(pattern) >= 2 && pattern[1] == ':') {
		return errors.New("invalid -exclude: absolute pattern is not allowed, use module-relative path")
	}
	if !safeText(pattern) {
		return errors.New("invalid -exclude: control character is not allowed")
	}
	for _, segment := range strings.Split(pattern, "/") {
		if segment == "" {
			return errors.New("invalid -exclude: empty path segment")
		}
		if segment == "." || segment == ".." {
			return errors.New("invalid -exclude: parent or dot segment is not allowed")
		}
		if segment == "**" {
			continue
		}
		if err := pathmatch.ValidateSegment(segment); err != nil {
			return errors.New("invalid -exclude: malformed glob")
		}
	}
	return nil
}

func validateExcludes(patterns []string) error {
	for _, pattern := range patterns {
		if err := validateExclude(pattern); err != nil {
			return err
		}
	}
	return nil
}

func excludedPath(patterns []string, rel string) bool {
	for _, pattern := range patterns {
		if pathmatch.MatchRelative(pattern, rel) {
			return true
		}
	}
	return false
}

func collectInventory(dir string, opts inventoryOptions) (*inventory, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New("directory is required")
	}
	if err := validateExcludes(opts.Excludes); err != nil {
		return nil, err
	}
	root, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("resolve target directory %q: %w", displayPath(dir), cleanErr(err))
	}
	fi, err := os.Lstat(root)
	if err != nil {
		return nil, fmt.Errorf("stat target directory %q: %w", displayPath(root), cleanErr(err))
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return nil, errors.New("target must be a real directory, not a symlink or file")
	}
	module, err := readModulePath(root)
	if err != nil {
		return nil, err
	}
	builders := map[string]*pkgBuilder{}
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		return walkEntry(root, path, entry, walkErr, module, builders, opts)
	})
	if err != nil {
		return nil, err
	}
	return finalizeInventory(module, builders, opts)
}

func walkEntry(root, path string, entry fs.DirEntry, walkErr error, module string, builders map[string]*pkgBuilder, opts inventoryOptions) error {
	if path == root {
		if walkErr != nil {
			return fmt.Errorf("read target directory %q: %w", displayPath(root), cleanErr(walkErr))
		}
		return nil
	}
	rel := relativePath(root, path)
	if !safeText(rel) {
		return fmt.Errorf("unsafe path %q", rel)
	}
	if excludedPath(opts.Excludes, rel) {
		if entry != nil && entry.IsDir() {
			return filepath.SkipDir
		}
		return nil
	}
	if walkErr != nil {
		return fmt.Errorf("read %q: %w", rel, cleanErr(walkErr))
	}
	if entry.Type()&os.ModeSymlink != 0 {
		return nil
	}
	if entry.IsDir() {
		return handleDir(root, path, entry.Name())
	}
	return handleFile(root, path, rel, entry, module, builders, opts)
}

func handleDir(root, path, name string) error {
	if name == "vendor" || name == "testdata" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
		return filepath.SkipDir
	}
	goMod := filepath.Join(path, "go.mod")
	if _, err := os.Lstat(goMod); err == nil {
		return filepath.SkipDir
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("stat %q: %w", relativePath(root, goMod), cleanErr(err))
	}
	return nil
}

func handleFile(root, path, rel string, entry fs.DirEntry, module string, builders map[string]*pkgBuilder, opts inventoryOptions) error {
	name := entry.Name()
	if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || !strings.HasSuffix(name, ".go") {
		return nil
	}
	info, err := entry.Info()
	if err != nil {
		return fmt.Errorf("stat %q: %w", rel, cleanErr(err))
	}
	if !info.Mode().IsRegular() {
		return nil
	}
	pkgPath := relativePath(root, filepath.Dir(path))
	return addFile(root, path, module, pkgPath, builders, opts)
}

func addFile(root, fullPath, module, pkgPath string, builders map[string]*pkgBuilder, opts inventoryOptions) error {
	rel := relativePath(root, fullPath)
	src, err := os.ReadFile(fullPath)
	if err != nil {
		return fmt.Errorf("read %q: %w", rel, cleanErr(err))
	}
	file, err := parser.ParseFile(token.NewFileSet(), rel, src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		if !opts.IncludeGenerated && file != nil && ast.IsGenerated(file) {
			return nil
		}
		var list scanner.ErrorList
		if errors.As(err, &list) && len(list) > 0 {
			return fmt.Errorf("parse %q:%d:%d", rel, list[0].Pos.Line, list[0].Pos.Column)
		}
		return fmt.Errorf("parse %q", rel)
	}
	if !opts.IncludeGenerated && ast.IsGenerated(file) {
		return nil
	}
	builder := builders[pkgPath]
	if builder == nil {
		builder = &pkgBuilder{imports: map[string]struct{}{}}
		builders[pkgPath] = builder
	}
	if err := builder.addImports(file, rel, module); err != nil {
		return err
	}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok {
			continue
		}
		record := newDeclBuilder(fn, rel, opts.ReturnFields)
		if fn.Body != nil {
			collectBody(&record, fn.Body, opts.ReturnFields)
		}
		if fn.Recv != nil && len(fn.Recv.List) > 0 {
			builder.methods = append(builder.methods, record)
		} else {
			builder.functions = append(builder.functions, record)
		}
	}
	return nil
}

func (b *pkgBuilder) addImports(file *ast.File, rel, module string) error {
	for _, spec := range file.Imports {
		importPath, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			return fmt.Errorf("parse %q: invalid import path", rel)
		}
		if !safeText(importPath) {
			return fmt.Errorf("parse %q: unsafe import path", rel)
		}
		switch {
		case importPath == module:
			b.imports["."] = struct{}{}
		case strings.HasPrefix(importPath, module+"/"):
			suffix := strings.TrimPrefix(importPath, module+"/")
			if !validLocalSuffix(suffix) {
				return fmt.Errorf("parse %q: invalid local import path", rel)
			}
			b.imports[suffix] = struct{}{}
		}
	}
	return nil
}

func validLocalSuffix(suffix string) bool {
	return suffix != "" && fs.ValidPath(suffix) && !strings.Contains(suffix, "\\") && !strings.Contains(suffix, ":")
}

func newDeclBuilder(fn *ast.FuncDecl, rel string, withReturns bool) declBuilder {
	record := declBuilder{
		name:   fn.Name.Name,
		file:   rel,
		calls:  map[string]struct{}{},
		writes: map[string]struct{}{},
	}
	if withReturns {
		record.returns = map[string]struct{}{}
	}
	if fn.Recv != nil && len(fn.Recv.List) > 0 {
		recv := exprPath(fn.Recv.List[0].Type)
		if recv == "" {
			recv = "?"
		}
		if strings.HasPrefix(recv, "*") {
			recv = "(" + recv + ")"
		}
		record.name = recv + "." + record.name
	}
	return record
}

func collectBody(record *declBuilder, body *ast.BlockStmt, withReturns bool) {
	ast.Inspect(body, func(node ast.Node) bool {
		switch x := node.(type) {
		case *ast.CallExpr:
			if call := exprPath(x.Fun); call != "" {
				record.calls[call] = struct{}{}
			}
		case *ast.AssignStmt:
			for _, lhs := range x.Lhs {
				if write, ok := writeTarget(lhs); ok && write != "" {
					record.writes[write] = struct{}{}
				}
			}
		case *ast.IncDecStmt:
			if write, ok := writeTarget(x.X); ok && write != "" {
				record.writes[write] = struct{}{}
			}
		case *ast.ReturnStmt:
			if withReturns {
				collectReturnFields(record, x)
			}
		}
		return true
	})
}

func collectReturnFields(record *declBuilder, ret *ast.ReturnStmt) {
	for _, result := range ret.Results {
		lit, ok := result.(*ast.CompositeLit)
		if !ok {
			continue
		}
		switch lit.Type.(type) {
		case *ast.MapType, *ast.ArrayType:
			continue
		}
		for _, elt := range lit.Elts {
			kv, ok := elt.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			if key, ok := kv.Key.(*ast.Ident); ok {
				record.returns[key.Name] = struct{}{}
			}
		}
	}
}

func exprPath(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.StarExpr:
		if base := exprPath(e.X); base != "" {
			return "*" + base
		}
	case *ast.SelectorExpr:
		if base := exprPath(e.X); base != "" {
			return base + "." + e.Sel.Name
		}
	case *ast.IndexExpr:
		if base := exprPath(e.X); base != "" {
			return base + "[]"
		}
	case *ast.IndexListExpr:
		if base := exprPath(e.X); base != "" {
			return base + "[]"
		}
	case *ast.ParenExpr:
		return exprPath(e.X)
	case *ast.CallExpr:
		if base := exprPath(e.Fun); base != "" {
			return base + "()"
		}
	}
	return ""
}

func writeTarget(expr ast.Expr) (string, bool) {
	switch e := expr.(type) {
	case *ast.SelectorExpr:
		base := exprPath(e.X)
		if base == "" {
			return e.Sel.Name, true
		}
		return base + "." + e.Sel.Name, true
	case *ast.IndexExpr:
		base, field := writeTarget(e.X)
		if base == "" {
			return "", field
		}
		return base + "[]", field
	case *ast.IndexListExpr:
		base, field := writeTarget(e.X)
		if base == "" {
			return "", field
		}
		return base + "[]", field
	case *ast.ParenExpr:
		return writeTarget(e.X)
	case *ast.StarExpr:
		return writeTarget(e.X)
	}
	return "", false
}

func sortedSet(values map[string]struct{}) []string {
	out := make([]string, 0, len(values))
	for value := range values {
		out = append(out, value)
	}
	sort.Strings(out)
	return out
}

func finalizeDecls(values []declBuilder) []declarationRecord {
	records := make([]declarationRecord, 0, len(values))
	for _, value := range values {
		records = append(records, declarationRecord{
			Name:    value.name,
			File:    value.file,
			Calls:   sortedSet(value.calls),
			Writes:  sortedSet(value.writes),
			Returns: sortedSet(value.returns),
		})
	}
	return records
}

func finalizeInventory(module string, builders map[string]*pkgBuilder, opts inventoryOptions) (*inventory, error) {
	paths := make([]string, 0, len(builders))
	for path := range builders {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	if len(paths) == 0 {
		return nil, errors.New("no Go packages found")
	}
	packages := make([]packageRecord, 0, len(paths))
	for i, path := range paths {
		builder := builders[path]
		packages = append(packages, packageRecord{
			ID:        fmt.Sprintf("p%03d", i+1),
			Path:      path,
			Imports:   sortedSet(builder.imports),
			Functions: finalizeDecls(builder.functions),
			Methods:   finalizeDecls(builder.methods),
		})
	}
	payload := struct {
		Module   string          `json:"module"`
		Packages []packageRecord `json:"packages"`
	}{Module: module, Packages: packages}
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode inventory digest: %w", err)
	}
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])
	prefix := digest[:digestPrefixLen]
	for i := range packages {
		packages[i].ID = prefix + ":" + packages[i].ID
	}
	return &inventory{
		Module:           module,
		Digest:           digest,
		Packages:         packages,
		includeGenerated: opts.IncludeGenerated,
		excludeCount:     len(opts.Excludes),
		returnFields:     opts.ReturnFields,
	}, nil
}
