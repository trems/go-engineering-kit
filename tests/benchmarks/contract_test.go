package benchmarks

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/trems/go-engineering-kit/archcheck"
)

func TestFixedMatrixAndNaming(t *testing.T) {
	t.Parallel()

	cases := FixedMatrix()
	if len(cases) != 60 {
		t.Fatalf("FixedMatrix len = %d, want 60", len(cases))
	}

	seen := make(map[string]bool, len(cases))
	var single10OneCount int
	var noneCount int
	var multiCount int

	for _, bc := range cases {
		name := bc.Name()
		if seen[name] {
			t.Fatalf("duplicate benchmark name %q", name)
		}
		seen[name] = true

		parts := strings.Split(name, "/")
		if len(parts) != 4 {
			t.Fatalf("benchmark name %q must have 4 slash-separated segments", name)
		}
		if parts[2] != string(CacheCold) && parts[2] != string(CacheWarm) {
			t.Fatalf("benchmark name %q has invalid cache mode %q", name, parts[2])
		}
		if strings.HasPrefix(name, "single10/one/") {
			single10OneCount++
		}
		if bc.Corpus.Scope == "none" {
			noneCount++
			if bc.Variant.Command != "diff" {
				t.Fatalf("no-change control must only run diff variants, got %q", name)
			}
		}
		if bc.Corpus.ID == "multi100" {
			multiCount++
			if bc.Corpus.Modules != 2 || bc.Corpus.PkgsPerMod != 50 || bc.Corpus.MultiModule != "on" {
				t.Fatalf("unexpected multi100 corpus spec: %+v", bc.Corpus)
			}
		}
	}

	if single10OneCount != 8 {
		t.Fatalf("single10/one cases = %d, want 8 (cold+warm x 4 variants)", single10OneCount)
	}
	if noneCount != 4 {
		t.Fatalf("single-100/none cases = %d, want 4 (cold+warm x 2 diff variants)", noneCount)
	}
	if multiCount != 8 {
		t.Fatalf("multi100 cases = %d, want 8 (cold+warm x 4 variants)", multiCount)
	}

	// Ensure no corpus ID is a substring of another so Go's unanchored per-segment
	// `-bench '^BenchmarkGEK/single10/one/'` selects only the intended corpus.
	idSet := map[string]bool{}
	for _, bc := range cases {
		idSet[bc.Corpus.ID] = true
	}
	ids := make([]string, 0, len(idSet))
	for id := range idSet {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for i, a := range ids {
		for j, b := range ids {
			if i != j && strings.Contains(b, a) {
				t.Fatalf("corpus ID %q is a substring of %q; Go -bench segment matching would over-select", a, b)
			}
		}
	}
}

func TestTouchedCountMatrix(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		pkgsPerMod int
		scope      string
		want       int
	}{
		{name: "single10 one", pkgsPerMod: 10, scope: "one", want: 1},
		{name: "single10 pct10", pkgsPerMod: 10, scope: "pct10", want: 1},
		{name: "single-100 one", pkgsPerMod: 100, scope: "one", want: 1},
		{name: "single-100 pct10", pkgsPerMod: 100, scope: "pct10", want: 10},
		{name: "single-100 none", pkgsPerMod: 100, scope: "none", want: 0},
		{name: "single-1k one", pkgsPerMod: 1000, scope: "one", want: 1},
		{name: "single-1k pct10", pkgsPerMod: 1000, scope: "pct10", want: 100},
		{name: "ceil rounding", pkgsPerMod: 11, scope: "pct10", want: 2},
		{name: "multi100 two-mod", pkgsPerMod: 50, scope: "two-mod", want: 2},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := TouchedCount(tc.pkgsPerMod, tc.scope); got != tc.want {
				t.Fatalf("TouchedCount(%d, %q) = %d, want %d", tc.pkgsPerMod, tc.scope, got, tc.want)
			}
		})
	}
}

func TestCorpusDeterminismAndDAG(t *testing.T) {
	t.Parallel()

	specs := []CorpusSpec{
		{ID: "single10", Scope: "one", Modules: 1, PkgsPerMod: 10},
		{ID: "single-100", Scope: "pct10", Modules: 1, PkgsPerMod: 100},
		{ID: "single-100", Scope: "none", Modules: 1, PkgsPerMod: 100},
		{ID: "multi100", Scope: "two-mod", Modules: 2, PkgsPerMod: 50, MultiModule: "on"},
	}

	for _, spec := range specs {
		t.Run(spec.ID+"/"+spec.Scope, func(t *testing.T) {
			t.Parallel()

			dirA := t.TempDir()
			dirB := t.TempDir()

			fxA, err := WriteCorpusFiles(dirA, spec)
			if err != nil {
				t.Fatalf("WriteCorpusFiles(A): %v", err)
			}
			fxB, err := WriteCorpusFiles(dirB, spec)
			if err != nil {
				t.Fatalf("WriteCorpusFiles(B): %v", err)
			}

			if fxA.BaselineFingerprint == "" || fxA.BaselineFingerprint != fxB.BaselineFingerprint {
				t.Fatalf("baseline fingerprint mismatch: A=%q B=%q", fxA.BaselineFingerprint, fxB.BaselineFingerprint)
			}
			if fxA.TotalPackages != spec.Modules*spec.PkgsPerMod {
				t.Fatalf("TotalPackages = %d, want %d", fxA.TotalPackages, spec.Modules*spec.PkgsPerMod)
			}
			if fxA.TotalFiles <= 0 || fxA.TotalLOC <= 0 {
				t.Fatalf("expected positive file/LOC counts, got files=%d loc=%d", fxA.TotalFiles, fxA.TotalLOC)
			}
			assertTreeBytesEqual(t, dirA, dirB)

			// Verify archcheck.yaml is strictly valid.
			archBytes, err := os.ReadFile(filepath.Join(dirA, "archcheck.yaml"))
			if err != nil {
				t.Fatalf("read archcheck.yaml: %v", err)
			}
			if err := archcheck.ValidateConfig(archBytes); err != nil {
				t.Fatalf("generated archcheck.yaml invalid: %v", err)
			}

			// Verify DAG acyclicity, chain + diamond fan-in, and no cross-module imports.
			assertDAGAndShape(t, fxA, spec)

			// Apply deterministic edits and re-verify byte-identical working trees.
			if err := ApplyCorpusEdits(dirA, spec, fxA); err != nil {
				t.Fatalf("ApplyCorpusEdits(A): %v", err)
			}
			if err := ApplyCorpusEdits(dirB, spec, fxB); err != nil {
				t.Fatalf("ApplyCorpusEdits(B): %v", err)
			}
			if fxA.WorkingFingerprint == "" || fxA.WorkingFingerprint != fxB.WorkingFingerprint {
				t.Fatalf("working fingerprint mismatch: A=%q B=%q", fxA.WorkingFingerprint, fxB.WorkingFingerprint)
			}
			wantTouched := TouchedCount(spec.PkgsPerMod, spec.Scope)
			if len(fxA.TouchedFiles) != wantTouched || fxA.TouchedPackages != wantTouched {
				t.Fatalf("touched files=%d pkgs=%d, want %d", len(fxA.TouchedFiles), fxA.TouchedPackages, wantTouched)
			}
			if wantTouched == 0 && fxA.WorkingFingerprint != fxA.BaselineFingerprint {
				t.Fatalf("no-change control mutated files: base=%q work=%q", fxA.BaselineFingerprint, fxA.WorkingFingerprint)
			}
			if wantTouched > 0 && fxA.WorkingFingerprint == fxA.BaselineFingerprint {
				t.Fatalf("changed corpus did not mutate working tree fingerprint")
			}
			assertTreeBytesEqual(t, dirA, dirB)
		})
	}
}

func TestSingle1000CountsAndEdits(t *testing.T) {
	t.Parallel()

	spec := CorpusSpec{ID: "single-1k", Scope: "pct10", Modules: 1, PkgsPerMod: 1000}
	dir := t.TempDir()
	fx, err := WriteCorpusFiles(dir, spec)
	if err != nil {
		t.Fatalf("WriteCorpusFiles: %v", err)
	}
	if fx.TotalPackages != 1000 {
		t.Fatalf("TotalPackages = %d, want 1000", fx.TotalPackages)
	}
	assertDAGAndShape(t, fx, spec)

	if err := ApplyCorpusEdits(dir, spec, fx); err != nil {
		t.Fatalf("ApplyCorpusEdits: %v", err)
	}
	if len(fx.TouchedFiles) != 100 || fx.TouchedPackages != 100 {
		t.Fatalf("single-1k/pct10 touched files=%d pkgs=%d, want 100", len(fx.TouchedFiles), fx.TouchedPackages)
	}
}

func TestGeneratedFixturesCompileAndGitBaseline(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	specs := []CorpusSpec{
		{ID: "single10", Scope: "one", Modules: 1, PkgsPerMod: 10},
		{ID: "multi100", Scope: "two-mod", Modules: 2, PkgsPerMod: 50, MultiModule: "on"},
	}

	for _, spec := range specs {
		t.Run(spec.ID, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()

			dir := t.TempDir()
			fx, err := SetupGitFixture(ctx, dir, spec)
			if err != nil {
				t.Fatalf("SetupGitFixture: %v", err)
			}
			if len(fx.BaseSHA) < 40 {
				t.Fatalf("expected full git SHA, got %q", fx.BaseSHA)
			}
			if spec.Modules == 1 && fx.GoWork != "off" {
				t.Fatalf("single-module GoWork = %q, want \"off\"", fx.GoWork)
			}
			if spec.Modules == 2 && (fx.GoWork == "" || fx.GoWork == "off") {
				t.Fatalf("multi-module GoWork = %q, want path to go.work", fx.GoWork)
			}

			// Deterministic BaseSHA across two setups of the same spec.
			dir2 := t.TempDir()
			fx2, err := SetupGitFixture(ctx, dir2, spec)
			if err != nil {
				t.Fatalf("SetupGitFixture(2): %v", err)
			}
			if fx.BaseSHA != fx2.BaseSHA {
				t.Fatalf("BaseSHA not deterministic: %q vs %q", fx.BaseSHA, fx2.BaseSHA)
			}

			env := append(os.Environ(), "GOWORK="+fx.GoWork, "GOPROXY=off", "GOSUMDB=off")
			if err := VerifyFixtureCompiles(ctx, fx, env); err != nil {
				t.Fatalf("VerifyFixtureCompiles: %v", err)
			}
		})
	}
}

func TestValidateRunResult(t *testing.T) {
	t.Parallel()

	marshal := func(t *testing.T, v map[string]any) []byte {
		t.Helper()
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("marshal report: %v", err)
		}
		return b
	}

	makeDiffReport := func(checked []string, deltaPkgs int, includeDelta bool, notes []string) map[string]any {
		r := map[string]any{
			"tool":     "gek",
			"command":  "diff",
			"modules":  checked,
			"findings": []any{},
			"summary":  map[string]any{"total": 0},
			"module_plan": map[string]any{
				"discovered": []string{"."},
				"selected":   []string{"."},
				"checked":    checked,
				"skipped":    []any{},
			},
			"tool_stats": map[string]any{
				"golangci-lint": map[string]any{"ran": true, "exit_code": 0},
				"archcheck":     map[string]any{"ran": true, "exit_code": 0},
			},
			"notes": notes,
		}
		if len(checked) == 0 {
			delete(r, "tool_stats")
		}
		if includeDelta {
			pkgs := make([]map[string]any, deltaPkgs)
			for i := range pkgs {
				pkgs[i] = map[string]any{"package": "pkg", "module": "."}
			}
			r["design_metrics_delta"] = map[string]any{"packages": pkgs}
		}
		return r
	}

	makeAuditReport := func(checked []string, totalPkgs int, includeMetrics bool, complete bool, notes []string) map[string]any {
		r := map[string]any{
			"tool":     "gek",
			"command":  "audit",
			"modules":  checked,
			"findings": []any{},
			"summary":  map[string]any{"total": 0},
			"complete": complete,
			"module_plan": map[string]any{
				"discovered": checked,
				"selected":   checked,
				"checked":    checked,
				"skipped":    []any{},
			},
			"tool_stats": map[string]any{
				"golangci-lint": map[string]any{"ran": true, "exit_code": 0},
				"archcheck":     map[string]any{"ran": true, "exit_code": 0},
			},
			"notes": notes,
		}
		if includeMetrics {
			pkgs := make([]map[string]any, totalPkgs)
			for i := range pkgs {
				pkgs[i] = map[string]any{"package": "pkg", "module": "."}
			}
			r["design_metrics"] = map[string]any{"packages": pkgs, "top_functions": []any{}}
		}
		return r
	}

	diffOff := CommandVariant{ID: "diff-off", Command: "diff", DesignMetrics: false}
	diffOn := CommandVariant{ID: "diff-on", Command: "diff", DesignMetrics: true}
	auditOff := CommandVariant{ID: "audit-off", Command: "audit", DesignMetrics: false}
	auditOn := CommandVariant{ID: "audit-on", Command: "audit", DesignMetrics: true}

	tests := []struct {
		name    string
		expect  ValidationExpect
		wantErr string
	}{
		{
			name: "valid diff-off",
			expect: ValidationExpect{
				Variant:         diffOff,
				ExitCode:        0,
				Stdout:          marshal(t, makeDiffReport([]string{"."}, 0, false, nil)),
				ExpectedModules: []string{"."},
			},
		},
		{
			name: "valid diff-on",
			expect: ValidationExpect{
				Variant:         diffOn,
				ExitCode:        0,
				Stdout:          marshal(t, makeDiffReport([]string{"."}, 1, true, nil)),
				ExpectedModules: []string{"."},
				ExpectedPkgs:    1,
			},
		},
		{
			name: "valid no-change diff-off",
			expect: ValidationExpect{
				Variant:         diffOff,
				ExitCode:        0,
				Stdout:          marshal(t, makeDiffReport([]string{}, 0, false, []string{"no changed Go files since baseline: nothing to check"})),
				ExpectedModules: []string{},
				RequireNoChange: true,
			},
		},
		{
			name: "valid no-change diff-on",
			expect: ValidationExpect{
				Variant:         diffOn,
				ExitCode:        0,
				Stdout:          marshal(t, makeDiffReport([]string{}, 0, true, []string{"no changed Go files since baseline: nothing to check"})),
				ExpectedModules: []string{},
				ExpectedPkgs:    0,
				RequireNoChange: true,
			},
		},
		{
			name: "valid audit-off",
			expect: ValidationExpect{
				Variant:         auditOff,
				ExitCode:        0,
				Stdout:          marshal(t, makeAuditReport([]string{"moda", "modb"}, 0, false, true, nil)),
				ExpectedModules: []string{"modb", "moda"},
			},
		},
		{
			name: "valid audit-on",
			expect: ValidationExpect{
				Variant:         auditOn,
				ExitCode:        0,
				Stdout:          marshal(t, makeAuditReport([]string{"."}, 10, true, true, nil)),
				ExpectedModules: []string{"."},
				ExpectedPkgs:    10,
			},
		},
		{
			name: "reject timeout",
			expect: ValidationExpect{
				Variant:         diffOff,
				ExitCode:        0,
				TimedOut:        true,
				Stdout:          marshal(t, makeDiffReport([]string{"."}, 0, false, nil)),
				ExpectedModules: []string{"."},
			},
			wantErr: "timed out",
		},
		{
			name: "reject non-zero exit",
			expect: ValidationExpect{
				Variant:         diffOff,
				ExitCode:        2,
				Stdout:          marshal(t, makeDiffReport([]string{"."}, 0, false, nil)),
				ExpectedModules: []string{"."},
			},
			wantErr: "exit code",
		},
		{
			name: "reject malformed json",
			expect: ValidationExpect{
				Variant:         diffOff,
				ExitCode:        0,
				Stdout:          []byte("{not-json"),
				ExpectedModules: []string{"."},
			},
			wantErr: "json",
		},
		{
			name: "reject missing diff metrics block",
			expect: ValidationExpect{
				Variant:         diffOn,
				ExitCode:        0,
				Stdout:          marshal(t, makeDiffReport([]string{"."}, 0, false, nil)),
				ExpectedModules: []string{"."},
				ExpectedPkgs:    1,
			},
			wantErr: "design_metrics_delta",
		},
		{
			name: "reject missing audit metrics block",
			expect: ValidationExpect{
				Variant:         auditOn,
				ExitCode:        0,
				Stdout:          marshal(t, makeAuditReport([]string{"."}, 0, false, true, nil)),
				ExpectedModules: []string{"."},
				ExpectedPkgs:    10,
			},
			wantErr: "design_metrics",
		},
		{
			name: "reject unexpected metrics when off",
			expect: ValidationExpect{
				Variant:         auditOff,
				ExitCode:        0,
				Stdout:          marshal(t, makeAuditReport([]string{"."}, 10, true, true, nil)),
				ExpectedModules: []string{"."},
			},
			wantErr: "unexpected",
		},
		{
			name: "reject wrong package count",
			expect: ValidationExpect{
				Variant:         diffOn,
				ExitCode:        0,
				Stdout:          marshal(t, makeDiffReport([]string{"."}, 2, true, nil)),
				ExpectedModules: []string{"."},
				ExpectedPkgs:    1,
			},
			wantErr: "package count",
		},
		{
			name: "reject wrong module coverage",
			expect: ValidationExpect{
				Variant:         auditOff,
				ExitCode:        0,
				Stdout:          marshal(t, makeAuditReport([]string{"moda"}, 0, false, true, nil)),
				ExpectedModules: []string{"moda", "modb"},
			},
			wantErr: "module",
		},
		{
			name: "reject incomplete audit",
			expect: ValidationExpect{
				Variant:         auditOff,
				ExitCode:        0,
				Stdout:          marshal(t, makeAuditReport([]string{"."}, 0, false, false, nil)),
				ExpectedModules: []string{"."},
			},
			wantErr: "complete",
		},
		{
			name: "reject tool error note",
			expect: ValidationExpect{
				Variant:         diffOff,
				ExitCode:        0,
				Stdout:          marshal(t, makeDiffReport([]string{"."}, 0, false, []string{"error: golangci-lint crashed"})),
				ExpectedModules: []string{"."},
			},
			wantErr: "note",
		},
		{
			name: "reject skipped design metrics note",
			expect: ValidationExpect{
				Variant:         diffOn,
				ExitCode:        0,
				Stdout:          marshal(t, makeDiffReport([]string{"."}, 1, true, []string{"design metrics delta skipped: boom"})),
				ExpectedModules: []string{"."},
				ExpectedPkgs:    1,
			},
			wantErr: "note",
		},
		{
			name: "reject non-zero tool_stats exit even when ran is false",
			expect: ValidationExpect{
				Variant:  diffOff,
				ExitCode: 0,
				Stdout: func() []byte {
					r := makeDiffReport([]string{}, 0, false, []string{"no changed Go files since baseline: nothing to check"})
					r["tool_stats"] = map[string]any{"golangci-lint": map[string]any{"ran": false, "exit_code": 3}}
					return marshal(t, r)
				}(),
				ExpectedModules: []string{},
				RequireNoChange: true,
			},
			wantErr: "tool_stats",
		},
		{
			name: "reject non-zero tool_stats exit",
			expect: ValidationExpect{
				Variant:  auditOff,
				ExitCode: 0,
				Stdout: func() []byte {
					r := makeAuditReport([]string{"."}, 0, false, true, nil)
					r["tool_stats"] = map[string]any{"golangci-lint": map[string]any{"ran": true, "exit_code": 3}}
					return marshal(t, r)
				}(),
				ExpectedModules: []string{"."},
			},
			wantErr: "tool_stats",
		},
		{
			name: "reject non-empty modules on no-change control",
			expect: ValidationExpect{
				Variant:  diffOff,
				ExitCode: 0,
				Stdout: func() []byte {
					r := makeDiffReport([]string{}, 0, false, []string{"no changed Go files since baseline: nothing to check"})
					r["modules"] = []string{"."}
					return marshal(t, r)
				}(),
				ExpectedModules: []string{},
				RequireNoChange: true,
			},
			wantErr: "module",
		},
		{
			name: "reject non-empty module_plan.checked on no-change control",
			expect: ValidationExpect{
				Variant:  diffOff,
				ExitCode: 0,
				Stdout: func() []byte {
					r := makeDiffReport([]string{}, 0, false, []string{"no changed Go files since baseline: nothing to check"})
					r["module_plan"] = map[string]any{"discovered": []string{"."}, "selected": []string{"."}, "checked": []string{"."}, "skipped": []any{}}
					return marshal(t, r)
				}(),
				ExpectedModules: []string{},
				RequireNoChange: true,
			},
			wantErr: "checked",
		},
		{
			name: "reject missing delta on no-change diff-on",
			expect: ValidationExpect{
				Variant:         diffOn,
				ExitCode:        0,
				Stdout:          marshal(t, makeDiffReport([]string{}, 0, false, []string{"no changed Go files since baseline: nothing to check"})),
				ExpectedModules: []string{},
				ExpectedPkgs:    0,
				RequireNoChange: true,
			},
			wantErr: "design_metrics_delta",
		},
		{
			name: "reject mismatched module_plan.checked on changed run",
			expect: ValidationExpect{
				Variant:  auditOff,
				ExitCode: 0,
				Stdout: func() []byte {
					r := makeAuditReport([]string{"moda", "modb"}, 0, false, true, nil)
					r["module_plan"] = map[string]any{"discovered": []string{"moda", "modb"}, "selected": []string{"moda", "modb"}, "checked": []string{"moda"}, "skipped": []any{}}
					return marshal(t, r)
				}(),
				ExpectedModules: []string{"moda", "modb"},
			},
			wantErr: "checked",
		},
		{
			name: "reject non-zero summary.total with empty findings",
			expect: ValidationExpect{
				Variant:  diffOff,
				ExitCode: 0,
				Stdout: func() []byte {
					r := makeDiffReport([]string{"."}, 0, false, nil)
					r["summary"] = map[string]any{"total": 5}
					return marshal(t, r)
				}(),
				ExpectedModules: []string{"."},
			},
			wantErr: "summary",
		},
		{
			name: "reject tool_stats ran false on changed run",
			expect: ValidationExpect{
				Variant:  diffOff,
				ExitCode: 0,
				Stdout: func() []byte {
					r := makeDiffReport([]string{"."}, 0, false, nil)
					r["tool_stats"] = map[string]any{
						"golangci-lint": map[string]any{"ran": false, "exit_code": 0},
						"archcheck":     map[string]any{"ran": true, "exit_code": 0},
					}
					return marshal(t, r)
				}(),
				ExpectedModules: []string{"."},
			},
			wantErr: "tool_stats",
		},
		{
			name: "reject missing expected tool_stats on changed run",
			expect: ValidationExpect{
				Variant:  auditOff,
				ExitCode: 0,
				Stdout: func() []byte {
					r := makeAuditReport([]string{"."}, 0, false, true, nil)
					r["tool_stats"] = map[string]any{
						"golangci-lint": map[string]any{"ran": true, "exit_code": 0},
					}
					return marshal(t, r)
				}(),
				ExpectedModules: []string{"."},
			},
			wantErr: "tool_stats",
		},
		{
			name: "reject unexpected alternate design_metrics on diff-off",
			expect: ValidationExpect{
				Variant:  diffOff,
				ExitCode: 0,
				Stdout: func() []byte {
					r := makeDiffReport([]string{"."}, 0, false, nil)
					r["design_metrics"] = map[string]any{"packages": []any{}, "top_functions": []any{}}
					return marshal(t, r)
				}(),
				ExpectedModules: []string{"."},
			},
			wantErr: "unexpected",
		},
		{
			name: "reject unexpected alternate design_metrics on diff-on",
			expect: ValidationExpect{
				Variant:  diffOn,
				ExitCode: 0,
				Stdout: func() []byte {
					r := makeDiffReport([]string{"."}, 1, true, nil)
					r["design_metrics"] = map[string]any{"packages": []any{}, "top_functions": []any{}}
					return marshal(t, r)
				}(),
				ExpectedModules: []string{"."},
				ExpectedPkgs:    1,
			},
			wantErr: "unexpected",
		},
		{
			name: "reject unexpected alternate design_metrics_delta on audit-off",
			expect: ValidationExpect{
				Variant:  auditOff,
				ExitCode: 0,
				Stdout: func() []byte {
					r := makeAuditReport([]string{"."}, 0, false, true, nil)
					r["design_metrics_delta"] = map[string]any{"packages": []any{}}
					return marshal(t, r)
				}(),
				ExpectedModules: []string{"."},
			},
			wantErr: "unexpected",
		},
		{
			name: "reject unexpected alternate design_metrics_delta on audit-on",
			expect: ValidationExpect{
				Variant:  auditOn,
				ExitCode: 0,
				Stdout: func() []byte {
					r := makeAuditReport([]string{"."}, 10, true, true, nil)
					r["design_metrics_delta"] = map[string]any{"packages": []any{}}
					return marshal(t, r)
				}(),
				ExpectedModules: []string{"."},
				ExpectedPkgs:    10,
			},
			wantErr: "unexpected",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := ValidateRunResult(tc.expect)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(strings.ToLower(err.Error()), tc.wantErr) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.wantErr)
			}
		})
	}
}

func TestIsolatedCacheEnvSeparation(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	envA, err := NewIsolatedCacheEnv(base, "cold-1", "off", "/tmp/prewarmed-gomodcache")
	if err != nil {
		t.Fatalf("NewIsolatedCacheEnv(A): %v", err)
	}
	envB, err := NewIsolatedCacheEnv(base, "cold-2", "off", "/tmp/prewarmed-gomodcache")
	if err != nil {
		t.Fatalf("NewIsolatedCacheEnv(B): %v", err)
	}

	if envA.GoCache == envB.GoCache || envA.LintCache == envB.LintCache {
		t.Fatalf("isolated cache dirs collided: A=%+v B=%+v", envA, envB)
	}
	for _, dir := range []string{envA.GoCache, envA.LintCache, envB.GoCache, envB.LintCache} {
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			t.Fatalf("cache dir %q missing or not dir: %v", dir, err)
		}
	}

	raw := envA.Environ([]string{"PATH=/usr/bin", "GOCACHE=/ambient/gocache", "GOPROXY=https://proxy.golang.org", "GOWORK=/ambient/go.work"})
	kv := envMap(raw)
	if kv["GOCACHE"] != envA.GoCache {
		t.Fatalf("GOCACHE = %q, want %q", kv["GOCACHE"], envA.GoCache)
	}
	if kv["GOLANGCI_LINT_CACHE"] != envA.LintCache {
		t.Fatalf("GOLANGCI_LINT_CACHE = %q, want %q", kv["GOLANGCI_LINT_CACHE"], envA.LintCache)
	}
	if kv["GOMODCACHE"] != "/tmp/prewarmed-gomodcache" {
		t.Fatalf("GOMODCACHE = %q, want /tmp/prewarmed-gomodcache", kv["GOMODCACHE"])
	}
	if kv["GOWORK"] != "off" {
		t.Fatalf("GOWORK = %q, want off", kv["GOWORK"])
	}
	if kv["GOPROXY"] != "off" || kv["GOSUMDB"] != "off" {
		t.Fatalf("expected offline GOPROXY=off GOSUMDB=off, got GOPROXY=%q GOSUMDB=%q", kv["GOPROXY"], kv["GOSUMDB"])
	}
	if countEnvKey(raw, "GOCACHE") != 1 || countEnvKey(raw, "GOPROXY") != 1 || countEnvKey(raw, "GOWORK") != 1 {
		t.Fatalf("expected deduplicated env entries, got %v", raw)
	}
}

func TestResolveToolchainFailsActionably(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	if _, err := ResolveToolchain(ctx, ""); err == nil || !strings.Contains(err.Error(), "GEK_BENCH_BIN") {
		t.Fatalf("expected actionable GEK_BENCH_BIN error for empty path, got %v", err)
	}
	if _, err := ResolveToolchain(ctx, "relative/gek"); err == nil || !strings.Contains(err.Error(), "absolute") {
		t.Fatalf("expected actionable absolute-path error, got %v", err)
	}
	if _, err := ResolveToolchain(ctx, filepath.Join(t.TempDir(), "missing-gek")); err == nil || !strings.Contains(err.Error(), "GEK_BENCH_BIN") {
		t.Fatalf("expected actionable missing-binary error, got %v", err)
	}
	dirPath := t.TempDir()
	if _, err := ResolveToolchain(ctx, dirPath); err == nil || strings.Contains(err.Error(), "%!w") || !strings.Contains(err.Error(), "GEK_BENCH_BIN") {
		t.Fatalf("expected clean actionable directory error without %%!w, got %v", err)
	}
	nonExec := filepath.Join(t.TempDir(), "gek-nonexec")
	if err := os.WriteFile(nonExec, []byte("#!/bin/sh\nexit 0\n"), 0o644); err != nil {
		t.Fatalf("write non-exec file: %v", err)
	}
	if _, err := ResolveToolchain(ctx, nonExec); err == nil || !strings.Contains(strings.ToLower(err.Error()), "executable") {
		t.Fatalf("expected actionable executable-bit error, got %v", err)
	}
}

func TestBenchMetadataJSONContract(t *testing.T) {
	t.Parallel()

	meta := BenchMetadata{
		Case:                "single10/one/cold/diff-off",
		CorpusID:            "single10",
		Scope:               "one",
		Shape:               "chain+diamond-fanin",
		CacheMode:           "cold",
		Variant:             "diff-off",
		Command:             []string{"diff", "--dir", "/tmp/fx", "--base", "abc", "--profile", "minimal", "--format", "json"},
		Profile:             "minimal",
		Modules:             1,
		PackagesPerModule:   10,
		TotalPackages:       10,
		TotalFiles:          22,
		TotalLOC:            200,
		TouchedFiles:        1,
		TouchedPackages:     1,
		BaselineSHA:         "0123456789abcdef0123456789abcdef01234567",
		BaselineFingerprint: "base-fp",
		WorkingFingerprint:  "work-fp",
		GekVersion:          "dev",
		GekCommit:           "unknown",
		GoVersion:           "go1.27.4",
		GolangciLintVersion: "2.16.0",
		GitVersion:          "2.56.1",
		GOOS:                "darwin",
		GOARCH:              "arm64",
		CPUCount:            8,
		CPUModel:            "unavailable",
		CacheDefinition:     "fresh isolated GOCACHE and GOLANGCI_LINT_CACHE per iteration",
		GoModCachePolicy:    "prewarmed local GOMODCACHE; GOPROXY=off; GOSUMDB=off",
		GoWork:              "off",
		EnvOverrides:        map[string]string{"GOPROXY": "off", "GOSUMDB": "off"},
		Repetitions:         5,
	}

	b, err := json.Marshal(meta)
	if err != nil {
		t.Fatalf("marshal metadata: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("unmarshal metadata: %v", err)
	}
	for _, key := range []string{
		"case", "corpus_id", "scope", "shape", "cache_mode", "variant", "command",
		"profile", "modules", "packages_per_module", "total_packages", "total_files",
		"total_loc", "touched_files", "touched_packages", "baseline_sha",
		"baseline_fingerprint", "working_fingerprint", "gek_version", "gek_commit",
		"go_version", "golangci_lint_version", "git_version", "goos", "goarch",
		"cpu_count", "cpu_model", "cache_definition", "gomodcache_policy",
		"gowork", "env_overrides", "repetitions",
	} {
		if _, ok := got[key]; !ok {
			t.Fatalf("metadata JSON missing required key %q", key)
		}
	}
	if got["cpu_model"] != "unavailable" {
		t.Fatalf("cpu_model = %v, want explicit \"unavailable\"", got["cpu_model"])
	}
}

func assertTreeBytesEqual(t *testing.T, dirA, dirB string) {
	t.Helper()
	filesA := collectFiles(t, dirA)
	filesB := collectFiles(t, dirB)
	if !slices.Equal(filesA, filesB) {
		t.Fatalf("file lists differ: A=%v B=%v", filesA, filesB)
	}
	for _, rel := range filesA {
		ba, err := os.ReadFile(filepath.Join(dirA, rel))
		if err != nil {
			t.Fatalf("read A/%s: %v", rel, err)
		}
		bb, err := os.ReadFile(filepath.Join(dirB, rel))
		if err != nil {
			t.Fatalf("read B/%s: %v", rel, err)
		}
		if string(ba) != string(bb) {
			t.Fatalf("file %s differs bytewise between runs", rel)
		}
	}
}

func collectFiles(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
	slices.Sort(out)
	return out
}

func assertDAGAndShape(t *testing.T, fx *Fixture, spec CorpusSpec) {
	t.Helper()
	if len(fx.Edges) != spec.Modules*spec.PkgsPerMod {
		t.Fatalf("Edges count = %d, want %d", len(fx.Edges), spec.Modules*spec.PkgsPerMod)
	}

	// Verify no cycles via 3-color DFS and count diamond fan-in nodes (>=2 imports).
	color := make(map[string]int, len(fx.Edges))
	fanInNodes := 0
	var visit func(node string)
	visit = func(node string) {
		color[node] = 1
		deps := fx.Edges[node]
		if len(deps) >= 2 {
			fanInNodes++
		}
		modPrefix := modulePrefixOf(node, spec.Modules)
		for _, dep := range deps {
			if _, ok := fx.Edges[dep]; !ok {
				t.Fatalf("edge %q -> unknown package %q", node, dep)
			}
			if spec.Modules > 1 && modulePrefixOf(dep, spec.Modules) != modPrefix {
				t.Fatalf("cross-module import forbidden: %q -> %q", node, dep)
			}
			switch color[dep] {
			case 1:
				t.Fatalf("cycle detected involving %q -> %q", node, dep)
			case 0:
				visit(dep)
			}
		}
		color[node] = 2
	}
	for node := range fx.Edges {
		if color[node] == 0 {
			visit(node)
		}
	}
	if fanInNodes == 0 {
		t.Fatalf("expected repeated diamond/fan-in shape with nodes having >=2 internal imports, got 0")
	}
}

func modulePrefixOf(pkg string, mods int) string {
	if mods <= 1 {
		return "."
	}
	if idx := strings.IndexByte(pkg, '/'); idx >= 0 {
		return pkg[:idx]
	}
	return pkg
}

func envMap(env []string) map[string]string {
	m := make(map[string]string, len(env))
	for _, entry := range env {
		if k, v, ok := strings.Cut(entry, "="); ok {
			m[k] = v
		}
	}
	return m
}

func countEnvKey(env []string, key string) int {
	prefix := key + "="
	n := 0
	for _, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			n++
		}
	}
	return n
}
