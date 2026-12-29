package metrics

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/trems/go-engineering-kit/kit/internal/report"
)

func TestMetricSpecsSSOTCoversAllPackageMetricsFields(t *testing.T) {
	specs := MetricSpecs()
	byField := make(map[string]MetricSpec, len(specs))
	for _, s := range specs {
		if s.JSONField == "" {
			t.Fatalf("MetricSpec with empty JSONField: %+v", s)
		}
		if _, dup := byField[s.JSONField]; dup {
			t.Fatalf("duplicate MetricSpec for %q", s.JSONField)
		}
		for name, val := range map[string]string{
			"Label":      s.Label,
			"Formula":    s.Formula,
			"Good":       s.Good,
			"RedFlag":    s.RedFlag,
			"Exception":  s.Exception,
			"AntiGaming": s.AntiGaming,
		} {
			if strings.TrimSpace(val) == "" {
				t.Errorf("MetricSpec %q missing %s", s.JSONField, name)
			}
		}
		byField[s.JSONField] = s
	}

	rt := reflect.TypeOf(report.PackageMetrics{})
	for i := 0; i < rt.NumField(); i++ {
		f := rt.Field(i)
		tag := strings.Split(f.Tag.Get("json"), ",")[0]
		if tag == "" || tag == "-" || tag == "package" || tag == "module" {
			continue
		}
		if _, ok := byField[tag]; !ok {
			t.Errorf("report.PackageMetrics field %q (json %q) missing from MetricSpecs()", f.Name, tag)
		}
	}
	if _, ok := byField["top_functions"]; !ok {
		t.Errorf("top_functions missing from MetricSpecs()")
	}
}

func TestExplainFormatsAndThresholdSync(t *testing.T) {
	txt, err := Explain("text")
	if err != nil {
		t.Fatalf("Explain(text): %v", err)
	}
	for _, want := range []string{
		"depth_ratio", "internal_fan_out", "max_interface_methods",
		"shallow-api", "wide-interface", "high-fan-out", "long-function",
		"layer-cycle", "temporal-coupling", "suppression-inventory",
		"exported-api-growth", "new-suppressions", "dependency-drift",
		fmt.Sprintf("%d", ShallowAPIMinExported),
		fmt.Sprintf("%.1f", ShallowAPIMaxDepth),
		fmt.Sprintf("%d", WideInterfaceMinMethods),
		fmt.Sprintf("%d", HighFanOutMin),
		fmt.Sprintf("%d", LongFunctionMinLines),
		fmt.Sprintf("%d", LayerCycleMaxReported),
		fmt.Sprintf("%d", ExportedAPIGrowthMinDelta),
		fmt.Sprintf("%d", ExportedAPIAddedMin),
		fmt.Sprintf("%d", TemporalCouplingMaxCommits),
		fmt.Sprintf("%d", TemporalCouplingMaxPkgsPerCommit),
		fmt.Sprintf("%d", TemporalCouplingMinCoChanges),
		fmt.Sprintf("%.2f", TemporalCouplingMinRatio),
		fmt.Sprintf("%d", SuppressionInventoryMinCount),
	} {
		if !strings.Contains(txt, want) {
			t.Errorf("Explain(text) missing %q:\n%s", want, txt)
		}
	}

	md, err := Explain("markdown")
	if err != nil {
		t.Fatalf("Explain(markdown): %v", err)
	}
	for _, want := range []string{"# ", "shallow-api", "layer-cycle", "temporal-coupling", "suppression-inventory", "exported-api-growth", "new-suppressions", "dependency-drift"} {
		if !strings.Contains(md, want) {
			t.Errorf("Explain(markdown) missing %q:\n%s", want, md)
		}
	}

	js, err := Explain("json")
	if err != nil {
		t.Fatalf("Explain(json): %v", err)
	}
	var decoded struct {
		Metrics   []MetricSpec   `json:"metrics"`
		Signals   []SignalSpec   `json:"signals"`
		DeltaCues []DeltaCueSpec `json:"delta_cues"`
	}
	if err := json.Unmarshal([]byte(js), &decoded); err != nil {
		t.Fatalf("Explain(json) invalid JSON: %v\n%s", err, js)
	}
	sigIDs := map[string]bool{}
	for _, s := range decoded.Signals {
		if sigIDs[s.ID] {
			t.Errorf("duplicate SignalSpec %q", s.ID)
		}
		sigIDs[s.ID] = true
	}
	for _, want := range []string{"shallow-api", "wide-interface", "high-fan-out", "long-function", "layer-cycle", "temporal-coupling", "suppression-inventory"} {
		if !sigIDs[want] {
			t.Errorf("SignalSpecs missing %q", want)
		}
	}
	cueIDs := map[string]bool{}
	for _, c := range decoded.DeltaCues {
		if cueIDs[c.ID] {
			t.Errorf("duplicate DeltaCueSpec %q", c.ID)
		}
		cueIDs[c.ID] = true
	}
	for _, want := range []string{"depth-ratio-drop", "fan-out-growth", "interface-widening", "new-long-function", "exported-api-growth", "new-suppressions", "dependency-drift"} {
		if !cueIDs[want] {
			t.Errorf("DeltaCueSpecs missing %q", want)
		}
	}

	if _, err := Explain("yaml"); err == nil {
		t.Fatalf("expected error on invalid format")
	}
}
