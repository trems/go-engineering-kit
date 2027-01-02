package archcheck_test

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/trems/go-engineering-kit/archcheck"
)

func TestBoundaryEvaluatorTable(t *testing.T) {
	const cfgYAML = `version: 1
exclude_generated: true
exclude_tests: false
exclude_paths:
  - "**/excluded/**"
  - "skip_me.go"
  - "example.com/app/ignoredpkg"
boundaries:
  - name: "domain-no-infra"
    from: ["**/domain", "**/domain/**"]
    deny_imports: ["database/sql", "**/infra", "**/infra/**"]
    allow_imports: ["**/infra/contracts"]
    severity: blocking
    ignore_tests: false
    reason: "domain must stay pure"
  - name: "domain-audit-sql"
    from: ["example.com/app/internal/domain"]
    deny_imports: ["database/sql", "**/infra/contracts"]
    severity: audit
    ignore_tests: true
  - name: "disabled-rule"
    from: ["**/domain", "**/other"]
    deny_imports: ["net/http"]
    severity: off
    reason: "disabled"
  - name: "tests-only-ignored"
    from: ["**/testignored"]
    deny_imports: ["net/http"]
    severity: advisory
    ignore_tests: true
    reason: "no http in prod"
`

	eval, err := archcheck.ParseBoundaryEvaluator([]byte(cfgYAML))
	if err != nil {
		t.Fatalf("ParseBoundaryEvaluator: %v", err)
	}

	cases := []struct {
		name string
		in   archcheck.BoundaryImportInput
		want archcheck.BoundaryDecision
	}{
		{
			name: "no applicable boundary",
			in: archcheck.BoundaryImportInput{
				FromPackage:  "example.com/app/internal/transport",
				Filename:     "/repo/internal/transport/http.go",
				TargetImport: "database/sql",
			},
			want: archcheck.BoundaryDecision{
				Status: archcheck.BoundaryStatusNoApplicable,
			},
		},
		{
			name: "only off boundary matches from",
			in: archcheck.BoundaryImportInput{
				FromPackage:  "example.com/app/internal/other",
				Filename:     "/repo/internal/other/x.go",
				TargetImport: "net/http",
			},
			want: archcheck.BoundaryDecision{
				Status: archcheck.BoundaryStatusNoApplicable,
			},
		},
		{
			name: "overlapping rules report all violations in config order with default reason",
			in: archcheck.BoundaryImportInput{
				FromPackage:  "example.com/app/internal/domain",
				Filename:     "/repo/internal/domain/order.go",
				TargetImport: "database/sql/driver",
			},
			want: archcheck.BoundaryDecision{
				Status:               archcheck.BoundaryStatusDenied,
				ApplicableBoundaries: []string{"domain-no-infra", "domain-audit-sql"},
				Violations: []archcheck.BoundaryViolation{
					{
						Boundary: "domain-no-infra",
						Severity: "blocking",
						Reason:   "domain must stay pure",
					},
					{
						Boundary: "domain-audit-sql",
						Severity: "audit",
						Reason:   "denied by configured import boundary",
					},
				},
			},
		},
		{
			name: "segment prefix does not match sibling package",
			in: archcheck.BoundaryImportInput{
				FromPackage:  "example.com/app/internal/domain",
				Filename:     "/repo/internal/domain/order.go",
				TargetImport: "database/sqlite",
			},
			want: archcheck.BoundaryDecision{
				Status:               archcheck.BoundaryStatusAllowed,
				ApplicableBoundaries: []string{"domain-no-infra", "domain-audit-sql"},
			},
		},
		{
			name: "allow_imports exempts only its own boundary while overlapping boundary still denies",
			in: archcheck.BoundaryImportInput{
				FromPackage:  "example.com/app/internal/domain",
				Filename:     "/repo/internal/domain/order.go",
				TargetImport: "example.com/app/internal/infra/contracts",
			},
			want: archcheck.BoundaryDecision{
				Status:               archcheck.BoundaryStatusDenied,
				ApplicableBoundaries: []string{"domain-no-infra", "domain-audit-sql"},
				ExemptedBy:           []string{"domain-no-infra"},
				Violations: []archcheck.BoundaryViolation{
					{
						Boundary: "domain-audit-sql",
						Severity: "audit",
						Reason:   "denied by configured import boundary",
					},
				},
			},
		},
		{
			name: "literal from retains segment-prefix match on subpackage",
			in: archcheck.BoundaryImportInput{
				FromPackage:  "example.com/app/internal/domain/sub",
				Filename:     "/repo/internal/domain/sub/x.go",
				TargetImport: "example.com/app/internal/infra/contracts",
			},
			want: archcheck.BoundaryDecision{
				Status:               archcheck.BoundaryStatusDenied,
				ApplicableBoundaries: []string{"domain-no-infra", "domain-audit-sql"},
				ExemptedBy:           []string{"domain-no-infra"},
				Violations: []archcheck.BoundaryViolation{
					{
						Boundary: "domain-audit-sql",
						Severity: "audit",
						Reason:   "denied by configured import boundary",
					},
				},
			},
		},
		{
			name: "allow_imports exempts sole matching boundary -> allowed",
			in: archcheck.BoundaryImportInput{
				FromPackage:  "example.com/other/domain",
				Filename:     "/repo/other/domain/x.go",
				TargetImport: "example.com/app/internal/infra/contracts",
			},
			want: archcheck.BoundaryDecision{
				Status:               archcheck.BoundaryStatusAllowed,
				ApplicableBoundaries: []string{"domain-no-infra"},
				ExemptedBy:           []string{"domain-no-infra"},
			},
		},
		{
			name: "per-rule ignore_tests skips only that rule for _test.go",
			in: archcheck.BoundaryImportInput{
				FromPackage:  "example.com/app/internal/domain",
				Filename:     "/repo/internal/domain/order_test.go",
				TargetImport: "database/sql",
			},
			want: archcheck.BoundaryDecision{
				Status:               archcheck.BoundaryStatusDenied,
				ApplicableBoundaries: []string{"domain-no-infra"},
				Violations: []archcheck.BoundaryViolation{
					{
						Boundary: "domain-no-infra",
						Severity: "blocking",
						Reason:   "domain must stay pure",
					},
				},
			},
		},
		{
			name: "all matching rules ignore_tests -> skipped for _test.go",
			in: archcheck.BoundaryImportInput{
				FromPackage:  "example.com/app/internal/testignored",
				Filename:     "/repo/internal/testignored/foo_test.go",
				TargetImport: "net/http",
			},
			want: archcheck.BoundaryDecision{
				Status: archcheck.BoundaryStatusSkipped,
			},
		},
		{
			name: "generated file skipped when exclude_generated is true",
			in: archcheck.BoundaryImportInput{
				FromPackage:  "example.com/app/internal/domain",
				Filename:     "/repo/internal/domain/gen.go",
				Generated:    true,
				TargetImport: "database/sql",
			},
			want: archcheck.BoundaryDecision{
				Status: archcheck.BoundaryStatusSkipped,
			},
		},
		{
			name: "exclude_paths by path glob",
			in: archcheck.BoundaryImportInput{
				FromPackage:  "example.com/app/internal/domain",
				Filename:     "/repo/internal/excluded/domain/a.go",
				TargetImport: "database/sql",
			},
			want: archcheck.BoundaryDecision{
				Status: archcheck.BoundaryStatusSkipped,
			},
		},
		{
			name: "exclude_paths by basename",
			in: archcheck.BoundaryImportInput{
				FromPackage:  "example.com/app/internal/domain",
				Filename:     "/repo/internal/domain/skip_me.go",
				TargetImport: "database/sql",
			},
			want: archcheck.BoundaryDecision{
				Status: archcheck.BoundaryStatusSkipped,
			},
		},
		{
			name: "exclude_paths by package import path",
			in: archcheck.BoundaryImportInput{
				FromPackage:  "example.com/app/ignoredpkg",
				Filename:     "/repo/ignoredpkg/a.go",
				TargetImport: "database/sql",
			},
			want: archcheck.BoundaryDecision{
				Status: archcheck.BoundaryStatusSkipped,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := eval.EvaluateImport(tc.in)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("EvaluateImport mismatch:\n got: %+v\nwant: %+v", got, tc.want)
			}
		})
	}
}

func TestBoundaryEvaluatorOrderAndGlobalExclusions(t *testing.T) {
	const orderA = `version: 1
exclude_generated: false
exclude_tests: true
boundaries:
  - name: "first"
    from: ["**/domain"]
    deny_imports: ["database/sql"]
    severity: advisory
    reason: "reason A"
  - name: "second"
    from: ["**/domain"]
    deny_imports: ["database/sql"]
    severity: blocking
    reason: "reason B"
`
	const orderB = `version: 1
exclude_generated: false
exclude_tests: true
boundaries:
  - name: "second"
    from: ["**/domain"]
    deny_imports: ["database/sql"]
    severity: blocking
    reason: "reason B"
  - name: "first"
    from: ["**/domain"]
    deny_imports: ["database/sql"]
    severity: advisory
    reason: "reason A"
`
	evalA, err := archcheck.ParseBoundaryEvaluator([]byte(orderA))
	if err != nil {
		t.Fatal(err)
	}
	evalB, err := archcheck.ParseBoundaryEvaluator([]byte(orderB))
	if err != nil {
		t.Fatal(err)
	}

	// Global exclude_tests skips _test.go.
	gotTest := evalA.EvaluateImport(archcheck.BoundaryImportInput{
		FromPackage:  "example.com/app/domain",
		Filename:     "/repo/domain/x_test.go",
		TargetImport: "database/sql",
	})
	if gotTest.Status != archcheck.BoundaryStatusSkipped {
		t.Fatalf("global exclude_tests want skipped, got %+v", gotTest)
	}

	// exclude_generated: false evaluates generated files.
	gotA := evalA.EvaluateImport(archcheck.BoundaryImportInput{
		FromPackage:  "example.com/app/domain",
		Filename:     "/repo/domain/gen.go",
		Generated:    true,
		TargetImport: "database/sql",
	})
	gotB := evalB.EvaluateImport(archcheck.BoundaryImportInput{
		FromPackage:  "example.com/app/domain",
		Filename:     "/repo/domain/gen.go",
		Generated:    true,
		TargetImport: "database/sql",
	})
	if len(gotA.Violations) != 2 || gotA.Violations[0].Boundary != "first" || gotA.Violations[1].Boundary != "second" {
		t.Fatalf("orderA violations = %+v", gotA.Violations)
	}
	if len(gotB.Violations) != 2 || gotB.Violations[0].Boundary != "second" || gotB.Violations[1].Boundary != "first" {
		t.Fatalf("orderB violations = %+v", gotB.Violations)
	}
}

func TestBoundaryEvaluatorIsolationAndNoFilesystemInLoop(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "archcheck.yaml")
	const raw = `version: 1
boundaries:
  - name: "domain-no-sql"
    from: ["**/domain"]
    deny_imports: ["database/sql"]
    allow_imports: ["database/sql/safe"]
    reason: "no sql"
`
	if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	eval, err := archcheck.LoadBoundaryEvaluator(cfgPath)
	if err != nil {
		t.Fatalf("LoadBoundaryEvaluator: %v", err)
	}
	// Remove file after loading: EvaluateImport must not access the filesystem.
	if err := os.Remove(cfgPath); err != nil {
		t.Fatal(err)
	}

	in := archcheck.BoundaryImportInput{
		FromPackage:  "example.com/app/domain",
		Filename:     "/repo/domain/a.go",
		TargetImport: "database/sql",
	}
	first := eval.EvaluateImport(in)
	if first.Status != archcheck.BoundaryStatusDenied || len(first.Violations) != 1 {
		t.Fatalf("first decision = %+v", first)
	}
	// Mutate every returned slice element.
	first.ApplicableBoundaries[0] = "MUTATED"
	first.Violations[0].Boundary = "MUTATED"
	first.Violations[0].Reason = "MUTATED"

	second := eval.EvaluateImport(in)
	if second.Status != archcheck.BoundaryStatusDenied ||
		second.ApplicableBoundaries[0] != "domain-no-sql" ||
		second.Violations[0].Boundary != "domain-no-sql" ||
		second.Violations[0].Reason != "no sql" {
		t.Fatalf("caller mutation leaked into later decision: %+v", second)
	}
}

func TestBoundaryEvaluatorInvalidInputFailsClosed(t *testing.T) {
	if _, err := archcheck.ParseBoundaryEvaluator([]byte("version: 1\nunknown_key: true\n")); err == nil {
		t.Fatal("expected error for unknown key")
	}
	if _, err := archcheck.LoadBoundaryEvaluator(filepath.Join(t.TempDir(), "missing.yaml")); err == nil {
		t.Fatal("expected error for missing config file")
	}
}
