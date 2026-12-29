package report

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Render renders a report in the given format: the original text, json, and
// markdown formats plus the v0.5.0 gitlab (Code Quality), sarif (2.1.0), and
// summary (short Markdown review) formats.
func Render(r *Report, format string) (string, error) {
	return RenderWithOptions(r, format, RenderOptions{})
}

// RenderOptions carries per-render inputs; only the agent format reads
// ExitCode (the effective process verdict).
type RenderOptions struct {
	ExitCode *int
}

// RenderWithOptions renders a report in the given format like Render, passing
// render-relevant run context (e.g. exit code) to formats that use it.
func RenderWithOptions(r *Report, format string, opts RenderOptions) (string, error) {
	switch format {
	case "text":
		return RenderText(r), nil
	case "json":
		s, err := RenderJSON(r)
		return s, err
	case "markdown":
		return RenderMarkdown(r), nil
	case "gitlab":
		data, err := RenderGitLabCodeQuality(r)
		return string(data), err
	case "sarif":
		data, err := RenderSARIF(r)
		return string(data), err
	case "summary":
		return RenderSummary(r), nil
	case "agent":
		return renderAgent(r, opts), nil
	default:
		return "", fmt.Errorf("unknown format %q (want text, json, markdown, gitlab, sarif, summary or agent)", format)
	}
}

// CleanRelativePath normalizes file to a slash-separated relative path,
// optionally prefixed with module. Backslashes become slashes, the path is
// cleaned, leading "./" is stripped, and absolute or ".."-escaping paths are
// reduced to a safe relative form by stripping the drive/leading slashes and
// leading "../" segments.
func CleanRelativePath(file, module string) string {
	s := strings.ReplaceAll(file, "\\", "/")
	if len(s) >= 2 && s[1] == ':' { // Windows drive prefix
		s = s[2:]
	}
	s = strings.TrimLeft(s, "/")
	s = path.Clean(s)
	for strings.HasPrefix(s, "../") {
		s = s[3:]
	}
	if s == ".." || s == "." || s == "/" {
		return ""
	}
	if module != "" && module != "." {
		m := strings.ReplaceAll(module, "\\", "/")
		m = strings.Trim(m, "/")
		if m != "" && !strings.HasPrefix(s, m+"/") && s != m {
			s = m + "/" + s
		}
	}
	return s
}

// renderPath resolves a finding file to a repository-relative path. When the
// report was produced with --dir inside a repository, files are relative to
// that directory, so the rel(GitRoot, Dir) prefix is used instead of the
// module prefix.
func renderPath(r *Report, file, module string) string {
	if p := dirPrefix(r); p != "" {
		return CleanRelativePath(file, p)
	}
	return CleanRelativePath(file, module)
}

// dirPrefix returns the repo-relative prefix of the invocation directory, or
// "" when unknown or when the directory is the repository root itself.
func dirPrefix(r *Report) string {
	if r == nil || r.Context == nil || r.Context.GitRoot == "" || r.Context.Dir == "" {
		return ""
	}
	dir := r.Context.Dir
	if !filepath.IsAbs(dir) {
		// A relative --dir is relative to the process working directory.
		if cwd, err := os.Getwd(); err == nil {
			dir = filepath.Join(cwd, dir)
		}
	}
	rel, err := filepath.Rel(r.Context.GitRoot, dir)
	if err != nil {
		return ""
	}
	rel = filepath.ToSlash(rel)
	if rel == "." || rel == ".." || strings.HasPrefix(rel, "../") {
		return ""
	}
	return rel
}

// uriEscapePath percent-escapes each path segment while preserving "/"
// separators (spaces -> %20, "#" -> %23, "%" -> %25).
func uriEscapePath(p string) string {
	segs := strings.Split(p, "/")
	for i, seg := range segs {
		segs[i] = url.PathEscape(seg)
	}
	return strings.Join(segs, "/")
}

// normalizeMessage trims and collapses whitespace runs to single spaces so
// fingerprints do not depend on formatting.
func normalizeMessage(msg string) string {
	return strings.Join(strings.Fields(msg), " ")
}

// FingerprintedFinding is a Finding with its stable line-independent
// fingerprint attached.
type FingerprintedFinding struct {
	Finding
	Fingerprint string `json:"fingerprint"`
}

// fpKey is the fingerprint preimage without the duplicate index.
type fpKey struct {
	tool, rule, path, msg string
	line, col             int
}

func newFpKey(f Finding) fpKey {
	return fpKey{
		tool: f.Tool,
		rule: f.Rule,
		path: CleanRelativePath(f.File, f.Module),
		msg:  normalizeMessage(f.Message),
		line: f.Line,
		col:  f.Column,
	}
}

func hashFingerprint(k fpKey, dupIndex int) string {
	sum := sha256.Sum256([]byte(k.tool + "\x00" + k.rule + "\x00" + k.path + "\x00" + k.msg + "\x00" + strconv.Itoa(dupIndex)))
	return hex.EncodeToString(sum[:])
}

// Fingerprint returns the stable SHA-256 fingerprint of one finding. The
// fingerprint is independent of the line number; identical findings in the
// same file are disambiguated by dupIndex (0, 1, 2, ...).
func Fingerprint(f Finding, dupIndex int) string {
	return hashFingerprint(newFpKey(f), dupIndex)
}

// keyedFinding pairs a finding with its fingerprint key so both move
// together when sorted.
type keyedFinding struct {
	Finding
	key fpKey
}

func keyedFindings(findings []Finding) []keyedFinding {
	out := make([]keyedFinding, len(findings))
	for i, f := range findings {
		out[i] = keyedFinding{Finding: f, key: newFpKey(f)}
	}
	return out
}

// fpLess orders findings by (tool, rule, path, normalized message, line,
// column) so duplicate groups are deterministic regardless of input order.
func fpLess(a, b keyedFinding) bool {
	if a.key.tool != b.key.tool {
		return a.key.tool < b.key.tool
	}
	if a.key.rule != b.key.rule {
		return a.key.rule < b.key.rule
	}
	if a.key.path != b.key.path {
		return a.key.path < b.key.path
	}
	if a.key.msg != b.key.msg {
		return a.key.msg < b.key.msg
	}
	if a.key.line != b.key.line {
		return a.key.line < b.key.line
	}
	return a.key.col < b.key.col
}

// fpGroup identifies the duplicate group: identical (tool, rule, path,
// message) findings share one dupIndex sequence.
func fpGroup(k fpKey) fpKey {
	return fpKey{tool: k.tool, rule: k.rule, path: k.path, msg: k.msg}
}

// AssignFingerprints returns the findings with fingerprints assigned. The
// input slice is never mutated: a sorted copy (keys travel with their
// findings) orders duplicates deterministically before assigning dupIndex
// per identical (tool, rule, path, message) group.
func AssignFingerprints(findings []Finding) []FingerprintedFinding {
	recs := keyedFindings(findings)
	sort.SliceStable(recs, func(i, j int) bool { return fpLess(recs[i], recs[j]) })
	out := make([]FingerprintedFinding, len(recs))
	var prev fpKey
	dup := 0
	for i, rec := range recs {
		group := fpGroup(rec.key)
		if i > 0 && group == prev {
			dup++
		} else {
			dup = 0
		}
		prev = group
		out[i] = FingerprintedFinding{Finding: rec.Finding, Fingerprint: hashFingerprint(rec.key, dup)}
	}
	return out
}

// fingerprintsInPlace computes dupIndexes as if the findings were sorted by
// fpLess, returning fingerprints in the original input order. Renderers use
// this so fingerprints do not depend on report ordering.
func fingerprintsInPlace(findings []Finding) []string {
	recs := keyedFindings(findings)
	order := make([]int, len(recs))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return fpLess(recs[order[a]], recs[order[b]]) })
	out := make([]string, len(recs))
	var prev fpKey
	dup := 0
	for pos, id := range order {
		group := fpGroup(recs[id].key)
		if pos > 0 && group == prev {
			dup++
		} else {
			dup = 0
		}
		prev = group
		out[id] = hashFingerprint(recs[id].key, dup)
	}
	return out
}

// gateFindingsAsFindings maps gate findings to Finding values so they share
// the same fingerprint scheme.
func gateFindingsAsFindings(r *Report) []Finding {
	fs := make([]Finding, len(r.GateFindings))
	for i, g := range r.GateFindings {
		fs[i] = Finding{Tool: "gate-integrity", Rule: g.Tag, File: g.File, Message: g.Text, Line: g.Line}
	}
	return fs
}

// findingPath resolves a finding to its rendered repo-relative path. Gate
// findings are already git-root-relative (gate.Collect scans from the repo
// root), so they skip the --dir prefix.
func findingPath(r *Report, f Finding) string {
	if f.Tool == "gate-integrity" {
		return CleanRelativePath(f.File, "")
	}
	return renderPath(r, f.File, f.Module)
}

func gitlabSeverity(sev string) string {
	switch sev {
	case "blocking":
		return "critical"
	case "advisory":
		return "minor"
	default:
		return "info"
	}
}

type gitlabLines struct {
	Begin int `json:"begin"`
}

type gitlabLocation struct {
	Path  string      `json:"path"`
	Lines gitlabLines `json:"lines"`
}

type gitlabIssue struct {
	Description string         `json:"description"`
	CheckName   string         `json:"check_name"`
	Fingerprint string         `json:"fingerprint"`
	Severity    string         `json:"severity"`
	Location    gitlabLocation `json:"location"`
}

// RenderGitLabCodeQuality renders the report as a GitLab Code Quality JSON
// array. Findings without a resolvable file path are omitted: the GitLab
// schema requires location.path with lines.begin >= 1, and fabricating a
// location would mislead users.
func RenderGitLabCodeQuality(r *Report) ([]byte, error) {
	all := append(append([]Finding{}, r.Findings...), gateFindingsAsFindings(r)...)
	fps := fingerprintsInPlace(all)
	issues := make([]gitlabIssue, 0, len(all))
	for i, f := range all {
		p := findingPath(r, f)
		if p == "" {
			continue
		}
		desc := f.Message
		if f.Rule != "" {
			desc = "[" + f.Rule + "] " + desc
		}
		if f.Tool == "gate-integrity" && f.Message == "" {
			desc = "[" + f.Rule + "] gate integrity finding"
		}
		line := f.Line
		if line < 1 {
			line = 1
		}
		sev := gitlabSeverity(f.Severity)
		if f.Tool == "gate-integrity" && f.Severity == "" {
			if r.GateFindings[i-len(r.Findings)].High {
				sev = "critical"
			} else {
				sev = "minor"
			}
		}
		issues = append(issues, gitlabIssue{
			Description: desc,
			CheckName:   f.Tool + "/" + f.Rule,
			Fingerprint: fps[i],
			Severity:    sev,
			Location:    gitlabLocation{Path: p, Lines: gitlabLines{Begin: line}},
		})
	}
	return json.MarshalIndent(issues, "", "  ")
}

func sarifLevel(sev string) string {
	switch sev {
	case "blocking":
		return "error"
	case "advisory":
		return "warning"
	default:
		return "note"
	}
}

type sarifMessage struct {
	Text string `json:"text"`
}

type sarifRuleConfig struct {
	Level string `json:"level"`
}

type sarifRule struct {
	ID                   string          `json:"id"`
	Name                 string          `json:"name"`
	ShortDescription     sarifMessage    `json:"shortDescription"`
	DefaultConfiguration sarifRuleConfig `json:"defaultConfiguration"`
}

type sarifArtifact struct {
	URI string `json:"uri"`
}

type sarifRegion struct {
	StartLine   int `json:"startLine"`
	StartColumn int `json:"startColumn,omitempty"`
}

type sarifPhysicalLocation struct {
	ArtifactLocation sarifArtifact `json:"artifactLocation"`
	Region           *sarifRegion  `json:"region,omitempty"`
}

type sarifLocation struct {
	PhysicalLocation sarifPhysicalLocation `json:"physicalLocation"`
}

type sarifResult struct {
	RuleID              string            `json:"ruleId"`
	Level               string            `json:"level"`
	Message             sarifMessage      `json:"message"`
	Locations           []sarifLocation   `json:"locations,omitempty"`
	PartialFingerprints map[string]string `json:"partialFingerprints"`
}

type sarifDriver struct {
	Name    string      `json:"name"`
	Version string      `json:"version,omitempty"`
	Rules   []sarifRule `json:"rules"`
}

type sarifTool struct {
	Driver sarifDriver `json:"driver"`
}

type sarifNotification struct {
	Level   string       `json:"level"`
	Message sarifMessage `json:"message"`
}

type sarifInvocation struct {
	ExecutionSuccessful        bool                `json:"executionSuccessful"`
	ToolExecutionNotifications []sarifNotification `json:"toolExecutionNotifications,omitempty"`
}

type sarifRun struct {
	Tool        sarifTool         `json:"tool"`
	Invocations []sarifInvocation `json:"invocations,omitempty"`
	Results     []sarifResult     `json:"results"`
}

type sarifLog struct {
	Version string     `json:"version"`
	Schema  string     `json:"$schema"`
	Runs    []sarifRun `json:"runs"`
}

// RenderSARIF renders the report as SARIF 2.1.0. Locationless findings omit
// locations; findings with a path but no line omit the region.
func RenderSARIF(r *Report) ([]byte, error) {
	all := append(append([]Finding{}, r.Findings...), gateFindingsAsFindings(r)...)
	fps := fingerprintsInPlace(all)

	results := make([]sarifResult, 0, len(all))
	levels := map[string]string{} // rule id -> most severe level seen
	for i, f := range all {
		res := sarifResult{
			RuleID:              f.Tool + "/" + f.Rule,
			Level:               sarifLevel(f.Severity),
			Message:             sarifMessage{Text: f.Message},
			PartialFingerprints: map[string]string{"gek/v1": fps[i]},
		}
		if f.Tool == "gate-integrity" && f.Severity == "" {
			if r.GateFindings[i-len(r.Findings)].High {
				res.Level = "error"
			} else {
				res.Level = "warning"
			}
		}
		if f.Tool == "gate-integrity" && strings.TrimSpace(f.Message) == "" {
			// Gate findings from gate.Collect carry no linter text; mirror
			// the GitLab renderer so message.text is never blank.
			res.Message.Text = "gate integrity finding"
		}
		if p := findingPath(r, f); p != "" {
			loc := sarifLocation{
				PhysicalLocation: sarifPhysicalLocation{
					ArtifactLocation: sarifArtifact{URI: uriEscapePath(p)},
				},
			}
			if f.Line >= 1 {
				region := &sarifRegion{StartLine: f.Line}
				if f.Column > 0 {
					region.StartColumn = f.Column
				}
				loc.PhysicalLocation.Region = region
			}
			res.Locations = []sarifLocation{loc}
		}
		if cur, ok := levels[res.RuleID]; !ok || sarifLevelRank(res.Level) < sarifLevelRank(cur) {
			levels[res.RuleID] = res.Level
		}
		results = append(results, res)
	}

	ids := make([]string, 0, len(levels))
	for id := range levels {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	rules := make([]sarifRule, 0, len(ids))
	for _, id := range ids {
		rule := id
		if i := strings.Index(id, "/"); i >= 0 {
			rule = id[i+1:]
		}
		rules = append(rules, sarifRule{
			ID:                   id,
			Name:                 rule,
			ShortDescription:     sarifMessage{Text: id},
			DefaultConfiguration: sarifRuleConfig{Level: levels[id]},
		})
	}

	version := ""
	if r != nil {
		version = r.Versions["gek"]
	}
	run := sarifRun{
		Tool:        sarifTool{Driver: sarifDriver{Name: "gek", Version: version, Rules: rules}},
		Invocations: sarifInvocations(r.Notes),
		Results:     results,
	}
	log := sarifLog{
		Version: "2.1.0",
		Schema:  "https://json.schemastore.org/sarif-2.1.0.json",
		Runs:    []sarifRun{run},
	}
	return json.MarshalIndent(log, "", "  ")
}

// errorNotes returns notes indicating the run was not fully successful (a
// failed or incomplete tool step), mirroring compare's non-comparability
// signals; informational design-metrics notes are exempt.
func errorNotes(notes []string) []string {
	var out []string
	for _, note := range notes {
		low := strings.ToLower(strings.TrimSpace(note))
		if low == "" || strings.HasPrefix(low, "design metrics") || strings.Contains(low, "explain-metrics") {
			continue
		}
		if strings.Contains(low, "error:") || strings.Contains(low, "incomplete") || strings.Contains(low, "fatal") {
			out = append(out, note)
		}
	}
	return out
}

// sarifInvocations marks a run whose tool steps failed (error notes attached by
// devSession.finish before the report is rendered) so SARIF consumers cannot
// mistake a partial run for a successful one; clean runs return nil.
func sarifInvocations(notes []string) []sarifInvocation {
	bad := errorNotes(notes)
	if len(bad) == 0 {
		return nil
	}
	notifs := make([]sarifNotification, 0, len(bad))
	for _, note := range bad {
		notifs = append(notifs, sarifNotification{Level: "error", Message: sarifMessage{Text: note}})
	}
	return []sarifInvocation{{
		ExecutionSuccessful:        false,
		ToolExecutionNotifications: notifs,
	}}
}

func sarifLevelRank(level string) int {
	switch level {
	case "error":
		return 0
	case "warning":
		return 1
	default:
		return 2
	}
}

// writeSummaryGate renders the Gate Integrity section of the summary.
func writeSummaryGate(b *strings.Builder, findings []GateFinding) {
	if len(findings) == 0 {
		b.WriteString("**Gate integrity:** clean\n\n")
		return
	}
	fmt.Fprintf(b, "**Gate integrity:** %d finding(s)\n\n", len(findings))
	b.WriteString("| Tag | File | Line | High | Detail |\n|---|---|---:|---|---|\n")
	for _, g := range findings {
		line := ""
		if g.Line > 0 {
			line = strconv.Itoa(g.Line)
		}
		detail := g.Text
		if detail == "" && g.High {
			detail = "high-risk enforcement file modified"
		}
		fmt.Fprintf(b, "| `%s` | `%s` | %s | %t | %s |\n",
			mdEscape(g.Tag), mdEscape(g.File), line, g.High, mdEscape(detail))
	}
	b.WriteByte('\n')
}

// RenderSummary renders a short, scannable Markdown review summary: counts,
// gate status, and the top findings (capped at 10), not a full dump.
func RenderSummary(r *Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# gek %s summary\n\n", r.Command)
	if r.Baseline != "" {
		fmt.Fprintf(&b, "**Baseline:** `%s`\n\n", mdEscape(r.Baseline))
	}
	if len(r.Tags) > 0 {
		fmt.Fprintf(&b, "**Tags:** `%s`\n\n", mdEscape(strings.Join(r.Tags, ", ")))
	}
	if len(r.Modules) > 0 {
		fmt.Fprintf(&b, "**Modules:** %s\n\n", mdEscape(strings.Join(r.Modules, ", ")))
	}
	fmt.Fprintf(&b, "**Findings:** %d total — %d blocking, %d advisory, %d audit\n\n",
		r.Summary.Total, r.Summary.Blocking, r.Summary.Advisory, r.Summary.Audit)
	// A zero-finding count with a failed tool step is not a clean pass.
	if bad := errorNotes(r.Notes); len(bad) > 0 {
		b.WriteString("**Run errors:**\n\n")
		for _, note := range bad {
			fmt.Fprintf(&b, "- %s\n", mdEscape(note))
		}
		b.WriteByte('\n')
	}
	if r.GateChecked {
		writeSummaryGate(&b, r.GateFindings)
	}
	writeSummaryExceptions(&b, r)
	if len(r.Findings) > 0 {
		rank := map[string]int{"blocking": 0, "advisory": 1, "audit": 2}
		top := append([]Finding(nil), r.Findings...)
		sort.SliceStable(top, func(i, j int) bool {
			return rank[top[i].Severity] < rank[top[j].Severity]
		})
		b.WriteString("## Top findings\n\n")
		const maxTop = 10
		for i, f := range top {
			if i == maxTop {
				fmt.Fprintf(&b, "\n... and %d more\n", len(top)-maxTop)
				break
			}
			loc := renderPath(r, f.File, f.Module)
			if loc != "" && f.Line > 0 {
				loc = fmt.Sprintf("%s:%d", loc, f.Line)
			}
			fmt.Fprintf(&b, "%d. **%s** `%s/%s` — `%s` — %s\n",
				i+1, f.Severity, mdEscape(f.Tool), mdEscape(f.Rule), mdEscape(loc), mdEscape(f.Message))
		}
		b.WriteByte('\n')
	}
	if r.DesignMetrics != nil {
		writeSummaryDesignMetrics(&b, r.DesignMetrics)
	}
	if r.DesignMetricsDelta != nil {
		writeSummaryDesignMetricsDelta(&b, r.DesignMetricsDelta)
	}
	b.WriteString("comparison: unavailable (pass two comparable full reports to 'gek compare' for new/fixed/existing)\n")
	return b.String()
}

// writeSummaryExceptions renders the Exceptions & Suppressions section: gate
// findings and positive suppression deltas, so reviewers see enforcement
// changes next to the findings. Omitted when there are none.
func writeSummaryExceptions(b *strings.Builder, r *Report) {
	deltas := suppressionDeltasOf(r)
	n := len(r.GateFindings)
	for _, d := range deltas {
		if d.Delta > 0 {
			n++
		}
	}
	if n == 0 {
		return
	}
	fmt.Fprintf(b, "## Exceptions & Suppressions (%d)\n\n", n)
	for _, g := range r.GateFindings {
		detail := normalizeMessage(g.Text)
		if detail == "" && g.High {
			detail = "high-risk enforcement file modified"
		}
		line := ""
		if g.Line > 0 {
			line = ":" + strconv.Itoa(g.Line)
		}
		fmt.Fprintf(b, "- `%s` `%s%s`", mdEscape(g.Tag), mdEscape(CleanRelativePath(g.File, "")), line)
		if detail != "" {
			fmt.Fprintf(b, " — %s", mdEscape(detail))
		}
		b.WriteByte('\n')
	}
	for _, d := range deltas {
		if d.Delta <= 0 {
			continue
		}
		fmt.Fprintf(b, "- `SUPPRESSION-DELTA` `%s` — +%d (%s)\n", mdEscape(d.Package), d.Delta, mdEscape(formatSuppressionDeltaDetail(d)))
	}
	b.WriteByte('\n')
}

func writeSummarySignals(b *strings.Builder, signals []DesignSignal) {
	const maxSignals = 10
	for i, s := range signals {
		if i == maxSignals {
			fmt.Fprintf(b, "- ... and %d more signals\n", len(signals)-maxSignals)
			break
		}
		fmt.Fprintf(b, "- `%s` (%s): %s\n", mdEscape(s.ID), mdEscape(s.Package), mdEscape(s.Message))
	}
}

func writeSummaryDesignMetrics(b *strings.Builder, dm *DesignMetrics) {
	if len(dm.Signals) == 0 && len(dm.LayerCycles) == 0 && len(dm.TemporalCoupling) == 0 &&
		len(dm.Suppressions) == 0 && len(dm.Dependencies) == 0 {
		return
	}
	b.WriteString("## Design telemetry (audit-only)\n\n")
	var parts []string
	if len(dm.LayerCycles) > 0 {
		parts = append(parts, fmt.Sprintf("%d layer cycle(s)", len(dm.LayerCycles)))
	}
	if len(dm.TemporalCoupling) > 0 {
		parts = append(parts, fmt.Sprintf("%d coupled pair(s)", len(dm.TemporalCoupling)))
	}
	if len(dm.Suppressions) > 0 {
		total := 0
		for _, s := range dm.Suppressions {
			total += s.Total
		}
		parts = append(parts, fmt.Sprintf("%d suppression(s) across %d package(s)", total, len(dm.Suppressions)))
	}
	if len(dm.Dependencies) > 0 {
		direct, indirect := 0, 0
		for _, d := range dm.Dependencies {
			direct += d.Direct
			indirect += d.Indirect
		}
		parts = append(parts, fmt.Sprintf("%d direct / %d indirect dep(s)", direct, indirect))
	}
	if len(parts) > 0 {
		fmt.Fprintf(b, "**Signals summary:** %s\n\n", strings.Join(parts, ", "))
	}
	if len(dm.Signals) > 0 {
		writeSummarySignals(b, dm.Signals)
		b.WriteByte('\n')
	}
}

func writeSummaryDesignMetricsDelta(b *strings.Builder, d *DesignMetricsDelta) {
	rows, total := impactTriageRows(d.Packages)
	if len(d.Signals) == 0 && len(d.SuppressionDeltas) == 0 && len(d.DependencyDrift) == 0 && len(rows) == 0 {
		return
	}
	b.WriteString("## Design telemetry delta (audit-only)\n\n")
	var parts []string
	if len(d.SuppressionDeltas) > 0 {
		parts = append(parts, fmt.Sprintf("%d package(s) with suppression changes", len(d.SuppressionDeltas)))
	}
	if len(d.DependencyDrift) > 0 {
		parts = append(parts, fmt.Sprintf("%d direct dependency change(s)", len(d.DependencyDrift)))
	}
	if len(rows) > 0 {
		parts = append(parts, fmt.Sprintf("%d package(s) with measured impact radius", total))
	}
	if len(parts) > 0 {
		fmt.Fprintf(b, "**Delta summary:** %s\n\n", strings.Join(parts, ", "))
	}
	if len(d.Signals) > 0 {
		writeSummarySignals(b, d.Signals)
		b.WriteByte('\n')
	}
	if len(rows) > 0 {
		fmt.Fprintf(b, "**Impact radius (top %d of %d by transitive importers):**\n\n", len(rows), total)
		for _, r := range rows {
			fmt.Fprintf(b, "- `%s` (`%s`, %s, snapshot %s): direct=%d transitive=%d exported=%+d — %s\n",
				mdEscape(r.pkg), mdEscape(r.module), mdEscape(r.status), mdEscape(r.side),
				r.directFanIn, r.transitive, r.exportedDelta, mdEscape(formatImpactDirect(r.direct, r.directTruncated, r.directFanIn)))
		}
		if total > len(rows) {
			fmt.Fprintf(b, "\n+%d more packages omitted.\n", total-len(rows))
		}
		b.WriteByte('\n')
	}
}
