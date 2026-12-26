package report

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestFingerprintLineShiftStability(t *testing.T) {
	at10 := Finding{Tool: "golangci-lint", Rule: "errcheck", Severity: "blocking",
		Module: "internal", File: "internal/foo.go", Line: 10, Message: "error not checked"}
	at42 := at10
	at42.Line = 42
	if Fingerprint(at10, 0) != Fingerprint(at42, 0) {
		t.Fatal("fingerprint changed when the finding moved from line 10 to line 42")
	}
}

func TestFingerprintDuplicateDisambiguation(t *testing.T) {
	f := Finding{Tool: "golangci-lint", Rule: "errcheck", Severity: "blocking",
		Module: "internal", File: "internal/foo.go", Line: 7, Message: "error not checked"}
	r := NewReport("check", nil, nil, []Finding{f, f})
	// NewReport sorts; identical findings keep both entries.
	assigned := AssignFingerprints(r.Findings)
	if len(assigned) != 2 {
		t.Fatalf("expected 2 fingerprinted findings, got %d", len(assigned))
	}
	if assigned[0].Fingerprint == assigned[1].Fingerprint {
		t.Fatal("identical duplicate findings must get distinct fingerprints")
	}
	// Stable across calls and independent of input order.
	again := AssignFingerprints([]Finding{f, f})
	if assigned[0].Fingerprint != again[0].Fingerprint || assigned[1].Fingerprint != again[1].Fingerprint {
		t.Fatal("fingerprint assignment is not deterministic")
	}
	// Input slice must not be mutated.
	before := r.Findings[0].File
	AssignFingerprints(r.Findings)
	if r.Findings[0].File != before {
		t.Fatal("AssignFingerprints mutated its input")
	}
}

func TestCleanRelativePath(t *testing.T) {
	cases := []struct{ file, module, want string }{
		{"foo/bar.go", "", "foo/bar.go"},
		{".\\foo\\bar.go", "", "foo/bar.go"},
		{"./foo/bar.go", "", "foo/bar.go"},
		{"pkg/x.go", "sub", "sub/pkg/x.go"},
		{"sub/pkg/x.go", "sub", "sub/pkg/x.go"},
		{"/abs/path.go", "", "abs/path.go"},
		{"C:\\repo\\a.go", "", "repo/a.go"},
		{"../escape.go", "", "escape.go"},
		{"../../deep/escape.go", "", "deep/escape.go"},
		{"", "", ""},
		{".", "", ""},
	}
	for _, tc := range cases {
		if got := CleanRelativePath(tc.file, tc.module); got != tc.want {
			t.Errorf("CleanRelativePath(%q, %q) = %q, want %q", tc.file, tc.module, got, tc.want)
		}
	}
}

func TestRenderPathDirContext(t *testing.T) {
	r := NewReport("check", nil, nil, nil)
	r.Context = &ReportContext{Dir: "/repo/sub/cmd", GitRoot: "/repo"}
	f := Finding{File: "x.go", Line: 3}
	if got := renderPath(r, f.File, ""); got != "sub/cmd/x.go" {
		t.Fatalf("renderPath with --dir context = %q, want sub/cmd/x.go", got)
	}
	// Already repo-relative file is not double-prefixed.
	if got := renderPath(r, "sub/cmd/x.go", ""); got != "sub/cmd/x.go" {
		t.Fatalf("renderPath repo-relative = %q, want unchanged", got)
	}
}

func TestRenderGitLabCodeQuality(t *testing.T) {
	empty, err := RenderGitLabCodeQuality(NewReport("check", nil, nil, nil))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(empty)); got != "[]" {
		t.Fatalf("empty report must render [], got %s", got)
	}

	r := NewReport("check", []string{"m"}, nil, []Finding{
		{Tool: "golangci-lint", Rule: "errcheck", Severity: "blocking", Module: "internal",
			File: "internal/foo.go", Line: 12, Message: "error not checked"},
		{Tool: "archcheck", Rule: "ARCH002", Severity: "advisory", File: "pkg/bar.go", Line: 0,
			Message: "boundary crossed"},
		{Tool: "golangci-lint", Rule: "lll", Severity: "audit", File: "pkg/long.go", Line: 4,
			Message: "line too long"},
		{Tool: "revive", Rule: "nolint", Severity: "advisory", File: "", Line: 2, Message: "locationless"},
	})
	r.GateChecked = true
	r.GateFindings = []GateFinding{{Tag: "ctor-bypass", File: "kit/gate.go", Line: 5, High: true}}

	data, err := RenderGitLabCodeQuality(r)
	if err != nil {
		t.Fatal(err)
	}
	var issues []map[string]any
	if err := json.Unmarshal(data, &issues); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if len(issues) != 4 { // 3 located findings + 1 gate; locationless finding omitted
		t.Fatalf("expected 4 issues (locationless omitted), got %d", len(issues))
	}
	byCheck := map[string]map[string]any{}
	for _, is := range issues {
		byCheck[is["check_name"].(string)] = is
	}
	gq := byCheck["golangci-lint/errcheck"]
	if gq == nil {
		t.Fatal("missing golangci-lint/errcheck issue")
	}
	if gq["severity"] != "critical" {
		t.Errorf("blocking -> critical, got %v", gq["severity"])
	}
	if gq["description"] != "[errcheck] error not checked" {
		t.Errorf("description = %v", gq["description"])
	}
	loc := gq["location"].(map[string]any)
	if loc["path"] != "internal/foo.go" {
		t.Errorf("path = %v", loc["path"])
	}
	if loc["lines"].(map[string]any)["begin"] != float64(12) {
		t.Errorf("begin = %v", loc["lines"].(map[string]any)["begin"])
	}
	if fp, ok := gq["fingerprint"].(string); !ok || len(fp) != 64 {
		t.Errorf("fingerprint must be 64 hex chars, got %v", gq["fingerprint"])
	}
	ac := byCheck["archcheck/ARCH002"]
	if ac["severity"] != "minor" {
		t.Errorf("advisory -> minor, got %v", ac["severity"])
	}
	if got := ac["location"].(map[string]any)["lines"].(map[string]any)["begin"]; got != float64(1) {
		t.Errorf("line 0 must clamp to 1, got %v", got)
	}
	if byCheck["golangci-lint/lll"]["severity"] != "info" {
		t.Error("audit -> info")
	}
	gate := byCheck["gate-integrity/ctor-bypass"]
	if gate == nil {
		t.Fatal("missing gate-integrity issue")
	}
	if gate["severity"] != "critical" {
		t.Errorf("high gate finding -> critical, got %v", gate["severity"])
	}
}

func TestRenderSARIF(t *testing.T) {
	empty, err := RenderSARIF(NewReport("check", nil, nil, nil))
	if err != nil {
		t.Fatal(err)
	}
	var log map[string]any
	if err := json.Unmarshal(empty, &log); err != nil {
		t.Fatalf("invalid SARIF JSON: %v", err)
	}
	if log["version"] != "2.1.0" || log["$schema"] != "https://json.schemastore.org/sarif-2.1.0.json" {
		t.Fatalf("bad SARIF envelope: %v", log)
	}
	run := log["runs"].([]any)[0].(map[string]any)
	if res := run["results"].([]any); len(res) != 0 {
		t.Errorf("empty report must give results [], got %v", res)
	}
	if rules := run["tool"].(map[string]any)["driver"].(map[string]any)["rules"].([]any); len(rules) != 0 {
		t.Errorf("empty report must give rules [], got %v", rules)
	}

	r := NewReport("audit", nil, nil, []Finding{
		{Tool: "golangci-lint", Rule: "errcheck", Severity: "blocking", File: "a dir/a#b%c.go",
			Line: 3, Column: 7, Message: "error not checked"},
		{Tool: "golangci-lint", Rule: "errcheck", Severity: "advisory", File: "other.go",
			Line: 8, Message: "dup rule severity"},
		{Tool: "archcheck", Rule: "ARCH002", Severity: "audit", File: "pkg/bar.go", Line: 0,
			Message: "boundary crossed"},
		{Tool: "revive", Rule: "nolint", Severity: "advisory", File: "", Message: "locationless"},
	})
	r.Versions = map[string]string{"gek": "v0.5.0"}
	r.GateChecked = true
	r.GateFindings = []GateFinding{
		{Tag: "ctor-bypass", File: "kit/gate.go", Line: 5, High: true},
		{Tag: "test-tag", File: "kit/other.go"},
	}

	data, err := RenderSARIF(r)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &log); err != nil {
		t.Fatalf("invalid SARIF JSON: %v", err)
	}
	run = log["runs"].([]any)[0].(map[string]any)
	driver := run["tool"].(map[string]any)["driver"].(map[string]any)
	if driver["name"] != "gek" || driver["version"] != "v0.5.0" {
		t.Errorf("driver = %v", driver)
	}
	results := run["results"].([]any)
	if len(results) != 6 {
		t.Fatalf("expected 6 results (4 findings + 2 gate), got %d", len(results))
	}
	// Deduplicated, sorted rules with most-severe level per rule.
	rules := run["tool"].(map[string]any)["driver"].(map[string]any)["rules"].([]any)
	if len(rules) != 5 {
		t.Fatalf("expected 5 unique rules, got %d", len(rules))
	}
	ids := []string{}
	for _, rr := range rules {
		ids = append(ids, rr.(map[string]any)["id"].(string))
	}
	want := []string{"archcheck/ARCH002", "gate-integrity/ctor-bypass", "gate-integrity/test-tag", "golangci-lint/errcheck", "revive/nolint"}
	if strings.Join(ids, ",") != strings.Join(want, ",") {
		t.Errorf("rules ids = %v, want %v", ids, want)
	}

	byRule := map[string]map[string]any{}
	for _, res := range results {
		m := res.(map[string]any)
		byRule[m["ruleId"].(string)+"@"+m["message"].(map[string]any)["text"].(string)] = m
	}
	escaped := byRule["golangci-lint/errcheck@error not checked"]
	if escaped["level"] != "error" {
		t.Errorf("blocking -> error, got %v", escaped["level"])
	}
	uri := escaped["locations"].([]any)[0].(map[string]any)["physicalLocation"].(map[string]any)["artifactLocation"].(map[string]any)["uri"].(string)
	if uri != "a%20dir/a%23b%25c.go" {
		t.Errorf("uri = %q, want a%%20dir/a%%23b%%25c.go", uri)
	}
	region := escaped["locations"].([]any)[0].(map[string]any)["physicalLocation"].(map[string]any)["region"].(map[string]any)
	if region["startLine"] != float64(3) || region["startColumn"] != float64(7) {
		t.Errorf("region = %v", region)
	}
	if fp := escaped["partialFingerprints"].(map[string]any)["gek/v1"].(string); len(fp) != 64 {
		t.Errorf("partialFingerprints gek/v1 = %v", escaped["partialFingerprints"])
	}
	// advisory duplicate of errcheck keeps error as rule default but is warning itself.
	warn := byRule["golangci-lint/errcheck@dup rule severity"]
	if warn["level"] != "warning" {
		t.Errorf("advisory -> warning, got %v", warn["level"])
	}
	// No-line finding: artifactLocation present, region omitted.
	noline := byRule["archcheck/ARCH002@boundary crossed"]
	phys := noline["locations"].([]any)[0].(map[string]any)["physicalLocation"].(map[string]any)
	if _, ok := phys["region"]; ok {
		t.Errorf("line < 1 must omit region, got %v", phys["region"])
	}
	// Locationless finding: no locations at all.
	if _, ok := byRule["revive/nolint@locationless"]["locations"]; ok {
		t.Error("locationless finding must omit locations")
	}
	// Gate findings: high -> error, else warning.
	if g := byRule["gate-integrity/ctor-bypass@"]; g == nil || g["level"] != "error" {
		t.Errorf("high gate finding level = %v", g)
	}
	if g := byRule["gate-integrity/test-tag@"]; g == nil || g["level"] != "warning" {
		t.Errorf("low gate finding level = %v", g)
	}
}

func TestSARIFFingerprintLineIndependent(t *testing.T) {
	mk := func(line int) *Report {
		r := NewReport("check", nil, nil, []Finding{
			{Tool: "golangci-lint", Rule: "errcheck", Severity: "blocking", File: "a.go", Line: line, Message: "m"},
		})
		return r
	}
	get := func(t *testing.T, r *Report) string {
		t.Helper()
		data, err := RenderSARIF(r)
		if err != nil {
			t.Fatal(err)
		}
		var log map[string]any
		if err := json.Unmarshal(data, &log); err != nil {
			t.Fatal(err)
		}
		res := log["runs"].([]any)[0].(map[string]any)["results"].([]any)[0].(map[string]any)
		return res["partialFingerprints"].(map[string]any)["gek/v1"].(string)
	}
	if get(t, mk(10)) != get(t, mk(42)) {
		t.Fatal("SARIF fingerprint changed across a line shift")
	}
}

func TestRenderSummary(t *testing.T) {
	r := NewReport("check", []string{"svc"}, []string{"integration"}, []Finding{
		{Tool: "golangci-lint", Rule: "errcheck", Severity: "blocking", File: "a.go", Line: 1,
			Message: "pipe | and newline\nin message"},
	})
	for i := 0; i < 12; i++ {
		r.Findings = append(r.Findings, Finding{Tool: "revive", Rule: "style", Severity: "advisory",
			File: "b.go", Line: i + 1, Message: "advisory issue"})
	}
	r.Summary = Summarize(r.Findings)
	r.GateChecked = true
	r.GateFindings = []GateFinding{{Tag: "ctor-bypass", File: "kit/gate.go", Line: 5, High: true, Text: "ctor bypassed"}}

	out := RenderSummary(r)
	if strings.Contains(out, "**Baseline:**") {
		t.Error("baseline header must be absent when no baseline")
	}
	if !strings.Contains(out, "**Tags:** `integration`") || !strings.Contains(out, "**Modules:** svc") {
		t.Error("tags/modules lines missing")
	}
	if !strings.Contains(out, "**Findings:** 13 total — 1 blocking, 12 advisory, 0 audit") {
		t.Errorf("counts line missing in:\n%s", out)
	}
	if !strings.Contains(out, "pipe \\| and newline in message") {
		t.Error("message not markdown-escaped")
	}
	if !strings.Contains(out, "... and 3 more") {
		t.Errorf("truncation note missing in:\n%s", out)
	}
	if !strings.Contains(out, "**Gate integrity:** 1 finding(s)") || !strings.Contains(out, "ctor-bypass") {
		t.Error("gate section missing")
	}
	if !strings.Contains(out, "comparison: unavailable (pass two comparable full reports to 'gek compare' for new/fixed/existing)") {
		t.Error("comparison note missing")
	}

	// Baseline set + clean gate.
	r2 := NewReport("check", nil, nil, nil)
	r2.Baseline = "abc123"
	r2.GateChecked = true
	out2 := RenderSummary(r2)
	if !strings.Contains(out2, "**Baseline:** `abc123`") {
		t.Error("baseline line missing")
	}
	if !strings.Contains(out2, "**Gate integrity:** clean") {
		t.Errorf("clean gate status missing in:\n%s", out2)
	}
}

func TestRenderDispatch(t *testing.T) {
	r := NewReport("check", nil, nil, []Finding{
		{Tool: "t", Rule: "r", Severity: "blocking", File: "a.go", Line: 1, Message: "m"},
	})
	for _, format := range []string{"text", "json", "markdown", "gitlab", "sarif", "summary"} {
		if _, err := Render(r, format); err != nil {
			t.Errorf("Render(%q) error: %v", format, err)
		}
	}
	if _, err := Render(r, "yaml"); err == nil {
		t.Error("unknown format must error")
	}
}
