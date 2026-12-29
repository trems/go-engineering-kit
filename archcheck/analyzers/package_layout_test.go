package analyzers_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"

	"github.com/trems/go-engineering-kit/archcheck/analyzers"
)

func TestDomainBoundaryPackageLayout(t *testing.T) {
	t.Run("listed root, descendant, exact non-substring, no-import unlisted, mixed, excluded, gen-only", func(t *testing.T) {
		results := runWithConfig(t, analyzers.DomainBoundary, "layout_enabled_empty_boundaries.yaml",
			"example.com/fixture/layout/domain",
			"example.com/fixture/layout/domain/sub",
			"example.com/fixture/layout/exact_only_suffix",
			"example.com/fixture/layout/helpers",
			"example.com/fixture/layout/mixed",
			"example.com/fixture/layout/excluded",
			"example.com/fixture/layout/genonly",
		)
		var helperDiags []analysis.Diagnostic
		for _, res := range results {
			if res.Action != nil && res.Action.Package != nil && res.Action.Package.PkgPath == "example.com/fixture/layout/helpers" {
				helperDiags = append(helperDiags, res.Diagnostics...)
			}
		}
		if len(helperDiags) != 1 {
			t.Fatalf("expected 1 diagnostic for unlisted helpers package, got %d: %+v", len(helperDiags), helperDiags)
		}
		msg := helperDiags[0].Message
		if strings.Contains(msg, "[ARCH004:unlisted-package]") {
			t.Errorf("must not emit literal [ARCH004:unlisted-package] wire prefix: %s", msg)
		}
		for _, want := range []string{
			"[ARCH004] domainboundary (unlisted-package):",
			"example.com/fixture/layout/helpers",
			"Every package must belong to a declared layer.",
			"package_layout",
		} {
			if !strings.Contains(msg, want) {
				t.Errorf("diagnostic missing %q: %s", want, msg)
			}
		}
	})

	t.Run("non-matching boundary does not bypass layout check and empty reason uses default", func(t *testing.T) {
		results := runWithConfig(t, analyzers.DomainBoundary, "layout_enabled_nonmatching_boundary.yaml",
			"example.com/fixture/layout/nonmatching_helpers",
		)
		saw := false
		for _, res := range results {
			for _, d := range res.Diagnostics {
				saw = true
				if !strings.Contains(d.Message, "[ARCH004] domainboundary (unlisted-package):") {
					t.Errorf("unexpected diagnostic format: %s", d.Message)
				}
				if strings.Contains(d.Message, ": ;") {
					t.Errorf("empty reason must fall back to concrete default text: %s", d.Message)
				}
			}
		}
		if !saw {
			t.Fatal("expected diagnostic when no boundary matches")
		}
	})

	t.Run("omitted, disabled, and off stay quiet", func(t *testing.T) {
		for _, cfg := range []string{"base.yaml", "layout_disabled.yaml", "layout_off.yaml"} {
			t.Run(cfg, func(t *testing.T) {
				runWithConfig(t, analyzers.DomainBoundary, cfg,
					"example.com/fixture/layout/quiet",
				)
			})
		}
	})

	t.Run("advisory with normalized architecture_summary and audit", func(t *testing.T) {
		runWithConfig(t, analyzers.DomainBoundary, "layout_advisory_summary.yaml",
			"example.com/fixture/layout/advisory_pkg",
		)
		runWithConfig(t, analyzers.DomainBoundary, "layout_audit.yaml",
			"example.com/fixture/layout/audit_pkg",
		)
	})

	t.Run("min-severity filters package_layout diagnostics", func(t *testing.T) {
		t.Setenv("ARCHCHECK_MIN_SEVERITY", "blocking")
		results := runWithConfig(t, analyzers.DomainBoundary, "layout_audit.yaml",
			"example.com/fixture/layout/quiet",
		)
		for _, res := range results {
			if len(res.Diagnostics) != 0 {
				t.Fatalf("expected audit layout suppressed at min-severity=blocking, got %+v", res.Diagnostics)
			}
		}
		t.Setenv("ARCHCHECK_MIN_SEVERITY", "advisory")
		results = runWithConfig(t, analyzers.DomainBoundary, "layout_audit.yaml",
			"example.com/fixture/layout/quiet",
		)
		for _, res := range results {
			if len(res.Diagnostics) != 0 {
				t.Fatalf("expected audit layout suppressed at min-severity=advisory, got %+v", res.Diagnostics)
			}
		}
	})

	t.Run("per-rule ignore_tests and global exclude_tests stay independent of boundaries", func(t *testing.T) {
		runWithConfig(t, analyzers.DomainBoundary, "layout_ignore_tests.yaml",
			"example.com/fixture/layout/test_only_quiet",
			"example.com/fixture/layout/boundary_vs_layout",
		)
		runWithConfig(t, analyzers.DomainBoundary, "layout_exclude_tests_global.yaml",
			"example.com/fixture/layout/test_only_quiet",
		)
		runWithConfig(t, analyzers.DomainBoundary, "layout_boundary_ignores_tests.yaml",
			"example.com/fixture/layout/test_only_unlisted",
		)
	})

	t.Run("legacy boundary named unlisted-package keeps working when package_layout omitted", func(t *testing.T) {
		runWithConfig(t, analyzers.DomainBoundary, "layout_legacy_unlisted_boundary.yaml",
			"example.com/fixture/layout/legacy_boundary",
		)
	})
}

func TestDomainBoundaryPackageLayoutFileOrderDeterminism(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "archcheck.yaml")
	cfgYAML := `version: 1
exclude_generated: true
package_layout:
  enabled: true
  severity: blocking
  ignore_tests: true
  allowed_packages:
    - "example.com/app/internal/domain"
    - "example.com/app/internal/domain/**"
  reason: "declare new layers explicitly"
boundaries: []
`
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	sources := []struct {
		name string
		src  string
	}{
		{"a_gen.go", "// Code generated by tool. DO NOT EDIT.\n\npackage helpers\n"},
		{"b_ignored_test.go", "package helpers\n"},
		{"c_first.go", "\n// doc comment before package clause\npackage helpers\n"},
		{"d_second.go", "package helpers\n"},
	}
	fset := token.NewFileSet()
	files := make([]*ast.File, 0, len(sources))
	for _, s := range sources {
		full := filepath.Join(dir, s.name)
		f, err := parser.ParseFile(fset, full, s.src, parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}

	permutations := [][]int{
		{0, 1, 2, 3},
		{3, 2, 1, 0},
		{2, 0, 3, 1},
		{1, 3, 0, 2},
	}

	flag := analyzers.DomainBoundary.Flags.Lookup("config")
	if flag == nil {
		t.Fatal("domainboundary missing -config flag")
	}
	prev := flag.Value.String()
	if err := analyzers.DomainBoundary.Flags.Set("config", cfgPath); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = analyzers.DomainBoundary.Flags.Set("config", prev) })

	var wantPos, wantMsg string
	for _, perm := range permutations {
		ordered := make([]*ast.File, len(perm))
		for i, idx := range perm {
			ordered[i] = files[idx]
		}
		var diags []analysis.Diagnostic
		pass := &analysis.Pass{
			Analyzer: analyzers.DomainBoundary,
			Fset:     fset,
			Files:    ordered,
			Pkg:      types.NewPackage("example.com/app/internal/helpers", "helpers"),
			Report:   func(d analysis.Diagnostic) { diags = append(diags, d) },
		}
		if _, err := analyzers.DomainBoundary.Run(pass); err != nil {
			t.Fatalf("perm %v: Run failed: %v", perm, err)
		}
		if len(diags) != 1 {
			t.Fatalf("perm %v: expected 1 diagnostic, got %d: %+v", perm, len(diags), diags)
		}
		pos := fset.Position(diags[0].Pos)
		posStr := filepath.ToSlash(pos.Filename) + ":" + string(rune('0'+pos.Line)) + ":" + string(rune('0'+pos.Column))
		if filepath.Base(pos.Filename) != "c_first.go" || pos.Line != 3 || pos.Column != 1 {
			t.Fatalf("perm %v: expected package clause at c_first.go:3:1, got %s:%d:%d", perm, pos.Filename, pos.Line, pos.Column)
		}
		if wantPos == "" {
			wantPos, wantMsg = posStr, diags[0].Message
		} else if posStr != wantPos || diags[0].Message != wantMsg {
			t.Fatalf("perm %v: got (%s, %q), want (%s, %q)", perm, posStr, diags[0].Message, wantPos, wantMsg)
		}
	}
}
