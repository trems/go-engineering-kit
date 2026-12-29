package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/trems/go-engineering-kit/kit/internal/diff"
	"github.com/trems/go-engineering-kit/kit/internal/gate"
	"github.com/trems/go-engineering-kit/kit/internal/metrics"
	"github.com/trems/go-engineering-kit/kit/internal/modules"
	"github.com/trems/go-engineering-kit/kit/internal/projectcfg"
	"github.com/trems/go-engineering-kit/kit/internal/report"
	"github.com/trems/go-engineering-kit/kit/internal/severity"
	"github.com/trems/go-engineering-kit/kit/internal/version"
)

const archTestPattern = "Test.*Arch|TestPackageDependencies|TestEveryInternalPackage"

func (p *prepared) newEngine(archcheckConfig string) (*severity.Engine, error) {
	return severity.New(archcheckConfig, p.opts.SeverityConfig, p.opts.RuleSeverity)
}

func cfgDirOf(cfg string) string {
	if cfg == "" {
		return ""
	}
	return filepath.Dir(cfg)
}

// orphanCandidate reports whether a git-root-relative changed .go path is a
// candidate for the orphan check: strictly inside --dir and not under a
// skipped directory. Files outside --dir stay ignored (M1 guarantee).
func (p *prepared) orphanCandidate(rel string) bool {
	abs := filepath.Join(p.gitRoot, filepath.FromSlash(rel))
	relToRoot, err := filepath.Rel(p.root, abs)
	if err != nil || relToRoot == ".." || strings.HasPrefix(relToRoot, ".."+string(filepath.Separator)) {
		return false
	}
	for _, seg := range strings.Split(filepath.ToSlash(relToRoot), "/") {
		if modules.IsSkipDir(seg) {
			return false
		}
	}
	return true
}

// buildModulePlan separates discovered, selected, and checked modules with
// concrete skip reasons.
func (p *prepared) buildModulePlan(checked, selected []string, notCheckedReason string) report.ModulePlan {
	checkedSet := make(map[string]bool, len(checked))
	for _, rel := range checked {
		checkedSet[rel] = true
	}
	// Skip reasons follow the ACTIVE module list (p.mods), not the reported
	// selected field: with --multi-module off an active module without work
	// is "no changes in module", not "multi-module=off".
	activeSet := make(map[string]bool, len(p.mods))
	for _, m := range p.mods {
		activeSet[m.RelDir] = true
	}
	plan := report.ModulePlan{
		Discovered: make([]string, 0, len(p.discoveredMods)),
		Selected:   append([]string{}, selected...),
		Checked:    checked,
		Skipped:    []report.SkippedModule{},
	}
	for _, m := range p.discoveredMods {
		plan.Discovered = append(plan.Discovered, m.RelDir)
		if checkedSet[m.RelDir] {
			continue
		}
		reason := notCheckedReason
		if !activeSet[m.RelDir] {
			reason = "multi-module=off"
		}
		plan.Skipped = append(plan.Skipped, report.SkippedModule{Module: m.RelDir, Reason: reason})
	}
	return plan
}

func (p *prepared) reportContext() *report.ReportContext {
	return &report.ReportContext{
		Dir:            p.root,
		GitRoot:        p.gitRoot,
		Profile:        p.opts.Profile,
		MultiModule:    p.opts.MultiModule,
		WholeFiles:     p.opts.WholeFiles,
		ReportOnly:     p.opts.ReportOnly,
		FailOnAdvisory: p.opts.FailOnAdvisory,
		RunTaggedTests: p.opts.RunTaggedTests,
		GoWork:         p.goWorkPath,
	}
}

// probeReportVersions records the identity of the tools that ran on
// p.versions. go_platform and cgo_enabled come from `go env` in the target
// tree — honoring GOOS, GOARCH, CGO_ENABLED and GOENV — not from the gek
// binary's own build target, so a cross-target or cgo-toggled run is never
// stamped as comparable evidence. Like the tool version probes, the
// subprocess probe is limited to machine-readable formats: text/markdown
// reports are never gek compare inputs.
func (p *prepared) probeReportVersions() error {
	if !shouldProbeVersions(p.format) {
		return nil
	}
	return p.probeVersionsNow()
}

// probeVersionsNow records the tool identity versions regardless of the
// output format; a no-op when prepare already probed (machine-readable
// formats).
func (p *prepared) probeVersionsNow() error {
	if p.versions != nil {
		return nil
	}
	cur := version.Current()
	vers := map[string]string{
		"gek":        cur.Version,
		"gek_commit": cur.Commit,
		"go":         runtime.Version(),
	}
	goos, goarch, cgo, err := probeGoEnv(p.ctx, p.root, p.baseEnv())
	if err != nil {
		return fmt.Errorf("go env probe (GOOS GOARCH CGO_ENABLED): %w", err)
	}
	vers["go_platform"] = goos + "/" + goarch
	vers["cgo_enabled"] = cgo
	p.versions = vers
	return nil
}

// probeGoEnv asks the go tool for the effective build target of dir under env
// — the same env the analyzed tools run with (p.baseEnv()), so an Options.Env
// caller can never disagree with what the tools actually saw. It runs directly
// via os/exec instead of p.exec so executor test fakes need no go-env stub.
// Any failure is an error: callers fail closed instead of falling back to
// runtime.GOOS/runtime.GOARCH.
func probeGoEnv(ctx context.Context, dir string, env []string) (goos, goarch, cgo string, err error) {
	if err := ctx.Err(); err != nil {
		return "", "", "", err
	}
	probeCtx, cancel := context.WithTimeout(ctx, versionProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, "go", "env", "-json", "GOOS", "GOARCH", "CGO_ENABLED")
	cmd.Dir = dir
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if runErr := cmd.Run(); runErr != nil {
		return "", "", "", fmt.Errorf("%w: %s", runErr, truncate(strings.TrimSpace(stderr.String()), 200))
	}
	var out struct {
		GOOS       string `json:"GOOS"`
		GOARCH     string `json:"GOARCH"`
		CGOEnabled string `json:"CGO_ENABLED"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		return "", "", "", fmt.Errorf("parse go env output: %w", err)
	}
	if out.GOOS == "" || out.GOARCH == "" || out.CGOEnabled == "" {
		return "", "", "", fmt.Errorf("go env returned empty GOOS/GOARCH/CGO_ENABLED: %s",
			truncate(strings.TrimSpace(stdout.String()), 200))
	}
	return out.GOOS, out.GOARCH, out.CGOEnabled, nil
}

// changeAttribution accumulates per-module changed paths while attributing
// a diff's changed files to the active modules.
type changeAttribution struct {
	p        *prepared
	seen     map[string]map[string]bool
	byModule map[string][]string
	changed  map[string]bool
	active   map[string]bool
}

func newChangeAttribution(p *prepared) *changeAttribution {
	active := make(map[string]bool, len(p.mods))
	for _, m := range p.mods {
		active[m.AbsDir] = true
	}
	return &changeAttribution{
		p:        p,
		seen:     map[string]map[string]bool{},
		byModule: map[string][]string{},
		changed:  map[string]bool{},
		active:   active,
	}
}

func (a *changeAttribution) addPath(mod *modules.Module, rel string) {
	if mod == nil {
		return
	}
	if a.seen[mod.AbsDir] == nil {
		a.seen[mod.AbsDir] = map[string]bool{}
	}
	if a.seen[mod.AbsDir][rel] {
		return
	}
	a.seen[mod.AbsDir][rel] = true
	a.byModule[mod.AbsDir] = append(a.byModule[mod.AbsDir], rel)
}

func (a *changeAttribution) markChanged(rel string) {
	if rel != "" {
		a.changed[rel] = true
	}
}

func (a *changeAttribution) moduleOf(fpath string) *modules.Module {
	abs := filepath.Join(a.p.gitRoot, filepath.FromSlash(fpath))
	return modules.ForFile(a.p.discoveredMods, a.p.root, abs)
}

// goPath attributes a changed .go file to its discovered-and-active module;
// files outside every discovered module (e.g. an edit beyond --dir) are not
// this gate's change and cannot count.
func (a *changeAttribution) goPath(fpath string) {
	if !strings.HasSuffix(fpath, ".go") {
		return
	}
	mod := a.moduleOf(fpath)
	if mod == nil || !a.active[mod.AbsDir] {
		return
	}
	a.markChanged(fpath)
	a.addPath(mod, fpath)
}

// manifestPath attributes go.mod changes to their module and go.work changes
// to every active module.
func (a *changeAttribution) manifestPath(fpath string) {
	switch filepath.Base(fpath) {
	case "go.mod":
		mod := a.moduleOf(fpath)
		if mod == nil || !a.active[mod.AbsDir] {
			return
		}
		a.markChanged(fpath)
		a.addPath(mod, fpath)
	case "go.work":
		if len(a.p.mods) == 0 {
			return
		}
		// Changes outside --dir are never this gate's business (M1).
		absWork := filepath.Join(a.p.gitRoot, filepath.FromSlash(fpath))
		if relWork, err := filepath.Rel(a.p.root, absWork); err != nil ||
			relWork == ".." || strings.HasPrefix(relWork, ".."+string(filepath.Separator)) {
			return
		}
		a.markChanged(fpath)
		for i := range a.p.mods {
			a.addPath(&a.p.mods[i], fpath)
		}
	}
}

func (a *changeAttribution) entry(rel string, fc *diff.FileChange) {
	paths := []string{rel}
	if fc != nil && fc.OldPath != "" && fc.OldPath != rel {
		paths = append(paths, fc.OldPath)
	}
	for _, fpath := range paths {
		a.goPath(fpath)
	}
	for _, fpath := range paths {
		a.manifestPath(fpath)
	}
}

// orphanError fails closed on changed orphan .go files: changed, non-deleted,
// strictly inside --dir, outside every selected module. Explicit
// --multi-module off opts out.
func (a *changeAttribution) orphanError(changes *diff.Set) error {
	if a.p.opts.MultiModule == "off" {
		return nil
	}
	var orphans []string
	for _, rel := range changes.GoFiles() {
		if !a.p.orphanCandidate(rel) {
			continue
		}
		abs := filepath.Join(a.p.gitRoot, filepath.FromSlash(rel))
		if modules.ForFile(a.p.mods, a.p.root, abs) != nil {
			continue
		}
		orphans = append(orphans, rel)
	}
	if len(orphans) == 0 {
		return nil
	}
	sort.Strings(orphans)
	return fmt.Errorf("%w — move them into a module or add a go.mod (go.work coverage cannot be guaranteed)",
		formatOrphanError(a.p.root, orphans))
}

// attributeModuleChanges attributes the diff's changed paths to active
// modules and fails closed on changed orphan .go files strictly inside
// --dir (M1 guarantee: files outside --dir stay ignored). Attribution runs
// against DISCOVERED modules so a nested module's edit is recognized as its
// own; the active set then drops edits belonging to modules outside it
// (--multi-module off) instead of falsely attributing them to the root
// module. Returns changed paths per module (keyed by AbsDir) and the total
// number of changed Go/manifest paths.
func (p *prepared) attributeModuleChanges(changes *diff.Set) (map[string][]string, int, error) {
	a := newChangeAttribution(p)
	for rel, fc := range changes.Files {
		a.entry(rel, fc)
	}
	if err := a.orphanError(changes); err != nil {
		return nil, 0, err
	}
	return a.byModule, len(a.changed), nil
}

// toolStats accumulates per-tool run state for one gate command.
type toolStats struct {
	golangci report.ToolStat
	arch     report.ToolStat
}

// filterActiveChanges narrows a change set to files owned by an active
// module: destinations resolve against DISCOVERED modules and baseline
// modules (deleted nested modules keep their original owner), so edits under
// an inactive nested module are dropped instead of reattributed to the parent.
// Rename sources resolve against baseline modules. Renames crossing the
// active/inactive boundary are split: the inactive half is dropped, the active
// half is kept (a rename-in loses its OldPath; a rename-out becomes a synthetic
// deletion).
func (p *prepared) filterActiveChanges(baseline []modules.Module, changes *diff.Set) *diff.Set {
	active := make(map[string]bool, len(p.mods)+len(baseline))
	for _, m := range p.mods {
		active[modules.EvalSymlinks(m.AbsDir)] = true
	}
	if p.opts.MultiModule != "off" {
		for _, m := range baseline {
			active[modules.EvalSymlinks(m.AbsDir)] = true
		}
	}
	absOf := func(rel string) string {
		return filepath.Join(p.gitRoot, filepath.FromSlash(rel))
	}
	inScope := func(rel string) bool {
		r, err := filepath.Rel(p.root, absOf(rel))
		return err == nil && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator))
	}
	isActive := func(mod *modules.Module) bool {
		return mod != nil && active[modules.EvalSymlinks(mod.AbsDir)]
	}
	workingOwner := func(rel string) *modules.Module {
		return modules.ForFile(p.discoveredMods, p.gitRoot, absOf(rel))
	}
	baselineOwner := func(rel string) *modules.Module {
		if mod := modules.ForFile(baseline, p.gitRoot, absOf(rel)); mod != nil {
			return mod
		}
		return workingOwner(rel)
	}
	out := &diff.Set{Files: map[string]*diff.FileChange{}}
	for rel, fc := range changes.Files {
		dstOwner := workingOwner(rel)
		if fc != nil && fc.IsDeleted {
			dstOwner = baselineOwner(rel)
		}
		dstActive := isActive(dstOwner)
		oldActive := false
		if fc != nil && fc.IsRenamed && fc.OldPath != "" {
			oldActive = isActive(baselineOwner(fc.OldPath))
		}
		// Keep in-scope go.mod boundary changes so CollectDeltaWithBaseline
		// sees module splits/dissolutions even under --multi-module off.
		if !dstActive && !oldActive && filepath.Base(rel) == "go.mod" && inScope(rel) {
			out.Files[rel] = fc
			continue
		}
		switch {
		case !dstActive && !oldActive:
			continue
		case dstActive && oldActive:
			out.Files[rel] = fc
		case dstActive:
			// Rename in from an inactive module: drop the old half.
			stripped := *fc
			stripped.IsRenamed = false
			stripped.OldPath = ""
			out.Files[rel] = &stripped
		default:
			// Rename out to an inactive module: the deletion from the
			// active module still counts.
			if _, exists := out.Files[fc.OldPath]; !exists {
				out.Files[fc.OldPath] = &diff.FileChange{Path: fc.OldPath, IsDeleted: true}
			}
		}
	}
	return out
}

// collectGateFindings runs gate-integrity over the same change scope as Diff
// and returns typed findings for embedding in the diff report.
func (p *prepared) collectGateFindings(mergeBase string) ([]report.GateFinding, error) {
	raw, err := gate.Collect(p.ctx, gate.Options{
		Repo:                  p.gitRoot,
		Base:                  mergeBase,
		IncludeWorkingTree:    true,
		IncludeWorkingTreeSet: true,
	})
	if err != nil {
		return nil, fmt.Errorf("gate-integrity: %w", err)
	}
	findings := make([]report.GateFinding, 0, len(raw))
	for _, f := range raw {
		findings = append(findings, report.GateFinding{
			Tag:  f.Tag,
			File: f.File,
			Line: f.Line,
			Text: f.Text,
			High: f.High,
		})
	}
	return findings, nil
}

// diffCollection is one shared diff collection: the rendered report plus the
// raw change set and resolved baseline, shared by Diff and ReviewPack so
// both commands run the tools exactly once.
type diffCollection struct {
	p            *prepared
	rep          *report.Report
	changes      *diff.Set
	baseline     *diff.Baseline
	baselineMods []modules.Module
}

// collectDiff runs the single collection behind `gek diff` (lint/archcheck on
// changed lines + gate-integrity + optional design-metrics delta) and returns
// the report with the raw diff evidence. Callers own exit-code decision and
// rendering.
func collectDiff(opts Options, forceVersionProbe bool) (*diffCollection, error) {
	p, err := prepare(opts, true, true, projectcfg.ApplyDiff())
	if err != nil {
		return nil, err
	}
	// ReviewPack probes versions in markdown mode too; json probes ran in
	// prepare and probeVersionsNow is a no-op then.
	if forceVersionProbe {
		if err := p.probeVersionsNow(); err != nil {
			return nil, err
		}
	}
	baseline, err := diff.ResolveBaseline(p.ctx, p.gitRoot, p.opts.Base, getenvFunc(p.env))
	if err != nil {
		return nil, err
	}
	changes, err := diff.Compute(p.ctx, p.gitRoot, baseline.MergeBase)
	if err != nil {
		return nil, err
	}
	byModule, totalChanged, err := p.attributeModuleChanges(changes)
	if err != nil {
		return nil, err
	}
	if err := formatGoWorkError(p.goWorkPath, p.goWorkMissing, p.goWorkInvalid); err != nil {
		return nil, fmt.Errorf("%w — fix go.work or pass --multi-module off", err)
	}

	var findings []report.Finding
	stats := toolStats{}
	checked := map[string]bool{}
	for _, m := range p.mods {
		if len(byModule[m.AbsDir]) == 0 {
			continue
		}
		checked[m.RelDir] = true
		moduleFindings, err := p.checkModuleChanges(m, changes, &stats)
		if err != nil {
			return nil, err
		}
		findings = append(findings, moduleFindings...)
	}
	if err := p.ctx.Err(); err != nil {
		return nil, err
	}
	findings = dedupeFindings(findings)
	checkedMods := make([]string, 0, len(p.mods))
	for _, m := range p.mods {
		if checked[m.RelDir] {
			checkedMods = append(checkedMods, m.RelDir)
		}
	}
	rep := report.NewReport("diff", checkedMods, p.tags, findings)
	// selected lists every module in scope (like Audit), checked only the
	// modules that actually ran.
	rep.ModulePlan = p.buildModulePlan(checkedMods, p.moduleLabels(), "no changes in module")
	rep.Context = p.reportContext()
	rep.Versions = p.versions
	applyCheckToolStats(rep, stats)
	rep.Baseline = fmt.Sprintf("merge-base %.12s (from '%s', shallow=%t)", baseline.MergeBase, baseline.BaseRef, baseline.Shallow)
	if totalChanged == 0 {
		rep.Notes = append(rep.Notes, "no changed Go files since baseline: nothing to check")
	}
	// Gate integrity is part of diff, even for gate-only changes (no .go
	// files touched). It shares the same base range and working tree scope.
	if p.opts.NoGateIntegrity {
		rep.Notes = append(rep.Notes, "gate integrity skipped (--no-gate-integrity)")
	} else {
		gateFindings, gateErr := p.collectGateFindings(baseline.MergeBase)
		if gateErr != nil {
			return nil, gateErr
		}
		rep.GateChecked = true
		rep.GateFindings = gateFindings
	}
	// Telemetry is advisory: a collection failure degrades to a note and
	// never alters the rendered report or the exit code.
	baselineMods := p.collectDesignMetricsDelta(rep, baseline.MergeBase, changes)
	// Cancellation during the advisory metrics block must still exit 2, not
	// render a success-shaped report/pack.
	if err := p.ctx.Err(); err != nil {
		return nil, err
	}
	return &diffCollection{p: p, rep: rep, changes: changes, baseline: baseline, baselineMods: baselineMods}, nil
}

// collectDesignMetricsDelta collects the optional design-metrics delta,
// degrading any failure to a report note (never an exit-code change), and
// returns the baseline module discovery for reuse by pack scoping.
func (p *prepared) collectDesignMetricsDelta(rep *report.Report, mergeBase string, changes *diff.Set) []modules.Module {
	if !p.opts.DesignMetrics {
		return nil
	}
	baselineMods, bmErr := metrics.BaselineModules(p.ctx, p.gitRoot, mergeBase, p.root)
	if bmErr != nil {
		rep.Notes = append(rep.Notes, "design metrics delta skipped: "+bmErr.Error())
		return nil
	}
	filtered := p.filterActiveChanges(baselineMods, changes)
	if dmd, dmErr := metrics.CollectDeltaWithBaseline(p.ctx, p.gitRoot, mergeBase, p.root, p.mods, baselineMods, p.opts.MultiModule != "off", p.tags, filtered); dmErr != nil {
		rep.Notes = append(rep.Notes, "design metrics delta skipped: "+dmErr.Error())
		return baselineMods
	} else {
		rep.DesignMetricsDelta = dmd
	}
	return baselineMods
}

// Diff implements the incremental changed-lines gate, including an integrated
// gate-integrity check (run even when no Go files changed).
func Diff(opts Options) (string, int, error) {
	col, err := collectDiff(opts, false)
	if err != nil {
		return "", 2, err
	}
	code := DecideExit(col.rep, PolicyOptions{ReportOnly: col.p.opts.ReportOnly, FailOnAdvisory: col.p.opts.FailOnAdvisory, FailOnGate: col.p.opts.FailOnGate})
	out, err := col.p.render(col.rep, code)
	if err != nil {
		return "", 2, err
	}
	return out, code, nil
}

// matchesDiff reports whether a finding at line in repoFile belongs to this
// gate: the changed-lines set, widened to whole files either by --whole-files
// or when the file falls under a clean_packages ratchet pattern.
func (p *prepared) matchesDiff(changes *diff.Set, repoFile string, line int) bool {
	wholeFiles := p.opts.WholeFiles ||
		projectcfg.MatchCleanPackage(p.projectCfg.CleanPackages, p.projectSel.Dir, p.gitRoot, repoFile)
	return changes.Matches(repoFile, line, wholeFiles)
}

// checkModuleChanges runs lint and archcheck for one changed module and
// returns the findings whose added lines intersect the change set.
func (p *prepared) checkModuleChanges(m modules.Module, changes *diff.Set, stats *toolStats) ([]report.Finding, error) {
	cfg, err := p.resolveGolangciConfig(m)
	if err != nil {
		return nil, err
	}
	aconfig := p.resolveArchcheckConfig(m)
	eng, err := p.newEngine(aconfig)
	if err != nil {
		return nil, err
	}
	// Full lint run filtered to exact changed hunks (covers committed,
	// staged, unstaged, and untracked files uniformly).
	lr, err := p.runGolangci(m, cfg, "", false)
	if err != nil {
		return nil, err
	}
	stats.golangci.Ran = true
	if lr.exitCode > stats.golangci.ExitCode {
		stats.golangci.ExitCode = lr.exitCode
	}
	var findings []report.Finding
	for _, raw := range lr.findings {
		repoFile := diff.NormalizeFindingPath(p.repoRoot, m.AbsDir, cfgDirOf(cfg), raw.File)
		if !p.fileInModule(repoFile, m) {
			continue
		}
		if !p.matchesDiff(changes, repoFile, raw.Line) {
			continue
		}
		if f, _, ok := p.finalizeFinding(raw, repoFile, m, eng); ok {
			findings = append(findings, f)
		}
	}
	if aconfig == "" {
		return findings, nil
	}
	ar, err := p.runArchcheck(m, aconfig)
	if err != nil {
		return nil, err
	}
	stats.arch.Ran = true
	if ar.exitCode > stats.arch.ExitCode {
		stats.arch.ExitCode = ar.exitCode
	}
	for _, raw := range ar.findings {
		repoFile := diff.NormalizeFindingPath(p.repoRoot, m.AbsDir, cfgDirOf(aconfig), raw.File)
		if !p.matchesDiff(changes, repoFile, raw.Line) {
			continue
		}
		if f, _, ok := p.finalizeFinding(raw, repoFile, m, eng); ok {
			findings = append(findings, f)
		}
	}
	return findings, nil
}

// applyCheckToolStats records per-tool exit codes on the report; finding
// counts come from the report summary itself.
func applyCheckToolStats(rep *report.Report, stats toolStats) {
	for tool, stat := range map[string]report.ToolStat{"golangci-lint": stats.golangci, "archcheck": stats.arch} {
		if !stat.Ran {
			continue
		}
		stat.Findings = rep.Summary.ByTool[tool]
		if rep.ToolStats == nil {
			rep.ToolStats = map[string]report.ToolStat{}
		}
		rep.ToolStats[tool] = stat
	}
}

// Audit runs full golangci-lint and archcheck across all modules.
func Audit(opts Options) (string, int, error) {
	p, err := prepare(opts, false, true, projectcfg.ApplyAudit())
	if err != nil {
		return "", 2, err
	}
	if err := p.moduleCoverageGuard(); err != nil {
		return "", 2, err
	}
	stats := toolStats{golangci: report.ToolStat{Ran: true}}
	ev := auditEvidence{configDigests: map[string]string{}}
	if p.projectSel.Config != nil {
		// Raw-bytes digest of the project config; never a machine path.
		ev.configDigests["project:gek"] = p.projectSel.SHA256
	}
	var findings []report.Finding
	for _, m := range p.mods {
		moduleFindings, err := p.auditModule(m, &stats, &ev)
		if err != nil {
			return "", 2, err
		}
		findings = append(findings, moduleFindings...)
	}
	if err := p.ctx.Err(); err != nil {
		return "", 2, err
	}
	pDigest, err := policyDigestWithProject(p.opts, p.tags, p.projectCfg)
	if err != nil {
		return "", 2, err
	}
	findings = dedupeFindings(findings)
	rep := report.NewReport("audit", p.moduleLabels(), p.tags, findings)
	rep.ModulePlan = p.buildModulePlan(p.moduleLabels(), p.moduleLabels(), "no changes in module")
	rep.Context = p.reportContext()
	rep.Versions = p.versions
	probeAuditVersions(p.ctx, p, rep.Versions, stats, ev.archInv)
	rep.Complete = true
	rep.ConfigDigests = ev.configDigests
	rep.PolicyDigest = pDigest
	rep.ToolStats = auditToolStats(rep, stats)
	// Telemetry is advisory: a collection failure degrades to a note and
	// never alters the rendered report or the exit code.
	if p.opts.DesignMetrics {
		dm, dmErr := metrics.CollectAudit(p.ctx, p.gitRoot, p.mods, p.tags)
		if dmErr != nil {
			rep.Notes = append(rep.Notes, "design metrics skipped: "+dmErr.Error())
		} else {
			rep.DesignMetrics = dm
		}
	}
	code := DecideExit(rep, PolicyOptions{ReportOnly: p.opts.ReportOnly, FailOnAdvisory: p.opts.FailOnAdvisory})
	out, err := p.render(rep, code)
	if err != nil {
		return "", 2, err
	}
	return out, code, nil
}

// auditModule runs lint and archcheck for one module in full-audit mode:
// every finding is kept, none filtered by changed lines.
func (p *prepared) auditModule(m modules.Module, stats *toolStats, ev *auditEvidence) ([]report.Finding, error) {
	cfg, err := p.resolveGolangciConfig(m)
	if err != nil {
		return nil, err
	}
	glDigest, err := configDigest(cfg)
	if err != nil {
		return nil, err
	}
	ev.configDigests[m.RelDir+":golangci-lint"] = glDigest
	aconfig := p.resolveArchcheckConfig(m)
	eng, err := p.newEngine(aconfig)
	if err != nil {
		return nil, err
	}
	lr, err := p.runGolangci(m, cfg, "", false)
	if err != nil {
		return nil, err
	}
	if lr.exitCode != 0 {
		stats.golangci.ExitCode = lr.exitCode
	}
	findings := p.collectAuditFindings(lr.findings, m, eng)
	if aconfig == "" {
		return findings, nil
	}
	acDigest, err := configDigest(aconfig)
	if err != nil {
		return nil, err
	}
	ev.configDigests[m.RelDir+":archcheck"] = acDigest
	ar, err := p.runArchcheck(m, aconfig)
	if err != nil {
		return nil, err
	}
	if ev.archInv.Source == "" {
		if inv, invErr := p.resolveArchcheckInvocation(); invErr == nil {
			ev.archInv = inv
		}
	}
	stats.arch.Ran = true
	stats.arch.ExitCode = ar.exitCode
	return append(findings, p.collectAuditFindings(ar.findings, m, eng)...), nil
}

func (p *prepared) collectAuditFindings(raw []report.Finding, m modules.Module, eng *severity.Engine) []report.Finding {
	var out []report.Finding
	for _, f := range raw {
		if kept, _, ok := p.finalizeFinding(f, f.File, m, eng); ok {
			out = append(out, kept)
		}
	}
	return out
}

// auditToolStats reports golangci-lint always and archcheck when it ran;
// finding counts come from the report summary itself.
func auditToolStats(rep *report.Report, stats toolStats) map[string]report.ToolStat {
	out := map[string]report.ToolStat{"golangci-lint": stats.golangci}
	if stats.arch.Ran {
		out["archcheck"] = stats.arch
	}
	for tool, st := range out {
		st.Findings = rep.Summary.ByTool[tool]
		out[tool] = st
	}
	return out
}

// CheckArchitecture runs archcheck and architecture tests across all modules.
func CheckArchitecture(opts Options) (string, int, error) {
	p, err := prepare(opts, false, true, projectcfg.ApplyArch())
	if err != nil {
		return "", 2, err
	}
	if err := p.moduleCoverageGuard(); err != nil {
		return "", 2, err
	}
	stats := map[string]report.ToolStat{}
	var findings []report.Finding
	var checked []string
	for _, m := range p.mods {
		isChecked, moduleFindings, err := p.archModuleCheck(m, stats)
		if err != nil {
			return "", 2, err
		}
		if !isChecked {
			continue // nothing to check in this module
		}
		checked = append(checked, m.RelDir)
		findings = append(findings, moduleFindings...)
	}
	if err := p.ctx.Err(); err != nil {
		return "", 2, err
	}
	findings = dedupeFindings(findings)
	if checked == nil {
		checked = []string{}
	}
	rep := report.NewReport("check-architecture", checked, p.tags, findings)
	rep.ModulePlan = p.buildModulePlan(checked, p.moduleLabels(), "no archcheck config and no architecture tests")
	rep.Context = p.reportContext()
	rep.Versions = p.versions
	rep.ToolStats = stats
	code := DecideExit(rep, PolicyOptions{ReportOnly: p.opts.ReportOnly, FailOnAdvisory: p.opts.FailOnAdvisory})
	out, err := p.render(rep, code)
	if err != nil {
		return "", 2, err
	}
	return out, code, nil
}

// archModuleCheck runs archcheck and the architecture test binary for one
// module. checked is false only when the module has neither an archcheck
// config nor architecture tests; a checked module with zero findings is
// still checked.
func (p *prepared) archModuleCheck(m modules.Module, stats map[string]report.ToolStat) (checked bool, findings []report.Finding, err error) {
	aconfig := p.resolveArchcheckConfig(m)
	eng, err := p.newEngine(aconfig)
	if err != nil {
		return false, nil, err
	}
	// Architecture tests declared under analysis tags only run with
	// --run-tagged-tests; tags are never leaked into the test binary.
	testTags := []string(nil)
	if p.opts.RunTaggedTests {
		testTags = p.tags
	}
	pkgs, err := FindArchTestPackages(m.AbsDir, testTags)
	if err != nil {
		return false, nil, err
	}
	if aconfig == "" && len(pkgs) == 0 {
		return false, nil, nil
	}
	if aconfig != "" {
		ar, err := p.runArchcheck(m, aconfig)
		if err != nil {
			return true, nil, err
		}
		st := stats["archcheck"]
		st.Ran = true
		if ar.exitCode > st.ExitCode {
			st.ExitCode = ar.exitCode
		}
		for _, raw := range ar.findings {
			if f, _, ok := p.finalizeFinding(raw, raw.File, m, eng); ok {
				findings = append(findings, f)
				st.Findings++
			}
		}
		stats["archcheck"] = st
	}
	if len(pkgs) == 0 {
		return true, findings, nil
	}
	testFindings, err := p.runArchTestBinary(m, pkgs)
	if err != nil {
		return true, nil, err
	}
	findings = append(findings, testFindings...)
	return true, findings, nil
}

// runArchTestBinary runs `go test -json` over the architecture test packages
// and returns a blocking finding when the tests fail (empty slice when they
// pass); a build/setup/load failure is an error so the caller can fail closed.
func (p *prepared) runArchTestBinary(m modules.Module, pkgs []string) ([]report.Finding, error) {
	args := []string{"test", "-json", "-run", archTestPattern}
	env := p.baseEnv()
	if p.opts.RunTaggedTests {
		// Never pass a stray "-tags=" when no tags are configured.
		if len(p.tags) > 0 {
			args = append(args, "-tags="+strings.Join(p.tags, ","))
		}
		env = p.goflagsEnv()
	} else {
		env = EnvWithoutGOFLAGSTags(env)
	}
	args = append(args, pkgs...)
	res := p.exec.Run(p.ctx, m.AbsDir, env, "go", args...)
	if res.Err != nil {
		return nil, fmt.Errorf("go test failed to run: %w", res.Err)
	}
	switch res.ExitCode {
	case 0:
		return nil, nil
	case 1:
		return p.archTestFailure(m, res)
	default:
		return nil, runError("go test", res, "")
	}
}

// archTestFailure classifies an exit-1 `go test -json` run: a build/setup/
// load failure returns an error (fail closed, exit 2), a real test failure
// becomes a blocking finding.
func (p *prepared) archTestFailure(m modules.Module, res Result) ([]report.Finding, error) {
	gt := parseGoTestOutput(res.Stdout, res.Stderr)
	if gt.BuildFail {
		// Summary is readable Output text; bypass runError so raw
		// JSON events never leak into the error via its Stdout
		// fallback.
		if gt.Summary != "" {
			return nil, fmt.Errorf("go test build/setup/load failed (exit %d): %s", res.ExitCode, gt.Summary)
		}
		return nil, runError("go test", res, "build/setup/load failed")
	}
	msg := "architecture tests failed"
	if gt.Summary != "" {
		msg += ": " + gt.Summary
	}
	return []report.Finding{{
		Tool:     "go-test",
		Rule:     "arch-test",
		Severity: string(severity.Blocking),
		Module:   m.RelDir,
		Package:  ".",
		Category: "prod",
		Message:  msg,
	}}, nil
}

// goTestResult classifies `go test` output for fail-closed handling.
type goTestResult struct {
	BuildFail bool
	TestFail  bool
	Summary   string
}

// parseGoTestOutput classifies go test output. JSON events (go test -json)
// yield readable Output lines in Summary (never raw {"Time":...} JSON);
// Action "build-fail", a non-empty FailedBuild, an Output line tagging
// "[build failed]"/"[setup failed]" (legacy GODEBUG=gotestjsonbuildtext=1),
// or a non-JSON-only run means the run never produced valid test results
// (BuildFail). Plain-text output falls back to --- FAIL: detection. An
// exit-1 run with no recognizable test failure also classifies as BuildFail
// so the caller fails closed.
func parseGoTestOutput(stdout, stderr []byte) goTestResult {
	res := goTestResult{}
	var lines []string
	for _, data := range [][]byte{stdout, stderr} {
		for _, raw := range strings.Split(string(data), "\n") {
			line := strings.TrimRight(raw, "\r")
			if strings.TrimSpace(line) == "" {
				continue
			}
			parseGoTestLine(&res, &lines, line)
		}
	}
	res.Summary = trimToLines(strings.Join(lines, "\n"), 8)
	if !res.BuildFail && !res.TestFail {
		res.BuildFail = true
	}
	return res
}

type goTestEvent struct {
	Action      string `json:"Action"`
	Output      string `json:"Output"`
	FailedBuild string `json:"FailedBuild"`
}

// parseGoTestLine folds one output line into the result: a JSON event by its
// action/output fields, anything else as plain text.
func parseGoTestLine(res *goTestResult, lines *[]string, line string) {
	var ev goTestEvent
	if err := json.Unmarshal([]byte(line), &ev); err != nil {
		// Plain-text fallback (e.g. non -json output, stderr notes).
		markGoTestSignal(res, line)
		*lines = append(*lines, line)
		return
	}
	classifyGoTestEvent(res, ev)
	if out := strings.TrimRight(ev.Output, "\n"); out != "" {
		markGoTestSignal(res, out)
		*lines = append(*lines, out)
	}
}

// markGoTestSignal records the failure/build-failure markers one output
// line carries.
func markGoTestSignal(res *goTestResult, line string) {
	if strings.Contains(line, "--- FAIL:") {
		res.TestFail = true
	}
	if strings.Contains(line, "[build failed]") || strings.Contains(line, "[setup failed]") {
		res.BuildFail = true
	}
}

// classifyGoTestEvent applies a go test -json event's action and build
// fields.
func classifyGoTestEvent(res *goTestResult, ev goTestEvent) {
	switch {
	case ev.Action == "build-fail" || ev.FailedBuild != "":
		res.BuildFail = true
	case ev.Action == "fail":
		res.TestFail = true
	}
}

// CheckModuleCoverage fails closed when a go.work under dir misses modules
// or names invalid use entries, or when any .go file under dir belongs to no
// discovered module (the `modules --check-coverage` gate for shell callers).
func CheckModuleCoverage(dir string) error {
	if dir == "" {
		dir = "."
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	root := diff.EvalSymlinks(abs)
	mods, err := modules.Discover(root)
	if err != nil {
		return err
	}
	return checkModuleCoverage(root, mods)
}

// ListModules returns module directories relative to dir.
func ListModules(dir string) ([]string, error) {
	if dir == "" {
		dir = "."
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	mods, err := modules.Discover(diff.EvalSymlinks(abs))
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(mods))
	for _, m := range mods {
		out = append(out, m.RelDir)
	}
	return out, nil
}

// RenderModuleList renders module directories in text or json.
func RenderModuleList(dirs []string, format string) (string, error) {
	switch format {
	case "", "text":
		if len(dirs) == 0 {
			return "", nil
		}
		return strings.Join(dirs, "\n") + "\n", nil
	case "json":
		data, err := json.MarshalIndent(dirs, "", "  ")
		if err != nil {
			return "", err
		}
		return string(data) + "\n", nil
	default:
		return "", fmt.Errorf("invalid --format %q (want text or json)", format)
	}
}
