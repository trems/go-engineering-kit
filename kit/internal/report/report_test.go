package report

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseGolangciJSONStrictValid(t *testing.T) {
	cases := []struct {
		name     string
		data     string
		exitCode int
		want     int
	}{
		{"empty array", `{"Issues":[]}`, 0, 0},
		{"null issues", `{"Issues":null,"Report":{}}`, 0, 0},
		{"valid issues", `{"Issues":[
			{"FromLinter":"errcheck","Text":"unchecked","Pos":{"Filename":"a.go","Line":12,"Column":5}},
			{"FromLinter":"govet","Text":"bad","Pos":{"Filename":"b.go","Line":3,"Column":1}}
		],"Report":{}}`, 1, 2},
		{"two rules same line", `{"Issues":[
			{"FromLinter":"errcheck","Text":"unchecked","Pos":{"Filename":"a.go","Line":7,"Column":2}},
			{"FromLinter":"gofmt","Text":"not formatted","Pos":{"Filename":"a.go","Line":7,"Column":1}}
		]}`, 1, 2},
		{"columnless", `{"Issues":[{"FromLinter":"revive","Text":"comment","Pos":{"Filename":"b.go","Line":10,"Column":0}}]}`, 1, 1},
		{"severity field preserved in raw", `{"Issues":[{"FromLinter":"errcheck","Severity":"warning","Text":"unchecked","Pos":{"Filename":"a.go","Line":1,"Column":1}}]}`, 1, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseGolangciJSONStrict([]byte(tc.data), tc.exitCode)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(got) != tc.want {
				t.Fatalf("got %d findings want %d: %+v", len(got), tc.want, got)
			}
		})
	}
	got, err := ParseGolangciJSONStrict([]byte(`{"Issues":[{"FromLinter":"errcheck","Text":"unchecked","Pos":{"Filename":"a.go","Line":12,"Column":5}}]}`), 1)
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Rule != "errcheck" || got[0].Line != 12 || got[0].Column != 5 || got[0].Tool != "golangci-lint" {
		t.Fatalf("unexpected: %+v", got[0])
	}
	if got[0].ToolSeverity != "" {
		t.Fatalf("expected empty ToolSeverity when absent, got %q", got[0].ToolSeverity)
	}
	withSev, err := ParseGolangciJSONStrict([]byte(`{"Issues":[{"FromLinter":"errcheck","Severity":"warning","Text":"unchecked","Pos":{"Filename":"a.go","Line":1,"Column":1}}]}`), 1)
	if err != nil {
		t.Fatal(err)
	}
	if withSev[0].ToolSeverity != "warning" {
		t.Fatalf("ToolSeverity = %q, want warning", withSev[0].ToolSeverity)
	}
	rep := NewReport("audit", []string{"."}, nil, withSev)
	rendered, err := RenderJSON(rep)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rendered, `"tool_severity": "warning"`) {
		t.Fatalf("expected tool_severity in JSON output:\n%s", rendered)
	}
	repEmpty := NewReport("audit", []string{"."}, nil, got)
	renderedEmpty, err := RenderJSON(repEmpty)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(renderedEmpty, `"tool_severity"`) {
		t.Fatalf("expected empty tool_severity omitted in JSON output:\n%s", renderedEmpty)
	}
}

func TestParseGolangciJSONStrictRejects(t *testing.T) {
	cases := []struct {
		name     string
		data     string
		exitCode int
	}{
		{"empty", "", 0},
		{"empty exit1", "", 1},
		{"truncated", `{"Issues":[{"FromLinter":"errcheck"`, 1},
		{"empty object", `{}`, 0},
		{"trailing garbage", `{"Issues":[]} trailing`, 0},
		{"two documents", `{"Issues":[]}{"Issues":[]}`, 0},
		{"mixed valid and invalid", `{"Issues":[
			{"FromLinter":"errcheck","Text":"ok","Pos":{"Filename":"a.go","Line":1,"Column":1}},
			{"FromLinter":"","Text":"bad","Pos":{"Filename":"a.go","Line":2,"Column":1}}
		]}`, 1},
		{"missing fromlinter", `{"Issues":[{"Text":"x","Pos":{"Filename":"a.go","Line":1,"Column":1}}]}`, 1},
		{"missing text", `{"Issues":[{"FromLinter":"errcheck","Pos":{"Filename":"a.go","Line":1,"Column":1}}]}`, 1},
		{"missing filename", `{"Issues":[{"FromLinter":"errcheck","Text":"x","Pos":{"Line":1,"Column":1}}]}`, 1},
		{"zero line", `{"Issues":[{"FromLinter":"errcheck","Text":"x","Pos":{"Filename":"a.go","Line":0,"Column":1}}]}`, 1},
		{"negative column", `{"Issues":[{"FromLinter":"errcheck","Text":"x","Pos":{"Filename":"a.go","Line":1,"Column":-1}}]}`, 1},
		{"issues string", `{"Issues":"none"}`, 0},
		{"issues object", `{"Issues":{}}`, 0},
		{"issues bool", `{"Issues":true}`, 0},
		{"issues number", `{"Issues":3}`, 0},
		{"null issue entry", `{"Issues":[null]}`, 1},
		{"exit0 with issues", `{"Issues":[{"FromLinter":"errcheck","Text":"x","Pos":{"Filename":"a.go","Line":1,"Column":1}}]}`, 0},
		{"exit1 with no issues", `{"Issues":[]}`, 1},
		{"unexpected exit code", `{"Issues":[]}`, 2},
		{"report error", `{"Issues":[],"Report":{"Error":"leveldb: timeout"}}`, 0},
		{"report error with exit1", `{"Issues":[],"Report":{"Error":"boom"}}`, 1},
		{"duplicate report key hides error", `{"Issues":[],"Report":{"Error":"load failed"},"Report":{}}`, 0},
		{"case-folded report error key", `{"Issues":[],"Report":{"Error":"load failed","error":""}}`, 0},
		{"case-folded fromlinter key", `{"Issues":[{"FromLinter":"typecheck","fromlinter":"errcheck","Text":"x","Pos":{"Filename":"a.go","Line":1,"Column":1}}]}`, 1},
		{"unicode folded pos key", `{"Issues":[{"FromLinter":"errcheck","Text":"x","Pos":{"Filename":"x.go","Line":6,"Column":1},"Po` + "\u017f" + `":{"Line":1}}]}`, 1},
		{"case-folded issues key", `{"Issues":[],"issues":[]}`, 0},
		{"duplicate issues key", `{"Issues":[{"FromLinter":"errcheck","Text":"x","Pos":{"Filename":"a.go","Line":1,"Column":1}}],"Issues":[]}`, 0},
		{"typecheck issue", `{"Issues":[{"FromLinter":"typecheck","Text":"undefined: Missing","Pos":{"Filename":"a.go","Line":1,"Column":1}}]}`, 1},
		{"typecheck exit0", `{"Issues":[{"FromLinter":"typecheck","Text":"undefined: Missing","Pos":{"Filename":"a.go","Line":1,"Column":1}}]}`, 0},
		{"top-level array", `[]`, 0},
		{"top-level null", `null`, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got, err := ParseGolangciJSONStrict([]byte(tc.data), tc.exitCode); err == nil {
				t.Fatalf("expected error, got findings: %+v", got)
			}
		})
	}
}

func TestParseArchcheckJSONStrict(t *testing.T) {
	got, err := ParseArchcheckJSONStrict([]byte(`{}`))
	if err != nil || len(got) != 0 {
		t.Fatalf("clean: got %+v err=%v", got, err)
	}
	data := `{
		"example.com/m/domain": {
			"ctorbypass": [
				{"posn":"/repo/internal/domain/x.go:5:2","message":"[ARCH001] ctorbypass: bypass"},
				{"posn":"/repo/internal/domain/y.go:9:1","message":"[ARCH001] [advisory] ctorbypass: bypass2"}
			],
			"domainboundary": [
				{"posn":"/repo/internal/domain/z.go:11:4","message":"[ARCH004] domainboundary (no-infra): imports net/http"},
				{"posn":"/repo/internal/domain/z.go:12:4","message":"[ARCH004] [audit] domainboundary (no-service): blocked"},
				{"posn":"/repo/internal/domain/w.go:7","message":"[ARCH001] columnless diag"}
			]
		}
	}`
	got, err = ParseArchcheckJSONStrict([]byte(data))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 5 {
		t.Fatalf("got %d: %+v", len(got), got)
	}
	byMsg := map[string]Finding{}
	for _, f := range got {
		byMsg[f.Message] = f
	}
	b := byMsg["ctorbypass: bypass"]
	if b.Rule != "ARCH001" || b.BaseRule != "ARCH001" || b.TaggedSeverity != "" || b.Line != 5 || b.Column != 2 || b.File != "/repo/internal/domain/x.go" {
		t.Errorf("blocking: %+v", b)
	}
	a := byMsg["ctorbypass: bypass2"]
	if a.Rule != "ARCH001" || a.TaggedSeverity != "advisory" || a.Line != 9 {
		t.Errorf("advisory: %+v", a)
	}
	db := byMsg["domainboundary (no-infra): imports net/http"]
	if db.Rule != "ARCH004:no-infra" || db.BaseRule != "ARCH004" {
		t.Errorf("boundary: %+v", db)
	}
	da := byMsg["domainboundary (no-service): blocked"]
	if da.Rule != "ARCH004:no-service" || da.TaggedSeverity != "audit" {
		t.Errorf("audit boundary: %+v", da)
	}
	cl := byMsg["columnless diag"]
	if cl.Line != 7 || cl.Column != 0 {
		t.Errorf("columnless: %+v", cl)
	}
	w, err := ParseArchcheckJSONStrict([]byte(`{"p":{"a":[{"posn":"C:\\work\\x.go:12:3","message":"[ARCH001] msg"}]}}`))
	if err != nil || len(w) != 1 || w[0].File != `C:\work\x.go` || w[0].Line != 12 || w[0].Column != 3 {
		t.Fatalf("windows path: %+v err=%v", w, err)
	}
}

func TestParseArchcheckJSONStrictRejects(t *testing.T) {
	cases := map[string]string{
		"empty":                        "",
		"malformed":                    `{"pkg":`,
		"trailing garbage":             `{} trailing`,
		"two objects":                  `{}{}`,
		"array top-level":              `[]`,
		"error object":                 `{"example.com/a":{"crossconv":{"error":"analysis skipped due to errors in package"}}}`,
		"empty error object":           `{"example.com/a":{"crossconv":{"error":""}}}`,
		"empty arch message":           `{"pkg":{"analyzer":[{"posn":"old.go:1:1","message":"[ARCH001]"}]}}`,
		"empty arch message after tag": `{"pkg":{"analyzer":[{"posn":"old.go:1:1","message":"[ARCH001] [advisory]"}]}}`,
		"unexpected object":            `{"example.com/a":{"crossconv":{"other":true}}}`,
		"null analyzer":                `{"example.com/a":{"crossconv":null}}`,
		"string analyzer":              `{"example.com/a":{"crossconv":"x"}}`,
		"package not object":           `{"example.com/a":[]}`,
		"null diag":                    `{"example.com/a":{"crossconv":[null]}}`,
		"missing posn":                 `{"example.com/a":{"crossconv":[{"message":"[ARCH001] x"}]}}`,
		"missing message":              `{"example.com/a":{"crossconv":[{"posn":"a.go:1:1"}]}}`,
		"bad posn":                     `{"example.com/a":{"crossconv":[{"posn":"a.go","message":"[ARCH001] x"}]}}`,
		"bad line":                     `{"example.com/a":{"crossconv":[{"posn":"a.go:0:1","message":"[ARCH001] x"}]}}`,
		"bad column":                   `{"example.com/a":{"crossconv":[{"posn":"a.go:1:0","message":"[ARCH001] x"}]}}`,
		"nonnumeric suffix":            `{"example.com/a":{"crossconv":[{"posn":"a.go:abc","message":"[ARCH001] x"}]}}`,
		"message without id":           `{"example.com/a":{"crossconv":[{"posn":"a.go:1:1","message":"ctorbypass: x"}]}}`,
		"empty message":                `{"example.com/a":{"crossconv":[{"posn":"a.go:1:1","message":""}]}}`,
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			if got, err := ParseArchcheckJSONStrict([]byte(data)); err == nil {
				t.Fatalf("expected error, got %+v", got)
			}
		})
	}
}

func TestParseGolangciTextColumnAndColumnless(t *testing.T) {
	text := `internal/a.go:7:9: Error return value is not checked (errcheck)
		f.Close()
internal/b.go:10: exported function Foo should have comment (revive)
internal/c.go:1:1: File is not properly formatted (gofmt)
0 issues.
`
	got := ParseGolangciText([]byte(text))
	if len(got) != 3 {
		t.Fatalf("got %d findings: %+v", len(got), got)
	}
	if got[0].Rule != "errcheck" || got[0].Line != 7 || got[0].Column != 9 {
		t.Errorf("first: %+v", got[0])
	}
	if got[1].Rule != "revive" || got[1].Line != 10 || got[1].Column != 0 {
		t.Errorf("columnless revive: %+v", got[1])
	}
	if got[1].File != "internal/b.go" || got[1].Message != "exported function Foo should have comment" {
		t.Errorf("revive fields: %+v", got[1])
	}
}

func TestParseArchcheckText(t *testing.T) {
	text := `/repo/internal/domain/x.go:5:2: [ARCH001] ctorbypass: bypass
/repo/internal/domain/y.go:9:1: [ARCH001] [advisory] ctorbypass: bypass2
/repo/internal/domain/z.go:11:4: [ARCH004] domainboundary (no-infra): imports net/http
/repo/internal/service/a.go:3:1: [ARCH004] [audit] domainboundary (no-service): blocked
noise line
`
	got := ParseArchcheckText([]byte(text))
	if len(got) != 4 {
		t.Fatalf("got %d: %+v", len(got), got)
	}
	if got[0].Rule != "ARCH001" || got[0].BaseRule != "ARCH001" || got[0].TaggedSeverity != "" {
		t.Errorf("blocking: %+v", got[0])
	}
	if got[1].Rule != "ARCH001" || got[1].TaggedSeverity != "advisory" || got[1].Message != "ctorbypass: bypass2" {
		t.Errorf("advisory: %+v", got[1])
	}
	if got[2].Rule != "ARCH004:no-infra" || got[2].BaseRule != "ARCH004" {
		t.Errorf("boundary: %+v", got[2])
	}
	if got[3].Rule != "ARCH004:no-service" || got[3].TaggedSeverity != "audit" {
		t.Errorf("audit boundary: %+v", got[3])
	}
}

func TestCategorize(t *testing.T) {
	root := t.TempDir()
	write := func(rel, content string) string {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	gen := write("internal/gen.go", "// Code generated by tool. DO NOT EDIT.\npackage x\n")
	_ = gen
	cases := map[string]string{
		"internal/gen.go":        "generated",
		"internal/mocks/db.go":   "mock",
		"internal/user_mock.go":  "mock",
		"internal/mock_store.go": "mock",
		"internal/user_test.go":  "test",
		"internal/user.go":       "prod",
	}
	for rel, want := range cases {
		if got := Categorize(rel, root); got != want {
			t.Errorf("Categorize(%q)=%q want %q", rel, got, want)
		}
	}
}

func TestRenderers(t *testing.T) {
	findings := []Finding{
		{Tool: "golangci-lint", Rule: "errcheck", Severity: "blocking", Module: ".", Package: "pkg", File: "internal/a.go", Line: 7, Column: 9, Category: "prod", Message: "unchecked"},
		{Tool: "archcheck", Rule: "ARCH001", Severity: "advisory", Module: ".", Package: "pkg", File: "internal/b.go", Line: 3, Column: 1, Category: "prod", Message: "ctorbypass: bypass"},
		{Tool: "archcheck", Rule: "ARCH002", Severity: "audit", Module: ".", Package: "pkg", File: "internal/c.go", Line: 2, Column: 1, Category: "test", Message: "crossconv: conv"},
	}
	rep := NewReport("audit", []string{"."}, []string{"integration"}, findings)
	rep.ToolStats = map[string]ToolStat{
		"golangci-lint": {Findings: 1, ExitCode: 1, Ran: true},
		"archcheck":     {Findings: 2, ExitCode: 3, Ran: true},
	}
	text := RenderText(rep)
	for _, want := range []string{
		"golangci-lint: 1 findings (exit 1)",
		"archcheck: 2 findings (exit 3)",
		"build tags: integration",
		"BLOCKING (1):",
		"ADVISORY (1):",
		"AUDIT (1):",
		"(errcheck)",
		"[ARCH001]",
		"audit summary: golangci-lint=1 archcheck=2 blocking=1 advisory=1 audit=1",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("text missing %q:\n%s", want, text)
		}
	}
	js, err := RenderJSON(rep)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(js), &decoded); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, js)
	}
	for _, key := range []string{"tool", "command", "modules", "tags", "summary", "findings"} {
		if _, ok := decoded[key]; !ok {
			t.Errorf("json missing key %q", key)
		}
	}
	summary := decoded["summary"].(map[string]any)
	for _, key := range []string{"total", "blocking", "advisory", "audit", "by_tool", "by_rule", "by_category"} {
		if _, ok := summary[key]; !ok {
			t.Errorf("summary missing key %q", key)
		}
	}
	cat := summary["by_category"].(map[string]any)
	for _, key := range []string{"prod", "test", "mock", "generated"} {
		if _, ok := cat[key]; !ok {
			t.Errorf("by_category missing %q", key)
		}
	}
	md := RenderMarkdown(rep)
	for _, want := range []string{"# gek audit report", "## Blocking (1)", "| Tool | Rule | Location | Category | Message |", "`errcheck`"} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown missing %q:\n%s", want, md)
		}
	}
}

func TestRenderJSONIncludesModulePlanContextVersionsAndToolStats(t *testing.T) {
	rep := NewReport("diff", []string{"cmd/sub"}, []string{"integration"}, nil)
	rep.Baseline = "merge-base abcdef123456 (from 'HEAD', shallow=false)"
	rep.ModulePlan = ModulePlan{
		Discovered: []string{".", "cmd/sub"},
		Selected:   []string{"cmd/sub"},
		Checked:    []string{"cmd/sub"},
		Skipped:    []SkippedModule{{Module: ".", Reason: "no changes in module"}},
	}
	rep.Context = &ReportContext{
		Dir:         "/repo",
		GitRoot:     "/repo",
		Profile:     "standard",
		MultiModule: "auto",
	}
	rep.Versions = map[string]string{
		"gek": "0.3.0-dev",
		"go":  "go1.27.4",
	}
	rep.ToolStats = map[string]ToolStat{
		"golangci-lint": {Ran: true, ExitCode: 0, Findings: 0},
	}
	rep.Notes = []string{"sample note"}

	js, err := RenderJSON(rep)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(js), &decoded); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, js)
	}
	for _, key := range []string{"module_plan", "baseline", "context", "versions", "tool_stats", "notes"} {
		if _, ok := decoded[key]; !ok {
			t.Errorf("json missing key %q:\n%s", key, js)
		}
	}
	mp := decoded["module_plan"].(map[string]any)
	for _, key := range []string{"discovered", "selected", "checked", "skipped"} {
		if _, ok := mp[key]; !ok {
			t.Errorf("module_plan missing key %q", key)
		}
	}
	skipped := mp["skipped"].([]any)
	if len(skipped) != 1 {
		t.Fatalf("skipped = %v", skipped)
	}
	sm := skipped[0].(map[string]any)
	if sm["module"] != "." || sm["reason"] != "no changes in module" {
		t.Fatalf("skipped[0] = %v", sm)
	}
	ts := decoded["tool_stats"].(map[string]any)["golangci-lint"].(map[string]any)
	if ts["ran"] != true || ts["exit_code"] != float64(0) || ts["findings"] != float64(0) {
		t.Fatalf("tool_stats = %v", ts)
	}
}

func TestGateFindingsRenderedInTextMarkdownAndJSON(t *testing.T) {
	rep := NewReport("diff", []string{"."}, nil, nil)
	rep.GateChecked = true
	rep.GateFindings = []GateFinding{
		{Tag: "GATE-CONFIG", File: ".golangci.yml", Text: "high-risk gate file modified", High: true},
		{Tag: "BARE-NOLINT", File: "a.go", Line: 3, Text: "//nolint"},
	}
	js, err := RenderJSON(rep)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Tool         string        `json:"tool"`
		GateChecked  bool          `json:"gate_checked"`
		GateFindings []GateFinding `json:"gate_findings"`
	}
	if err := json.Unmarshal([]byte(js), &decoded); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, js)
	}
	if decoded.Tool != "gek" || !decoded.GateChecked || len(decoded.GateFindings) != 2 {
		t.Fatalf("unexpected json gate schema: %+v\n%s", decoded, js)
	}
	txt := RenderText(rep)
	for _, want := range []string{"GATE INTEGRITY (2):", "[GATE-CONFIG] .golangci.yml", "[BARE-NOLINT] a.go:3: //nolint"} {
		if !strings.Contains(txt, want) {
			t.Errorf("text missing %q:\n%s", want, txt)
		}
	}
	md := RenderMarkdown(rep)
	for _, want := range []string{"## Gate Integrity (2)", "`GATE-CONFIG`", "`a.go`"} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown missing %q:\n%s", want, md)
		}
	}
	clean := NewReport("diff", []string{"."}, nil, nil)
	clean.GateChecked = true
	if !strings.Contains(RenderText(clean), "GATE INTEGRITY: clean") {
		t.Errorf("clean text missing gate clean line:\n%s", RenderText(clean))
	}
	if !strings.Contains(RenderMarkdown(clean), "Gate integrity: clean.") {
		t.Errorf("clean markdown missing gate clean line:\n%s", RenderMarkdown(clean))
	}
}
