package report

import (
	"encoding/json"
	"strconv"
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
	// Gate findings: high -> error, else warning; empty gate text gets a
	// fallback message.
	if g := byRule["gate-integrity/ctor-bypass@gate integrity finding"]; g == nil || g["level"] != "error" {
		t.Errorf("high gate finding level = %v", g)
	}
	if g := byRule["gate-integrity/test-tag@gate integrity finding"]; g == nil || g["level"] != "warning" {
		t.Errorf("low gate finding level = %v", g)
	}
}

// Gate findings from gate.Collect (GATE-CONFIG/GATE-FILE) carry no Text; both
// machine formats must still emit a non-empty human message.
func TestGateFindingWithoutTextHasNonEmptyMessage(t *testing.T) {
	r := NewReport("diff", nil, nil, nil)
	r.GateChecked = true
	r.GateFindings = []GateFinding{
		{Tag: "GATE-CONFIG", File: ".golangci.yml", High: true},
		{Tag: "GATE-FILE", File: "AGENTS.md", High: true, Text: "   "},
	}

	sdata, err := RenderSARIF(r)
	if err != nil {
		t.Fatal(err)
	}
	var log struct {
		Runs []struct {
			Results []struct {
				Message struct {
					Text string `json:"text"`
				} `json:"message"`
			} `json:"results"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(sdata, &log); err != nil {
		t.Fatalf("invalid SARIF JSON: %v", err)
	}
	if len(log.Runs) != 1 || len(log.Runs[0].Results) != 2 {
		t.Fatalf("expected 2 SARIF results, got %+v", log.Runs)
	}
	for i, res := range log.Runs[0].Results {
		if msg := res.Message.Text; strings.TrimSpace(msg) == "" {
			t.Fatalf("SARIF message.text must not be empty for gate result %d", i)
		}
	}

	gdata, err := RenderGitLabCodeQuality(r)
	if err != nil {
		t.Fatal(err)
	}
	var issues []struct {
		Description string `json:"description"`
	}
	if err := json.Unmarshal(gdata, &issues); err != nil {
		t.Fatalf("invalid GitLab JSON: %v", err)
	}
	if len(issues) != 2 {
		t.Fatalf("expected 2 GitLab issues, got %d", len(issues))
	}
	for i, is := range issues {
		if desc := is.Description; strings.TrimSpace(desc) == "" {
			t.Fatalf("GitLab description must not be empty for gate issue %d", i)
		}
	}
}

// A gate-integrity finding carried with a non-empty severity (no severity
// fallback path) must still get the textless-message fallback in SARIF.
func TestSARIFGateFallbackIndependentOfSeverity(t *testing.T) {
	r := NewReport("diff", nil, nil, []Finding{
		{Tool: "gate-integrity", Rule: "GATE-FILE", Severity: "advisory", File: "AGENTS.md", Message: " "},
	})
	data, err := RenderSARIF(r)
	if err != nil {
		t.Fatal(err)
	}
	var log struct {
		Runs []struct {
			Results []struct {
				Message struct {
					Text string `json:"text"`
				} `json:"message"`
			} `json:"results"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(data, &log); err != nil {
		t.Fatalf("invalid SARIF JSON: %v", err)
	}
	if msg := log.Runs[0].Results[0].Message.Text; strings.TrimSpace(msg) == "" {
		t.Fatal("textless gate finding with non-empty severity must still get a fallback message")
	}
}

// check/verify/test render SARIF even when a tool step failed, so the failure
// notes must appear as invocations[].executionSuccessful=false.
func TestSARIFInvocationsOnToolErrorNotes(t *testing.T) {
	render := func(t *testing.T, r *Report) map[string]any {
		t.Helper()
		data, err := RenderSARIF(r)
		if err != nil {
			t.Fatal(err)
		}
		var log map[string]any
		if err := json.Unmarshal(data, &log); err != nil {
			t.Fatalf("invalid SARIF JSON: %v", err)
		}
		return log
	}
	run := func(t *testing.T, r *Report) map[string]any {
		t.Helper()
		return render(t, r)["runs"].([]any)[0].(map[string]any)
	}

	failed := NewReport("check", nil, nil, nil)
	failed.Notes = []string{"error: go-test: package broken: exit 2"}
	failedRun := run(t, failed)
	inv, ok := failedRun["invocations"].([]any)
	if !ok || len(inv) != 1 {
		t.Fatalf("failed run must carry one invocation, got %v", failedRun["invocations"])
	}
	inv0 := inv[0].(map[string]any)
	if inv0["executionSuccessful"] != false {
		t.Fatalf("executionSuccessful must be false, got %v", inv0["executionSuccessful"])
	}
	notifs := inv0["toolExecutionNotifications"].([]any)
	if len(notifs) != 1 {
		t.Fatalf("expected 1 notification, got %v", notifs)
	}
	n := notifs[0].(map[string]any)
	if n["level"] != "error" ||
		n["message"].(map[string]any)["text"] != "error: go-test: package broken: exit 2" {
		t.Fatalf("notification must carry the error note, got %v", n)
	}

	// Informational design-metrics notes must not mark the run failed.
	info := NewReport("check", nil, nil, nil)
	info.Notes = []string{"design metrics skipped: telemetry unavailable"}
	if _, ok := run(t, info)["invocations"]; ok {
		t.Fatal("informational notes must not produce invocations")
	}

	// A clean run omits invocations entirely.
	if _, ok := run(t, NewReport("check", nil, nil, nil))["invocations"]; ok {
		t.Fatal("clean run must not carry invocations")
	}
}

// The summary must surface failed-tool notes instead of looking like a clean
// pass with zero findings.
func TestSummarySurfacesErrorNotes(t *testing.T) {
	r := NewReport("check", nil, nil, nil)
	r.Notes = []string{"error: go-test: package broken: exit 2", "design metrics skipped: telemetry unavailable"}
	out := RenderSummary(r)
	if !strings.Contains(out, "**Run errors:**") || !strings.Contains(out, "error: go-test: package broken: exit 2") {
		t.Fatalf("error note missing from summary:\n%s", out)
	}
	if strings.Contains(out, "design metrics skipped") {
		t.Fatalf("informational note must not surface as a run error:\n%s", out)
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

func TestGatePathsRepoRelativeUnderDir(t *testing.T) {
	// Gate findings come from gate.Collect with Repo = gitRoot, so their File
	// is already git-root-relative; --dir must not prefix them.
	r := NewReport("check", []string{"svc"}, nil, []Finding{
		{Tool: "golangci-lint", Rule: "errcheck", Severity: "blocking", File: "x.go",
			Line: 2, Message: "m"},
	})
	r.Context = &ReportContext{GitRoot: "/repo", Dir: "/repo/svc"}
	r.GateChecked = true
	r.GateFindings = []GateFinding{
		{Tag: "config-drift", File: ".golangci.yml", Line: 1, High: true, Text: "config changed"},
		{Tag: "agents-edit", File: "svc/AGENTS.md"},
	}

	data, err := RenderGitLabCodeQuality(r)
	if err != nil {
		t.Fatal(err)
	}
	var issues []struct {
		CheckName string `json:"check_name"`
		Location  struct {
			Path string `json:"path"`
		} `json:"location"`
	}
	if err := json.Unmarshal(data, &issues); err != nil {
		t.Fatal(err)
	}
	paths := map[string]string{}
	for _, is := range issues {
		paths[is.CheckName] = is.Location.Path
	}
	if paths["gate-integrity/config-drift"] != ".golangci.yml" {
		t.Errorf("root gate file path = %q, want .golangci.yml", paths["gate-integrity/config-drift"])
	}
	if paths["gate-integrity/agents-edit"] != "svc/AGENTS.md" {
		t.Errorf("gate file path = %q, want svc/AGENTS.md (no double prefix)", paths["gate-integrity/agents-edit"])
	}
	if paths["golangci-lint/errcheck"] != "svc/x.go" {
		t.Errorf("regular finding must stay --dir prefixed, got %q", paths["golangci-lint/errcheck"])
	}

	sdata, err := RenderSARIF(r)
	if err != nil {
		t.Fatal(err)
	}
	var log struct {
		Runs []struct {
			Results []struct {
				RuleID    string `json:"ruleId"`
				Locations []struct {
					PhysicalLocation struct {
						ArtifactLocation struct {
							URI string `json:"uri"`
						} `json:"artifactLocation"`
					} `json:"physicalLocation"`
				} `json:"locations"`
			} `json:"results"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(sdata, &log); err != nil {
		t.Fatal(err)
	}
	uris := map[string]string{}
	for _, res := range log.Runs[0].Results {
		if len(res.Locations) > 0 {
			uris[res.RuleID] = res.Locations[0].PhysicalLocation.ArtifactLocation.URI
		}
	}
	if uris["gate-integrity/config-drift"] != ".golangci.yml" {
		t.Errorf("SARIF gate uri = %q, want .golangci.yml", uris["gate-integrity/config-drift"])
	}
	if uris["gate-integrity/agents-edit"] != "svc/AGENTS.md" {
		t.Errorf("SARIF gate uri = %q, want svc/AGENTS.md", uris["gate-integrity/agents-edit"])
	}
}

func TestFingerprintOrderIndependence(t *testing.T) {
	// 3 duplicates of one group (unsorted lines) plus two other findings;
	// every input permutation must yield the same per-identity fingerprints.
	mk := func() []Finding {
		return []Finding{
			{Tool: "t", Rule: "r1", File: "a.go", Line: 30, Message: "dup"},
			{Tool: "t", Rule: "r1", File: "a.go", Line: 10, Message: "dup"},
			{Tool: "t", Rule: "r1", File: "a.go", Line: 20, Message: "dup"},
			{Tool: "t", Rule: "r2", File: "b.go", Line: 5, Message: "other"},
			{Tool: "u", Rule: "r1", File: "a.go", Line: 1, Message: "dup"},
		}
	}
	identity := func(f FingerprintedFinding) string {
		return f.Tool + "\x00" + f.Rule + "\x00" + f.File + "\x00" + f.Message + "\x00" +
			strconv.Itoa(f.Line) + "\x00" + strconv.Itoa(f.Column)
	}
	base := map[string]string{}
	for _, fp := range AssignFingerprints(mk()) {
		base[identity(fp)] = fp.Fingerprint
	}
	if len(base) != 5 {
		t.Fatalf("expected 5 distinct identities, got %d", len(base))
	}
	if base["t\x00r1\x00a.go\x00dup\x0010\x000"] == base["t\x00r1\x00a.go\x00dup\x0020\x000"] {
		t.Fatal("duplicate group members must have distinct fingerprints")
	}
	perms := [][]int{
		{0, 1, 2, 3, 4},
		{4, 3, 2, 1, 0},
		{2, 4, 0, 1, 3},
		{1, 3, 0, 4, 2},
	}
	all := mk()
	for pi, perm := range perms {
		shifted := make([]Finding, len(perm))
		for i, id := range perm {
			shifted[i] = all[id]
		}
		got := map[string]string{}
		for _, fp := range AssignFingerprints(shifted) {
			got[identity(fp)] = fp.Fingerprint
		}
		if len(got) != len(base) {
			t.Fatalf("perm %d: identity count mismatch", pi)
		}
		for id, fp := range base {
			if got[id] != fp {
				t.Fatalf("perm %d: fingerprint for %q changed with input order (%q != %q)", pi, id, got[id], fp)
			}
		}
		// Sorted output order must follow (tool, rule, path, msg, line, col).
		assigned := AssignFingerprints(shifted)
		for i := 1; i < len(assigned); i++ {
			a, b := assigned[i-1], assigned[i]
			if a.Tool > b.Tool ||
				(a.Tool == b.Tool && a.Rule > b.Rule) ||
				(a.Tool == b.Tool && a.Rule == b.Rule && a.File > b.File) ||
				(a.Tool == b.Tool && a.Rule == b.Rule && a.File == b.File && a.Message > b.Message) ||
				(a.Tool == b.Tool && a.Rule == b.Rule && a.File == b.File && a.Message == b.Message && a.Line > b.Line) {
				t.Fatalf("perm %d: output not sorted at %d: %+v %+v", pi, i, a, b)
			}
		}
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
