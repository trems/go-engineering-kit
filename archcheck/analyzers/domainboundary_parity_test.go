package analyzers_test

import (
	"go/ast"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/trems/go-engineering-kit/archcheck"
	"github.com/trems/go-engineering-kit/archcheck/analyzers"
)

// TestDomainBoundaryMatchesSharedEvaluator verifies that the live
// DomainBoundary analyzer and archcheck.LoadBoundaryEvaluator agree on every
// import across all positive and negative analysistest fixtures.
func TestDomainBoundaryMatchesSharedEvaluator(t *testing.T) {
	cases := []struct {
		name     string
		cfgName  string
		patterns []string
	}{
		{
			name:    "base positive and negative fixtures",
			cfgName: "base.yaml",
			patterns: []string{
				"example.com/fixture/layered/internal/domain",
				"example.com/fixture/layered/internal/domain/sub",
				"example.com/fixture/db/nonstandard/pkg/core",
				"example.com/fixture/db/nonstandard/adapters/pg",
				"example.com/fixture/domain/taggeddb",
				"example.com/fixture/domain/genskipped",
				"example.com/fixture/excluded/domain",
			},
		},
		{
			name:    "include generated files",
			cfgName: "include_generated.yaml",
			patterns: []string{
				"example.com/fixture/domain/gendb",
			},
		},
		{
			name:    "per boundary severity tiers",
			cfgName: "severity_boundaries.yaml",
			patterns: []string{
				"example.com/fixture/features/severity_boundary/domain",
			},
		},
		{
			name:    "ignore tests per boundary",
			cfgName: "ignore_tests_boundary.yaml",
			patterns: []string{
				"example.com/fixture/features/boundaryneg/domain",
			},
		},
		{
			name:    "exclude tests globally",
			cfgName: "exclude_tests.yaml",
			patterns: []string{
				"example.com/fixture/features/boundaryneg/domain",
			},
		},
		{
			name:    "overlapping boundaries soft first",
			cfgName: "boundary_soft_first.yaml",
			patterns: []string{
				"example.com/fixture/features/multi_boundary/domain",
				"example.com/fixture/features/multi_boundary/clean",
			},
		},
		{
			name:    "overlapping boundaries hard first",
			cfgName: "boundary_hard_first.yaml",
			patterns: []string{
				"example.com/fixture/features/multi_boundary/domain",
				"example.com/fixture/features/multi_boundary/clean",
			},
		},
		{
			name:    "overlapping mixed off allow ignore_tests",
			cfgName: "boundary_mixed.yaml",
			patterns: []string{
				"example.com/fixture/features/multi_boundary/mixed",
				"example.com/fixture/features/multi_boundary/clean",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfgPath, err := filepath.Abs(filepath.Join(analysistest.TestData(), "configs", tc.cfgName))
			if err != nil {
				t.Fatal(err)
			}
			eval, err := archcheck.LoadBoundaryEvaluator(cfgPath)
			if err != nil {
				t.Fatalf("LoadBoundaryEvaluator(%s): %v", tc.cfgName, err)
			}

			results := runWithConfig(t, analyzers.DomainBoundary, tc.cfgName, tc.patterns...)
			if len(results) == 0 {
				t.Fatal("analysistest returned no results")
			}

			for _, res := range results {
				pass := res.Pass
				pkgPath := pass.Pkg.Path()

				// Collect actual [ARCH004] boundary diagnostics (excluding package_layout).
				actual := map[string]int{}
				for _, d := range res.Diagnostics {
					if !strings.HasPrefix(d.Message, "[ARCH004]") || strings.Contains(d.Message, "domainboundary (unlisted-package):") {
						continue
					}
					pos := pass.Fset.Position(d.Pos)
					idx := strings.Index(d.Message, "domainboundary (")
					if idx < 0 {
						t.Fatalf("unexpected ARCH004 diagnostic format: %s", d.Message)
					}
					rest := d.Message[idx+len("domainboundary ("):]
					end := strings.Index(rest, "):")
					if end < 0 {
						t.Fatalf("unexpected ARCH004 diagnostic format: %s", d.Message)
					}
					bName := rest[:end]
					sev := "blocking"
					if strings.HasPrefix(d.Message, "[ARCH004] [advisory] ") {
						sev = "advisory"
					} else if strings.HasPrefix(d.Message, "[ARCH004] [audit] ") {
						sev = "audit"
					}
					key := filepath.ToSlash(pos.Filename) + "|" + strconv.Itoa(pos.Line) + "|" + bName + "|" + sev
					actual[key]++
				}

				expected := map[string]int{}
				for _, file := range pass.Files {
					filename := pass.Fset.Position(file.Pos()).Filename
					generated := ast.IsGenerated(file)
					for _, spec := range file.Imports {
						imp, unqErr := strconv.Unquote(spec.Path.Value)
						if unqErr != nil {
							continue
						}
						dec := eval.EvaluateImport(archcheck.BoundaryImportInput{
							FromPackage:  pkgPath,
							Filename:     filename,
							Generated:    generated,
							TargetImport: imp,
						})
						line := pass.Fset.Position(spec.Path.Pos()).Line
						for _, v := range dec.Violations {
							key := filepath.ToSlash(filename) + "|" + strconv.Itoa(line) + "|" + v.Boundary + "|" + v.Severity
							expected[key]++
						}
					}
				}

				if len(actual) != len(expected) {
					t.Fatalf("pkg %s diagnostic count mismatch:\n  actual=%v\nexpected=%v", pkgPath, actual, expected)
				}
				for k, wantCount := range expected {
					if actual[k] != wantCount {
						t.Fatalf("pkg %s mismatch at %s: actual=%d expected=%d", pkgPath, k, actual[k], wantCount)
					}
				}
			}
		})
	}
}
