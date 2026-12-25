package report

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDesignMetricsDeltaOmittedWhenNil(t *testing.T) {
	rep := NewReport("check-changes", []string{"."}, nil, nil)
	js, err := RenderJSON(rep)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(js, "design_metrics_delta") {
		t.Fatalf("design_metrics_delta must be omitted when nil:\n%s", js)
	}
	if strings.Contains(RenderText(rep), "Design Metrics Delta") {
		t.Fatalf("text must omit Design Metrics Delta when nil")
	}
	if strings.Contains(RenderMarkdown(rep), "Design Metrics Delta") {
		t.Fatalf("markdown must omit Design Metrics Delta when nil")
	}
}

func TestDesignMetricsSignalsAndDeltaRender(t *testing.T) {
	rep := NewReport("audit", []string{"."}, nil, nil)
	rep.DesignMetrics = &DesignMetrics{
		Packages: []PackageMetrics{
			{Package: "internal/hub", Module: ".", Files: 1, ImplLOC: 40, ExportedSymbols: 1, DepthRatio: 40, InternalFanOut: 6},
		},
		TopFunctions: []FunctionMetric{},
		Signals: []DesignSignal{
			{ID: "high-fan-out", Module: ".", Package: "internal/hub", Message: "inspect coupling: fan_out=6 >= 6"},
		},
	}
	txt := RenderText(rep)
	for _, want := range []string{"Review Radar", "high-fan-out", "--explain-metrics"} {
		if !strings.Contains(txt, want) {
			t.Errorf("text missing %q:\n%s", want, txt)
		}
	}
	md := RenderMarkdown(rep)
	if !strings.Contains(md, "No findings.\n\n## Design Metrics") {
		t.Errorf("expected blank line before ## Design Metrics when 0 findings:\n%s", md)
	}
	for _, want := range []string{"Review Radar", "high-fan-out", "--explain-metrics"} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown missing %q:\n%s", want, md)
		}
	}

	drep := NewReport("check-changes", []string{"."}, nil, nil)
	drep.DesignMetricsDelta = &DesignMetricsDelta{
		Packages: []PackageMetricsDelta{
			{
				Package:     "internal/a|b",
				Module:      ".",
				Status:      "modified",
				Before:      PackageMetricsValues{ImplLOC: 50, ExportedSymbols: 2, DepthRatio: 25, InternalFanOut: 1},
				After:       PackageMetricsValues{ImplLOC: 55, ExportedSymbols: 4, DepthRatio: 13.8, InternalFanOut: 2},
				Delta:       PackageMetricsValues{ImplLOC: 5, ExportedSymbols: 2, DepthRatio: -11.2, InternalFanOut: 1},
				Regressions: []string{"depth_ratio dropped while exported_symbols grew"},
			},
		},
		Signals: []DesignSignal{
			{ID: "shallow-api", Module: ".", Package: "internal/a|b", Message: "inspect API surface"},
		},
	}
	djs, err := RenderJSON(drep)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(djs), &decoded); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if _, ok := decoded["design_metrics_delta"]; !ok {
		t.Fatalf("missing design_metrics_delta in JSON:\n%s", djs)
	}
	dtxt := RenderText(drep)
	for _, want := range []string{"Design Metrics Delta", "internal/a|b", "modified", "Review Radar", "--explain-metrics"} {
		if !strings.Contains(dtxt, want) {
			t.Errorf("delta text missing %q:\n%s", want, dtxt)
		}
	}
	dmd := RenderMarkdown(drep)
	for _, want := range []string{"## Design Metrics Delta", `internal/a\|b`, "Review Radar", "--explain-metrics"} {
		if !strings.Contains(dmd, want) {
			t.Errorf("delta markdown missing %q:\n%s", want, dmd)
		}
	}
}
