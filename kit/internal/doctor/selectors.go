package doctor

// Structural dead-selector warnings for `gek doctor`: selectors in
// archcheck.yaml (protected_packages, enabled boundaries[].from) and
// gek.yaml (clean_packages) that match no package in the scanned working
// tree. Warnings never prove a rule wrong — a partial or incomplete scan
// scope suppresses the dead-selector conclusion and says why instead.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/trems/go-engineering-kit/archcheck"
	"github.com/trems/go-engineering-kit/kit/internal/modules"
	"github.com/trems/go-engineering-kit/kit/internal/projectcfg"
)

// fileInventory is the structural package inventory collected by scanGoFiles.
type fileInventory struct {
	byMod   map[string]map[string]struct{} // module RelDir -> candidate import paths
	files   []string                       // scanned .go files, slash paths relative to the scan root
	reasons []string                       // why the inventory is incomplete (unreadable entries)
}

// scanGoFiles walks every active module tree once, collecting regular
// working-tree .go files — *_test.go and build-tag-guarded variants included.
// It is a pure filesystem walk: no Git requirement, no go list, untracked
// files included. Symlinked directories and symlinked/non-regular files are
// never followed (the scan cannot leave the selected roots); skipped
// directories mirror module discovery (IsSkipDir). Every file is attributed
// to its nearest enclosing active module (modules.ForFile) so import paths
// honor nested module ownership. Unreadable entries mark the inventory
// incomplete instead of failing: a partial scan cannot prove anything dead.
func scanGoFiles(ctx context.Context, scanRoot string, active []modules.Module) fileInventory {
	inv := fileInventory{byMod: make(map[string]map[string]struct{})}
	if len(active) == 0 {
		return inv
	}
	walked := map[string]bool{}
	for _, m := range active {
		start := modules.EvalSymlinks(m.AbsDir)
		if walked[start] {
			continue // nested module already covered by its parent's walk
		}
		walked[start] = true
		if err := inv.walkModule(ctx, scanRoot, active, start); err != nil {
			// Cancellation is the only WalkDir abort; everything else was
			// already recorded as an incompleteness reason.
			inv.reasons = append(inv.reasons, err.Error())
		}
	}
	return inv
}

// walkModule walks one module tree into the inventory.
func (inv *fileInventory) walkModule(ctx context.Context, scanRoot string, active []modules.Module, start string) error {
	return filepath.WalkDir(start, func(path string, d os.DirEntry, err error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err != nil {
			inv.reasons = append(inv.reasons, fmt.Sprintf("%s unreadable: %v", displayRel(scanRoot, path), err))
			return nil // keep scanning the rest; absence is no longer provable
		}
		if d.IsDir() {
			if path != start && modules.IsSkipDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(path, ".go") {
			inv.addGoFile(scanRoot, active, path, d)
		}
		return nil
	})
}

// addGoFile attributes one scanned .go file to its nearest enclosing module
// and records its candidate import path. Files with no known owning module
// mark the inventory incomplete: their import path is unknowable, so
// selectors cannot be proven dead.
func (inv *fileInventory) addGoFile(scanRoot string, active []modules.Module, path string, d os.DirEntry) {
	if !d.Type().IsRegular() {
		// Symlinks (may point outside the scanned root) and other
		// non-regular entries never satisfy a selector.
		return
	}
	owner := modules.ForFile(active, scanRoot, path)
	if owner == nil || owner.ModulePath == "" {
		inv.reasons = append(inv.reasons, fmt.Sprintf("%s has no known owning module", displayRel(scanRoot, path)))
		return
	}
	rel, err := filepath.Rel(modules.EvalSymlinks(owner.AbsDir), filepath.Dir(path))
	if err != nil {
		inv.reasons = append(inv.reasons, fmt.Sprintf("%s: %v", displayRel(scanRoot, path), err))
		return
	}
	ip := owner.ModulePath
	if rel = filepath.ToSlash(rel); rel != "." {
		ip += "/" + rel
	}
	if inv.byMod[owner.RelDir] == nil {
		inv.byMod[owner.RelDir] = map[string]struct{}{}
	}
	inv.byMod[owner.RelDir][ip] = struct{}{}
	if fileRel, err := filepath.Rel(scanRoot, path); err == nil {
		inv.files = append(inv.files, filepath.ToSlash(fileRel))
	}
}

// diagnoseSelectors emits dead-selector warnings for the effective archcheck
// and project configs, and incomplete-scope warnings wherever a dead-selector
// conclusion would be unreliable. error is reserved for cancellation (exit 2).
func diagnoseSelectors(ctx context.Context, opts Options, dir string, sel projectcfg.Selection, res projectcfg.Result, active []modules.Module, rep *Report) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	_, archCfgs := collectEffectiveConfigs(opts, rep)
	cleanActive := res.CleanPackagesSource == "project" && len(res.CleanPackages) > 0
	if len(archCfgs) == 0 && !cleanActive {
		return nil, nil
	}
	scanRoot := modules.EvalSymlinks(dir)
	inv := scanGoFiles(ctx, scanRoot, active)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Global incompleteness: any of these void dead-selector conclusions for
	// every config, because the scan scope is not the configured scope.
	var global []string
	if opts.MultiModule == "off" && len(active) < rep.Discovered {
		global = append(global, fmt.Sprintf(
			"--multi-module off excludes %d of %d discovered modules under %s",
			rep.Discovered-len(active), rep.Discovered, dir))
	}
	global = append(global, inv.reasons...)
	warnings, err := archcheckConfigSelectorWarnings(scanRoot, dir, archCfgs, inv, global, rep)
	if err != nil {
		return nil, err
	}
	return append(warnings, projectConfigSelectorWarnings(scanRoot, dir, sel, res, inv, global)...), nil
}

// archcheckConfigSelectorWarnings checks every distinct effective archcheck
// config against the inventoried import paths of the active modules that
// resolve to it. Unreadable or invalid configs are skipped: they are already
// reported as problems.
func archcheckConfigSelectorWarnings(scanRoot, dir string, archCfgs map[string]*effectiveConfig, inv fileInventory, global []string, rep *Report) ([]string, error) {
	modPathByRel := make(map[string]string, len(rep.Modules))
	for _, mr := range rep.Modules {
		modPathByRel[mr.RelDir] = mr.ModulePath
	}
	var warnings []string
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
		ips, scope := configImportScope(ec, inv, modPathByRel)
		reasons := append([]string{}, global...)
		if !withinDir(filepath.Dir(key), scanRoot) {
			reasons = append(reasons, fmt.Sprintf(
				"archcheck config %s lies outside the scanned directory %s", displayRel(scanRoot, key), dir))
		}
		if len(ec.modules) == 0 {
			reasons = append(reasons, "no active module resolves to this archcheck config")
		}
		display := displayRel(scanRoot, key)
		if len(reasons) > 0 {
			if w := incompleteSelectorWarning(display, reasons); w != "" {
				warnings = append(warnings, w)
			}
			continue
		}
		warnings = append(warnings, archcheckSelectorWarnings(display, contract, ips, scope, len(inv.files))...)
	}
	return warnings, nil
}

// configImportScope unions the inventoried import paths of the modules that
// resolve to one archcheck config and renders their module scope.
func configImportScope(ec *effectiveConfig, inv fileInventory, modPathByRel map[string]string) (map[string]struct{}, []string) {
	ips := map[string]struct{}{}
	var scope []string
	for _, rel := range ec.modules {
		if mp := modPathByRel[rel]; mp != "" {
			scope = append(scope, fmt.Sprintf("%s (%s)", mp, rel))
		}
		for ip := range inv.byMod[rel] {
			ips[ip] = struct{}{}
		}
	}
	sort.Strings(scope)
	return ips, scope
}

// projectConfigSelectorWarnings reports dead clean_packages selectors of the
// discovered project config, or the incompleteness that suppresses them.
func projectConfigSelectorWarnings(scanRoot, dir string, sel projectcfg.Selection, res projectcfg.Result, inv fileInventory, global []string) []string {
	if sel.Path == "" || res.CleanPackagesSource != "project" || len(res.CleanPackages) == 0 {
		return nil
	}
	var reasons []string
	if !withinDir(sel.Dir, scanRoot) {
		reasons = append(reasons, fmt.Sprintf(
			"project config %s lies outside the scanned directory %s", displayRel(scanRoot, sel.Path), dir))
	}
	reasons = append(reasons, global...)
	display := displayRel(scanRoot, sel.Path)
	if len(reasons) > 0 {
		if w := incompleteSelectorWarning(display, reasons); w != "" {
			return []string{w}
		}
		return nil
	}
	return cleanSelectorWarnings(display, res.CleanPackages, sel.Dir, scanRoot, inv.files, len(inv.files))
}

// incompleteSelectorWarning explains why no dead-selector claims are made for
// one config. With no relevant reasons there is nothing to suppress.
func incompleteSelectorWarning(display string, reasons []string) string {
	if len(reasons) == 0 {
		return ""
	}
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

// orScope renders the scanned module scope, "none" when empty.
func orScope(scope []string) string {
	if len(scope) == 0 {
		return "no active module"
	}
	return "modules " + strings.Join(scope, ", ")
}

// withinDir reports whether path is dir itself or below it.
func withinDir(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// displayRel renders path relative to root when it lives below root, else as
// the given (absolute, canonical) path.
func displayRel(root, path string) string {
	if rel, err := filepath.Rel(root, path); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return filepath.ToSlash(rel)
	}
	return path
}
