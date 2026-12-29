package projectcfg

import (
	"path/filepath"
	"reflect"
	"testing"
)

func TestParseCleanPackagesValidAndOmitted(t *testing.T) {
	cfg, err := Parse([]byte("version: 1\n"), "gek.yaml")
	if err != nil {
		t.Fatalf("omitted clean_packages failed: %v", err)
	}
	if cfg.CleanPackages != nil {
		t.Fatalf("omitted clean_packages must stay nil, got %v", *cfg.CleanPackages)
	}

	emptyCfg, err := Parse([]byte("version: 1\nclean_packages: []\n"), "gek.yaml")
	if err != nil {
		t.Fatalf("empty clean_packages failed: %v", err)
	}
	if emptyCfg.CleanPackages == nil || len(*emptyCfg.CleanPackages) != 0 {
		t.Fatalf("clean_packages: [] must decode as non-nil empty slice, got %v", emptyCfg.CleanPackages)
	}

	yaml := `version: 1
clean_packages:
  - internal/domain/**
  - ./services/payments/internal/core/
  - "**/clean"
  - internal/pkg with space/файл.go
  - internal/pkg[12]/*_gen.go
`
	cfg, err = Parse([]byte(yaml), "gek.yaml")
	if err != nil {
		t.Fatalf("valid clean_packages failed: %v", err)
	}
	want := []string{
		"internal/domain/**",
		"./services/payments/internal/core/",
		"**/clean",
		"internal/pkg with space/файл.go",
		"internal/pkg[12]/*_gen.go",
	}
	if cfg.CleanPackages == nil || !reflect.DeepEqual(*cfg.CleanPackages, want) {
		t.Fatalf("clean_packages = %v, want %v", cfg.CleanPackages, want)
	}
}

func TestParseCleanPackagesRejectsInvalid(t *testing.T) {
	cases := []struct {
		name string
		yaml string
	}{
		{"null_key", "version: 1\nclean_packages: null\n"},
		{"bare_empty_key", "version: 1\nclean_packages:\n"},
		{"scalar_string", "version: 1\nclean_packages: internal/domain\n"},
		{"mapping", "version: 1\nclean_packages:\n  a: b\n"},
		{"null_elem", "version: 1\nclean_packages: [null]\n"},
		{"bare_null_elem", "version: 1\nclean_packages:\n  -\n"},
		{"int_elem", "version: 1\nclean_packages: [123]\n"},
		{"bool_elem", "version: 1\nclean_packages: [true]\n"},
		{"nested_seq_elem", "version: 1\nclean_packages: [[internal/domain]]\n"},
		{"empty_string", "version: 1\nclean_packages: [\"\"]\n"},
		{"whitespace_only", "version: 1\nclean_packages: [\"   \"]\n"},
		{"tab_only", "version: 1\nclean_packages: [\"\\t\\n\"]\n"},
		{"leading_slash_abs", "version: 1\nclean_packages: [\"/internal/domain\"]\n"},
		{"root_slash", "version: 1\nclean_packages: [\"/\"]\n"},
		{"drive_slash", "version: 1\nclean_packages: [\"C:/internal/domain\"]\n"},
		{"drive_after_dotslash", "version: 1\nclean_packages: [\"./C:/work\"]\n"},
		{"drive_rel", "version: 1\nclean_packages: [\"c:internal/domain\"]\n"},
		{"drive_backslash", "version: 1\nclean_packages: [\"D:\\\\work\"]\n"},
		{"dotslash_space", "version: 1\nclean_packages: [\"./ \"]\n"},
		{"space_slash", "version: 1\nclean_packages: [\" /\"]\n"},
		{"backslash", "version: 1\nclean_packages: [\"internal\\\\domain\"]\n"},
		{"backslash_file", "version: 1\nclean_packages: [\"internal/domain\\\\a.go\"]\n"},
		{"dot_only", "version: 1\nclean_packages: [\".\"]\n"},
		{"dot_slash_only", "version: 1\nclean_packages: [\"./\"]\n"},
		{"double_dot_slash", "version: 1\nclean_packages: [\"././internal/domain\"]\n"},
		{"inner_dot_seg", "version: 1\nclean_packages: [\"internal/./domain\"]\n"},
		{"trailing_dot_seg", "version: 1\nclean_packages: [\"internal/.\"]\n"},
		{"dotdot_only", "version: 1\nclean_packages: [\"..\"]\n"},
		{"dotdot_prefix", "version: 1\nclean_packages: [\"../internal/domain\"]\n"},
		{"dotdot_inner", "version: 1\nclean_packages: [\"internal/../domain\"]\n"},
		{"dotdot_after_dotslash", "version: 1\nclean_packages: [\"./../domain\"]\n"},
		{"dotdot_trailing", "version: 1\nclean_packages: [\"internal/..\"]\n"},
		{"empty_inner_seg", "version: 1\nclean_packages: [\"internal//domain\"]\n"},
		{"double_trailing_slash", "version: 1\nclean_packages: [\"internal/domain//\"]\n"},
		{"invalid_char_class_unclosed", "version: 1\nclean_packages: [\"internal/[abc\"]\n"},
		{"invalid_char_class_open", "version: 1\nclean_packages: [\"internal/[\"]\n"},
		{"invalid_char_class_empty", "version: 1\nclean_packages: [\"internal/[]\"]\n"},
		{"invalid_char_class_range", "version: 1\nclean_packages: [\"internal/foo[a-]\"]\n"},
		{"embedded_doublestar_prefix", "version: 1\nclean_packages: [\"internal/**domain\"]\n"},
		{"embedded_doublestar_suffix", "version: 1\nclean_packages: [\"internal/domain**\"]\n"},
		{"embedded_doublestar_mid", "version: 1\nclean_packages: [\"internal/a**b\"]\n"},
		{"triplestar", "version: 1\nclean_packages: [\"internal/***\"]\n"},
		{"embedded_doublestar_after_glob", "version: 1\nclean_packages: [\"internal/**/foo**\"]\n"},
		{"nul_byte", "version: 1\nclean_packages: [\"internal/\\0domain\"]\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if cfg, err := Parse([]byte(tc.yaml), "gek.yaml"); err == nil {
				t.Fatalf("expected error for %s, got cfg=%+v", tc.name, cfg)
			}
		})
	}
}

func TestValidateCleanPackagePatternNormalization(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"internal/domain", "internal/domain"},
		{"./internal/domain", "internal/domain"},
		{"internal/domain/", "internal/domain"},
		{"./internal/domain/", "internal/domain"},
		{"./**", "**"},
		{"**/", "**"},
		{"./**/", "**"},
		{"internal/domain/**", "internal/domain/**"},
		{"internal/привет мир/пакет/", "internal/привет мир/пакет"},
	}
	for _, tc := range cases {
		got, err := ValidateCleanPackagePattern(tc.raw)
		if err != nil {
			t.Errorf("ValidateCleanPackagePattern(%q) unexpected err: %v", tc.raw, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ValidateCleanPackagePattern(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestResolveCleanPackagesSourceAndNormalization(t *testing.T) {
	// Omitted -> default, nil/empty.
	res, err := Resolve(Selection{Config: &Config{}}, Input{})
	if err != nil {
		t.Fatalf("resolve omitted: %v", err)
	}
	if res.CleanPackagesSource != "default" || len(res.CleanPackages) != 0 {
		t.Fatalf("omitted got %q %v, want default []", res.CleanPackagesSource, res.CleanPackages)
	}

	// Explicit empty -> project, empty.
	empty := []string{}
	res, err = Resolve(Selection{Config: &Config{CleanPackages: &empty}}, Input{})
	if err != nil {
		t.Fatalf("resolve empty: %v", err)
	}
	if res.CleanPackagesSource != "project" || len(res.CleanPackages) != 0 {
		t.Fatalf("empty got %q %v, want project []", res.CleanPackagesSource, res.CleanPackages)
	}

	// Explicit patterns -> normalized, project source.
	pats := []string{"./internal/domain/", "services/payments/internal/core/**"}
	res, err = Resolve(Selection{Config: &Config{CleanPackages: &pats}}, Input{})
	if err != nil {
		t.Fatalf("resolve patterns: %v", err)
	}
	want := []string{"internal/domain", "services/payments/internal/core/**"}
	if res.CleanPackagesSource != "project" || !reflect.DeepEqual(res.CleanPackages, want) {
		t.Fatalf("got %q %v, want project %v", res.CleanPackagesSource, res.CleanPackages, want)
	}
}

func TestMatchCleanPackageSemantics(t *testing.T) {
	gitRoot := filepath.Join(t.TempDir(), "repo")
	cfgAtRoot := gitRoot
	cfgInSub := filepath.Join(gitRoot, "services", "payments")

	cases := []struct {
		name     string
		patterns []string
		cfgDir   string
		repoFile string
		want     bool
	}{
		// Literal directory prefix & segment boundary.
		{"literal_exact_child", []string{"internal/domain"}, cfgAtRoot, "internal/domain/id.go", true},
		{"literal_nested_child", []string{"internal/domain"}, cfgAtRoot, "internal/domain/sub/id.go", true},
		{"literal_prefix_collision", []string{"internal/domain"}, cfgAtRoot, "internal/domainish/id.go", false},
		{"literal_file_collision", []string{"internal/domain"}, cfgAtRoot, "internal/domain.go", false},
		{"literal_with_dotslash_and_trailing_slash", []string{"./internal/domain/"}, cfgAtRoot, "internal/domain/id.go", true},
		{"literal_trailing_slash_boundary", []string{"internal/domain/"}, cfgAtRoot, "internal/domainx/id.go", false},

		// ** zero, one, and many segments.
		{"doublestar_trailing_zero_match_dir", []string{"internal/domain/**"}, cfgAtRoot, "internal/domain", true},
		{"doublestar_trailing_one", []string{"internal/domain/**"}, cfgAtRoot, "internal/domain/id.go", true},
		{"doublestar_trailing_many", []string{"internal/domain/**"}, cfgAtRoot, "internal/domain/a/b/id.go", true},
		{"doublestar_trailing_boundary", []string{"internal/domain/**"}, cfgAtRoot, "internal/domains/id.go", false},
		{"doublestar_middle_zero", []string{"internal/**/domain"}, cfgAtRoot, "internal/domain", true},
		{"doublestar_middle_one", []string{"internal/**/domain"}, cfgAtRoot, "internal/pkg/domain", true},
		{"doublestar_middle_many", []string{"internal/**/domain"}, cfgAtRoot, "internal/a/b/domain", true},
		{"doublestar_middle_no_suffix", []string{"internal/**/domain"}, cfgAtRoot, "internal/domain/id.go", false},
		{"doublestar_leading_zero", []string{"**/domain/**"}, cfgAtRoot, "domain/id.go", true},
		{"doublestar_leading_many", []string{"**/domain/**"}, cfgAtRoot, "services/pay/internal/domain/sub/id.go", true},
		{"doublestar_only", []string{"**"}, cfgAtRoot, "a/b/c.go", true},

		// Single-segment *, ?, [...]
		{"star_single_seg_match", []string{"internal/*/id.go"}, cfgAtRoot, "internal/domain/id.go", true},
		{"star_single_seg_no_cross", []string{"internal/*/id.go"}, cfgAtRoot, "internal/a/b/id.go", false},
		{"star_single_seg_no_zero", []string{"internal/*/id.go"}, cfgAtRoot, "internal/id.go", false},
		{"star_suffix", []string{"pkg/*_gen.go"}, cfgAtRoot, "pkg/order_gen.go", true},
		{"star_suffix_no_cross", []string{"pkg/*_gen.go"}, cfgAtRoot, "pkg/sub/order_gen.go", false},
		{"question_single_rune", []string{"pkg/file?.go"}, cfgAtRoot, "pkg/file1.go", true},
		{"question_no_two", []string{"pkg/file?.go"}, cfgAtRoot, "pkg/file12.go", false},
		{"char_class_match", []string{"pkg/file[12].go"}, cfgAtRoot, "pkg/file2.go", true},
		{"char_class_miss", []string{"pkg/file[12].go"}, cfgAtRoot, "pkg/file3.go", false},

		// Unicode and spaces.
		{"unicode_spaces_match", []string{"internal/мой пакет/**"}, cfgAtRoot, "internal/мой пакет/файл.go", true},
		{"unicode_spaces_miss", []string{"internal/мой пакет/**"}, cfgAtRoot, "internal/другой пакет/файл.go", false},
		{"space_in_dir_match", []string{"services/my svc/core"}, cfgAtRoot, "services/my svc/core/a.go", true},

		// Monorepo prefix & config directory scoping.
		{"monorepo_root_cfg_needs_prefix", []string{"internal/core/**"}, cfgAtRoot, "services/payments/internal/core/order.go", false},
		{"monorepo_root_cfg_with_prefix", []string{"services/payments/internal/core/**"}, cfgAtRoot, "services/payments/internal/core/order.go", true},
		{"sub_cfg_matches_relative", []string{"internal/core/**"}, cfgInSub, "services/payments/internal/core/order.go", true},
		{"sub_cfg_rejects_outside_dir", []string{"**"}, cfgInSub, "services/billing/internal/core/order.go", false},
		{"sub_cfg_rejects_sibling_prefix", []string{"**"}, cfgInSub, "services/payments2/internal/core/order.go", false},

		// No shell/negation/brace expansion.
		{"no_negation_syntax", []string{"!internal/domain"}, cfgAtRoot, "internal/legacy/a.go", false},
		{"no_brace_expansion", []string{"internal/{a,b}"}, cfgAtRoot, "internal/a/x.go", false},
		{"no_shell_expansion", []string{"$HOME/internal"}, cfgAtRoot, "internal/x.go", false},

		// Empty / nil list never matches.
		{"empty_patterns", []string{}, cfgAtRoot, "internal/domain/id.go", false},
		{"nil_patterns", nil, cfgAtRoot, "internal/domain/id.go", false},
		{"empty_file", []string{"**"}, cfgAtRoot, "", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := MatchCleanPackage(tc.patterns, tc.cfgDir, gitRoot, tc.repoFile); got != tc.want {
				t.Errorf("MatchCleanPackage(%v, %q, %q, %q) = %v, want %v",
					tc.patterns, tc.cfgDir, gitRoot, tc.repoFile, got, tc.want)
			}
		})
	}
}
