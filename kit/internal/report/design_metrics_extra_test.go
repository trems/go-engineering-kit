package report

import (
	"strings"
	"testing"
)

func TestDesignMetricsMarkdownNoFindingsOrderAndEscape(t *testing.T) {
	rep := NewReport("audit", []string{"."}, nil, nil)
	rep.DesignMetrics = &DesignMetrics{
		Packages: []PackageMetrics{
			{Package: "internal/a|b", Module: ".", Files: 1, ImplLOC: 10, ExportedSymbols: 1, DepthRatio: 10},
		},
		TopFunctions: []FunctionMetric{
			{Module: ".", File: "internal/a|b/f.go", Line: 3, Name: "Run|Fast", Lines: 8},
		},
	}
	md := RenderMarkdown(rep)
	noIdx := strings.Index(md, "No findings.")
	dmIdx := strings.Index(md, "## Design Metrics")
	if noIdx < 0 || dmIdx < 0 {
		t.Fatalf("expected both 'No findings.' and '## Design Metrics':\n%s", md)
	}
	if noIdx > dmIdx {
		t.Errorf("'No findings.' should appear before '## Design Metrics':\n%s", md)
	}
	if !strings.Contains(md, `internal/a\|b`) || !strings.Contains(md, `Run\|Fast`) {
		t.Errorf("expected pipe characters escaped in markdown tables:\n%s", md)
	}
}
