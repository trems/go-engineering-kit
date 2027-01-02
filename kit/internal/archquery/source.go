package archquery

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/trems/go-engineering-kit/archcheck"
	"github.com/trems/go-engineering-kit/kit/internal/modules"
)

// sourceInfo is the validated, classified source file target.
type sourceInfo struct {
	rel       string // requested slash path relative to root (already validated)
	modRel    string // slash path relative to the owning module root (analyzer filename spelling)
	abs       string // absolute path (may not exist for prospective files)
	exists    bool
	isTest    bool // *_test.go file
	generated bool // existing file with a "code generated" header
	pkgName   string
	pkgPath   string // import-path identity (base, or base+"_test" for external tests)
	external  bool   // existing test file in package <base>_test
}

// validateRelPath rejects path spellings that must never be resolved:
// traversal, absolute/drive/backslash/NUL paths, excluded directories, and
// non-Go targets.
func validateRelPath(rel string) error {
	switch {
	case rel == "":
		return errors.New("source path must not be empty")
	case strings.ContainsRune(rel, '\x00'):
		return fmt.Errorf("source path %q must not contain NUL bytes", rel)
	case strings.ContainsRune(rel, '\\'):
		return fmt.Errorf("source path %q must use / separators, not \\", rel)
	case filepath.IsAbs(rel) || strings.HasPrefix(rel, "/"):
		return fmt.Errorf("source path %q must be relative to --dir", rel)
	case len(rel) >= 2 && isASCIIAlpha(rel[0]) && rel[1] == ':':
		return fmt.Errorf("source path %q must not be drive-qualified", rel)
	}
	for _, seg := range strings.Split(rel, "/") {
		switch {
		case seg == "":
			return fmt.Errorf("source path %q has an empty path segment", rel)
		case seg == ".":
			return fmt.Errorf("source path %q must not contain \".\" segments", rel)
		case seg == "..":
			return fmt.Errorf("source path %q must not traverse outside --dir (\"..\" segments)", rel)
		case modules.IsSkipDir(seg):
			return fmt.Errorf(
				"source %s is skipped: directory %q is excluded from module discovery and analyzer walks (.git, vendor, testdata, node_modules)",
				rel, seg)
		}
	}
	base := rel[strings.LastIndexByte(rel, '/')+1:]
	// The Go toolchain ignores files whose base name begins with "." or "_"
	// (and a bare ".go" has an empty stem): the analyzers and a real build
	// never see them, so querying them would fabricate verdicts.
	if !strings.HasSuffix(base, ".go") || len(base) <= len(".go") || base[0] == '.' || base[0] == '_' {
		return fmt.Errorf("source %q is not a Go source file the toolchain can analyze (base name must have a non-empty stem, not start with \".\" or \"_\", and end in .go)", rel)
	}
	return nil
}

func isASCIIAlpha(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

// locateSource validates the requested path spelling and resolves it under
// root without following symlinks: any symlinked component escapes the query
// scope and fails closed, including missing descendants under a symlinked
// directory. A missing component makes the whole tail prospective.
func locateSource(root, rel string) (sourceInfo, error) {
	if err := validateRelPath(rel); err != nil {
		return sourceInfo{}, err
	}
	src := sourceInfo{rel: rel, isTest: strings.HasSuffix(rel, "_test.go")}
	cur := root
	segs := strings.Split(rel, "/")
	for i, seg := range segs {
		cur = filepath.Join(cur, seg)
		fi, err := os.Lstat(cur)
		if errors.Is(err, fs.ErrNotExist) {
			// Everything from here on is prospective; nothing below can hide
			// a symlink because it does not exist yet.
			src.abs = filepath.Join(root, filepath.FromSlash(rel))
			return src, nil
		}
		if err != nil {
			return sourceInfo{}, err
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return sourceInfo{}, fmt.Errorf(
				"source %s escapes --dir through symlink %s; symlinked paths are never followed",
				rel, displayRel(root, cur))
		}
		if i == len(segs)-1 {
			if !fi.Mode().IsRegular() {
				return sourceInfo{}, fmt.Errorf("source %s is not a regular file", rel)
			}
			src.exists = true
			src.abs = cur
			return src, nil
		}
		if !fi.IsDir() {
			return sourceInfo{}, fmt.Errorf("source %s has a non-directory path component %q", rel, seg)
		}
	}
	// Unreachable: rel has at least one segment and every branch returns.
	return sourceInfo{}, fmt.Errorf("source %s could not be resolved", rel)
}

// classifySource resolves the source's import-path identity and applies the
// contract's file exclusions in the analyzer's skip order (generated, then
// tests, then exclude_paths). Prospective files assume ordinary
// non-generated source; a not-yet-existing *_test.go has no package clause,
// so its internal/external test identity is indeterminate and fails closed.
func classifySource(src *sourceInfo, mod modules.Module, contract archcheck.Contract) error {
	base, err := importPath(mod, src.abs)
	if err != nil {
		return err
	}
	// The analyzer sees module-relative filenames (it runs with the module
	// root as cwd), so exclusion matching must use the same spelling.
	modRel, err := filepath.Rel(mod.AbsDir, src.abs)
	if err != nil {
		return err
	}
	src.modRel = filepath.ToSlash(modRel)
	if src.exists {
		if err := src.parseExisting(); err != nil {
			return err
		}
	}
	switch {
	case src.isTest && !src.exists:
		return fmt.Errorf(
			"source %s does not exist and its package clause is unknown: internal vs external test identity (<pkg> vs <pkg>_test) is indeterminate, so no applicable boundaries can be resolved",
			src.rel)
	case src.isTest:
		external, err := existingTestIdentity(src, filepath.Dir(src.abs))
		if err != nil {
			return err
		}
		src.external = external
	case !src.exists:
		if err := checkProspectiveDirPackage(filepath.Dir(src.abs), src.rel); err != nil {
			return err
		}
	}
	src.pkgPath = base
	if src.external {
		src.pkgPath = base + "_test"
	}
	if contract.ExcludeGenerated && src.generated {
		return fmt.Errorf(
			"source %s is skipped: exclude_generated is set and the file carries a \"code generated\" header", src.rel)
	}
	if contract.ExcludeTests && src.isTest {
		return fmt.Errorf("source %s is skipped: exclude_tests is set", src.rel)
	}
	if archcheck.MatchFilePatterns(contract.ExcludePaths, src.modRel, src.pkgPath) {
		return fmt.Errorf("source %s is skipped: the path matches archcheck exclude_paths", src.rel)
	}
	return nil
}

// parseExisting reads an existing file's package clause and generated header
// (full parse: ast.IsGenerated needs the file doc comment).
func (s *sourceInfo) parseExisting() error {
	f, err := parser.ParseFile(token.NewFileSet(), s.abs, nil, parser.ParseComments)
	if err != nil {
		return fmt.Errorf("source %s cannot be parsed: %w", s.rel, err)
	}
	if f.Name == nil {
		return fmt.Errorf("source %s has no package clause", s.rel)
	}
	s.pkgName = f.Name.Name
	s.generated = ast.IsGenerated(f)
	return nil
}

// existingTestIdentity classifies an existing *_test.go file by its package
// clause against the directory's non-test package names (same rules as the
// doctor selector inventory): package foo, package _test, or a *_test name
// matching the directory's sole non-test package is an internal test; a
// distinct *_test name is an external test with import path base+"_test";
// a *_test name matching one of several non-test package names (build-tag
// split) is ambiguous.
func existingTestIdentity(src *sourceInfo, dir string) (bool, error) {
	name := src.pkgName
	if name == "" || name == "_test" || !strings.HasSuffix(name, "_test") {
		return false, nil
	}
	names, err := nonTestPackageNames(dir)
	if err != nil {
		return false, fmt.Errorf("source %s: cannot read sibling packages in %s: %w", src.rel, dir, err)
	}
	if _, same := names[name]; !same {
		return true, nil
	}
	if len(names) == 1 {
		return false, nil
	}
	return false, fmt.Errorf(
		"source %s: test package %s matches multiple non-test package names (%s) in the same directory; internal vs external test classification is ambiguous",
		src.rel, name, sortedJoin(names))
}

// checkProspectiveDirPackage fails closed when an existing directory spans
// multiple non-test package names (build-tag split): the package identity of
// a prospective file there is indeterminate. Only a genuinely absent
// directory means the new file defines the package; any other stat error
// fails closed.
func checkProspectiveDirPackage(dir, rel string) error {
	if _, err := os.Stat(dir); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil // absent directory: the prospective file defines its package
		}
		return fmt.Errorf("source %s: cannot inspect %s: %w", rel, dir, err)
	}
	names, err := nonTestPackageNames(dir)
	if err != nil {
		return fmt.Errorf("source %s: cannot read %s: %w", rel, dir, err)
	}
	if len(names) > 1 {
		return fmt.Errorf(
			"source %s: directory spans multiple non-test package names (%s); the package identity of a prospective file there is indeterminate",
			rel, sortedJoin(names))
	}
	return nil
}

// nonTestPackageNames collects the package names declared by the directory's
// regular non-test .go files (package clause only). Unreadable or
// unparseable siblings fail closed: an unknown sibling package name could
// hide the ambiguity the caller is checking for. Non-regular files
// (symlinks, sockets) are skipped like the doctor inventory.
func nonTestPackageNames(dir string) (map[string]struct{}, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	names := map[string]struct{}{}
	for _, e := range entries {
		if e.IsDir() || !e.Type().IsRegular() ||
			!strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		// Go-ignored siblings (base name starting with "." or "_") are never
		// analyzed by the toolchain: skip them instead of failing closed or
		// polluting the package-name set.
		if name := e.Name(); strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
			continue
		}
		f, perr := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, e.Name()), nil, parser.PackageClauseOnly)
		if perr == nil && f.Name != nil {
			names[f.Name.Name] = struct{}{}
			continue
		}
		if perr == nil {
			perr = errors.New("missing package clause")
		}
		return nil, fmt.Errorf("package clause of %s is unreadable: %w", filepath.Join(dir, e.Name()), perr)
	}
	return names, nil
}

// importPath maps absFile inside mod to its Go import path.
func importPath(mod modules.Module, absFile string) (string, error) {
	relDir, err := filepath.Rel(mod.AbsDir, filepath.Dir(absFile))
	if err != nil {
		return "", err
	}
	relDir = filepath.ToSlash(relDir)
	if relDir == "." {
		return mod.ModulePath, nil
	}
	return mod.ModulePath + "/" + relDir, nil
}

// displayRel renders path relative to root when it lives below it, else
// verbatim.
func displayRel(root, path string) string {
	if rel, ok := relWithin(root, path); ok {
		return rel
	}
	return path
}

// relWithin returns path relative to root when path is root itself or below
// it, ok=false otherwise (including spelling mismatches).
func relWithin(root, path string) (string, bool) {
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

// sortedJoin renders a name set deterministically.
func sortedJoin(names map[string]struct{}) string {
	out := make([]string, 0, len(names))
	for n := range names {
		out = append(out, n)
	}
	sort.Strings(out)
	return strings.Join(out, ", ")
}
