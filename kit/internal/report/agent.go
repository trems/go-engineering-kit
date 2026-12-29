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
	return b.String()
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
// explain SSOT for arch rules, a fixed one-liner for known linters and gate
// tags, and a generic instruction for anything else.
func agentHint(id string) string {
	if h, ok := archHint(id); ok {
		return h
	}
	if h, ok := linterHint(id); ok {
		return h
	}
	if h, ok := gateTagHint(id); ok {
		return h
	}
	return "review each finding above and fix the root cause."
}

func archHint(id string) (string, bool) {
	rule, ok := explain.Lookup(id)
	if !ok {
		return "", false
	}
	fix := firstSentence(rule.Fix)
	const maxHint = 260
	if len(fix) > maxHint {
		fix = fix[:maxHint-3] + "..."
	}
	return fix, true
}

// firstSentence collapses whitespace and keeps text up to the first sentence
// boundary so hints stay single-line and compact.
func firstSentence(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if i := strings.Index(s, ". "); i >= 0 {
		s = s[:i+1]
	}
	return s
}

// linterHint maps common golangci-lint rule names to one-line fix hints.
// A switch keeps this free of package-level mutable state.
func linterHint(id string) (string, bool) {
	switch id {
	case "errcheck":
		return "handle or explicitly ignore every returned error.", true
	case "wrapcheck":
		return "wrap errors from external packages with context before returning them.", true
	case "gosec":
		return "fix the security issue the rule flags (or use a vetted safe alternative); never blanket-nolint.", true
	case "revive":
		return "fix the style/correctness issue revive reports (naming, unused params, error handling).", true
	case "errorlint":
		return "use errors.Is/errors.As instead of == or type assertions on errors.", true
	case "govet":
		return "fix the go vet diagnostic (printf issues, copy locks, nilness, etc.).", true
	case "staticcheck":
		return "fix the staticcheck diagnostic; consult staticcheck.io for the exact check ID.", true
	case "ineffassign":
		return "remove or use the assigned value; the assignment has no effect.", true
	case "unused":
		return "delete the unused identifier or export it deliberately with a doc comment.", true
	case "misspell":
		return "fix the misspelled word.", true
	case "gofmt":
		return "run gofmt (or gofmt -s) on the file.", true
	case "gocritic":
		return "apply the gocritic suggestion; it flags questionable constructs and missed simplifications.", true
	case "exhaustive":
		return "handle every enum value in the switch (or add a default that preserves correctness).", true
	case "noctx":
		return "pass a context.Context to the HTTP/SQL/exec call.", true
	case "bodyclose":
		return "close the HTTP response body (check error paths too).", true
	case "sqlclosecheck":
		return "close rows/statements (defer Close) once they are no longer needed.", true
	case "nilerr":
		return "do not return nil when err != nil; handle or wrap the error.", true
	case "dupl":
		return "extract the duplicated code into a shared helper.", true
	case "gocyclo", "cyclop":
		return "reduce function complexity: extract helpers or simplify branching.", true
	case "funlen":
		return "split the long function into focused helpers.", true
	case "nestif":
		return "flatten deeply nested conditionals with early returns.", true
	case "gocognit":
		return "simplify the high-cognitive-complexity function: early returns and smaller helpers.", true
	case "unparam":
		return "remove the always-same parameter or start using it.", true
	case "unconvert":
		return "drop the redundant type conversion.", true
	case "dogsled":
		return "collapse runs of blank identifiers (_) in assignments or returns; name or drop the unused slots.", true
	case "forbidigo":
		return "use the approved alternative described in the forbidigo message.", true
	case "depguard":
		return "use an allowed dependency; the import is denied by depguard policy.", true
	case "nolintlint":
		return "make the nolint directive specific (name the linter), add an explanation, and remove unused directives.", true
	case "testpackage":
		return "keep tests in the separate foo_test package (testpackage flags tests placed in the same package).", true
	case "thelper":
		return "call t.Helper() and take *testing.T first in the test helper.", true
	case "tparallel":
		return "use t.Parallel() consistently in the test and its subtests; remove it where shared state makes parallelism unsafe.", true
	case "gochecknoglobals":
		return "avoid the package-level variable; pass state explicitly or use a constant.", true
	case "gochecknoinits":
		return "replace init() with an explicit setup function called from main.", true
	case "godot":
		return "end the comment with a period.", true
	case "lll":
		return "shorten the line (wrap the expression or restructure).", true
	case "tagliatelle":
		return "align struct tag naming with the configured convention.", true
	case "contextcheck":
		return "pass the parent context through instead of context.Background/TODO inside a function that has one.", true
	case "containedctx":
		return "do not store context.Context in a struct; pass it as a parameter.", true
	case "err113":
		return "use wrapped static errors (fmt.Errorf with %w) instead of dynamic error creation.", true
	case "mnd":
		return "name the magic number/string as a named constant.", true
	case "perfsprint":
		return "use the faster formatting alternative perfsprint suggests.", true
	case "intrange":
		return "use the Go 1.22 int range (for i := range n).", true
	case "modernize":
		return "apply the modern Go construct suggested by the modernize analyzer.", true
	case "gochecksumtype":
		return "handle every variant of the summed type (or add an exhaustive default that preserves correctness).", true
	case "rowserrcheck":
		return "check rows.Err() after iterating database rows.", true
	case "fatcontext":
		return "do not grow context.Context in loops; build derived contexts outside the loop.", true
	case "forcetypeassert":
		return "use the two-value type assertion and handle the failed case.", true
	case "musttag":
		return "add the missing serialization (json/yaml/xml/db) struct tags.", true
	case "nilnil":
		return "avoid returning (nil, nil); return an error or a typed zero value.", true
	case "interfacebloat":
		return "split or shrink the wide interface; define narrow consumer-side interfaces.", true
	}
	return "", false
}

// gateTagHint maps gate-integrity tags to one-line fix hints.
func gateTagHint(id string) (string, bool) {
	switch id {
	case "GATE-CONFIG":
		return "an enforcement config (golangci-lint/archcheck profile or kit-severity.yaml) was modified; revert the weakening or justify it in review.", true
	case "GATE-FILE":
		return "a high-risk enforcement file was modified; review the change against the gate contract.", true
	case "BARE-NOLINT":
		return "the bare //nolint is not allowed: name the linter and add a reason, or fix the root cause.", true
	case "DTO-MARKER":
		return "an added line carries the archcheck:dto marker; justify the DTO boundary or remove the marker.", true
	case "TEST-SKIP":
		return "an added line calls t.Skip/t.Skipf; do not skip tests to pass the gate.", true
	case "MAP-ANY-DOMAIN":
		return "an added line in a domain/core path uses map[string]any (or map[string]interface{}); use typed structures.", true
	case "EXCLUSION-RULE":
		return "a lint exclusion rule changed; do not widen exclusions without a specific reason.", true
	case "CROSSCONV-WEAKEN":
		return "crossconv.allow_to_basic was set to true; restore false or justify the brownfield exception.", true
	case "ANALYZER-DISABLED":
		return "an archcheck analyzer was disabled; keep analyzers on or justify the disablement.", true
	case "EXEMPTION-WIDEN":
		return "an exemption scope (allow_in_paths/allow_in_funcs/allow_target_packages, exclude_tests/ignore_tests, check-blank/check-type-assertions, ignore-package-globs/ignore-pkg-globs/exclude-rules) was widened; narrow it to the real exception.", true
	case "SEVERITY-DOWNGRADE":
		return "a rule severity was downgraded; restore the severity or justify the change in review.", true
	case "GITIGNORE-HIDDEN":
		return "untracked gate-enforcement files are hidden by a per-directory .gitignore; unhide them or justify.", true
	case "BUILD-TAG-ADDED":
		return "a //go:build or // +build directive was added in a non-generated .go file; remove it or justify excluding the file from default checks.", true
	case "TEST-FILE-DELETED":
		return "a *_test.go file was deleted or moved to a non-test/Go-ignored path; restore test coverage or justify the removal.", true
	case "SUPPRESSION-ADDED":
		return "3 or more named //nolint:<linter> or archcheck:dto suppressions were added; fix root causes instead of suppressing in bulk.", true
	}
	return "", false
}
