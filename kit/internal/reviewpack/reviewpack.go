// Package reviewpack assembles the pure review-pack data model for Issue #20:
// a single collection's diff evidence, changed-file manifest, architecture
// contracts, and a review checklist. No I/O, no exec, no git.
package reviewpack

import (
	"fmt"
	"sort"
	"strings"

	"github.com/trems/go-engineering-kit/kit/internal/diff"
	"github.com/trems/go-engineering-kit/kit/internal/report"
)

// SchemaVersion is the review-pack JSON schema version.
const SchemaVersion = 1

// ChangedFile is one file in the review scope manifest.
type ChangedFile struct {
	Path    string `json:"path"`
	OldPath string `json:"old_path,omitempty"`
	Status  string `json:"status"`
	Binary  bool   `json:"binary,omitempty"`
}

// ContractBoundary is one architecture boundary with its effective severity.
type ContractBoundary struct {
	Name         string   `json:"name"`
	From         []string `json:"from"`
	DenyImports  []string `json:"deny_imports"`
	AllowImports []string `json:"allow_imports,omitempty"`
	Severity     string   `json:"severity"`
	IgnoreTests  bool     `json:"ignore_tests,omitempty"`
	Reason       string   `json:"reason,omitempty"`
}

// ArchitectureContract is one module's archcheck contract (or its absence).
type ArchitectureContract struct {
	Module              string             `json:"module"`
	Status              string             `json:"status"`
	ConfigPath          string             `json:"config_path,omitempty"`
	ArchitectureSummary string             `json:"architecture_summary,omitempty"`
	ProtectedPackages   []string           `json:"protected_packages,omitempty"`
	Boundaries          []ContractBoundary `json:"boundaries,omitempty"`
}

// ChecklistItem is one triggered review checklist entry with evidence refs.
type ChecklistItem struct {
	ID       string   `json:"id"`
	Evidence []string `json:"evidence"`
}

// UnavailableItem documents one section that could not be produced.
type UnavailableItem struct {
	Section string `json:"section"`
	Status  string `json:"status"`
	Reason  string `json:"reason,omitempty"`
}

// Pack is the complete review-pack document.
type Pack struct {
	SchemaVersion         int                    `json:"schema_version"`
	SourceExitCode        int                    `json:"source_exit_code"`
	Complete              bool                   `json:"complete"`
	Baseline              string                 `json:"baseline"`
	Report                *report.Report         `json:"report"`
	ChangedFiles          []ChangedFile          `json:"changed_files"`
	ArchitectureContracts []ArchitectureContract `json:"architecture_contracts"`
	Checklist             []ChecklistItem        `json:"checklist"`
	Unavailable           []UnavailableItem      `json:"unavailable"`
}

// Input is everything Build needs; all collection already happened.
type Input struct {
	SourceExitCode int
	Baseline       string
	Report         *report.Report
	// MetricsError is the advisory design-metrics failure reason; empty
	// when the delta block was collected.
	MetricsError string
	ChangedFiles []ChangedFile
	Contracts    []ArchitectureContract
}

// ChangedFilesFromSet converts a diff set into the manifest. Status priority
// is untracked > deleted > renamed > copied > added > modified; entries not
// accepted by scope are dropped; output is sorted by Path then OldPath.
func ChangedFilesFromSet(set *diff.Set, scope func(rel string, fc *diff.FileChange) bool) []ChangedFile {
	out := []ChangedFile{}
	if set == nil {
		return out
	}
	for rel, fc := range set.Files {
		if fc == nil || !scope(rel, fc) {
			continue
		}
		status := "modified"
		switch {
		case fc.IsUntracked:
			status = "untracked"
		case fc.IsDeleted:
			status = "deleted"
		case fc.IsRenamed:
			status = "renamed"
		case fc.IsCopied:
			status = "copied"
		case fc.IsNewFile:
			status = "added"
		}
		cf := ChangedFile{Path: rel, Status: status, Binary: fc.IsBinary}
		if (fc.IsRenamed || fc.IsCopied) && fc.OldPath != "" {
			cf.OldPath = fc.OldPath
		}
		out = append(out, cf)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return out[i].OldPath < out[j].OldPath
	})
	return out
}

// Build assembles the pack. It never mutates or completes the embedded
// source report, and never fabricates zero-value metrics: a metrics failure
// keeps Complete=false with explicit unavailable entries.
func Build(in Input) (*Pack, error) {
	rep := in.Report
	pack := &Pack{
		SchemaVersion:         SchemaVersion,
		SourceExitCode:        in.SourceExitCode,
		Complete:              true,
		Baseline:              in.Baseline,
		Report:                rep,
		ChangedFiles:          []ChangedFile{},
		ArchitectureContracts: []ArchitectureContract{},
		Checklist:             []ChecklistItem{},
		Unavailable:           []UnavailableItem{},
	}
	if in.MetricsError != "" {
		pack.Complete = false
		pack.Unavailable = append(pack.Unavailable,
			UnavailableItem{Section: "design_metrics_delta", Status: "unavailable", Reason: in.MetricsError},
			UnavailableItem{Section: "impact_radius", Status: "not_available", Reason: "design metrics delta unavailable: " + in.MetricsError},
		)
	}
	pack.ChangedFiles = append(pack.ChangedFiles, in.ChangedFiles...)
	pack.ArchitectureContracts = sortContracts(in.Contracts)

	var dmd *report.DesignMetricsDelta
	if rep != nil {
		dmd = rep.DesignMetricsDelta
	}
	// The metrics-failure branch already reports impact_radius as
	// not_available; only probe the delta block when metrics succeeded.
	if in.MetricsError == "" {
		if u, missing := missingImpactRadius(dmd); missing {
			pack.Unavailable = append(pack.Unavailable, u)
		}
	}
	pack.Checklist = buildChecklist(rep, in.ChangedFiles, in.Contracts)
	return pack, nil
}

// impactSnapshot returns the applicable impact-radius snapshot for one
// touched package: Before for deleted packages, After otherwise; nil when
// the optional #17 evidence is unavailable (never a fake zero).
func impactSnapshot(pk report.PackageMetricsDelta) *report.PackageImpactRadius {
	if pk.ImpactRadius == nil {
		return nil
	}
	if pk.Status == "deleted" {
		return pk.ImpactRadius.Before
	}
	return pk.ImpactRadius.After
}

// missingImpactRadius reports the explicit not_available entry when a touched
// package lacks its applicable impact-radius snapshot.
func missingImpactRadius(dmd *report.DesignMetricsDelta) (UnavailableItem, bool) {
	if dmd == nil {
		return UnavailableItem{}, false
	}
	for _, p := range dmd.Packages {
		if impactSnapshot(p) == nil {
			return UnavailableItem{
				Section: "impact_radius",
				Status:  "not_available",
				Reason:  "impact radius (#17) not measured for touched package " + p.Package,
			}, true
		}
	}
	return UnavailableItem{}, false
}

// gateChecklistTags are the gate-integrity tags that trigger the
// suppressions checklist item on their own.
//
//nolint:gochecknoglobals // fixed MVP trigger table
var gateChecklistTags = map[string]bool{
	"BARE-NOLINT": true, "DTO-MARKER": true, "TEST-SKIP": true, "SUPPRESSION-ADDED": true,
}

// apiImpactSignals are the design signals that trigger the api-impact item.
//
//nolint:gochecknoglobals // fixed MVP trigger table
var apiImpactSignals = map[string]bool{
	"high-impact-radius": true, "exported-api-growth": true,
}

// gateRef is one checklist evidence reference for a gate finding.
func gateRef(g report.GateFinding) string {
	if g.Line > 0 {
		return fmt.Sprintf("gate:%s:%s:%d", g.Tag, g.File, g.Line)
	}
	return fmt.Sprintf("gate:%s:%s", g.Tag, g.File)
}

// suppressionRef is one checklist evidence reference for a suppression delta.
func suppressionRef(s report.SuppressionDelta) string {
	return fmt.Sprintf("suppression:%s:%s", s.Module, s.Package)
}

// packageRef is one checklist evidence reference for a metrics delta package.
func packageRef(p report.PackageMetricsDelta) string {
	return fmt.Sprintf("metrics:%s:%s", p.Module, p.Package)
}

// signalRef is one checklist evidence reference for a design signal.
func signalRef(s report.DesignSignal) string {
	return fmt.Sprintf("signal:%s:%s:%s", s.ID, s.Module, s.Package)
}

// buildChecklist applies the MVP trigger table. Each ID is emitted at most
// once, in the fixed canonical order, with sorted unique evidence refs; no
// trigger means no entry.
func buildChecklist(rep *report.Report, changed []ChangedFile, contracts []ArchitectureContract) []ChecklistItem {
	out := []ChecklistItem{}
	add := func(id string, evidence []string) {
		sort.Strings(evidence)
		uniq := evidence[:0]
		for i, e := range evidence {
			if i == 0 || e != evidence[i-1] {
				uniq = append(uniq, e)
			}
		}
		out = append(out, ChecklistItem{ID: id, Evidence: uniq})
	}
	var dmd *report.DesignMetricsDelta
	var gate []report.GateFinding
	if rep != nil {
		dmd = rep.DesignMetricsDelta
		gate = rep.GateFindings
	}

	// gate-changes: any gate-integrity finding.
	if len(gate) > 0 {
		ev := make([]string, 0, len(gate))
		for _, g := range gate {
			ev = append(ev, gateRef(g))
		}
		add("gate-changes", ev)
	}

	// suppressions: positive per-kind suppression delta OR weakening gate tag.
	ev := suppressionGateEvidence(gate)
	if dmd != nil {
		for _, s := range dmd.SuppressionDeltas {
			if s.Delta > 0 || s.NolintDelta > 0 || s.DTODelta > 0 || s.SkipDelta > 0 {
				ev = append(ev, suppressionRef(s))
			}
		}
	}
	if len(ev) > 0 {
		add("suppressions", ev)
	}

	// api-impact: exported symbol growth OR high-impact design signals.
	if dmd != nil {
		ev := apiImpactEvidence(dmd)
		if len(ev) > 0 {
			add("api-impact", ev)
		}
	}

	// boundary-flow: a changed .go file plus a contract declaring boundaries.
	if hasBoundaryContract(contracts) {
		var ev []string
		for _, f := range changed {
			if strings.HasSuffix(f.Path, ".go") {
				ev = append(ev, f.Path)
			}
		}
		if len(ev) > 0 {
			add("boundary-flow", ev)
		}
	}
	return out
}

// suppressionGateEvidence collects gate findings carrying a suppression tag.
func suppressionGateEvidence(gate []report.GateFinding) []string {
	var ev []string
	for _, g := range gate {
		if gateChecklistTags[g.Tag] {
			ev = append(ev, gateRef(g))
		}
	}
	return ev
}

// apiImpactEvidence collects the api-impact evidence refs from one delta block.
func apiImpactEvidence(dmd *report.DesignMetricsDelta) []string {
	var ev []string
	for _, p := range dmd.Packages {
		if p.Delta.ExportedSymbols > 0 {
			ev = append(ev, packageRef(p))
		}
	}
	for _, s := range dmd.Signals {
		if apiImpactSignals[s.ID] {
			ev = append(ev, signalRef(s))
		}
	}
	return ev
}

// hasBoundaryContract reports whether any contract declares boundaries.
func hasBoundaryContract(contracts []ArchitectureContract) bool {
	for _, c := range contracts {
		if len(c.Boundaries) > 0 {
			return true
		}
	}
	return false
}

// sortContracts orders contracts by Module then ConfigPath, preserving the
// configured order of protected packages and boundaries.
func sortContracts(in []ArchitectureContract) []ArchitectureContract {
	out := append([]ArchitectureContract{}, in...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Module != out[j].Module {
			return out[i].Module < out[j].Module
		}
		return out[i].ConfigPath < out[j].ConfigPath
	})
	return out
}
