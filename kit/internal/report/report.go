// Package report defines the unified finding model, parsers, categorization,
// and text/JSON/Markdown renderers.
package report

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Finding is one normalized diagnostic.
type Finding struct {
	Tool           string `json:"tool"`
	Rule           string `json:"rule"`
	Severity       string `json:"severity"`
	ToolSeverity   string `json:"tool_severity,omitempty"`
	Module         string `json:"module"`
	Package        string `json:"package"`
	File           string `json:"file"`
	Line           int    `json:"line"`
	Column         int    `json:"column"`
	Category       string `json:"category"`
	Message        string `json:"message"`
	BaseRule       string `json:"-"`
	TaggedSeverity string `json:"-"`
	SourceLine     string `json:"-"`
}

// Summary aggregates finding counts.
type Summary struct {
	Total      int            `json:"total"`
	Blocking   int            `json:"blocking"`
	Advisory   int            `json:"advisory"`
	Audit      int            `json:"audit"`
	ByTool     map[string]int `json:"by_tool"`
	ByRule     map[string]int `json:"by_rule"`
	ByCategory map[string]int `json:"by_category"`
}

// ToolStat records per-tool execution totals for text output.
type ToolStat struct {
	Findings int  `json:"findings"`
	ExitCode int  `json:"exit_code"`
	Ran      bool `json:"ran"`
}

// GateFinding is one gate-integrity signal embedded in a diff report.
type GateFinding struct {
	Tag  string `json:"tag"`
	File string `json:"file"`
	Line int    `json:"line,omitempty"`
	Text string `json:"text,omitempty"`
	High bool   `json:"high,omitempty"`
}

// SkippedModule records one module not checked, with the reason.
type SkippedModule struct {
	Module string `json:"module"`
	Reason string `json:"reason"`
}

// ModulePlan separates discovered, selected, and actually checked modules.
type ModulePlan struct {
	Discovered []string        `json:"discovered"`
	Selected   []string        `json:"selected"`
	Checked    []string        `json:"checked"`
	Skipped    []SkippedModule `json:"skipped"`
}

// ReportContext records the invocation environment of a report.
type ReportContext struct {
	Dir            string `json:"dir,omitempty"`
	GitRoot        string `json:"git_root,omitempty"`
	Profile        string `json:"profile,omitempty"`
	MultiModule    string `json:"multi_module,omitempty"`
	WholeFiles     bool   `json:"whole_files,omitempty"`
	ReportOnly     bool   `json:"report_only,omitempty"`
	FailOnAdvisory bool   `json:"fail_on_advisory,omitempty"`
	RunTaggedTests bool   `json:"run_tagged_tests,omitempty"`
	GoWork         string `json:"go_work,omitempty"`
}

// PackageMetrics aggregates structural design telemetry for one Go package.
type PackageMetrics struct {
	Package             string  `json:"package"`
	Module              string  `json:"module"`
	Files               int     `json:"files"`
	ImplLOC             int     `json:"impl_loc"`
	ExportedSymbols     int     `json:"exported_symbols"`
	DepthRatio          float64 `json:"depth_ratio"`
	InternalFanIn       int     `json:"internal_fan_in"`
	InternalFanOut      int     `json:"internal_fan_out"`
	MaxInterfaceMethods int     `json:"max_interface_methods"`
}

// FunctionMetric locates one of the longest implementation functions.
type FunctionMetric struct {
	Module string `json:"module"`
	File   string `json:"file"`
	Line   int    `json:"line"`
	Name   string `json:"name"`
	Lines  int    `json:"lines"`
}

// DesignSignal is one Review Radar observation on a package or function.
type DesignSignal struct {
	ID      string `json:"id"`
	Module  string `json:"module"`
	Package string `json:"package"`
	File    string `json:"file,omitempty"`
	Line    int    `json:"line,omitempty"`
	Symbol  string `json:"symbol,omitempty"`
	Message string `json:"message"`
}

// PackageMetricsValues holds the numeric design metrics of one package
// snapshot (before, after, or their difference).
type PackageMetricsValues struct {
	Files               int     `json:"files"`
	ImplLOC             int     `json:"impl_loc"`
	ExportedSymbols     int     `json:"exported_symbols"`
	DepthRatio          float64 `json:"depth_ratio"`
	InternalFanIn       int     `json:"internal_fan_in"`
	InternalFanOut      int     `json:"internal_fan_out"`
	MaxInterfaceMethods int     `json:"max_interface_methods"`
}

// PackageImpactRadius measures how widely one package snapshot is used inside
// its module: the unique reverse-reachable importer count (transitive,
// excluding self) and the immediate importers, lexicographically sorted and
// capped for display.
type PackageImpactRadius struct {
	TransitiveImporters      int      `json:"transitive_importers"`
	DirectImporters          []string `json:"direct_importers"`
	DirectImportersTruncated bool     `json:"direct_importers_truncated"`
}

// PackageImpactRadiusDelta compares the impact radius before and after a PR;
// the absent side (added/deleted) serializes as null.
type PackageImpactRadiusDelta struct {
	Before *PackageImpactRadius `json:"before"`
	After  *PackageImpactRadius `json:"after"`
}

// PackageMetricsDelta compares one package's design metrics before and after
// a PR; Status is added, deleted, or modified.
type PackageMetricsDelta struct {
	Package      string                    `json:"package"`
	Module       string                    `json:"module"`
	Status       string                    `json:"status"`
	Before       PackageMetricsValues      `json:"before"`
	After        PackageMetricsValues      `json:"after"`
	Delta        PackageMetricsValues      `json:"delta"`
	Regressions  []string                  `json:"regressions,omitempty"`
	ImpactRadius *PackageImpactRadiusDelta `json:"impact_radius,omitempty"`
}

// LayerCycle describes a directed dependency cycle between distinct logical
// layers inside one Go module.
type LayerCycle struct {
	Module string   `json:"module"`
	Layers []string `json:"layers"`
	Edges  []string `json:"edges"`
}

// TemporalCouplingPair describes two Go packages frequently modified in the
// same non-merge commits.
type TemporalCouplingPair struct {
	PackageA      string  `json:"package_a"`
	PackageB      string  `json:"package_b"`
	CoChanges     int     `json:"co_changes"`
	CommitsA      int     `json:"commits_a"`
	CommitsB      int     `json:"commits_b"`
	CouplingRatio float64 `json:"coupling_ratio"`
}

// SuppressionCount inventories non-generated Go suppressions in one package.
type SuppressionCount struct {
	Module       string `json:"module"`
	Package      string `json:"package"`
	Nolint       int    `json:"nolint"`
	ArchcheckDTO int    `json:"archcheck_dto"`
	TestSkip     int    `json:"test_skip"`
	Total        int    `json:"total"`
}

// SuppressionDelta compares suppression counts before and after a diff for one
// touched package.
type SuppressionDelta struct {
	Module      string `json:"module"`
	Package     string `json:"package"`
	Before      int    `json:"before"`
	After       int    `json:"after"`
	Delta       int    `json:"delta"`
	NolintDelta int    `json:"nolint_delta,omitempty"`
	DTODelta    int    `json:"archcheck_dto_delta,omitempty"`
	SkipDelta   int    `json:"test_skip_delta,omitempty"`
}

// ModuleDepsSummary summarizes direct and indirect module requirements in go.mod.
type ModuleDepsSummary struct {
	Module   string `json:"module"`
	Direct   int    `json:"direct"`
	Indirect int    `json:"indirect"`
	Replace  int    `json:"replace,omitempty"`
}

// DependencyChange describes one direct dependency change in go.mod.
type DependencyChange struct {
	Module     string `json:"module"`
	Dependency string `json:"dependency"`
	Status     string `json:"status"`
	Before     string `json:"before,omitempty"`
	After      string `json:"after,omitempty"`
}

// DesignMetricsDelta is the optional --design-metrics PR diff delta block.
type DesignMetricsDelta struct {
	Packages          []PackageMetricsDelta `json:"packages"`
	Signals           []DesignSignal        `json:"signals,omitempty"`
	SuppressionDeltas []SuppressionDelta    `json:"suppression_deltas,omitempty"`
	DependencyDrift   []DependencyChange    `json:"dependency_drift,omitempty"`
}

// DesignMetrics is the optional --design-metrics telemetry block.
type DesignMetrics struct {
	Packages         []PackageMetrics       `json:"packages"`
	TopFunctions     []FunctionMetric       `json:"top_functions"`
	Signals          []DesignSignal         `json:"signals,omitempty"`
	LayerCycles      []LayerCycle           `json:"layer_cycles,omitempty"`
	TemporalCoupling []TemporalCouplingPair `json:"temporal_coupling,omitempty"`
	Suppressions     []SuppressionCount     `json:"suppressions,omitempty"`
	Dependencies     []ModuleDepsSummary    `json:"dependencies,omitempty"`
}

// Report is the JSON output schema shared by all commands.
type Report struct {
	Tool          string              `json:"tool"`
	Command       string              `json:"command"`
	Modules       []string            `json:"modules"`
	Tags          []string            `json:"tags"`
	Summary       Summary             `json:"summary"`
	Findings      []Finding           `json:"findings"`
	GateChecked   bool                `json:"gate_checked,omitempty"`
	GateFindings  []GateFinding       `json:"gate_findings"`
	ModulePlan    ModulePlan          `json:"module_plan"`
	Baseline      string              `json:"baseline,omitempty"`
	Context       *ReportContext      `json:"context,omitempty"`
	Versions      map[string]string   `json:"versions,omitempty"`
	Complete      bool                `json:"complete,omitempty"`
	ConfigDigests map[string]string   `json:"config_digests,omitempty"`
	PolicyDigest  string              `json:"policy_digest,omitempty"`
	ToolStats     map[string]ToolStat `json:"tool_stats,omitempty"`
	Notes         []string            `json:"notes,omitempty"`

	DesignMetrics *DesignMetrics `json:"design_metrics,omitempty"`

	DesignMetricsDelta *DesignMetricsDelta `json:"design_metrics_delta,omitempty"`
}

// NewReport builds a report with non-nil collections and computed summary.
func NewReport(command string, mods, tags []string, findings []Finding) *Report {
	if mods == nil {
		mods = []string{}
	}
	if tags == nil {
		tags = []string{}
	}
	if findings == nil {
		findings = []Finding{}
	}
	sortFindings(findings)
	r := &Report{
		Tool:         "gek",
		Command:      command,
		Modules:      mods,
		Tags:         tags,
		Findings:     findings,
		GateFindings: []GateFinding{},
	}
	r.ModulePlan = ModulePlan{
		Discovered: []string{},
		Selected:   []string{},
		Checked:    []string{},
		Skipped:    []SkippedModule{},
	}
	r.Summary = Summarize(findings)
	return r
}

// Summarize computes summary counters.
func Summarize(findings []Finding) Summary {
	s := Summary{
		Total:      len(findings),
		ByTool:     map[string]int{},
		ByRule:     map[string]int{},
		ByCategory: map[string]int{"prod": 0, "test": 0, "mock": 0, "generated": 0},
	}
	for _, f := range findings {
		switch f.Severity {
		case "blocking":
			s.Blocking++
		case "advisory":
			s.Advisory++
		case "audit":
			s.Audit++
		}
		s.ByTool[f.Tool]++
		s.ByRule[f.Rule]++
		if _, ok := s.ByCategory[f.Category]; ok {
			s.ByCategory[f.Category]++
		}
	}
	return s
}

func sortFindings(findings []Finding) {
	sort.SliceStable(findings, func(i, j int) bool {
		a, b := findings[i], findings[j]
		if a.File != b.File {
			return a.File < b.File
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		if a.Column != b.Column {
			return a.Column < b.Column
		}
		if a.Tool != b.Tool {
			return a.Tool < b.Tool
		}
		if a.Rule != b.Rule {
			return a.Rule < b.Rule
		}
		return a.Message < b.Message
	})
}

// Categorize classifies a file as generated, mock, test, or prod. The file is
// resolved against repoRoot when readable to detect generated headers.
func Categorize(file, repoRoot string) string {
	slash := filepath.ToSlash(file)
	base := filepath.Base(slash)
	if isGenerated(file, repoRoot) {
		return "generated"
	}
	if strings.HasSuffix(base, "_mock.go") || strings.HasPrefix(base, "mock_") || base == "mock.go" {
		return "mock"
	}
	segments := strings.Split(slash, "/")
	for _, seg := range segments[:len(segments)-1] {
		if seg == "mocks" {
			return "mock"
		}
	}
	if strings.HasSuffix(base, "_test.go") {
		return "test"
	}
	return "prod"
}

func isGenerated(file, repoRoot string) bool {
	path := file
	if !filepath.IsAbs(path) && repoRoot != "" {
		path = filepath.Join(repoRoot, filepath.FromSlash(file))
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	buf := make([]byte, 2048)
	n, _ := f.Read(buf)
	for _, line := range strings.Split(string(buf[:n]), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "// Code generated ") && strings.HasSuffix(line, "DO NOT EDIT.") {
			return true
		}
	}
	return false
}

// RenderJSON marshals the report as indented JSON.
func RenderJSON(r *Report) (string, error) {
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return "", err
	}
	return string(data) + "\n", nil
}

func showsToolStats(command string) bool {
	switch command {
	case "audit", "check", "verify", "test", "test-race":
		return true
	}
	return false
}

func toolStatOrder(stats map[string]ToolStat) []string {
	order := []string{"gofmt", "go-vet", "go-test", "golangci-lint", "archcheck"}
	seen := map[string]bool{}
	var out []string
	for _, tool := range order {
		if _, ok := stats[tool]; ok {
			out = append(out, tool)
			seen[tool] = true
		}
	}
	var rest []string
	for tool := range stats {
		if !seen[tool] {
			rest = append(rest, tool)
		}
	}
	sort.Strings(rest)
	return append(out, rest...)
}

// RenderText renders findings in clearly separated severity sections.
func RenderText(r *Report) string {
	var b strings.Builder
	if showsToolStats(r.Command) {
		for _, tool := range toolStatOrder(r.ToolStats) {
			st := r.ToolStats[tool]
			if !st.Ran {
				continue
			}
			fmt.Fprintf(&b, "%s: %d findings (exit %d)\n", tool, st.Findings, st.ExitCode)
		}
	}
	if r.Baseline != "" {
		fmt.Fprintf(&b, "baseline: %s\n", r.Baseline)
	}
	if len(r.Tags) > 0 {
		fmt.Fprintf(&b, "build tags: %s\n", strings.Join(r.Tags, ","))
	}
	for _, note := range r.Notes {
		b.WriteString(note)
		b.WriteByte('\n')
	}
	sections := []struct {
		sev   string
		title string
	}{
		{"blocking", "BLOCKING"},
		{"advisory", "ADVISORY"},
		{"audit", "AUDIT"},
	}
	for _, sec := range sections {
		var group []Finding
		for _, f := range r.Findings {
			if f.Severity == sec.sev {
				group = append(group, f)
			}
		}
		if len(group) == 0 {
			continue
		}
		fmt.Fprintf(&b, "%s (%d):\n", sec.title, len(group))
		for _, f := range group {
			b.WriteString("  " + FormatFindingLine(f) + "\n")
		}
	}
	if r.GateChecked {
		writeGateText(&b, r.GateFindings)
	}
	if r.DesignMetrics != nil {
		writeDesignMetricsText(&b, r.DesignMetrics)
		writeReviewRadarText(&b, r.DesignMetrics.Signals)
	}
	if r.DesignMetricsDelta != nil {
		writeDesignMetricsDeltaText(&b, r.DesignMetricsDelta)
		writeReviewRadarText(&b, r.DesignMetricsDelta.Signals)
	}
	if r.Command == "audit" {
		fmt.Fprintf(&b, "audit summary: golangci-lint=%d archcheck=%d blocking=%d advisory=%d audit=%d\n",
			r.Summary.ByTool["golangci-lint"], r.Summary.ByTool["archcheck"],
			r.Summary.Blocking, r.Summary.Advisory, r.Summary.Audit)
	} else {
		fmt.Fprintf(&b, "summary: total=%d blocking=%d advisory=%d audit=%d\n",
			r.Summary.Total, r.Summary.Blocking, r.Summary.Advisory, r.Summary.Audit)
	}
	return b.String()
}

// writeGateText renders the gate-integrity section of a diff report.
func writeGateText(b *strings.Builder, findings []GateFinding) {
	if len(findings) == 0 {
		b.WriteString("GATE INTEGRITY: clean\n")
		return
	}
	fmt.Fprintf(b, "GATE INTEGRITY (%d):\n", len(findings))
	for _, g := range findings {
		loc := g.File
		if g.Line > 0 {
			loc = fmt.Sprintf("%s:%d", loc, g.Line)
		}
		if g.Text != "" {
			fmt.Fprintf(b, "  [%s] %s: %s\n", g.Tag, loc, g.Text)
		} else {
			fmt.Fprintf(b, "  [%s] %s\n", g.Tag, loc)
		}
	}
}

// writeGateMarkdown renders the gate-integrity section of a markdown report.
func writeGateMarkdown(b *strings.Builder, findings []GateFinding) {
	if len(findings) == 0 {
		b.WriteString("Gate integrity: clean.\n\n")
		return
	}
	fmt.Fprintf(b, "## Gate Integrity (%d)\n\n", len(findings))
	b.WriteString("| Tag | File | Line | Detail |\n|---|---|---:|---|\n")
	for _, g := range findings {
		line := ""
		if g.Line > 0 {
			line = fmt.Sprintf("%d", g.Line)
		}
		detail := g.Text
		if detail == "" && g.High {
			detail = "high-risk enforcement file modified"
		}
		fmt.Fprintf(b, "| `%s` | `%s` | %s | %s |\n", mdEscape(g.Tag), mdEscape(g.File), line, mdEscape(detail))
	}
	b.WriteByte('\n')
}

// writeDesignMetricsText renders a compact design telemetry block.
func writeDesignMetricsText(b *strings.Builder, dm *DesignMetrics) {
	fmt.Fprintln(b, "Design Metrics:")
	for _, p := range dm.Packages {
		fmt.Fprintf(b, "  %s (module %s): files=%d impl_loc=%d exported=%d depth_ratio=%.1f fan_in=%d fan_out=%d max_iface_methods=%d\n",
			p.Package, p.Module, p.Files, p.ImplLOC, p.ExportedSymbols, p.DepthRatio,
			p.InternalFanIn, p.InternalFanOut, p.MaxInterfaceMethods)
	}
	fmt.Fprintln(b, "Top Functions:")
	for _, fn := range dm.TopFunctions {
		fmt.Fprintf(b, "  %s:%d %s (%d lines)\n", fn.File, fn.Line, fn.Name, fn.Lines)
	}
	if len(dm.LayerCycles) > 0 {
		fmt.Fprintln(b, "Layer Cycles:")
		for _, c := range dm.LayerCycles {
			fmt.Fprintf(b, "  module %s: %s (edges: %s)\n", c.Module, strings.Join(c.Layers, " -> "), strings.Join(c.Edges, "; "))
		}
	}
	if len(dm.TemporalCoupling) > 0 {
		fmt.Fprintln(b, "Temporal Coupling:")
		for _, tc := range dm.TemporalCoupling {
			fmt.Fprintf(b, "  %s <-> %s: co_changes=%d commits_a=%d commits_b=%d ratio=%.2f\n",
				tc.PackageA, tc.PackageB, tc.CoChanges, tc.CommitsA, tc.CommitsB, tc.CouplingRatio)
		}
	}
	if len(dm.Suppressions) > 0 {
		fmt.Fprintln(b, "Suppressions:")
		for _, s := range dm.Suppressions {
			fmt.Fprintf(b, "  %s (module %s): total=%d nolint=%d archcheck_dto=%d test_skip=%d\n",
				s.Package, s.Module, s.Total, s.Nolint, s.ArchcheckDTO, s.TestSkip)
		}
	}
	if len(dm.Dependencies) > 0 {
		fmt.Fprintln(b, "Dependencies:")
		for _, d := range dm.Dependencies {
			if d.Replace > 0 {
				fmt.Fprintf(b, "  module %s: direct=%d indirect=%d replace=%d\n", d.Module, d.Direct, d.Indirect, d.Replace)
			} else {
				fmt.Fprintf(b, "  module %s: direct=%d indirect=%d\n", d.Module, d.Direct, d.Indirect)
			}
		}
	}
}

// writeReviewRadarText renders the Review Radar signals (when present) plus
// the SSOT --explain-metrics hint.
func writeReviewRadarText(b *strings.Builder, signals []DesignSignal) {
	if len(signals) > 0 {
		fmt.Fprintln(b, "Review Radar:")
		for _, s := range signals {
			fmt.Fprintf(b, "  [%s] %s: %s\n", s.ID, s.Package, s.Message)
		}
	}
	fmt.Fprintln(b, "Run with --explain-metrics for metric definitions and thresholds.")
}

// writeDesignMetricsDeltaText renders the per-package PR diff delta block.
func writeDesignMetricsDeltaText(b *strings.Builder, d *DesignMetricsDelta) {
	fmt.Fprintln(b, "Design Metrics Delta:")
	for _, p := range d.Packages {
		fmt.Fprintf(b, "  %s (module %s): %s\n", p.Package, p.Module, p.Status)
		fmt.Fprintf(b, "    before: files=%d impl_loc=%d exported=%d depth_ratio=%.1f fan_in=%d fan_out=%d max_iface_methods=%d\n",
			p.Before.Files, p.Before.ImplLOC, p.Before.ExportedSymbols, p.Before.DepthRatio,
			p.Before.InternalFanIn, p.Before.InternalFanOut, p.Before.MaxInterfaceMethods)
		fmt.Fprintf(b, "    after:  files=%d impl_loc=%d exported=%d depth_ratio=%.1f fan_in=%d fan_out=%d max_iface_methods=%d\n",
			p.After.Files, p.After.ImplLOC, p.After.ExportedSymbols, p.After.DepthRatio,
			p.After.InternalFanIn, p.After.InternalFanOut, p.After.MaxInterfaceMethods)
		fmt.Fprintf(b, "    delta:  files=%+d impl_loc=%+d exported=%+d depth_ratio=%+.1f fan_in=%+d fan_out=%+d max_iface_methods=%+d\n",
			p.Delta.Files, p.Delta.ImplLOC, p.Delta.ExportedSymbols, p.Delta.DepthRatio,
			p.Delta.InternalFanIn, p.Delta.InternalFanOut, p.Delta.MaxInterfaceMethods)
		for _, reg := range p.Regressions {
			fmt.Fprintf(b, "    regression: %s\n", reg)
		}
	}
	if len(d.SuppressionDeltas) > 0 {
		fmt.Fprintln(b, "Suppression Deltas:")
		for _, s := range d.SuppressionDeltas {
			fmt.Fprintf(b, "  %s (module %s): %d -> %d (%+d; %s)\n",
				s.Package, s.Module, s.Before, s.After, s.Delta, formatSuppressionDeltaDetail(s))
		}
	}
	if len(d.DependencyDrift) > 0 {
		fmt.Fprintln(b, "Dependency Drift:")
		for _, dc := range d.DependencyDrift {
			fmt.Fprintf(b, "  module %s: %s %s (%s)\n", dc.Module, dc.Status, dc.Dependency, formatDependencyChangeVersion(dc))
		}
	}
	writeImpactRadiusText(b, d)
}

// impactTriageLimit caps the compact impact radius section.
const impactTriageLimit = 10

// impactTriageRow is one prepared row of the compact impact radius section:
// the applicable snapshot side (after for added/modified, before/baseline for
// deleted) with its fan-in and signed exported-symbol delta.
type impactTriageRow struct {
	pkg, module, status, side string
	direct                    []string
	directTruncated           bool
	directFanIn               int
	transitive                int
	exportedDelta             int
}

// impactTriageRows prepares the impact section rows: packages with a measured
// applicable snapshot, sorted by transitive importers desc then module/package,
// capped at impactTriageLimit. The input slice is never mutated.
func impactTriageRows(pkgs []PackageMetricsDelta) ([]impactTriageRow, int) {
	rows := []impactTriageRow{}
	for _, p := range pkgs {
		if p.ImpactRadius == nil {
			continue
		}
		side, snap, fanIn := "after", p.ImpactRadius.After, p.After.InternalFanIn
		if p.Status == "deleted" {
			side, snap, fanIn = "before", p.ImpactRadius.Before, p.Before.InternalFanIn
		}
		if snap == nil {
			continue
		}
		rows = append(rows, impactTriageRow{
			pkg: p.Package, module: p.Module, status: p.Status, side: side,
			direct: snap.DirectImporters, directTruncated: snap.DirectImportersTruncated,
			directFanIn: fanIn, transitive: snap.TransitiveImporters,
			exportedDelta: p.Delta.ExportedSymbols,
		})
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].transitive != rows[j].transitive {
			return rows[i].transitive > rows[j].transitive
		}
		if rows[i].module != rows[j].module {
			return rows[i].module < rows[j].module
		}
		return rows[i].pkg < rows[j].pkg
	})
	total := len(rows)
	if total > impactTriageLimit {
		rows = rows[:impactTriageLimit]
	}
	return rows, total
}

// formatImpactDirect renders the direct importer list with the exact omitted
// count when truncated.
func formatImpactDirect(direct []string, truncated bool, directCount int) string {
	list := "(none)"
	if len(direct) > 0 {
		list = strings.Join(direct, ", ")
	}
	if omitted := directCount - len(direct); truncated && omitted > 0 {
		return fmt.Sprintf("%s (+%d omitted)", list, omitted)
	}
	return list
}

// writeImpactRadiusText renders the compact impact radius section after the
// delta table in text format.
func writeImpactRadiusText(b *strings.Builder, d *DesignMetricsDelta) {
	rows, total := impactTriageRows(d.Packages)
	if len(rows) == 0 {
		return
	}
	b.WriteByte('\n')
	if total > len(rows) {
		fmt.Fprintf(b, "Impact Radius (top %d of %d by transitive importers; +%d more packages omitted):\n",
			len(rows), total, total-len(rows))
	} else {
		fmt.Fprintf(b, "Impact Radius (top %d by transitive importers):\n", len(rows))
	}
	for _, r := range rows {
		fmt.Fprintf(b, "  %s (module %s): %s snapshot=%s direct=%d transitive=%d exported=%+d\n",
			r.pkg, r.module, r.status, r.side, r.directFanIn, r.transitive, r.exportedDelta)
		fmt.Fprintf(b, "    direct importers: %s\n", formatImpactDirect(r.direct, r.directTruncated, r.directFanIn))
	}
}

func formatSuppressionDeltaDetail(s SuppressionDelta) string {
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

func formatDependencyChangeVersion(dc DependencyChange) string {
	switch dc.Status {
	case "added":
		return dc.After
	case "removed":
		return dc.Before
	default:
		return dc.Before + " -> " + dc.After
	}
}

// writeDesignMetricsMarkdown renders the design telemetry tables.
func writeDesignMetricsMarkdown(b *strings.Builder, dm *DesignMetrics) {
	b.WriteString("## Design Metrics\n\n")
	b.WriteString("| Package | Module | Files | Impl LOC | Exported | Depth Ratio | Fan In | Fan Out | Max Iface Methods |\n")
	b.WriteString("|---|---|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, p := range dm.Packages {
		fmt.Fprintf(b, "| `%s` | `%s` | %d | %d | %d | %.1f | %d | %d | %d |\n",
			mdEscape(p.Package), mdEscape(p.Module), p.Files, p.ImplLOC, p.ExportedSymbols, p.DepthRatio,
			p.InternalFanIn, p.InternalFanOut, p.MaxInterfaceMethods)
	}
	b.WriteString("\n**Top Functions**\n\n| Location | Name | Lines |\n|---|---|---:|\n")
	for _, fn := range dm.TopFunctions {
		fmt.Fprintf(b, "| `%s:%d` | `%s` | %d |\n", mdEscape(fn.File), fn.Line, mdEscape(fn.Name), fn.Lines)
	}
	if len(dm.LayerCycles) > 0 {
		b.WriteString("\n**Layer Cycles**\n\n| Module | Cycle | Sample Edges |\n|---|---|---|\n")
		for _, c := range dm.LayerCycles {
			fmt.Fprintf(b, "| `%s` | `%s` | %s |\n",
				mdEscape(c.Module), mdEscape(strings.Join(c.Layers, " -> ")), mdEscape(strings.Join(c.Edges, "; ")))
		}
	}
	if len(dm.TemporalCoupling) > 0 {
		b.WriteString("\n**Temporal Coupling**\n\n| Package A | Package B | Co-Changes | Commits A | Commits B | Ratio |\n|---|---|---:|---:|---:|---:|\n")
		for _, tc := range dm.TemporalCoupling {
			fmt.Fprintf(b, "| `%s` | `%s` | %d | %d | %d | %.2f |\n",
				mdEscape(tc.PackageA), mdEscape(tc.PackageB), tc.CoChanges, tc.CommitsA, tc.CommitsB, tc.CouplingRatio)
		}
	}
	if len(dm.Suppressions) > 0 {
		b.WriteString("\n**Suppressions**\n\n| Package | Module | Total | nolint | archcheck:dto | t.Skip |\n|---|---|---:|---:|---:|---:|\n")
		for _, s := range dm.Suppressions {
			fmt.Fprintf(b, "| `%s` | `%s` | %d | %d | %d | %d |\n",
				mdEscape(s.Package), mdEscape(s.Module), s.Total, s.Nolint, s.ArchcheckDTO, s.TestSkip)
		}
	}
	if len(dm.Dependencies) > 0 {
		b.WriteString("\n**Dependencies**\n\n| Module | Direct | Indirect | Replace |\n|---|---:|---:|---:|\n")
		for _, d := range dm.Dependencies {
			fmt.Fprintf(b, "| `%s` | %d | %d | %d |\n",
				mdEscape(d.Module), d.Direct, d.Indirect, d.Replace)
		}
	}
	b.WriteByte('\n')
}

// writeReviewRadarMarkdown renders the Review Radar signals (when present)
// plus the SSOT --explain-metrics hint.
func writeReviewRadarMarkdown(b *strings.Builder, signals []DesignSignal) {
	if len(signals) > 0 {
		b.WriteString("## Review Radar\n\n")
		for _, s := range signals {
			fmt.Fprintf(b, "- `%s` (%s): %s\n", mdEscape(s.ID), mdEscape(s.Package), mdEscape(s.Message))
		}
		b.WriteByte('\n')
	}
	b.WriteString("Run with `--explain-metrics` for metric definitions and thresholds.\n\n")
}

// writeDesignMetricsDeltaMarkdown renders the per-package PR diff delta table.
func writeDesignMetricsDeltaMarkdown(b *strings.Builder, d *DesignMetricsDelta) {
	b.WriteString("## Design Metrics Delta\n\n")
	b.WriteString("| Package | Module | Status | Impl LOC | Exported | Depth Ratio | Fan In | Fan Out | Max Iface |\n")
	b.WriteString("|---|---|---|---:|---:|---:|---:|---:|---:|\n")
	for _, p := range d.Packages {
		fmt.Fprintf(b, "| `%s` | `%s` | %s | %d → %d (%+d) | %d → %d (%+d) | %.1f → %.1f (%+.1f) | %d → %d (%+d) | %d → %d (%+d) | %d → %d (%+d) |\n",
			mdEscape(p.Package), mdEscape(p.Module), mdEscape(p.Status),
			p.Before.ImplLOC, p.After.ImplLOC, p.Delta.ImplLOC,
			p.Before.ExportedSymbols, p.After.ExportedSymbols, p.Delta.ExportedSymbols,
			p.Before.DepthRatio, p.After.DepthRatio, p.Delta.DepthRatio,
			p.Before.InternalFanIn, p.After.InternalFanIn, p.Delta.InternalFanIn,
			p.Before.InternalFanOut, p.After.InternalFanOut, p.Delta.InternalFanOut,
			p.Before.MaxInterfaceMethods, p.After.MaxInterfaceMethods, p.Delta.MaxInterfaceMethods)
	}
	var regs []string
	for _, p := range d.Packages {
		for _, reg := range p.Regressions {
			regs = append(regs, fmt.Sprintf("- `%s`: %s", mdEscape(p.Package), mdEscape(reg)))
		}
	}
	if len(regs) > 0 {
		b.WriteString("\n**Regressions**\n\n")
		for _, reg := range regs {
			b.WriteString(reg + "\n")
		}
	}
	if len(d.SuppressionDeltas) > 0 {
		b.WriteString("\n**Suppression Deltas**\n\n| Package | Module | Before | After | Delta | Detail |\n|---|---|---:|---:|---:|---|\n")
		for _, s := range d.SuppressionDeltas {
			fmt.Fprintf(b, "| `%s` | `%s` | %d | %d | %+d | %s |\n",
				mdEscape(s.Package), mdEscape(s.Module), s.Before, s.After, s.Delta, mdEscape(formatSuppressionDeltaDetail(s)))
		}
	}
	if len(d.DependencyDrift) > 0 {
		b.WriteString("\n**Dependency Drift**\n\n| Module | Status | Dependency | Before | After |\n|---|---|---|---|---|\n")
		for _, dc := range d.DependencyDrift {
			fmt.Fprintf(b, "| `%s` | %s | `%s` | `%s` | `%s` |\n",
				mdEscape(dc.Module), mdEscape(dc.Status), mdEscape(dc.Dependency), mdEscape(dc.Before), mdEscape(dc.After))
		}
	}
	writeImpactRadiusMarkdown(b, d)
	b.WriteByte('\n')
}

// writeImpactRadiusMarkdown renders the compact impact radius section after
// the delta tables in markdown format.
func writeImpactRadiusMarkdown(b *strings.Builder, d *DesignMetricsDelta) {
	rows, total := impactTriageRows(d.Packages)
	if len(rows) == 0 {
		return
	}
	b.WriteString("\n**Impact Radius**\n\n")
	if total > len(rows) {
		fmt.Fprintf(b, "Top %d of %d touched packages by transitive importers; +%d more packages omitted.\n\n",
			len(rows), total, total-len(rows))
	}
	b.WriteString("| Package | Module | Status | Snapshot | Direct | Transitive | Exported | Direct importers |\n")
	b.WriteString("|---|---|---|---|---:|---:|---:|---|\n")
	for _, r := range rows {
		fmt.Fprintf(b, "| `%s` | `%s` | %s | %s | %d | %d | %+d | %s |\n",
			mdEscape(r.pkg), mdEscape(r.module), mdEscape(r.status), mdEscape(r.side),
			r.directFanIn, r.transitive, r.exportedDelta, mdEscape(formatImpactDirect(r.direct, r.directTruncated, r.directFanIn)))
	}
}

// FormatFindingLine formats one finding preserving linter suffixes and
// archcheck [ARCHxxx] tags.
func FormatFindingLine(f Finding) string {
	loc := f.File
	if f.Line > 0 {
		loc = fmt.Sprintf("%s:%d", loc, f.Line)
		if f.Column > 0 {
			loc = fmt.Sprintf("%s:%d", loc, f.Column)
		}
	}
	if f.Tool == "archcheck" {
		return fmt.Sprintf("%s: [%s] %s", loc, f.Rule, f.Message)
	}
	if f.Tool == "golangci-lint" {
		return fmt.Sprintf("%s: %s (%s)", loc, f.Message, f.Rule)
	}
	rule := f.Rule
	if rule != "" {
		rule = "[" + rule + "] "
	}
	if loc == "" {
		return fmt.Sprintf("%s%s", rule, f.Message)
	}
	return fmt.Sprintf("%s: %s%s", loc, rule, f.Message)
}

// RenderMarkdown renders a summary and grouped tables.
func RenderMarkdown(r *Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# gek %s report\n\n", r.Command)
	if len(r.Tags) > 0 {
		fmt.Fprintf(&b, "**Build tags:** `%s`\n\n", strings.Join(r.Tags, ", "))
	}
	fmt.Fprintf(&b, "**Modules:** %s\n\n", strings.Join(r.Modules, ", "))
	if showsToolStats(r.Command) {
		for _, tool := range toolStatOrder(r.ToolStats) {
			if st, ok := r.ToolStats[tool]; ok && st.Ran {
				fmt.Fprintf(&b, "- %s: %d findings (exit %d)\n", tool, st.Findings, st.ExitCode)
			}
		}
		b.WriteByte('\n')
	}
	fmt.Fprintf(&b, "| Total | Blocking | Advisory | Audit |\n|---:|---:|---:|---:|\n| %d | %d | %d | %d |\n\n",
		r.Summary.Total, r.Summary.Blocking, r.Summary.Advisory, r.Summary.Audit)
	if len(r.Findings) == 0 {
		b.WriteString("No findings.\n")
		if r.DesignMetrics == nil && r.DesignMetricsDelta == nil && !r.GateChecked {
			return b.String()
		}
		// Keep a blank line between "No findings." and the next section.
		b.WriteByte('\n')
	}
	if r.GateChecked {
		writeGateMarkdown(&b, r.GateFindings)
	}
	if r.DesignMetrics != nil {
		writeDesignMetricsMarkdown(&b, r.DesignMetrics)
		writeReviewRadarMarkdown(&b, r.DesignMetrics.Signals)
	}
	if r.DesignMetricsDelta != nil {
		writeDesignMetricsDeltaMarkdown(&b, r.DesignMetricsDelta)
		writeReviewRadarMarkdown(&b, r.DesignMetricsDelta.Signals)
	}
	sections := []struct {
		sev   string
		title string
	}{
		{"blocking", "Blocking"},
		{"advisory", "Advisory"},
		{"audit", "Audit"},
	}
	for _, sec := range sections {
		var group []Finding
		for _, f := range r.Findings {
			if f.Severity == sec.sev {
				group = append(group, f)
			}
		}
		if len(group) == 0 {
			continue
		}
		fmt.Fprintf(&b, "## %s (%d)\n\n", sec.title, len(group))
		b.WriteString("| Tool | Rule | Location | Category | Message |\n|---|---|---|---|---|\n")
		for _, f := range group {
			loc := f.File
			if f.Line > 0 {
				loc = fmt.Sprintf("%s:%d", f.File, f.Line)
			}
			fmt.Fprintf(&b, "| %s | `%s` | `%s` | %s | %s |\n",
				mdEscape(f.Tool), mdEscape(f.Rule), mdEscape(loc), f.Category, mdEscape(f.Message))
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func mdEscape(s string) string {
	s = strings.ReplaceAll(s, "|", "\\|")
	s = strings.ReplaceAll(s, "\n", " ")
	return s
}
