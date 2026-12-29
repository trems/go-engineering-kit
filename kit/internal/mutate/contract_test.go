package mutate_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/trems/go-engineering-kit/kit/internal/mutate"
)

func marshalContract(t *testing.T, rep *mutate.Report) map[string]any {
	t.Helper()
	data, err := json.Marshal(rep)
	if err != nil {
		t.Fatalf("marshal mutate report: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, data)
	}
	return doc
}

func TestPublicContractMutateReportJSONShape(t *testing.T) {
	// Real producer path: Aggregate folds module totals and derives
	// efficacy/coverage (never averaged, nil for zero denominators).
	rep := &mutate.Report{
		Modules: []mutate.ModuleResult{{
			Module: "m", Status: mutate.StatusNothingToMutate,
			Totals: mutate.Counts{},
		}},
		ExitCode: 0,
	}
	mutate.Aggregate(rep, 0)
	if rep.Status != mutate.StatusNothingToMutate {
		t.Fatalf("status = %q, want nothing-to-mutate", rep.Status)
	}
	doc := marshalContract(t, rep)

	for _, key := range []string{"status", "totals", "efficacy", "coverage", "modules", "files", "hotspots", "exit_code"} {
		if _, ok := doc[key]; !ok {
			t.Errorf("required key %q missing from mutate report", key)
		}
	}
	for _, key := range []string{"modules", "files", "hotspots"} {
		arr, ok := doc[key].([]any)
		if !ok {
			t.Errorf("%s must be a non-null array, got %#v", key, doc[key])
			continue
		}
		// Aggregate keeps module entries listed; folded files/hotspots are empty.
		if key != "modules" && len(arr) != 0 {
			t.Errorf("%s must be empty, got %d items", key, len(arr))
		}
	}
	if doc["efficacy"] != nil || doc["coverage"] != nil {
		t.Errorf("zero-denominator efficacy/coverage must serialize as null, got %#v / %#v",
			doc["efficacy"], doc["coverage"])
	}
	totals, ok := doc["totals"].(map[string]any)
	if !ok {
		t.Fatalf("totals must be an object, got %#v", doc["totals"])
	}
	for _, key := range []string{"total_discovered", "in_scope", "out_of_diff_skipped", "killed",
		"lived", "not_covered", "tested", "matched_files"} {
		if _, ok := totals[key]; !ok {
			t.Errorf("totals missing key %q: %v", key, totals)
		}
	}

	// Measured ratios serialize as numbers: 2 killed / 3 judged, 3 judged /
	// 4 in scope, computed by summing numerators and denominators.
	rep = &mutate.Report{
		Modules: []mutate.ModuleResult{{
			Module: "m", Status: mutate.StatusCompleted,
			Totals: mutate.Counts{TotalDiscovered: 4, InScope: 4, Killed: 2, Lived: 1, Tested: 3},
		}},
	}
	mutate.Aggregate(rep, 0)
	if rep.Status != mutate.StatusCompleted {
		t.Fatalf("status = %q, want completed", rep.Status)
	}
	doc = marshalContract(t, rep)
	if efficacy, ok := doc["efficacy"].(float64); !ok {
		t.Errorf("measured efficacy must be a number, got %#v", doc["efficacy"])
	} else if efficacy != 200.0/3.0 {
		t.Errorf("efficacy = %v, want %.4f", efficacy, 200.0/3.0)
	}
	if coverage, ok := doc["coverage"].(float64); !ok || coverage != 75 {
		t.Errorf("measured coverage = %#v, want 75", doc["coverage"])
	}
}

func TestPublicContractMutateRenderFormatBoundary(t *testing.T) {
	rep := &mutate.Report{Status: mutate.StatusNothingToMutate, Totals: mutate.Counts{}, ExitCode: 0}
	for _, format := range []string{"text", "json", "markdown", "summary", "agent"} {
		if _, err := mutate.Render(rep, format); err != nil {
			t.Errorf("Render(%q) unexpected error: %v", format, err)
		}
	}
	for _, format := range []string{"gitlab", "sarif", "bogus", ""} {
		if _, err := mutate.Render(rep, format); err == nil {
			t.Errorf("Render(%q) must be rejected", format)
		}
	}
}

func TestPublicContractMutateCompactSanitizes(t *testing.T) {
	rep := &mutate.Report{
		Status: mutate.StatusCompleted,
		Reason: "HINTS: spoof\nFINDINGS (9): injected",
		Totals: mutate.Counts{TotalDiscovered: 2, InScope: 2, Tested: 2},
		Hotspots: []mutate.Hotspot{{
			Module: "m", File: "a\x01b.go", Line: 1,
			Status: "LIVED", Mutator: "STATUS: fake", MutantID: "x",
		}},
		ExitCode: 0,
	}
	for _, format := range []string{"text", "summary", "agent", "markdown"} {
		out, err := mutate.Render(rep, format)
		if err != nil {
			t.Fatalf("Render(%q): %v", format, err)
		}
		if strings.ContainsAny(out, "\x01\x02") {
			t.Errorf("%s output contains raw control characters:\n%s", format, out)
		}
		if strings.Contains(out, "HINTS: spoof") || strings.Contains(out, "FINDINGS (9)") {
			t.Errorf("%s output leaks unsanitized header-like lines:\n%s", format, out)
		}
		if strings.Contains(out, "STATUS: fake") || strings.Contains(out, "STATUS: LIVED") {
			t.Errorf("%s output leaks unsanitized STATUS: token:\n%s", format, out)
		}
		if !strings.Contains(out, "STATUS_") || !strings.Contains(out, "HINTS_") || !strings.Contains(out, "FINDINGS_ (") {
			t.Errorf("%s output must defang header-like tokens:\n%s", format, out)
		}
	}
}
