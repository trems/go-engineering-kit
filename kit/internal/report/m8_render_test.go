package report

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestM8AuditSignalsRenderAllFormatsAndOmitWhenEmpty(t *testing.T) {
	// Empty M8 fields must be omitted from JSON, text, markdown, and summary.
	empty := NewReport("audit", []string{"."}, nil, nil)
	empty.DesignMetrics = &DesignMetrics{
		Packages:     []PackageMetrics{{Package: ".", Module: ".", Files: 1, ImplLOC: 10, ExportedSymbols: 1, DepthRatio: 10}},
		TopFunctions: []FunctionMetric{},
	}
	jsEmpty, err := RenderJSON(empty)
	if err != nil {
		t.Fatal(err)
	}
	for _, absent := range []string{"layer_cycles", "temporal_coupling", "suppressions", "dependencies"} {
		if strings.Contains(jsEmpty, absent) {
			t.Errorf("empty M8 field %q must be omitted from JSON:\n%s", absent, jsEmpty)
		}
	}
	txtEmpty := RenderText(empty)
	for _, absent := range []string{"Layer Cycles:", "Temporal Coupling:", "Suppressions:", "Dependencies:"} {
		if strings.Contains(txtEmpty, absent) {
			t.Errorf("empty section %q must be omitted from text:\n%s", absent, txtEmpty)
		}
	}
	sumEmpty := RenderSummary(empty)
	if strings.Contains(sumEmpty, "Design telemetry") {
		t.Errorf("empty design telemetry must be omitted from summary:\n%s", sumEmpty)
	}

	// Populated M8 fields must render cleanly across JSON, text, markdown, and summary.
	rep := NewReport("audit", []string{"."}, nil, nil)
	rep.DesignMetrics = &DesignMetrics{
		Packages:     []PackageMetrics{{Package: "internal/domain/a", Module: ".", Files: 1, ImplLOC: 20, ExportedSymbols: 2, DepthRatio: 10}},
		TopFunctions: []FunctionMetric{},
		LayerCycles: []LayerCycle{{
			Module: ".",
			Layers: []string{"internal/domain", "internal/service", "internal/domain"},
			Edges:  []string{"internal/domain/a -> internal/service/b", "internal/service/c -> internal/domain/d"},
		}},
		TemporalCoupling: []TemporalCouplingPair{{
			PackageA: "internal/alpha", PackageB: "internal/beta", CoChanges: 4, CommitsA: 4, CommitsB: 5, CouplingRatio: 0.80,
		}},
		Suppressions: []SuppressionCount{{
			Module: ".", Package: "internal/debt", Nolint: 2, ArchcheckDTO: 1, TestSkip: 1, Total: 4,
		}},
		Dependencies: []ModuleDepsSummary{{
			Module: ".", Direct: 3, Indirect: 5, Replace: 1,
		}},
		Signals: []DesignSignal{
			{ID: "layer-cycle", Module: ".", Package: "internal/domain", Message: "inspect logical layer cycle: internal/domain -> internal/service -> internal/domain"},
		},
	}

	js, err := RenderJSON(rep)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(js), &decoded); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	dm := decoded["design_metrics"].(map[string]any)
	for _, key := range []string{"layer_cycles", "temporal_coupling", "suppressions", "dependencies", "signals"} {
		if _, ok := dm[key]; !ok {
			t.Errorf("JSON design_metrics missing %q:\n%s", key, js)
		}
	}

	txt := RenderText(rep)
	for _, want := range []string{"Layer Cycles:", "internal/domain -> internal/service -> internal/domain", "Temporal Coupling:", "internal/alpha <-> internal/beta", "Suppressions:", "internal/debt", "Dependencies:", "direct=3 indirect=5 replace=1"} {
		if !strings.Contains(txt, want) {
			t.Errorf("text missing %q:\n%s", want, txt)
		}
	}
	md := RenderMarkdown(rep)
	for _, want := range []string{"**Layer Cycles**", "**Temporal Coupling**", "**Suppressions**", "**Dependencies**"} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown missing %q:\n%s", want, md)
		}
	}
	sum := RenderSummary(rep)
	for _, want := range []string{"## Design telemetry (audit-only)", "1 layer cycle(s)", "1 coupled pair(s)", "4 suppression(s)", "3 direct / 5 indirect dep(s)", "layer-cycle"} {
		if !strings.Contains(sum, want) {
			t.Errorf("summary missing %q:\n%s", want, sum)
		}
	}
}

func TestM8DeltaRenderAllFormatsAndCompareUnaffected(t *testing.T) {
	rep := NewReport("diff", []string{"."}, nil, nil)
	rep.DesignMetricsDelta = &DesignMetricsDelta{
		Packages: []PackageMetricsDelta{},
		SuppressionDeltas: []SuppressionDelta{{
			Module: ".", Package: "internal/svc", Before: 1, After: 3, Delta: 2, NolintDelta: 1, SkipDelta: 1,
		}},
		DependencyDrift: []DependencyChange{{
			Module: ".", Dependency: "github.com/example/lib", Status: "added", After: "v1.2.3",
		}},
		Signals: []DesignSignal{
			{ID: "dependency-drift", Module: ".", Package: "go.mod", Symbol: "github.com/example/lib", Message: "inspect dependency drift: added direct dependency github.com/example/lib v1.2.3"},
		},
	}

	js, err := RenderJSON(rep)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"suppression_deltas", "dependency_drift", "github.com/example/lib"} {
		if !strings.Contains(js, want) {
			t.Errorf("delta JSON missing %q:\n%s", want, js)
		}
	}
	txt := RenderText(rep)
	for _, want := range []string{"Suppression Deltas:", "internal/svc", "Dependency Drift:", "github.com/example/lib"} {
		if !strings.Contains(txt, want) {
			t.Errorf("delta text missing %q:\n%s", want, txt)
		}
	}
	md := RenderMarkdown(rep)
	for _, want := range []string{"**Suppression Deltas**", "**Dependency Drift**", "github.com/example/lib"} {
		if !strings.Contains(md, want) {
			t.Errorf("delta markdown missing %q:\n%s", want, md)
		}
	}
	sum := RenderSummary(rep)
	for _, want := range []string{"## Design telemetry delta (audit-only)", "1 package(s) with suppression changes", "1 direct dependency change(s)", "dependency-drift"} {
		if !strings.Contains(sum, want) {
			t.Errorf("delta summary missing %q:\n%s", want, sum)
		}
	}

	// Non-design-metrics summary must stay untouched (no Design telemetry section).
	plain := NewReport("diff", []string{"."}, nil, nil)
	if strings.Contains(RenderSummary(plain), "Design telemetry") {
		t.Errorf("plain diff summary must omit Design telemetry:\n%s", RenderSummary(plain))
	}
}
