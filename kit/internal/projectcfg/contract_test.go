package projectcfg

import (
	"strings"
	"testing"
)

// fullGekYAML is a valid document with all 8 pinned keys present.
const fullGekYAML = `version: 1
profile: strict
tags: [integration, unit]
multi_module: on
severity_config: severity.yaml
fail_on_advisory: true
fail_on_gate: true
clean_packages:
  - "**/internal/gen/**"
`

func parseContract(t *testing.T, data string) (*Config, error) {
	t.Helper()
	return Parse([]byte(data), "gek.yaml")
}

func TestPublicContractGekYAMLKeySet(t *testing.T) {
	t.Run("minimal version-only config is valid", func(t *testing.T) {
		cfg, err := parseContract(t, "version: 1\n")
		if err != nil {
			t.Fatalf("minimal gek.yaml must be valid: %v", err)
		}
		if cfg.Version == nil || *cfg.Version != 1 {
			t.Errorf("version = %v, want 1", cfg.Version)
		}
		// Omitted optionals stay nil so "absent" and "explicit" differ.
		if cfg.Profile != nil || cfg.Tags != nil || cfg.MultiModule != nil ||
			cfg.SeverityConfig != nil || cfg.FailOnAdvisory != nil ||
			cfg.FailOnGate != nil || cfg.CleanPackages != nil {
			t.Errorf("omitted keys must leave all optional fields nil: %+v", cfg)
		}
	})

	t.Run("full config with all 8 keys is valid", func(t *testing.T) {
		cfg, err := parseContract(t, fullGekYAML)
		if err != nil {
			t.Fatalf("full gek.yaml must be valid: %v", err)
		}
		if *cfg.Profile != "strict" || *cfg.MultiModule != "on" ||
			*cfg.FailOnAdvisory != true || *cfg.FailOnGate != true ||
			len(*cfg.Tags) != 2 || len(*cfg.CleanPackages) != 1 ||
			*cfg.SeverityConfig != "severity.yaml" {
			t.Errorf("full config decoded wrong: %+v", cfg)
		}
	})
}

func TestPublicContractGekYAMLFailClosed(t *testing.T) {
	cases := []struct {
		name      string
		yaml      string
		wantInErr string
	}{
		{"unknown key", "version: 1\nunknown_key: true\n", ""},
		{"version missing", "profile: strict\n", ""},
		{"version string", "version: \"1\"\n", ""},
		{"version 2", "version: 2\n", ""},
		{"invalid profile", "version: 1\nprofile: bogus\n", ""},
		{"invalid multi_module", "version: 1\nmulti_module: maybe\n", ""},
		{"wrong bool type", "version: 1\nfail_on_advisory: \"yes\"\n", ""},
		{"wrong tags type", "version: 1\ntags: integration\n", ""},
		{"non-string tag", "version: 1\ntags: [3]\n", ""},
		{"clean_packages non-list", "version: 1\nclean_packages: gen\n", ""},
		{"clean_packages absolute pattern", "version: 1\nclean_packages: [\"/abs\"]\n", ""},
		{"explicit null", "version: 1\nprofile:\n", ""},
		{"duplicate key", "version: 1\nversion: 1\n", ""},
		{"merge key", "version: 1\n<<: {profile: strict}\n", "merge"},
		{"multi document", "version: 1\n---\nversion: 1\n", ""},
		{"empty document", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseContract(t, tc.yaml)
			if err == nil {
				t.Errorf("Parse accepted invalid gek.yaml:\n%s", tc.yaml)
				return
			}
			if !strings.Contains(strings.ToLower(err.Error()), "gek.yaml") {
				t.Errorf("error must name the config file: %v", err)
			}
			if tc.wantInErr != "" && !strings.Contains(strings.ToLower(err.Error()), tc.wantInErr) {
				t.Errorf("error %q must mention %q", err, tc.wantInErr)
			}
		})
	}
}
