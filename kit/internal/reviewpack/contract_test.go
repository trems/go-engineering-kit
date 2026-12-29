package reviewpack

import (
	"encoding/json"
	"testing"

	"github.com/trems/go-engineering-kit/kit/internal/report"
)

func marshalPack(t *testing.T, pack *Pack) map[string]any {
	t.Helper()
	data, err := json.Marshal(pack)
	if err != nil {
		t.Fatalf("marshal pack: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, data)
	}
	return doc
}

func TestPublicContractReviewPackJSONShape(t *testing.T) {
	pack, err := Build(Input{
		SourceExitCode: 0,
		Baseline:       "abc123",
		Report:         nil,
		ChangedFiles:   []ChangedFile{},
		Contracts:      []ArchitectureContract{},
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	doc := marshalPack(t, pack)

	if doc["schema_version"] != float64(1) {
		t.Errorf("schema_version = %#v, want 1", doc["schema_version"])
	}
	for _, key := range []string{"source_exit_code", "complete", "baseline", "report",
		"changed_files", "architecture_contracts", "checklist", "unavailable"} {
		if _, ok := doc[key]; !ok {
			t.Errorf("required key %q missing from review pack", key)
		}
	}
	for _, key := range []string{"changed_files", "architecture_contracts", "checklist", "unavailable"} {
		if arr, ok := doc[key].([]any); !ok {
			t.Errorf("%s must be a non-null array, got %#v", key, doc[key])
		} else if len(arr) != 0 {
			t.Errorf("%s must be empty, got %d items", key, len(arr))
		}
	}
	if doc["baseline"] != "abc123" {
		t.Errorf("baseline = %#v", doc["baseline"])
	}
	if doc["complete"] != true {
		t.Errorf("complete = %#v, want true", doc["complete"])
	}
}

func TestPublicContractReviewPackUnavailableMetrics(t *testing.T) {
	pack, err := Build(Input{
		SourceExitCode: 1,
		Baseline:       "abc123",
		Report:         &report.Report{Tool: "gek", Command: "diff"},
		MetricsError:   "go list failed: offline",
		ChangedFiles:   []ChangedFile{},
		Contracts:      []ArchitectureContract{},
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	doc := marshalPack(t, pack)

	if doc["complete"] != false {
		t.Errorf("complete = %#v, want false on metrics failure", doc["complete"])
	}
	unavailable := doc["unavailable"].([]any)
	if len(unavailable) == 0 {
		t.Fatal("metrics failure must record explicit unavailable entries")
	}
	sections := map[string]bool{}
	for _, raw := range unavailable {
		item, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("unavailable entry is not an object: %#v", raw)
		}
		sections[item["section"].(string)] = true
		if item["status"] == "" {
			t.Errorf("unavailable entry %v missing status", item)
		}
		if reason, _ := item["reason"].(string); reason == "" {
			t.Errorf("unavailable entry %v missing reason", item)
		}
	}
	if !sections["design_metrics_delta"] {
		t.Errorf("unavailable entries must name design_metrics_delta: %v", sections)
	}
	// Never fabricate zero-value metrics: the raw embedded report object
	// stays without a delta block and the pack gains no synthetic counters.
	rawReport, ok := doc["report"].(map[string]any)
	if !ok {
		t.Fatalf("report must be an object, got %#v", doc["report"])
	}
	if _, leak := rawReport["design_metrics_delta"]; leak {
		t.Error("raw report JSON must omit design_metrics_delta on metrics failure")
	}
	if _, leak := rawReport["design_metrics"]; leak {
		t.Error("raw report JSON must omit design_metrics on metrics failure")
	}
	if pack.Report.DesignMetricsDelta != nil {
		t.Error("metrics failure must not fabricate a zero-value design_metrics_delta")
	}
}
