package metrics

import (
	"encoding/json"
	"fmt"
	"strings"
)

// SSOT design-metric thresholds. Every evaluation (signals, delta cues) and
// every human-readable explanation derives from these constants.
const (
	ShallowAPIMinExported   = 8
	ShallowAPIMaxDepth      = 15.0
	WideInterfaceMinMethods = 6
	HighFanOutMin           = 6
	LongFunctionMinLines    = 100

	// M8 audit-only signal thresholds.
	LayerCycleMaxReported            = 20
	ExportedAPIGrowthMinDelta        = 5
	ExportedAPIGrowthMinSmall        = 3
	ExportedAPIGrowthMinPct          = 50
	ExportedAPIAddedMin              = 10
	TemporalCouplingMaxCommits       = 200
	TemporalCouplingMaxPkgsPerCommit = 20
	TemporalCouplingMinCoChanges     = 3
	TemporalCouplingMinRatio         = 0.50
	TemporalCouplingMaxReported      = 10
	SuppressionInventoryMinCount     = 3

	// M8 diff impact radius (audit-only).
	HighImpactRadiusMin        = 5
	ImpactImporterDisplayLimit = 10
)

// MetricSpec documents one report.PackageMetrics field.
type MetricSpec struct {
	JSONField  string `json:"json_field"`
	Label      string `json:"label"`
	Formula    string `json:"formula"`
	Good       string `json:"good"`
	RedFlag    string `json:"red_flag"`
	Exception  string `json:"exception"`
	AntiGaming string `json:"anti_gaming"`
}

// SignalSpec documents one Review Radar signal.
type SignalSpec struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Condition string `json:"condition"`
	Hint      string `json:"hint"`
}

// DeltaCueSpec documents one PR diff delta regression cue.
type DeltaCueSpec struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Condition string `json:"condition"`
	Hint      string `json:"hint"`
}

// MetricSpecs returns the SSOT documentation of every reported metric.
func MetricSpecs() []MetricSpec {
	return []MetricSpec{
		{
			JSONField: "files", Label: "Files",
			Formula:    "count of non-test, non-generated .go files selected by build tags",
			Good:       "a handful of cohesive files per package",
			RedFlag:    "a package that keeps gaining files instead of concepts",
			Exception:  "protocol or table-heavy packages legitimately hold many small files",
			AntiGaming: "merging files without merging concepts does not improve design",
		},
		{
			JSONField: "impl_loc", Label: "Implementation LOC",
			Formula:    "non-empty, non-comment physical lines across the package's files",
			Good:       "proportional to the package's responsibility",
			RedFlag:    "LOC climbing much faster than exported behavior",
			Exception:  "generated files, tests, and data tables are excluded by construction",
			AntiGaming: "compressing code into dense one-liners is not simplification",
		},
		{
			JSONField: "exported_symbols", Label: "Exported Symbols",
			Formula:    "exported top-level funcs, methods, types, and const/var names",
			Good:       "the minimum surface that satisfies real callers",
			RedFlag:    "a surface that keeps growing without new callers",
			Exception:  "public libraries legitimately expose wide, stable APIs",
			AntiGaming: "unexporting without deleting logic only hides the cost",
		},
		{
			JSONField: "depth_ratio", Label: "Depth Ratio",
			Formula:    fmt.Sprintf("impl_loc / max(1, exported_symbols), rounded to 1 decimal; shallow-api fires at < %.1f with >= %d exported symbols", ShallowAPIMaxDepth, ShallowAPIMinExported),
			Good:       fmt.Sprintf(">= %.1f: implementation hides behind a small API", ShallowAPIMaxDepth),
			RedFlag:    fmt.Sprintf("< %.1f with >= %d exported symbols: a shallow API", ShallowAPIMaxDepth, ShallowAPIMinExported),
			Exception:  "deliberately flat utility packages (string helpers, pure data types)",
			AntiGaming: "deleting exported symbols still used by callers just moves the cost",
		},
		{
			JSONField: "internal_fan_in", Label: "Internal Fan-In",
			Formula:    "unique imports of this package from sibling packages of the same module",
			Good:       "many importers: the package is a real, load-bearing abstraction",
			RedFlag:    "zero fan-in with high fan-out: a pass-through or dead layer",
			Exception:  "leaves (main, cmd wiring) legitimately have zero fan-in",
			AntiGaming: "re-exporting symbols to fake fan-in adds a layer, not value",
		},
		{
			JSONField: "internal_fan_out", Label: "Internal Fan-Out",
			Formula:    fmt.Sprintf("unique sibling-package imports; high-fan-out fires at >= %d", HighFanOutMin),
			Good:       fmt.Sprintf("< %d: the package depends on a focused set of peers", HighFanOutMin),
			RedFlag:    fmt.Sprintf(">= %d: the package knows too much of the module", HighFanOutMin),
			Exception:  "orchestrators and wiring code legitimately coordinate many peers",
			AntiGaming: "hiding imports behind an intermediate package spreads the coupling",
		},
		{
			JSONField: "max_interface_methods", Label: "Max Interface Methods",
			Formula:    fmt.Sprintf("widest explicit method set among the package's top-level interfaces; wide-interface fires at >= %d", WideInterfaceMinMethods),
			Good:       fmt.Sprintf("< %d: interfaces stay consumer-sized", WideInterfaceMinMethods),
			RedFlag:    fmt.Sprintf(">= %d: a wide interface forces stub implementations", WideInterfaceMinMethods),
			Exception:  "stdlib-style broad interfaces (io.ReadWriteCloser) are conventional",
			AntiGaming: "splitting one interface into several in the same file keeps the width",
		},
		{
			JSONField: "top_functions", Label: "Top Functions",
			Formula:    fmt.Sprintf("longest non-test, non-generated function bodies; long-function fires at >= %d lines", LongFunctionMinLines),
			Good:       "functions short enough to hold in one read",
			RedFlag:    fmt.Sprintf("a function with >= %d lines mixing several concerns", LongFunctionMinLines),
			Exception:  "table-driven or declarative bodies are legitimate",
			AntiGaming: "splitting a function into sequential private helpers hides the length",
		},
	}
}

// SignalSpecs returns the SSOT documentation of the Review Radar signals.
func SignalSpecs() []SignalSpec {
	return []SignalSpec{
		{
			ID: "shallow-api", Label: "Shallow API",
			Condition: fmt.Sprintf("exported_symbols >= %d && depth_ratio < %.1f", ShallowAPIMinExported, ShallowAPIMaxDepth),
			Hint:      "legitimate for deliberately flat utility packages",
		},
		{
			ID: "wide-interface", Label: "Wide Interface",
			Condition: fmt.Sprintf("max_interface_methods >= %d", WideInterfaceMinMethods),
			Hint:      "legitimate for stdlib-style broad interfaces like io.ReadWriteCloser",
		},
		{
			ID: "high-fan-out", Label: "High Fan-Out",
			Condition: fmt.Sprintf("internal_fan_out >= %d", HighFanOutMin),
			Hint:      "legitimate for orchestrators and wiring code",
		},
		{
			ID: "long-function", Label: "Long Function",
			Condition: fmt.Sprintf("function lines >= %d", LongFunctionMinLines),
			Hint:      "legitimate for table-driven or declarative code",
		},
		{
			ID: "layer-cycle", Label: "Logical Layer Cycle",
			Condition: fmt.Sprintf("directed cycle between distinct logical layers (internal/<layer>, pkg/<layer>, cmd/<layer>, or top-level dir; capped at %d per module)", LayerCycleMaxReported),
			Hint:      "Go forbids package cycles, so cross-package layer cycles indicate architectural drift across boundaries",
		},
		{
			ID: "temporal-coupling", Label: "Temporal Coupling",
			Condition: fmt.Sprintf("package pair co-changed in >= %d non-merge commits with Jaccard ratio >= %.2f (last %d commits, ignoring bulk commits touching > %d packages)", TemporalCouplingMinCoChanges, TemporalCouplingMinRatio, TemporalCouplingMaxCommits, TemporalCouplingMaxPkgsPerCommit),
			Hint:      "legitimate for paired feature/adapter packages; otherwise indicates hidden coupling across boundaries",
		},
		{
			ID: "suppression-inventory", Label: "Suppression Inventory",
			Condition: fmt.Sprintf("non-generated package has >= %d suppressions (//nolint, // archcheck:dto, or testing Skip/Skipf/SkipNow); all non-zero packages are listed in suppressions", SuppressionInventoryMinCount),
			Hint:      "clusters of justified suppressions still indicate rule friction or local debt worth reviewing",
		},
	}
}

// DeltaCueSpecs returns the SSOT documentation of the PR delta cues.
func DeltaCueSpecs() []DeltaCueSpec {
	return []DeltaCueSpec{
		{
			ID: "depth-ratio-drop", Label: "Depth Ratio Drop",
			Condition: "modified && depth_ratio dropped && exported_symbols grew",
			Hint:      "the API surface widened faster than the implementation behind it",
		},
		{
			ID: "fan-out-growth", Label: "Fan-Out Growth",
			Condition: fmt.Sprintf("modified && internal_fan_out grew; added && internal_fan_out >= %d", HighFanOutMin),
			Hint:      "the change pulled more of the module into one package",
		},
		{
			ID: "interface-widening", Label: "Interface Widening",
			Condition: fmt.Sprintf("modified && max_interface_methods grew; added && max_interface_methods >= %d", WideInterfaceMinMethods),
			Hint:      "every implementation and test stub now needs the extra methods",
		},
		{
			ID: "new-long-function", Label: "New Long Function",
			Condition: fmt.Sprintf("function with lines >= %d in after and not already >= %d in before (by name)", LongFunctionMinLines, LongFunctionMinLines),
			Hint:      "the PR introduced a new function too long to review in one read",
		},
		{
			ID: "exported-api-growth", Label: "Exported API Growth",
			Condition: fmt.Sprintf("modified && (delta >= %d || (before > 0 && delta >= %d && growth >= %d%%)); added && exported_symbols >= %d", ExportedAPIGrowthMinDelta, ExportedAPIGrowthMinSmall, ExportedAPIGrowthMinPct, ExportedAPIAddedMin),
			Hint:      "the exported surface expanded meaningfully even if depth_ratio stayed flat; verify every new symbol needs callers outside the package",
		},
		{
			ID: "new-suppressions", Label: "New Suppressions",
			Condition: "touched package adds any non-generated //nolint, // archcheck:dto, or testing Skip/Skipf/SkipNow relative to merge-base",
			Hint:      "catches newly added suppression debt (including valid named //nolint directives) so reviewers verify each exception",
		},
		{
			ID: "dependency-drift", Label: "Dependency Drift",
			Condition: "direct module requirement added, removed, or version-changed in go.mod relative to merge-base (audit also summarizes direct/indirect counts per go.mod)",
			Hint:      "verify new or upgraded direct dependencies for necessity, maintenance, and scope",
		},
		{
			ID: "high-impact-radius", Label: "High Impact Radius",
			Condition: fmt.Sprintf("modified && transitive_importers >= %d (direct importers = internal_fan_in, displayed up to %d lexicographically sorted paths)", HighImpactRadiusMin, ImpactImporterDisplayLimit),
			Hint:      "widely used stable API is legitimate; verify the change carefully, and note that moving imports behind a facade does not remove the coupling",
		},
	}
}

// Explain renders the SSOT metric/signal/cue reference in the given format
// (text, json, or markdown).
func Explain(format string) (string, error) {
	switch format {
	case "text":
		return explainText(), nil
	case "json":
		data, err := json.MarshalIndent(struct {
			Metrics   []MetricSpec   `json:"metrics"`
			Signals   []SignalSpec   `json:"signals"`
			DeltaCues []DeltaCueSpec `json:"delta_cues"`
		}{MetricSpecs(), SignalSpecs(), DeltaCueSpecs()}, "", "  ")
		if err != nil {
			return "", err
		}
		return string(data) + "\n", nil
	case "markdown":
		return explainMarkdown(), nil
	default:
		return "", fmt.Errorf("invalid format %q (want text, json or markdown)", format)
	}
}

func explainText() string {
	var b strings.Builder
	b.WriteString("Design Metrics Reference (code-as-SSOT)\n\nMetrics:\n")
	for _, s := range MetricSpecs() {
		fmt.Fprintf(&b, "  %s (%s)\n    formula: %s\n    good: %s\n    red flag: %s\n    exception: %s\n    anti-gaming: %s\n",
			s.JSONField, s.Label, s.Formula, s.Good, s.RedFlag, s.Exception, s.AntiGaming)
	}
	b.WriteString("\nReview Radar signals:\n")
	for _, s := range SignalSpecs() {
		fmt.Fprintf(&b, "  %s (%s)\n    condition: %s\n    hint: %s\n", s.ID, s.Label, s.Condition, s.Hint)
	}
	b.WriteString("\nPR delta cues:\n")
	for _, s := range DeltaCueSpecs() {
		fmt.Fprintf(&b, "  %s (%s)\n    condition: %s\n    hint: %s\n", s.ID, s.Label, s.Condition, s.Hint)
	}
	return b.String()
}

func explainMarkdown() string {
	var b strings.Builder
	b.WriteString("# Design Metrics Reference\n\n## Metrics\n\n")
	b.WriteString("| Field | Label | Formula | Good | Red Flag | Exception | Anti-Gaming |\n|---|---|---|---|---|---|---|\n")
	for _, s := range MetricSpecs() {
		fmt.Fprintf(&b, "| `%s` | %s | %s | %s | %s | %s | %s |\n",
			mdEscape(s.JSONField), mdEscape(s.Label), mdEscape(s.Formula), mdEscape(s.Good),
			mdEscape(s.RedFlag), mdEscape(s.Exception), mdEscape(s.AntiGaming))
	}
	b.WriteString("\n## Review Radar Signals\n\n")
	for _, s := range SignalSpecs() {
		fmt.Fprintf(&b, "- **`%s`** (%s) — %s. %s\n", mdEscape(s.ID), mdEscape(s.Label), mdEscape(s.Condition), mdEscape(s.Hint))
	}
	b.WriteString("\n## PR Delta Cues\n\n")
	for _, s := range DeltaCueSpecs() {
		fmt.Fprintf(&b, "- **`%s`** (%s) — %s. %s\n", mdEscape(s.ID), mdEscape(s.Label), mdEscape(s.Condition), mdEscape(s.Hint))
	}
	return b.String()
}

// mdEscape escapes a string for use inside a Markdown table cell.
func mdEscape(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "|", "\\|"), "\n", " ")
}
