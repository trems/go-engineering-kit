package metrics

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/build"
	"go/token"
	"io"
	"io/fs"
	"math"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/trems/go-engineering-kit/kit/internal/diff"
	"github.com/trems/go-engineering-kit/kit/internal/modules"
	"github.com/trems/go-engineering-kit/kit/internal/report"
)

// pkgTouch is one touched (module, package) pair; pkgDir is the module-
// relative slash directory of the package ("." for the module root).
type pkgTouch struct {
	mod    modules.Module
	pkgDir string
}

// CollectDelta computes per-package before/after design metrics for the
// packages touched by changes. The baseline is read strictly in memory via
// read-only git access (ls-tree/show); the working tree provides the "after"
// side. It returns a non-nil DesignMetricsDelta with an empty (non-nil)
// Packages slice when nothing is touched.
func CollectDelta(ctx context.Context, gitRoot, mergeBase string, mods []modules.Module, tags []string, changes *diff.Set) (*report.DesignMetricsDelta, error) {
	return CollectDeltaScoped(ctx, gitRoot, mergeBase, inferScopeRoot(gitRoot, mods), mods, tags, changes)
}

// CollectDeltaScoped is CollectDelta with an explicit scope root (the --dir
// root): baseline-only modules outside scopeRoot are ignored, while deleted
// nested modules inside it are attributed to their baseline owner.
func CollectDeltaScoped(ctx context.Context, gitRoot, mergeBase, scopeRoot string, mods []modules.Module, tags []string, changes *diff.Set) (*report.DesignMetricsDelta, error) {
	out := &report.DesignMetricsDelta{Packages: []report.PackageMetricsDelta{}}
	if changes == nil || len(changes.Files) == 0 || len(mods) == 0 {
		return out, nil
	}
	gitRoot = modules.EvalSymlinks(gitRoot)
	scopeRoot = modules.EvalSymlinks(scopeRoot)
	baseline, err := BaselineModules(ctx, gitRoot, mergeBase, scopeRoot)
	if err != nil {
		return nil, err
	}
	return CollectDeltaWithBaseline(ctx, gitRoot, mergeBase, scopeRoot, mods, baseline, true, tags, changes)
}

// CollectDeltaWithBaseline computes per-package before/after design metrics
// using a pre-fetched BaselineModules slice so callers can share a single
// baseline discovery across filtering and delta collection. When
// includeBaselineNested is false (--multi-module off), baseline-only nested
// modules are excluded from attribution and reporting.
func CollectDeltaWithBaseline(ctx context.Context, gitRoot, mergeBase, scopeRoot string, mods, baselineMods []modules.Module, includeBaselineNested bool, tags []string, changes *diff.Set) (*report.DesignMetricsDelta, error) {
	out := &report.DesignMetricsDelta{Packages: []report.PackageMetricsDelta{}}
	if changes == nil || len(changes.Files) == 0 || len(mods) == 0 {
		return out, nil
	}
	gitRoot = modules.EvalSymlinks(gitRoot)
	scopeRoot = modules.EvalSymlinks(scopeRoot)
	resolver := newModuleResolver(gitRoot, scopeRoot, mods, baselineMods, includeBaselineNested)
	touches, err := touchedPackages(ctx, gitRoot, mergeBase, resolver, changes)
	if err != nil {
		return nil, err
	}
	for _, group := range groupByModule(touches) {
		pkgs, signals, err := collectModuleDelta(ctx, gitRoot, mergeBase, group.mod, group.touches, tags)
		if err != nil {
			return nil, err
		}
		out.Packages = append(out.Packages, pkgs...)
		out.Signals = append(out.Signals, signals...)
	}
	suppTouches := touchedAllGoPackages(gitRoot, resolver, changes)
	for _, group := range groupByModule(suppTouches) {
		dirs := make([]string, 0, len(group.touches))
		for _, t := range group.touches {
			dirs = append(dirs, t.pkgDir)
		}
		deltas, signals, err := collectModuleSuppressionDeltas(ctx, gitRoot, mergeBase, group.mod, dirs, tags)
		if err != nil {
			return nil, err
		}
		out.SuppressionDeltas = append(out.SuppressionDeltas, deltas...)
		out.Signals = append(out.Signals, signals...)
	}
	drift, driftSignals, err := collectDependencyDrift(ctx, gitRoot, mergeBase, resolver, changes)
	if err != nil {
		return nil, err
	}
	if len(drift) > 0 {
		out.DependencyDrift = drift
	}
	out.Signals = append(out.Signals, driftSignals...)
	if len(out.Signals) == 0 {
		out.Signals = nil
	} else {
		// Global sort so multi-module ordering matches Collect's (ID, Module, ...).
		sortSignals(out.Signals)
	}
	return out, nil
}

// BaselineModules discovers every module present at mergeBase under scopeRoot
// from the baseline git tree, read-only, skipping skipped directories. AbsDir
// may not exist on disk for a deleted nested module.
func BaselineModules(ctx context.Context, gitRoot, mergeBase, scopeRoot string) ([]modules.Module, error) {
	gitRoot = modules.EvalSymlinks(gitRoot)
	scopeRoot = modules.EvalSymlinks(scopeRoot)
	out, err := runGitRO(ctx, gitRoot, "ls-tree", "-r", "-z", "--name-only", mergeBase)
	if err != nil {
		return nil, err
	}
	scopeRel, err := filepath.Rel(gitRoot, scopeRoot)
	if err != nil {
		return nil, err
	}
	scopeRel = filepath.ToSlash(scopeRel)
	seen := map[string]bool{}
	var dirs []string
	for _, raw := range strings.Split(out, "\x00") {
		if raw == "" {
			continue
		}
		p := filepath.ToSlash(raw)
		if p != "go.mod" && !strings.HasSuffix(p, "/go.mod") {
			continue
		}
		dir := path.Dir(p)
		if hasSkipSegment(dir) || seen[dir] {
			continue
		}
		if scopeRel != "." && dir != scopeRel && !strings.HasPrefix(dir, scopeRel+"/") {
			continue
		}
		seen[dir] = true
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)
	mods := make([]modules.Module, 0, len(dirs))
	for _, dir := range dirs {
		mp, mpErr := baselineModulePath(ctx, gitRoot, mergeBase, dir)
		if mpErr != nil {
			return nil, mpErr
		}
		abs := filepath.Join(gitRoot, filepath.FromSlash(dir))
		rel, relErr := filepath.Rel(scopeRoot, abs)
		if relErr != nil {
			return nil, relErr
		}
		mods = append(mods, modules.Module{
			AbsDir:     abs,
			RelDir:     filepath.ToSlash(rel),
			ModulePath: mp,
			GoModPath:  filepath.Join(abs, "go.mod"),
		})
	}
	return mods, nil
}

// hasSkipSegment reports whether any slash-separated path segment is skipped.
func hasSkipSegment(rel string) bool {
	if rel == "." || rel == "" {
		return false
	}
	for _, seg := range strings.Split(rel, "/") {
		if modules.IsSkipDir(seg) {
			return true
		}
	}
	return false
}

// inferScopeRoot derives the --dir root from modules whose RelDir is relative
// to it.
func inferScopeRoot(gitRoot string, mods []modules.Module) string {
	if len(mods) == 0 {
		return gitRoot
	}
	for _, m := range mods {
		if m.RelDir == "." {
			return m.AbsDir
		}
	}
	m := mods[0]
	root := m.AbsDir
	if rel := filepath.ToSlash(m.RelDir); rel != "" && rel != "." {
		for range strings.Split(rel, "/") {
			root = filepath.Dir(root)
		}
	}
	return root
}

// moduleResolver attributes changed paths to working-tree modules and/or
// baseline modules present at mergeBase.
type moduleResolver struct {
	gitRoot               string
	scopeRoot             string
	working               []modules.Module
	baseline              []modules.Module
	byAbs                 map[string]modules.Module
	active                map[string]bool
	inBaseline            map[string]bool
	includeBaselineNested bool
}

func newModuleResolver(gitRoot, scopeRoot string, working, baseline []modules.Module, includeBaselineNested bool) moduleResolver {
	r := moduleResolver{
		gitRoot:               gitRoot,
		scopeRoot:             scopeRoot,
		working:               make([]modules.Module, 0, len(working)),
		baseline:              make([]modules.Module, 0, len(baseline)),
		byAbs:                 map[string]modules.Module{},
		active:                map[string]bool{},
		inBaseline:            map[string]bool{},
		includeBaselineNested: includeBaselineNested,
	}
	normalize := func(m modules.Module) modules.Module {
		m.AbsDir = modules.EvalSymlinks(m.AbsDir)
		return m
	}
	for _, m := range baseline {
		m = normalize(m)
		r.baseline = append(r.baseline, m)
		r.byAbs[m.AbsDir] = m
		r.inBaseline[m.AbsDir] = true
	}
	for _, m := range working {
		m = normalize(m)
		r.working = append(r.working, m)
		r.byAbs[m.AbsDir] = m
		r.active[m.AbsDir] = true
	}
	return r
}

func (r moduleResolver) isBaselineActive(m *modules.Module) bool {
	if m == nil {
		return false
	}
	return r.includeBaselineNested || r.active[modules.EvalSymlinks(m.AbsDir)]
}

func (r moduleResolver) canonical(m *modules.Module) *modules.Module {
	if m == nil {
		return nil
	}
	if c, ok := r.byAbs[modules.EvalSymlinks(m.AbsDir)]; ok {
		return &c
	}
	return m
}

// workingOwner resolves a working-tree path to its active module, rejecting
// paths that sit under an inactive nested module present on disk.
func (r moduleResolver) workingOwner(rel string) *modules.Module {
	abs := filepath.Join(r.gitRoot, filepath.FromSlash(rel))
	m := modules.ForFile(r.working, r.gitRoot, abs)
	if m == nil {
		return nil
	}
	if hasNestedGoModBetween(m.AbsDir, abs) {
		return nil
	}
	return r.canonical(m)
}

// baselineOwner resolves a baseline path to its original module at mergeBase
// when that module is active under the current multi-module setting.
func (r moduleResolver) baselineOwner(rel string) *modules.Module {
	abs := filepath.Join(r.gitRoot, filepath.FromSlash(rel))
	if b := modules.ForFile(r.baseline, r.gitRoot, abs); b != nil {
		if !r.isBaselineActive(b) {
			return nil
		}
		return r.canonical(b)
	}
	return nil
}

func hasGoMod(dir string) bool {
	info, err := os.Stat(filepath.Join(dir, "go.mod"))
	return err == nil && !info.IsDir()
}

// hasNestedGoModBetween reports whether any directory strictly below modAbs
// containing abs carries a go.mod file on disk.
func hasNestedGoModBetween(modAbs, abs string) bool {
	rel, err := filepath.Rel(modAbs, abs)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	dir := path.Dir(filepath.ToSlash(rel))
	for dir != "." && dir != "" {
		if hasGoMod(filepath.Join(modAbs, filepath.FromSlash(dir))) {
			return true
		}
		dir = path.Dir(dir)
	}
	return false
}

func inScope(scopeRoot, abs string) bool {
	rel, err := filepath.Rel(scopeRoot, abs)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func joinGitRel(dir, rel string) string {
	if dir == "." || dir == "" {
		return rel
	}
	return dir + "/" + rel
}

// touchedPackages maps every changed non-test .go path (including OldPath of
// renames) and any untouched files whose owning module changed due to a
// deleted/added go.mod to both their baseline and working-tree owners, sorted
// by (module, package) and deduplicated.
func touchedPackages(ctx context.Context, gitRoot, mergeBase string, r moduleResolver, changes *diff.Set) ([]pkgTouch, error) {
	seen := map[string]bool{}
	var out []pkgTouch
	add := func(p string, mod *modules.Module) {
		if mod == nil || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return
		}
		rel, err := filepath.Rel(mod.AbsDir, filepath.Join(gitRoot, filepath.FromSlash(p)))
		if err != nil {
			return
		}
		pkgDir := path.Dir(filepath.ToSlash(rel))
		key := mod.AbsDir + "\x00" + pkgDir
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, pkgTouch{mod: *mod, pkgDir: pkgDir})
	}
	for p, fc := range changes.Files {
		if fc == nil || (!fc.IsNewFile && !fc.IsUntracked) {
			add(p, r.baselineOwner(p))
		}
		if fc == nil || !fc.IsDeleted {
			add(p, r.workingOwner(p))
		}
		// Rename sources are touched; copy sources are not.
		if fc != nil && fc.IsRenamed && fc.OldPath != "" {
			add(fc.OldPath, r.baselineOwner(fc.OldPath))
		}
	}
	if err := addBoundaryTouches(ctx, gitRoot, mergeBase, r, changes, add); err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].mod.RelDir != out[j].mod.RelDir {
			return out[i].mod.RelDir < out[j].mod.RelDir
		}
		return out[i].pkgDir < out[j].pkgDir
	})
	return out, nil
}

// touchedAllGoPackages maps every changed .go path (including *_test.go) to
// its baseline and working-tree owners for suppression-delta tracking.
func touchedAllGoPackages(gitRoot string, r moduleResolver, changes *diff.Set) []pkgTouch {
	seen := map[string]bool{}
	var out []pkgTouch
	add := func(p string, mod *modules.Module) {
		if mod == nil || !strings.HasSuffix(p, ".go") {
			return
		}
		rel, err := filepath.Rel(mod.AbsDir, filepath.Join(gitRoot, filepath.FromSlash(p)))
		if err != nil {
			return
		}
		pkgDir := path.Dir(filepath.ToSlash(rel))
		key := mod.AbsDir + "\x00" + pkgDir
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, pkgTouch{mod: *mod, pkgDir: pkgDir})
	}
	for p, fc := range changes.Files {
		if fc == nil || (!fc.IsNewFile && !fc.IsUntracked) {
			add(p, r.baselineOwner(p))
		}
		if fc == nil || !fc.IsDeleted {
			add(p, r.workingOwner(p))
		}
		if fc != nil && fc.IsRenamed && fc.OldPath != "" {
			add(fc.OldPath, r.baselineOwner(fc.OldPath))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].mod.RelDir != out[j].mod.RelDir {
			return out[i].mod.RelDir < out[j].mod.RelDir
		}
		return out[i].pkgDir < out[j].pkgDir
	})
	return out
}

// addBoundaryTouches covers .go files that are not in changes.Files when a
// nested go.mod is deleted (dissolution) or added (module split).
func addBoundaryTouches(ctx context.Context, gitRoot, mergeBase string, r moduleResolver, changes *diff.Set, add func(string, *modules.Module)) error {
	for _, bm := range r.baseline {
		if hasGoMod(bm.AbsDir) {
			continue
		}
		modGitRel, err := moduleGitRel(gitRoot, bm)
		if err != nil {
			return err
		}
		bfiles, _, err := baselineFiles(ctx, gitRoot, mergeBase, modGitRel)
		if err != nil {
			return err
		}
		for rel := range bfiles {
			gitPath := joinGitRel(modGitRel, rel)
			add(gitPath, r.baselineOwner(gitPath))
			if fc, ok := changes.Files[gitPath]; !ok || !fc.IsDeleted {
				add(gitPath, r.workingOwner(gitPath))
			}
		}
	}
	addedDirs, err := addedModuleDirs(gitRoot, r, changes)
	if err != nil {
		return err
	}
	for _, dir := range addedDirs {
		absDir := filepath.Join(gitRoot, filepath.FromSlash(dir))
		if !hasGoMod(absDir) {
			continue
		}
		wfiles, err := workingTreeFiles(modules.Module{AbsDir: absDir})
		if err != nil {
			return err
		}
		for rel := range wfiles {
			gitPath := joinGitRel(dir, rel)
			if fc, ok := changes.Files[gitPath]; ok && (fc.IsNewFile || fc.IsUntracked) {
				continue
			}
			add(gitPath, r.baselineOwner(gitPath))
			add(gitPath, r.workingOwner(gitPath))
		}
	}
	return nil
}

// addedModuleDirs returns sorted git-root-relative dirs of go.mod files
// inside scopeRoot that did not exist at mergeBase.
func addedModuleDirs(gitRoot string, r moduleResolver, changes *diff.Set) ([]string, error) {
	seen := map[string]bool{}
	var dirs []string
	record := func(dir string) {
		if dir == "" {
			dir = "."
		}
		if seen[dir] {
			return
		}
		absDir := modules.EvalSymlinks(filepath.Join(gitRoot, filepath.FromSlash(dir)))
		if !inScope(r.scopeRoot, absDir) || r.inBaseline[absDir] {
			return
		}
		seen[dir] = true
		dirs = append(dirs, dir)
	}
	for _, wm := range r.working {
		if r.inBaseline[wm.AbsDir] {
			continue
		}
		dir, err := moduleGitRel(gitRoot, wm)
		if err != nil {
			return nil, err
		}
		record(dir)
	}
	for p, fc := range changes.Files {
		if fc == nil || (!fc.IsNewFile && !fc.IsUntracked) {
			continue
		}
		if p != "go.mod" && !strings.HasSuffix(p, "/go.mod") {
			continue
		}
		record(path.Dir(p))
	}
	sort.Strings(dirs)
	return dirs, nil
}

type moduleGroup struct {
	mod     modules.Module
	touches []pkgTouch
}

// groupByModule groups consecutively sorted touches per module.
func groupByModule(touches []pkgTouch) []moduleGroup {
	var groups []moduleGroup
	for _, t := range touches {
		if n := len(groups); n > 0 && groups[n-1].mod.AbsDir == t.mod.AbsDir {
			groups[n-1].touches = append(groups[n-1].touches, t)
			continue
		}
		groups = append(groups, moduleGroup{mod: t.mod, touches: []pkgTouch{t}})
	}
	return groups
}

// collectModuleDelta computes the delta entries and Review Radar signals for
// one module's touched packages. ALL selectable packages of the module (both
// baseline and working-tree sides) are folded so fan-in/fan-out match
// Collect exactly; only touched packages are emitted.
func collectModuleDelta(ctx context.Context, gitRoot, mergeBase string, m modules.Module, touches []pkgTouch, tags []string) ([]report.PackageMetricsDelta, []report.DesignSignal, error) {
	modGitRel, err := moduleGitRel(gitRoot, m)
	if err != nil {
		return nil, nil, err
	}
	baseline, hasOwnGomod, err := baselineFiles(ctx, gitRoot, mergeBase, modGitRel)
	if err != nil {
		return nil, nil, err
	}
	after, err := workingTreeFiles(m)
	if err != nil {
		return nil, nil, err
	}
	// The PR may rename the module directive: resolve the before side's path
	// from the baseline go.mod (read-only). A newly added module has no
	// baseline go.mod; fall back to the working-tree path.
	beforePath := m.ModulePath
	if hasOwnGomod {
		mp, mpErr := baselineModulePath(ctx, gitRoot, mergeBase, modGitRel)
		if mpErr != nil {
			return nil, nil, mpErr
		}
		if mp != "" {
			beforePath = mp
		}
	}

	beforeAcc := map[string]*pkgAccum{}
	afterAcc := map[string]*pkgAccum{}
	fset := token.NewFileSet()
	// The virtual dirs keep identical file names on the before/after sides
	// apart for build.Context's in-memory OpenFile lookups.
	for rel := range baseline {
		src, showErr := gitShowFile(ctx, gitRoot, mergeBase, modGitRel, rel)
		if showErr != nil {
			return nil, nil, showErr
		}
		if foldErr := foldSource(fset, beforeAcc, tags, m, "/before", rel, src); foldErr != nil {
			return nil, nil, foldErr
		}
	}
	for rel := range after {
		src, readErr := os.ReadFile(filepath.Join(m.AbsDir, filepath.FromSlash(rel)))
		if readErr != nil {
			return nil, nil, readErr
		}
		if foldErr := foldSource(fset, afterAcc, tags, m, "/after", rel, src); foldErr != nil {
			return nil, nil, foldErr
		}
	}
	// Fan paths derive from the folded packages (generated and build-tag
	// excluded files never create an accumulator), matching Collect.
	resolveFan(beforePath, beforeAcc, pkgPathSet(beforePath, accDirs(beforeAcc)))
	resolveFan(m.ModulePath, afterAcc, pkgPathSet(m.ModulePath, accDirs(afterAcc)))
	beforeRev := reverseImports(beforePath, beforeAcc)
	afterRev := reverseImports(m.ModulePath, afterAcc)

	var pkgs []report.PackageMetricsDelta
	var afterPms []report.PackageMetrics
	var afterFns []report.FunctionMetric
	var deltaSigs []report.DesignSignal
	for _, t := range touches {
		b, a := accOr(beforeAcc, t.pkgDir), accOr(afterAcc, t.pkgDir)
		// Packages with no selectable files on either side (all generated or
		// build-tag excluded) are out of scope for regressions and Review Radar.
		if b.files == 0 && a.files == 0 {
			continue
		}
		pkg, sigs := assembleTouchDelta(m, t.pkgDir, b, a, beforePath, beforeRev, afterRev)
		pkgs = append(pkgs, pkg)
		deltaSigs = append(deltaSigs, sigs...)
		if a.files == 0 {
			continue
		}
		// Review Radar evaluates only touched packages present in after.
		afterPms = append(afterPms, report.PackageMetrics{
			Package: t.pkgDir, Module: m.RelDir,
			Files: a.files, ImplLOC: a.implLOC, ExportedSymbols: a.exported,
			DepthRatio:          depthRatio(a.implLOC, a.exported),
			InternalFanIn:       a.fanIn,
			InternalFanOut:      a.fanOut,
			MaxInterfaceMethods: a.maxIface,
		})
		afterFns = append(afterFns, a.fns...)
	}
	signals := evaluateSignals(afterPms, afterFns)
	signals = append(signals, deltaSigs...)
	if len(signals) > 0 {
		sortSignals(signals)
	}
	return pkgs, signals, nil
}

// assembleTouchDelta builds one touched package's delta row and its delta
// cues (impact radius and exported API growth) from the before/after
// accumulators.
func assembleTouchDelta(m modules.Module, pkgDir string, b, a *pkgAccum, beforePath string, beforeRev, afterRev map[string][]string) (report.PackageMetricsDelta, []report.DesignSignal) {
	bv, av := valuesOf(b), valuesOf(a)
	status := "modified"
	switch {
	case b.files == 0:
		status = "added"
	case a.files == 0:
		status = "deleted"
	}
	ir := impactRadiusFor(status, beforePath, beforeRev, m.ModulePath, afterRev, pkgDir)
	var sigs []report.DesignSignal
	if status == "modified" && ir.After.TransitiveImporters >= HighImpactRadiusMin {
		sigs = append(sigs, highImpactRadiusSignal(m.RelDir, pkgDir, ir.After.TransitiveImporters))
	}
	if sig, ok := exportedAPIGrowthSignal(m.RelDir, pkgDir, status, bv, av); ok {
		sigs = append(sigs, sig)
	}
	return report.PackageMetricsDelta{
		Package: pkgDir, Module: m.RelDir, Status: status,
		Before: bv, After: av, Delta: deltaValues(bv, av),
		Regressions:  deltaRegressions(status, bv, av, b.fns, a.fns),
		ImpactRadius: ir,
	}, sigs
}

// impactRadiusFor measures one touched package's impact radius per status:
// added measures only the working tree, deleted only the baseline, modified
// both sides.
func impactRadiusFor(status, beforePath string, beforeRev map[string][]string, afterPath string, afterRev map[string][]string, pkgDir string) *report.PackageImpactRadiusDelta {
	switch status {
	case "added":
		r := computeImpactRadius(afterPath, afterRev, pkgDir)
		return &report.PackageImpactRadiusDelta{After: &r}
	case "deleted":
		r := computeImpactRadius(beforePath, beforeRev, pkgDir)
		return &report.PackageImpactRadiusDelta{Before: &r}
	default:
		br := computeImpactRadius(beforePath, beforeRev, pkgDir)
		ar := computeImpactRadius(afterPath, afterRev, pkgDir)
		return &report.PackageImpactRadiusDelta{Before: &br, After: &ar}
	}
}

// highImpactRadiusSignal is the audit-only Review Radar cue for a modified
// package whose change reaches many transitive importers.
func highImpactRadiusSignal(modRel, pkgDir string, transitive int) report.DesignSignal {
	return report.DesignSignal{
		ID: "high-impact-radius", Module: modRel, Package: pkgDir,
		Message: fmt.Sprintf("inspect high impact radius: %d transitive importers (>= %d) (widely used stable API is legitimate; moving imports behind a facade does not remove the coupling)",
			transitive, HighImpactRadiusMin),
	}
}

// accOr returns the package's accumulator, or an empty one when none of its
// files were selectable (all generated or excluded by build tags).
func accOr(acc map[string]*pkgAccum, dir string) *pkgAccum {
	if a := acc[dir]; a != nil {
		return a
	}
	return &pkgAccum{relDir: dir, imports: map[string]bool{}}
}

// accDirs returns the package dirs of all folded accumulators.
func accDirs(acc map[string]*pkgAccum) map[string]bool {
	out := make(map[string]bool, len(acc))
	for dir := range acc {
		out[dir] = true
	}
	return out
}

// baselineModulePath reads the module directive of the baseline go.mod via
// read-only git show. Callers must skip it when the module had no go.mod at
// mergeBase (newly added module).
func baselineModulePath(ctx context.Context, gitRoot, mergeBase, modGitRel string) (string, error) {
	gitPath := "go.mod"
	if modGitRel != "." {
		gitPath = modGitRel + "/go.mod"
	}
	cmd := diff.NewReadOnlyGitCmd(ctx, gitRoot, "show", mergeBase+":"+gitPath)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git show %s:%s: %s", mergeBase, gitPath, strings.TrimSpace(stderr.String()))
	}
	return modulePathOf(stdout.Bytes()), nil
}

// modulePathOf extracts the module directive from go.mod content.
func modulePathOf(src []byte) string {
	for _, line := range strings.Split(string(src), "\n") {
		line = strings.TrimSpace(line)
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
			return rest
		}
	}
	return ""
}

// foldSource matches one in-memory .go file against the build tags (via a
// build.Context whose OpenFile serves the file's bytes from memory, so no
// disk write or worktree is ever needed) and folds its counters into the
// accumulator of the file's package, creating it on first counted file.
// vdir namespaces the before/after sides.
func foldSource(fset *token.FileSet, acc map[string]*pkgAccum, tags []string, m modules.Module, vdir, rel string, src []byte) error {
	name := path.Base(rel)
	virtual := filepath.Join(vdir, rel)
	bctx := build.Default
	bctx.BuildTags = tags
	bctx.OpenFile = func(p string) (io.ReadCloser, error) {
		if p == virtual {
			return io.NopCloser(bytes.NewReader(src)), nil
		}
		return nil, fmt.Errorf("no in-memory source for %q", p)
	}
	match, err := bctx.MatchFile(filepath.Dir(virtual), name)
	if err != nil {
		return err
	}
	if !match {
		return nil
	}
	fc, counted, err := parseGoSource(fset, virtual, displayFile(m, rel), m.RelDir, src)
	if err != nil {
		return err
	}
	if !counted {
		return nil
	}
	pkgDir := path.Dir(rel)
	a := acc[pkgDir]
	if a == nil {
		a = &pkgAccum{relDir: pkgDir, imports: map[string]bool{}}
		acc[pkgDir] = a
	}
	a.fold(fc)
	return nil
}

// displayFile prefixes a module-relative path with the module's RelDir when
// it is not the module root (matching Collect's FunctionMetric.File).
func displayFile(m modules.Module, rel string) string {
	if m.RelDir == "." {
		return rel
	}
	return m.RelDir + "/" + rel
}

// moduleGitRel returns the module dir relative to the git root, slash-
// separated ("." for the root module).
func moduleGitRel(gitRoot string, m modules.Module) (string, error) {
	rel, err := filepath.Rel(gitRoot, m.AbsDir)
	if err != nil {
		return "", err
	}
	return filepath.ToSlash(rel), nil
}

// baselineFiles lists the module's non-test .go files at mergeBase from the
// baseline tree (read-only), excluding skipped directories and nested
// module subdirs (any dir carrying a go.mod in the listing). hasOwnGomod
// reports whether the module's own go.mod exists at mergeBase (false for a
// newly added module).
func baselineFiles(ctx context.Context, gitRoot, mergeBase, modGitRel string) (map[string]bool, bool, error) {
	out, err := runGitRO(ctx, gitRoot, "ls-tree", "-r", "-z", "--name-only", mergeBase, "--", modGitRel)
	if err != nil {
		return nil, false, err
	}
	ownGomod := "go.mod"
	if modGitRel != "." {
		ownGomod = modGitRel + "/go.mod"
	}
	hasOwnGomod := false
	var files []string
	nested := map[string]bool{}
	for _, raw := range strings.Split(out, "\x00") {
		if raw == "" {
			continue
		}
		p := filepath.ToSlash(raw)
		switch {
		case p == ownGomod:
			hasOwnGomod = true
		case strings.HasSuffix(p, "/go.mod"):
			dir := path.Dir(p)
			if modGitRel != "." {
				dir = strings.TrimPrefix(dir, modGitRel+"/")
			}
			nested[dir] = true
		case strings.HasSuffix(p, ".go") && !strings.HasSuffix(p, "_test.go"):
			files = append(files, p)
		}
	}
	// A module added after mergeBase owns no baseline files even if its
	// directory existed inside the parent module's baseline tree.
	if !hasOwnGomod {
		return map[string]bool{}, false, nil
	}
	res := make(map[string]bool, len(files))
	for _, p := range files {
		rel := p
		if modGitRel != "." {
			rel = strings.TrimPrefix(p, modGitRel+"/")
		}
		if skippedRel(rel, nested) {
			continue
		}
		res[rel] = true
	}
	return res, hasOwnGomod, nil
}

// skippedRel reports whether a module-relative path sits under a skipped
// directory or a nested module root.
func skippedRel(rel string, nested map[string]bool) bool {
	for _, seg := range strings.Split(rel, "/") {
		if modules.IsSkipDir(seg) {
			return true
		}
	}
	for root := range nested {
		if rel == root || strings.HasPrefix(rel, root+"/") {
			return true
		}
	}
	return false
}

// workingTreeFiles lists the module's non-test .go files in the working
// tree, module-relative, honoring skipped dirs and nested modules.
func workingTreeFiles(m modules.Module) (map[string]bool, error) {
	out := map[string]bool{}
	// A baseline module whose go.mod was deleted no longer exists in the
	// working tree; its remaining directory trees belong to the parent module.
	if _, statErr := os.Stat(filepath.Join(m.AbsDir, "go.mod")); statErr != nil {
		if errors.Is(statErr, os.ErrNotExist) {
			return out, nil
		}
		return nil, statErr
	}
	err := filepath.WalkDir(m.AbsDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if p == m.AbsDir {
				return nil
			}
			if modules.IsSkipDir(d.Name()) {
				return filepath.SkipDir
			}
			// Nested modules belong to their own entry in mods, not this one.
			if _, statErr := os.Stat(filepath.Join(p, "go.mod")); statErr == nil {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		rel, relErr := filepath.Rel(m.AbsDir, p)
		if relErr != nil {
			return relErr
		}
		out[filepath.ToSlash(rel)] = true
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// runGitRO runs one read-only git command via diff.NewReadOnlyGitCmd.
func runGitRO(ctx context.Context, gitRoot string, args ...string) (string, error) {
	cmd := diff.NewReadOnlyGitCmd(ctx, gitRoot, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %s", strings.Join(args, " "), strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

// gitShowFile reads one baseline file's content via read-only `git show`.
func gitShowFile(ctx context.Context, gitRoot, mergeBase, modGitRel, rel string) ([]byte, error) {
	gitPath := rel
	if modGitRel != "." {
		gitPath = modGitRel + "/" + rel
	}
	cmd := diff.NewReadOnlyGitCmd(ctx, gitRoot, "show", mergeBase+":"+gitPath)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("git show %s:%s: %s", mergeBase, gitPath, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}

// pkgPathSet maps package dirs to their import paths inside the module.
func pkgPathSet(modulePath string, dirs map[string]bool) map[string]bool {
	out := make(map[string]bool, len(dirs))
	for d := range dirs {
		out[pkgImportPath(modulePath, d)] = true
	}
	return out
}

// reverseImports builds the intra-module reverse import graph over the folded
// packages: importer paths keyed by imported path. Only edges between folded
// packages of this one module count (no cross-module, stdlib, or vendor
// edges), matching resolveFan's fan rules; self-edges are excluded so a
// package is never its own importer.
func reverseImports(modulePath string, acc map[string]*pkgAccum) map[string][]string {
	allPaths := pkgPathSet(modulePath, accDirs(acc))
	rev := make(map[string][]string, len(acc))
	for _, a := range acc {
		own := pkgImportPath(modulePath, a.relDir)
		for imp := range a.imports {
			if imp == own || !allPaths[imp] {
				continue
			}
			rev[imp] = append(rev[imp], own)
		}
	}
	return rev
}

// computeImpactRadius measures one package's impact radius inside the reverse
// import graph: direct importers (unique immediate reverse neighbors,
// lexicographically sorted and capped at ImpactImporterDisplayLimit) and the
// transitive reverse-reachable importer count excluding self (the visited set
// terminates cycles). Measured zero is a non-nil snapshot with an empty,
// non-nil direct list.
func computeImpactRadius(modulePath string, rev map[string][]string, pkgDir string) report.PackageImpactRadius {
	own := pkgImportPath(modulePath, pkgDir)
	seen := map[string]bool{}
	direct := make([]string, 0, len(rev[own]))
	for _, imp := range rev[own] {
		if seen[imp] {
			continue
		}
		seen[imp] = true
		direct = append(direct, pkgDirOfImportPath(modulePath, imp))
	}
	sort.Strings(direct)
	transitive := 0
	visited := map[string]bool{own: true}
	queue := []string{own}
	for head := 0; head < len(queue); head++ {
		for _, imp := range rev[queue[head]] {
			if visited[imp] {
				continue
			}
			visited[imp] = true
			transitive++
			queue = append(queue, imp)
		}
	}
	truncated := false
	if len(direct) > ImpactImporterDisplayLimit {
		direct = direct[:ImpactImporterDisplayLimit]
		truncated = true
	}
	return report.PackageImpactRadius{
		TransitiveImporters:      transitive,
		DirectImporters:          direct,
		DirectImportersTruncated: truncated,
	}
}

// pkgDirOfImportPath maps an intra-module import path back to its
// module-relative package directory.
func pkgDirOfImportPath(modulePath, importPath string) string {
	if importPath == modulePath {
		return "."
	}
	return strings.TrimPrefix(importPath, modulePath+"/")
}

func valuesOf(a *pkgAccum) report.PackageMetricsValues {
	return report.PackageMetricsValues{
		Files:               a.files,
		ImplLOC:             a.implLOC,
		ExportedSymbols:     a.exported,
		DepthRatio:          depthRatio(a.implLOC, a.exported),
		InternalFanIn:       a.fanIn,
		InternalFanOut:      a.fanOut,
		MaxInterfaceMethods: a.maxIface,
	}
}

// deltaValues computes After - Before; the depth_ratio delta is rounded to
// one decimal.
func deltaValues(before, after report.PackageMetricsValues) report.PackageMetricsValues {
	return report.PackageMetricsValues{
		Files:               after.Files - before.Files,
		ImplLOC:             after.ImplLOC - before.ImplLOC,
		ExportedSymbols:     after.ExportedSymbols - before.ExportedSymbols,
		DepthRatio:          math.Round((after.DepthRatio-before.DepthRatio)*10) / 10,
		InternalFanIn:       after.InternalFanIn - before.InternalFanIn,
		InternalFanOut:      after.InternalFanOut - before.InternalFanOut,
		MaxInterfaceMethods: after.MaxInterfaceMethods - before.MaxInterfaceMethods,
	}
}

func isExportedAPIGrowthModified(before, after int) bool {
	delta := after - before
	if delta >= ExportedAPIGrowthMinDelta {
		return true
	}
	return before > 0 && delta >= ExportedAPIGrowthMinSmall && delta*100 >= before*ExportedAPIGrowthMinPct
}

func exportedAPIGrowthSignal(modRel, pkgDir, status string, before, after report.PackageMetricsValues) (report.DesignSignal, bool) {
	switch status {
	case "modified":
		if isExportedAPIGrowthModified(before.ExportedSymbols, after.ExportedSymbols) {
			delta := after.ExportedSymbols - before.ExportedSymbols
			return report.DesignSignal{
				ID:      "exported-api-growth",
				Module:  modRel,
				Package: pkgDir,
				Message: fmt.Sprintf("inspect exported API growth: exported_symbols %d -> %d (+%d) (verify every new exported symbol needs external callers)",
					before.ExportedSymbols, after.ExportedSymbols, delta),
			}, true
		}
	case "added":
		if after.ExportedSymbols >= ExportedAPIAddedMin {
			return report.DesignSignal{
				ID:      "exported-api-growth",
				Module:  modRel,
				Package: pkgDir,
				Message: fmt.Sprintf("inspect exported API growth: new package starts with %d exported symbols (>= %d) (legitimate for public APIs or DTO packages)",
					after.ExportedSymbols, ExportedAPIAddedMin),
			}, true
		}
	}
	return report.DesignSignal{}, false
}

// deltaRegressions lists the design regressions of one package change per
// DeltaCueSpecs' SSOT conditions.
func deltaRegressions(status string, before, after report.PackageMetricsValues, beforeFns, afterFns []report.FunctionMetric) []string {
	var regs []string
	switch status {
	case "modified":
		if after.DepthRatio < before.DepthRatio && after.ExportedSymbols > before.ExportedSymbols {
			regs = append(regs, "depth_ratio dropped while exported_symbols grew")
		}
		if isExportedAPIGrowthModified(before.ExportedSymbols, after.ExportedSymbols) {
			delta := after.ExportedSymbols - before.ExportedSymbols
			regs = append(regs, fmt.Sprintf("exported_symbols grew from %d to %d (+%d)", before.ExportedSymbols, after.ExportedSymbols, delta))
		}
		if after.InternalFanOut > before.InternalFanOut {
			regs = append(regs, fmt.Sprintf("internal_fan_out grew from %d to %d", before.InternalFanOut, after.InternalFanOut))
		}
		if after.MaxInterfaceMethods > before.MaxInterfaceMethods {
			regs = append(regs, fmt.Sprintf("max_interface_methods grew from %d to %d", before.MaxInterfaceMethods, after.MaxInterfaceMethods))
		}
	case "added":
		if after.ExportedSymbols >= ExportedAPIAddedMin {
			regs = append(regs, fmt.Sprintf("exported_symbols starts at %d (>= %d)", after.ExportedSymbols, ExportedAPIAddedMin))
		}
		if after.InternalFanOut >= HighFanOutMin {
			regs = append(regs, fmt.Sprintf("internal_fan_out starts at %d (>= %d)", after.InternalFanOut, HighFanOutMin))
		}
		if after.MaxInterfaceMethods >= WideInterfaceMinMethods {
			regs = append(regs, fmt.Sprintf("max_interface_methods starts at %d (>= %d)", after.MaxInterfaceMethods, WideInterfaceMinMethods))
		}
	}
	wasLong := map[string]bool{}
	for _, fn := range beforeFns {
		if fn.Lines >= LongFunctionMinLines {
			wasLong[fn.Name] = true
		}
	}
	// Sorted so map iteration order never leaks into the report.
	var newLong []string
	for _, fn := range afterFns {
		if fn.Lines >= LongFunctionMinLines && !wasLong[fn.Name] {
			newLong = append(newLong, fmt.Sprintf("new long function %s (%d lines)", fn.Name, fn.Lines))
		}
	}
	sort.Strings(newLong)
	return append(regs, newLong...)
}
