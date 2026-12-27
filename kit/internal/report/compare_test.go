package report

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func compareTestDigest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func compareTestFinding(tool, rule, file, msg string, line int) Finding {
	return Finding{
		Tool:     tool,
		Rule:     rule,
		Severity: "blocking",
		Module:   ".",
		Package:  ".",
		File:     file,
		Line:     line,
		Column:   1,
		Category: "prod",
		Message:  msg,
	}
}

func baseComparableReport() *ComparableReport {
	rep := NewReport("audit", []string{"."}, []string{}, []Finding{})
	rep.ModulePlan = ModulePlan{Discovered: []string{"."}, Selected: []string{"."}, Checked: []string{"."}}
	rep.Context = &ReportContext{Profile: "standard", MultiModule: "on"}
	rep.Versions = map[string]string{
		"gek":           "0.5.0",
		"gek_commit":    "abc1234",
		"go":            "go1.27.4",
		"go_platform":   "linux/amd64",
		"cgo_enabled":   "0",
		"golangci-lint": "2.16.0",
	}
	rep.ToolStats = map[string]ToolStat{"golangci-lint": {Ran: true}}
	meta := ComparableMeta{
		Complete:      true,
		ConfigDigests: map[string]string{"golangci-lint": compareTestDigest("golangci-config")},
		PolicyDigest:  compareTestDigest("policy"),
	}
	applyEvidence(rep, meta)
	return &ComparableReport{Report: rep, Meta: meta}
}

func comparableReportWith(findings ...Finding) *ComparableReport {
	cr := baseComparableReport()
	// Rendered reports always carry a non-null findings array; nil here means
	// "explicitly empty", matching NewReport.
	if findings == nil {
		findings = []Finding{}
	}
	cr.Report.Findings = findings
	cr.Report.Summary = Summarize(findings)
	cr.Report.ToolStats["golangci-lint"] = ToolStat{Ran: true, Findings: len(findings)}
	return cr
}

func hasReason(reasons []string, substr string) bool {
	for _, r := range reasons {
		if strings.Contains(r, substr) {
			return true
		}
	}
	return false
}

func TestCheckComparableMatch(t *testing.T) {
	b := comparableReportWith(compareTestFinding("golangci-lint", "errcheck", "a.go", "unchecked", 1))
	c := comparableReportWith(compareTestFinding("golangci-lint", "errcheck", "a.go", "unchecked", 9))
	ok, reasons := CheckComparableReports(b, c)
	if !ok {
		t.Fatalf("expected comparable, reasons=%v", reasons)
	}
	if len(reasons) != 0 {
		t.Fatalf("expected no reasons, got %v", reasons)
	}
}

// Identical gek_commit and go_platform on both sides stay comparable, including
// two unstamped source builds that both report "unknown".
func TestCompareIdenticalCommitAndPlatformComparable(t *testing.T) {
	for _, commit := range []string{"abc1234", "unknown"} {
		b := comparableReportWith()
		c := comparableReportWith()
		b.Report.Versions["gek_commit"] = commit
		c.Report.Versions["gek_commit"] = commit
		b.Report.Versions["go_platform"] = "darwin/arm64"
		c.Report.Versions["go_platform"] = "darwin/arm64"
		ok, reasons := CheckComparableReports(b, c)
		if !ok {
			t.Fatalf("identical gek_commit %q + go_platform must stay comparable: %v", commit, reasons)
		}
	}
}

func TestCheckComparableIgnoresInformationalNotes(t *testing.T) {
	b := comparableReportWith()
	b.Report.Notes = []string{"design metrics skipped: telemetry unavailable", "Run with --explain-metrics for definitions"}
	c := comparableReportWith()
	ok, reasons := CheckComparableReports(b, c)
	if !ok {
		t.Fatalf("design metrics notes must not block comparability: %v", reasons)
	}
}

func TestCompareOutcomes(t *testing.T) {
	f := func(file, msg string, line int) Finding {
		return compareTestFinding("golangci-lint", "errcheck", file, msg, line)
	}
	cases := []struct {
		name         string
		baseline     []Finding
		current      []Finding
		renames      map[string]string
		wantNew      int
		wantFixed    int
		wantExisting int
	}{
		{
			name:         "clean match same finding",
			baseline:     []Finding{f("a.go", "unchecked", 10)},
			current:      []Finding{f("a.go", "unchecked", 10)},
			wantExisting: 1,
		},
		{
			name:         "line shift is existing",
			baseline:     []Finding{f("a.go", "unchecked", 10)},
			current:      []Finding{f("a.go", "unchecked", 42)},
			wantExisting: 1,
		},
		{
			name:     "added finding is new",
			baseline: nil,
			current:  []Finding{f("a.go", "unchecked", 1)},
			wantNew:  1,
		},
		{
			name:      "removed finding is fixed",
			baseline:  []Finding{f("a.go", "unchecked", 1)},
			current:   nil,
			wantFixed: 1,
		},
		{
			name:         "duplicates 2 to 3",
			baseline:     []Finding{f("a.go", "unchecked", 10), f("a.go", "unchecked", 20)},
			current:      []Finding{f("a.go", "unchecked", 5), f("a.go", "unchecked", 15), f("a.go", "unchecked", 25)},
			wantNew:      1,
			wantExisting: 2,
		},
		{
			name:         "duplicates 2 to 1",
			baseline:     []Finding{f("a.go", "unchecked", 10), f("a.go", "unchecked", 20)},
			current:      []Finding{f("a.go", "unchecked", 50)},
			wantFixed:    1,
			wantExisting: 1,
		},
		{
			name:         "explicit rename is existing",
			baseline:     []Finding{f("old.go", "unchecked", 10)},
			current:      []Finding{f("new.go", "unchecked", 10)},
			renames:      map[string]string{"old.go": "new.go"},
			wantExisting: 1,
		},
		{
			name:         "normalized rename is existing",
			baseline:     []Finding{f("./old.go", "unchecked", 10)},
			current:      []Finding{f("new.go", "unchecked", 10)},
			renames:      map[string]string{"./old.go": "./new.go"},
			wantExisting: 1,
		},
		{
			name:      "unmapped rename is fixed plus new",
			baseline:  []Finding{f("old.go", "unchecked", 10)},
			current:   []Finding{f("new.go", "unchecked", 10)},
			wantNew:   1,
			wantFixed: 1,
		},
		{
			name:         "duplicates across rename",
			baseline:     []Finding{f("old.go", "unchecked", 10), f("old.go", "unchecked", 20)},
			current:      []Finding{f("new.go", "unchecked", 10), f("new.go", "unchecked", 20)},
			renames:      map[string]string{"old.go": "new.go"},
			wantExisting: 2,
		},
		{
			name:         "whitespace message drift is existing",
			baseline:     []Finding{f("a.go", "unchecked  error\n", 10)},
			current:      []Finding{f("a.go", "unchecked error", 10)},
			wantExisting: 1,
		},
		{
			name:      "different messages do not match",
			baseline:  []Finding{f("a.go", "unchecked", 10)},
			current:   []Finding{f("a.go", "other", 10)},
			wantNew:   1,
			wantFixed: 1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := comparableReportWith(tc.baseline...)
			c := comparableReportWith(tc.current...)
			got := CompareReports(b, c, tc.renames)
			if !got.Comparable {
				t.Fatalf("expected comparable, reasons=%v", got.Reasons)
			}
			if len(got.New) != tc.wantNew || len(got.Fixed) != tc.wantFixed || len(got.Existing) != tc.wantExisting {
				t.Fatalf("got new=%d fixed=%d existing=%d, want new=%d fixed=%d existing=%d",
					len(got.New), len(got.Fixed), len(got.Existing), tc.wantNew, tc.wantFixed, tc.wantExisting)
			}
			if len(got.Reasons) != 0 {
				t.Fatalf("expected no reasons, got %v", got.Reasons)
			}
		})
	}
}

func TestCompareLineShiftReportsCurrentLocation(t *testing.T) {
	b := comparableReportWith(compareTestFinding("golangci-lint", "errcheck", "a.go", "unchecked", 10))
	c := comparableReportWith(compareTestFinding("golangci-lint", "errcheck", "a.go", "unchecked", 42))
	got := CompareReports(b, c, nil)
	if !got.Comparable || len(got.Existing) != 1 {
		t.Fatalf("expected one existing finding, got %+v", got)
	}
	if got.Existing[0].Line != 42 {
		t.Fatalf("existing finding should carry current line 42, got %d", got.Existing[0].Line)
	}
}

func TestCompareRepoRelativeModulePathsMatch(t *testing.T) {
	bf := compareTestFinding("golangci-lint", "errcheck", "pkg/x.go", "unchecked", 3)
	bf.Module = "sub"
	cf := compareTestFinding("golangci-lint", "errcheck", "sub/pkg/x.go", "unchecked", 9)
	cf.Module = "sub"
	b := comparableReportWith(bf)
	c := comparableReportWith(cf)
	got := CompareReports(b, c, nil)
	if !got.Comparable || len(got.Existing) != 1 || len(got.New) != 0 || len(got.Fixed) != 0 {
		t.Fatalf("expected module-relative and repo-relative paths to match, got %+v", got)
	}
}

func TestCompareSameRepoNamesInDifferentModulesDoNotCollide(t *testing.T) {
	bf1 := compareTestFinding("golangci-lint", "errcheck", "main.go", "unchecked", 3)
	bf1.Module = "a"
	bf2 := compareTestFinding("golangci-lint", "errcheck", "main.go", "unchecked", 3)
	bf2.Module = "b"
	cf := compareTestFinding("golangci-lint", "errcheck", "main.go", "unchecked", 3)
	cf.Module = "a"
	b := comparableReportWith(bf1, bf2)
	c := comparableReportWith(cf)
	got := CompareReports(b, c, nil)
	if !got.Comparable || len(got.Existing) != 1 || len(got.Fixed) != 1 || len(got.New) != 0 {
		t.Fatalf("expected distinct module paths, got %+v", got)
	}
}

func TestCompareRenamesNormalized(t *testing.T) {
	b := comparableReportWith(compareTestFinding("golangci-lint", "errcheck", "old.go", "unchecked", 1))
	c := comparableReportWith(compareTestFinding("golangci-lint", "errcheck", "new.go", "unchecked", 1))
	got := CompareReports(b, c, map[string]string{"./old.go": "./new.go"})
	if !got.Comparable {
		t.Fatalf("expected comparable: %v", got.Reasons)
	}
	if got.Renames["old.go"] != "new.go" {
		t.Fatalf("renames not normalized: %v", got.Renames)
	}
	if len(got.Existing) != 1 {
		t.Fatalf("expected existing finding, got %+v", got)
	}
}

func TestCompareReportsFailsClosedOnMissingEvidence(t *testing.T) {
	b, c := comparableReportWith(), comparableReportWith()
	got := CompareReports(b, c, nil)
	if !got.Comparable {
		t.Fatalf("expected comparable: %v", got.Reasons)
	}
	// Bypass wrapper evidence: the raw *Report on this worktree has no evidence fields.
	rawB := NewReport("audit", []string{"."}, []string{}, nil)
	rawC := NewReport("audit", []string{"."}, []string{}, nil)
	rawB.Context = &ReportContext{Profile: "standard", MultiModule: "on"}
	rawC.Context = &ReportContext{Profile: "standard", MultiModule: "on"}
	rawB.Versions = map[string]string{"gek": "0.5.0", "go": "go1.27.4", "golangci-lint": "2.16.0"}
	rawC.Versions = map[string]string{"gek": "0.5.0", "go": "go1.27.4", "golangci-lint": "2.16.0"}
	rawB.ToolStats = map[string]ToolStat{"golangci-lint": {Ran: true}}
	rawC.ToolStats = map[string]ToolStat{"golangci-lint": {Ran: true}}
	rawB.ModulePlan.Discovered = []string{"."}
	rawC.ModulePlan.Discovered = []string{"."}
	gotRaw := Compare(rawB, rawC, nil)
	if gotRaw.Comparable {
		t.Fatalf("raw *Report without evidence must fail closed: %+v", gotRaw)
	}
	for _, want := range []string{"complete evidence missing", "config_digests missing", "policy_digest missing"} {
		if !hasReason(gotRaw.Reasons, want) {
			t.Fatalf("missing reason %q in %v", want, gotRaw.Reasons)
		}
	}
}

// Two checkouts of the same repo with the same relative --dir stay comparable;
// only the repo-relative target matters, not the absolute checkout path.
func TestCompareSameRelativeDirInDifferentCheckoutsComparable(t *testing.T) {
	b := comparableReportWith(compareTestFinding("golangci-lint", "errcheck", "a.go", "unchecked", 1))
	c := comparableReportWith(compareTestFinding("golangci-lint", "errcheck", "a.go", "unchecked", 9))
	b.Report.Context.GitRoot = "/worktrees/one"
	b.Report.Context.Dir = "/worktrees/one/sub"
	c.Report.Context.GitRoot = "/worktrees/two"
	c.Report.Context.Dir = "/worktrees/two/sub"
	ok, reasons := CheckComparableReports(b, c)
	if !ok {
		t.Fatalf("same relative --dir across checkouts must stay comparable: %v", reasons)
	}
	// A different subtree in the same repo fails closed with a concrete reason.
	c.Report.Context.Dir = "/worktrees/two/other"
	ok, reasons = CheckComparableReports(b, c)
	if ok || !hasReason(reasons, "context.dir mismatch") {
		t.Fatalf("different subtrees must be non-comparable with a dir reason: ok=%v reasons=%v", ok, reasons)
	}
}

func TestCheckComparableRejectsNonAuditCommands(t *testing.T) {
	commands := []string{"diff", "check", "verify", "check-architecture", "test", "test-race", "unknown"}
	for _, cmd := range commands {
		t.Run(cmd, func(t *testing.T) {
			b := comparableReportWith()
			c := comparableReportWith()
			c.Report.Command = cmd
			got := CompareReports(b, c, nil)
			if got.Comparable {
				t.Fatalf("command %q must not be comparable", cmd)
			}
			if !hasReason(got.Reasons, "only complete audit reports are comparable") {
				t.Fatalf("missing audit-only reason: %v", got.Reasons)
			}
			if !hasReason(got.Reasons, fmt.Sprintf("current command %q", cmd)) {
				t.Fatalf("missing command name in reasons: %v", got.Reasons)
			}
		})
	}
}

func TestCompareNonComparableReasons(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(b, c *ComparableReport)
		want   string
	}{
		{
			name:   "baseline diff command",
			mutate: func(b, _ *ComparableReport) { b.Report.Command = "diff" },
			want:   "only complete audit reports are comparable",
		},
		{
			name:   "mismatched command",
			mutate: func(b, c *ComparableReport) { b.Report.Command = "check"; c.Report.Command = "verify" },
			want:   "command mismatch",
		},
		{
			name: "different discovered modules",
			mutate: func(b, c *ComparableReport) {
				b.Report.ModulePlan.Discovered = []string{"a"}
				c.Report.ModulePlan.Discovered = []string{"b"}
			},
			want: "module scope mismatch (module_plan.discovered)",
		},
		{
			name: "different modules fallback",
			mutate: func(b, c *ComparableReport) {
				b.Report.ModulePlan.Discovered = nil
				c.Report.ModulePlan.Discovered = nil
				b.Report.Modules = []string{"a"}
				c.Report.Modules = []string{"b"}
			},
			want: "module scope mismatch (modules)",
		},
		{
			name:   "different tags",
			mutate: func(_, c *ComparableReport) { c.Report.Tags = []string{"integration"} },
			want:   "tags mismatch",
		},
		{
			name:   "different profile",
			mutate: func(_, c *ComparableReport) { c.Report.Context.Profile = "strict" },
			want:   "context.profile mismatch",
		},
		{
			name:   "different multi_module",
			mutate: func(_, c *ComparableReport) { c.Report.Context.MultiModule = "off" },
			want:   "context.multi_module mismatch",
		},
		{
			name: "different --dir target",
			mutate: func(b, c *ComparableReport) {
				b.Report.Context.GitRoot = "/repo"
				b.Report.Context.Dir = "/repo/a"
				c.Report.Context.GitRoot = "/repo"
				c.Report.Context.Dir = "/repo/b"
			},
			want: "context.dir mismatch",
		},
		{
			name:   "baseline context missing",
			mutate: func(b, _ *ComparableReport) { b.Report.Context = nil },
			want:   "baseline context missing",
		},
		{
			name:   "current context missing",
			mutate: func(_, c *ComparableReport) { c.Report.Context = nil },
			want:   "current context missing",
		},
		{
			name:   "different gek version",
			mutate: func(_, c *ComparableReport) { c.Report.Versions["gek"] = "0.5.1" },
			want:   `versions["gek"] mismatch`,
		},
		{
			name:   "different gek_commit",
			mutate: func(_, c *ComparableReport) { c.Report.Versions["gek_commit"] = "def456" },
			want:   `versions["gek_commit"] mismatch`,
		},
		{
			name: "unknown gek_commit vs stamped gek_commit",
			mutate: func(b, c *ComparableReport) {
				b.Report.Versions["gek_commit"] = "unknown"
				c.Report.Versions["gek_commit"] = "abc1234"
			},
			want: `versions["gek_commit"] mismatch`,
		},
		{
			name:   "missing gek_commit",
			mutate: func(b, _ *ComparableReport) { delete(b.Report.Versions, "gek_commit") },
			want:   `baseline versions missing "gek_commit"`,
		},
		{
			name:   "different go_platform",
			mutate: func(_, c *ComparableReport) { c.Report.Versions["go_platform"] = "darwin/arm64" },
			want:   `versions["go_platform"] mismatch`,
		},
		{
			name:   "missing go_platform",
			mutate: func(_, c *ComparableReport) { delete(c.Report.Versions, "go_platform") },
			want:   `current versions missing "go_platform"`,
		},
		{
			name:   "different go version",
			mutate: func(_, c *ComparableReport) { c.Report.Versions["go"] = "go1.28.0" },
			want:   `versions["go"] mismatch`,
		},
		{
			name:   "different golangci-lint version",
			mutate: func(_, c *ComparableReport) { c.Report.Versions["golangci-lint"] = "2.17.0" },
			want:   `versions["golangci-lint"] mismatch`,
		},
		{
			name:   "missing gek version key",
			mutate: func(b, _ *ComparableReport) { delete(b.Report.Versions, "gek") },
			want:   `baseline versions missing "gek"`,
		},
		{
			name:   "missing golangci-lint version key",
			mutate: func(_, c *ComparableReport) { delete(c.Report.Versions, "golangci-lint") },
			want:   `current versions missing "golangci-lint"`,
		},
		{
			name: "archcheck version required when archcheck ran",
			mutate: func(b, c *ComparableReport) {
				b.Report.ToolStats["archcheck"] = ToolStat{Ran: true}
				c.Report.ToolStats["archcheck"] = ToolStat{Ran: true}
			},
			want: `baseline versions missing "archcheck"`,
		},
		{
			name: "different archcheck version",
			mutate: func(b, c *ComparableReport) {
				b.Report.Versions["archcheck"] = "0.5.0"
				c.Report.Versions["archcheck"] = "0.5.1"
				b.Report.ToolStats["archcheck"] = ToolStat{Ran: true}
				c.Report.ToolStats["archcheck"] = ToolStat{Ran: true}
			},
			want: `versions["archcheck"] mismatch`,
		},
		{
			name:   "baseline versions missing",
			mutate: func(b, _ *ComparableReport) { b.Report.Versions = nil },
			want:   "baseline versions missing",
		},
		{
			name:   "current versions missing",
			mutate: func(_, c *ComparableReport) { c.Report.Versions = nil },
			want:   "current versions missing",
		},
		{
			name:   "baseline tool_stats missing",
			mutate: func(b, _ *ComparableReport) { b.Report.ToolStats = nil },
			want:   "baseline tool_stats missing",
		},
		{
			name:   "current tool_stats missing",
			mutate: func(_, c *ComparableReport) { c.Report.ToolStats = nil },
			want:   "current tool_stats missing",
		},
		{
			name:   "different ran tools",
			mutate: func(_, c *ComparableReport) { c.Report.ToolStats["gofmt"] = ToolStat{Ran: true} },
			want:   "tool_stats ran tools mismatch",
		},
		{
			name:   "error note",
			mutate: func(b, _ *ComparableReport) { b.Report.Notes = []string{"error: lint crashed"} },
			want:   "error: lint crashed",
		},
		{
			name:   "incomplete note",
			mutate: func(_, c *ComparableReport) { c.Report.Notes = []string{"run incomplete"} },
			want:   "run incomplete",
		},
		{
			name:   "skipped note",
			mutate: func(_, c *ComparableReport) { c.Report.Notes = []string{"golangci-lint skipped"} },
			want:   "golangci-lint skipped",
		},
		{
			name:   "baseline complete false",
			mutate: func(b, _ *ComparableReport) { b.Meta.Complete = false },
			want:   "baseline complete evidence missing",
		},
		{
			name:   "current complete false",
			mutate: func(_, c *ComparableReport) { c.Meta.Complete = false },
			want:   "current complete evidence missing",
		},
		{
			name:   "baseline config_digests missing",
			mutate: func(b, _ *ComparableReport) { b.Meta.ConfigDigests = nil },
			want:   "baseline config_digests missing",
		},
		{
			name:   "current config_digests invalid",
			mutate: func(_, c *ComparableReport) { c.Meta.ConfigDigests = map[string]string{"golangci-lint": ""} },
			want:   "current config_digests invalid",
		},
		{
			name: "config_digests mismatch",
			mutate: func(_, c *ComparableReport) {
				c.Meta.ConfigDigests = map[string]string{"golangci-lint": compareTestDigest("other")}
			},
			want: "config_digests mismatch",
		},
		{
			name:   "baseline policy_digest missing",
			mutate: func(b, _ *ComparableReport) { b.Meta.PolicyDigest = "" },
			want:   "baseline policy_digest missing",
		},
		{
			name:   "current policy_digest missing",
			mutate: func(_, c *ComparableReport) { c.Meta.PolicyDigest = "" },
			want:   "current policy_digest missing",
		},
		{
			name:   "policy_digest mismatch",
			mutate: func(_, c *ComparableReport) { c.Meta.PolicyDigest = compareTestDigest("other-policy") },
			want:   "policy_digest mismatch",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := comparableReportWith()
			c := comparableReportWith()
			tc.mutate(b, c)
			got := CompareReports(b, c, nil)
			if got.Comparable {
				t.Fatalf("expected non-comparable")
			}
			if !hasReason(got.Reasons, tc.want) {
				t.Fatalf("missing reason %q in %v", tc.want, got.Reasons)
			}
			if got.New == nil || got.Fixed == nil || got.Existing == nil {
				t.Fatalf("slices must be non-nil on unavailable comparison: %+v", got)
			}
			if len(got.New)+len(got.Fixed)+len(got.Existing) != 0 {
				t.Fatalf("unavailable comparison must not populate findings: %+v", got)
			}
		})
	}
}

func TestCompareCollectsAllReasons(t *testing.T) {
	b := comparableReportWith()
	c := comparableReportWith()
	c.Report.Command = "diff"
	c.Report.ModulePlan.Discovered = []string{"other"}
	c.Report.Tags = []string{"tag"}
	c.Report.Context.Profile = "strict"
	c.Report.Versions["gek"] = "9.9.9"
	c.Meta.PolicyDigest = compareTestDigest("changed")
	got := CompareReports(b, c, nil)
	if got.Comparable {
		t.Fatal("expected non-comparable")
	}
	for _, want := range []string{
		"only complete audit reports are comparable",
		"command mismatch",
		"module scope mismatch",
		"tags mismatch",
		"context.profile mismatch",
		`versions["gek"] mismatch`,
		"policy_digest mismatch",
	} {
		if !hasReason(got.Reasons, want) {
			t.Fatalf("missing reason %q in %v", want, got.Reasons)
		}
	}
	if len(got.Reasons) < 7 {
		t.Fatalf("expected all reasons collected, got %d: %v", len(got.Reasons), got.Reasons)
	}
}

func TestCompareNilReports(t *testing.T) {
	gotNilBoth := CompareReports(nil, nil, nil)
	if gotNilBoth.Comparable || !hasReason(gotNilBoth.Reasons, "baseline report missing") ||
		!hasReason(gotNilBoth.Reasons, "current report missing") {
		t.Fatalf("unexpected nil/nil result: %+v", gotNilBoth)
	}
	gotNilBaseline := Compare(nil, NewReport("audit", []string{"."}, nil, nil), nil)
	if gotNilBaseline.Comparable || !hasReason(gotNilBaseline.Reasons, "baseline report missing") {
		t.Fatalf("unexpected nil baseline result: %+v", gotNilBaseline)
	}
	if len(gotNilBaseline.New) != 0 || gotNilBaseline.New == nil {
		t.Fatalf("expected non-nil empty new slice: %+v", gotNilBaseline)
	}
}

func sampleComparison() (*Comparison, *Comparison) {
	f := func(file, msg string, line int) Finding {
		return compareTestFinding("golangci-lint", "errcheck", file, msg, line)
	}
	b := comparableReportWith(f("a.go", "existing issue", 10), f("gone.go", "fixed issue", 2))
	c := comparableReportWith(f("a.go", "existing issue", 60), f("added.go", "new issue", 4))
	ok := CompareReports(b, c, nil)
	badB := comparableReportWith(f("a.go", "existing issue", 10))
	badC := comparableReportWith(f("a.go", "existing issue", 10))
	badC.Report.Tags = []string{"integration"}
	bad := CompareReports(badB, badC, nil)
	return ok, bad
}

func TestRenderComparisonText(t *testing.T) {
	ok, bad := sampleComparison()
	text := RenderComparisonText(ok)
	for _, want := range []string{
		"new (1):", "fixed (1):", "existing (1):",
		"summary: new=1 fixed=1 existing=1",
		"added.go:4", "gone.go:2", "a.go:60",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("comparable text missing %q:\n%s", want, text)
		}
	}
	unavailable := RenderComparisonText(bad)
	if !strings.Contains(unavailable, "comparison unavailable:") {
		t.Fatalf("missing unavailable header:\n%s", unavailable)
	}
	if !strings.Contains(unavailable, "tags mismatch") {
		t.Fatalf("missing concrete reason:\n%s", unavailable)
	}
	for _, forbidden := range []string{"new=0", "fixed=0", "0 new", "0 fixed", "summary:"} {
		if strings.Contains(unavailable, forbidden) {
			t.Fatalf("unavailable text must not claim clean delta (%q):\n%s", forbidden, unavailable)
		}
	}
	if got := RenderComparisonText(nil); !strings.Contains(got, "comparison unavailable:") {
		t.Fatalf("nil comparison text: %s", got)
	}
}

func TestRenderComparisonMarkdown(t *testing.T) {
	ok, bad := sampleComparison()
	md := RenderComparisonMarkdown(ok)
	for _, want := range []string{
		"| New | 1 |", "| Fixed | 1 |", "| Existing | 1 |",
		"## New (1)", "## Fixed (1)", "## Existing (1)",
		"`added.go:4:1`", "`gone.go:2:1`", "`a.go:60:1`",
	} {
		if !strings.Contains(md, want) {
			t.Fatalf("comparable markdown missing %q:\n%s", want, md)
		}
	}
	unavailable := RenderComparisonMarkdown(bad)
	if !strings.Contains(unavailable, "comparison unavailable:") {
		t.Fatalf("missing unavailable header:\n%s", unavailable)
	}
	if !strings.Contains(unavailable, "tags mismatch") {
		t.Fatalf("missing concrete reason:\n%s", unavailable)
	}
	for _, forbidden := range []string{"new=0", "fixed=0", "0 new", "0 fixed", "| New | 0 |", "| Fixed | 0 |", "| Existing | 0 |"} {
		if strings.Contains(unavailable, forbidden) {
			t.Fatalf("unavailable markdown must not claim clean delta (%q):\n%s", forbidden, unavailable)
		}
	}
	if got := RenderComparisonMarkdown(nil); !strings.Contains(got, "comparison unavailable:") {
		t.Fatalf("nil comparison markdown: %s", got)
	}
}

func TestRenderComparisonJSON(t *testing.T) {
	ok, bad := sampleComparison()
	data, err := RenderComparisonJSON(ok)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var got Comparison
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, data)
	}
	if !got.Comparable || len(got.New) != 1 || len(got.Fixed) != 1 || len(got.Existing) != 1 {
		t.Fatalf("unexpected comparable JSON: %+v", got)
	}
	if strings.Contains(string(data), `"reasons"`) {
		t.Fatalf("comparable JSON should omit reasons:\n%s", data)
	}

	badData, err := RenderComparisonJSON(bad)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(badData, &raw); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, badData)
	}
	for _, key := range []string{"new", "fixed", "existing"} {
		if trim := strings.TrimSpace(string(raw[key])); trim != "[]" {
			t.Fatalf("unavailable JSON %q must be [] not %s:\n%s", key, trim, badData)
		}
	}
	var badGot Comparison
	if err := json.Unmarshal(badData, &badGot); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if badGot.Comparable || len(badGot.Reasons) == 0 {
		t.Fatalf("unavailable JSON must carry reasons: %+v", badGot)
	}
	if _, err := RenderComparisonJSON(nil); err == nil {
		t.Fatal("expected error for nil comparison")
	}
}

func writeTempReport(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "report.json")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write report: %v", err)
	}
	return path
}

func validComparableReportJSON() string {
	return fmt.Sprintf(`{
  "tool": "gek",
  "command": "audit",
  "modules": ["."],
  "tags": [],
  "module_plan": {"discovered": ["."], "selected": ["."], "checked": ["."]},
  "context": {"profile": "standard", "multi_module": "on"},
  "versions": {"gek": "0.5.0", "gek_commit": "abc1234", "go": "go1.27.4", "go_platform": "linux/amd64", "cgo_enabled": "0", "golangci-lint": "2.16.0"},
  "summary": {"total": 1, "blocking": 1, "advisory": 0, "audit": 0},
  "tool_stats": {"golangci-lint": {"findings": 1, "exit_code": 1, "ran": true}},
  "complete": true,
  "config_digests": {"golangci-lint": %q},
  "policy_digest": %q,
  "findings": [{"tool":"golangci-lint","rule":"errcheck","severity":"blocking","module":".","package":".","file":"a.go","line":10,"column":1,"category":"prod","message":"unchecked"}]
}`, compareTestDigest("golangci-config"), compareTestDigest("policy"))
}

func TestLoadReportAndLoadComparableReportValid(t *testing.T) {
	path := writeTempReport(t, validComparableReportJSON())
	rep, err := LoadReport(path)
	if err != nil {
		t.Fatalf("LoadReport: %v", err)
	}
	if rep.Command != "audit" || rep.Tool != "gek" || len(rep.Findings) != 1 {
		t.Fatalf("unexpected report: %+v", rep)
	}
	cr, err := LoadComparableReport(path)
	if err != nil {
		t.Fatalf("LoadComparableReport: %v", err)
	}
	if !cr.Meta.Complete || cr.Meta.PolicyDigest == "" || len(cr.Meta.ConfigDigests) != 1 {
		t.Fatalf("evidence not loaded: %+v", cr.Meta)
	}
	ok, reasons := CheckComparableReports(cr, cr)
	if !ok {
		t.Fatalf("loaded report should be comparable to itself: %v", reasons)
	}
	got := CompareReports(cr, cr, nil)
	if !got.Comparable || len(got.Existing) != 1 || len(got.New) != 0 || len(got.Fixed) != 0 {
		t.Fatalf("unexpected comparison: %+v", got)
	}
}

func TestLoadComparableReportIncompleteIsUnavailable(t *testing.T) {
	content := strings.Replace(validComparableReportJSON(), `"complete": true`, `"complete": false`, 1)
	path := writeTempReport(t, content)
	cr, err := LoadComparableReport(path)
	if err != nil {
		t.Fatalf("LoadComparableReport: %v", err)
	}
	got := CompareReports(cr, cr, nil)
	if got.Comparable {
		t.Fatal("incomplete report must not be comparable")
	}
	if !hasReason(got.Reasons, "complete evidence missing") {
		t.Fatalf("missing complete reason: %v", got.Reasons)
	}
}

func TestLoadReportErrors(t *testing.T) {
	cases := []struct {
		name    string
		content string
		wantErr string
	}{
		{"invalid json", `{"command":`, "invalid JSON"},
		{"empty file", "", "empty JSON output"},
		{"unknown command", `{"tool":"gek","command":"bogus"}`, "unknown report command"},
		{"missing command", `{"tool":"gek"}`, "missing command"},
		{"trailing data", `{"command":"audit"} {}`, "trailing data"},
		{"duplicate key", `{"command":"audit","command":"audit"}`, "duplicate JSON key"},
		{"not an object", `[]`, "expected JSON object"},
		{"wrong field type", `{"command":"audit","findings":"nope"}`, "invalid JSON"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := writeTempReport(t, tc.content)
			if _, err := LoadReport(path); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("LoadReport error = %v, want substring %q", err, tc.wantErr)
			}
			if _, err := LoadComparableReport(path); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("LoadComparableReport error = %v, want substring %q", err, tc.wantErr)
			}
		})
	}
	missing := filepath.Join(t.TempDir(), "absent.json")
	if _, err := LoadReport(missing); err == nil || !strings.Contains(err.Error(), "load report") {
		t.Fatalf("missing file error = %v", err)
	}
	if _, err := LoadComparableReport(missing); err == nil || !strings.Contains(err.Error(), "load report") {
		t.Fatalf("missing file error = %v", err)
	}
}

func TestLoadReportDiffLoadsButIsNotComparable(t *testing.T) {
	content := strings.Replace(validComparableReportJSON(), `"command": "audit"`, `"command": "diff"`, 1)
	path := writeTempReport(t, content)
	cr, err := LoadComparableReport(path)
	if err != nil {
		t.Fatalf("LoadComparableReport: %v", err)
	}
	got := CompareReports(cr, cr, nil)
	if got.Comparable || !hasReason(got.Reasons, "only complete audit reports are comparable") {
		t.Fatalf("diff report must be rejected as non-comparable: %+v", got)
	}
}

// cgo_enabled is part of the build-target evidence: a CGO_ENABLED toggle or a
// stripped key must never be comparable.
func TestCheckComparableCGOEnabledEvidence(t *testing.T) {
	t.Run("mismatched cgo_enabled", func(t *testing.T) {
		b := comparableReportWith()
		c := comparableReportWith()
		c.Report.Versions["cgo_enabled"] = "1"
		ok, reasons := CheckComparableReports(b, c)
		if ok || !hasReason(reasons, `versions["cgo_enabled"] mismatch: baseline "0" vs current "1"`) {
			t.Fatalf("expected cgo_enabled mismatch reason: ok=%v reasons=%v", ok, reasons)
		}
	})
	t.Run("missing cgo_enabled", func(t *testing.T) {
		b := comparableReportWith()
		c := comparableReportWith()
		delete(c.Report.Versions, "cgo_enabled")
		ok, reasons := CheckComparableReports(b, c)
		if ok || !hasReason(reasons, `current versions missing "cgo_enabled"`) {
			t.Fatalf("expected missing cgo_enabled reason: ok=%v reasons=%v", ok, reasons)
		}
	})
	t.Run("empty cgo_enabled", func(t *testing.T) {
		b := comparableReportWith()
		c := comparableReportWith()
		c.Report.Versions["cgo_enabled"] = " "
		ok, reasons := CheckComparableReports(b, c)
		if ok || !hasReason(reasons, `current versions missing "cgo_enabled"`) {
			t.Fatalf("expected missing cgo_enabled reason for blank value: ok=%v reasons=%v", ok, reasons)
		}
	})
}

// A stripped, null, or truncated findings array must never become "fixed":
// presence and summary/tool_stats consistency are checked before any delta.
func TestCheckComparableFindingsConsistency(t *testing.T) {
	valid := validComparableReportJSON()
	rewrite := func(t *testing.T, content string, key string, raw json.RawMessage) string {
		t.Helper()
		var doc map[string]json.RawMessage
		if err := json.Unmarshal([]byte(content), &doc); err != nil {
			t.Fatalf("rewrite %s: %v", key, err)
		}
		if raw == nil {
			delete(doc, key)
		} else {
			doc[key] = raw
		}
		data, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	cases := []struct {
		name    string
		content string
		want    string
	}{
		{
			name:    "deleted findings key",
			content: rewrite(t, valid, "findings", nil),
			want:    "findings missing or null",
		},
		{
			name:    "null findings",
			content: rewrite(t, valid, "findings", json.RawMessage("null")),
			want:    "findings missing or null",
		},
		{
			name:    "empty findings with total 1",
			content: rewrite(t, valid, "findings", json.RawMessage("[]")),
			want:    "summary.total 1 does not match 0 findings",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := writeTempReport(t, tc.content)
			cr, err := LoadComparableReport(path)
			if err != nil {
				t.Fatalf("LoadComparableReport: %v", err)
			}
			got := CompareReports(cr, cr, nil)
			if got.Comparable {
				t.Fatal("expected non-comparable")
			}
			if !hasReason(got.Reasons, tc.want) {
				t.Fatalf("missing reason %q in %v", tc.want, got.Reasons)
			}
			if len(got.New) != 0 || len(got.Fixed) != 0 || len(got.Existing) != 0 {
				t.Fatalf("unavailable comparison must not fabricate delta: %+v", got)
			}
		})
	}

	t.Run("direct callers", func(t *testing.T) {
		// nil findings fail closed with a concrete reason.
		b := comparableReportWith()
		c := comparableReportWith()
		c.Report.Findings = nil
		ok, reasons := CheckComparableReports(b, c)
		if ok || !hasReason(reasons, "current report findings missing or null") {
			t.Fatalf("expected nil findings reason: ok=%v reasons=%v", ok, reasons)
		}
		// A non-nil empty slice with matching zero summary stays comparable.
		b = comparableReportWith()
		c = comparableReportWith()
		c.Report.Findings = []Finding{}
		if ok, reasons := CheckComparableReports(b, c); !ok {
			t.Fatalf("empty-but-present findings must stay comparable: %v", reasons)
		}
	})

	t.Run("inconsistent counts", func(t *testing.T) {
		cases := []struct {
			name   string
			mutate func(r *Report)
			want   string
		}{
			{
				name:   "summary.total exceeds findings",
				mutate: func(r *Report) { r.Summary.Total = 3 },
				want:   "summary.total 3 does not match 0 findings",
			},
			{
				name:   "severity breakdown does not add up",
				mutate: func(r *Report) { r.Summary.Blocking = 2 },
				want:   "summary breakdown blocking=2 advisory=0 audit=0 does not add up to total 0",
			},
			{
				name:   "tool_stats sum exceeds findings",
				mutate: func(r *Report) { r.ToolStats["golangci-lint"] = ToolStat{Ran: true, Findings: 2} },
				want:   "tool_stats findings sum 2 does not match summary.total 0",
			},
			{
				name:   "negative summary count",
				mutate: func(r *Report) { r.Summary.Advisory = -1 },
				want:   "summary has negative counts",
			},
			{
				name:   "negative tool_stats count",
				mutate: func(r *Report) { r.ToolStats["golangci-lint"] = ToolStat{Ran: true, Findings: -1} },
				want:   "tool_stats has negative findings counts",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				b := comparableReportWith()
				c := comparableReportWith()
				tc.mutate(c.Report)
				ok, reasons := CheckComparableReports(b, c)
				if ok || !hasReason(reasons, tc.want) {
					t.Fatalf("expected reason %q: ok=%v reasons=%v", tc.want, ok, reasons)
				}
			})
		}
	})
}

// rewriteJSONKey (used above via the local `rewrite` closure) builds tampered
// report JSON: `nil` raw deletes the top-level key, like jq del(.k).
