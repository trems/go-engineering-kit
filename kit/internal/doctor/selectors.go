package doctor

// Structural dead-selector warnings for `gek doctor`: selectors in
// archcheck.yaml (protected_packages, enabled boundaries[].from) and
// gek.yaml (clean_packages) that match no package in the scanned working
// tree. Warnings never prove a rule wrong — a partial or incomplete scan
// scope suppresses the dead-selector conclusion and says why instead.

import (
	"context"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/trems/go-engineering-kit/archcheck"
	"github.com/trems/go-engineering-kit/kit/internal/modules"
	"github.com/trems/go-engineering-kit/kit/internal/projectcfg"
)

// fileInventory is the per-module structural package inventory collected by
// scanGoFiles. Each active module is walked independently and its walk never
// enters a nested module (a subdirectory holding a go.mod manifest), so every
// file is counted and attributed exactly once under its owning module.
type fileInventory struct {
	byMod        map[string]map[string]struct{} // module RelDir -> candidate import paths
	filesByMod   map[string][]string            // module RelDir -> scanned .go files (slash paths relative to the scan root)
	reasonsByMod map[string][]string            // module RelDir -> why this module's inventory is incomplete
}

func newFileInventory() fileInventory {
	return fileInventory{
		byMod:        map[string]map[string]struct{}{},
		filesByMod:   map[string][]string{},
		reasonsByMod: map[string][]string{},
	}
}

// scanGoFiles walks every active module tree independently, collecting
// regular working-tree .go files — *_test.go and build-tag-guarded variants
// included. It is a pure filesystem walk: no Git requirement, no go list,
// untracked files included. Symlinked directories and symlinked/non-regular
// files are never followed (the scan cannot leave the selected roots), and
// skipped directories mirror module discovery (IsSkipDir). Unreadable entries
// mark that module's inventory incomplete instead of failing: a partial scan
// cannot prove anything dead.
func scanGoFiles(ctx context.Context, scanRoot string, active []modules.Module) fileInventory {
	inv := newFileInventory()
	for _, m := range active {
		if m.ModulePath == "" {
			inv.addReason(m.RelDir, fmt.Sprintf("module at %s has no known module path", displayRel(scanRoot, modules.EvalSymlinks(m.AbsDir))))
			continue
		}
		inv.walkModule(ctx, scanRoot, m)
	}
	return inv
}

// walkModule walks one module's own tree into the inventory. It stops at any
// subdirectory holding a go.mod manifest (nested module boundary: those files
// belong to the nested module, whose own walk covers them). Regular .go files
// are grouped by directory so test-package classification can compare each
// *_test.go package clause against its directory's non-test package names.
func (inv *fileInventory) walkModule(ctx context.Context, scanRoot string, m modules.Module) {
	start := modules.EvalSymlinks(m.AbsDir)
	dirFiles := map[string][]string{}
	err := filepath.WalkDir(start, func(path string, d os.DirEntry, err error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err != nil {
			inv.addReason(m.RelDir, fmt.Sprintf("%s unreadable: %v", displayRel(scanRoot, path), err))
			return nil // keep scanning the rest; absence is no longer provable
		}
		if d.IsDir() {
			return inv.walkDirEntry(scanRoot, m, start, path, d)
		}
		if strings.HasSuffix(path, ".go") && d.Type().IsRegular() {
			dir := filepath.Dir(path)
			dirFiles[dir] = append(dirFiles[dir], path)
		}
		return nil
	})
	if err != nil {
		// Cancellation is the only WalkDir abort; everything else was
		// already recorded as an incompleteness reason.
		inv.addReason(m.RelDir, err.Error())
	}
	dirs := make([]string, 0, len(dirFiles))
	for dir := range dirFiles {
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)
	for _, dir := range dirs {
		files := dirFiles[dir]
		sort.Strings(files)
		inv.addDirGoFiles(scanRoot, m, start, dir, files)
	}
}

// walkDirEntry decides whether one directory belongs to this module's
// inventory or ends the walk (skip dirs, nested module roots).
func (inv *fileInventory) walkDirEntry(scanRoot string, m modules.Module, start, path string, d os.DirEntry) error {
	if path == start {
		return nil
	}
	if modules.IsSkipDir(d.Name()) {
		return filepath.SkipDir
	}
	nested, err := nestedModuleRoot(path)
	if err != nil {
		inv.addReason(m.RelDir, fmt.Sprintf("%s unreadable: %v", displayRel(scanRoot, path), err))
		return filepath.SkipDir
	}
	if nested {
		return filepath.SkipDir
	}
	return nil
}

// nestedModuleRoot reports whether dir holds a go.mod manifest, checked via
// Lstat so symlinked manifests are never followed. A directory named go.mod
// is not a manifest.
func nestedModuleRoot(dir string) (bool, error) {
	fi, err := os.Lstat(filepath.Join(dir, "go.mod"))
	switch {
	case err == nil:
		return !fi.IsDir(), nil
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	default:
		return false, err
	}
}

func (inv *fileInventory) addReason(relDir, reason string) {
	inv.reasonsByMod[relDir] = append(inv.reasonsByMod[relDir], reason)
}

// addDirGoFiles records one directory's regular .go files in the module
// inventory. A directory with no *_test.go files is not parsed at all: it
// contributes its base import path. Otherwise every .go file's package clause
// is parsed (PackageClauseOnly, no go list): non-test files contribute base;
// a *_test.go file with package foo (or package _test, or a *_test name that
// matches the directory's sole non-test package) is an internal test and
// counts toward base, while a distinct package foo_test contributes
// base+"_test". Multiple non-test package names with a matching *_test name
// (build-tag split) are ambiguous and mark the inventory incomplete, as does
// any unreadable package clause. Every regular file is counted once.
func (inv *fileInventory) addDirGoFiles(scanRoot string, m modules.Module, start, dir string, files []string) {
	rel, err := filepath.Rel(start, dir)
	if err != nil {
		for _, path := range files {
			inv.addReason(m.RelDir, fmt.Sprintf("%s: %v", displayRel(scanRoot, path), err))
		}
		return
	}
	base := m.ModulePath
	if rel = filepath.ToSlash(rel); rel != "." {
		base += "/" + rel
	}
	if inv.byMod[m.RelDir] == nil {
		inv.byMod[m.RelDir] = map[string]struct{}{}
	}
	if !inv.recordDirFiles(scanRoot, m.RelDir, files) {
		inv.byMod[m.RelDir][base] = struct{}{}
		return
	}
	nonTestPkgs, hasNonTest, tests := inv.parseDirPackages(scanRoot, m.RelDir, files)
	if hasNonTest {
		inv.byMod[m.RelDir][base] = struct{}{}
	}
	for _, tf := range tests {
		inv.recordTestFile(scanRoot, m.RelDir, base, tf, nonTestPkgs)
	}
}

// parsedDirTest is one *_test.go file's package-clause identity.
type parsedDirTest struct {
	path string
	pkg  string
	ok   bool
}

// recordDirFiles counts every file once and reports whether the directory has
// any *_test.go file.
func (inv *fileInventory) recordDirFiles(scanRoot, relDir string, files []string) bool {
	hasTest := false
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			hasTest = true
		}
		if fileRel, err := filepath.Rel(scanRoot, path); err == nil {
			inv.filesByMod[relDir] = append(inv.filesByMod[relDir], filepath.ToSlash(fileRel))
		}
	}
	return hasTest
}

// parseDirPackages parses every .go file's package clause in a directory that
// has tests and splits the results into non-test package names and test files.
func (inv *fileInventory) parseDirPackages(scanRoot, relDir string, files []string) (map[string]struct{}, bool, []parsedDirTest) {
	nonTestPkgs := map[string]struct{}{}
	hasNonTest := false
	var tests []parsedDirTest
	for _, path := range files {
		f, perr := parser.ParseFile(token.NewFileSet(), path, nil, parser.PackageClauseOnly)
		pkg := ""
		ok := perr == nil && f != nil && f.Name != nil
		if ok {
			pkg = f.Name.Name
		} else if perr == nil {
			perr = errors.New("missing package clause")
		}
		if perr != nil {
			inv.addReason(relDir, fmt.Sprintf("%s: package clause unreadable: %v", displayRel(scanRoot, path), perr))
		}
		if strings.HasSuffix(path, "_test.go") {
			tests = append(tests, parsedDirTest{path: path, pkg: pkg, ok: ok})
			continue
		}
		hasNonTest = true
		if pkg != "" {
			nonTestPkgs[pkg] = struct{}{}
		}
	}
	return nonTestPkgs, hasNonTest, tests
}

// recordTestFile attributes one test file to base or base+"_test", or marks
// its directory ambiguous when its *_test name matches a build-tag-split set of
// multiple non-test package names.
func (inv *fileInventory) recordTestFile(scanRoot, relDir, base string, tf parsedDirTest, nonTestPkgs map[string]struct{}) {
	if !tf.ok || tf.pkg == "" || tf.pkg == "_test" || !strings.HasSuffix(tf.pkg, "_test") {
		inv.byMod[relDir][base] = struct{}{}
		return
	}
	if _, sameName := nonTestPkgs[tf.pkg]; !sameName {
		inv.byMod[relDir][base+"_test"] = struct{}{}
		return
	}
	if len(nonTestPkgs) == 1 {
		inv.byMod[relDir][base] = struct{}{}
		return
	}
	pkgs := make([]string, 0, len(nonTestPkgs))
	for p := range nonTestPkgs {
		pkgs = append(pkgs, p)
	}
	sort.Strings(pkgs)
	inv.addReason(relDir, fmt.Sprintf(
		"%s: test package %s matches multiple non-test package names (%s) in the same directory; internal vs external test classification is ambiguous",
		displayRel(scanRoot, tf.path), tf.pkg, strings.Join(pkgs, ", ")))
}

// moduleRels lists the inventoried module keys deterministically.
func (inv *fileInventory) moduleRels() []string {
	rels := make([]string, 0, len(inv.filesByMod)+len(inv.reasonsByMod))
	for rel := range inv.filesByMod {
		rels = append(rels, rel)
	}
	for rel := range inv.reasonsByMod {
		if _, ok := inv.filesByMod[rel]; !ok {
			rels = append(rels, rel)
		}
	}
	sort.Strings(rels)
	return rels
}

// allFiles concatenates every module's scanned files in deterministic order.
func (inv *fileInventory) allFiles() []string {
	var files []string
	for _, rel := range inv.moduleRels() {
		files = append(files, inv.filesByMod[rel]...)
	}
	return files
}

// allReasons concatenates every module's incompleteness reasons.
func (inv *fileInventory) allReasons() []string {
	var reasons []string
	for _, rel := range inv.moduleRels() {
		reasons = append(reasons, inv.reasonsByMod[rel]...)
	}
	return reasons
}

// archSelectorCheck is one parsed, selector-bearing archcheck config.
type archSelectorCheck struct {
	key      string // canonical config path (collectEffectiveConfigs key)
	display  string // scan-root-relative location
	ec       *effectiveConfig
	contract archcheck.Contract
}

// diagnoseSelectors emits dead-selector warnings for the effective archcheck
// and project configs, and incomplete-scope warnings wherever a dead-selector
// conclusion would be unreliable. It consumes the shared per-module inventory
// so structural selector checks stay independent of target build settings.
// error is reserved for cancellation (exit 2).
func diagnoseSelectors(ctx context.Context, opts Options, dir string, sel projectcfg.Selection, res projectcfg.Result, active []modules.Module, rep *Report, inv fileInventory) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	_, archCfgs := collectEffectiveConfigs(opts, rep)
	scanRoot := modules.EvalSymlinks(dir)
	checks := parseSelectorContracts(archCfgs, scanRoot)
	cleanActive := sel.Path != "" && res.CleanPackagesSource == "project" && len(res.CleanPackages) > 0
	if len(checks) == 0 && !cleanActive {
		return nil, nil
	}
	global := globalIncompleteReasons(opts, dir, active, rep)
	warnings := archcheckConfigSelectorWarnings(scanRoot, dir, checks, inv, global, rep)
	return append(warnings, projectConfigSelectorWarnings(scanRoot, dir, sel, res, inv, global, len(active))...), nil
}

// parseSelectorContracts parses every distinct effective archcheck config and
// keeps only those with at least one selector to check (protected_packages or
// a boundary whose severity is not off) — selector-less configs must neither
// warn nor emit suppression noise. Unreadable or invalid configs are skipped:
// they are already reported as problems.
func parseSelectorContracts(archCfgs map[string]*effectiveConfig, scanRoot string) []archSelectorCheck {
	var checks []archSelectorCheck
	for _, key := range sortedKeys(archCfgs) {
		ec := archCfgs[key]
		data, err := os.ReadFile(ec.source)
		if err != nil {
			continue
		}
		contract, err := archcheck.ParseContract(data)
		if err != nil {
			continue
		}
		if len(contract.ProtectedPackages) == 0 && !hasEnabledBoundary(contract) {
			continue
		}
		checks = append(checks, archSelectorCheck{
			key:      key,
			display:  displayRel(scanRoot, key),
			ec:       ec,
			contract: contract,
		})
	}
	return checks
}

// hasEnabledBoundary reports whether any boundary is active (its selectors
// are enforced).
func hasEnabledBoundary(contract archcheck.Contract) bool {
	for _, b := range contract.Boundaries {
		if b.Severity != "off" {
			return true
		}
	}
	return false
}

// globalIncompleteReasons lists selection-level reasons that void
// dead-selector conclusions for every config.
func globalIncompleteReasons(opts Options, dir string, active []modules.Module, rep *Report) []string {
	if opts.MultiModule == "off" && len(active) < rep.Discovered {
		return []string{fmt.Sprintf(
			"--multi-module off excludes %d of %d discovered modules under %s",
			rep.Discovered-len(active), rep.Discovered, dir)}
	}
	return nil
}

// archcheckConfigSelectorWarnings checks each parsed archcheck config against
// the inventoried import paths of the active modules that resolve to it, or
// reports the incompleteness that suppresses its dead-selector conclusions.
// Unreadable-module reasons stay scoped to the configs covering those
// modules; only selection-level reasons are global.
func archcheckConfigSelectorWarnings(scanRoot, dir string, checks []archSelectorCheck, inv fileInventory, global []string, rep *Report) []string {
	modPathByRel := make(map[string]string, len(rep.Modules))
	for _, mr := range rep.Modules {
		modPathByRel[mr.RelDir] = mr.ModulePath
	}
	var warnings []string
	for _, c := range checks {
		ips, scope, files := configImportScope(c.ec, inv, modPathByRel)
		reasons := append([]string{}, global...)
		for _, rel := range c.ec.modules {
			reasons = append(reasons, inv.reasonsByMod[rel]...)
		}
		if !withinDir(filepath.Dir(c.key), scanRoot) {
			reasons = append(reasons, fmt.Sprintf(
				"archcheck config %s lies outside the scanned directory %s", c.display, dir))
		}
		if len(c.ec.modules) == 0 {
			reasons = append(reasons, "no active module resolves to this archcheck config")
		}
		if len(reasons) > 0 {
			warnings = append(warnings, incompleteSelectorWarning(c.display, reasons))
			continue
		}
		warnings = append(warnings, archcheckSelectorWarnings(c.display, c.contract, ips, scope, files)...)
	}
	return warnings
}

// configImportScope unions the inventoried import paths and the scanned file
// count of the modules that resolve to one archcheck config, and renders
// their module scope.
func configImportScope(ec *effectiveConfig, inv fileInventory, modPathByRel map[string]string) (map[string]struct{}, []string, int) {
	ips := map[string]struct{}{}
	var scope []string
	files := 0
	for _, rel := range ec.modules {
		if mp := modPathByRel[rel]; mp != "" {
			scope = append(scope, fmt.Sprintf("%s (%s)", mp, rel))
		}
		for ip := range inv.byMod[rel] {
			ips[ip] = struct{}{}
		}
		files += len(inv.filesByMod[rel])
	}
	sort.Strings(scope)
	return ips, scope, files
}

// projectConfigSelectorWarnings reports dead clean_packages selectors of the
// discovered project config, or the incompleteness that suppresses them. A
// run with no active module cannot inventory any file and suppresses.
func projectConfigSelectorWarnings(scanRoot, dir string, sel projectcfg.Selection, res projectcfg.Result, inv fileInventory, global []string, activeCount int) []string {
	if sel.Path == "" || res.CleanPackagesSource != "project" || len(res.CleanPackages) == 0 {
		return nil
	}
	var reasons []string
	if activeCount == 0 {
		reasons = append(reasons, fmt.Sprintf("no active module under %s; no Go files can be inventoried", dir))
	}
	if !withinDir(sel.Dir, scanRoot) {
		reasons = append(reasons, fmt.Sprintf(
			"project config %s lies outside the scanned directory %s", displayRel(scanRoot, sel.Path), dir))
	} else if cleanConfigPathSpellingMismatch(sel.Dir, scanRoot) {
		reasons = append(reasons, fmt.Sprintf(
			"project config path spelling differs from the scanned directory %s; clean_packages / gek diff matching is path-spelling sensitive", dir))
	}
	reasons = append(reasons, global...)
	reasons = append(reasons, inv.allReasons()...)
	display := displayRel(scanRoot, sel.Path)
	if len(reasons) > 0 {
		return []string{incompleteSelectorWarning(display, reasons)}
	}
	files := inv.allFiles()
	return cleanSelectorWarnings(display, res.CleanPackages, sel.Dir, scanRoot, files, len(files))
}

// cleanConfigPathSpellingMismatch reports whether configDir reaches the same
// directory as scanRoot on disk through a spelling that differs from the
// scanned tree, which defeats MatchCleanPackage's lexical matching: either
// configDir cannot be related to scanRoot lexically (root spelling differs),
// or its lexical relative path has a segment that does not match an exact
// on-disk entry name (case-insensitive filesystem, or unreadable directory).
func cleanConfigPathSpellingMismatch(configDir, scanRoot string) bool {
	if !lexicalWithinDir(configDir, scanRoot) {
		return true
	}
	rel, err := filepath.Rel(scanRoot, configDir)
	if err != nil || rel == "." {
		return false
	}
	cur := scanRoot
	for _, seg := range strings.Split(filepath.ToSlash(rel), "/") {
		entries, err := os.ReadDir(cur)
		if err != nil {
			return true
		}
		found := false
		for _, e := range entries {
			if e.Name() == seg {
				found = true
				break
			}
		}
		if !found {
			return true
		}
		cur = filepath.Join(cur, seg)
	}
	return false
}

// incompleteSelectorWarning explains why no dead-selector claims are made
// for one config.
func incompleteSelectorWarning(display string, reasons []string) string {
	return fmt.Sprintf(
		"selector warnings suppressed for %s: scan scope is incomplete — %s; dead-selector conclusions require a complete scan, review the selectors manually",
		display, strings.Join(reasons, "; "))
}

// archcheckSelectorWarnings reports protected_packages and enabled
// boundaries[].from selectors that match no inventoried import path.
func archcheckSelectorWarnings(display string, contract archcheck.Contract, ips map[string]struct{}, scope []string, files int) []string {
	where := fmt.Sprintf("(scanned %d Go files under %s; the package may be renamed, moved, or not yet created — review the selector)",
		files, orScope(scope))
	var warnings []string
	for _, pattern := range contract.ProtectedPackages {
		if !inventoryMatches(ips, pattern) {
			warnings = append(warnings, fmt.Sprintf(
				"archcheck config %s: protected_packages selector %q has no match in scanned files %s",
				display, pattern, where))
		}
	}
	for _, b := range contract.Boundaries {
		if b.Severity == "off" {
			continue // disabled boundary: nothing enforces its selectors
		}
		for _, pattern := range b.From {
			if !inventoryMatches(ips, pattern) {
				warnings = append(warnings, fmt.Sprintf(
					"archcheck config %s: boundary %q (boundaries[].from) selector %q has no match in scanned files %s",
					display, b.Name, pattern, where))
			}
		}
	}
	return warnings
}

// cleanSelectorWarnings reports clean_packages selectors that match no
// scanned file, using the same config-relative semantics as the diff ratchet
// (MatchCleanPackage) — including outside Git.
func cleanSelectorWarnings(display string, patterns []string, configDir, scanRoot string, files []string, scanned int) []string {
	var warnings []string
	for _, pattern := range patterns {
		matched := false
		for _, f := range files {
			if projectcfg.MatchCleanPackage([]string{pattern}, configDir, scanRoot, f) {
				matched = true
				break
			}
		}
		if !matched {
			warnings = append(warnings, fmt.Sprintf(
				"project config %s: clean_packages selector %q has no match in scanned files (scanned %d Go files; the diff ratchet never engages for it — the package may be renamed, moved, or not yet created; review the selector)",
				display, pattern, scanned))
		}
	}
	return warnings
}

// inventoryMatches reports whether any inventoried import path matches
// pattern (archcheck.MatchPattern semantics).
func inventoryMatches(ips map[string]struct{}, pattern string) bool {
	for ip := range ips {
		if archcheck.MatchPattern(pattern, ip) {
			return true
		}
	}
	return false
}

// orScope renders the scanned module scope, "no active module" when empty.
func orScope(scope []string) string {
	if len(scope) == 0 {
		return "no active module"
	}
	return "modules " + strings.Join(scope, ", ")
}

// withinDir reports whether path is dir itself or below it. Plain
// filepath.Rel cannot relate spellings that differ in letter case or symlink
// prefixes (e.g. --dir EXTERNAL vs the external/archcheck.yaml key on a
// case-insensitive filesystem), so a same-file ancestor fallback runs before
// concluding "outside".
func withinDir(path, dir string) bool {
	if lexicalWithinDir(path, dir) {
		return true
	}
	_, ok := sameFileAncestor(path, dir)
	return ok
}

// lexicalWithinDir reports whether path is dir itself or below it by plain
// filepath.Rel, without the same-file fallback.
func lexicalWithinDir(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// displayRel renders path relative to root when it lives below root, else as
// the given (absolute, canonical) path. Same-directory spellings that defeat
// filepath.Rel (case-insensitive filesystems, symlinked prefixes) fall back
// to a same-file ancestor and render the tail below it.
func displayRel(root, path string) string {
	if rel, err := filepath.Rel(root, path); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return filepath.ToSlash(rel)
	}
	if anc, ok := sameFileAncestor(path, root); ok {
		if rel, err := filepath.Rel(anc, path); err == nil {
			return filepath.ToSlash(rel)
		}
	}
	return path
}

// sameFileAncestor returns the deepest ancestor of path (path itself first)
// that is the same directory as dir on disk (os.SameFile), ok=false when
// none matches.
func sameFileAncestor(path, dir string) (string, bool) {
	fiDir, err := os.Stat(dir)
	if err != nil {
		return "", false
	}
	for cur := path; ; cur = filepath.Dir(cur) {
		if fiCur, statErr := os.Stat(cur); statErr == nil && os.SameFile(fiCur, fiDir) {
			return cur, true
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", false
		}
	}
}
