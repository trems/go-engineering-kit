package config

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const fullYAML = `
version: 1
exclude_generated: true
exclude_tests: true
exclude_paths: ["**/generated/**"]
protected_packages:
  - "**/domain"
  - "**/domain/**"
  - "**/pkg/core"
ctorbypass:
  enabled: true
  severity: advisory
  ignore_tests: true
  constructor_prefixes: ["New", "Parse"]
  allow_in_external_tests: false
  allow_in_paths: ["**/repository/**"]
  allow_in_funcs: ["ToDomain", "(*Repo).ToDomain"]
  ignore_types: ["domain.Ignored"]
crossconv:
  enabled: true
  severity: audit
  ignore_tests: true
  allow_to_basic: false
  allow_target_packages: ["**/gen/**", "**/pb/**"]
  ignore_types: ["domain.IgnoredID"]
domainfields:
  enabled: true
  severity: blocking
  ignore_tests: true
  dto_marker: "archcheck:dto"
  require_dto_reason: true
  ignore_types: ["domain.Ignored"]
boundaries:
  - name: "domain-no-infra"
    from:
      - "**/domain"
      - "**/domain/**"
    deny_imports:
      - "database/sql"
      - "net/http"
      - "**/storage/**"
    allow_imports:
      - "**/storage/contracts"
    severity: advisory
    ignore_tests: true
    reason: "domain stays infrastructure-free"
`

func TestParseFullSchema(t *testing.T) {
	cfg, err := Parse([]byte(fullYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cfg.Version != 1 || !cfg.ExcludeGenerated || !cfg.ExcludeTests || len(cfg.ExcludePaths) != 1 {
		t.Fatalf("unexpected top-level fields: %+v", cfg)
	}
	if len(cfg.ProtectedPackages) != 3 {
		t.Fatalf("protected_packages = %v", cfg.ProtectedPackages)
	}
	if !cfg.CtorBypass.Enabled || len(cfg.CtorBypass.ConstructorPrefixes) != 2 ||
		cfg.CtorBypass.Severity != SeverityAdvisory || !cfg.CtorBypass.IgnoreTests ||
		len(cfg.CtorBypass.AllowInPaths) != 1 || len(cfg.CtorBypass.AllowInFuncs) != 2 {
		t.Fatalf("ctorbypass = %+v", cfg.CtorBypass)
	}
	if cfg.CtorBypass.EffectiveSeverity() != SeverityAdvisory {
		t.Fatalf("ctorbypass effective severity = %q", cfg.CtorBypass.EffectiveSeverity())
	}
	if !cfg.CrossConv.Enabled || cfg.CrossConv.AllowToBasic ||
		cfg.CrossConv.Severity != SeverityAudit || !cfg.CrossConv.IgnoreTests ||
		len(cfg.CrossConv.AllowTargetPackages) != 2 {
		t.Fatalf("crossconv = %+v", cfg.CrossConv)
	}
	if cfg.CrossConv.EffectiveSeverity() != SeverityAudit {
		t.Fatalf("crossconv effective severity = %q", cfg.CrossConv.EffectiveSeverity())
	}
	if !cfg.DomainFields.Enabled || cfg.DomainFields.DTOMarker != "archcheck:dto" ||
		!cfg.DomainFields.RequireDTOReason || cfg.DomainFields.Severity != SeverityBlocking ||
		!cfg.DomainFields.IgnoreTests {
		t.Fatalf("domainfields = %+v", cfg.DomainFields)
	}
	if cfg.DomainFields.EffectiveSeverity() != SeverityBlocking {
		t.Fatalf("domainfields effective severity = %q", cfg.DomainFields.EffectiveSeverity())
	}
	if len(cfg.Boundaries) != 1 {
		t.Fatalf("boundaries = %+v", cfg.Boundaries)
	}
	b := cfg.Boundaries[0]
	if b.Name != "domain-no-infra" || len(b.From) != 2 || len(b.DenyImports) != 3 ||
		len(b.AllowImports) != 1 || b.Reason == "" || b.Severity != SeverityAdvisory || !b.IgnoreTests {
		t.Fatalf("boundary = %+v", b)
	}
	if b.EffectiveSeverity() != SeverityAdvisory {
		t.Fatalf("boundary effective severity = %q", b.EffectiveSeverity())
	}
}

func TestParsePartialKeepsDefaults(t *testing.T) {
	cfg, err := Parse([]byte("version: 1\ncrossconv:\n  allow_to_basic: true\n"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !cfg.ExcludeGenerated {
		t.Error("ExcludeGenerated default should be true")
	}
	if cfg.ExcludeTests {
		t.Error("ExcludeTests default should be false")
	}
	if !cfg.CtorBypass.Enabled || len(cfg.CtorBypass.ConstructorPrefixes) != 2 {
		t.Errorf("ctorbypass defaults lost: %+v", cfg.CtorBypass)
	}
	if cfg.CtorBypass.EffectiveSeverity() != SeverityBlocking {
		t.Errorf("ctorbypass default severity = %q, want blocking", cfg.CtorBypass.EffectiveSeverity())
	}
	if cfg.CtorBypass.IgnoreTests || len(cfg.CtorBypass.AllowInPaths) != 0 || len(cfg.CtorBypass.AllowInFuncs) != 0 {
		t.Errorf("ctorbypass new field defaults wrong: %+v", cfg.CtorBypass)
	}
	if !cfg.CrossConv.Enabled || !cfg.CrossConv.AllowToBasic {
		t.Errorf("crossconv section merge wrong: %+v", cfg.CrossConv)
	}
	if cfg.CrossConv.EffectiveSeverity() != SeverityBlocking ||
		cfg.CrossConv.IgnoreTests || len(cfg.CrossConv.AllowTargetPackages) != 0 {
		t.Errorf("crossconv new field defaults wrong: %+v", cfg.CrossConv)
	}
	if !cfg.DomainFields.Enabled || cfg.DomainFields.DTOMarker != "archcheck:dto" || !cfg.DomainFields.RequireDTOReason {
		t.Errorf("domainfields defaults lost: %+v", cfg.DomainFields)
	}
	if cfg.DomainFields.EffectiveSeverity() != SeverityBlocking || cfg.DomainFields.IgnoreTests {
		t.Errorf("domainfields new field defaults wrong: %+v", cfg.DomainFields)
	}
}

func TestSeverityDefaultsAndOff(t *testing.T) {
	cases := []struct {
		name string
		yaml string
		want Severity
	}{
		{"enabled defaults blocking", "version: 1\nctorbypass:\n  enabled: true\n", SeverityBlocking},
		{"disabled defaults off", "version: 1\nctorbypass:\n  enabled: false\n", SeverityOff},
		{"disabled explicit off", "version: 1\nctorbypass:\n  enabled: false\n  severity: off\n", SeverityOff},
		{"enabled explicit off", "version: 1\nctorbypass:\n  enabled: true\n  severity: off\n", SeverityOff},
		{"boundary defaults blocking", "version: 1\nboundaries:\n  - name: x\n    from: [\"a\"]\n    deny_imports: [\"b\"]\n", SeverityBlocking},
		{"boundary explicit off", "version: 1\nboundaries:\n  - name: x\n    from: [\"a\"]\n    deny_imports: [\"b\"]\n    severity: off\n", SeverityOff},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := Parse([]byte(tc.yaml))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			var got Severity
			if len(cfg.Boundaries) == 1 {
				got = cfg.Boundaries[0].EffectiveSeverity()
			} else {
				got = cfg.CtorBypass.EffectiveSeverity()
			}
			if got != tc.want {
				t.Fatalf("effective severity = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParseErrors(t *testing.T) {
	cases := []struct {
		name string
		yaml string
		want string
	}{
		{"empty", "   \n", "empty"},
		{"unknown top-level field", "version: 1\nprotectd_packages: []\n", "field protectd_packages not found"},
		{"unknown nested field", "version: 1\nctorbypass:\n  enabled: true\n  allow_external: true\n", "field allow_external not found"},
		{"invalid yaml", "version: [1\n", "yaml"},
		{"missing version", "exclude_generated: true\n", "unsupported config version 0"},
		{"wrong version", "version: 2\n", "unsupported config version 2"},
		{"multiple documents", "version: 1\n---\nversion: 1\n", "multiple YAML documents"},
		{"empty constructor prefixes", "version: 1\nctorbypass:\n  enabled: true\n  constructor_prefixes: []\n", "constructor_prefixes"},
		{"empty dto marker", "version: 1\ndomainfields:\n  enabled: true\n  dto_marker: \"\"\n", "dto_marker"},
		{"bad glob", "version: 1\nprotected_packages: [\"[bad\"]\n", "invalid pattern"},
		{"boundary missing name", "version: 1\nboundaries:\n  - from: [\"**/domain\"]\n    deny_imports: [\"net/http\"]\n", "name must not be empty"},
		{"boundary missing from", "version: 1\nboundaries:\n  - name: x\n    deny_imports: [\"net/http\"]\n", "from must list"},
		{"boundary missing deny", "version: 1\nboundaries:\n  - name: x\n    from: [\"**/domain\"]\n", "deny_imports must list"},
		{"duplicate boundary", "version: 1\nboundaries:\n  - name: x\n    from: [\"a\"]\n    deny_imports: [\"b\"]\n  - name: x\n    from: [\"c\"]\n    deny_imports: [\"d\"]\n", "duplicate boundary"},
		{"unknown ctorbypass severity", "version: 1\nctorbypass:\n  enabled: true\n  severity: warning\n", "invalid"},
		{"unknown crossconv severity", "version: 1\ncrossconv:\n  enabled: true\n  severity: fatal\n", "invalid"},
		{"unknown domainfields severity", "version: 1\ndomainfields:\n  enabled: true\n  severity: info\n", "invalid"},
		{"unknown boundary severity", "version: 1\nboundaries:\n  - name: x\n    from: [\"a\"]\n    deny_imports: [\"b\"]\n    severity: nope\n", "invalid"},
		{"disabled ctorbypass non-off severity", "version: 1\nctorbypass:\n  enabled: false\n  severity: advisory\n", "enabled is false"},
		{"disabled crossconv non-off severity", "version: 1\ncrossconv:\n  enabled: false\n  severity: audit\n", "enabled is false"},
		{"disabled domainfields non-off severity", "version: 1\ndomainfields:\n  enabled: false\n  severity: blocking\n", "enabled is false"},
		{"bad allow_in_paths glob", "version: 1\nctorbypass:\n  allow_in_paths: [\"[bad\"]\n", "allow_in_paths"},
		{"bad allow_in_funcs glob", "version: 1\nctorbypass:\n  allow_in_funcs: [\"[bad\"]\n", "allow_in_funcs"},
		{"bad allow_target_packages glob", "version: 1\ncrossconv:\n  allow_target_packages: [\"[bad\"]\n", "allow_target_packages"},
		{"unknown exclude field", "version: 1\nexclude_test: true\n", "field exclude_test not found"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(tc.yaml))
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want substring %q", err, tc.want)
			}
		})
	}
}

func TestMatch(t *testing.T) {
	cases := []struct {
		pattern string
		target  string
		want    bool
	}{
		{"**/domain", "domain", true},
		{"**/domain", "example.com/app/internal/domain", true},
		{"**/domain", "example.com/app/internal/domain/ids", false},
		{"**/domain/**", "example.com/app/internal/domain", true},
		{"**/domain/**", "example.com/app/internal/domain/ids", true},
		{"**/domain/**", "example.com/app/domains", false},
		{"example.com/app/domain", "example.com/app/domain", true},
		{"example.com/app/domain", "example.com/app/domain/sub", true},
		{"example.com/app/domain", "example.com/app/domainx", false},
		{"database/sql", "database/sql", true},
		{"database/sql", "database/sql/driver", true},
		{"database/sql", "database/sqlite", false},
		{"**/storage", "example.com/othermodule/storage", true},
		{"**/storage", "example.com/othermodule/storagex", false},
		{"**/storage/**", "example.com/othermodule/storage/pg", true},
		{"**/pkg/core", "example.com/x/pkg/core", true},
		{"**/pkg/core/**", "example.com/x/pkg/core/ids", true},
		{"example.com/*/pkg/core", "example.com/app/pkg/core", true},
		{"example.com/*/pkg/core", "example.com/a/b/pkg/core", false},
		{"**/adapters/pg/**", "example.com/x/adapters/pg/user.go", true},
		{"github.com/mattn/go-sqlite3", "github.com/mattn/go-sqlite3", true},
		{"github.com/mattn/go-sqlite3", "github.com/mattn/go-sqlite3/v2", true},
		{"**/generated/**", "/tmp/mod/internal/generated/code.go", true},
		{"*_gen.go", "foo_gen.go", true},
		{"", "anything", false},
	}
	for _, tc := range cases {
		if got := Match(tc.pattern, tc.target); got != tc.want {
			t.Errorf("Match(%q, %q) = %v, want %v", tc.pattern, tc.target, got, tc.want)
		}
	}
}

func TestProtected(t *testing.T) {
	cfg, err := Parse([]byte(fullYAML))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"domain", "example.com/app/domain", "example.com/app/domain/ids", "example.com/app/pkg/core"} {
		if !cfg.Protected(p) {
			t.Errorf("Protected(%q) = false, want true", p)
		}
	}
	for _, p := range []string{"example.com/app/service", "example.com/app/domains", "example.com/vendor/lib"} {
		if cfg.Protected(p) {
			t.Errorf("Protected(%q) = true, want false", p)
		}
	}
}

func TestDiscoverStopsAtGoModAndFindsDotfile(t *testing.T) {
	root := t.TempDir()
	outerCfg := filepath.Join(root, "archcheck.yaml")
	mustWrite(t, outerCfg, fullYAML)

	// Package far below a module root with go.mod and .archcheck.yaml.
	modRoot := filepath.Join(root, "module")
	mustWrite(t, filepath.Join(modRoot, "go.mod"), "module example.com/m\n")
	dotCfg := filepath.Join(modRoot, ".archcheck.yaml")
	mustWrite(t, dotCfg, "version: 1\n")
	pkgDir := filepath.Join(modRoot, "internal", "domain")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := Discover(pkgDir)
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if got != dotCfg {
		t.Fatalf("Discover = %q, want %q", got, dotCfg)
	}

	// Another module without config must NOT inherit outerCfg by walking past its go.mod.
	innerMod := filepath.Join(root, "module2")
	mustWrite(t, filepath.Join(innerMod, "go.mod"), "module example.com/m2\n")
	innerPkg := filepath.Join(innerMod, "domain")
	if err := os.MkdirAll(innerPkg, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Discover(innerPkg); err == nil {
		t.Fatalf("Discover should stop at go.mod and fail, but found a config")
	} else if !strings.Contains(err.Error(), "archcheck.yaml") {
		t.Fatalf("error should be actionable, got: %v", err)
	}
}

func TestDiscoverPrefersArchcheckYAML(t *testing.T) {
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "go.mod"), "module example.com/m\n")
	want := filepath.Join(dir, "archcheck.yaml")
	mustWrite(t, want, "version: 1\n")
	mustWrite(t, filepath.Join(dir, ".archcheck.yaml"), "version: 1\n")
	got, err := Discover(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("Discover = %q, want %q", got, want)
	}
}

func TestLoadPrecedenceAndFailClosed(t *testing.T) {
	explicitDir := t.TempDir()
	explicit := filepath.Join(explicitDir, "explicit.yaml")
	mustWrite(t, explicit, "version: 1\nexclude_generated: false\n")

	envDir := t.TempDir()
	envCfg := filepath.Join(envDir, "env.yaml")
	mustWrite(t, envCfg, "version: 1\nexclude_generated: true\n")

	modDir := t.TempDir()
	mustWrite(t, filepath.Join(modDir, "go.mod"), "module example.com/m\n")
	mustWrite(t, filepath.Join(modDir, "archcheck.yaml"), "version: 1\nexclude_generated: true\n")

	t.Run("explicit wins over env and discovery", func(t *testing.T) {
		t.Setenv(EnvVar, envCfg)
		cfg, err := Load(explicit, modDir)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.ExcludeGenerated {
			t.Error("expected explicit config (exclude_generated: false)")
		}
	})
	t.Run("env wins over discovery", func(t *testing.T) {
		cfg, err := Load("", modDir)
		if err != nil {
			t.Fatal(err)
		}
		if !cfg.ExcludeGenerated {
			t.Error("expected env config")
		}
		// Both env and discovery set exclude_generated true; distinguish via marker by rewriting env.
		mustWrite(t, envCfg, "version: 1\nexclude_generated: false\n")
		t.Setenv(EnvVar, envCfg)
		cfg, err = Load("", modDir)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.ExcludeGenerated {
			t.Error("expected env config to take precedence over discovery")
		}
	})
	t.Run("discovery when env unset", func(t *testing.T) {
		t.Setenv(EnvVar, "")
		cfg, err := Load("", modDir)
		if err != nil {
			t.Fatal(err)
		}
		if !cfg.ExcludeGenerated {
			t.Error("expected discovered config")
		}
	})
	t.Run("missing explicit path", func(t *testing.T) {
		_, err := Load(filepath.Join(explicitDir, "missing.yaml"), modDir)
		if err == nil || !strings.Contains(err.Error(), "cannot read config") {
			t.Fatalf("got %v, want read error", err)
		}
	})
	t.Run("missing env path", func(t *testing.T) {
		t.Setenv(EnvVar, filepath.Join(envDir, "missing.yaml"))
		_, err := Load("", modDir)
		if err == nil || !strings.Contains(err.Error(), "cannot read config") {
			t.Fatalf("got %v, want read error", err)
		}
	})
	t.Run("no config anywhere", func(t *testing.T) {
		t.Setenv(EnvVar, "")
		empty := t.TempDir()
		mustWrite(t, filepath.Join(empty, "go.mod"), "module example.com/empty\n")
		_, err := Load("", empty)
		if err == nil {
			t.Fatal("expected error when no config exists")
		}
		msg := err.Error()
		for _, want := range []string{"no configuration found", "archcheck.yaml", EnvVar} {
			if !strings.Contains(msg, want) {
				t.Errorf("error %q missing %q", msg, want)
			}
		}
	})
	t.Run("invalid explicit config", func(t *testing.T) {
		bad := filepath.Join(explicitDir, "bad.yaml")
		mustWrite(t, bad, "version: 1\nunknown_key: true\n")
		_, err := Load(bad, modDir)
		if err == nil || !strings.Contains(err.Error(), "field unknown_key not found") {
			t.Fatalf("got %v, want unknown field error", err)
		}
	})
}

func TestShouldSkipFile(t *testing.T) {
	src := "// Code generated by fixture. DO NOT EDIT.\n\npackage generated\n"
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "generated.go", src, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	if !ast.IsGenerated(file) {
		t.Fatal("test setup: ast.IsGenerated returned false")
	}

	cfg := Default()
	cfg.ExcludePaths = []string{"**/excluded/**"}
	if !cfg.ShouldSkipFile("/tmp/mod/generated.go", "example.com/m/generated", file) {
		t.Error("generated file should be skipped when ExcludeGenerated is true")
	}
	cfg.ExcludeGenerated = false
	if cfg.ShouldSkipFile("/tmp/mod/generated.go", "example.com/m/generated", file) {
		t.Error("generated file should not be skipped when ExcludeGenerated is false")
	}
	normal, err := parser.ParseFile(fset, "normal.go", "package normal\n", parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.ShouldSkipFile("/tmp/mod/excluded/domain/x.go", "example.com/m/excluded/domain", normal) {
		t.Error("exclude_paths match should skip file")
	}
	if cfg.ShouldSkipFile("/tmp/mod/domain/x.go", "example.com/m/domain", normal) {
		t.Error("normal file should not be skipped")
	}
	if cfg.ShouldSkipFile("/tmp/mod/domain/x_test.go", "example.com/m/domain", normal) {
		t.Error("test file should not be skipped when exclude_tests and ignore_tests are false")
	}
	if cfg.ShouldSkipFileFor("/tmp/mod/domain/x_test.go", "example.com/m/domain", normal, false) {
		t.Error("test file should not be skipped for ignore_tests=false")
	}
	if !cfg.ShouldSkipFileFor("/tmp/mod/domain/x_test.go", "example.com/m/domain", normal, true) {
		t.Error("test file should be skipped for per-rule ignore_tests=true")
	}
	if cfg.ShouldSkipFileFor("/tmp/mod/domain/x.go", "example.com/m/domain", normal, true) {
		t.Error("non-test file must not be skipped by ignore_tests")
	}
	cfg.ExcludeTests = true
	if !cfg.ShouldSkipFile("/tmp/mod/domain/x_test.go", "example.com/m/domain", normal) {
		t.Error("test file should be skipped when ExcludeTests is true")
	}
	if cfg.ShouldSkipFile("/tmp/mod/domain/x.go", "example.com/m/domain", normal) {
		t.Error("non-test file must not be skipped when ExcludeTests is true")
	}
}

func TestMatchesFilePatterns(t *testing.T) {
	patterns := []string{"**/repository/**", "*_allow.go"}
	cases := []struct {
		name     string
		filename string
		pkgPath  string
		want     bool
	}{
		{"path match", "/tmp/mod/internal/repository/repo.go", "example.com/m/internal/repository", true},
		{"package match", "/tmp/mod/x/repo.go", "example.com/m/internal/repository", true},
		{"base name match", "/tmp/mod/x/code_allow.go", "example.com/m/x", true},
		{"no match", "/tmp/mod/x/code.go", "example.com/m/x", false},
		{"empty patterns", "/tmp/mod/x/code.go", "example.com/m/x", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := patterns
			if tc.name == "empty patterns" {
				p = nil
			}
			if got := MatchesFilePatterns(p, tc.filename, tc.pkgPath); got != tc.want {
				t.Fatalf("MatchesFilePatterns = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestMinSeverity(t *testing.T) {
	parseCases := []struct {
		raw     string
		want    Severity
		wantErr bool
	}{
		{"", SeverityAudit, false},
		{"blocking", SeverityBlocking, false},
		{"advisory", SeverityAdvisory, false},
		{"audit", SeverityAudit, false},
		{" blocking ", SeverityBlocking, false},
		{"off", "", true},
		{"bogus", "", true},
	}
	for _, tc := range parseCases {
		got, err := ParseMinSeverity(tc.raw)
		if tc.wantErr {
			if err == nil {
				t.Errorf("ParseMinSeverity(%q) = %q, want error", tc.raw, got)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("ParseMinSeverity(%q) = (%q, %v), want %q", tc.raw, got, err, tc.want)
		}
	}

	t.Setenv(EnvMinSeverity, "advisory")
	if got, err := LoadMinSeverity(); err != nil || got != SeverityAdvisory {
		t.Fatalf("LoadMinSeverity = (%q, %v), want advisory", got, err)
	}
	t.Setenv(EnvMinSeverity, "invalid")
	if _, err := LoadMinSeverity(); err == nil || !strings.Contains(err.Error(), EnvMinSeverity) {
		t.Fatalf("LoadMinSeverity invalid error = %v, want %s mention", err, EnvMinSeverity)
	}

	reportCases := []struct {
		sev  Severity
		min  Severity
		want bool
	}{
		{SeverityBlocking, SeverityBlocking, true},
		{SeverityAdvisory, SeverityBlocking, false},
		{SeverityAudit, SeverityBlocking, false},
		{SeverityBlocking, SeverityAdvisory, true},
		{SeverityAdvisory, SeverityAdvisory, true},
		{SeverityAudit, SeverityAdvisory, false},
		{SeverityBlocking, SeverityAudit, true},
		{SeverityAdvisory, SeverityAudit, true},
		{SeverityAudit, SeverityAudit, true},
		{SeverityOff, SeverityAudit, false},
		{Severity("unknown"), SeverityAudit, false},
		{SeverityBlocking, "", true},
	}
	for _, tc := range reportCases {
		if got := tc.sev.ReportAt(tc.min); got != tc.want {
			t.Errorf("%q.ReportAt(%q) = %v, want %v", tc.sev, tc.min, got, tc.want)
		}
	}
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
