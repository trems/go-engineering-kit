package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPackageLayoutDefaultsAndValidation(t *testing.T) {
	t.Run("omitted block disables layout and preserves legacy unlisted-package boundary", func(t *testing.T) {
		raw := []byte(`version: 1
boundaries:
  - name: unlisted-package
    from: ["**/domain"]
    deny_imports: ["database/sql"]
`)
		cfg, err := Parse(raw)
		if err != nil {
			t.Fatalf("Parse legacy config failed: %v", err)
		}
		if cfg.PackageLayout != nil {
			t.Fatalf("expected PackageLayout=nil when omitted, got %+v", cfg.PackageLayout)
		}
		if got := cfg.PackageLayout.EffectiveSeverity(); got != SeverityOff {
			t.Fatalf("EffectiveSeverity() = %q, want off", got)
		}
	})

	t.Run("present block with omitted enabled is disabled", func(t *testing.T) {
		raw := []byte(`version: 1
package_layout:
  allowed_packages:
    - "**/domain/**"
`)
		cfg, err := Parse(raw)
		if err != nil {
			t.Fatalf("Parse failed: %v", err)
		}
		if cfg.PackageLayout == nil {
			t.Fatal("expected non-nil PackageLayout for present block")
		}
		if cfg.PackageLayout.Enabled {
			t.Fatal("expected Enabled=false when omitted")
		}
		if got := cfg.PackageLayout.EffectiveSeverity(); got != SeverityOff {
			t.Fatalf("EffectiveSeverity() = %q, want off", got)
		}
	})

	t.Run("empty present block is disabled", func(t *testing.T) {
		cfg, err := Parse([]byte("version: 1\npackage_layout: {}\n"))
		if err != nil {
			t.Fatalf("Parse empty package_layout block failed: %v", err)
		}
		if cfg.PackageLayout == nil || cfg.PackageLayout.Enabled {
			t.Fatalf("expected disabled non-nil PackageLayout, got %+v", cfg.PackageLayout)
		}
	})

	t.Run("enabled with omitted severity defaults to blocking", func(t *testing.T) {
		raw := []byte(`version: 1
package_layout:
  enabled: true
  allowed_packages:
    - "**/internal/domain/**"
`)
		cfg, err := Parse(raw)
		if err != nil {
			t.Fatalf("Parse failed: %v", err)
		}
		if got := cfg.PackageLayout.EffectiveSeverity(); got != SeverityBlocking {
			t.Fatalf("EffectiveSeverity() = %q, want blocking", got)
		}
	})

	t.Run("enabled accepts all valid severities", func(t *testing.T) {
		for _, tc := range []struct {
			sev  string
			want Severity
		}{
			{"blocking", SeverityBlocking},
			{"advisory", SeverityAdvisory},
			{"audit", SeverityAudit},
			{"off", SeverityOff},
		} {
			raw := "version: 1\npackage_layout:\n  enabled: true\n  severity: " + tc.sev + "\n  allowed_packages: [\"**/domain/**\"]\n"
			cfg, err := Parse([]byte(raw))
			if err != nil {
				t.Fatalf("%s: Parse failed: %v", tc.sev, err)
			}
			if got := cfg.PackageLayout.EffectiveSeverity(); got != tc.want {
				t.Fatalf("%s: EffectiveSeverity() = %q, want %q", tc.sev, got, tc.want)
			}
		}
	})

	t.Run("disabled with severity off is allowed", func(t *testing.T) {
		raw := "version: 1\npackage_layout:\n  enabled: false\n  severity: off\n  allowed_packages: []\n"
		if _, err := Parse([]byte(raw)); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("disabled or omitted enabled with non-off severity fails closed", func(t *testing.T) {
		for _, sev := range []string{"blocking", "advisory", "audit"} {
			for _, enabledLine := range []string{"  enabled: false\n", ""} {
				raw := "version: 1\npackage_layout:\n" + enabledLine + "  severity: " + sev + "\n  allowed_packages: [\"**/domain/**\"]\n"
				if _, err := Parse([]byte(raw)); err == nil {
					t.Errorf("expected error for enabled=%q severity=%s", strings.TrimSpace(enabledLine), sev)
				}
			}
		}
	})

	t.Run("enabled requires non-empty allowlist and patterns validated even when disabled", func(t *testing.T) {
		cases := map[string]string{
			"enabled omitted allowlist":  "version: 1\npackage_layout:\n  enabled: true\n",
			"enabled empty allowlist":    "version: 1\npackage_layout:\n  enabled: true\n  allowed_packages: []\n",
			"enabled empty string elem":  "version: 1\npackage_layout:\n  enabled: true\n  allowed_packages: [\"\"]\n",
			"enabled whitespace elem":    "version: 1\npackage_layout:\n  enabled: true\n  allowed_packages: [\"   \"]\n",
			"enabled null mixed elem":    "version: 1\npackage_layout:\n  enabled: true\n  allowed_packages: [\"**/domain/**\", null]\n",
			"enabled malformed glob":     "version: 1\npackage_layout:\n  enabled: true\n  allowed_packages: [\"[bad\"]\n",
			"disabled empty string elem": "version: 1\npackage_layout:\n  enabled: false\n  allowed_packages: [\"\"]\n",
			"disabled null elem":         "version: 1\npackage_layout:\n  enabled: false\n  allowed_packages: [null]\n",
			"disabled malformed glob":    "version: 1\npackage_layout:\n  enabled: false\n  allowed_packages: [\"**/a[b\"]\n",
			"invalid severity":           "version: 1\npackage_layout:\n  enabled: true\n  severity: warn\n  allowed_packages: [\"**/domain\"]\n",
		}
		for name, yamlText := range cases {
			t.Run(name, func(t *testing.T) {
				if _, err := Parse([]byte(yamlText)); err == nil {
					t.Fatalf("expected error for %s, got nil", name)
				}
			})
		}
	})

	t.Run("invalid YAML types and unknown keys fail closed", func(t *testing.T) {
		cases := map[string]string{
			"package_layout bool":           "version: 1\npackage_layout: true\n",
			"package_layout seq":            "version: 1\npackage_layout: []\n",
			"enabled string":                "version: 1\npackage_layout:\n  enabled: \"yes\"\n",
			"ignore_tests int":              "version: 1\npackage_layout:\n  ignore_tests: 1\n",
			"allowed_packages scalar":       "version: 1\npackage_layout:\n  enabled: true\n  allowed_packages: \"**/domain\"\n",
			"allowed_packages int elem":     "version: 1\npackage_layout:\n  enabled: true\n  allowed_packages: [123]\n",
			"allowed_packages bool elem":    "version: 1\npackage_layout:\n  enabled: true\n  allowed_packages: [true]\n",
			"reason int":                    "version: 1\npackage_layout:\n  enabled: true\n  allowed_packages: [\"**/domain\"]\n  reason: 123\n",
			"reason seq":                    "version: 1\npackage_layout:\n  enabled: true\n  allowed_packages: [\"**/domain\"]\n  reason: [a]\n",
			"reason bool":                   "version: 1\npackage_layout:\n  enabled: true\n  allowed_packages: [\"**/domain\"]\n  reason: true\n",
			"severity int":                  "version: 1\npackage_layout:\n  enabled: true\n  severity: 123\n  allowed_packages: [\"**/domain\"]\n",
			"top-level known_layers":        "version: 1\nknown_layers: [domain]\n",
			"top-level known_packages":      "version: 1\nknown_packages: [\"**/domain\"]\n",
			"top-level allowed_packages":    "version: 1\nallowed_packages: [\"**/domain\"]\n",
			"unknown key in package_layout": "version: 1\npackage_layout:\n  enabled: false\n  extra: true\n",
			"reason merge non-string":       "version: 1\npackage_layout:\n  enabled: true\n  allowed_packages: [\"**/domain\"]\n  <<: {reason: 42}\n",
			"reason alias bool":             "version: 1\nexclude_tests: &b true\npackage_layout:\n  enabled: true\n  allowed_packages: [\"**/domain\"]\n  reason: *b\n",
			"allowed_packages merge null":   "version: 1\npackage_layout:\n  enabled: true\n  <<: &p\n    allowed_packages: [\"**/domain/**\", null]\n",
			"allowed_packages alias null":   "version: 1\nprotected_packages: &a [\"**/domain/**\", null]\npackage_layout:\n  enabled: true\n  allowed_packages: *a\n",
		}
		for name, yamlText := range cases {
			t.Run(name, func(t *testing.T) {
				if _, err := Parse([]byte(yamlText)); err == nil {
					t.Fatalf("expected error for %s, got nil", name)
				}
			})
		}
	})

	t.Run("strict string type errors name the actual package_layout field", func(t *testing.T) {
		for _, tc := range []struct {
			yaml string
			want string
		}{
			{"version: 1\npackage_layout:\n  enabled: true\n  allowed_packages: [\"**/domain\"]\n  reason: 123\n", "package_layout.reason"},
			{"version: 1\npackage_layout:\n  enabled: true\n  allowed_packages: [123]\n", "package_layout.allowed_packages"},
			{"version: 1\npackage_layout:\n  enabled: true\n  severity: 123\n  allowed_packages: [\"**/domain\"]\n", "package_layout.severity"},
		} {
			_, err := Parse([]byte(tc.yaml))
			if err == nil {
				t.Fatalf("expected error for %s", tc.want)
			}
			if strings.Contains(err.Error(), "architecture_summary") {
				t.Fatalf("%s error must not blame architecture_summary: %v", tc.want, err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q missing field name %q", err.Error(), tc.want)
			}
		}
	})

	t.Run("reserved boundary name unlisted-package rejected when block is present", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			block string
		}{
			{"enabled", "package_layout:\n  enabled: true\n  allowed_packages: [\"**/domain\"]\n"},
			{"disabled", "package_layout:\n  enabled: false\n"},
			{"empty block", "package_layout: {}\n"},
			{"explicit null", "package_layout:\n"},
			{"merge null", "<<: &p\n  package_layout: null\n"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				raw := "version: 1\n" + tc.block + "boundaries:\n  - name: unlisted-package\n    from: [\"**/domain\"]\n    deny_imports: [\"database/sql\"]\n"
				if _, err := Parse([]byte(raw)); err == nil {
					t.Fatalf("expected reserved-name collision error when package_layout is %s", tc.name)
				} else if !strings.Contains(err.Error(), "unlisted-package") {
					t.Fatalf("expected error mentioning unlisted-package, got: %v", err)
				}
			})
		}
	})

	t.Run("commented template example parses strictly when uncommented", func(t *testing.T) {
		data, err := os.ReadFile(filepath.Join("..", "..", "..", "templates", "archcheck.yaml"))
		if err != nil {
			t.Fatalf("read templates/archcheck.yaml: %v", err)
		}
		lines := strings.Split(string(data), "\n")
		start := -1
		for i, line := range lines {
			if strings.HasPrefix(line, "# package_layout:") {
				start = i
				break
			}
		}
		if start < 0 {
			t.Fatal("templates/archcheck.yaml is missing commented '# package_layout:' example")
		}
		out := append([]string(nil), lines...)
		for i := start; i < len(out); i++ {
			if strings.TrimSpace(out[i]) == "" {
				break
			}
			if !strings.HasPrefix(out[i], "# ") {
				break
			}
			out[i] = strings.TrimPrefix(out[i], "# ")
		}
		// Ensure the template itself parses as-is (package_layout stays commented out).
		baseCfg, err := Parse(data)
		if err != nil {
			t.Fatalf("templates/archcheck.yaml failed strict parse: %v", err)
		}
		if baseCfg.PackageLayout != nil {
			t.Fatal("templates/archcheck.yaml must not enable package_layout by default")
		}
		// Now parse with the commented example uncommented.
		uncommented := strings.Join(out, "\n")
		cfg, err := Parse([]byte(uncommented))
		if err != nil {
			t.Fatalf("uncommented package_layout template failed strict parse: %v\n%s", err, uncommented)
		}
		if cfg.PackageLayout == nil || len(cfg.PackageLayout.AllowedPackages) == 0 {
			t.Fatalf("expected uncommented template to populate package_layout.allowed_packages, got %+v", cfg.PackageLayout)
		}
	})
}
