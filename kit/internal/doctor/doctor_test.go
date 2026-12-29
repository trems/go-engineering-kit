package doctor

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// baseEnv returns the process env without tag sources, so tests are
// deterministic regardless of the ambient GOFLAGS/KIT_GO_TAGS.
func baseEnv(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "KIT_GO_TAGS=") || strings.HasPrefix(kv, "GOFLAGS=") {
			continue
		}
		out = append(out, kv)
	}
	return out
}

func writeT(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func run(t *testing.T, opts Options) (string, int, Report) {
	t.Helper()
	out, code, err := Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("Run: %v\n%s", err, out)
	}
	var rep Report
	if opts.Format == "json" {
		if err := json.Unmarshal([]byte(out), &rep); err != nil {
			t.Fatalf("invalid JSON: %v\n%s", err, out)
		}
	}
	return out, code, rep
}

func requireLinters(t *testing.T) {
	t.Helper()
	for _, name := range []string{"go", "golangci-lint"} {
		if _, err := exec.LookPath(name); err != nil {
			t.Skipf("%s not installed", name)
		}
	}
}

func writeCleanModule(t *testing.T, dir string) {
	t.Helper()
	writeT(t, filepath.Join(dir, "go.mod"), "module example.com/clean\n\ngo 1.26\n")
	writeT(t, filepath.Join(dir, "main.go"), "package main\n\nfunc main() {}\n")
}

func toolOf(t *testing.T, rep Report, name string) Tool {
	t.Helper()
	for _, tl := range rep.Tools {
		if tl.Name == name {
			return tl
		}
	}
	t.Fatalf("no %s in tools: %+v", name, rep.Tools)
	return Tool{}
}

// TestDoctorCleanRepo: a single-module repo with no local config reports the
// embedded profile source and exits 0.
func TestDoctorCleanRepo(t *testing.T) {
	requireLinters(t)
	dir := t.TempDir()
	writeCleanModule(t, dir)
	_, code, rep := run(t, Options{Dir: dir, Format: "json", Env: baseEnv(t)})
	if code != 0 {
		t.Fatalf("code=%d problems=%v", code, rep.Problems)
	}
	mr := rep.Modules[0]
	if mr.GolangciConfig != "embedded:standard" || mr.GolangciSource != "embedded" {
		t.Fatalf("config: %+v", mr)
	}
	ac := toolOf(t, rep, "archcheck")
	if ac.Required || !ac.Found || ac.Source != "built-in" {
		t.Fatalf("archcheck must be optional and built-in without an archcheck config: %+v", ac)
	}
	if toolOf(t, rep, "go").Version == "" {
		t.Fatal("go version not reported")
	}
	if !strings.Contains(toolOf(t, rep, "golangci-lint").Version, "version") {
		t.Fatalf("golangci-lint version: %q", toolOf(t, rep, "golangci-lint").Version)
	}
}

// TestDoctorDecoyCwdIgnored pins the no-implicit-CWD-discovery rule: a decoy
// profiles/ tree and bin/archcheck in the CWD are never consulted.
func TestDoctorDecoyCwdIgnored(t *testing.T) {
	decoy := t.TempDir()
	writeT(t, filepath.Join(decoy, "profiles", "standard", ".golangci.yml"), "decoy: true\n")
	writeT(t, filepath.Join(decoy, "bin", "archcheck"), "#!/bin/sh\n")
	if err := os.Chmod(filepath.Join(decoy, "bin", "archcheck"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(decoy)

	dir := t.TempDir()
	writeCleanModule(t, dir)
	writeT(t, filepath.Join(dir, "archcheck.yaml"), "rules: {}\n")
	// PATH without go/golangci-lint: decoy CWD bin/archcheck must never be
	// consulted; archcheck resolves to built-in instead of the decoy.
	env := []string{"PATH=/nonexistent-doctor-test"}
	out, code, rep := run(t, Options{Dir: dir, Format: "json", Env: env})
	if code != 1 {
		t.Fatalf("code=%d\n%s", code, out)
	}
	if rep.Modules[0].GolangciSource != "embedded" {
		t.Fatalf("decoy CWD profiles/ leaked: %+v", rep.Modules[0])
	}
	ac := toolOf(t, rep, "archcheck")
	if !ac.Found || !ac.Required || ac.Source != "built-in" {
		t.Fatalf("archcheck must be required and built-in: %+v", ac)
	}
	if strings.Contains(out, filepath.Join(decoy, "bin", "archcheck")) {
		t.Fatal("decoy archcheck leaked into the report")
	}
}

// TestDoctorCoverageProblems: a partial go.work plus orphan .go files fail
// with exit 1, and --multi-module off opts out (exit 0).
func TestDoctorCoverageProblems(t *testing.T) {
	requireLinters(t)

	// Coverage repo: no root go.mod, two nested modules, a go.work that
	// covers only one of them and names a missing dir, plus an orphan file.
	dir := t.TempDir()
	writeT(t, filepath.Join(dir, "sub", "go.mod"), "module example.com/sub\n\ngo 1.26\n")
	writeT(t, filepath.Join(dir, "sub", "x.go"), "package sub\n")
	writeT(t, filepath.Join(dir, "other", "go.mod"), "module example.com/other\n\ngo 1.26\n")
	writeT(t, filepath.Join(dir, "other", "y.go"), "package other\n")
	writeT(t, filepath.Join(dir, "go.work"), "go 1.26\n\nuse (\n\t./sub\n\t./missing\n)\n")
	writeT(t, filepath.Join(dir, "loose", "loose.go"), "package loose\n")

	opts := Options{Dir: dir, Format: "json", Env: baseEnv(t)}
	_, code, rep := run(t, opts)
	if code != 1 {
		t.Fatalf("code=%d problems=%v", code, rep.Problems)
	}
	joined := strings.Join(rep.Problems, "\n")
	if !strings.Contains(joined, "missing use entries for other") ||
		!strings.Contains(joined, "invalid use entries") ||
		!strings.Contains(joined, "loose/loose.go") {
		t.Fatalf("problems incomplete: %v", rep.Problems)
	}
	if rep.GoWork == nil || len(rep.GoWork.Missing) != 1 || len(rep.GoWork.Invalid) != 1 {
		t.Fatalf("go.work report: %+v", rep.GoWork)
	}
	if len(rep.Orphans) != 1 || rep.Orphans[0] != "loose/loose.go" {
		t.Fatalf("orphans: %v", rep.Orphans)
	}

	// Opt-out repo: a root module with a partial go.work fails under auto
	// but --multi-module off skips coverage entirely (exit 0).
	off := t.TempDir()
	writeT(t, filepath.Join(off, "go.mod"), "module example.com/root\n\ngo 1.26\n")
	writeT(t, filepath.Join(off, "sub", "go.mod"), "module example.com/sub\n\ngo 1.26\n")
	writeT(t, filepath.Join(off, "go.work"), "go 1.26\n\nuse .\n")
	if _, code, rep = run(t, Options{Dir: off, Format: "json", Env: baseEnv(t)}); code != 1 {
		t.Fatalf("auto code=%d problems=%v", code, rep.Problems)
	}
	opts = Options{Dir: off, Format: "json", Env: baseEnv(t), MultiModule: "off"}
	_, code, rep = run(t, opts)
	if code != 0 {
		t.Fatalf("multi-module off code=%d problems=%v", code, rep.Problems)
	}
	if rep.GoWork != nil || rep.Orphans != nil {
		t.Fatal("multi-module off must skip coverage checks")
	}
}

// TestDoctorArchcheckBuiltInWithConfig: an archcheck config makes archcheck
// required, and the built-in `gek archcheck` satisfies it with zero external
// archcheck binary on PATH.
func TestDoctorArchcheckBuiltInWithConfig(t *testing.T) {
	requireLinters(t)
	dir := t.TempDir()
	writeCleanModule(t, dir)
	writeT(t, filepath.Join(dir, "archcheck.yaml"), "version: 1\n")
	_, code, rep := run(t, Options{Dir: dir, Format: "json", Env: baseEnv(t)})
	if code != 0 {
		t.Fatalf("code=%d problems=%v", code, rep.Problems)
	}
	ac := toolOf(t, rep, "archcheck")
	if !ac.Required || !ac.Found || ac.Source != "built-in" || ac.Version == "" {
		t.Fatalf("archcheck: %+v", ac)
	}
}

// TestDoctorFormats: all three formats render, JSON parses, markdown is
// structured.
func TestDoctorFormats(t *testing.T) {
	requireLinters(t)
	dir := t.TempDir()
	writeCleanModule(t, dir)
	base := Options{Dir: dir, Env: baseEnv(t)}

	out, code, _ := run(t, base)
	if code != 0 || !strings.Contains(out, "gek doctor") {
		t.Fatalf("text output: code=%d\n%s", code, out)
	}
	outJSON, code, _ := run(t, Options{Dir: dir, Format: "json", Env: baseEnv(t)})
	if code != 0 {
		t.Fatalf("json code=%d", code)
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(outJSON), &raw); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	outMD, code, _ := run(t, Options{Dir: dir, Format: "markdown", Env: baseEnv(t)})
	if code != 0 || !strings.HasPrefix(outMD, "# gek doctor") {
		t.Fatalf("markdown output: code=%d\n%s", code, outMD)
	}
}

// TestDoctorTags: tag resolution order flag > KIT_GO_TAGS > GOFLAGS > none.
func TestDoctorTags(t *testing.T) {
	requireLinters(t)
	dir := t.TempDir()
	writeCleanModule(t, dir)

	_, code, rep := run(t, Options{Dir: dir, Format: "json", Env: baseEnv(t)})
	if code != 0 || rep.TagSource != "none" {
		t.Fatalf("none: code=%d src=%s", code, rep.TagSource)
	}
	_, code, rep = run(t, Options{Dir: dir, Format: "json", Env: baseEnv(t), Tags: "integration"})
	if code != 0 || rep.TagSource != "flag" || len(rep.Tags) != 1 || rep.Tags[0] != "integration" {
		t.Fatalf("flag: code=%d %+v", code, rep.Tags)
	}
	env := append(baseEnv(t), "KIT_GO_TAGS=e2e")
	_, _, rep = run(t, Options{Dir: dir, Format: "json", Env: env})
	if rep.TagSource != "KIT_GO_TAGS" || len(rep.Tags) != 1 || rep.Tags[0] != "e2e" {
		t.Fatalf("KIT_GO_TAGS: %+v %s", rep.Tags, rep.TagSource)
	}
	env = append(baseEnv(t), "GOFLAGS=-mod=readonly -tags=slow")
	_, _, rep = run(t, Options{Dir: dir, Format: "json", Env: env})
	if rep.TagSource != "GOFLAGS" || len(rep.Tags) != 1 || rep.Tags[0] != "slow" {
		t.Fatalf("GOFLAGS: %+v %s", rep.Tags, rep.TagSource)
	}
}

// TestDoctorInvalidInput: fail-closed exit 2 for bad flags, dirs and
// cancellation.
func TestDoctorInvalidInput(t *testing.T) {
	dir := t.TempDir()
	writeCleanModule(t, dir)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	cases := []struct {
		opts Options
		ctx  context.Context
	}{
		{Options{Dir: dir, Profile: "bogus"}, context.Background()},
		{Options{Dir: dir, Format: "yaml"}, context.Background()},
		{Options{Dir: dir, MultiModule: "maybe"}, context.Background()},
		{Options{Dir: filepath.Join(dir, "nope")}, context.Background()},
		{Options{Dir: dir, KitRoot: filepath.Join(dir, "nope")}, context.Background()},
		{Options{Dir: dir, Config: filepath.Join(dir, "nope.yml")}, context.Background()},
		{Options{Dir: dir, ArchcheckBin: dir}, context.Background()},
		{Options{Dir: dir}, ctx},
	}
	for i, tc := range cases {
		_, code, err := Run(tc.ctx, tc.opts)
		if err == nil || code != 2 {
			t.Fatalf("case %d: want exit 2, got code=%d err=%v", i, code, err)
		}
	}
}

// TestDoctorEnvIsolatesTools: with a PATH that contains nothing, no external
// tool is found and no version probe runs (empty versions), even though this
// host's real PATH has go/golangci-lint. Built-in archcheck remains found.
func TestDoctorEnvIsolatesTools(t *testing.T) {
	dir := t.TempDir()
	writeCleanModule(t, dir)
	_, code, rep := run(t, Options{Dir: dir, Format: "json", Env: []string{"PATH=/nonexistent-doctor-test"}})
	if code != 1 {
		t.Fatalf("code=%d problems=%v", code, rep.Problems)
	}
	for _, name := range []string{"go", "golangci-lint", "git"} {
		tl := toolOf(t, rep, name)
		if tl.Found || tl.Path != "" {
			t.Fatalf("%s leaked from the process PATH: %+v", name, tl)
		}
		if tl.Version != "" {
			t.Fatalf("%s version probed despite missing from env PATH: %+v", name, tl)
		}
	}
	ac := toolOf(t, rep, "archcheck")
	if !ac.Found || ac.Source != "built-in" {
		t.Fatalf("built-in archcheck must not depend on PATH: %+v", ac)
	}
}

// TestDoctorCgoRaceNote: CGO_ENABLED=0 surfaces a non-blocking race note;
// CGO_ENABLED=1 stays silent and never affects the exit code.
func TestDoctorCgoRaceNote(t *testing.T) {
	requireLinters(t)
	dir := t.TempDir()
	writeCleanModule(t, dir)

	env := append(baseEnv(t), "CGO_ENABLED=0")
	out, code, rep := run(t, Options{Dir: dir, Format: "json", Env: env})
	if code != 0 {
		t.Fatalf("CGO_ENABLED=0 must not block: code=%d problems=%v", code, rep.Problems)
	}
	if rep.CgoEnabled != "0" || rep.RaceNote == "" || !strings.Contains(out, "CGO_ENABLED=0") {
		t.Fatalf("race note not rendered: cgo=%q note=%q\n%s", rep.CgoEnabled, rep.RaceNote, out)
	}
	env = append(baseEnv(t), "CGO_ENABLED=1")
	_, code, rep = run(t, Options{Dir: dir, Format: "json", Env: env})
	if code != 0 || rep.CgoEnabled != "1" || rep.RaceNote != "" {
		t.Fatalf("CGO_ENABLED=1: code=%d cgo=%q note=%q", code, rep.CgoEnabled, rep.RaceNote)
	}
}

// TestDoctorMidRunCancel: cancellation during the version probes must exit 2
// with a context error, not a (partial) healthy report. Relies on
// golangci-lint startup being slower than the deadline.
func TestDoctorMidRunCancel(t *testing.T) {
	requireLinters(t)
	dir := t.TempDir()
	writeCleanModule(t, dir)
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()
	out, code, err := Run(ctx, Options{Dir: dir, Format: "json", Env: baseEnv(t)})
	if code != 2 || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("want exit 2 + DeadlineExceeded, got code=%d err=%v\n%s", code, err, out)
	}
}

// TestDoctorExplicitConfigFlag: an explicit config is honored with source
// flag for every module.
func TestDoctorExplicitConfigFlag(t *testing.T) {
	dir := t.TempDir()
	writeCleanModule(t, dir)
	cfg := filepath.Join(t.TempDir(), "custom.yml")
	writeT(t, cfg, "version: \"2\"\n")
	_, code, rep := run(t, Options{Dir: dir, Format: "json", Config: cfg, Env: baseEnv(t)})
	if code != 0 {
		t.Fatalf("code=%d problems=%v", code, rep.Problems)
	}
	if rep.Modules[0].GolangciConfig != cfg || rep.Modules[0].GolangciSource != "flag" {
		t.Fatalf("config: %+v", rep.Modules[0])
	}
}
