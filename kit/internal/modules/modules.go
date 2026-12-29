// Package modules discovers Go modules and resolves per-module configs.
package modules

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Module is one discovered Go module.
type Module struct {
	AbsDir     string
	RelDir     string
	ModulePath string
	GoModPath  string
}

func isSkipDir(name string) bool {
	return IsSkipDir(name)
}

// IsSkipDir reports whether a directory name is skipped during discovery and
// file walks (.git, vendor, testdata, node_modules).
func IsSkipDir(name string) bool {
	switch name {
	case ".git", "vendor", "testdata", "node_modules":
		return true
	}
	return false
}

// FindOrphanGoFiles returns slash-separated root-relative paths of .go files
// (including _test.go) under root that belong to no module in mods, sorted.
func FindOrphanGoFiles(root string, mods []Module) ([]string, error) {
	absRoot := evalSymlinks(root)
	var out []string
	err := filepath.WalkDir(absRoot, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if path != absRoot && isSkipDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		if ForFile(mods, absRoot, path) != nil {
			return nil
		}
		rel, err := filepath.Rel(absRoot, path)
		if err != nil {
			return err
		}
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(out)
	return out, nil
}

// ParseGoWork extracts the use entries of a go.work file as cleaned
// slash-separated paths relative to the go.work directory.
func ParseGoWork(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var out []string
	sc := bufio.NewScanner(f)
	inBlock := false
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if i := strings.Index(line, "//"); i >= 0 {
			line = strings.TrimSpace(line[:i])
		}
		if line == "" {
			continue
		}
		if inBlock {
			if line == ")" || line == "(" {
				if line == ")" {
					inBlock = false
				}
				continue
			}
			out = append(out, cleanUseEntry(line))
			continue
		}
		rest, ok := strings.CutPrefix(line, "use")
		if !ok || (rest != "" && rest[0] != ' ' && rest[0] != '\t') {
			continue
		}
		rest = strings.TrimSpace(rest)
		if rest == "(" {
			inBlock = true
			continue
		}
		if rest != "" {
			out = append(out, cleanUseEntry(rest))
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func cleanUseEntry(entry string) string {
	if len(entry) >= 2 && (entry[0] == '"' || entry[0] == '`') && entry[len(entry)-1] == entry[0] {
		entry = entry[1 : len(entry)-1]
	}
	entry = strings.TrimSpace(entry)
	if filepath.IsAbs(entry) {
		return filepath.ToSlash(filepath.Clean(entry))
	}
	// Use entries are already relative to the go.work directory.
	return filepath.ToSlash(filepath.Clean(entry))
}

// CheckGoWorkCoverage validates root/go.work when present: it reports the
// go.work path, discovered modules missing a use entry, and use entries
// without a go.mod. An absent go.work returns ("", nil, nil, nil).
func CheckGoWorkCoverage(root string, mods []Module) (goWorkPath string, missing []string, invalid []string, err error) {
	goWorkPath = filepath.Join(evalSymlinks(root), "go.work")
	if _, statErr := os.Stat(goWorkPath); statErr != nil {
		// Fail closed: only a genuinely absent go.work means "nothing to check".
		if !errors.Is(statErr, os.ErrNotExist) {
			return "", nil, nil, fmt.Errorf("stat %s: %w", goWorkPath, statErr)
		}
		return "", nil, nil, nil
	}
	uses, err := ParseGoWork(goWorkPath)
	if err != nil {
		return goWorkPath, nil, nil, err
	}
	absRoot := evalSymlinks(root)
	covered := make(map[string]bool, len(uses))
	for _, use := range uses {
		absUse := use
		if !filepath.IsAbs(absUse) {
			absUse = filepath.Join(absRoot, filepath.FromSlash(use))
		}
		absUse = evalSymlinks(absUse)
		if _, statErr := os.Stat(filepath.Join(absUse, "go.mod")); statErr != nil {
			invalid = append(invalid, relToRoot(absRoot, use))
			continue
		}
		covered[absUse] = true
	}
	for _, m := range mods {
		if !covered[evalSymlinks(m.AbsDir)] {
			missing = append(missing, m.RelDir)
		}
	}
	sort.Strings(missing)
	sort.Strings(invalid)
	return goWorkPath, missing, invalid, nil
}

func relToRoot(root, path string) string {
	if filepath.IsAbs(path) {
		if rel, err := filepath.Rel(root, path); err == nil {
			return filepath.ToSlash(rel)
		}
	}
	return path
}

// Discover finds every go.mod under root, skipping build/vendor/testdata dirs.
// The result is sorted by RelDir with "." (root module) first.
func Discover(root string) ([]Module, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	absRoot = evalSymlinks(absRoot)
	info, err := os.Stat(absRoot)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("not a directory: " + root)
	}
	var mods []Module
	err = filepath.WalkDir(absRoot, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !d.IsDir() {
			return nil
		}
		if path != absRoot && isSkipDir(d.Name()) {
			return filepath.SkipDir
		}
		gomod := filepath.Join(path, "go.mod")
		mod, modErr := moduleAt(absRoot, path, gomod)
		if errors.Is(modErr, errNoModule) {
			mod, modErr = nil, nil
		}
		if modErr != nil {
			return modErr
		}
		if mod != nil {
			mods = append(mods, *mod)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(mods, func(i, j int) bool {
		if mods[i].RelDir == "." {
			return true
		}
		if mods[j].RelDir == "." {
			return false
		}
		return mods[i].RelDir < mods[j].RelDir
	})
	return mods, nil
}

// errNoModule marks a directory without a go.mod entry (sentinel, never
// escapes Discover).
var errNoModule = errors.New("no go.mod")

// moduleAt reports the module rooted at path, reading gomod only when it is a
// regular file. Any other go.mod entry fails closed without being opened:
// symlinks (file, directory or dangling) may point outside the target, and
// non-regular files (FIFOs, sockets, devices) could block or misbehave on
// read. An absent go.mod means "no module here".
func moduleAt(absRoot, path, gomod string) (*Module, error) {
	lfi, lstatErr := os.Lstat(gomod)
	if lstatErr != nil {
		if !errors.Is(lstatErr, os.ErrNotExist) {
			// EACCES/EIO/ENOTDIR etc: fail closed instead of guessing.
			return nil, lstatErr
		}
		return nil, errNoModule
	}
	if lfi.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("refusing to read symlinked go.mod (may point outside the target): %s", gomod)
	}
	if !lfi.Mode().IsRegular() {
		return nil, fmt.Errorf("refusing to read non-regular go.mod: %s", gomod)
	}
	mp, err := ReadModulePath(gomod)
	if err != nil {
		return nil, err
	}
	rel, err := filepath.Rel(absRoot, path)
	if err != nil {
		return nil, err
	}
	return &Module{AbsDir: path, RelDir: filepath.ToSlash(rel), ModulePath: mp, GoModPath: gomod}, nil
}

// ReadModulePath extracts the module directive from a go.mod file.
func ReadModulePath(gomod string) (string, error) {
	f, err := os.Open(gomod)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "module ") && !strings.HasPrefix(line, "module\t") {
			continue
		}
		rest := strings.TrimSpace(strings.TrimPrefix(line, "module"))
		if i := strings.Index(rest, "//"); i >= 0 {
			rest = strings.TrimSpace(rest[:i])
		}
		if len(rest) >= 2 && (rest[0] == '"' || rest[0] == '`') && rest[len(rest)-1] == rest[0] {
			rest = rest[1 : len(rest)-1]
		}
		if rest != "" {
			return rest, nil
		}
	}
	if err := sc.Err(); err != nil {
		return "", err
	}
	return "", errors.New("no module directive in " + gomod)
}

// ForFile returns the nearest enclosing module for path (absolute or
// root-relative). It returns nil when no module contains the path.
func ForFile(mods []Module, root, path string) *Module {
	var absPath string
	if filepath.IsAbs(path) {
		absPath = evalSymlinks(path)
	} else {
		absRoot := evalSymlinks(root)
		absPath = evalSymlinks(filepath.Join(absRoot, path))
	}
	var best *Module
	bestLen := -1
	bestRel := ""
	for i := range mods {
		dir := evalSymlinks(mods[i].AbsDir)
		rel, err := filepath.Rel(dir, absPath)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		if len(dir) > bestLen {
			bestLen = len(dir)
			best = &mods[i]
			bestRel = rel
		}
	}
	if best == nil {
		return nil
	}
	for _, seg := range strings.Split(filepath.ToSlash(bestRel), "/") {
		if isSkipDir(seg) {
			return nil
		}
	}
	return best
}

// ResolveGolangciConfig returns the nearest .golangci.yml/.yaml walking upward
// from startDir to stopDir (inclusive), or "" when none exists.
func ResolveGolangciConfig(startDir, stopDir string) string {
	return searchUp(startDir, stopDir, []string{".golangci.yml", ".golangci.yaml"})
}

// ResolveArchcheckConfig returns the nearest archcheck.yaml/.archcheck.yaml
// walking upward from startDir to stopDir (inclusive), or "" when none exists.
func ResolveArchcheckConfig(startDir, stopDir string) string {
	return searchUp(startDir, stopDir, []string{"archcheck.yaml", ".archcheck.yaml"})
}

func searchUp(startDir, stopDir string, names []string) string {
	start := evalSymlinks(startDir)
	stop := evalSymlinks(stopDir)
	dir := start
	for {
		for _, name := range names {
			candidate := filepath.Join(dir, name)
			if fi, err := os.Stat(candidate); err == nil && !fi.IsDir() {
				return candidate
			}
		}
		if dir == stop {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		// Do not walk above stopDir when startDir is nested inside it.
		if rel, err := filepath.Rel(stop, parent); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			break
		}
		dir = parent
	}
	return ""
}

// EvalSymlinks resolves symlinks in the longest existing prefix of path and
// returns an absolute clean path.
func EvalSymlinks(path string) string {
	return evalSymlinks(path)
}

func evalSymlinks(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return filepath.Clean(path)
	}
	var tail []string
	cur := abs
	for {
		if _, statErr := os.Lstat(cur); statErr == nil {
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		tail = append([]string{filepath.Base(cur)}, tail...)
		cur = parent
	}
	if resolved, err := filepath.EvalSymlinks(cur); err == nil {
		cur = resolved
	}
	for _, part := range tail {
		cur = filepath.Join(cur, part)
	}
	return filepath.Clean(cur)
}
