package doctor

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/trems/go-engineering-kit/kit/internal/projectcfg"
)

func TestDoctorProjectConfigProvenanceAndFormats(t *testing.T) {
	requireLinters(t)
	dir := t.TempDir()
	writeCleanModule(t, dir)

	// Absent config -> path "none" in JSON, text, and markdown.
	_, code, rep := run(t, Options{Dir: dir, Format: "json", Env: baseEnv(t)})
	if code != 0 {
		t.Fatalf("absent code=%d problems=%v", code, rep.Problems)
	}
	if rep.ProjectConfig == nil || rep.ProjectConfig.Path != "none" {
		t.Fatalf("expected project_config.path=none, got %+v", rep.ProjectConfig)
	}
	absentText, code, _ := run(t, Options{Dir: dir, Format: "text", Env: baseEnv(t)})
	if code != 0 || !strings.Contains(absentText, "project config: none") {
		t.Fatalf("absent text output missing 'project config: none' (code=%d):\n%s", code, absentText)
	}
	absentMD, code, _ := run(t, Options{Dir: dir, Format: "markdown", Env: baseEnv(t)})
	if code != 0 || !strings.Contains(absentMD, "project config: `none`") {
		t.Fatalf("absent markdown output missing 'project config: `none`' (code=%d):\n%s", code, absentMD)
	}

	// Write project config with explicit empty tags and unenforced fields.
	sevPath := filepath.Join(dir, "sev.yaml")
	if err := os.WriteFile(sevPath, []byte("version: 1\nrules:\n  revive: advisory\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "gek.yaml")
	cfg := `version: 1
profile: strict
tags: []
multi_module: off
severity_config: sev.yaml
fail_on_advisory: true
fail_on_gate: true
clean_packages:
  - ./internal/clean/
`
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	env := append(baseEnv(t), "KIT_GO_TAGS=envtag", "GOFLAGS=-tags=goflag")

	outJSON, code, rep := run(t, Options{Dir: dir, Format: "json", Env: env})
	if code != 0 {
		t.Fatalf("project config code=%d problems=%v\n%s", code, rep.Problems, outJSON)
	}
	if rep.ProjectConfig == nil || filepath.Base(rep.ProjectConfig.Path) != "gek.yaml" {
		t.Fatalf("unexpected project_config: %+v", rep.ProjectConfig)
	}
	if rep.Profile != "strict" || rep.MultiModule != "off" || rep.TagSource != "project" || len(rep.Tags) != 0 {
		t.Fatalf("doctor did not apply project config: profile=%s multi=%s tags=%v[%s]",
			rep.Profile, rep.MultiModule, rep.Tags, rep.TagSource)
	}
	wantSources := map[string]string{
		"profile":          "project",
		"tags":             "project",
		"multi_module":     "project",
		"severity_config":  "project",
		"fail_on_advisory": "project",
		"fail_on_gate":     "project",
		"clean_packages":   "project",
	}
	for k, want := range wantSources {
		if got := rep.ProjectConfig.Sources[k]; got != want {
			t.Fatalf("source[%s]=%q, want %q (all: %+v)", k, got, want, rep.ProjectConfig.Sources)
		}
	}
	if !rep.ProjectConfig.Values.FailOnAdvisory || !rep.ProjectConfig.Values.FailOnGate ||
		!strings.HasSuffix(rep.ProjectConfig.Values.SeverityConfig, "sev.yaml") ||
		len(rep.ProjectConfig.Values.CleanPackages) != 1 || rep.ProjectConfig.Values.CleanPackages[0] != "internal/clean" {
		t.Fatalf("unexpected project_config values: %+v", rep.ProjectConfig.Values)
	}

	// Text and markdown display project config path, effective values, and provenance.
	outText, code, _ := run(t, Options{Dir: dir, Format: "text", Env: env})
	for _, want := range []string{"gek.yaml", "project", "sev.yaml", "fail_on_advisory: true", "fail_on_gate: true", "tags: none", "clean_packages: internal/clean [project]"} {
		if code != 0 || !strings.Contains(outText, want) {
			t.Fatalf("text output missing %q (code=%d):\n%s", want, code, outText)
		}
	}
	outMD, code, _ := run(t, Options{Dir: dir, Format: "markdown", Env: env})
	for _, want := range []string{"gek.yaml", "sev.yaml", "fail_on_advisory: true [project]", "fail_on_gate: true [project]", "tags: none [project]", "clean_packages: internal/clean [project]"} {
		if code != 0 || !strings.Contains(outMD, want) {
			t.Fatalf("markdown output missing %q (code=%d):\n%s", want, code, outMD)
		}
	}

	// JSON values.tags is present as [] (not omitted) for explicit empty tags,
	// and values.clean_packages contains normalized patterns.
	var rawDoc struct {
		ProjectConfig struct {
			Values map[string]json.RawMessage `json:"values"`
		} `json:"project_config"`
	}
	if err := json.Unmarshal([]byte(outJSON), &rawDoc); err != nil {
		t.Fatal(err)
	}
	if string(rawDoc.ProjectConfig.Values["tags"]) != "[]" {
		t.Fatalf("JSON project_config.values.tags = %q, want []", string(rawDoc.ProjectConfig.Values["tags"]))
	}
	var gotClean []string
	if err := json.Unmarshal(rawDoc.ProjectConfig.Values["clean_packages"], &gotClean); err != nil {
		t.Fatalf("invalid JSON project_config.values.clean_packages %q: %v", string(rawDoc.ProjectConfig.Values["clean_packages"]), err)
	}
	if len(gotClean) != 1 || gotClean[0] != "internal/clean" {
		t.Fatalf("JSON project_config.values.clean_packages = %v, want [internal/clean]", gotClean)
	}

	// Explicit CLI false overrides project true and shows source "flag" and false value in JSON and text.
	_, code, rep = run(t, Options{
		Dir:    dir,
		Format: "json",
		Env:    env,
		Set:    projectcfg.Presence{FailOnGate: true, FailOnAdvisory: true},
	})
	if code != 0 {
		t.Fatalf("override json code=%d", code)
	}
	if rep.ProjectConfig.Values.FailOnGate || rep.ProjectConfig.Sources["fail_on_gate"] != "flag" ||
		rep.ProjectConfig.Values.FailOnAdvisory || rep.ProjectConfig.Sources["fail_on_advisory"] != "flag" {
		t.Fatalf("CLI false override not reflected: %+v", rep.ProjectConfig)
	}
	outTextOverride, code, _ := run(t, Options{
		Dir:    dir,
		Format: "text",
		Env:    env,
		Set:    projectcfg.Presence{FailOnGate: true, FailOnAdvisory: true},
	})
	if code != 0 {
		t.Fatalf("override text code=%d", code)
	}
	if !strings.Contains(outTextOverride, "fail_on_gate: false [flag]") || !strings.Contains(outTextOverride, "fail_on_advisory: false [flag]") {
		t.Fatalf("text override missing explicit false [flag]:\n%s", outTextOverride)
	}

	// Check JSON shape contains project_config object.
	var doc map[string]any
	if err := json.Unmarshal([]byte(outJSON), &doc); err != nil {
		t.Fatal(err)
	}
	if _, ok := doc["project_config"]; !ok {
		t.Fatalf("JSON missing project_config key: %s", outJSON)
	}
}

func TestDoctorProjectConfigErrorsExit2(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	writeCleanModule(t, dir)

	// Invalid YAML -> exit 2.
	if err := os.WriteFile(filepath.Join(dir, "gek.yaml"), []byte("version: 2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, code, err := Run(ctx, Options{Dir: dir, Format: "json", Env: baseEnv(t)}); code != 2 || err == nil {
		t.Fatalf("invalid gek.yaml want exit 2, got %d err=%v", code, err)
	}

	// Ambiguous gek.yaml + .gek.yaml -> exit 2.
	if err := os.WriteFile(filepath.Join(dir, "gek.yaml"), []byte("version: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".gek.yaml"), []byte("version: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, code, err := Run(ctx, Options{Dir: dir, Format: "json", Env: baseEnv(t)}); code != 2 || err == nil {
		t.Fatalf("ambiguous config want exit 2, got %d err=%v", code, err)
	}

	// Missing explicit --gek-config -> exit 2.
	if _, code, err := Run(ctx, Options{
		Dir:          dir,
		Format:       "json",
		Env:          baseEnv(t),
		GekConfig:    filepath.Join(dir, "missing.yaml"),
		GekConfigSet: true,
	}); code != 2 || err == nil {
		t.Fatalf("missing explicit --gek-config want exit 2, got %d err=%v", code, err)
	}
}
