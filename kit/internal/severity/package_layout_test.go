package severity

import "testing"

func TestPackageLayoutSeverityDefaultsAndPrecedence(t *testing.T) {
	dir := t.TempDir()

	t.Run("omitted package_layout does not shadow legacy boundary", func(t *testing.T) {
		cfg := writeFile(t, dir, "legacy.yaml", `version: 1
boundaries:
  - name: unlisted-package
    severity: advisory
  - name: domain-no-infra
    severity: audit
`)
		eng, err := New(cfg, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		if got, ok := eng.Lookup("ARCH004:unlisted-package"); !ok || got != Advisory {
			t.Fatalf("legacy unlisted-package = (%q, %v), want (advisory, true)", got, ok)
		}
		if got, ok := eng.Lookup("ARCH004:domain-no-infra"); !ok || got != Audit {
			t.Fatalf("other boundary = (%q, %v), want (audit, true)", got, ok)
		}
		if got, _ := eng.Classify("ARCH004", "ARCH004", ""); got != Blocking {
			t.Fatalf("plain ARCH004 = %q, want blocking", got)
		}
	})

	t.Run("omitted enabled and disabled resolve to off", func(t *testing.T) {
		for name, y := range map[string]string{
			"empty":          "version: 1\npackage_layout: {}\n",
			"explicit-bare":  "version: 1\npackage_layout:\n",
			"explicit-null":  "version: 1\npackage_layout: null\n",
			"explicit-tilde": "version: 1\npackage_layout: ~\n",
			"omitted":        "version: 1\npackage_layout:\n  allowed_packages: [\"**/domain\"]\n",
			"disabled":       "version: 1\npackage_layout:\n  enabled: false\n",
			"disabled-off":   "version: 1\npackage_layout:\n  enabled: false\n  severity: off\n",
			"enabled-off":    "version: 1\npackage_layout:\n  enabled: true\n  severity: off\n  allowed_packages: [\"**/domain\"]\n",
		} {
			cfg := writeFile(t, dir, name+".yaml", y)
			eng, err := New(cfg, "", nil)
			if err != nil {
				t.Fatalf("%s: unexpected error: %v", name, err)
			}
			if got, ok := eng.Lookup("ARCH004:unlisted-package"); !ok || got != Off {
				t.Fatalf("%s: Lookup(ARCH004:unlisted-package) = (%q, %v), want (off, true)", name, got, ok)
			}
		}
	})

	t.Run("enabled omitted severity defaults to blocking and explicit levels round-trip", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			yaml string
			want Level
		}{
			{"default-blocking", "version: 1\npackage_layout:\n  enabled: true\n  allowed_packages: [\"**/domain\"]\n", Blocking},
			{"blocking", "version: 1\npackage_layout:\n  enabled: true\n  severity: blocking\n  allowed_packages: [\"**/domain\"]\n", Blocking},
			{"advisory", "version: 1\npackage_layout:\n  enabled: true\n  severity: advisory\n  allowed_packages: [\"**/domain\"]\n", Advisory},
			{"audit", "version: 1\npackage_layout:\n  enabled: true\n  severity: audit\n  allowed_packages: [\"**/domain\"]\n", Audit},
			{"off", "version: 1\npackage_layout:\n  enabled: true\n  severity: off\n  allowed_packages: [\"**/domain\"]\n", Off},
		} {
			cfg := writeFile(t, dir, tc.name+".yaml", tc.yaml)
			eng, err := New(cfg, "", nil)
			if err != nil {
				t.Fatalf("%s: unexpected error: %v", tc.name, err)
			}
			if got, ok := eng.Lookup("ARCH004:unlisted-package"); !ok || got != tc.want {
				t.Fatalf("%s: Lookup = (%q, %v), want (%q, true)", tc.name, got, ok, tc.want)
			}
		}
	})

	t.Run("contradiction and reserved boundary name fail closed", func(t *testing.T) {
		for name, y := range map[string]string{
			"disabled-blocking": "version: 1\npackage_layout:\n  enabled: false\n  severity: blocking\n",
			"omitted-advisory":  "version: 1\npackage_layout:\n  severity: advisory\n",
			"invalid-severity":  "version: 1\npackage_layout:\n  enabled: true\n  severity: nope\n",
			"collision-enabled": "version: 1\npackage_layout:\n  enabled: true\n  allowed_packages: [\"**/domain\"]\nboundaries:\n  - name: unlisted-package\n    severity: audit\n",
			"collision-off":     "version: 1\npackage_layout:\n  enabled: false\nboundaries:\n  - name: unlisted-package\n    severity: audit\n",
			"collision-null":    "version: 1\npackage_layout:\nboundaries:\n  - name: unlisted-package\n    severity: audit\n",
			"collision-merge":   "version: 1\n<<: &p\n  package_layout: null\nboundaries:\n  - name: unlisted-package\n    severity: audit\n",
		} {
			cfg := writeFile(t, dir, name+".yaml", y)
			if _, err := New(cfg, "", nil); err == nil {
				t.Errorf("%s: expected error, got nil", name)
			}
		}
	})

	t.Run("precedence and independence from other boundaries", func(t *testing.T) {
		arch := writeFile(t, dir, "arch.yaml", `version: 1
package_layout:
  enabled: true
  severity: blocking
  allowed_packages: ["**/domain"]
boundaries:
  - name: domain-no-infra
    severity: blocking
`)
		sevBase := writeFile(t, dir, "sev-base.yaml", "version: 1\nrules:\n  ARCH004: audit\n")
		sevQual := writeFile(t, dir, "sev-qual.yaml", "version: 1\nrules:\n  ARCH004: audit\n  ARCH004:unlisted-package: advisory\n")

		// severity-config base beats archcheck YAML.
		eng, err := New(arch, sevBase, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := eng.Classify("ARCH004:unlisted-package", "ARCH004", ""); got != Audit {
			t.Fatalf("sev base override = %q, want audit", got)
		}

		// severity-config qualified beats severity-config base.
		eng, err = New(arch, sevQual, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := eng.Classify("ARCH004:unlisted-package", "ARCH004", ""); got != Advisory {
			t.Fatalf("sev qual override = %q, want advisory", got)
		}
		if got, _ := eng.Classify("ARCH004:domain-no-infra", "ARCH004", ""); got != Audit {
			t.Fatalf("other boundary under sev base = %q, want audit", got)
		}

		// CLI base beats severity-config qualified.
		eng, err = New(arch, sevQual, []string{"ARCH004=blocking"})
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := eng.Classify("ARCH004:unlisted-package", "ARCH004", ""); got != Blocking {
			t.Fatalf("CLI base override = %q, want blocking", got)
		}

		// CLI qualified beats CLI base and leaves other boundaries alone.
		eng, err = New(arch, "", []string{"ARCH004:unlisted-package=advisory"})
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := eng.Classify("ARCH004:unlisted-package", "ARCH004", ""); got != Advisory {
			t.Fatalf("CLI qual override = %q, want advisory", got)
		}
		if got, _ := eng.Classify("ARCH004:domain-no-infra", "ARCH004", ""); got != Blocking {
			t.Fatalf("other boundary changed unexpectedly: %q", got)
		}
	})
}
