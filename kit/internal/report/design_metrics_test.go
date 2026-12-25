package report

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDesignMetricsOmittedWhenNil(t *testing.T) {
	rep := NewReport("audit", []string{"."}, nil, nil)
	rep.ToolStats = map[string]ToolStat{
		"golangci-lint": {Ran: true, ExitCode: 0, Findings: 0},
	}
	js, err := RenderJSON(rep)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(js, "design_metrics") {
		t.Fatalf("design_metrics must be omitted when nil:\n%s", js)
	}
	text := RenderText(rep)
	if strings.Contains(text, "Design Metrics") {
		t.Fatalf("Design Metrics section must be omitted in text when nil:\n%s", text)
	}
	md := RenderMarkdown(rep)
	if strings.Contains(md, "Design Metrics") {
		t.Fatalf("Design Metrics section must be omitted in markdown when nil:\n%s", md)
	}
}

func TestDesignMetricsRenderedWhenPresent(t *testing.T) {
	rep := NewReport("audit", []string{"."}, nil, nil)
	rep.ToolStats = map[string]ToolStat{
		"golangci-lint": {Ran: true, ExitCode: 0, Findings: 0},
	}
	rep.DesignMetrics = &DesignMetrics{
		Packages: []PackageMetrics{
			{
				Package:             "internal/core",
				Module:              ".",
				Files:               2,
				ImplLOC:             120,
				ExportedSymbols:     4,
				DepthRatio:          30,
				InternalFanIn:       3,
				InternalFanOut:      1,
				MaxInterfaceMethods: 2,
			},
		},
		TopFunctions: []FunctionMetric{
			{Module: ".", File: "internal/core/run.go", Line: 10, Name: "Run", Lines: 45},
		},
	}
	js, err := RenderJSON(rep)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(js), &decoded); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, js)
	}
	dm, ok := decoded["design_metrics"].(map[string]any)
	if !ok {
		t.Fatalf("missing design_metrics object:\n%s", js)
	}
	if pkgs, ok := dm["packages"].([]any); !ok || len(pkgs) != 1 {
		t.Fatalf("packages = %v", dm["packages"])
	}
	if fns, ok := dm["top_functions"].([]any); !ok || len(fns) != 1 {
		t.Fatalf("top_functions = %v", dm["top_functions"])
	}

	text := RenderText(rep)
	for _, want := range []string{"Design Metrics", "internal/core", "Run"} {
		if !strings.Contains(text, want) {
			t.Errorf("text missing %q:\n%s", want, text)
		}
	}
	md := RenderMarkdown(rep)
	for _, want := range []string{"## Design Metrics", "internal/core", "Run"} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown missing %q:\n%s", want, md)
		}
	}
}
