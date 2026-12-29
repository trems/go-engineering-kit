package runner

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/trems/go-engineering-kit/archcheck"
	"github.com/trems/go-engineering-kit/kit/internal/diff"
	"github.com/trems/go-engineering-kit/kit/internal/modules"
	"github.com/trems/go-engineering-kit/kit/internal/report"
	"github.com/trems/go-engineering-kit/kit/internal/reviewpack"
)

// ReviewPack assembles the Issue #20 review pack from ONE shared diff
// collection (identical to `gek diff`): lint/archcheck findings, gate
// integrity, design-metrics delta, changed-file manifest, architecture
// contracts, and the review checklist. The pack itself always exits 0; the
// source gate's exit code is carried as evidence (source_exit_code).
func ReviewPack(opts Options) (string, int, error) {
	switch opts.Format {
	case "", "markdown", "json":
	default:
		return "", 2, fmt.Errorf("invalid --format %q (want markdown or json)", opts.Format)
	}
	// The pack always wants full evidence; policy flags stay at defaults.
	opts.DesignMetrics = true
	opts.NoGateIntegrity = false

	col, err := collectDiff(opts, true)
	if err != nil {
		return "", 2, err
	}
	p := col.p

	files, err := reviewPackChangedFiles(p, col.changes, col.baselineMods)
	if err != nil {
		return "", 2, err
	}
	contracts, err := reviewPackContracts(p)
	if err != nil {
		return "", 2, err
	}

	pack, err := reviewpack.Build(reviewpack.Input{
		SourceExitCode: DecideExit(col.rep, PolicyOptions{
			ReportOnly:     col.p.opts.ReportOnly,
			FailOnAdvisory: col.p.opts.FailOnAdvisory,
			FailOnGate:     col.p.opts.FailOnGate,
		}),
		Baseline:     col.baseline.MergeBase,
		Report:       col.rep,
		MetricsError: metricsErrorNote(col.rep),
		ChangedFiles: files,
		Contracts:    contracts,
	})
	if err != nil {
		return "", 2, err
	}
	switch opts.Format {
	case "json":
		out, err := reviewpack.RenderJSON(pack)
		if err != nil {
			return "", 2, err
		}
		return out, 0, nil
	default:
		return reviewpack.RenderMarkdown(pack), 0, nil
	}
}

// metricsErrorNote extracts the advisory design-metrics failure reason from
// the collection notes; empty when the delta block was collected.
func metricsErrorNote(rep *report.Report) string {
	if rep == nil || rep.DesignMetricsDelta != nil {
		return ""
	}
	const prefix = "design metrics delta skipped: "
	for _, n := range rep.Notes {
		if strings.HasPrefix(n, prefix) {
			return strings.TrimPrefix(n, prefix)
		}
	}
	return "design metrics delta unavailable"
}

// reviewPackChangedFiles scopes the original change set to --dir with the
// pack's ownership rule, sharing ONE ownership model with the gate's
// filterActiveChanges: the active-filtered set (baseline-aware deleted/
// rename-source ownership, synthetic deletions for active->inactive renames,
// stripped origins for inactive->active renames, dropped inactive nested
// modules) plus genuinely module-less in-scope files (non-Go and gate-only
// files with no owning discovered or baseline module; skip-dir paths inside
// an inactive module are not module-less).
type packScope struct {
	p        *prepared
	active   map[string]bool
	baseline []modules.Module
	inRoot   func(rel string) bool
	contains func(mod modules.Module, rel string) bool
}

func newPackScope(p *prepared, baselineMods []modules.Module) *packScope {
	s := &packScope{p: p, baseline: baselineMods, active: make(map[string]bool, len(p.mods)+len(baselineMods))}
	for _, m := range p.mods {
		s.active[modules.EvalSymlinks(m.AbsDir)] = true
	}
	// Mirror filterActiveChanges: baseline modules are active scope too
	// unless explicitly opted out, so deleted nested modules keep their
	// manifest entries under --multi-module auto/on.
	if p.opts.MultiModule != "off" {
		for _, m := range baselineMods {
			s.active[modules.EvalSymlinks(m.AbsDir)] = true
		}
	}
	s.inRoot = func(rel string) bool {
		abs := filepath.Join(p.gitRoot, filepath.FromSlash(rel))
		r, err := filepath.Rel(p.root, abs)
		return err == nil && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator))
	}
	s.contains = func(mod modules.Module, rel string) bool {
		abs := filepath.Join(p.gitRoot, filepath.FromSlash(rel))
		r, err := filepath.Rel(modules.EvalSymlinks(mod.AbsDir), abs)
		return err == nil && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator))
	}
	return s
}

// moduleLess reports whether rel is genuinely module-less for the pack: no
// discovered/baseline owner (after skip-dir filtering) and not physically
// inside an inactive module (skip-dir paths there are not module-less).
func (s *packScope) moduleLess(rel string) bool {
	if !s.inRoot(rel) {
		return false
	}
	abs := filepath.Join(s.p.gitRoot, filepath.FromSlash(rel))
	if modules.ForFile(s.p.discoveredMods, s.p.gitRoot, abs) != nil ||
		modules.ForFile(s.baseline, s.p.gitRoot, abs) != nil {
		return false
	}
	for _, m := range s.p.discoveredMods {
		if !s.active[modules.EvalSymlinks(m.AbsDir)] && s.contains(m, rel) {
			return false
		}
	}
	for _, m := range s.baseline {
		if !s.active[modules.EvalSymlinks(m.AbsDir)] && s.contains(m, rel) {
			return false
		}
	}
	return true
}

func reviewPackChangedFiles(p *prepared, changes *diff.Set, baselineMods []modules.Module) ([]reviewpack.ChangedFile, error) {
	s := newPackScope(p, baselineMods)
	// Base: exactly the gate's active-module filtering (shared ownership
	// semantics with filterActiveChanges).
	base := p.filterActiveChanges(baselineMods, changes)
	// Work on a private copy: entries of base may alias changes.Files and
	// the pack adjusts copy/rename origins below.
	out := &diff.Set{Files: make(map[string]*diff.FileChange, len(base.Files))}
	for rel, fc := range base.Files {
		if fc == nil {
			continue
		}
		cp := *fc
		out.Files[rel] = &cp
	}
	// Add genuinely module-less in-scope files, stripping rename/copy
	// origins outside the pack scope so an inactive-module origin is never
	// reported as an active one.
	for rel, fc := range changes.Files {
		if _, kept := out.Files[rel]; kept || fc == nil || !s.moduleLess(rel) {
			continue
		}
		cp := *fc
		if (cp.IsRenamed || cp.IsCopied) && cp.OldPath != "" && !s.moduleLess(cp.OldPath) {
			cp.IsRenamed = false
			cp.IsCopied = false
			cp.OldPath = ""
		}
		out.Files[rel] = &cp
	}
	// filterActiveChanges clears OldPath on every kept copy (it tracks
	// renames only); restore the origin when the copy source is
	// active-owned, else downgrade the entry to a plain added file.
	for rel, fc := range out.Files {
		if !fc.IsCopied {
			continue
		}
		orig := changes.Files[rel]
		if orig == nil || orig.OldPath == "" || !s.sourceActiveOwned(orig.OldPath) {
			fc.IsCopied = false
			fc.OldPath = ""
			continue
		}
		fc.OldPath = orig.OldPath
	}
	// The gate's filtered set retains in-scope go.mod boundary changes of
	// inactive modules (metrics needs them); the manifest must not. Drop
	// every entry that is neither active-owned nor module-less.
	for rel, fc := range out.Files {
		if !s.moduleLess(rel) && !s.activeOwned(rel, fc) {
			delete(out.Files, rel)
		}
	}
	return reviewpack.ChangedFilesFromSet(out, func(string, *diff.FileChange) bool { return true }), nil
}

// sourceActiveOwned reports whether a copy/rename origin belongs to an
// active module, resolving against the baseline modules first (a source in a
// since-deleted module keeps its original owner) and the discovered modules
// as fallback.
func (s *packScope) sourceActiveOwned(rel string) bool {
	abs := filepath.Join(s.p.gitRoot, filepath.FromSlash(rel))
	owner := modules.ForFile(s.baseline, s.p.gitRoot, abs)
	if owner == nil {
		owner = modules.ForFile(s.p.discoveredMods, s.p.gitRoot, abs)
	}
	return owner != nil && s.active[modules.EvalSymlinks(owner.AbsDir)]
}

// activeOwned reports whether rel is owned by an active module, resolving
// deletions and rename-out sources (rel is the origin path) against the
// baseline modules first so deleted nested modules never fall back to the
// enclosing active root module.
func (s *packScope) activeOwned(rel string, fc *diff.FileChange) bool {
	abs := filepath.Join(s.p.gitRoot, filepath.FromSlash(rel))
	owner := modules.ForFile(s.p.discoveredMods, s.p.gitRoot, abs)
	if fc != nil && (fc.IsDeleted || (fc.IsRenamed && fc.OldPath == rel)) {
		if mod := modules.ForFile(s.baseline, s.p.gitRoot, abs); mod != nil {
			owner = mod
		}
	}
	return owner != nil && s.active[modules.EvalSymlinks(owner.AbsDir)]
}

// reviewPackContracts resolves each active module's archcheck contract with
// effective boundary severities (CLI overrides and severity config win over
// the configured boundary severity).
func reviewPackContracts(p *prepared) ([]reviewpack.ArchitectureContract, error) {
	contracts := make([]reviewpack.ArchitectureContract, 0, len(p.mods))
	for _, m := range p.mods {
		aconfig := p.resolveArchcheckConfig(m)
		if aconfig == "" {
			contracts = append(contracts, reviewpack.ArchitectureContract{Module: m.RelDir, Status: "not_configured"})
			continue
		}
		contract, err := archcheck.LoadContract(aconfig)
		if err != nil {
			return nil, err
		}
		eng, err := p.newEngine(aconfig)
		if err != nil {
			return nil, err
		}
		ac := reviewpack.ArchitectureContract{
			Module:              m.RelDir,
			Status:              "configured",
			ConfigPath:          displayConfigPath(p.gitRoot, aconfig),
			ArchitectureSummary: contract.ArchitectureSummary,
			ProtectedPackages:   contract.ProtectedPackages,
			Boundaries:          make([]reviewpack.ContractBoundary, 0, len(contract.Boundaries)),
		}
		for _, b := range contract.Boundaries {
			sev := b.Severity
			if lvl, ok := eng.Lookup("ARCH004:" + b.Name); ok {
				sev = string(lvl)
			}
			ac.Boundaries = append(ac.Boundaries, reviewpack.ContractBoundary{
				Name:         b.Name,
				From:         b.From,
				DenyImports:  b.DenyImports,
				AllowImports: b.AllowImports,
				Severity:     sev,
				IgnoreTests:  b.IgnoreTests,
				Reason:       b.Reason,
			})
		}
		contracts = append(contracts, ac)
	}
	return contracts, nil
}

// displayConfigPath renders an absolute config path repo-relative when it is
// inside the git work tree, else as a basename (no machine paths in packs).
func displayConfigPath(gitRoot, cfg string) string {
	if rel, err := filepath.Rel(gitRoot, cfg); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return filepath.ToSlash(rel)
	}
	return filepath.Base(cfg)
}
