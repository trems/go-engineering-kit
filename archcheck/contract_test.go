package archcheck

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestLoadContractValidAndIsolation(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "archcheck.yaml")
	const raw = `version: 1
architecture_summary: "cmd -> service -> domain"
protected_packages:
  - "**/domain"
  - "**/model"
boundaries:
  - name: "domain-no-infra"
    from: ["**/domain"]
    deny_imports: ["**/infra", "database/sql"]
    allow_imports: ["context"]
    ignore_tests: true
    reason: "domain stays pure"
  - name: "service-warn-http"
    from: ["**/service"]
    deny_imports: ["net/http"]
    severity: "advisory"
    ignore_tests: false
    reason: "keep HTTP at transport layer"
`
	if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	got, err := LoadContract(cfgPath)
	if err != nil {
		t.Fatalf("LoadContract: %v", err)
	}

	want := Contract{
		ArchitectureSummary: "cmd -> service -> domain",
		ProtectedPackages:   []string{"**/domain", "**/model"},
		// exclude_generated defaults to true in the archcheck schema.
		ExcludeGenerated: true,
		Boundaries: []ContractBoundary{
			{
				Name:         "domain-no-infra",
				From:         []string{"**/domain"},
				DenyImports:  []string{"**/infra", "database/sql"},
				AllowImports: []string{"context"},
				Severity:     "blocking",
				IgnoreTests:  true,
				Reason:       "domain stays pure",
			},
			{
				Name:        "service-warn-http",
				From:        []string{"**/service"},
				DenyImports: []string{"net/http"},
				Severity:    "advisory",
				IgnoreTests: false,
				Reason:      "keep HTTP at transport layer",
			},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("LoadContract mismatch:\n got: %+v\nwant: %+v", got, want)
	}

	// Mutating returned slices must not corrupt subsequent cached reads.
	got.ProtectedPackages[0] = "MUTATED"
	got.Boundaries[0].Name = "MUTATED"
	got.Boundaries[0].From[0] = "MUTATED"
	got.Boundaries[0].DenyImports[0] = "MUTATED"
	got.Boundaries[0].AllowImports[0] = "MUTATED"

	again, err := LoadContract(cfgPath)
	if err != nil {
		t.Fatalf("second LoadContract: %v", err)
	}
	if !reflect.DeepEqual(again, want) {
		t.Fatalf("cached contract mutated:\n got: %+v\nwant: %+v", again, want)
	}
}

func TestLoadContractRejectsInvalidAndMissing(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.yaml")
	if _, err := LoadContract(missing); err == nil {
		t.Fatal("expected error for missing config")
	}

	unknownKey := filepath.Join(dir, "unknown.yaml")
	if err := os.WriteFile(unknownKey, []byte("version: 1\nunknown_field: true\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	if _, err := LoadContract(unknownKey); err == nil {
		t.Fatal("expected error for unknown YAML key")
	}

	badSummary := filepath.Join(dir, "bad-summary.yaml")
	if err := os.WriteFile(badSummary, []byte("version: 1\narchitecture_summary: 123\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	if _, err := LoadContract(badSummary); err == nil {
		t.Fatal("expected error for non-string architecture_summary")
	}
}
