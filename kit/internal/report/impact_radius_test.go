package report

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestImpactRadiusRenderOrderingTiesCapAndImmutability(t *testing.T) {
	// 12 packages in canonical (module, package) order, NOT sorted by radius.
	pkgs := []PackageMetricsDelta{
		{
			Package: "alpha", Module: ".", Status: "modified",
			Before:       PackageMetricsValues{InternalFanIn: 1},
			After:        PackageMetricsValues{InternalFanIn: 2, ExportedSymbols: 5},
			Delta:        PackageMetricsValues{ExportedSymbols: 2},
			ImpactRadius: &PackageImpactRadiusDelta{Before: &PackageImpactRadius{TransitiveImporters: 1, DirectImporters: []string{"x"}}, After: &PackageImpactRadius{TransitiveImporters: 2, DirectImporters: []string{"x", "y"}}},
		},
		{
			Package: "deleted-hot", Module: ".", Status: "deleted",
			Before:       PackageMetricsValues{InternalFanIn: 12, ExportedSymbols: 4},
			After:        PackageMetricsValues{InternalFanIn: 0, ExportedSymbols: 0},
			Delta:        PackageMetricsValues{ExportedSymbols: -4},
			ImpactRadius: &PackageImpactRadiusDelta{Before: &PackageImpactRadius{TransitiveImporters: 13, DirectImporters: []string{"d0", "d1", "d2", "d3", "d4", "d5", "d6", "d7", "d8", "d9"}, DirectImportersTruncated: true}, After: nil},
		},
		{
			Package: "tie-a", Module: ".", Status: "modified",
			Before:       PackageMetricsValues{InternalFanIn: 2},
			After:        PackageMetricsValues{InternalFanIn: 3},
			Delta:        PackageMetricsValues{ExportedSymbols: 0},
			ImpactRadius: &PackageImpactRadiusDelta{Before: &PackageImpactRadius{TransitiveImporters: 2, DirectImporters: []string{"p", "q"}}, After: &PackageImpactRadius{TransitiveImporters: 6, DirectImporters: []string{"p", "q", "r"}}},
		},
		{
			Package: "tie-b", Module: ".", Status: "added",
			Before:       PackageMetricsValues{},
			After:        PackageMetricsValues{InternalFanIn: 1, ExportedSymbols: 3},
			Delta:        PackageMetricsValues{ExportedSymbols: 3},
			ImpactRadius: &PackageImpactRadiusDelta{Before: nil, After: &PackageImpactRadius{TransitiveImporters: 6, DirectImporters: []string{"u"}}},
		},
		{
			Package: "zero", Module: ".", Status: "modified",
			Before:       PackageMetricsValues{},
			After:        PackageMetricsValues{},
			Delta:        PackageMetricsValues{},
			ImpactRadius: &PackageImpactRadiusDelta{Before: &PackageImpactRadius{TransitiveImporters: 0, DirectImporters: []string{}}, After: &PackageImpactRadius{TransitiveImporters: 0, DirectImporters: []string{}}},
		},
	}
	for i := 0; i < 6; i++ {
		pkgs = append(pkgs, PackageMetricsDelta{
			Package: fmt.Sprintf("z-%02d", i), Module: "sub", Status: "modified",
			After:        PackageMetricsValues{InternalFanIn: 1},
			ImpactRadius: &PackageImpactRadiusDelta{Before: &PackageImpactRadius{TransitiveImporters: 1, DirectImporters: []string{"c"}}, After: &PackageImpactRadius{TransitiveImporters: 4, DirectImporters: []string{"c"}}},
		})
	}
	// Cross-module tie with tie-a and tie-b (all transitive=6): "." sorts before "sub".
	pkgs = append(pkgs, PackageMetricsDelta{
		Package: "aaa-sub", Module: "sub", Status: "modified",
		After:        PackageMetricsValues{InternalFanIn: 1},
		ImpactRadius: &PackageImpactRadiusDelta{Before: &PackageImpactRadius{TransitiveImporters: 1, DirectImporters: []string{"c"}}, After: &PackageImpactRadius{TransitiveImporters: 6, DirectImporters: []string{"c"}}},
	})

	rep := NewReport("diff", []string{".", "sub"}, nil, nil)
	rep.DesignMetricsDelta = &DesignMetricsDelta{Packages: pkgs}

	// Snapshot before rendering to prove zero slice mutation.
	snapBytes, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	var beforeSnap Report
	if err := json.Unmarshal(snapBytes, &beforeSnap); err != nil {
		t.Fatal(err)
	}

	// JSON preserves canonical order (alpha before deleted-hot before tie-a ...).
	js, err := RenderJSON(rep)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Index(js, `"alpha"`) > strings.Index(js, `"deleted-hot"`) {
		t.Errorf("JSON must preserve input canonical package order:\n%s", js)
	}

	// Check all four human/agent renderers.
	outputs := map[string]string{
		"text":     RenderText(rep),
		"markdown": RenderMarkdown(rep),
		"summary":  RenderSummary(rep),
		"agent":    RenderAgent(rep),
	}
	for name, out := range outputs {
		idxDel := strings.Index(out, "deleted-hot")
		idxTieA := strings.Index(out, "tie-a")
		idxTieB := strings.Index(out, "tie-b")
		idxSubTie := strings.Index(out, "aaa-sub")
		if idxDel < 0 || idxTieA < 0 || idxTieB < 0 || idxSubTie < 0 {
			t.Fatalf("%s missing top packages:\n%s", name, out)
		}
		if name != "text" && name != "markdown" {
			// summary and agent only print the impact triage order, so check directly.
			if idxDel >= idxTieA || idxTieA >= idxTieB || idxTieB >= idxSubTie {
				t.Errorf("%s triage order wrong (del=%d tieA=%d tieB=%d subTie=%d):\n%s", name, idxDel, idxTieA, idxTieB, idxSubTie, out)
			}
		} else {
			// text/markdown have full delta table first, then compact impact section; check last occurrences.
			liDel := strings.LastIndex(out, "deleted-hot")
			liTieA := strings.LastIndex(out, "tie-a")
			liTieB := strings.LastIndex(out, "tie-b")
			liSubTie := strings.LastIndex(out, "aaa-sub")
			if liDel >= liTieA || liTieA >= liTieB || liTieB >= liSubTie {
				t.Errorf("%s impact section order wrong (del=%d tieA=%d tieB=%d subTie=%d):\n%s", name, liDel, liTieA, liTieB, liSubTie, out)
			}
		}
		// Deleted package must label baseline/before side, signed exported delta, exact direct truncation (+2 omitted), and 2 omitted packages.
		low := strings.ToLower(out)
		if !strings.Contains(low, "before") && !strings.Contains(low, "baseline") {
			t.Errorf("%s missing before/baseline label for deleted package:\n%s", name, out)
		}
		if !strings.Contains(out, "-4") || !strings.Contains(out, "+3") {
			t.Errorf("%s missing signed exported_symbols delta (-4 / +3):\n%s", name, out)
		}
		if !strings.Contains(out, "(+2 omitted)") {
			t.Errorf("%s missing exact direct truncation (+2 omitted) for directFanIn=12 with 10 shown:\n%s", name, out)
		}
		if !strings.Contains(low, "impact") {
			t.Errorf("%s missing impact section header:\n%s", name, out)
		}
		// Top-10 cap: only 10 packages in impact section, so 2 packages ("alpha" & "zero" in summary/agent) omitted.
		if !strings.Contains(out, "2 more") && !strings.Contains(out, "+2 more") {
			t.Errorf("%s missing remaining 2 packages indicator:\n%s", name, out)
		}
		if (name == "summary" || name == "agent") && strings.Contains(out, "zero") {
			t.Errorf("%s should cap impact section at 10 packages (zero is #12):\n%s", name, out)
		}
	}

	// Agent must keep STATUS and RULE on lines 1-2.
	agentLines := strings.Split(outputs["agent"], "\n")
	if len(agentLines) < 2 || !strings.HasPrefix(agentLines[0], "STATUS: ") || !strings.HasPrefix(agentLines[1], "RULE: ") {
		t.Errorf("agent header corrupted:\n%s", outputs["agent"])
	}

	// Immutability check.
	afterBytes, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	var afterSnap Report
	if err := json.Unmarshal(afterBytes, &afterSnap); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(beforeSnap, afterSnap) {
		t.Fatalf("rendering mutated report!\nbefore=%s\nafter=%s", snapBytes, afterBytes)
	}
}

func TestImpactRadiusZeroDistinguishedFromUnavailable(t *testing.T) {
	zeroRep := NewReport("diff", []string{"."}, nil, nil)
	zeroRep.DesignMetricsDelta = &DesignMetricsDelta{
		Packages: []PackageMetricsDelta{{
			Package: "solo", Module: ".", Status: "modified",
			Before:       PackageMetricsValues{},
			After:        PackageMetricsValues{},
			Delta:        PackageMetricsValues{},
			ImpactRadius: &PackageImpactRadiusDelta{Before: &PackageImpactRadius{TransitiveImporters: 0, DirectImporters: []string{}}, After: &PackageImpactRadius{TransitiveImporters: 0, DirectImporters: []string{}}},
		}},
	}
	unavailRep := NewReport("diff", []string{"."}, nil, nil)
	unavailRep.DesignMetricsDelta = &DesignMetricsDelta{
		Packages: []PackageMetricsDelta{{
			Package: "solo", Module: ".", Status: "modified",
		}},
	}

	for name, render := range map[string]func(*Report) string{
		"text":     RenderText,
		"markdown": RenderMarkdown,
		"summary":  RenderSummary,
		"agent":    RenderAgent,
	} {
		zOut := render(zeroRep)
		uOut := render(unavailRep)
		if !strings.Contains(strings.ToLower(zOut), "impact") {
			t.Errorf("%s must render impact section for measured zero radius:\n%s", name, zOut)
		}
		if strings.Contains(strings.ToLower(uOut), "impact") {
			t.Errorf("%s must omit impact section when impact_radius is unavailable (nil):\n%s", name, uOut)
		}
	}
}
