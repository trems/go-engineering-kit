package runner

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"go-engineering-kit/kit/internal/diff"
	"go-engineering-kit/kit/internal/modules"
	"go-engineering-kit/kit/internal/report"
	"go-engineering-kit/kit/internal/severity"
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

func reportVersions() map[string]string {
	return map[string]string{
		"kit-engine": "0.2.0-dev",
		"go":         runtime.Version(),
	}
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
	seen := map[string]map[string]bool{}
	byModule := map[string][]string{}
	addPath := func(mod *modules.Module, rel string) {
		if mod == nil {
			return
		}
		if seen[mod.AbsDir] == nil {
			seen[mod.AbsDir] = map[string]bool{}
		}
		if seen[mod.AbsDir][rel] {
			return
		}
		seen[mod.AbsDir][rel] = true
		byModule[mod.AbsDir] = append(byModule[mod.AbsDir], rel)
	}
	changedPaths := map[string]bool{}
	markChanged := func(rel string) {
		if rel != "" {
			changedPaths[rel] = true
		}
	}
	activeMods := make(map[string]bool, len(p.mods))
	for _, m := range p.mods {
		activeMods[m.AbsDir] = true
	}
	for rel, fc := range changes.Files {
		paths := []string{rel}
		if fc != nil && fc.OldPath != "" && fc.OldPath != rel {
			paths = append(paths, fc.OldPath)
		}
		for _, fpath := range paths {
			if !strings.HasSuffix(fpath, ".go") {
				continue
			}
			abs := filepath.Join(p.gitRoot, filepath.FromSlash(fpath))
			mod := modules.ForFile(p.discoveredMods, p.root, abs)
			if mod == nil {
				// Outside every discovered module (e.g. an edit beyond
				// --dir): not this gate's change, so it cannot count.
				continue
			}
			if !activeMods[mod.AbsDir] {
				continue
			}
			markChanged(fpath)
			addPath(mod, fpath)
		}
		for _, fpath := range paths {
			switch filepath.Base(fpath) {
			case "go.mod":
				abs := filepath.Join(p.gitRoot, filepath.FromSlash(fpath))
				mod := modules.ForFile(p.discoveredMods, p.root, abs)
				if mod == nil || !activeMods[mod.AbsDir] {
					break
				}
				markChanged(fpath)
				addPath(mod, fpath)
			case "go.work":
				if len(p.mods) == 0 {
					break
				}
				// Changes outside --dir are never this gate's business (M1).
				absWork := filepath.Join(p.gitRoot, filepath.FromSlash(fpath))
				if relWork, err := filepath.Rel(p.root, absWork); err != nil ||
					relWork == ".." || strings.HasPrefix(relWork, ".."+string(filepath.Separator)) {
					break
				}
				markChanged(fpath)
				for i := range p.mods {
					addPath(&p.mods[i], fpath)
				}
			}
		}
	}
	totalChanged := len(changedPaths)

	// Fail closed on orphan Go files: changed, non-deleted, strictly inside
	// --dir, outside every selected module. Explicit --multi-module off
	// opts out.
	if p.opts.MultiModule != "off" {
		var orphans []string
		for _, rel := range changes.GoFiles() {
			if !p.orphanCandidate(rel) {
				continue
			}
			abs := filepath.Join(p.gitRoot, filepath.FromSlash(rel))
			if modules.ForFile(p.mods, p.root, abs) != nil {
				continue
			}
			orphans = append(orphans, rel)
		}
		if len(orphans) > 0 {
			sort.Strings(orphans)
			return nil, 0, fmt.Errorf("%w — move them into a module or add a go.mod (go.work coverage cannot be guaranteed)",
				formatOrphanError(p.root, orphans))
		}
	}
	return byModule, totalChanged, nil
}

// CheckChanges implements the incremental gate.
func CheckChanges(opts Options) (string, int, error) {
	p, err := prepare(opts, true, true)
	if err != nil {
		return "", 2, err
	}
	baseline, err := diff.ResolveBaseline(p.gitRoot, opts.Base, getenvFunc(p.env))
	if err != nil {
		return "", 2, err
	}
	changes, err := diff.Compute(p.gitRoot, baseline.MergeBase)
	if err != nil {
		return "", 2, err
	}
	byModule, totalChanged, err := p.attributeModuleChanges(changes)
	if err != nil {
		return "", 2, err
	}
	if err := formatGoWorkError(p.goWorkPath, p.goWorkMissing, p.goWorkInvalid); err != nil {
		return "", 2, fmt.Errorf("%w — fix go.work or pass --multi-module off", err)
	}

	var findings []report.Finding
	gstat := report.ToolStat{}
	astat := report.ToolStat{}
	checked := map[string]bool{}
	for _, m := range p.mods {
		if len(byModule[m.AbsDir]) == 0 {
			continue
		}
		checked[m.RelDir] = true
		cfg, err := p.resolveGolangciConfig(m)
		if err != nil {
			return "", 2, err
		}
		aconfig := p.resolveArchcheckConfig(m)
		eng, err := p.newEngine(aconfig)
		if err != nil {
			return "", 2, err
		}
		// Full lint run filtered to exact changed hunks (covers committed,
		// staged, unstaged, and untracked files uniformly).
		lr, err := p.runGolangci(m, cfg, "", false)
		if err != nil {
			return "", 2, err
		}
		gstat.Ran = true
		if lr.exitCode > gstat.ExitCode {
			gstat.ExitCode = lr.exitCode
		}
		for _, raw := range lr.findings {
			repoFile := diff.NormalizeFindingPath(p.repoRoot, m.AbsDir, cfgDirOf(cfg), raw.File)
			if !p.fileInModule(repoFile, m) {
				continue
			}
			if !changes.Matches(repoFile, raw.Line, opts.WholeFiles) {
				continue
			}
			if f, _, ok := p.finalizeFinding(raw, repoFile, m, eng); ok {
				findings = append(findings, f)
			}
		}
		if aconfig != "" {
			ar, err := p.runArchcheck(m, aconfig)
			if err != nil {
				return "", 2, err
			}
			astat.Ran = true
			if ar.exitCode > astat.ExitCode {
				astat.ExitCode = ar.exitCode
			}
			aconfigDir := filepath.Dir(aconfig)
			for _, raw := range ar.findings {
				repoFile := diff.NormalizeFindingPath(p.repoRoot, m.AbsDir, aconfigDir, raw.File)
				if !changes.Matches(repoFile, raw.Line, opts.WholeFiles) {
					continue
				}
				if f, _, ok := p.finalizeFinding(raw, repoFile, m, eng); ok {
					findings = append(findings, f)
				}
			}
		}
	}
	if err := p.ctx.Err(); err != nil {
		return "", 2, err
	}
	findings = dedupeFindings(findings)
	checkedMods := make([]string, 0, len(p.mods))
	for _, m := range p.mods {
		if checked[m.RelDir] {
			checkedMods = append(checkedMods, m.RelDir)
		}
	}
	rep := report.NewReport("check-changes", checkedMods, p.tags, findings)
	// selected lists every module in scope (like Audit), checked only the
	// modules that actually ran.
	rep.ModulePlan = p.buildModulePlan(checkedMods, p.moduleLabels(), "no changes in module")
	rep.Context = p.reportContext()
	rep.Versions = reportVersions()
	for _, st := range []struct {
		tool string
		stat report.ToolStat
	}{{"golangci-lint", gstat}, {"archcheck", astat}} {
		if !st.stat.Ran {
			continue
		}
		st.stat.Findings = rep.Summary.ByTool[st.tool]
		if rep.ToolStats == nil {
			rep.ToolStats = map[string]report.ToolStat{}
		}
		rep.ToolStats[st.tool] = st.stat
	}
	rep.Baseline = fmt.Sprintf("merge-base %.12s (from '%s', shallow=%t)", baseline.MergeBase, baseline.BaseRef, baseline.Shallow)
	if totalChanged == 0 {
		rep.Notes = append(rep.Notes, "no changed Go files since baseline: nothing to check")
	}
	out, err := p.render(rep)
	if err != nil {
		return "", 2, err
	}
	return out, DecideExit(rep, PolicyOptions{ReportOnly: opts.ReportOnly, FailOnAdvisory: opts.FailOnAdvisory}), nil
}

// Audit runs full golangci-lint and archcheck across all modules.
func Audit(opts Options) (string, int, error) {
	p, err := prepare(opts, false, true)
	if err != nil {
		return "", 2, err
	}
	if err := p.moduleCoverageGuard(); err != nil {
		return "", 2, err
	}
	gstat := report.ToolStat{Ran: true}
	astat := report.ToolStat{}
	var findings []report.Finding
	for _, m := range p.mods {
		cfg, err := p.resolveGolangciConfig(m)
		if err != nil {
			return "", 2, err
		}
		aconfig := p.resolveArchcheckConfig(m)
		eng, err := p.newEngine(aconfig)
		if err != nil {
			return "", 2, err
		}
		lr, err := p.runGolangci(m, cfg, "", false)
		if err != nil {
			return "", 2, err
		}
		if lr.exitCode != 0 {
			gstat.ExitCode = lr.exitCode
		}
		for _, raw := range lr.findings {
			if f, _, ok := p.finalizeFinding(raw, raw.File, m, eng); ok {
				findings = append(findings, f)
				gstat.Findings++
			}
		}
		if aconfig != "" {
			ar, err := p.runArchcheck(m, aconfig)
			if err != nil {
				return "", 2, err
			}
			astat.Ran = true
			astat.ExitCode = ar.exitCode
			for _, raw := range ar.findings {
				if f, _, ok := p.finalizeFinding(raw, raw.File, m, eng); ok {
					findings = append(findings, f)
					astat.Findings++
				}
			}
		}
	}
	stats := map[string]report.ToolStat{"golangci-lint": gstat}
	if astat.Ran {
		stats["archcheck"] = astat
	}
	if err := p.ctx.Err(); err != nil {
		return "", 2, err
	}
	findings = dedupeFindings(findings)
	rep := report.NewReport("audit", p.moduleLabels(), p.tags, findings)
	rep.ModulePlan = p.buildModulePlan(p.moduleLabels(), p.moduleLabels(), "no changes in module")
	rep.Context = p.reportContext()
	rep.Versions = reportVersions()
	for tool, st := range stats {
		st.Findings = rep.Summary.ByTool[tool]
		stats[tool] = st
	}
	rep.ToolStats = stats
	out, err := p.render(rep)
	if err != nil {
		return "", 2, err
	}
	return out, DecideExit(rep, PolicyOptions{ReportOnly: opts.ReportOnly, FailOnAdvisory: opts.FailOnAdvisory}), nil
}

// CheckArchitecture runs archcheck and architecture tests across all modules.
func CheckArchitecture(opts Options) (string, int, error) {
	p, err := prepare(opts, false, true)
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
		aconfig := p.resolveArchcheckConfig(m)
		eng, err := p.newEngine(aconfig)
		if err != nil {
			return "", 2, err
		}
		// Architecture tests declared under analysis tags only run with
		// --run-tagged-tests; tags are never leaked into the test binary.
		testTags := []string(nil)
		if p.opts.RunTaggedTests {
			testTags = p.tags
		}
		pkgs, err := FindArchTestPackages(m.AbsDir, testTags)
		if err != nil {
			return "", 2, err
		}
		if aconfig == "" && len(pkgs) == 0 {
			continue // nothing to check in this module
		}
		checked = append(checked, m.RelDir)
		if aconfig != "" {
			ar, err := p.runArchcheck(m, aconfig)
			if err != nil {
				return "", 2, err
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
			continue
		}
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
			return "", 2, fmt.Errorf("go test failed to run: %w", res.Err)
		}
		switch {
		case res.ExitCode == 0:
		case res.ExitCode == 1:
			// -json lets a build/setup/load failure be told apart from a
			// real architecture test failure: the former must fail closed
			// (exit 2), never pass as "tests failed" or "tests ran".
			gt := parseGoTestOutput(res.Stdout, res.Stderr)
			if gt.BuildFail {
				// Summary is readable Output text; bypass runError so raw
				// JSON events never leak into the error via its Stdout
				// fallback.
				if gt.Summary != "" {
					return "", 2, fmt.Errorf("go test build/setup/load failed (exit %d): %s", res.ExitCode, gt.Summary)
				}
				return "", 2, runError("go test", res, "build/setup/load failed")
			}
			msg := "architecture tests failed"
			if gt.Summary != "" {
				msg += ": " + gt.Summary
			}
			findings = append(findings, report.Finding{
				Tool:     "go-test",
				Rule:     "arch-test",
				Severity: string(severity.Blocking),
				Module:   m.RelDir,
				Package:  ".",
				Category: "prod",
				Message:  msg,
			})
		default:
			return "", 2, runError("go test", res, "")
		}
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
	rep.Versions = reportVersions()
	rep.ToolStats = stats
	out, err := p.render(rep)
	if err != nil {
		return "", 2, err
	}
	return out, DecideExit(rep, PolicyOptions{ReportOnly: opts.ReportOnly, FailOnAdvisory: opts.FailOnAdvisory}), nil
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
	parse := func(data []byte) {
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimRight(line, "\r")
			if strings.TrimSpace(line) == "" {
				continue
			}
			var ev struct {
				Action      string `json:"Action"`
				Output      string `json:"Output"`
				FailedBuild string `json:"FailedBuild"`
			}
			if err := json.Unmarshal([]byte(line), &ev); err != nil {
				// Plain-text fallback (e.g. non -json output, stderr notes).
				if strings.Contains(line, "--- FAIL:") {
					res.TestFail = true
				}
				if strings.Contains(line, "[build failed]") || strings.Contains(line, "[setup failed]") {
					res.BuildFail = true
				}
				lines = append(lines, line)
				continue
			}
			switch {
			case ev.Action == "build-fail" || ev.FailedBuild != "":
				res.BuildFail = true
			case ev.Action == "fail":
				res.TestFail = true
			}
			if out := strings.TrimRight(ev.Output, "\n"); out != "" {
				if strings.Contains(out, "--- FAIL:") {
					res.TestFail = true
				}
				if strings.Contains(out, "[build failed]") || strings.Contains(out, "[setup failed]") {
					res.BuildFail = true
				}
				lines = append(lines, out)
			}
		}
	}
	parse(stdout)
	parse(stderr)
	res.Summary = trimToLines(strings.Join(lines, "\n"), 8)
	if !res.BuildFail && !res.TestFail {
		res.BuildFail = true
	}
	return res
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
