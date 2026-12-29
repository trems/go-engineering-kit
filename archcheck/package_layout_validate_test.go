package archcheck_test

import (
	"testing"

	"github.com/trems/go-engineering-kit/archcheck"
)

func TestValidateConfigPackageLayout(t *testing.T) {
	t.Run("accepts valid enabled package_layout", func(t *testing.T) {
		raw := []byte(`version: 1
package_layout:
  enabled: true
  severity: blocking
  ignore_tests: false
  allowed_packages:
    - "**/cmd/**"
    - "**/internal/domain/**"
  reason: "Every package must belong to a declared layer."
`)
		if err := archcheck.ValidateConfig(raw); err != nil {
			t.Fatalf("ValidateConfig rejected valid package_layout: %v", err)
		}
	})

	t.Run("accepts legacy unlisted-package boundary when block omitted", func(t *testing.T) {
		raw := []byte(`version: 1
boundaries:
  - name: unlisted-package
    from: ["**/domain"]
    deny_imports: ["database/sql"]
`)
		if err := archcheck.ValidateConfig(raw); err != nil {
			t.Fatalf("ValidateConfig rejected legacy unlisted-package boundary: %v", err)
		}
	})

	t.Run("rejects invalid package_layout configs", func(t *testing.T) {
		cases := map[string]string{
			"enabled empty allowlist":   "version: 1\npackage_layout:\n  enabled: true\n  allowed_packages: []\n",
			"malformed glob":            "version: 1\npackage_layout:\n  enabled: false\n  allowed_packages: [\"[bad\"]\n",
			"disabled non-off severity": "version: 1\npackage_layout:\n  enabled: false\n  severity: advisory\n",
			"reserved name collision":   "version: 1\npackage_layout:\n  enabled: false\nboundaries:\n  - name: unlisted-package\n    from: [\"**/domain\"]\n    deny_imports: [\"database/sql\"]\n",
			"unknown key":               "version: 1\npackage_layout:\n  enabled: false\n  known_layers: []\n",
			"non-string reason":         "version: 1\npackage_layout:\n  enabled: true\n  allowed_packages: [\"**/domain\"]\n  reason: 123\n",
			"top-level alias":           "version: 1\nallowed_packages: [\"**/domain\"]\n",
		}
		for name, raw := range cases {
			t.Run(name, func(t *testing.T) {
				if err := archcheck.ValidateConfig([]byte(raw)); err == nil {
					t.Fatalf("ValidateConfig accepted invalid %s", name)
				}
			})
		}
	})
}
