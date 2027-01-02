package doctor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/trems/go-engineering-kit/kit/internal/modules"
	"github.com/trems/go-engineering-kit/kit/internal/version"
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

func writeFakeExec(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	writeT(t, p, "#!/bin/sh\nset -eu\n"+body+"\n")
	if err := os.Chmod(p, 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

func makeFakeToolchain(t *testing.T, goBanner, glBanner, verifyLog string) []string {
	t.Helper()
	binDir := t.TempDir()
	writeFakeExec(t, binDir, "go", fmt.Sprintf(`if [ "${1:-}" = "version" ]; then printf '%%s\n' %s; exit 0; fi
if [ "${1:-}" = "env" ] && [ "${2:-}" = "-json" ]; then
  printf '{"GOOS":"%%s","GOARCH":"%%s","CGO_ENABLED":"%%s"}\n' "${GOOS:-darwin}" "${GOARCH:-arm64}" "${CGO_ENABLED:-1}"
  exit 0
fi
exit 0`, shellQuote(goBanner)))
	var verifyHook string
	if verifyLog != "" {
		verifyHook = fmt.Sprintf(`printf '%%s\n' "$@" >> %s; printf -- '---\n' >> %s`, shellQuote(verifyLog), shellQuote(verifyLog))
	}
	writeFakeExec(t, binDir, "golangci-lint", fmt.Sprintf(`case "${1:-}" in
  version)
    printf '%%s\n' %s
    exit 0
    ;;
  config)
    if [ "${2:-}" = "verify" ]; then
      %s
      cfg=""
      while [ "$#" -gt 0 ]; do
        if [ "$1" = "-c" ] && [ "$#" -ge 2 ]; then
          cfg="$2"
          shift 2
          continue
        fi
        shift
      done
      if [ -z "$cfg" ] || [ ! -f "$cfg" ]; then
        printf 'config file missing: %%s\n' "$cfg" >&2
        exit 3
      fi
      exit 0
    fi
    ;;
esac
printf 'unexpected args: %%s\n' "$*" >&2
exit 2`, shellQuote(glBanner), verifyHook))
	return []string{"PATH=" + binDir}
}

func matchingGoBanner() string {
	return fmt.Sprintf("go version go%s darwin/arm64", version.SupportedGo)
}

func matchingGLBanner() string {
	return fmt.Sprintf("golangci-lint has version %s built with go%s from v%s on 2026-01-01T00:00:00Z",
		version.SupportedGolangciLint, version.SupportedGo, version.SupportedGolangciLint)
}

// TestDoctorEmbeddedMaterializedAndCleaned: embedded:standard is never passed
// as a literal filename to golangci-lint config verify, and its temp file is
// removed after Run returns.
func TestDoctorEmbeddedMaterializedAndCleaned(t *testing.T) {
	dir := t.TempDir()
	writeCleanModule(t, dir)
	logPath := filepath.Join(t.TempDir(), "verify.log")
	env := makeFakeToolchain(t, matchingGoBanner(), matchingGLBanner(), logPath)

	out, code, rep := run(t, Options{Dir: dir, Format: "json", Env: env})
	if code != 0 {
		t.Fatalf("code=%d problems=%v warnings=%v\n%s", code, rep.Problems, rep.Warnings, out)
	}
	if len(rep.Warnings) != 0 {
		t.Fatalf("matching toolchain and embedded profile must not warn: %v", rep.Warnings)
	}
	logBytes, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("golangci-lint config verify was not invoked: %v", err)
	}
	logStr := string(logBytes)
	if strings.Contains(logStr, "embedded:") {
		t.Fatalf("embedded sentinel passed literally to config verify:\n%s", logStr)
	}
	lines := strings.Split(strings.TrimSpace(logStr), "\n")
	var cfgPath string
	for i := 0; i+1 < len(lines); i++ {
		if lines[i] == "-c" {
			cfgPath = lines[i+1]
			break
		}
	}
	if cfgPath == "" {
		t.Fatalf("no -c <path> recorded in verify log:\n%s", logStr)
	}
	if _, err := os.Stat(cfgPath); !os.IsNotExist(err) {
		t.Fatalf("temp config file was not removed: %s (stat err=%v)", cfgPath, err)
	}
	if rep.Modules[0].GolangciConfig != "embedded:standard" || rep.Modules[0].GolangciSource != "embedded" {
		t.Fatalf("logical source must remain embedded:standard: %+v", rep.Modules[0])
	}
}

// TestDoctorHealthySourcesRealLinters verifies healthy local, explicit,
// kit-root, and embedded configs with the real golangci-lint binary.
func TestDoctorHealthySourcesRealLinters(t *testing.T) {
	requireLinters(t)

	// embedded
	embDir := t.TempDir()
	writeCleanModule(t, embDir)
	if _, code, rep := run(t, Options{Dir: embDir, Profile: "minimal", Format: "json", Env: baseEnv(t)}); code != 0 {
		t.Fatalf("embedded: code=%d problems=%v", code, rep.Problems)
	}

	// local
	locDir := t.TempDir()
	writeCleanModule(t, locDir)
	writeT(t, filepath.Join(locDir, ".golangci.yml"), "version: \"2\"\n")
	if _, code, rep := run(t, Options{Dir: locDir, Format: "json", Env: baseEnv(t)}); code != 0 || rep.Modules[0].GolangciSource != "local" {
		t.Fatalf("local: code=%d mod=%+v problems=%v", code, rep.Modules[0], rep.Problems)
	}

	// explicit flag
	expDir := t.TempDir()
	writeCleanModule(t, expDir)
	expCfg := filepath.Join(t.TempDir(), "explicit.yml")
	writeT(t, expCfg, "version: \"2\"\n")
	// Broken local config must be shadowed by explicit --config.
	writeT(t, filepath.Join(expDir, ".golangci.yml"), "version: [broken\n")
	if _, code, rep := run(t, Options{Dir: expDir, Config: expCfg, Format: "json", Env: baseEnv(t)}); code != 0 || rep.Modules[0].GolangciSource != "flag" {
		t.Fatalf("explicit: code=%d mod=%+v problems=%v", code, rep.Modules[0], rep.Problems)
	}

	// kit-root
	krDir := t.TempDir()
	writeCleanModule(t, krDir)
	kitRoot := t.TempDir()
	writeT(t, filepath.Join(kitRoot, "profiles", "strict", ".golangci.yml"), "version: \"2\"\n")
	if _, code, rep := run(t, Options{Dir: krDir, Profile: "strict", KitRoot: kitRoot, Format: "json", Env: baseEnv(t)}); code != 0 || rep.Modules[0].GolangciSource != "kit-root" {
		t.Fatalf("kit-root: code=%d mod=%+v problems=%v", code, rep.Modules[0], rep.Problems)
	}
}

// TestDoctorEmbeddedVerifyFailureHidesTempPath ensures a failing verify on an
// embedded profile reports the logical sentinel and never leaks the temp path,
// its symlink-resolved canonical path, or its basename.
func TestDoctorEmbeddedVerifyFailureHidesTempPath(t *testing.T) {
	dir := t.TempDir()
	writeCleanModule(t, dir)
	binDir := t.TempDir()
	writeFakeExec(t, binDir, "go", fmt.Sprintf(`printf '%%s\n' %q`, matchingGoBanner()))
	writeFakeExec(t, binDir, "golangci-lint", fmt.Sprintf(`case "${1:-}" in
  version) printf '%%s\n' %q; exit 0 ;;
  config)
    cfg=""
    while [ "$#" -gt 0 ]; do
      if [ "$1" = "-c" ] && [ "$#" -ge 2 ]; then
        cfg="$2"
        shift 2
        continue
      fi
      shift
    done
    base="${cfg##*/}"
    dir="${cfg%%/*}"
    canon=$(cd "$dir" && pwd -P)/"$base"
    printf 'raw=%%s canon=%%s base=%%s\n' "$cfg" "$canon" "$base" >&2
    exit 3
    ;;
esac`, matchingGLBanner()))
	env := []string{"PATH=" + binDir}
	_, code, rep := run(t, Options{Dir: dir, Format: "json", Env: env})
	if code != 1 {
		t.Fatalf("want exit 1 on failed config verify, got %d", code)
	}
	joined := strings.Join(rep.Problems, "\n")
	if !strings.Contains(joined, "raw=embedded:standard canon=embedded:standard base=embedded:standard") {
		t.Fatalf("expected temp path variants replaced with logical source embedded:standard, got: %v", rep.Problems)
	}
	if strings.Contains(joined, "kit-doctor-profile-") {
		t.Fatalf("problem must not leak temp filename (raw/canon/base): %v", rep.Problems)
	}
}

// TestDoctorLocalVerifyFailurePreservesPath ensures non-embedded config verify
// errors keep the user's real config path/basename intact (I1).
func TestDoctorLocalVerifyFailurePreservesPath(t *testing.T) {
	dir := t.TempDir()
	writeCleanModule(t, dir)
	localCfg := filepath.Join(dir, ".golangci.yml")
	writeT(t, localCfg, "version: \"2\"\n")
	binDir := t.TempDir()
	writeFakeExec(t, binDir, "go", fmt.Sprintf(`printf '%%s\n' %q`, matchingGoBanner()))
	writeFakeExec(t, binDir, "golangci-lint", fmt.Sprintf(`case "${1:-}" in
  version) printf '%%s\n' %q; exit 0 ;;
  config)
    cfg=""
    while [ "$#" -gt 0 ]; do
      if [ "$1" = "-c" ] && [ "$#" -ge 2 ]; then
        cfg="$2"
        shift 2
        continue
      fi
      shift
    done
    printf 'schema error in %%s\n' "$cfg" >&2
    exit 3
    ;;
esac`, matchingGLBanner()))
	env := []string{"PATH=" + binDir}
	_, code, rep := run(t, Options{Dir: dir, Format: "json", Env: env})
	if code != 1 {
		t.Fatalf("want exit 1, got %d", code)
	}
	joined := strings.Join(rep.Problems, "\n")
	want := "schema error in " + modules.EvalSymlinks(localCfg)
	if !strings.Contains(joined, want) {
		t.Fatalf("expected non-embedded verify error to preserve %q, got: %v", want, rep.Problems)
	}
}

// TestDoctorExplicitConfigRelativeAndSymlinkDedup covers I1: relative and
// symlinked --config paths resolve against CWD (not --dir) and deduplicate
// with local module configs so config verify and warnings run once.
func TestDoctorExplicitConfigRelativeAndSymlinkDedup(t *testing.T) {
	target := t.TempDir()
	writeCleanModule(t, target)
	cfgBody := "version: \"2\"\nissues:\n  uniq-by-line: true\n"
	localCfg := filepath.Join(target, ".golangci.yml")
	writeT(t, localCfg, cfgBody)

	// Run from a separate CWD with a relative symlink pointing at target/.golangci.yml.
	cwd := t.TempDir()
	linkPath := filepath.Join(cwd, "linked.yml")
	if err := os.Symlink(localCfg, linkPath); err != nil {
		t.Fatal(err)
	}
	t.Chdir(cwd)

	logPath := filepath.Join(t.TempDir(), "verify.log")
	env := makeFakeToolchain(t, matchingGoBanner(), matchingGLBanner(), logPath)

	_, code, rep := run(t, Options{Dir: target, Config: "./linked.yml", Format: "json", Env: env})
	if code != 0 {
		t.Fatalf("relative symlink --config want exit 0, got %d problems=%v", code, rep.Problems)
	}
	logBytes, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if calls := strings.Count(string(logBytes), "---\n"); calls != 1 {
		t.Fatalf("expected 1 deduplicated config verify call, got %d:\n%s", calls, string(logBytes))
	}
	wantAbs := modules.EvalSymlinks(localCfg)
	if !strings.Contains(string(logBytes), wantAbs) {
		t.Fatalf("expected child verify to receive canonical absolute path %q, got:\n%s", wantAbs, string(logBytes))
	}
	uniqWarnings := 0
	for _, w := range rep.Warnings {
		if strings.Contains(w, "uniq-by-line") {
			uniqWarnings++
		}
	}
	if uniqWarnings != 1 {
		t.Fatalf("expected 1 deduplicated uniq-by-line warning, got %d: %v", uniqWarnings, rep.Warnings)
	}
}

// TestDoctorExplicitArchcheckValidatedWithoutModules covers I2: an invalid
// explicit --archcheck-config is still validated and reported when no active
// modules exist.
func TestDoctorExplicitArchcheckValidatedWithoutModules(t *testing.T) {
	empty := t.TempDir()
	badAC := filepath.Join(t.TempDir(), "bad-archcheck.yaml")
	writeT(t, badAC, "version: 1\nunknown_no_mod: true\n")
	env := makeFakeToolchain(t, matchingGoBanner(), matchingGLBanner(), "")
	_, code, rep := run(t, Options{Dir: empty, ArchcheckConfig: badAC, Format: "json", Env: env})
	if code != 1 {
		t.Fatalf("want exit 1, got %d", code)
	}
	joined := strings.Join(rep.Problems, "\n")
	if !strings.Contains(joined, "unknown_no_mod") || !strings.Contains(joined, badAC) {
		t.Fatalf("expected invalid explicit archcheck diagnostic even with no modules, got: %v", rep.Problems)
	}
}

// TestDoctorArchcheckSymlinkDedup verifies two modules resolving to the same
// archcheck.yaml via symlink emit only one problem.
func TestDoctorArchcheckSymlinkDedup(t *testing.T) {
	dir := t.TempDir()
	writeT(t, filepath.Join(dir, "a", "go.mod"), "module example.com/a\n\ngo 1.26\n")
	writeT(t, filepath.Join(dir, "b", "go.mod"), "module example.com/b\n\ngo 1.26\n")
	realAC := filepath.Join(dir, "a", "archcheck.yaml")
	writeT(t, realAC, "version: 1\nsym_bad: true\n")
	if err := os.Symlink(realAC, filepath.Join(dir, "b", "archcheck.yaml")); err != nil {
		t.Fatal(err)
	}
	env := makeFakeToolchain(t, matchingGoBanner(), matchingGLBanner(), "")
	_, code, rep := run(t, Options{Dir: dir, Format: "json", Env: env})
	if code != 1 {
		t.Fatalf("want exit 1, got %d", code)
	}
	count := 0
	for _, p := range rep.Problems {
		if strings.Contains(p, "sym_bad") {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("expected 1 deduplicated archcheck problem across symlink, got %d: %v", count, rep.Problems)
	}
}

// TestDoctorUnreadableConfigAttribution verifies module attribution appears on
// unreadable golangci config problems (m1).
func TestDoctorUnreadableConfigAttribution(t *testing.T) {
	dir := t.TempDir()
	writeCleanModule(t, dir)
	cfg := filepath.Join(dir, ".golangci.yml")
	writeT(t, cfg, "version: \"2\"\n")
	if err := os.Chmod(cfg, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(cfg, 0o600) })
	// Skip when running as root (chmod 000 still readable).
	if _, err := os.ReadFile(cfg); err == nil {
		t.Skip("running with privileges that bypass chmod 000")
	}
	env := makeFakeToolchain(t, matchingGoBanner(), matchingGLBanner(), "")
	_, code, rep := run(t, Options{Dir: dir, Format: "json", Env: env})
	if code != 1 {
		t.Fatalf("want exit 1, got %d", code)
	}
	joined := strings.Join(rep.Problems, "\n")
	if !strings.Contains(joined, "unreadable") || !strings.Contains(joined, "used by") {
		t.Fatalf("expected unreadable problem with module attribution, got: %v", rep.Problems)
	}
}

// TestDoctorMultiModuleDedupAndInactiveIgnored verifies shared configs are
// verified once, distinct configs are each verified, and inactive modules are
// ignored under --multi-module off.
func TestDoctorMultiModuleDedupAndInactiveIgnored(t *testing.T) {
	dir := t.TempDir()
	writeT(t, filepath.Join(dir, "go.mod"), "module example.com/root\n\ngo 1.26\n")
	writeT(t, filepath.Join(dir, ".golangci.yml"), "version: \"2\"\n")
	writeT(t, filepath.Join(dir, "archcheck.yaml"), "version: 1\n")

	// Shares root .golangci.yml and archcheck.yaml.
	writeT(t, filepath.Join(dir, "a", "go.mod"), "module example.com/a\n\ngo 1.26\n")
	writeT(t, filepath.Join(dir, "a", "a.go"), "package a\n")

	// Own valid .golangci.yml and own invalid archcheck.yaml.
	writeT(t, filepath.Join(dir, "b", "go.mod"), "module example.com/b\n\ngo 1.26\n")
	writeT(t, filepath.Join(dir, "b", "b.go"), "package b\n")
	writeT(t, filepath.Join(dir, "b", ".golangci.yml"), "version: \"2\"\n")
	writeT(t, filepath.Join(dir, "b", "archcheck.yaml"), "version: 1\nbad_key: true\n")

	logPath := filepath.Join(t.TempDir(), "verify.log")
	env := makeFakeToolchain(t, matchingGoBanner(), matchingGLBanner(), logPath)

	// multi-module auto: root+a share root config, b has its own -> 2 verify calls;
	// b's bad archcheck.yaml produces a problem with attribution.
	_, code, rep := run(t, Options{Dir: dir, MultiModule: "auto", Format: "json", Env: env})
	if code != 1 {
		t.Fatalf("want exit 1 for b/archcheck.yaml, got %d problems=%v", code, rep.Problems)
	}
	joined := strings.Join(rep.Problems, "\n")
	if !strings.Contains(joined, "bad_key") || !strings.Contains(joined, "b/archcheck.yaml") {
		t.Fatalf("problem missing attribution or strict parser error: %v", rep.Problems)
	}
	logBytes, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	calls := strings.Count(string(logBytes), "---\n")
	if calls != 2 {
		t.Fatalf("expected 2 deduplicated config verify calls (shared root + b), got %d:\n%s", calls, string(logBytes))
	}

	// multi-module off: b is inactive, so its broken archcheck.yaml must be ignored.
	logPath2 := filepath.Join(t.TempDir(), "verify2.log")
	env2 := makeFakeToolchain(t, matchingGoBanner(), matchingGLBanner(), logPath2)
	_, code, rep = run(t, Options{Dir: dir, MultiModule: "off", Format: "json", Env: env2})
	if code != 0 {
		t.Fatalf("multi-module off must ignore inactive module b: code=%d problems=%v", code, rep.Problems)
	}
	logBytes2, err := os.ReadFile(logPath2)
	if err != nil {
		t.Fatal(err)
	}
	if calls2 := strings.Count(string(logBytes2), "---\n"); calls2 != 1 {
		t.Fatalf("expected 1 verify call for root only, got %d:\n%s", calls2, string(logBytes2))
	}

	// Explicit --archcheck-config overrides local b/archcheck.yaml.
	goodAC := filepath.Join(t.TempDir(), "good-archcheck.yaml")
	writeT(t, goodAC, "version: 1\n")
	env3 := makeFakeToolchain(t, matchingGoBanner(), matchingGLBanner(), "")
	_, code, rep = run(t, Options{Dir: dir, MultiModule: "auto", ArchcheckConfig: goodAC, Format: "json", Env: env3})
	if code != 0 {
		t.Fatalf("explicit --archcheck-config should shadow b/archcheck.yaml: code=%d problems=%v", code, rep.Problems)
	}
}

// TestDoctorInvalidGolangciConfigsReal verifies malformed YAML, missing/non-v2
// version, and invalid issues.exclusions.presets produce problems and exit 1.
func TestDoctorInvalidGolangciConfigsReal(t *testing.T) {
	requireLinters(t)
	cases := []struct {
		name string
		yaml string
	}{
		{"malformed", "version: [broken\n"},
		{"missing version", "linters:\n  enable:\n    - errcheck\n"},
		{"non-v2 version", "version: \"1\"\n"},
		{"issues.exclusions.presets", "version: \"2\"\nissues:\n  exclusions:\n    presets:\n      - std-error-handling\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeCleanModule(t, dir)
			writeT(t, filepath.Join(dir, ".golangci.yml"), tc.yaml)
			_, code, rep := run(t, Options{Dir: dir, Format: "json", Env: baseEnv(t)})
			if code != 1 || len(rep.Problems) == 0 {
				t.Fatalf("want exit 1 with problem, got code=%d problems=%v warnings=%v", code, rep.Problems, rep.Warnings)
			}
			if !strings.Contains(strings.Join(rep.Problems, "\n"), ".golangci.yml") {
				t.Fatalf("problem should reference config path: %v", rep.Problems)
			}
		})
	}
}

// TestDoctorInvalidArchcheckConfigs verifies strict parser errors surface as
// problems with exit 1.
func TestDoctorInvalidArchcheckConfigs(t *testing.T) {
	cases := []struct {
		name    string
		yaml    string
		wantSub string
	}{
		{"malformed", "version: [broken\n", "yaml"},
		{"empty", "   \n", "empty"},
		{"unknown key", "version: 1\nfoo: bar\n", "foo"},
		{"invalid glob", "version: 1\nexclude_paths: [\"[bad\"]\n", "exclude_paths"},
		{"multiple documents", "version: 1\n---\nversion: 1\n", "multiple"},
		{"missing version", "exclude_tests: true\n", "version"},
	}
	env := makeFakeToolchain(t, matchingGoBanner(), matchingGLBanner(), "")
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeCleanModule(t, dir)
			writeT(t, filepath.Join(dir, "archcheck.yaml"), tc.yaml)
			_, code, rep := run(t, Options{Dir: dir, Format: "json", Env: env})
			if code != 1 || len(rep.Problems) == 0 {
				t.Fatalf("want exit 1 with problem, got code=%d problems=%v", code, rep.Problems)
			}
			joined := strings.ToLower(strings.Join(rep.Problems, "\n"))
			if !strings.Contains(joined, "archcheck.yaml") || !strings.Contains(joined, strings.ToLower(tc.wantSub)) {
				t.Fatalf("problem missing path or %q: %v", tc.wantSub, rep.Problems)
			}
		})
	}
}

// TestDoctorRiskyGolangciSettingsAudit verifies warnings for
// linters.exclusions.presets: [std-error-handling] and issues.uniq-by-line: true,
// including YAML aliases/merges, and ensures comments/false/absent/unrelated
// presets stay quiet.
func TestDoctorRiskyGolangciSettingsAudit(t *testing.T) {
	cases := []struct {
		name       string
		yaml       string
		wantPreset bool
		wantUniq   bool
	}{
		{
			name: "absent",
			yaml: "version: \"2\"\n",
		},
		{
			name: "uniq false and unrelated preset",
			yaml: `version: "2"
issues:
  uniq-by-line: false
linters:
  exclusions:
    presets:
      - common-false-positives
`,
		},
		{
			name: "commented examples ignored",
			yaml: `version: "2"
# issues:
#   uniq-by-line: true
# linters:
#   exclusions:
#     presets:
#       - std-error-handling
`,
		},
		{
			name: "std-error-handling preset",
			yaml: `version: "2"
linters:
  exclusions:
    presets:
      - comments
      - std-error-handling
`,
			wantPreset: true,
		},
		{
			name: "uniq-by-line true",
			yaml: `version: "2"
issues:
  uniq-by-line: true
`,
			wantUniq: true,
		},
		{
			name: "alias and merge trigger both warnings",
			yaml: `version: "2"
x-presets: &risky_presets
  - std-error-handling
x-issues: &risky_issues
  uniq-by-line: true
linters:
  exclusions:
    presets: *risky_presets
    rules: []
issues:
  <<: *risky_issues
  max-same-issues: 0
`,
			wantPreset: true,
			wantUniq:   true,
		},
		{
			name: "merge overridden to false stays quiet",
			yaml: `version: "2"
issues:
  <<: &risky_issues
    uniq-by-line: true
  uniq-by-line: false
`,
		},
	}

	env := makeFakeToolchain(t, matchingGoBanner(), matchingGLBanner(), "")
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeCleanModule(t, dir)
			writeT(t, filepath.Join(dir, ".golangci.yml"), tc.yaml)
			_, code, rep := run(t, Options{Dir: dir, Format: "json", Env: env})
			if code != 0 {
				t.Fatalf("risky settings must warn (exit 0), not fail: code=%d problems=%v", code, rep.Problems)
			}
			if len(rep.Problems) != 0 {
				t.Fatalf("unexpected problems: %v", rep.Problems)
			}
			joined := strings.Join(rep.Warnings, "\n")
			hasPreset := strings.Contains(joined, "std-error-handling")
			hasUniq := strings.Contains(joined, "uniq-by-line")
			if hasPreset != tc.wantPreset {
				t.Fatalf("preset warning got=%v want=%v warnings=%v", hasPreset, tc.wantPreset, rep.Warnings)
			}
			if hasUniq != tc.wantUniq {
				t.Fatalf("uniq-by-line warning got=%v want=%v warnings=%v", hasUniq, tc.wantUniq, rep.Warnings)
			}
		})
	}
}

func bumpPatch(t *testing.T, semver string, delta int) string {
	t.Helper()
	parts := strings.Split(semver, ".")
	if len(parts) != 3 {
		t.Fatalf("unexpected semver %q", semver)
	}
	p, err := strconv.Atoi(parts[2])
	if err != nil {
		t.Fatal(err)
	}
	parts[2] = strconv.Itoa(p + delta)
	return strings.Join(parts, ".")
}

// TestDoctorToolchainDrift verifies matching versions are quiet while newer,
// older, and unparseable banners warn without failing a healthy run.
func TestDoctorToolchainDrift(t *testing.T) {
	matchGo := matchingGoBanner()
	matchGL := matchingGLBanner()
	newerGo := bumpPatch(t, version.SupportedGo, 1)
	olderGo := bumpPatch(t, version.SupportedGo, -1)
	newerGL := bumpPatch(t, version.SupportedGolangciLint, 1)
	olderGL := bumpPatch(t, version.SupportedGolangciLint, -1)
	cases := []struct {
		name      string
		goBanner  string
		glBanner  string
		wantGo    bool
		wantGL    bool
		wantParse bool
	}{
		{
			name:     "exact match quiet",
			goBanner: matchGo,
			glBanner: matchGL,
		},
		{
			name:     "tab separated match quiet",
			goBanner: fmt.Sprintf("go version go%s\tdarwin/arm64", version.SupportedGo),
			glBanner: fmt.Sprintf("golangci-lint has version %s\tbuilt with go%s", version.SupportedGolangciLint, version.SupportedGo),
		},
		{
			name:     "leading v and different built-with go version still matches linter",
			goBanner: matchGo,
			glBanner: fmt.Sprintf("golangci-lint has version v%s built with go1.25.0 from abc on 2026-01-01", version.SupportedGolangciLint),
		},
		{
			name:     "newer go warns",
			goBanner: fmt.Sprintf("go version go%s darwin/arm64", newerGo),
			glBanner: matchGL,
			wantGo:   true,
		},
		{
			name:     "older go warns",
			goBanner: fmt.Sprintf("go version go%s linux/amd64", olderGo),
			glBanner: matchGL,
			wantGo:   true,
		},
		{
			name:     "drifted golangci with matching built-with go still warns",
			goBanner: matchGo,
			glBanner: fmt.Sprintf("golangci-lint has version %s built with go%s from v%s on 2026-01-01", olderGL, version.SupportedGo, olderGL),
			wantGL:   true,
		},
		{
			name:     "newer golangci warns",
			goBanner: matchGo,
			glBanner: fmt.Sprintf("golangci-lint has version %s built with go%s from v%s on 2026-01-01", newerGL, version.SupportedGo, newerGL),
			wantGL:   true,
		},
		{
			name:      "unparseable go banner warns",
			goBanner:  "go version custom-build",
			glBanner:  matchGL,
			wantGo:    true,
			wantParse: true,
		},
		{
			name:      "unparseable golangci banner warns",
			goBanner:  matchGo,
			glBanner:  "golangci-lint dev build",
			wantGL:    true,
			wantParse: true,
		},
		{
			name:      "golangci missing version token warns unparseable",
			goBanner:  matchGo,
			glBanner:  fmt.Sprintf("golangci-lint has version built with go%s", version.SupportedGo),
			wantGL:    true,
			wantParse: true,
		},
		{
			name:      "empty golangci banner warns",
			goBanner:  matchGo,
			glBanner:  "",
			wantGL:    true,
			wantParse: true,
		},
		{
			name:     "go prerelease suffix warns drift",
			goBanner: fmt.Sprintf("go version go%s-rc1 darwin/arm64", version.SupportedGo),
			glBanner: matchGL,
			wantGo:   true,
		},
		{
			name:     "golangci prerelease rc suffix warns drift",
			goBanner: matchGo,
			glBanner: fmt.Sprintf("golangci-lint has version %src1 built with go%s", version.SupportedGolangciLint, version.SupportedGo),
			wantGL:   true,
		},
		{
			name:     "golangci dirty build suffix warns drift",
			goBanner: matchGo,
			glBanner: fmt.Sprintf("golangci-lint has version %s+dirty built with go%s", version.SupportedGolangciLint, version.SupportedGo),
			wantGL:   true,
		},
		{
			name:      "go leading v rejected as unparseable",
			goBanner:  fmt.Sprintf("go version gov%s darwin/arm64", version.SupportedGo),
			glBanner:  matchGL,
			wantGo:    true,
			wantParse: true,
		},
		{
			name:      "golangci trailing dot unparseable",
			goBanner:  matchGo,
			glBanner:  fmt.Sprintf("golangci-lint has version %s. built with go%s", version.SupportedGolangciLint, version.SupportedGo),
			wantGL:    true,
			wantParse: true,
		},
		{
			name:      "golangci double dot unparseable",
			goBanner:  matchGo,
			glBanner:  "golangci-lint has version 1..2 built with go1.27.4",
			wantGL:    true,
			wantParse: true,
		},
		{
			name:      "go bare trailing dot unparseable",
			goBanner:  "go version go1. darwin/arm64",
			glBanner:  matchGL,
			wantGo:    true,
			wantParse: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeCleanModule(t, dir)
			env := makeFakeToolchain(t, tc.goBanner, tc.glBanner, "")
			_, code, rep := run(t, Options{Dir: dir, Format: "json", Env: env})
			if code != 0 {
				t.Fatalf("version drift must warn (exit 0), got code=%d problems=%v", code, rep.Problems)
			}
			joined := strings.Join(rep.Warnings, "\n")
			hasGo := strings.Contains(joined, "go ") || strings.Contains(joined, "Go ")
			hasGL := strings.Contains(joined, "golangci-lint")
			if hasGo != tc.wantGo {
				t.Fatalf("go drift warning got=%v want=%v warnings=%v", hasGo, tc.wantGo, rep.Warnings)
			}
			if hasGL != tc.wantGL {
				t.Fatalf("golangci-lint drift warning got=%v want=%v warnings=%v", hasGL, tc.wantGL, rep.Warnings)
			}
			if tc.wantParse && !strings.Contains(joined, "could not parse") {
				t.Fatalf("expected unparseable-banner warning, got: %v", rep.Warnings)
			}
			if tc.wantGo && !strings.Contains(joined, version.SupportedGo) {
				t.Fatalf("go warning must mention verified version %s: %v", version.SupportedGo, rep.Warnings)
			}
			if tc.wantGL && !strings.Contains(joined, version.SupportedGolangciLint) {
				t.Fatalf("golangci-lint warning must mention verified version %s: %v", version.SupportedGolangciLint, rep.Warnings)
			}
		})
	}
}

// TestDoctorFormatsWarningsAndProblems verifies text, JSON, and Markdown
// render warnings separately from problems.
func TestDoctorFormatsWarningsAndProblems(t *testing.T) {
	dir := t.TempDir()
	writeCleanModule(t, dir)
	writeT(t, filepath.Join(dir, ".golangci.yml"), "version: \"2\"\nissues:\n  uniq-by-line: true\n")
	writeT(t, filepath.Join(dir, "archcheck.yaml"), "version: 1\nbad: true\n")
	env := makeFakeToolchain(t, fmt.Sprintf("go version go%s darwin/arm64", bumpPatch(t, version.SupportedGo, 1)), matchingGLBanner(), "")

	outText, code, _ := run(t, Options{Dir: dir, Format: "text", Env: env})
	if code != 1 {
		t.Fatalf("want exit 1, got %d", code)
	}
	if !strings.Contains(outText, "Warnings:") || !strings.Contains(outText, "Problems:") {
		t.Fatalf("text missing separate Warnings/Problems sections:\n%s", outText)
	}

	outJSON, code, rep := run(t, Options{Dir: dir, Format: "json", Env: env})
	if code != 1 {
		t.Fatalf("want exit 1, got %d", code)
	}
	if len(rep.Warnings) == 0 || len(rep.Problems) == 0 {
		t.Fatalf("json missing warnings/problems:\n%s", outJSON)
	}

	outMD, code, _ := run(t, Options{Dir: dir, Format: "markdown", Env: env})
	if code != 1 {
		t.Fatalf("want exit 1, got %d", code)
	}
	if !strings.Contains(outMD, "## Warnings") || !strings.Contains(outMD, "## Problems") {
		t.Fatalf("markdown missing separate Warnings/Problems sections:\n%s", outMD)
	}
}

// TestDoctorExplicitArchcheckConfigMissingOrBad fails closed on explicit flag
// paths (exit 2 when missing, exit 1 when invalid content).
func TestDoctorExplicitArchcheckConfigMissingOrBad(t *testing.T) {
	dir := t.TempDir()
	writeCleanModule(t, dir)
	if _, code, err := Run(context.Background(), Options{Dir: dir, ArchcheckConfig: filepath.Join(dir, "nope.yaml")}); err == nil || code != 2 {
		t.Fatalf("missing --archcheck-config want exit 2, got code=%d err=%v", code, err)
	}
	bad := filepath.Join(t.TempDir(), "bad.yaml")
	writeT(t, bad, "version: 9\n")
	env := makeFakeToolchain(t, matchingGoBanner(), matchingGLBanner(), "")
	_, code, rep := run(t, Options{Dir: dir, ArchcheckConfig: bad, Format: "json", Env: env})
	if code != 1 || len(rep.Problems) == 0 {
		t.Fatalf("invalid --archcheck-config want exit 1, got code=%d problems=%v", code, rep.Problems)
	}
}

// TestDoctorAuditMultiDocAndDedup verifies risky settings in subsequent YAML
// documents are detected and identical warnings per source are deduplicated.
func TestDoctorAuditMultiDocAndDedup(t *testing.T) {
	dir := t.TempDir()
	writeCleanModule(t, dir)
	multi := `version: "2"
linters:
  exclusions:
    presets:
      - std-error-handling
---
linters:
  exclusions:
    presets:
      - std-error-handling
issues:
  uniq-by-line: true
`
	writeT(t, filepath.Join(dir, ".golangci.yml"), multi)
	env := makeFakeToolchain(t, matchingGoBanner(), matchingGLBanner(), "")
	_, code, rep := run(t, Options{Dir: dir, Format: "json", Env: env})
	if code != 0 {
		t.Fatalf("want exit 0, got %d problems=%v", code, rep.Problems)
	}
	presetCount, uniqCount := 0, 0
	for _, w := range rep.Warnings {
		if strings.Contains(w, "std-error-handling") {
			presetCount++
		}
		if strings.Contains(w, "uniq-by-line") {
			uniqCount++
		}
	}
	if presetCount != 1 || uniqCount != 1 {
		t.Fatalf("expected 1 preset + 1 uniq-by-line warning across multi-doc, got preset=%d uniq=%d warnings=%v", presetCount, uniqCount, rep.Warnings)
	}
}

// TestDoctorVerifyMidRunCancel ensures cancellation during config verify
// returns exit 2 with context error instead of a problem report.
func TestDoctorVerifyMidRunCancel(t *testing.T) {
	dir := t.TempDir()
	writeCleanModule(t, dir)
	binDir := t.TempDir()
	writeFakeExec(t, binDir, "go", fmt.Sprintf(`printf '%%s\n' %q`, matchingGoBanner()))
	sleepBin, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip("sleep not found")
	}
	writeFakeExec(t, binDir, "golangci-lint", fmt.Sprintf(`case "${1:-}" in
  version) printf '%%s\n' %s; exit 0 ;;
  config) %s 5; exit 0 ;;
esac`, shellQuote(matchingGLBanner()), shellQuote(sleepBin)))
	env := []string{"PATH=" + binDir}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	out, code, err := Run(ctx, Options{Dir: dir, Format: "json", Env: env})
	if code != 2 || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("want exit 2 + DeadlineExceeded, got code=%d err=%v\n%s", code, err, out)
	}
}
