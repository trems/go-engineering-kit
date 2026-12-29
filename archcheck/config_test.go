package archcheck_test

import (
	"strings"
	"testing"

	"github.com/trems/go-engineering-kit/archcheck"
)

func TestValidateConfigValid(t *testing.T) {
	cases := []struct {
		name string
		yaml string
	}{
		{
			name: "minimal",
			yaml: "version: 1\n",
		},
		{
			name: "full",
			yaml: `
version: 1
exclude_generated: true
exclude_tests: true
exclude_paths: ["**/generated/**"]
protected_packages:
  - "**/domain"
  - "**/domain/**"
ctorbypass:
  enabled: true
  severity: advisory
  constructor_prefixes: ["New", "Parse"]
crossconv:
  enabled: true
  severity: audit
  allow_to_basic: false
domainfields:
  enabled: true
  severity: blocking
  dto_marker: "archcheck:dto"
  require_dto_reason: true
passthrough:
  enabled: false
boundaries:
  - name: "domain-no-infra"
    from: ["**/domain"]
    deny_imports: ["database/sql"]
    allow_imports: ["**/contracts"]
    severity: blocking
    reason: "keep domain pure"
architecture_summary: "hexagonal domain core"
`,
		},
		{
			name: "yaml alias",
			yaml: `
version: 1
protected_packages: &dom
  - "**/domain"
ctorbypass:
  enabled: true
  allow_in_paths: *dom
`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := archcheck.ValidateConfig([]byte(tc.yaml)); err != nil {
				t.Fatalf("expected valid config, got error: %v", err)
			}
		})
	}
}

func TestValidateConfigInvalid(t *testing.T) {
	cases := []struct {
		name    string
		yaml    string
		wantSub string
	}{
		{
			name:    "empty",
			yaml:    "",
			wantSub: "empty",
		},
		{
			name:    "whitespace only",
			yaml:    "   \n\t\n",
			wantSub: "empty",
		},
		{
			name:    "malformed yaml",
			yaml:    "version: [unterminated\n",
			wantSub: "yaml",
		},
		{
			name:    "missing version",
			yaml:    "exclude_tests: true\n",
			wantSub: "version",
		},
		{
			name:    "unsupported version",
			yaml:    "version: 2\n",
			wantSub: "version",
		},
		{
			name:    "unknown key",
			yaml:    "version: 1\nunknown_key: true\n",
			wantSub: "unknown_key",
		},
		{
			name:    "invalid glob",
			yaml:    "version: 1\nexclude_paths: [\"[bad\"]\n",
			wantSub: "exclude_paths",
		},
		{
			name:    "multiple documents",
			yaml:    "version: 1\n---\nversion: 1\n",
			wantSub: "multiple YAML documents",
		},
		{
			name:    "non-string architecture_summary",
			yaml:    "version: 1\narchitecture_summary: 42\n",
			wantSub: "architecture_summary",
		},
		{
			name:    "invalid severity",
			yaml:    "version: 1\nctorbypass:\n  enabled: true\n  severity: critical\n",
			wantSub: "severity",
		},
		{
			name:    "boundary missing deny_imports",
			yaml:    "version: 1\nboundaries:\n  - name: b1\n    from: [\"**/domain\"]\n",
			wantSub: "deny_imports",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := archcheck.ValidateConfig([]byte(tc.yaml))
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantSub)
			}
			if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tc.wantSub)) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.wantSub)
			}
		})
	}
}
