package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func gitRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(context.Background(), "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=t@t",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=t@t",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func newCLIRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "go.mod"), "module example.com/m\n\ngo 1.26.0\n")
	writeFile(t, filepath.Join(dir, ".golangci.yml"), "version: \"2\"\n")
	writeFile(t, filepath.Join(dir, "x.go"), "package m\n\nfunc Add(a, b int) int { return a + b }\n")
	gitRun(t, dir, "init", "-q", ".")
	gitRun(t, dir, "add", "-A")
	gitRun(t, dir, "commit", "-qm", "base")
	return dir
}

func TestHelpUnknownAndRetiredSubcommand(t *testing.T) {
	retiredEngine := "kit-" + "engine"
	retiredDiff := "check-" + "changes"
	var out, errb bytes.Buffer
	if code := Run([]string{"--help"}, &out, &errb); code != 0 {
		t.Fatalf("help code=%d", code)
	}
	for _, want := range []string{"diff", "check", "verify", "audit", "check-architecture", "archcheck", "gate-integrity", "modules", "test-race"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("help missing %q", want)
		}
	}
	if strings.Contains(out.String(), retiredEngine) || strings.Contains(out.String(), retiredDiff) {
		t.Errorf("help must not mention retired names:\n%s", out.String())
	}
	for _, sub := range []string{"diff", "check", "verify", "audit", "check-architecture", "archcheck", "gate-integrity", "modules", "test", "test-race"} {
		out.Reset()
		errb.Reset()
		if code := Run([]string{sub, "-h"}, &out, &errb); code != 0 {
			t.Errorf("%s -h code=%d", sub, code)
		}
		if !strings.Contains(errb.String(), "Usage: gek "+sub) {
			t.Errorf("%s -h missing synopsis: %s", sub, errb.String())
		}
	}
	out.Reset()
	errb.Reset()
	if code := Run([]string{"nope"}, &out, &errb); code != 2 {
		t.Fatalf("unknown subcommand code=%d want 2", code)
	}
	if strings.Contains(errb.String(), retiredEngine) {
		t.Errorf("stderr leaks retired name: %s", errb.String())
	}
	// The legacy diff subcommand name is retired: no compatibility alias.
	out.Reset()
	errb.Reset()
	if code := Run([]string{retiredDiff}, &out, &errb); code != 2 {
		t.Fatalf("retired diff subcommand code=%d want 2", code)
	}
	if !strings.Contains(errb.String(), "unknown subcommand") {
		t.Errorf("retired diff subcommand must be rejected as unknown: %s", errb.String())
	}
	out.Reset()
	errb.Reset()
	if code := Run([]string{retiredDiff, "--nope"}, &out, &errb); code != 2 {
		t.Fatalf("retired diff unknown flag code=%d want 2", code)
	}
}

func TestFlagsParseAndErrors(t *testing.T) {
	var out, errb bytes.Buffer
	if code := Run([]string{"audit", "-h"}, &out, &errb); code != 0 {
		t.Fatalf("audit -h code=%d", code)
	}
	out.Reset()
	errb.Reset()
	if code := Run([]string{"diff", "--nope"}, &out, &errb); code != 2 {
		t.Fatalf("unknown flag code=%d want 2", code)
	}
	out.Reset()
	errb.Reset()
	if code := Run([]string{"audit", "--dir", filepath.Join(t.TempDir(), "missing")}, &out, &errb); code != 2 {
		t.Fatalf("missing dir code=%d want 2", code)
	}
}

func TestModules(t *testing.T) {
	var out, errb bytes.Buffer
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "go.mod"), "module example.com/root\n\ngo 1.26.0\n")
	writeFile(t, filepath.Join(dir, "cmd/tool/go.mod"), "module example.com/tool\n\ngo 1.26.0\n")
	writeFile(t, filepath.Join(dir, "vendor/v/go.mod"), "module example.com/v\n")
	out.Reset()
	errb.Reset()
	if code := Run([]string{"modules", "--dir", dir}, &out, &errb); code != 0 {
		t.Fatalf("modules code=%d err=%s", code, errb.String())
	}
	if got := strings.TrimSpace(out.String()); got != ".\ncmd/tool" {
		t.Fatalf("modules text = %q", got)
	}
	out.Reset()
	if code := Run([]string{"modules", "--dir", dir, "--format", "json"}, &out, &errb); code != 0 {
		t.Fatalf("modules json code=%d", code)
	}
	var dirs []string
	if err := json.Unmarshal(out.Bytes(), &dirs); err != nil {
		t.Fatalf("modules json: %v\n%s", err, out.String())
	}
	if len(dirs) != 2 || dirs[1] != "cmd/tool" {
		t.Fatalf("modules json = %v", dirs)
	}
	if code := Run([]string{"modules", "--dir", dir, "--format", "xml"}, &out, &errb); code != 2 {
		t.Fatalf("bad format code=%d want 2", code)
	}
}

func TestDiffSubcommandIncludesGateFindings(t *testing.T) {
	repo := newCLIRepo(t)
	writeFile(t, filepath.Join(repo, "x.go"), "package m\n\nfunc Add(a, b int) int { return a + b }\n\nfunc Sub(a, b int) int { return a - b }\n")
	var out, errb bytes.Buffer
	code := Run([]string{"diff", "--dir", repo, "--format", "json"}, &out, &errb)
	if code != 0 {
		t.Fatalf("diff code=%d err=%s\n%s", code, errb.String(), out.String())
	}
	var decoded struct {
		Tool        string `json:"tool"`
		Command     string `json:"command"`
		GateChecked bool   `json:"gate_checked"`
	}
	if err := json.Unmarshal(out.Bytes(), &decoded); err != nil {
		t.Fatalf("diff JSON not a single document: %v\n%s", err, out.String())
	}
	if decoded.Tool != "gek" || decoded.Command != "diff" || !decoded.GateChecked {
		t.Fatalf("unexpected diff report: %+v\n%s", decoded, out.String())
	}
}

func TestDevSubcommandsRunAgainstRepo(t *testing.T) {
	repo := newCLIRepo(t)
	// test / test-race: fast, real go test.
	for _, sub := range []string{"test", "test-race"} {
		var out, errb bytes.Buffer
		if code := Run([]string{sub, "--dir", repo, "--format", "json"}, &out, &errb); code != 0 {
			t.Fatalf("%s code=%d err=%s\n%s", sub, code, errb.String(), out.String())
		}
		var decoded struct {
			Command string `json:"command"`
		}
		if err := json.Unmarshal(out.Bytes(), &decoded); err != nil || decoded.Command != sub {
			t.Fatalf("%s json: err=%v command=%q\n%s", sub, err, decoded.Command, out.String())
		}
	}
	// If golangci-lint is unavailable, check/verify/audit fail closed (exit 2).
	if _, err := exec.LookPath("golangci-lint"); err != nil {
		var out, errb bytes.Buffer
		if code := Run([]string{"check", "--dir", repo}, &out, &errb); code != 2 {
			t.Fatalf("check without golangci-lint code=%d want 2 (err=%s)", code, errb.String())
		}
		return
	}
	for _, tc := range []struct {
		args []string
	}{
		{[]string{"check", "--dir", repo, "--format", "json"}},
		{[]string{"verify", "--dir", repo, "--format", "json"}},
		{[]string{"audit", "--dir", repo, "--format", "json"}},
	} {
		var out, errb bytes.Buffer
		if code := Run(tc.args, &out, &errb); code != 0 {
			t.Fatalf("%v code=%d err=%s\n%s", tc.args, code, errb.String(), out.String())
		}
		var decoded map[string]any
		if err := json.Unmarshal(out.Bytes(), &decoded); err != nil {
			t.Fatalf("%v invalid json: %v\n%s", tc.args, err, out.String())
		}
		if decoded["tool"] != "gek" {
			t.Fatalf("%v tool = %v, want gek", tc.args, decoded["tool"])
		}
	}
}

func TestGateIntegritySubcommand(t *testing.T) {
	repo := newCLIRepo(t)
	writeFile(t, filepath.Join(repo, ".golangci.yml"), "version: \"2\"\n# edited\n")
	var out, errb bytes.Buffer
	if code := Run([]string{"gate-integrity", "--repo", repo, "--format", "json"}, &out, &errb); code != 0 {
		t.Fatalf("gate-integrity code=%d err=%s", code, errb.String())
	}
	if !strings.Contains(out.String(), "GATE-CONFIG") {
		t.Fatalf("gate-integrity missing GATE-CONFIG:\n%s", out.String())
	}
	out.Reset()
	errb.Reset()
	if code := Run([]string{"gate-integrity", "--repo", repo, "--strict"}, &out, &errb); code != 1 {
		t.Fatalf("gate-integrity --strict code=%d want 1", code)
	}
}
