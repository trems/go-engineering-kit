package archcheck

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	kitassets "github.com/trems/go-engineering-kit"
	"github.com/trems/go-engineering-kit/archcheck/internal/config"
)

// writeContractConfig materializes embedded or literal YAML for LoadContract.
func writeContractConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "archcheck.yaml")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func embeddedContractYAML(t *testing.T, rel string) string {
	t.Helper()
	data, err := kitassets.Assets.ReadFile(rel)
	if err != nil {
		t.Fatalf("read embedded %s: %v", rel, err)
	}
	return string(data)
}

func TestPublicContractEmbeddedArchcheckSchemasValid(t *testing.T) {
	for _, rel := range []string{"templates/archcheck.yaml", "profiles/strict/archcheck.yaml"} {
		t.Run(rel, func(t *testing.T) {
			raw := embeddedContractYAML(t, rel)
			if err := ValidateConfig([]byte(raw)); err != nil {
				t.Fatalf("ValidateConfig: %v", err)
			}
			path := writeContractConfig(t, raw)
			contract, err := LoadContract(path)
			if err != nil {
				t.Fatalf("LoadContract: %v", err)
			}
			if len(contract.Boundaries) == 0 {
				t.Errorf("%s must declare at least one boundary", rel)
			}
			for _, b := range contract.Boundaries {
				switch b.Severity {
				case "blocking", "advisory", "audit", "off":
				default:
					t.Errorf("boundary %q severity %q outside the enum", b.Name, b.Severity)
				}
				if len(b.From) == 0 || len(b.DenyImports) == 0 {
					t.Errorf("boundary %q must declare from and deny_imports", b.Name)
				}
			}
		})
	}
}

func TestPublicContractArchcheckSchemaNegativeControls(t *testing.T) {
	cases := []struct {
		name      string
		yaml      string
		wantInErr string
	}{
		{"unknown key", "version: 1\nbogus_key: true\n", ""},
		{"version string", "version: \"1\"\n", ""},
		{"version 2", "version: 2\n", ""},
		{"version 0", "version: 0\n", ""},
		{"wrong scalar type", "version: 1\nexclude_paths: \"notalist\"\n", ""},
		{"wrong bool type", "version: 1\nexclude_generated: [true]\n", ""},
		{"malformed yaml", "version: 1\nexclude_paths: [oops\n", ""},
		{"merge key with non-string summary",
			"version: 1\n<<: {architecture_summary: 123}\n", "!!int"},
		{"multi document", "version: 1\n---\nversion: 1\n", "multiple"},
		{"boundary reserved name with package_layout",
			"version: 1\npackage_layout:\n  enabled: false\n  allowed_packages: [\"**/domain\"]\nboundaries:\n  - name: \"unlisted-package\"\n    from: [\"**/domain\"]\n    deny_imports: [\"database/sql\"]\n", ""},
		{"invalid boundary severity",
			"version: 1\nboundaries:\n  - name: b\n    from: [\"**/domain\"]\n    deny_imports: [\"database/sql\"]\n    severity: fatal\n", ""},
		{"duplicate boundary name",
			"version: 1\nboundaries:\n  - name: b\n    from: [\"**/domain\"]\n    deny_imports: [\"database/sql\"]\n  - name: b\n    from: [\"**/domain\"]\n    deny_imports: [\"database/sql\"]\n", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateConfig([]byte(tc.yaml))
			if err == nil {
				t.Errorf("ValidateConfig accepted invalid config:\n%s", tc.yaml)
				return
			}
			if tc.wantInErr != "" && !strings.Contains(strings.ToLower(err.Error()), tc.wantInErr) {
				t.Errorf("error %q must mention %q", err, tc.wantInErr)
			}
		})
	}

	t.Run("string alias for architecture_summary is valid", func(t *testing.T) {
		yaml := "version: 1\n" +
			"boundaries:\n" +
			"  - name: &s layers\n" +
			"    from: [\"**/domain\"]\n" +
			"    deny_imports: [\"database/sql\"]\n" +
			"architecture_summary: *s\n"
		if err := ValidateConfig([]byte(yaml)); err != nil {
			t.Fatalf("alias-resolved string must stay valid: %v", err)
		}
		cfg, err := config.Parse([]byte(yaml))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if cfg.ArchitectureSummary != "layers" {
			t.Errorf("architecture_summary = %q, want layers", cfg.ArchitectureSummary)
		}
	})
}

func TestPublicContractArchcheckSeverityDefaults(t *testing.T) {
	t.Run("omitted optional sections stay valid with safe defaults", func(t *testing.T) {
		cfg, err := config.Parse([]byte("version: 1\n"))
		if err != nil {
			t.Fatalf("minimal config must stay valid: %v", err)
		}
		if cfg.PassThrough.EffectiveSeverity() != config.SeverityOff {
			t.Errorf("omitted passthrough severity = %s, want off (ARCH005 is opt-in)", cfg.PassThrough.EffectiveSeverity())
		}
		if cfg.PackageLayout != nil {
			t.Error("omitted package_layout must stay nil")
		}
		if cfg.PackageLayout.EffectiveSeverity() != config.SeverityOff {
			t.Errorf("nil package_layout severity = %s, want off", cfg.PackageLayout.EffectiveSeverity())
		}
	})

	t.Run("enabled passthrough without severity defaults to audit", func(t *testing.T) {
		cfg, err := config.Parse([]byte("version: 1\npassthrough:\n  enabled: true\n"))
		if err != nil {
			t.Fatalf("passthrough enabled without severity must be valid: %v", err)
		}
		if got := cfg.PassThrough.EffectiveSeverity(); got != config.SeverityAudit {
			t.Errorf("enabled passthrough severity = %s, want audit", got)
		}
	})

	t.Run("package_layout reserves unlisted-package even when disabled", func(t *testing.T) {
		cfg, err := config.Parse([]byte("version: 1\npackage_layout:\n  enabled: false\n  allowed_packages: [\"**/domain\"]\n"))
		if err != nil {
			t.Fatalf("disabled package_layout must be valid: %v", err)
		}
		if got := cfg.PackageLayout.EffectiveSeverity(); got != config.SeverityOff {
			t.Errorf("disabled package_layout severity = %s, want off", got)
		}
		if cfg.PackageLayout.Enabled {
			t.Error("package_layout must stay disabled")
		}
		// The reserved name is enforced even while the block is disabled.
		yaml := "version: 1\npackage_layout:\n  enabled: false\n  allowed_packages: [\"**/domain\"]\n" +
			"boundaries:\n  - name: \"unlisted-package\"\n    from: [\"**/domain\"]\n    deny_imports: [\"database/sql\"]\n"
		if err := ValidateConfig([]byte(yaml)); err == nil {
			t.Error("boundary name unlisted-package must stay reserved while a package_layout block exists")
		}
	})

	t.Run("unlisted-package boundary name is free without package_layout", func(t *testing.T) {
		yaml := "version: 1\nboundaries:\n  - name: \"unlisted-package\"\n    from: [\"**/domain\"]\n    deny_imports: [\"database/sql\"]\n"
		if err := ValidateConfig([]byte(yaml)); err != nil {
			t.Errorf("without package_layout the boundary name must be usable: %v", err)
		}
	})
}

func TestPublicContractArchcheckContractLoad(t *testing.T) {
	yaml := "version: 1\n" +
		"architecture_summary: \"cmd -> service -> domain\"\n" +
		"protected_packages: [\"**/domain\"]\n" +
		"boundaries:\n" +
		"  - name: domain-no-infra\n" +
		"    from: [\"**/domain\"]\n" +
		"    deny_imports: [\"database/sql\"]\n" +
		"    severity: advisory\n" +
		"    reason: keep domain pure\n"
	path := writeContractConfig(t, yaml)
	contract, err := LoadContract(path)
	if err != nil {
		t.Fatalf("LoadContract: %v", err)
	}
	if !strings.Contains(contract.ArchitectureSummary, "domain") {
		t.Errorf("architecture_summary = %q", contract.ArchitectureSummary)
	}
	if len(contract.ProtectedPackages) != 1 {
		t.Errorf("protected_packages = %v", contract.ProtectedPackages)
	}
	b := contract.Boundaries[0]
	if b.Name != "domain-no-infra" || b.Severity != "advisory" || b.Reason != "keep domain pure" {
		t.Errorf("boundary = %+v", b)
	}
}
