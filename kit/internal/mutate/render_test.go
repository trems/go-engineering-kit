package mutate_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/trems/go-engineering-kit/kit/internal/mutate"
)

func floatPtr(v float64) *float64 { return &v }

func TestAggregateWeightedNeverAverages(t *testing.T) {
	rep := &mutate.Report{
		Mode: "diff",
		Modules: []mutate.ModuleResult{
			{
				Module:           "mod-a",
				Status:           mutate.StatusCompleted,
				BaselineVerified: true,
				VerdictPass:      true,
				Totals:           mutate.Counts{TotalDiscovered: 1, InScope: 1, Killed: 1, Lived: 0, Tested: 1, MatchedFiles: 1},
				Efficacy:         floatPtr(100),
				Files: []mutate.FileSummary{
					{Module: "mod-a", File: "a.go", Counts: mutate.Counts{Killed: 1, Lived: 0}, Efficacy: floatPtr(100)},
				},
			},
			{
				Module:           "mod-b",
				Status:           mutate.StatusCompleted,
				BaselineVerified: true,
				VerdictPass:      true,
				Totals:           mutate.Counts{TotalDiscovered: 9, InScope: 9, Killed: 0, Lived: 9, Tested: 9, MatchedFiles: 1},
				Efficacy:         floatPtr(0),
				Files: []mutate.FileSummary{
					{Module: "mod-b", File: "b.go", Counts: mutate.Counts{Killed: 0, Lived: 9}, Efficacy: floatPtr(0)},
					{Module: "mod-b", File: "c_unmeasured.go", Counts: mutate.Counts{NotCovered: 2}, Efficacy: nil},
				},
			},
		},
	}
	mutate.Aggregate(rep, 0)
	if rep.Efficacy == nil || *rep.Efficacy != 10 {
		t.Fatalf("weighted efficacy = %v, want 10 (1/10), NOT 50 average", rep.Efficacy)
	}
	if rep.ExitCode != 0 || rep.Status != mutate.StatusCompleted {
		t.Fatalf("audit mode exit=%d status=%q, want 0/completed", rep.ExitCode, rep.Status)
	}
	// Scored ascending (0% before 100%), unmeasured AFTER scored.
	if len(rep.Files) != 3 {
		t.Fatalf("files len = %d, want 3", len(rep.Files))
	}
	if rep.Files[0].File != "b.go" || rep.Files[1].File != "a.go" || rep.Files[2].File != "c_unmeasured.go" {
		t.Fatalf("unexpected file order: %+v", rep.Files)
	}
}

func TestAggregateThresholdBoundaries(t *testing.T) {
	makeRep := func(killed, lived, notCovered, matched int, status string) *mutate.Report {
		return &mutate.Report{
			Mode: "diff",
			Modules: []mutate.ModuleResult{
				{
					Module:           ".",
					Status:           status,
					BaselineVerified: true,
					VerdictPass:      true,
					Totals: mutate.Counts{
						TotalDiscovered: killed + lived + notCovered,
						InScope:         killed + lived + notCovered,
						Killed:          killed,
						Lived:           lived,
						NotCovered:      notCovered,
						Tested:          killed + lived,
						MatchedFiles:    matched,
					},
				},
			},
		}
	}

	// Exact boundary == passes (0).
	r := makeRep(3, 2, 0, 1, mutate.StatusCompleted)
	mutate.Aggregate(r, 60)
	if r.ExitCode != 0 {
		t.Fatalf("efficacy 60 == threshold 60: exit=%d, want 0", r.ExitCode)
	}
	// Below threshold fails (1).
	r = makeRep(3, 2, 0, 1, mutate.StatusCompleted)
	mutate.Aggregate(r, 60.1)
	if r.ExitCode != 1 {
		t.Fatalf("efficacy 60 < threshold 60.1: exit=%d, want 1", r.ExitCode)
	}
	// Audit mode with survivors passes (0).
	r = makeRep(0, 5, 0, 1, mutate.StatusCompleted)
	mutate.Aggregate(r, 0)
	if r.ExitCode != 0 {
		t.Fatalf("audit mode with survivors: exit=%d, want 0", r.ExitCode)
	}
	// nothing-to-mutate passes even with positive threshold (0).
	r = makeRep(0, 0, 0, 0, mutate.StatusNothingToMutate)
	mutate.Aggregate(r, 80)
	if r.Status != mutate.StatusNothingToMutate || r.ExitCode != 0 {
		t.Fatalf("nothing-to-mutate with threshold: status=%q exit=%d, want nothing-to-mutate/0", r.Status, r.ExitCode)
	}
	// not-measured (valid matched scope, zero K+L) passes in audit (0), fails 2 with positive threshold.
	r = makeRep(0, 0, 3, 1, mutate.StatusNotMeasured)
	mutate.Aggregate(r, 0)
	if r.Status != mutate.StatusNotMeasured || r.ExitCode != 0 || r.Efficacy != nil {
		t.Fatalf("not-measured audit: status=%q exit=%d eff=%v, want not-measured/0/nil", r.Status, r.ExitCode, r.Efficacy)
	}
	r = makeRep(0, 0, 3, 1, mutate.StatusNotMeasured)
	mutate.Aggregate(r, 50)
	if r.Status != mutate.StatusNotMeasured || r.ExitCode != 2 {
		t.Fatalf("not-measured with threshold: status=%q exit=%d, want not-measured/2", r.Status, r.ExitCode)
	}
	// Timed-out/errored/flaky NEVER count as kills.
	r = &mutate.Report{
		Mode: "diff",
		Modules: []mutate.ModuleResult{
			{
				Module:           ".",
				Status:           mutate.StatusCompleted,
				BaselineVerified: true,
				VerdictPass:      true,
				Totals: mutate.Counts{
					TotalDiscovered: 5, InScope: 5,
					Killed: 1, Lived: 1, TimedOut: 1, Errored: 1, Flaky: 1,
					Tested: 5, MatchedFiles: 1,
				},
			},
		},
	}
	mutate.Aggregate(r, 0)
	if r.Efficacy == nil || *r.Efficacy != 50 {
		t.Fatalf("efficacy = %v, want 50 (1/(1+1)); timeout/error/flaky must not count as kills", r.Efficacy)
	}
}

func TestRenderHotspotCapAndFormats(t *testing.T) {
	hotspots := make([]mutate.Hotspot, 13)
	for i := range hotspots {
		hotspots[i] = mutate.Hotspot{
			Module:   ".",
			File:     fmt.Sprintf("f%02d.go", i),
			Line:     i + 1,
			Status:   "LIVED",
			Mutator:  "CONDITIONALS_BOUNDARY",
			MutantID: fmt.Sprintf("f%02d.go:Fn:CONDITIONALS_BOUNDARY#%d", i, i+1),
		}
	}
	rep := &mutate.Report{
		Status:          mutate.StatusCompleted,
		Mode:            "diff",
		Dir:             ".",
		MultiModule:     "auto",
		Timeout:         "10m0s",
		GremlinsVersion: mutate.PinnedGremlinsVersion,
		Totals:          mutate.Counts{TotalDiscovered: 13, InScope: 13, Lived: 13, Tested: 13, MatchedFiles: 13},
		Efficacy:        floatPtr(0),
		Coverage:        floatPtr(100),
		Modules:         []mutate.ModuleResult{{Module: ".", Status: mutate.StatusCompleted, Totals: mutate.Counts{Lived: 13}, Efficacy: floatPtr(0)}},
		Hotspots:        hotspots,
		ExitCode:        0,
		Caveat:          "surviving mutant is evidence to inspect, not proof of a defect",
	}

	// JSON retains ALL 13 hotspots.
	js, err := mutate.Render(rep, "json")
	if err != nil {
		t.Fatalf("render json: %v", err)
	}
	var decoded mutate.Report
	if err := json.Unmarshal([]byte(js), &decoded); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if len(decoded.Hotspots) != 13 {
		t.Fatalf("json hotspots = %d, want 13", len(decoded.Hotspots))
	}

	// Compact formats cap at 10 and mention 3 omitted.
	for _, fm := range []string{"text", "markdown", "summary", "agent"} {
		out, err := mutate.Render(rep, fm)
		if err != nil {
			t.Fatalf("render %s: %v", fm, err)
		}
		if !strings.Contains(out, "3 omitted") && !strings.Contains(out, "omitted: 3") && !strings.Contains(out, "+3 more") {
			t.Fatalf("format %s missing omitted count of 3:\n%s", fm, out)
		}
		if strings.Contains(out, "f10.go") {
			t.Fatalf("format %s should cap at 10 hotspots (found f10.go):\n%s", fm, out)
		}
	}
}

func TestRenderPreservesIncompleteEmptyUnmeasured(t *testing.T) {
	states := []struct {
		status string
		exit   int
		token  string
	}{
		{mutate.StatusNothingToMutate, 0, "nothing-to-mutate"},
		{mutate.StatusNotMeasured, 0, "not-measured"},
		{mutate.StatusIncomplete, 2, "incomplete"},
	}
	for _, st := range states {
		rep := &mutate.Report{
			Status:      st.status,
			Mode:        "diff",
			MultiModule: "auto",
			Timeout:     "10m0s",
			ExitCode:    st.exit,
			Reason:      "test reason",
			Efficacy:    nil,
			Coverage:    nil,
		}
		for _, fm := range []string{"text", "json", "markdown", "summary", "agent"} {
			out, err := mutate.Render(rep, fm)
			if err != nil {
				t.Fatalf("render %s/%s: %v", st.status, fm, err)
			}
			if !strings.Contains(strings.ToLower(out), st.token) {
				t.Fatalf("format %s missing status token %q:\n%s", fm, st.token, out)
			}
			if fm != "json" && !strings.Contains(strings.ToLower(out), "not measured") {
				t.Fatalf("format %s should render nil efficacy as 'not measured':\n%s", fm, out)
			}
			if fm == "json" && !strings.Contains(out, `"efficacy": null`) {
				t.Fatalf("json should emit null efficacy:\n%s", out)
			}
		}
	}
}
