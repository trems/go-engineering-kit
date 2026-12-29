package report

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
)

// mustUnmarshal decodes raw JSON into a generic map without ever touching the
// producer Go structs: the wire shape is the contract under test.
func mustUnmarshal(t *testing.T, data string) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal([]byte(data), &doc); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, data)
	}
	return doc
}

func assertKeysAbsent(t *testing.T, doc map[string]any, keys ...string) {
	t.Helper()
	for _, key := range keys {
		if _, ok := doc[key]; ok {
			t.Errorf("key %q must be omitted, got %#v", key, doc[key])
		}
	}
}

func assertNonEmptyArray(t *testing.T, doc map[string]any, key string) []any {
	t.Helper()
	arr, ok := doc[key].([]any)
	if !ok {
		t.Errorf("key %q must be a JSON array (non-null), got %#v", key, doc[key])
		return nil
	}
	return arr
}

func TestPublicContractReportJSONMinimal(t *testing.T) {
	data, err := RenderJSON(NewReport("audit", nil, nil, nil))
	if err != nil {
		t.Fatalf("RenderJSON: %v", err)
	}
	doc := mustUnmarshal(t, data)

	if doc["tool"] != "gek" {
		t.Errorf("tool = %#v, want \"gek\"", doc["tool"])
	}
	if doc["command"] != "audit" {
		t.Errorf("command = %#v, want \"audit\"", doc["command"])
	}
	for _, key := range []string{"tool", "command", "modules", "tags", "summary", "findings", "gate_findings", "module_plan"} {
		if _, ok := doc[key]; !ok {
			t.Errorf("required key %q missing from minimal report", key)
		}
	}
	assertKeysAbsent(t, doc, "schema_version", "gate_checked", "baseline", "context",
		"versions", "complete", "config_digests", "policy_digest", "tool_stats",
		"notes", "design_metrics", "design_metrics_delta")

	for _, key := range []string{"modules", "tags", "findings", "gate_findings"} {
		if arr := assertNonEmptyArray(t, doc, key); len(arr) != 0 {
			t.Errorf("%s must be empty in the minimal report, got %d items", key, len(arr))
		}
	}

	plan, ok := doc["module_plan"].(map[string]any)
	if !ok {
		t.Fatalf("module_plan must be an object, got %#v", doc["module_plan"])
	}
	for _, key := range []string{"discovered", "selected", "checked", "skipped"} {
		if arr, ok := plan[key].([]any); !ok || len(arr) != 0 {
			t.Errorf("module_plan.%s must be a non-null empty array, got %#v", key, plan[key])
		}
	}

	summary, ok := doc["summary"].(map[string]any)
	if !ok {
		t.Fatalf("summary must be an object, got %#v", doc["summary"])
	}
	byCategory, ok := summary["by_category"].(map[string]any)
	if !ok {
		t.Fatalf("summary.by_category must be an object, got %#v", summary["by_category"])
	}
	for _, key := range []string{"prod", "test", "mock", "generated"} {
		if _, ok := byCategory[key]; !ok {
			t.Errorf("summary.by_category missing key %q: %#v", key, byCategory)
		}
	}
}

func TestPublicContractReportJSONPopulated(t *testing.T) {
	rep := NewReport("diff", []string{"m1"}, []string{"integration"}, []Finding{
		{Tool: "golangci-lint", Rule: "errcheck", Severity: "blocking", Module: ".", Package: ".", File: "a.go", Line: 1, Category: "prod", Message: "one"},
		{Tool: "golangci-lint", Rule: "staticcheck", Severity: "advisory", Module: ".", Package: ".", File: "b.go", Line: 2, Category: "prod", Message: "two"},
		{Tool: "archcheck", Rule: "ARCH002", Severity: "audit", Module: ".", Package: ".", File: "c.go", Line: 3, Category: "prod", Message: "three"},
		{Tool: "golangci-lint", Rule: "govet", Severity: "blocking", ToolSeverity: "Error", Module: ".", Package: ".", File: "d.go", Line: 4, Category: "prod", Message: "four"},
	})
	data, err := json.Marshal(rep)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	doc := mustUnmarshal(t, string(data))
	findings := assertNonEmptyArray(t, doc, "findings")
	if len(findings) != 4 {
		t.Fatalf("findings = %d items, want 4", len(findings))
	}
	for i, raw := range findings {
		f, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("finding %d is not an object: %#v", i, raw)
		}
		switch f["severity"] {
		case "blocking", "advisory", "audit":
		default:
			t.Errorf("finding %d severity %#v outside the blocking/advisory/audit enum", i, f["severity"])
		}
		if msg, _ := f["message"].(string); msg == "four" {
			if _, ok := f["tool_severity"]; !ok {
				t.Error("tool_severity must be present when set")
			}
		} else if _, ok := f["tool_severity"]; ok {
			t.Errorf("finding %q must omit empty tool_severity", msg)
		}
	}
	raw, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"basrule", "taggedseverity", "sourceline"} {
		if strings.Contains(strings.ToLower(string(raw)), forbidden) {
			t.Errorf("unexported internal field %q leaked into JSON", forbidden)
		}
	}
}

func TestPublicContractComparisonJSONShapes(t *testing.T) {
	finding := compareTestFinding("golangci-lint", "errcheck", "a.go", "unchecked", 1)

	t.Run("comparable", func(t *testing.T) {
		b := comparableReportWith(finding)
		c := comparableReportWith(finding)
		b.Report.Tags = []string{"integration"}
		c.Report.Tags = []string{"integration"}
		cmp := CompareReports(b, c, nil)
		data, err := RenderComparisonJSON(cmp)
		if err != nil {
			t.Fatalf("RenderComparisonJSON: %v", err)
		}
		doc := mustUnmarshal(t, string(data))
		if doc["comparable"] != true {
			t.Errorf("comparable = %#v, want true", doc["comparable"])
		}
		assertKeysAbsent(t, doc, "reasons", "renames")
		for _, key := range []string{"new", "fixed", "existing"} {
			arr, ok := doc[key].([]any)
			if !ok {
				t.Errorf("%s must be a non-null array, got %#v", key, doc[key])
				continue
			}
			switch key {
			case "existing":
				if len(arr) != 1 {
					t.Errorf("existing = %d, want 1", len(arr))
				}
			default:
				if len(arr) != 0 {
					t.Errorf("%s = %d items, want 0 (no fabricated deltas)", key, len(arr))
				}
			}
		}
		for _, side := range []string{"baseline", "current"} {
			ref, ok := doc[side].(map[string]any)
			if !ok {
				t.Fatalf("%s must be an object, got %#v", side, doc[side])
			}
			for _, key := range []string{"modules", "tags", "tools"} {
				if _, ok := ref[key].([]any); !ok {
					t.Errorf("%s.%s must be a non-null array when non-empty, got %#v", side, key, ref[key])
				}
			}
		}
	})

	t.Run("empty refs are omitted per omitempty contract", func(t *testing.T) {
		b := comparableReportWith(finding)
		c := comparableReportWith(finding)
		// Tags and tool stats empty: tags/tools must be omitted from both refs
		// (ReportRef uses omitempty), modules stay present.
		b.Report.Tags = []string{}
		c.Report.Tags = []string{}
		b.Report.ToolStats = map[string]ToolStat{}
		c.Report.ToolStats = map[string]ToolStat{}
		// Removing tool_stats removes comparability evidence; expect
		// comparable: false and refs without tags/tools keys.
		cmp := CompareReports(b, c, nil)
		data, err := RenderComparisonJSON(cmp)
		if err != nil {
			t.Fatalf("RenderComparisonJSON: %v", err)
		}
		doc := mustUnmarshal(t, string(data))
		for _, side := range []string{"baseline", "current"} {
			ref, ok := doc[side].(map[string]any)
			if !ok {
				t.Fatalf("%s must be an object, got %#v", side, doc[side])
			}
			assertKeysAbsent(t, ref, "tags", "tools")
			if _, ok := ref["modules"].([]any); !ok {
				t.Errorf("%s.modules must stay present, got %#v", side, ref["modules"])
			}
		}
	})

	t.Run("unavailable fails closed with zero fabricated deltas", func(t *testing.T) {
		legacy := &ComparableReport{Report: NewReport("audit", []string{"."}, nil, []Finding{})}
		cmp := CompareReports(legacy, comparableReportWith(finding), nil)
		data, err := RenderComparisonJSON(cmp)
		if err != nil {
			t.Fatalf("RenderComparisonJSON: %v", err)
		}
		doc := mustUnmarshal(t, string(data))
		if doc["comparable"] != false {
			t.Errorf("comparable = %#v, want false", doc["comparable"])
		}
		reasons := assertNonEmptyArray(t, doc, "reasons")
		if len(reasons) == 0 {
			t.Error("unavailable comparison must list concrete reasons")
		}
		for _, key := range []string{"new", "fixed", "existing"} {
			if arr, ok := doc[key].([]any); !ok || len(arr) != 0 {
				t.Errorf("%s must stay empty when comparable is false, got %#v", key, doc[key])
			}
		}
	})
}

func TestPublicContractCompareLegacyReportFailsClosed(t *testing.T) {
	legacyRaw := `{
	  "tool": "gek", "command": "audit", "modules": ["."], "tags": [],
	  "summary": {"total": 0, "blocking": 0, "advisory": 0, "audit": 0,
	    "by_tool": {}, "by_rule": {}, "by_category": {"prod": 0, "test": 0, "mock": 0, "generated": 0}},
	  "findings": [], "gate_findings": [],
	  "module_plan": {"discovered": ["."], "selected": ["."], "checked": ["."], "skipped": []}
	}`
	path := writeTempReport(t, legacyRaw)
	legacy, err := LoadComparableReport(path)
	if err != nil {
		t.Fatalf("LoadComparableReport: %v", err)
	}
	cmp := CompareReports(legacy, comparableReportWith(), nil)
	if cmp.Comparable {
		t.Fatal("legacy report without evidence must not be comparable")
	}
	for _, want := range []string{"complete evidence missing", "versions missing", "config_digests missing", "policy_digest missing"} {
		if !hasReason(cmp.Reasons, want) {
			t.Errorf("reasons missing %q: %v", want, cmp.Reasons)
		}
	}
	if len(cmp.New)+len(cmp.Fixed)+len(cmp.Existing) != 0 {
		t.Errorf("zero deltas must be fabricated: new=%d fixed=%d existing=%d",
			len(cmp.New), len(cmp.Fixed), len(cmp.Existing))
	}
}

// contractCrossCheckReport builds a comparable-evidence report whose findings,
// summary counters, and tool stats can disagree, for findingsReasons tests.
func contractCrossCheckReport(findings []Finding, blocking, advisory, audit int,
	byTool map[string]int, toolStats map[string]ToolStat) *ComparableReport {
	rep := baseComparableReport()
	rep.Report.Findings = findings
	rep.Report.Summary = Summary{
		Total:      len(findings),
		Blocking:   blocking,
		Advisory:   advisory,
		Audit:      audit,
		ByTool:     byTool,
		ByRule:     map[string]int{},
		ByCategory: map[string]int{"prod": 0, "test": 0, "mock": 0, "generated": 0},
	}
	rep.Report.ToolStats = toolStats
	return rep
}

func TestPublicContractCompareFindingsCrossChecks(t *testing.T) {
	oneBlocking := compareTestFinding("golangci-lint", "errcheck", "a.go", "unchecked", 1)
	oneArchcheck := func() Finding {
		f := compareTestFinding("archcheck", "ARCH002", "a.go", "crossconv", 1)
		f.Severity = "advisory"
		return f
	}
	unknownSeverity := func() Finding {
		f := compareTestFinding("golangci-lint", "oops", "a.go", "odd", 1)
		f.Severity = "fatal"
		return f
	}

	cases := []struct {
		name       string
		findings   []Finding
		blocking   int
		advisory   int
		audit      int
		byTool     map[string]int
		toolStats  map[string]ToolStat
		wantReason string
	}{
		{
			// Sum adds up (1 == 1) but the severity breakdown lies.
			name:     "severity breakdown contradicts actual findings",
			findings: []Finding{oneBlocking},
			blocking: 0, advisory: 1, audit: 0,
			toolStats:  map[string]ToolStat{"golangci-lint": {Ran: true, Findings: 1}},
			wantReason: "summary.advisory=1 does not match 0 findings with that severity",
		},
		{
			name:     "unknown finding severity",
			findings: []Finding{unknownSeverity()},
			blocking: 0, advisory: 0, audit: 0,
			toolStats:  map[string]ToolStat{"golangci-lint": {Ran: true, Findings: 1}},
			wantReason: "unknown severity",
		},

		{
			name:     "summary.by_tool contradicts actual findings",
			findings: []Finding{oneBlocking},
			blocking: 1, advisory: 0, audit: 0,
			byTool:     map[string]int{"archcheck": 1},
			toolStats:  map[string]ToolStat{"golangci-lint": {Ran: true, Findings: 1}},
			wantReason: `summary.by_tool["archcheck"]=1 does not match 0 findings`,
		},
		{
			// by_tool is truthful, tool_stats lies: total still matches (1==1).
			name:     "tool_stats findings contradict actual findings per tool",
			findings: []Finding{oneBlocking},
			blocking: 1, advisory: 0, audit: 0,
			byTool:     map[string]int{"golangci-lint": 1},
			toolStats:  map[string]ToolStat{"golangci-lint": {Ran: true, Findings: 0}},
			wantReason: `tool_stats["golangci-lint"].findings=0 does not match 1 findings`,
		},
		{
			name:     "finding from a tool not marked ran",
			findings: []Finding{oneArchcheck()},
			blocking: 0, advisory: 1, audit: 0,
			byTool:     map[string]int{"archcheck": 1},
			toolStats:  map[string]ToolStat{"golangci-lint": {Ran: true, Findings: 1}},
			wantReason: `tool_stats does not mark tool "archcheck"`,
		},
		{
			name:     "tool claims findings without ran",
			findings: []Finding{oneBlocking},
			blocking: 1, advisory: 0, audit: 0,
			byTool:     map[string]int{"golangci-lint": 1},
			toolStats:  map[string]ToolStat{"golangci-lint": {Ran: false, Findings: 1}},
			wantReason: "claims 1 findings but is not marked ran",
		},
		{
			name:     "finding with an empty tool field",
			findings: []Finding{{Tool: "", Rule: "x", Severity: "blocking", Module: ".", Package: ".", File: "a.go", Line: 1, Category: "prod", Message: "no tool"}},
			blocking: 1, advisory: 0, audit: 0,
			byTool:     map[string]int{"golangci-lint": 1},
			toolStats:  map[string]ToolStat{"golangci-lint": {Ran: true, Findings: 1}},
			wantReason: "empty tool field",
		},
		{
			name:     "explicit empty by_tool with findings",
			findings: []Finding{oneBlocking},
			blocking: 1, advisory: 0, audit: 0,
			byTool:     map[string]int{},
			toolStats:  map[string]ToolStat{"golangci-lint": {Ran: true, Findings: 1}},
			wantReason: `by_tool missing tool "golangci-lint"`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := contractCrossCheckReport([]Finding{}, 0, 0, 0, map[string]int{}, nil)
			c := contractCrossCheckReport(tc.findings, tc.blocking, tc.advisory, tc.audit, tc.byTool, tc.toolStats)
			cmp := CompareReports(b, c, nil)
			if cmp.Comparable {
				t.Fatalf("tampered report must not be comparable")
			}
			if !hasReason(cmp.Reasons, tc.wantReason) {
				t.Errorf("reasons missing %q; got %v", tc.wantReason, cmp.Reasons)
			}
			for _, key := range [][]Finding{cmp.New, cmp.Fixed, cmp.Existing} {
				if len(key) != 0 {
					t.Errorf("non-comparable comparison must have zero deltas, got new=%d fixed=%d existing=%d",
						len(cmp.New), len(cmp.Fixed), len(cmp.Existing))
					break
				}
			}
		})
	}
}

func TestPublicContractCompareOrderIndependent(t *testing.T) {
	f1 := compareTestFinding("golangci-lint", "errcheck", "a.go", "one", 1)
	f2 := compareTestFinding("golangci-lint", "staticcheck", "b.go", "two", 2)
	forward := CompareReports(comparableReportWith(f1, f2), comparableReportWith(f2, f1), nil)
	if !forward.Comparable {
		t.Fatalf("permuted comparable reports: %v", forward.Reasons)
	}
	if len(forward.Existing) != 2 || len(forward.New)+len(forward.Fixed) != 0 {
		t.Errorf("order-independent counts: new=%d fixed=%d existing=%d, want 0/0/2",
			len(forward.New), len(forward.Fixed), len(forward.Existing))
	}
}

// fingerprintOf extracts the gitlab fingerprint of one description from raw
// rendered JSON.
func fingerprintOf(t *testing.T, data []byte, desc string) string {
	t.Helper()
	var issues []map[string]any
	if err := json.Unmarshal(data, &issues); err != nil {
		t.Fatal(err)
	}
	for _, issue := range issues {
		if issue["description"] == desc {
			fp, _ := issue["fingerprint"].(string)
			return fp
		}
	}
	t.Fatalf("description %q not found in rendered gitlab JSON", desc)
	return ""
}

func TestPublicContractGitLabAndSARIFShapes(t *testing.T) {
	rep := &Report{
		Tool:         "gek",
		Command:      "audit",
		Modules:      []string{"."},
		Tags:         []string{},
		GateFindings: []GateFinding{},
		Findings: []Finding{
			{Tool: "golangci-lint", Rule: "errcheck", Severity: "blocking", Module: ".", Package: ".", File: "dir/a b.go", Line: 3, Category: "prod", Message: "blocking one"},
			{Tool: "golangci-lint", Rule: "staticcheck", Severity: "advisory", Module: ".", Package: ".", File: "b.go", Line: 1, Category: "prod", Message: "advisory one"},
			{Tool: "archcheck", Rule: "ARCH002", Severity: "audit", Module: ".", Package: ".", File: "c.go", Line: 2, Category: "prod", Message: "audit one"},
			{Tool: "golangci-lint", Rule: "govet", Severity: "blocking", Module: ".", Package: ".", File: "", Category: "prod", Message: "locationless"},
		},
	}

	t.Run("gitlab code quality", func(t *testing.T) {
		data, err := RenderGitLabCodeQuality(rep)
		if err != nil {
			t.Fatalf("RenderGitLabCodeQuality: %v", err)
		}
		var issues []map[string]any
		if err := json.Unmarshal(data, &issues); err != nil {
			t.Fatalf("gitlab output is not a JSON array: %v\n%s", err, data)
		}
		if len(issues) != 3 {
			t.Errorf("gitlab issues = %d, want 3 (locationless finding omitted)", len(issues))
		}
		wantSeverity := map[string]string{"[errcheck] blocking one": "critical", "[staticcheck] advisory one": "minor", "[ARCH002] audit one": "info"}
		wantPath := map[string]string{"[errcheck] blocking one": "dir/a b.go", "[staticcheck] advisory one": "b.go", "[ARCH002] audit one": "c.go"}
		wantCheckName := map[string]string{"[errcheck] blocking one": "golangci-lint/errcheck", "[staticcheck] advisory one": "golangci-lint/staticcheck", "[ARCH002] audit one": "archcheck/ARCH002"}
		fpRe := regexp.MustCompile(`^[0-9a-f]{64}$`)
		seenFP := map[string]bool{}
		for _, issue := range issues {
			desc, _ := issue["description"].(string)
			want, ok := wantSeverity[desc]
			if !ok {
				t.Errorf("unexpected issue description %q", desc)
				continue
			}
			if issue["severity"] != want {
				t.Errorf("severity for %q = %#v, want %q", desc, issue["severity"], want)
			}
			if issue["check_name"] != wantCheckName[desc] {
				t.Errorf("check_name for %q = %#v, want %q", desc, issue["check_name"], wantCheckName[desc])
			}
			fp, _ := issue["fingerprint"].(string)
			if !fpRe.MatchString(fp) {
				t.Errorf("fingerprint for %q = %q, want 64 lowercase hex chars", desc, fp)
			}
			if seenFP[fp] {
				t.Errorf("duplicate fingerprint for %q", desc)
			}
			seenFP[fp] = true
			loc, ok := issue["location"].(map[string]any)
			if !ok {
				t.Errorf("issue %q missing location", desc)
				continue
			}
			if path, _ := loc["path"].(string); path != wantPath[desc] {
				t.Errorf("location.path for %q = %#v, want %q", desc, loc["path"], wantPath[desc])
			}
			lines, _ := loc["lines"].(map[string]any)
			if begin, _ := lines["begin"].(float64); begin < 1 {
				t.Errorf("location.lines.begin for %q = %#v, want >= 1", desc, lines["begin"])
			}
		}
		// Deterministic: rendering the same report twice is byte-identical.
		data2, err := RenderGitLabCodeQuality(rep)
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != string(data2) {
			t.Error("gitlab render is not deterministic")
		}
		// Fingerprints are line-independent: shifting the line changes nothing.
		shifted := *rep
		shifted.Findings = append([]Finding{}, rep.Findings...)
		shifted.Findings[0].Line = 999
		shiftData, err := RenderGitLabCodeQuality(&shifted)
		if err != nil {
			t.Fatal(err)
		}
		var shiftedIssues []map[string]any
		if err := json.Unmarshal(shiftData, &shiftedIssues); err != nil {
			t.Fatal(err)
		}
		for _, issue := range shiftedIssues {
			desc, _ := issue["description"].(string)
			if desc != "[errcheck] blocking one" {
				continue
			}
			origFP := fingerprintOf(t, data, "[errcheck] blocking one")
			if issue["fingerprint"] != origFP {
				t.Errorf("gitlab fingerprint changed on line shift: %v vs %v", issue["fingerprint"], origFP)
			}
		}
	})

	t.Run("sarif 2.1.0", func(t *testing.T) {
		data, err := RenderSARIF(rep)
		if err != nil {
			t.Fatalf("RenderSARIF: %v", err)
		}
		doc := mustUnmarshal(t, string(data))
		if doc["version"] != "2.1.0" {
			t.Errorf("version = %#v, want 2.1.0", doc["version"])
		}
		if schema, _ := doc["$schema"].(string); !strings.Contains(schema, "sarif-2.1.0") {
			t.Errorf("$schema = %#v", doc["$schema"])
		}
		runs := assertNonEmptyArray(t, doc, "runs")
		run, ok := runs[0].(map[string]any)
		if !ok {
			t.Fatalf("runs[0] is not an object")
		}
		results := assertNonEmptyArray(t, run, "results")
		if len(results) != 4 {
			t.Errorf("results = %d, want 4 (locationless result keeps no locations)", len(results))
		}
		wantLevel := map[string]string{"blocking one": "error", "advisory one": "warning", "audit one": "note", "locationless": "error"}
		for _, raw := range results {
			res, ok := raw.(map[string]any)
			if !ok {
				t.Fatalf("result is not an object: %#v", raw)
			}
			text, _ := res["message"].(map[string]any)
			msg, _ := text["text"].(string)
			want, ok := wantLevel[msg]
			if !ok {
				t.Errorf("unexpected result message %q", msg)
				continue
			}
			if res["level"] != want {
				t.Errorf("level for %q = %#v, want %q", msg, res["level"], want)
			}
			fps, ok := res["partialFingerprints"].(map[string]any)
			if !ok {
				t.Fatalf("result %q missing partialFingerprints", msg)
			}
			if fp, _ := fps["gek/v1"].(string); fp == "" {
				t.Errorf("result %q missing partialFingerprints[\"gek/v1\"]", msg)
			}
			locs, hasLoc := res["locations"].([]any)
			if msg == "locationless" {
				if hasLoc && len(locs) > 0 {
					t.Error("locationless finding must omit locations")
				}
				continue
			}
			if !hasLoc || len(locs) == 0 {
				t.Errorf("located finding %q must carry locations", msg)
				continue
			}
			if msg == "blocking one" {
				loc, _ := locs[0].(map[string]any)
				phys, _ := loc["physicalLocation"].(map[string]any)
				art, _ := phys["artifactLocation"].(map[string]any)
				uri, _ := art["uri"].(string)
				if uri != "dir/a%20b.go" {
					t.Errorf("artifactLocation.uri = %q, want escaped dir/a%%20b.go", uri)
				}
			}
		}
		// Fingerprints are line-independent and stable across input order.
		fpsOf := func(findings []Finding) map[string]string {
			r := *rep
			r.Findings = findings
			data, err := RenderSARIF(&r)
			if err != nil {
				t.Fatal(err)
			}
			doc := mustUnmarshal(t, string(data))
			out := map[string]string{}
			for _, raw := range doc["runs"].([]any)[0].(map[string]any)["results"].([]any) {
				res := raw.(map[string]any)
				msg := res["message"].(map[string]any)["text"].(string)
				out[msg] = res["partialFingerprints"].(map[string]any)["gek/v1"].(string)
			}
			return out
		}
		shifted := append([]Finding{}, rep.Findings...)
		shifted[0].Line = 999
		before := fpsOf(rep.Findings)
		after := fpsOf(shifted)
		for msg, fp := range before {
			if after[msg] != fp {
				t.Errorf("SARIF fingerprint for %q changed on line shift: %q vs %q", msg, after[msg], fp)
			}
		}
		permuted := []Finding{rep.Findings[3], rep.Findings[1], rep.Findings[0], rep.Findings[2]}
		for msg, fp := range before {
			if got := fpsOf(permuted)[msg]; got != fp {
				t.Errorf("SARIF fingerprint for %q changed on input permutation: %q vs %q", msg, got, fp)
			}
		}
		// Duplicate findings are disambiguated with distinct fingerprints.
		dataDup, err := RenderSARIF(&Report{Tool: "gek", Command: "audit", GateFindings: []GateFinding{}, Findings: []Finding{rep.Findings[0], rep.Findings[0]}})
		if err != nil {
			t.Fatal(err)
		}
		dupDoc := mustUnmarshal(t, string(dataDup))
		dupResults := dupDoc["runs"].([]any)[0].(map[string]any)["results"].([]any)
		fp0 := dupResults[0].(map[string]any)["partialFingerprints"].(map[string]any)["gek/v1"]
		fp1 := dupResults[1].(map[string]any)["partialFingerprints"].(map[string]any)["gek/v1"]
		if fp0 == fp1 {
			t.Errorf("duplicate findings must get distinct fingerprints, got %v twice", fp0)
		}
	})
}
