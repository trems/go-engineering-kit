package reviewpack

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/trems/go-engineering-kit/kit/internal/report"
)

// mdText escapes one untrusted repo-supplied string for safe inline Markdown
// embedding: control characters and newlines collapse to spaces so the text
// can never start a line, HTML/fence/pipe characters are neutralized, and
// trusted-looking status labels are defanged.
func mdText(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\r' || r == '\n' || r == '\t' || r < 0x20:
			b.WriteByte(' ')
		case r == '<':
			b.WriteString("&lt;")
		case r == '>':
			b.WriteString("&gt;")
		case r == '\\':
			// Escape before pipes so "\|" cannot become an escaped
			// backslash plus an unescaped cell delimiter.
			b.WriteString("&#92;")
		case r == '|':
			b.WriteString("\\|")
		case r == '`':
			b.WriteString("&#96;")
		default:
			b.WriteRune(r)
		}
	}
	out := b.String()
	out = strings.ReplaceAll(out, "STATUS:", "STATUS_")
	out = strings.ReplaceAll(out, "Source diff exit code:", "Source diff exit code_")
	out = strings.ReplaceAll(out, "Pack complete:", "Pack complete_")
	return out
}

// RenderJSON renders the pack as deterministic indented JSON.
func RenderJSON(p *Pack) (string, error) {
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return "", err
	}
	return string(data) + "\n", nil
}

// RenderMarkdown renders the review pack in the trusted section order:
// header, exceptions & suppressions, findings, changed scope, architecture
// contracts, review checklist, unavailable sections. Untrusted repo strings
// are always escaped before embedding.
func RenderMarkdown(p *Pack) string {
	var b strings.Builder
	b.WriteString("# gek review-pack\n\n")
	fmt.Fprintf(&b, "Source diff exit code: %d\n\n", p.SourceExitCode)
	fmt.Fprintf(&b, "Pack complete: %t\n\n", p.Complete)
	fmt.Fprintf(&b, "Baseline: `%s`\n\n", mdText(p.Baseline))
	writeHeaderSummary(&b, p)
	writeExceptions(&b, p)
	writeFindings(&b, p)
	writeChangedScope(&b, p)
	writeContracts(&b, p)
	writeChecklist(&b, p)
	writeUnavailable(&b, p)
	return b.String()
}

func writeHeaderSummary(b *strings.Builder, p *Pack) {
	rep := p.Report
	total, blocking, advisory, audit := 0, 0, 0, 0
	if rep != nil {
		total, blocking, advisory, audit = rep.Summary.Total, rep.Summary.Blocking, rep.Summary.Advisory, rep.Summary.Audit
	}
	fmt.Fprintf(b, "Findings: total=%d blocking=%d advisory=%d audit=%d\n\n", total, blocking, advisory, audit)
	if rep != nil {
		if len(rep.Tags) > 0 {
			fmt.Fprintf(b, "Tags: %s\n", mdText(strings.Join(rep.Tags, ", ")))
		}
		if len(rep.Modules) > 0 {
			fmt.Fprintf(b, "Modules: %s\n", mdText(strings.Join(rep.Modules, ", ")))
		}
		for _, note := range rep.Notes {
			fmt.Fprintf(b, "Note: %s\n", mdText(note))
		}
		if len(rep.Tags) > 0 || len(rep.Modules) > 0 || len(rep.Notes) > 0 {
			b.WriteByte('\n')
		}
	}
}

func writeExceptions(b *strings.Builder, p *Pack) {
	b.WriteString("## Exceptions & Suppressions\n\n")
	gateFindings := []report.GateFinding{}
	if p.Report != nil {
		gateFindings = p.Report.GateFindings
	}
	if len(gateFindings) == 0 {
		b.WriteString("Gate integrity: clean.\n\n")
	} else {
		fmt.Fprintf(b, "Gate-integrity findings (%d):\n\n", len(gateFindings))
		b.WriteString("| Tag | File | Line | Detail |\n|---|---|---:|---|\n")
		for _, g := range gateFindings {
			detail := g.Text
			if detail == "" && g.High {
				detail = "high-risk enforcement file modified"
			}
			fmt.Fprintf(b, "| `%s` | `%s` | %d | %s |\n", mdText(g.Tag), mdText(g.File), g.Line, mdText(detail))
		}
		b.WriteByte('\n')
	}
	if p.Report == nil || p.Report.DesignMetricsDelta == nil || len(p.Report.DesignMetricsDelta.SuppressionDeltas) == 0 {
		b.WriteString("No suppression deltas.\n\n")
		return
	}
	b.WriteString("Suppression deltas (package-level before/after net counts):\n\n")
	b.WriteString("| Package | Module | Before | After | Delta | Detail |\n|---|---|---:|---:|---:|---|\n")
	for _, s := range p.Report.DesignMetricsDelta.SuppressionDeltas {
		fmt.Fprintf(b, "| `%s` | `%s` | %d | %d | %+d | %s |\n",
			mdText(s.Package), mdText(s.Module), s.Before, s.After, s.Delta, mdText(suppressionDetail(s)))
	}
	b.WriteByte('\n')
}

// suppressionDetail formats the per-kind deltas, including mixed-sign values.
func suppressionDetail(s report.SuppressionDelta) string {
	var parts []string
	if s.NolintDelta != 0 {
		parts = append(parts, fmt.Sprintf("nolint=%+d", s.NolintDelta))
	}
	if s.DTODelta != 0 {
		parts = append(parts, fmt.Sprintf("archcheck_dto=%+d", s.DTODelta))
	}
	if s.SkipDelta != 0 {
		parts = append(parts, fmt.Sprintf("test_skip=%+d", s.SkipDelta))
	}
	if len(parts) == 0 {
		return "unchanged"
	}
	return strings.Join(parts, ", ")
}

func writeFindings(b *strings.Builder, p *Pack) {
	b.WriteString("## Findings\n\n")
	findings := []report.Finding{}
	if p.Report != nil {
		findings = p.Report.Findings
	}
	if len(findings) == 0 {
		b.WriteString("No findings.\n\n")
		return
	}
	b.WriteString("| Tool | Rule | Location | Severity | Message |\n|---|---|---|---|---|\n")
	for _, f := range findings {
		loc := f.File
		if f.Line > 0 {
			loc = fmt.Sprintf("%s:%d", f.File, f.Line)
		}
		fmt.Fprintf(b, "| %s | `%s` | `%s` | %s | %s |\n",
			mdText(f.Tool), mdText(f.Rule), mdText(loc), mdText(f.Severity), mdText(f.Message))
	}
	b.WriteByte('\n')
}

func writeChangedScope(b *strings.Builder, p *Pack) {
	b.WriteString("## Changed Scope\n\n")
	b.WriteString("| Path | Old Path | Status | Binary |\n|---|---|---|---|\n")
	if len(p.ChangedFiles) == 0 {
		b.WriteString("| (none) | | | |\n")
	}
	for _, f := range p.ChangedFiles {
		fmt.Fprintf(b, "| `%s` | %s | %s | %t |\n",
			mdText(f.Path), oldPathCell(f.OldPath), mdText(f.Status), f.Binary)
	}
	b.WriteByte('\n')

	var dmd *report.DesignMetricsDelta
	if p.Report != nil {
		dmd = p.Report.DesignMetricsDelta
	}
	if dmd == nil {
		b.WriteString("Design metrics delta: unavailable (see Unavailable Sections).\n\n")
		return
	}
	b.WriteString("**Implementation LOC** and exported-symbol deltas per touched package:\n\n")
	b.WriteString("| Package | Module | Status | Impl LOC | Exported | Fan In |\n|---|---|---|---:|---:|---:|\n")
	if len(dmd.Packages) == 0 {
		b.WriteString("| (none) | | | | | |\n")
	}
	for _, pk := range dmd.Packages {
		fmt.Fprintf(b, "| `%s` | `%s` | %s | %d → %d (%+d) | %d → %d (%+d) | %d → %d (%+d) |\n",
			mdText(pk.Package), mdText(pk.Module), mdText(pk.Status),
			pk.Before.ImplLOC, pk.After.ImplLOC, pk.Delta.ImplLOC,
			pk.Before.ExportedSymbols, pk.After.ExportedSymbols, pk.Delta.ExportedSymbols,
			pk.Before.InternalFanIn, pk.After.InternalFanIn, pk.Delta.InternalFanIn)
	}
	b.WriteByte('\n')

	writeImpactRadius(b, dmd)

	if len(dmd.DependencyDrift) > 0 {
		b.WriteString("**Dependency Drift**\n\n| Module | Status | Dependency | Before | After |\n|---|---|---|---|---|\n")
		for _, dc := range dmd.DependencyDrift {
			fmt.Fprintf(b, "| `%s` | %s | `%s` | `%s` | `%s` |\n",
				mdText(dc.Module), mdText(dc.Status), mdText(dc.Dependency), mdText(dc.Before), mdText(dc.After))
		}
		b.WriteByte('\n')
	}
	if len(dmd.Signals) > 0 {
		b.WriteString("**Signals**\n\n")
		for _, s := range dmd.Signals {
			fmt.Fprintf(b, "- `%s` (%s/%s): %s\n", mdText(s.ID), mdText(s.Module), mdText(s.Package), mdText(s.Message))
		}
		b.WriteByte('\n')
	}
}

func oldPathCell(oldPath string) string {
	if oldPath == "" {
		return ""
	}
	return "`" + mdText(oldPath) + "`"
}

// writeImpactRadius renders measured impact radius or the explicit
// not_available marker (never an inferred zero), using the same
// applicability predicate as Build.
func writeImpactRadius(b *strings.Builder, dmd *report.DesignMetricsDelta) {
	b.WriteString("**Impact Radius**\n\n")
	var rows []string
	missing := false
	for _, pk := range dmd.Packages {
		snap := impactSnapshot(pk)
		if snap == nil {
			missing = true
			continue
		}
		// Direct importer count is the measured fan-in (the displayed
		// list is capped); report the exact omitted count when truncated.
		direct := snap.DirectImporters
		directCount := pk.After.InternalFanIn
		if pk.Status == "deleted" {
			directCount = pk.Before.InternalFanIn
		}
		rows = append(rows, fmt.Sprintf("- `%s` (%s, %s): transitive importers=%d direct=%d (%s)",
			mdText(pk.Package), mdText(pk.Module), mdText(pk.Status), snap.TransitiveImporters,
			directCount, mdText(formatDirectImporters(direct, snap.DirectImportersTruncated, directCount))))
	}
	if len(rows) == 0 && !missing {
		b.WriteString("No touched packages.\n\n")
		return
	}
	for _, r := range rows {
		b.WriteString(r + "\n")
	}
	if missing {
		b.WriteString("- impact radius: not_available (not measured for every touched package; see Unavailable Sections)\n")
	}
	b.WriteByte('\n')
}

// formatDirectImporters renders the capped direct importer list with the
// exact omitted count when truncated (mirrors report.formatImpactDirect).
func formatDirectImporters(direct []string, truncated bool, directCount int) string {
	list := "(none)"
	if len(direct) > 0 {
		list = strings.Join(direct, ", ")
	}
	if omitted := directCount - len(direct); truncated && omitted > 0 {
		return fmt.Sprintf("%s (+%d omitted)", list, omitted)
	}
	return list
}

func writeContracts(b *strings.Builder, p *Pack) {
	b.WriteString("## Architecture Contracts\n\n")
	if len(p.ArchitectureContracts) == 0 {
		b.WriteString("No modules in scope.\n\n")
		return
	}
	for _, c := range p.ArchitectureContracts {
		fmt.Fprintf(b, "### Module `%s` — %s\n\n", mdText(c.Module), mdText(c.Status))
		if c.ConfigPath != "" {
			fmt.Fprintf(b, "- Config: `%s`\n", mdText(c.ConfigPath))
		}
		if c.ArchitectureSummary != "" {
			fmt.Fprintf(b, "- Architecture: %s\n", mdText(c.ArchitectureSummary))
		}
		if len(c.ProtectedPackages) > 0 {
			quoted := make([]string, len(c.ProtectedPackages))
			for i, pp := range c.ProtectedPackages {
				quoted[i] = "`" + mdText(pp) + "`"
			}
			fmt.Fprintf(b, "- Protected packages: %s\n", strings.Join(quoted, ", "))
		}
		if len(c.Boundaries) == 0 {
			b.WriteByte('\n')
			continue
		}
		b.WriteString("\n| Boundary | From | Deny Imports | Allow Imports | Severity | Ignore Tests | Reason |\n|---|---|---|---|---|---|---|\n")
		for _, bd := range c.Boundaries {
			fmt.Fprintf(b, "| `%s` | %s | %s | %s | %s | %t | %s |\n",
				mdText(bd.Name), patternList(bd.From), patternList(bd.DenyImports), patternList(bd.AllowImports),
				mdText(bd.Severity), bd.IgnoreTests, mdText(bd.Reason))
		}
		b.WriteByte('\n')
	}
}

func patternList(pats []string) string {
	if len(pats) == 0 {
		return ""
	}
	quoted := make([]string, len(pats))
	for i, pp := range pats {
		quoted[i] = "`" + mdText(pp) + "`"
	}
	return strings.Join(quoted, ", ")
}

func writeChecklist(b *strings.Builder, p *Pack) {
	b.WriteString("## Review Checklist\n\n")
	if len(p.Checklist) == 0 {
		b.WriteString("No review triggers fired.\n\n")
		return
	}
	for _, item := range p.Checklist {
		fmt.Fprintf(b, "- **%s** — review evidence: %s\n",
			mdText(item.ID), mdText(strings.Join(item.Evidence, ", ")))
	}
	b.WriteByte('\n')
}

func writeUnavailable(b *strings.Builder, p *Pack) {
	b.WriteString("## Unavailable Sections\n\n")
	if len(p.Unavailable) == 0 {
		b.WriteString("None.\n\n")
		return
	}
	b.WriteString("| Section | Status | Reason |\n|---|---|---|\n")
	for _, u := range p.Unavailable {
		fmt.Fprintf(b, "| `%s` | %s | %s |\n", mdText(u.Section), mdText(u.Status), mdText(u.Reason))
	}
	b.WriteByte('\n')
}
