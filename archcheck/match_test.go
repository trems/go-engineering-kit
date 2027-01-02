package archcheck_test

import (
	"reflect"
	"testing"

	"github.com/trems/go-engineering-kit/archcheck"
)

func TestMatchPattern(t *testing.T) {
	cases := []struct {
		pattern string
		target  string
		want    bool
	}{
		{"**/domain", "example.com/app/internal/domain", true},
		{"**/domain/**", "example.com/app/internal/domain/sub", true},
		{"**/domain", "example.com/app/internal/domain/sub", false},
		{"database/sql", "database/sql", true},
		{"database/sql", "database/sql/driver", true},
		{"database/sql", "database/sqlite", false},
		{"example.com/app/internal/*", "example.com/app/internal/core", true},
		{"example.com/app/internal/*", "example.com/app/internal/core/sub", false},
		{"", "example.com/app/internal/domain", false},
		{"**/domain", "", false},
	}
	for _, tc := range cases {
		if got := archcheck.MatchPattern(tc.pattern, tc.target); got != tc.want {
			t.Errorf("MatchPattern(%q, %q) = %v, want %v", tc.pattern, tc.target, got, tc.want)
		}
	}
}

func TestParseContractValidAndIsolation(t *testing.T) {
	const raw = `version: 1
architecture_summary: "app -> domain"
protected_packages:
  - "**/domain"
boundaries:
  - name: "domain-no-sql"
    from: ["**/domain"]
    deny_imports: ["database/sql"]
    allow_imports: ["context"]
    severity: advisory
    ignore_tests: true
    reason: "keep pure"
`
	got, err := archcheck.ParseContract([]byte(raw))
	if err != nil {
		t.Fatalf("ParseContract: %v", err)
	}
	want := archcheck.Contract{
		ArchitectureSummary: "app -> domain",
		ProtectedPackages:   []string{"**/domain"},
		// exclude_generated defaults to true in the archcheck schema.
		ExcludeGenerated: true,
		Boundaries: []archcheck.ContractBoundary{
			{
				Name:         "domain-no-sql",
				From:         []string{"**/domain"},
				DenyImports:  []string{"database/sql"},
				AllowImports: []string{"context"},
				Severity:     "advisory",
				IgnoreTests:  true,
				Reason:       "keep pure",
			},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseContract mismatch:\n got: %+v\nwant: %+v", got, want)
	}
	got.ProtectedPackages[0] = "MUTATED"
	got.Boundaries[0].From[0] = "MUTATED"

	again, err := archcheck.ParseContract([]byte(raw))
	if err != nil {
		t.Fatalf("second ParseContract: %v", err)
	}
	if !reflect.DeepEqual(again, want) {
		t.Fatalf("mutation leaked: %+v", again)
	}

	if _, err := archcheck.ParseContract([]byte("version: 1\nunknown_key: true\n")); err == nil {
		t.Fatal("expected error for unknown YAML key")
	}
}
