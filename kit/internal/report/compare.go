package report

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// ComparableMeta carries the comparability evidence that m7-evidence emits on
// the wire (Report.Complete, Report.ConfigDigests, Report.PolicyDigest).
type ComparableMeta struct {
	Complete      bool              `json:"complete"`
	ConfigDigests map[string]string `json:"config_digests,omitempty"`
	PolicyDigest  string            `json:"policy_digest,omitempty"`
}

// ComparableReport pairs a decoded report with its comparability evidence so
// compare.go compiles without the report.go evidence fields.
type ComparableReport struct {
	Report *Report
	Meta   ComparableMeta
}

// ReportRef describes one side of a comparison.
type ReportRef struct {
	Command     string   `json:"command,omitempty"`
	Modules     []string `json:"modules,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	Profile     string   `json:"profile,omitempty"`
	MultiModule string   `json:"multi_module,omitempty"`
	GekVersion  string   `json:"gek_version,omitempty"`
	GoVersion   string   `json:"go_version,omitempty"`
	Complete    bool     `json:"complete"`
	Findings    int      `json:"findings"`
	Tools       []string `json:"tools,omitempty"`
}

// Comparison is the result of comparing two audit reports. New, Fixed, and
// Existing are always non-nil slices and stay empty when Comparable is false.
type Comparison struct {
	Comparable bool              `json:"comparable"`
	Reasons    []string          `json:"reasons,omitempty"`
	Baseline   ReportRef         `json:"baseline"`
	Current    ReportRef         `json:"current"`
	New        []Finding         `json:"new"`
	Fixed      []Finding         `json:"fixed"`
	Existing   []Finding         `json:"existing"`
	Renames    map[string]string `json:"renames,omitempty"`
}

type comparableReportDoc struct {
	Report
	Complete      bool              `json:"complete,omitempty"`
	ConfigDigests map[string]string `json:"config_digests,omitempty"`
	PolicyDigest  string            `json:"policy_digest,omitempty"`
}

type compareEntry struct {
	finding  Finding
	repoPath string
	normMsg  string
	fp       string
}

// LoadReport reads one JSON report, rejecting empty files, malformed or
// duplicate-key JSON, missing commands, and unknown commands.
func LoadReport(path string) (*Report, error) {
	data, err := readReportFile(path)
	if err != nil {
		return nil, err
	}
	var rep Report
	if err := json.Unmarshal(data, &rep); err != nil {
		return nil, fmt.Errorf("report %s: invalid JSON: %w", path, err)
	}
	if err := validateLoadedReport(&rep); err != nil {
		return nil, fmt.Errorf("report %s: %w", path, err)
	}
	return &rep, nil
}

// LoadComparableReport reads one JSON report together with its comparability
// evidence fields (complete, config_digests, policy_digest).
func LoadComparableReport(path string) (*ComparableReport, error) {
	data, err := readReportFile(path)
	if err != nil {
		return nil, err
	}
	var doc comparableReportDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("report %s: invalid JSON: %w", path, err)
	}
	if err := validateLoadedReport(&doc.Report); err != nil {
		return nil, fmt.Errorf("report %s: %w", path, err)
	}
	meta := ComparableMeta{
		Complete:      doc.Complete,
		ConfigDigests: doc.ConfigDigests,
		PolicyDigest:  doc.PolicyDigest,
	}
	applyEvidence(&doc.Report, meta)
	return &ComparableReport{Report: &doc.Report, Meta: meta}, nil
}

func readReportFile(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("load report %s: %w", path, err)
	}
	if _, err := decodeJSONObject(data, "report "+path); err != nil {
		return nil, err
	}
	return data, nil
}

func validateLoadedReport(r *Report) error {
	if strings.TrimSpace(r.Command) == "" {
		return errors.New("missing command")
	}
	if !isKnownReportCommand(r.Command) {
		return fmt.Errorf("unknown report command %q", r.Command)
	}
	return nil
}

func isKnownReportCommand(cmd string) bool {
	switch cmd {
	case "audit", "check", "verify", "check-architecture", "diff", "test", "test-race", "gate-integrity":
		return true
	}
	return false
}

func reportEvidence(r *Report) ComparableMeta {
	if r == nil {
		return ComparableMeta{}
	}
	return ComparableMeta{
		Complete:      r.Complete,
		ConfigDigests: r.ConfigDigests,
		PolicyDigest:  r.PolicyDigest,
	}
}

func applyEvidence(r *Report, meta ComparableMeta) {
	if r == nil {
		return
	}
	r.Complete = meta.Complete
	r.ConfigDigests = meta.ConfigDigests
	r.PolicyDigest = meta.PolicyDigest
}

func reportOf(cr *ComparableReport) *Report {
	if cr == nil {
		return nil
	}
	return cr.Report
}

func evidenceOf(cr *ComparableReport) ComparableMeta {
	if cr == nil {
		return ComparableMeta{}
	}
	return cr.Meta
}

// CheckComparable reports whether two reports prove a strict new/fixed/
// existing delta. Only complete audit reports with matching evidence qualify;
// all mismatch reasons are collected.
func CheckComparable(baseline, current *Report) (bool, []string) {
	return CheckComparableReports(
		&ComparableReport{Report: baseline, Meta: reportEvidence(baseline)},
		&ComparableReport{Report: current, Meta: reportEvidence(current)},
	)
}

// CheckComparableReports is CheckComparable for reports carrying ComparableMeta.
func CheckComparableReports(baseline, current *ComparableReport) (bool, []string) {
	reasons := []string{}
	b := reportOf(baseline)
	c := reportOf(current)
	if b == nil {
		reasons = append(reasons, "baseline report missing")
	}
	if c == nil {
		reasons = append(reasons, "current report missing")
	}
	if b == nil || c == nil {
		return false, reasons
	}
	reasons = append(reasons, commandReasons(b, c)...)
	reasons = append(reasons, scopeReasons(b, c)...)
	reasons = append(reasons, contextReasons(b, c)...)
	bMeta, cMeta := evidenceOf(baseline), evidenceOf(current)
	reasons = append(reasons, evidenceReasons("baseline", bMeta)...)
	reasons = append(reasons, evidenceReasons("current", cMeta)...)
	reasons = append(reasons, digestMismatchReasons(bMeta, cMeta)...)
	reasons = append(reasons, versionReasons(b, c, bMeta, cMeta)...)
	reasons = append(reasons, findingsReasons("baseline", b)...)
	reasons = append(reasons, findingsReasons("current", c)...)
	reasons = append(reasons, toolStatReasons(b, c)...)
	reasons = append(reasons, noteReasons("baseline", b.Notes)...)
	reasons = append(reasons, noteReasons("current", c.Notes)...)
	return len(reasons) == 0, reasons
}

func commandReasons(b, c *Report) []string {
	var out []string
	if b.Command != "audit" {
		out = append(out, fmt.Sprintf("baseline command %q: only complete audit reports are comparable", b.Command))
	}
	if c.Command != "audit" {
		out = append(out, fmt.Sprintf("current command %q: only complete audit reports are comparable", c.Command))
	}
	if b.Command != c.Command {
		out = append(out, fmt.Sprintf("command mismatch: baseline %q vs current %q", b.Command, c.Command))
	}
	return out
}

func scopeReasons(b, c *Report) []string {
	var out []string
	bm, cm, label := scopePair(b, c)
	if !equalStrings(bm, cm) {
		out = append(out, fmt.Sprintf("module scope mismatch (%s): baseline %v vs current %v", label, bm, cm))
	}
	bt, ct := sortedUnique(b.Tags), sortedUnique(c.Tags)
	if !equalStrings(bt, ct) {
		out = append(out, fmt.Sprintf("tags mismatch: baseline %v vs current %v", bt, ct))
	}
	return out
}

func scopePair(b, c *Report) (bm, cm []string, label string) {
	if len(b.ModulePlan.Discovered) > 0 && len(c.ModulePlan.Discovered) > 0 {
		return sortedUnique(b.ModulePlan.Discovered), sortedUnique(c.ModulePlan.Discovered), "module_plan.discovered"
	}
	return sortedUnique(b.Modules), sortedUnique(c.Modules), "modules"
}

func contextReasons(b, c *Report) []string {
	var out []string
	if b.Context == nil {
		out = append(out, "baseline context missing (policy/config unverifiable)")
	}
	if c.Context == nil {
		out = append(out, "current context missing (policy/config unverifiable)")
	}
	if b.Context == nil || c.Context == nil {
		return out
	}
	if b.Context.Profile != c.Context.Profile {
		out = append(out, fmt.Sprintf("context.profile mismatch: baseline %q vs current %q", b.Context.Profile, c.Context.Profile))
	}
	if b.Context.MultiModule != c.Context.MultiModule {
		out = append(out, fmt.Sprintf("context.multi_module mismatch: baseline %q vs current %q", b.Context.MultiModule, c.Context.MultiModule))
	}
	if bd, cd := dirScope(b.Context), dirScope(c.Context); bd != cd {
		out = append(out, fmt.Sprintf("context.dir mismatch: baseline %q vs current %q", bd, cd))
	}
	return out
}

// dirScope normalizes the invocation target directory to a cleaned POSIX path
// relative to the git root, so two checkouts of the same repo with the same
// relative --dir stay comparable while different subtrees fail closed. Falls
// back to the cleaned dir when there is no git root or the dir lies outside it.
func dirScope(ctx *ReportContext) string {
	if ctx == nil || strings.TrimSpace(ctx.Dir) == "" {
		return ""
	}
	raw := filepath.ToSlash(filepath.Clean(strings.ReplaceAll(ctx.Dir, "\\", "/")))
	abs := ctx.Dir
	if !filepath.IsAbs(abs) {
		if cwd, err := os.Getwd(); err == nil {
			abs = filepath.Join(cwd, abs)
		}
	}
	if ctx.GitRoot != "" {
		if rel, err := filepath.Rel(ctx.GitRoot, abs); err == nil {
			rel = filepath.ToSlash(filepath.Clean(rel))
			if rel == "." || (!strings.HasPrefix(rel, "../") && rel != "..") {
				return rel
			}
		}
	}
	return raw
}

func evidenceReasons(side string, meta ComparableMeta) []string {
	var out []string
	if !meta.Complete {
		out = append(out, fmt.Sprintf("%s complete evidence missing (complete must be true)", side))
	}
	if len(meta.ConfigDigests) == 0 {
		out = append(out, fmt.Sprintf("%s config_digests missing (config unverifiable)", side))
	} else if bad := invalidDigests(meta.ConfigDigests); len(bad) > 0 {
		out = append(out, fmt.Sprintf("%s config_digests invalid: %v", side, bad))
	}
	if strings.TrimSpace(meta.PolicyDigest) == "" {
		out = append(out, fmt.Sprintf("%s policy_digest missing (policy unverifiable)", side))
	}
	return out
}

func invalidDigests(digests map[string]string) []string {
	var bad []string
	for key, value := range digests {
		if strings.TrimSpace(key) == "" || strings.TrimSpace(value) == "" {
			bad = append(bad, key)
		}
	}
	sort.Strings(bad)
	return bad
}

func digestMismatchReasons(b, c ComparableMeta) []string {
	var out []string
	if diff := digestMapDiff(b.ConfigDigests, c.ConfigDigests); diff != "" {
		out = append(out, "config_digests mismatch: "+diff)
	}
	if b.PolicyDigest != "" && c.PolicyDigest != "" && b.PolicyDigest != c.PolicyDigest {
		out = append(out, fmt.Sprintf("policy_digest mismatch: baseline %q vs current %q", b.PolicyDigest, c.PolicyDigest))
	}
	return out
}

func digestMapDiff(b, c map[string]string) string {
	if len(b) == 0 || len(c) == 0 {
		return ""
	}
	keys := make([]string, 0, len(b)+len(c))
	seen := map[string]bool{}
	for k := range b {
		seen[k] = true
		keys = append(keys, k)
	}
	for k := range c {
		if !seen[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var diffs []string
	for _, k := range keys {
		bv, bok := b[k]
		cv, cok := c[k]
		if !bok || !cok || bv != cv {
			diffs = append(diffs, fmt.Sprintf("%s: baseline %q vs current %q", k, bv, cv))
		}
	}
	return strings.Join(diffs, "; ")
}

func versionReasons(b, c *Report, bMeta, cMeta ComparableMeta) []string {
	var out []string
	out = append(out, oneVersionReasons("baseline", b, bMeta)...)
	out = append(out, oneVersionReasons("current", c, cMeta)...)
	for _, key := range []string{"gek", "gek_commit", "go", "go_platform", "cgo_enabled", "golangci-lint", "archcheck"} {
		bv, bok := b.Versions[key]
		cv, cok := c.Versions[key]
		if bok && cok && bv != cv {
			out = append(out, fmt.Sprintf("versions[%q] mismatch: baseline %q vs current %q", key, bv, cv))
		}
	}
	return out
}

func oneVersionReasons(side string, r *Report, meta ComparableMeta) []string {
	if len(r.Versions) == 0 {
		return []string{side + " versions missing"}
	}
	// gek_commit ("unknown" for unstamped source builds), go_platform, and
	// cgo_enabled pin the exact binary, OS/arch, and build target; all must be
	// present and exactly equal (missing/empty fails closed, "unknown"==
	// "unknown" stays comparable).
	required := []string{"gek", "gek_commit", "go", "go_platform", "cgo_enabled", "golangci-lint"}
	if needsArchcheckVersion(r, meta) {
		required = append(required, "archcheck")
	}
	var out []string
	for _, key := range required {
		if strings.TrimSpace(r.Versions[key]) == "" {
			out = append(out, fmt.Sprintf("%s versions missing %q", side, key))
		}
	}
	return out
}

func needsArchcheckVersion(r *Report, meta ComparableMeta) bool {
	if st, ok := r.ToolStats["archcheck"]; ok && st.Ran {
		return true
	}
	for key := range meta.ConfigDigests {
		if strings.HasSuffix(key, ":archcheck") {
			return true
		}
	}
	return false
}

// findingsReasons verifies that the findings array is present and consistent
// with summary and tool_stats before any delta is computed (report.go:
// Summary.Total is len(Findings); per-finding severities must reproduce
// Summary.Blocking/Advisory/Audit exactly with no unknown severities; when
// Summary.ByTool is present it must equal the actual per-tool finding counts;
// when ToolStats is present every tool carrying findings must be marked ran
// and ToolStats[t].Findings must equal the actual per-tool count). A stripped,
// truncated, or tampered findings array must never turn real findings into
// "fixed". Legacy reports that omit by_tool are not cross-checked on by_tool.
func findingsReasons(side string, r *Report) []string {
	var out []string
	if r.Findings == nil {
		out = append(out, fmt.Sprintf("%s report findings missing or null (want a JSON array)", side))
		return out
	}
	if r.Summary.Total < 0 || r.Summary.Blocking < 0 || r.Summary.Advisory < 0 || r.Summary.Audit < 0 {
		out = append(out, fmt.Sprintf("%s summary has negative counts", side))
	}
	if len(r.Findings) != r.Summary.Total {
		out = append(out, fmt.Sprintf("%s summary.total %d does not match %d findings", side, r.Summary.Total, len(r.Findings)))
	}
	if r.Summary.Blocking+r.Summary.Advisory+r.Summary.Audit != r.Summary.Total {
		out = append(out, fmt.Sprintf("%s summary breakdown blocking=%d advisory=%d audit=%d does not add up to total %d",
			side, r.Summary.Blocking, r.Summary.Advisory, r.Summary.Audit, r.Summary.Total))
	}
	sevCount, toolCount, perFinding := perFindingCounts(r.Findings)
	for _, reason := range perFinding {
		out = append(out, side+" "+reason)
	}
	out = append(out, severityBreakdownReasons(side, r.Summary, sevCount)...)
	out = append(out, byToolReasons(side, r.Summary.ByTool, toolCount)...)
	out = append(out, toolStatsReasons(side, r, toolCount)...)
	return out
}

// perFindingCounts tallies severities and tools over the findings, rejecting
// unknown severities and findings without a tool attribution (reasons are
// prefixed with the side by the caller).
func perFindingCounts(findings []Finding) (sevCount, toolCount map[string]int, reasons []string) {
	sevCount = map[string]int{}
	toolCount = map[string]int{}
	for _, f := range findings {
		switch f.Severity {
		case "blocking", "advisory", "audit":
			sevCount[f.Severity]++
		default:
			reasons = append(reasons, fmt.Sprintf("finding %q has unknown severity %q", f.Message, f.Severity))
		}
		if f.Tool == "" {
			reasons = append(reasons, fmt.Sprintf("finding %q has an empty tool field", f.Message))
			continue
		}
		toolCount[f.Tool]++
	}
	return sevCount, toolCount, reasons
}

// severityBreakdownReasons requires the per-finding severity tally to
// reproduce Summary.Blocking/Advisory/Audit exactly.
func severityBreakdownReasons(side string, summary Summary, sevCount map[string]int) []string {
	var out []string
	for _, sev := range []struct {
		key   string
		count int
	}{
		{"blocking", summary.Blocking},
		{"advisory", summary.Advisory},
		{"audit", summary.Audit},
	} {
		if sevCount[sev.key] != sev.count {
			out = append(out, fmt.Sprintf("%s summary.%s=%d does not match %d findings with that severity",
				side, sev.key, sev.count, sevCount[sev.key]))
		}
	}
	return out
}

// byToolReasons requires Summary.ByTool, when present (a non-nil map, so an
// explicit empty object is checked too), to equal the actual per-tool finding
// counts. Legacy reports that omit the key (nil) are not cross-checked.
func byToolReasons(side string, byTool map[string]int, toolCount map[string]int) []string {
	var out []string
	if byTool == nil {
		return out
	}
	for _, tool := range sortedIntKeys(byTool) {
		if toolCount[tool] != byTool[tool] {
			out = append(out, fmt.Sprintf("%s summary.by_tool[%q]=%d does not match %d findings from that tool",
				side, tool, byTool[tool], toolCount[tool]))
		}
	}
	for _, tool := range sortedIntKeys(toolCount) {
		if _, ok := byTool[tool]; !ok {
			out = append(out, fmt.Sprintf("%s summary.by_tool missing tool %q with %d findings", side, tool, toolCount[tool]))
		}
	}
	return out
}

// toolStatsReasons verifies ran-tool marking and per-tool findings counts in
// ToolStats against the actual per-tool tally, plus the aggregate sum check.
// Ran tools must carry exactly the actual findings count (zero included);
// tools claiming findings without ran: true are flagged.
func toolStatsReasons(side string, r *Report, toolCount map[string]int) []string {
	var out []string
	if len(r.ToolStats) == 0 {
		return out
	}
	sum, negative := 0, false
	for _, tool := range sortedToolStatKeys(r.ToolStats) {
		st := r.ToolStats[tool]
		switch {
		case st.Findings < 0:
			negative = true
			continue
		case st.Ran:
			sum += st.Findings
			if st.Findings != toolCount[tool] {
				out = append(out, fmt.Sprintf("%s tool_stats[%q].findings=%d does not match %d findings from that tool",
					side, tool, st.Findings, toolCount[tool]))
			}
		case st.Findings > 0:
			out = append(out, fmt.Sprintf("%s tool_stats[%q] claims %d findings but is not marked ran", side, tool, st.Findings))
		}
	}
	if negative {
		out = append(out, fmt.Sprintf("%s tool_stats has negative findings counts", side))
	}
	if sum != r.Summary.Total {
		out = append(out, fmt.Sprintf("%s tool_stats findings sum %d does not match summary.total %d", side, sum, r.Summary.Total))
	}
	for _, tool := range sortedIntKeys(toolCount) {
		st, ok := r.ToolStats[tool]
		if !ok || !st.Ran {
			out = append(out, fmt.Sprintf("%s tool_stats does not mark tool %q (%d findings) as ran", side, tool, toolCount[tool]))
		}
	}
	return out
}

func sortedIntKeys(m map[string]int) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func sortedToolStatKeys(m map[string]ToolStat) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func toolStatReasons(b, c *Report) []string {
	var out []string
	if len(b.ToolStats) == 0 {
		out = append(out, "baseline tool_stats missing (completeness unverifiable)")
	}
	if len(c.ToolStats) == 0 {
		out = append(out, "current tool_stats missing (completeness unverifiable)")
	}
	if len(b.ToolStats) == 0 || len(c.ToolStats) == 0 {
		return out
	}
	br, cr := ranTools(b), ranTools(c)
	if !equalStrings(br, cr) {
		out = append(out, fmt.Sprintf("tool_stats ran tools mismatch: baseline %v vs current %v", br, cr))
	}
	return out
}

func ranTools(r *Report) []string {
	out := []string{}
	for tool, st := range r.ToolStats {
		if st.Ran {
			out = append(out, tool)
		}
	}
	sort.Strings(out)
	return out
}

func noteReasons(side string, notes []string) []string {
	var out []string
	for _, note := range notes {
		low := strings.ToLower(strings.TrimSpace(note))
		if low == "" || strings.HasPrefix(low, "design metrics") || strings.Contains(low, "explain-metrics") {
			continue
		}
		if strings.Contains(low, "error:") || strings.Contains(low, "incomplete") ||
			strings.Contains(low, "fatal") || strings.Contains(low, "skipped") {
			out = append(out, fmt.Sprintf("%s note indicates non-comparable run: %q", side, note))
		}
	}
	return out
}

// Compare classifies current findings against baseline findings. Without
// complete evidence on *Report it fails closed as non-comparable.
func Compare(baseline, current *Report, renames map[string]string) *Comparison {
	return CompareReports(
		&ComparableReport{Report: baseline},
		&ComparableReport{Report: current},
		renames,
	)
}

// CompareReports classifies current findings against baseline findings by
// (tool, rule, repo-relative path, normalized message) multiplicity.
func CompareReports(baseline, current *ComparableReport, renames map[string]string) *Comparison {
	normRenames := normalizeRenames(renames)
	bRep, cRep := reportOf(baseline), reportOf(current)
	ok, reasons := CheckComparableReports(baseline, current)
	if !ok {
		if reasons == nil {
			reasons = []string{}
		}
		return &Comparison{
			Comparable: false,
			Reasons:    reasons,
			Baseline:   makeRef(bRep, evidenceOf(baseline)),
			Current:    makeRef(cRep, evidenceOf(current)),
			New:        []Finding{},
			Fixed:      []Finding{},
			Existing:   []Finding{},
			Renames:    normRenames,
		}
	}
	bEntries := buildCompareEntries(bRep.Findings, normRenames, true)
	cEntries := buildCompareEntries(cRep.Findings, nil, false)
	res := &Comparison{
		Comparable: true,
		Baseline:   makeRef(bRep, evidenceOf(baseline)),
		Current:    makeRef(cRep, evidenceOf(current)),
		New:        []Finding{},
		Fixed:      []Finding{},
		Existing:   []Finding{},
		Renames:    normRenames,
	}
	baseIdx := make(map[string]int, len(bEntries))
	for i, e := range bEntries {
		baseIdx[e.fp] = i
	}
	used := make([]bool, len(bEntries))
	for _, e := range cEntries {
		if idx, ok := baseIdx[e.fp]; ok && !used[idx] {
			used[idx] = true
			res.Existing = append(res.Existing, e.finding)
			continue
		}
		res.New = append(res.New, e.finding)
	}
	for i, e := range bEntries {
		if !used[i] {
			res.Fixed = append(res.Fixed, e.finding)
		}
	}
	return res
}

func buildCompareEntries(findings []Finding, renames map[string]string, baseline bool) []compareEntry {
	entries := make([]compareEntry, 0, len(findings))
	for _, f := range findings {
		repoPath := compareCleanRelPath(f.File, f.Module)
		if baseline {
			repoPath = applyBaselineRename(f, renames, repoPath)
		}
		entries = append(entries, compareEntry{
			finding:  f,
			repoPath: repoPath,
			normMsg:  compareNormMsg(f.Message),
		})
	}
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		if a.finding.Tool != b.finding.Tool {
			return a.finding.Tool < b.finding.Tool
		}
		if a.finding.Rule != b.finding.Rule {
			return a.finding.Rule < b.finding.Rule
		}
		if a.repoPath != b.repoPath {
			return a.repoPath < b.repoPath
		}
		if a.normMsg != b.normMsg {
			return a.normMsg < b.normMsg
		}
		if a.finding.Line != b.finding.Line {
			return a.finding.Line < b.finding.Line
		}
		if a.finding.Column != b.finding.Column {
			return a.finding.Column < b.finding.Column
		}
		if a.finding.File != b.finding.File {
			return a.finding.File < b.finding.File
		}
		if a.finding.Module != b.finding.Module {
			return a.finding.Module < b.finding.Module
		}
		if a.finding.Message != b.finding.Message {
			return a.finding.Message < b.finding.Message
		}
		return a.finding.Severity < b.finding.Severity
	})
	counts := make(map[string]int, len(entries))
	for i := range entries {
		e := &entries[i]
		key := e.finding.Tool + "\x00" + e.finding.Rule + "\x00" + e.repoPath + "\x00" + e.normMsg
		dup := counts[key]
		counts[key] = dup + 1
		e.fp = compareFingerprint(e.finding.Tool, e.finding.Rule, e.repoPath, e.normMsg, dup)
	}
	return entries
}

func applyBaselineRename(f Finding, renames map[string]string, repoPath string) string {
	if len(renames) == 0 {
		return repoPath
	}
	if newPath, ok := renames[compareNormPath(f.File)]; ok {
		return compareCleanRelPath(newPath, f.Module)
	}
	if newPath, ok := renames[repoPath]; ok {
		return compareCleanRelPath(newPath, f.Module)
	}
	return repoPath
}

func normalizeRenames(renames map[string]string) map[string]string {
	if len(renames) == 0 {
		return nil
	}
	out := make(map[string]string, len(renames))
	for oldPath, newPath := range renames {
		k := compareNormPath(oldPath)
		v := compareNormPath(newPath)
		if k == "" || v == "" {
			continue
		}
		out[k] = v
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// compareNormPath converts separators to '/', trims whitespace and leading './'.
func compareNormPath(p string) string {
	p = strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	for strings.HasPrefix(p, "./") {
		p = strings.TrimPrefix(p, "./")
	}
	return p
}

// compareCleanRelPath returns the repo-relative canonical path for a finding:
// module-relative display paths get the module prefix, repo-relative paths
// already carrying it stay unchanged.
func compareCleanRelPath(file, module string) string {
	p := compareNormPath(file)
	m := compareNormPath(module)
	if m == "" || m == "." {
		return p
	}
	if p == m || strings.HasPrefix(p, m+"/") {
		return p
	}
	return m + "/" + p
}

// compareNormMsg collapses whitespace so formatting-only message drift matches.
func compareNormMsg(msg string) string {
	return strings.Join(strings.Fields(msg), " ")
}

func compareFingerprint(tool, rule, repoRelPath, normMsg string, dupIndex int) string {
	sum := sha256.Sum256([]byte(tool + "\x00" + rule + "\x00" + repoRelPath + "\x00" + normMsg + "\x00" + strconv.Itoa(dupIndex)))
	return hex.EncodeToString(sum[:])
}

func sortedUnique(items []string) []string {
	out := make([]string, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item == "" || seen[item] {
			continue
		}
		seen[item] = true
		out = append(out, item)
	}
	sort.Strings(out)
	return out
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func makeRef(r *Report, meta ComparableMeta) ReportRef {
	ref := ReportRef{
		Modules:  []string{},
		Tags:     []string{},
		Tools:    []string{},
		Complete: meta.Complete,
	}
	if r == nil {
		return ref
	}
	ref.Command = r.Command
	ref.Modules = sortedUnique(r.Modules)
	if len(r.ModulePlan.Discovered) > 0 {
		ref.Modules = sortedUnique(r.ModulePlan.Discovered)
	}
	ref.Tags = sortedUnique(r.Tags)
	ref.GekVersion = r.Versions["gek"]
	ref.GoVersion = r.Versions["go"]
	ref.Findings = len(r.Findings)
	ref.Tools = ranTools(r)
	if r.Context != nil {
		ref.Profile = r.Context.Profile
		ref.MultiModule = r.Context.MultiModule
	}
	return ref
}

// RenderComparisonText renders the delta or the concrete unavailability reasons.
func RenderComparisonText(c *Comparison) string {
	if c == nil {
		return "comparison unavailable:\n  - comparison result missing\n"
	}
	var b strings.Builder
	if !c.Comparable {
		b.WriteString("comparison unavailable:\n")
		if len(c.Reasons) == 0 {
			b.WriteString("  - no reason recorded\n")
		}
		for _, reason := range c.Reasons {
			fmt.Fprintf(&b, "  - %s\n", reason)
		}
		return b.String()
	}
	sections := []struct {
		title string
		items []Finding
	}{
		{"new", c.New},
		{"fixed", c.Fixed},
		{"existing", c.Existing},
	}
	for _, sec := range sections {
		fmt.Fprintf(&b, "%s (%d):\n", sec.title, len(sec.items))
		for _, f := range sec.items {
			b.WriteString("  " + FormatFindingLine(f) + "\n")
		}
	}
	fmt.Fprintf(&b, "summary: new=%d fixed=%d existing=%d\n", len(c.New), len(c.Fixed), len(c.Existing))
	return b.String()
}

// RenderComparisonJSON renders the comparison as indented JSON with non-null
// empty slices even for unavailable comparisons.
func RenderComparisonJSON(c *Comparison) ([]byte, error) {
	if c == nil {
		return nil, errors.New("comparison: nil result")
	}
	cp := *c
	if cp.New == nil {
		cp.New = []Finding{}
	}
	if cp.Fixed == nil {
		cp.Fixed = []Finding{}
	}
	if cp.Existing == nil {
		cp.Existing = []Finding{}
	}
	data, err := json.MarshalIndent(&cp, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("render comparison JSON: %w", err)
	}
	return append(data, '\n'), nil
}

// RenderComparisonMarkdown renders the comparison for markdown and summary
// consumers, or lists every unavailability reason.
func RenderComparisonMarkdown(c *Comparison) string {
	if c == nil {
		return "# gek report comparison\n\ncomparison unavailable:\n\n- comparison result missing\n"
	}
	var b strings.Builder
	b.WriteString("# gek report comparison\n\n")
	if !c.Comparable {
		b.WriteString("comparison unavailable:\n\n")
		if len(c.Reasons) == 0 {
			b.WriteString("- no reason recorded\n")
		}
		for _, reason := range c.Reasons {
			fmt.Fprintf(&b, "- %s\n", mdEscape(reason))
		}
		return b.String()
	}
	fmt.Fprintf(&b, "**Baseline:** `%s` (%d findings)\n\n", mdEscape(c.Baseline.Command), c.Baseline.Findings)
	fmt.Fprintf(&b, "**Current:** `%s` (%d findings)\n\n", mdEscape(c.Current.Command), c.Current.Findings)
	b.WriteString("| Status | Count |\n|---|---:|\n")
	fmt.Fprintf(&b, "| New | %d |\n", len(c.New))
	fmt.Fprintf(&b, "| Fixed | %d |\n", len(c.Fixed))
	fmt.Fprintf(&b, "| Existing | %d |\n\n", len(c.Existing))
	sections := []struct {
		title string
		items []Finding
	}{
		{"New", c.New},
		{"Fixed", c.Fixed},
		{"Existing", c.Existing},
	}
	for _, sec := range sections {
		if len(sec.items) == 0 {
			continue
		}
		fmt.Fprintf(&b, "## %s (%d)\n\n", sec.title, len(sec.items))
		b.WriteString("| Tool | Rule | Location | Severity | Message |\n|---|---|---|---|---|\n")
		for _, f := range sec.items {
			loc := f.File
			if f.Line > 0 {
				loc = fmt.Sprintf("%s:%d", loc, f.Line)
				if f.Column > 0 {
					loc = fmt.Sprintf("%s:%d", loc, f.Column)
				}
			}
			fmt.Fprintf(&b, "| %s | `%s` | `%s` | %s | %s |\n",
				mdEscape(f.Tool), mdEscape(f.Rule), mdEscape(loc), mdEscape(f.Severity), mdEscape(f.Message))
		}
		b.WriteByte('\n')
	}
	if len(c.Renames) > 0 {
		b.WriteString("## Renames\n\n")
		keys := make([]string, 0, len(c.Renames))
		for k := range c.Renames {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(&b, "- `%s` → `%s`\n", mdEscape(k), mdEscape(c.Renames[k]))
		}
	}
	return b.String()
}
