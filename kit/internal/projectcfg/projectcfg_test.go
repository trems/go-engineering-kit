package projectcfg

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func mustGitInit(t *testing.T, dir string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	cmd := exec.CommandContext(context.Background(), "git", "init", "-q", dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init %s: %v\n%s", dir, err, out)
	}
}

func shaHex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func TestParseValidMinimalAndFull(t *testing.T) {
	cfg, err := Parse([]byte("version: 1\n"), "gek.yaml")
	if err != nil {
		t.Fatalf("minimal valid config failed: %v", err)
	}
	if cfg.Version == nil || *cfg.Version != 1 {
		t.Fatalf("version = %v, want 1", cfg.Version)
	}
	if cfg.Profile != nil || cfg.Tags != nil || cfg.MultiModule != nil ||
		cfg.SeverityConfig != nil || cfg.FailOnAdvisory != nil || cfg.FailOnGate != nil {
		t.Fatalf("omitted fields must stay nil: %+v", cfg)
	}

	full := `version: 1
profile: strict
tags: []
multi_module: off
severity_config: ""
fail_on_advisory: false
fail_on_gate: true
`
	cfg, err = Parse([]byte(full), "gek.yaml")
	if err != nil {
		t.Fatalf("full valid config failed: %v", err)
	}
	if cfg.Profile == nil || *cfg.Profile != "strict" {
		t.Fatalf("profile = %v", cfg.Profile)
	}
	if cfg.Tags == nil || len(*cfg.Tags) != 0 {
		t.Fatalf("tags = %v, want non-nil empty slice", cfg.Tags)
	}
	if cfg.MultiModule == nil || *cfg.MultiModule != "off" {
		t.Fatalf("multi_module = %v", cfg.MultiModule)
	}
	if cfg.SeverityConfig == nil || *cfg.SeverityConfig != "" {
		t.Fatalf("severity_config = %v, want non-nil empty string", cfg.SeverityConfig)
	}
	if cfg.FailOnAdvisory == nil || *cfg.FailOnAdvisory {
		t.Fatalf("fail_on_advisory = %v, want explicit false", cfg.FailOnAdvisory)
	}
	if cfg.FailOnGate == nil || !*cfg.FailOnGate {
		t.Fatalf("fail_on_gate = %v, want explicit true", cfg.FailOnGate)
	}

	// Literal env-like syntax must not be interpolated.
	literal := "version: 1\nseverity_config: \"$HOME/sev.yaml\"\ntags:\n  - \"foo\"\n  - \"bar\"\n"
	cfg, err = Parse([]byte(literal), "gek.yaml")
	if err != nil {
		t.Fatalf("literal config failed: %v", err)
	}
	if cfg.SeverityConfig == nil || *cfg.SeverityConfig != "$HOME/sev.yaml" {
		t.Fatalf("env interpolation must not happen, got %q", *cfg.SeverityConfig)
	}
	if cfg.Tags == nil || !reflect.DeepEqual(*cfg.Tags, []string{"foo", "bar"}) {
		t.Fatalf("tags = %v, want [foo bar]", cfg.Tags)
	}
}

func TestParseRejectsInvalidYAML(t *testing.T) {
	cases := []struct {
		name string
		yaml string
	}{
		{"empty", ""},
		{"comment_only", "# just a comment\n"},
		{"root_list", "- version: 1\n"},
		{"root_scalar", "hello\n"},
		{"root_null", "null\n"},
		{"missing_version", "profile: standard\n"},
		{"version_zero", "version: 0\n"},
		{"version_two", "version: 2\n"},
		{"version_negative", "version: -1\n"},
		{"version_string", "version: \"1\"\n"},
		{"version_float", "version: 1.0\n"},
		{"version_bool", "version: true\n"},
		{"version_null", "version: null\n"},
		{"version_empty", "version:\n"},
		{"profile_null", "version: 1\nprofile: null\n"},
		{"profile_empty", "version: 1\nprofile: \"\"\n"},
		{"profile_bare_empty", "version: 1\nprofile:\n"},
		{"profile_invalid_enum", "version: 1\nprofile: extreme\n"},
		{"profile_int", "version: 1\nprofile: 123\n"},
		{"profile_bool", "version: 1\nprofile: true\n"},
		{"tags_null", "version: 1\ntags: null\n"},
		{"tags_empty_value", "version: 1\ntags:\n"},
		{"tags_string", "version: 1\ntags: integration\n"},
		{"tags_int_elem", "version: 1\ntags: [123]\n"},
		{"tags_bool_elem", "version: 1\ntags: [true]\n"},
		{"tags_null_elem", "version: 1\ntags: [null]\n"},
		{"tags_empty_elem", "version: 1\ntags: [\"\"]\n"},
		{"tags_ws_elem", "version: 1\ntags: [\"   \"]\n"},
		{"tags_nested_seq", "version: 1\ntags: [[a]]\n"},
		{"multi_module_null", "version: 1\nmulti_module: null\n"},
		{"multi_module_empty", "version: 1\nmulti_module: \"\"\n"},
		{"multi_module_invalid", "version: 1\nmulti_module: yes\n"},
		{"multi_module_bool", "version: 1\nmulti_module: false\n"},
		{"severity_config_null", "version: 1\nseverity_config: null\n"},
		{"severity_config_int", "version: 1\nseverity_config: 42\n"},
		{"severity_config_bool", "version: 1\nseverity_config: false\n"},
		{"fail_on_advisory_null", "version: 1\nfail_on_advisory: null\n"},
		{"fail_on_advisory_string", "version: 1\nfail_on_advisory: \"false\"\n"},
		{"fail_on_advisory_int", "version: 1\nfail_on_advisory: 0\n"},
		{"fail_on_gate_null", "version: 1\nfail_on_gate: null\n"},
		{"fail_on_gate_string", "version: 1\nfail_on_gate: \"true\"\n"},
		{"fail_on_gate_int", "version: 1\nfail_on_gate: 1\n"},
		{"unknown_key", "version: 1\nfoo: bar\n"},
		{"clean_packages_rejected", "version: 1\nclean_packages: [internal/core]\n"},
		{"duplicate_key_version", "version: 1\nversion: 1\n"},
		{"duplicate_key_profile", "version: 1\nprofile: standard\nprofile: strict\n"},
		{"merge_key_alias", "defaults: &d\n  profile: strict\nversion: 1\n<<: *d\n"},
		{"merge_key_direct", "version: 1\n<<: {profile: strict}\n"},
		{"multi_document", "version: 1\n---\nversion: 1\n"},
		{"malformed_yaml", "version: [1\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if cfg, err := Parse([]byte(tc.yaml), "gek.yaml"); err == nil {
				t.Fatalf("expected error for %s, got cfg=%+v", tc.name, cfg)
			}
		})
	}
}

func TestDiscoverGitRootAndNearestWins(t *testing.T) {
	ctx := context.Background()
	repo := t.TempDir()
	mustGitInit(t, repo)

	rootCfg := "version: 1\nprofile: strict\ntags: [root]\n"
	childCfg := "version: 1\nprofile: minimal\n"
	mustWrite(t, filepath.Join(repo, "gek.yaml"), rootCfg)
	mustWrite(t, filepath.Join(repo, "services", "api", "go.mod"), "module example.com/api\n\ngo 1.24\n")
	mustWrite(t, filepath.Join(repo, "services", "api", ".gek.yaml"), childCfg)
	mustWrite(t, filepath.Join(repo, "services", "worker", "go.mod"), "module example.com/worker\n\ngo 1.24\n")

	// Child with its own .gek.yaml picks child with NO inheritance from root.
	sel, err := Discover(ctx, filepath.Join(repo, "services", "api"), "", false)
	if err != nil {
		t.Fatalf("discover api: %v", err)
	}
	if filepath.Base(sel.Path) != ".gek.yaml" || !strings.HasSuffix(sel.Dir, filepath.Join("services", "api")) {
		t.Fatalf("api selected %q, want services/api/.gek.yaml", sel.Path)
	}
	if sel.Config.Tags != nil {
		t.Fatalf("child config must not inherit root tags: %+v", sel.Config)
	}
	if sel.SHA256 != shaHex(childCfg) || string(sel.RawBytes) != childCfg {
		t.Fatalf("raw bytes / sha mismatch")
	}

	// Sibling without own config walks up to Git root and finds root gek.yaml.
	sel, err = Discover(ctx, filepath.Join(repo, "services", "worker"), "", false)
	if err != nil {
		t.Fatalf("discover worker: %v", err)
	}
	if filepath.Base(sel.Path) != "gek.yaml" || sel.SHA256 != shaHex(rootCfg) {
		t.Fatalf("worker selected %q, want root gek.yaml", sel.Path)
	}

	// Config above Git root is never discovered.
	outer := t.TempDir()
	mustWrite(t, filepath.Join(outer, "gek.yaml"), "version: 1\nprofile: strict\n")
	inner := filepath.Join(outer, "repo")
	if err := os.MkdirAll(inner, 0o755); err != nil {
		t.Fatal(err)
	}
	mustGitInit(t, inner)
	sub := filepath.Join(inner, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	sel, err = Discover(ctx, sub, "", false)
	if err != nil {
		t.Fatalf("discover inner: %v", err)
	}
	if sel.Path != "" || sel.Config != nil {
		t.Fatalf("must not walk above git root, got %q", sel.Path)
	}
}

func TestDiscoverNonGitStopsAtGoModOrDir(t *testing.T) {
	ctx := context.Background()

	// Parent above go.mod must not be discovered outside Git.
	outer := t.TempDir()
	mustWrite(t, filepath.Join(outer, "gek.yaml"), "version: 1\nprofile: strict\n")
	mod := filepath.Join(outer, "mod")
	mustWrite(t, filepath.Join(mod, "go.mod"), "module example.com/m\n\ngo 1.24\n")
	sub := filepath.Join(mod, "pkg", "a")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	sel, err := Discover(ctx, sub, "", false)
	if err != nil {
		t.Fatalf("discover outside git without mod config: %v", err)
	}
	if sel.Path != "" {
		t.Fatalf("must stop at go.mod boundary, got %q", sel.Path)
	}

	// Config inside go.mod root IS discovered from a subdirectory.
	mustWrite(t, filepath.Join(mod, "gek.yaml"), "version: 1\nprofile: minimal\n")
	sel, err = Discover(ctx, sub, "", false)
	if err != nil {
		t.Fatalf("discover outside git with mod config: %v", err)
	}
	if sel.Path == "" || filepath.Base(sel.Path) != "gek.yaml" {
		t.Fatalf("expected mod/gek.yaml, got %q", sel.Path)
	}

	// No Git and no go.mod: inspect ONLY dir, never parent.
	noRoot := t.TempDir()
	mustWrite(t, filepath.Join(noRoot, "gek.yaml"), "version: 1\nprofile: strict\n")
	leaf := filepath.Join(noRoot, "leaf")
	if err := os.MkdirAll(leaf, 0o755); err != nil {
		t.Fatal(err)
	}
	sel, err = Discover(ctx, leaf, "", false)
	if err != nil {
		t.Fatalf("discover no-root: %v", err)
	}
	if sel.Path != "" {
		t.Fatalf("no-root must inspect only dir, got %q", sel.Path)
	}
}

func TestDiscoverAmbiguousInvalidExplicitAndSpaces(t *testing.T) {
	ctx := context.Background()

	// Both names in same directory -> ambiguity error.
	ambDir := t.TempDir()
	mustGitInit(t, ambDir)
	mustWrite(t, filepath.Join(ambDir, "gek.yaml"), "version: 1\n")
	mustWrite(t, filepath.Join(ambDir, ".gek.yaml"), "version: 1\n")
	if _, err := Discover(ctx, ambDir, "", false); err == nil {
		t.Fatal("expected ambiguity error when both gek.yaml and .gek.yaml exist")
	}

	// Invalid nearest config must NOT fall through to valid parent.
	repo := t.TempDir()
	mustGitInit(t, repo)
	mustWrite(t, filepath.Join(repo, "gek.yaml"), "version: 1\nprofile: strict\n")
	mustWrite(t, filepath.Join(repo, "sub", "gek.yaml"), "version: 99\n")
	if _, err := Discover(ctx, filepath.Join(repo, "sub"), "", false); err == nil {
		t.Fatal("expected error for invalid nearest config (no fallthrough)")
	}

	// Directory named gek.yaml must NOT fall through.
	dirCfg := t.TempDir()
	mustGitInit(t, dirCfg)
	mustWrite(t, filepath.Join(dirCfg, "gek.yaml"), "version: 1\n")
	if err := os.MkdirAll(filepath.Join(dirCfg, "sub", "gek.yaml"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Discover(ctx, filepath.Join(dirCfg, "sub"), "", false); err == nil {
		t.Fatal("expected error when nearest gek.yaml is a directory")
	}

	// Explicit --gek-config overrides ambiguity and resolves CWD-relative with spaces.
	spaceDir := filepath.Join(t.TempDir(), "dir with spaces")
	explicitFile := filepath.Join(spaceDir, "custom gek.yaml")
	mustWrite(t, explicitFile, "version: 1\nprofile: minimal\n")
	oldWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(spaceDir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(oldWD) }()

	sel, err := Discover(ctx, ambDir, "custom gek.yaml", true)
	if err != nil {
		t.Fatalf("explicit CWD-relative config failed: %v", err)
	}
	if !sel.FromFlag || filepath.Base(sel.Path) != "custom gek.yaml" {
		t.Fatalf("unexpected explicit selection: %+v", sel)
	}

	// Explicit symlink resolves to canonical physical target.
	linkPath := filepath.Join(spaceDir, "link.yaml")
	if err := os.Symlink(explicitFile, linkPath); err != nil {
		t.Fatal(err)
	}
	selLink, err := Discover(ctx, ambDir, linkPath, true)
	if err != nil {
		t.Fatalf("explicit symlink failed: %v", err)
	}
	if selLink.Path != sel.Path {
		t.Fatalf("symlink path %q != canonical %q", selLink.Path, sel.Path)
	}

	// Explicit empty / whitespace / missing / directory fail closed.
	for name, bad := range map[string]string{
		"empty":      "",
		"whitespace": "   ",
		"missing":    filepath.Join(spaceDir, "nope.yaml"),
		"dir":        spaceDir,
	} {
		if _, err := Discover(ctx, ambDir, bad, true); err == nil {
			t.Fatalf("expected error for explicit %s (%q)", name, bad)
		}
	}

	// Cancelled context fails closed.
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Discover(cctx, ambDir, "", false); err == nil {
		t.Fatal("expected error on cancelled context")
	}
}

func TestResolvePrecedenceAndExplicitZeroValues(t *testing.T) {
	cfgDir := t.TempDir()
	sevFile := filepath.Join(cfgDir, "sev.yaml")
	mustWrite(t, sevFile, "version: 1\nrules:\n  revive: advisory\n")

	sel, err := Discover(context.Background(), cfgDir, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if sel.Config != nil {
		t.Fatal("expected absent config")
	}

	// Absent config preserves defaults and env tag fallback.
	res, err := Resolve(sel, Input{Env: []string{"KIT_GO_TAGS=envtag", "GOFLAGS=-tags=goflag"}})
	if err != nil {
		t.Fatalf("resolve absent: %v", err)
	}
	if res.Profile != "standard" || res.ProfileSource != "default" ||
		res.MultiModule != "auto" || res.MultiSource != "default" ||
		!reflect.DeepEqual(res.Tags, []string{"envtag"}) || res.TagSource != "KIT_GO_TAGS" ||
		res.ClearEnvTags || res.FailOnAdvisory || res.FailOnGate {
		t.Fatalf("unexpected absent resolve: %+v", res)
	}

	// Write full project config.
	cfgText := `version: 1
profile: strict
tags: []
multi_module: off
severity_config: sev.yaml
fail_on_advisory: true
fail_on_gate: true
`
	mustWrite(t, filepath.Join(cfgDir, "gek.yaml"), cfgText)
	sel, err = Discover(context.Background(), cfgDir, "", false)
	if err != nil {
		t.Fatal(err)
	}

	// Project values apply; tags: [] clears KIT_GO_TAGS and GOFLAGS.
	res, err = Resolve(sel, Input{Env: []string{"KIT_GO_TAGS=envtag", "GOFLAGS=-tags=goflag"}})
	if err != nil {
		t.Fatalf("resolve project: %v", err)
	}
	if res.Profile != "strict" || res.ProfileSource != "project" {
		t.Fatalf("profile = %q [%s]", res.Profile, res.ProfileSource)
	}
	if len(res.Tags) != 0 || res.TagSource != "project" || !res.ClearEnvTags {
		t.Fatalf("tags = %v [%s] clear=%v", res.Tags, res.TagSource, res.ClearEnvTags)
	}
	if res.MultiModule != "off" || res.MultiSource != "project" {
		t.Fatalf("multi_module = %q [%s]", res.MultiModule, res.MultiSource)
	}
	if res.SeverityConfig != sel.Dir+string(filepath.Separator)+"sev.yaml" || res.SeveritySource != "project" {
		t.Fatalf("severity_config = %q [%s], want dir-relative %s", res.SeverityConfig, res.SeveritySource, sevFile)
	}
	if !res.FailOnAdvisory || res.AdvisorySource != "project" || !res.FailOnGate || res.GateSource != "project" {
		t.Fatalf("bools = adv:%v[%s] gate:%v[%s]", res.FailOnAdvisory, res.AdvisorySource, res.FailOnGate, res.GateSource)
	}

	// Explicit CLI flags equal to defaults / zero values override project config.
	res, err = Resolve(sel, Input{
		Profile:        "standard",
		Tags:           "",
		MultiModule:    "auto",
		SeverityConfig: "",
		FailOnAdvisory: false,
		FailOnGate:     false,
		Env:            []string{"KIT_GO_TAGS=envtag", "GOFLAGS=-tags=goflag"},
		Set: Presence{
			Profile:        true,
			Tags:           true,
			MultiModule:    true,
			SeverityConfig: true,
			FailOnAdvisory: true,
			FailOnGate:     true,
		},
	})
	if err != nil {
		t.Fatalf("resolve explicit CLI overrides: %v", err)
	}
	if res.Profile != "standard" || res.ProfileSource != "flag" ||
		res.MultiModule != "auto" || res.MultiSource != "flag" ||
		res.SeverityConfig != "" || res.SeveritySource != "flag" ||
		len(res.Tags) != 0 || res.TagSource != "flag" || !res.ClearEnvTags ||
		res.FailOnAdvisory || res.AdvisorySource != "flag" ||
		res.FailOnGate || res.GateSource != "flag" {
		t.Fatalf("explicit CLI overrides failed: %+v", res)
	}

	// Explicit empty --profile / --multi-module are invalid, not fallback.
	if _, err := Resolve(sel, Input{Profile: "", Set: Presence{Profile: true}}); err == nil {
		t.Fatal("expected error for explicit empty --profile")
	}
	if _, err := Resolve(sel, Input{MultiModule: "", Set: Presence{MultiModule: true}}); err == nil {
		t.Fatal("expected error for explicit empty --multi-module")
	}

	// Internal caller without Presence metadata keeps non-empty option values.
	res, err = Resolve(sel, Input{
		Profile:     "minimal",
		MultiModule: "on",
		Tags:        "caller1,caller2",
		Env:         []string{"KIT_GO_TAGS=envtag"},
	})
	if err != nil {
		t.Fatalf("resolve internal caller: %v", err)
	}
	if res.Profile != "minimal" || res.MultiModule != "on" || !reflect.DeepEqual(res.Tags, []string{"caller1", "caller2"}) {
		t.Fatalf("internal caller options overridden: %+v", res)
	}

	// Explicit empty severity_config: "" keeps project provenance.
	emptySevDir := t.TempDir()
	mustWrite(t, filepath.Join(emptySevDir, "gek.yaml"), "version: 1\nseverity_config: \"\"\n")
	emptySevSel, err := Discover(context.Background(), emptySevDir, "", false)
	if err != nil {
		t.Fatal(err)
	}
	res, err = Resolve(emptySevSel, Input{})
	if err != nil {
		t.Fatalf("resolve empty severity_config: %v", err)
	}
	if res.SeverityConfig != "" || res.SeveritySource != "project" {
		t.Fatalf("explicit empty severity_config = %q [%s], want \"\" [project]", res.SeverityConfig, res.SeveritySource)
	}

	// Non-empty missing project severity_config fails closed.
	badDir := t.TempDir()
	mustWrite(t, filepath.Join(badDir, "gek.yaml"), "version: 1\nseverity_config: missing.yaml\n")
	badSel, err := Discover(context.Background(), badDir, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve(badSel, Input{}); err == nil {
		t.Fatal("expected error for missing project severity_config")
	}
	// Explicit --severity-config="" clears missing project severity_config.
	if _, err := Resolve(badSel, Input{SeverityConfig: "", Set: Presence{SeverityConfig: true}}); err != nil {
		t.Fatalf("explicit empty severity override should clear missing project file: %v", err)
	}

	// Project tags omitted preserves KIT_GO_TAGS and GOFLAGS fallback.
	omitDir := t.TempDir()
	mustWrite(t, filepath.Join(omitDir, "gek.yaml"), "version: 1\nprofile: strict\n")
	omitSel, err := Discover(context.Background(), omitDir, "", false)
	if err != nil {
		t.Fatal(err)
	}
	res, err = Resolve(omitSel, Input{Env: []string{"GOFLAGS=-mod=readonly -tags=fromgoflags"}})
	if err != nil {
		t.Fatalf("resolve omitted tags: %v", err)
	}
	if !reflect.DeepEqual(res.Tags, []string{"fromgoflags"}) || res.TagSource != "GOFLAGS" || res.ClearEnvTags {
		t.Fatalf("omitted project tags should keep GOFLAGS fallback: %+v", res)
	}

	// KIT_GO_TAGS=" , " must NOT fall through to GOFLAGS (matches ResolveTags/ResolveTagsSource).
	res, err = Resolve(omitSel, Input{Env: []string{"KIT_GO_TAGS= , ", "GOFLAGS=-tags=fromgoflags"}})
	if err != nil {
		t.Fatalf("resolve blank KIT_GO_TAGS: %v", err)
	}
	if len(res.Tags) != 0 || res.TagSource != "none" || res.ClearEnvTags {
		t.Fatalf("blank KIT_GO_TAGS must not fall through to GOFLAGS: %+v", res)
	}

	// Quoted GOFLAGS token is tokenized identically to runner's splitShellish.
	res, err = Resolve(omitSel, Input{Env: []string{`GOFLAGS="-tags=quoted"`}})
	if err != nil {
		t.Fatalf("resolve quoted GOFLAGS: %v", err)
	}
	if !reflect.DeepEqual(res.Tags, []string{"quoted"}) || res.TagSource != "GOFLAGS" {
		t.Fatalf("quoted GOFLAGS tag = %v [%s], want [quoted] [GOFLAGS]", res.Tags, res.TagSource)
	}
}

func TestDiscoverBrokenSymlinkAndSymlinkedGoMod(t *testing.T) {
	ctx := context.Background()

	// Broken symlink as nearest gek.yaml must fail closed (not fall through).
	repo := t.TempDir()
	mustGitInit(t, repo)
	mustWrite(t, filepath.Join(repo, "gek.yaml"), "version: 1\nprofile: strict\n")
	sub := filepath.Join(repo, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(sub, "does-not-exist.yaml"), filepath.Join(sub, "gek.yaml")); err != nil {
		t.Fatal(err)
	}
	if _, err := Discover(ctx, sub, "", false); err == nil {
		t.Fatal("expected error for broken symlink nearest gek.yaml")
	}

	// Symlinked go.mod stops discovery outside Git (must not walk above module root).
	outer := t.TempDir()
	mustWrite(t, filepath.Join(outer, "gek.yaml"), "version: 1\nprofile: strict\n")
	realMod := filepath.Join(outer, "real-mod")
	mustWrite(t, filepath.Join(realMod, "go.mod"), "module example.com/sym\n\ngo 1.24\n")
	mod := filepath.Join(outer, "mod")
	leaf := filepath.Join(mod, "pkg")
	if err := os.MkdirAll(leaf, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(realMod, "go.mod"), filepath.Join(mod, "go.mod")); err != nil {
		t.Fatal(err)
	}
	sel, err := Discover(ctx, leaf, "", false)
	if err != nil {
		t.Fatalf("discover symlinked go.mod: %v", err)
	}
	if sel.Path != "" {
		t.Fatalf("symlinked go.mod must bound discovery, got %q", sel.Path)
	}

	// Unreadable (chmod 0000) ancestor dir must fail closed, not fall through (skip if root).
	if os.Geteuid() != 0 {
		permRepo := t.TempDir()
		mustGitInit(t, permRepo)
		mustWrite(t, filepath.Join(permRepo, "gek.yaml"), "version: 1\nprofile: strict\n")
		locked := filepath.Join(permRepo, "locked")
		mustWrite(t, filepath.Join(locked, "gek.yaml"), "version: 1\nprofile: minimal\n")
		if err := os.Chmod(locked, 0o000); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = os.Chmod(locked, 0o755) }()
		if _, err := Discover(ctx, locked, "", false); err == nil {
			t.Fatal("expected error when nearest directory is unreadable")
		}
	}
}
