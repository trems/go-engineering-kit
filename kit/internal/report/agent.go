package report

import (
	"fmt"
	"sort"
	"strings"

	"github.com/trems/go-engineering-kit/kit/internal/explain"
)

// displayText renders untrusted report text as a single safe line: whitespace
// collapsed and header-like tokens defanged so finding/message content cannot
// spoof STATUS/FINDINGS/ERRORS/HINTS/RULE lines in the agent output.
func displayText(s string) string {
	s = normalizeMessage(s)
	return strings.NewReplacer(
		"STATUS:", "STATUS_",
		"FINDINGS (", "FINDINGS_ (",
		"ERRORS (", "ERRORS_ (",
		"HINTS:", "HINTS_",
		"RULE:", "RULE_",
		"EXCEPTIONS & SUPPRESSIONS (", "EXCEPTIONS_ (",
	).Replace(s)
}

// RenderAgent renders a compact, plain-text report aimed at an autonomous
// agent: a status header, an anti-gaming rule, run errors, exceptions and
// suppressions, ordered findings, and one deduplicated hint per fired rule.
func RenderAgent(r *Report) string {
	return renderAgent(r, RenderOptions{})
}

// renderAgent derives STATUS from the effective process exit code when one is
// provided (exit 0 = PASS), falling back to a findings-based heuristic.
func renderAgent(r *Report, opts RenderOptions) string {
	var b strings.Builder
	status := "PASS"
	if opts.ExitCode != nil {
		if *opts.ExitCode != 0 {
			status = "FAIL"
		}
	} else if r.Summary.Blocking > 0 || len(errorNotes(r.Notes)) > 0 {
		status = "FAIL"
	}
	fmt.Fprintf(&b, "STATUS: %s | cmd=%s | blocking=%d advisory=%d audit=%d gate=%d\n",
		status, r.Command, r.Summary.Blocking, r.Summary.Advisory, r.Summary.Audit, len(r.GateFindings))
	b.WriteString("RULE: Fix root causes; never weaken gates or add bare suppressions without a specific reason.\n")
	if r.Baseline != "" {
		fmt.Fprintf(&b, "baseline=%s\n", r.Baseline)
	}
	if len(r.Tags) > 0 {
		fmt.Fprintf(&b, "tags=%s\n", strings.Join(r.Tags, ","))
	}
	if bad := errorNotes(r.Notes); len(bad) > 0 {
		fmt.Fprintf(&b, "\nERRORS (%d):\n", len(bad))
		for _, note := range bad {
			fmt.Fprintf(&b, "- %s\n", displayText(note))
		}
	}
	if exc := agentExceptions(r); exc != "" {
		b.WriteString("\n")
		b.WriteString(exc)
	}
	writeAgentFindings(&b, r)
	writeAgentHints(&b, r)
	writeAgentImpactRadius(&b, r)
	return b.String()
}

// writeAgentImpactRadius appends the compact impact radius triage for touched
// packages so an agent sees how widely each change is used. Empty when no
// package has a measured impact radius.
func writeAgentImpactRadius(b *strings.Builder, r *Report) {
	if r.DesignMetricsDelta == nil {
		return
	}
	rows, total := impactTriageRows(r.DesignMetricsDelta.Packages)
	if len(rows) == 0 {
		return
	}
	if total > len(rows) {
		fmt.Fprintf(b, "\nIMPACT RADIUS (top %d of %d by transitive importers; +%d more omitted):\n", len(rows), total, total-len(rows))
	} else {
		fmt.Fprintf(b, "\nIMPACT RADIUS (top %d by transitive importers):\n", len(rows))
	}
	for _, row := range rows {
		fmt.Fprintf(b, "- %s (module %s) [%s, snapshot %s] direct=%d transitive=%d exported=%+d: %s\n",
			displayText(row.pkg), displayText(row.module), displayText(row.status), displayText(row.side),
			row.directFanIn, row.transitive, row.exportedDelta,
			displayText(formatImpactDirect(row.direct, row.directTruncated, row.directFanIn)))
	}
}

// agentExceptions renders the EXCEPTIONS & SUPPRESSIONS block: gate-integrity
// findings and positive suppression deltas (a suppression or enforcement
// change the reviewing agent must justify). Empty when there are none.
func agentExceptions(r *Report) string {
	deltas := suppressionDeltasOf(r)
	positive := 0
	for _, d := range deltas {
		if d.Delta > 0 {
			positive++
		}
	}
	if len(r.GateFindings) == 0 && positive == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "EXCEPTIONS & SUPPRESSIONS (%d):\n", len(r.GateFindings)+positive)
	for _, g := range r.GateFindings {
		detail := displayText(g.Text)
		if detail == "" && g.High {
			detail = "high-risk enforcement file modified"
		}
		fmt.Fprintf(&b, "- [%s] %s", g.Tag, CleanRelativePath(g.File, ""))
		if g.Line > 0 {
			fmt.Fprintf(&b, ":%d", g.Line)
		}
		if detail != "" {
			fmt.Fprintf(&b, ": %s", detail)
		}
		b.WriteByte('\n')
	}
	for _, d := range deltas {
		if d.Delta <= 0 {
			continue
		}
		fmt.Fprintf(&b, "- [SUPPRESSION-DELTA] %s (+%d: %s)\n", d.Package, d.Delta, formatSuppressionDeltaDetail(d))
	}
	return b.String()
}

func suppressionDeltasOf(r *Report) []SuppressionDelta {
	if r.DesignMetricsDelta == nil {
		return nil
	}
	return r.DesignMetricsDelta.SuppressionDeltas
}

func writeAgentFindings(b *strings.Builder, r *Report) {
	if len(r.Findings) == 0 {
		return
	}
	rank := map[string]int{"blocking": 0, "advisory": 1, "audit": 2}
	top := append([]Finding(nil), r.Findings...)
	sort.SliceStable(top, func(i, j int) bool { return rank[top[i].Severity] < rank[top[j].Severity] })
	fmt.Fprintf(b, "\nFINDINGS (%d):\n", len(top))
	for _, f := range top {
		loc := renderPath(r, f.File, f.Module)
		if loc != "" && f.Line > 0 {
			loc = fmt.Sprintf("%s:%d", loc, f.Line)
		}
		fmt.Fprintf(b, "- [%s] %s/%s", f.Severity, f.Tool, f.Rule)
		if loc != "" {
			fmt.Fprintf(b, " %s", loc)
		}
		fmt.Fprintf(b, ": %s\n", displayText(f.Message))
	}
}

func writeAgentHints(b *strings.Builder, r *Report) {
	fired := make(map[string]bool)
	for _, f := range r.Findings {
		fired[agentRuleBase(f.Rule)] = true
	}
	for _, g := range r.GateFindings {
		fired[g.Tag] = true
	}
	if len(fired) == 0 {
		return
	}
	ids := make([]string, 0, len(fired))
	for id := range fired {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	b.WriteString("\nHINTS:\n")
	for _, id := range ids {
		fmt.Fprintf(b, "- %s: %s\n", id, agentHint(id))
	}
}

// agentRuleBase strips a per-config rule name suffix such as
// "ARCH004:domain-no-infra" down to the stable rule ID.
func agentRuleBase(rule string) string {
	if i := strings.Index(rule, ":"); i >= 0 {
		return rule[:i]
	}
	return rule
}

// agentHint returns a concise single-line fix hint for a fired rule: the
// shared explain catalog is the single source of truth for every known ID
// (arch rules, gate tags, linters); anything else gets a generic instruction.
func agentHint(id string) string {
	if rule, ok := explain.Lookup(id); ok {
		fix := firstSentence(rule.Fix)
		const maxHint = 280
		if len(fix) > maxHint {
			fix = fix[:maxHint-3] + "..."
		}
		return fix
	}
	return "review each finding above and fix the root cause."
}

// firstSentence collapses whitespace and keeps text up to the first sentence
// boundary so hints stay single-line and compact. Abbreviation dots (e.g.,
// i.e., etc.) do not end the sentence.
func firstSentence(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	for i := 0; i+1 < len(s); i++ {
		if s[i] != '.' || s[i+1] != ' ' {
			continue
		}
		word := strings.ToLower(s[strings.LastIndexByte(s[:i], ' ')+1 : i])
		if word == "e.g" || word == "i.e" || word == "etc" {
			continue
		}
		return s[:i+1]
	}
	return s
}
