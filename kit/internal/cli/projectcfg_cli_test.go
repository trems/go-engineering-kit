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

	"github.com/trems/go-engineering-kit/kit/internal/report"
)

func TestCLIGekConfigFlagReach(t *testing.T) {
	wired := []string{"diff", "check", "verify", "audit", "check-architecture", "test", "test-race", "doctor"}
	for _, cmd := range wired {
		t.Run("wired_"+cmd, func(t *testing.T) {
			var out, errBuf bytes.Buffer
			code := Run([]string{cmd, "--gek-config", ""}, &out, &errBuf)
			if code != 2 {
				t.Fatalf("%s --gek-config \"\" exit %d, want 2 (err=%s)", cmd, code, errBuf.String())
			}
			if strings.Contains(errBuf.String(), "flag provided but not defined") {
				t.Fatalf("%s does not define --gek-config: %s", cmd, errBuf.String())
			}
		})
	}

	excluded := []string{"modules", "init", "upgrade", "archcheck", "gate-integrity", "compare", "template", "explain", "version"}
	for _, cmd := range excluded {
		t.Run("excluded_"+cmd, func(t *testing.T) {
			var out, errBuf bytes.Buffer
			code := Run([]string{cmd, "--gek-config", "gek.yaml"}, &out, &errBuf)
			if code != 2 {
				t.Fatalf("%s should reject --gek-config (exit 2), got %d", cmd, code)
			}
		})
	}
}

func TestCLIModulesInventoryIgnoresMultiModuleOff(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{"go.mod", "sub/go.mod"} {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("module example.com/m\n\ngo 1.24\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "gek.yaml"), []byte("version: 1\nmulti_module: off\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errBuf bytes.Buffer
	code := Run([]string{"modules", "--dir", root, "--format", "json"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("modules exit %d: %s", code, errBuf.String())
	}
	var mods []string
	if err := json.Unmarshal(out.Bytes(), &mods); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out.String())
	}
	if len(mods) != 2 {
		t.Fatalf("modules must not be hidden by multi_module: off; got %v", mods)
	}
}

func TestCLIExplicitEmptyEnumsRejected(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{
		{"check", "--dir", dir, "--profile="},
		{"check", "--dir", dir, "--multi-module="},
		{"doctor", "--dir", dir, "--profile="},
		{"doctor", "--dir", dir, "--multi-module="},
	} {
		var out, errBuf bytes.Buffer
		if code := Run(args, &out, &errBuf); code != 2 {
			t.Fatalf("%v exit %d, want 2 (err=%s)", args, code, errBuf.String())
		}
	}
}

func TestCLIBinaryFailOnGateProjectAndOverride(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	ctx := context.Background()
	bin := filepath.Join(t.TempDir(), "gek")
	build := exec.CommandContext(ctx, "go", "build", "-o", bin, "../../cmd/gek")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build gek: %v\n%s", err, out)
	}

	repo := t.TempDir()
	git := func(args ...string) string {
		cmd := exec.CommandContext(ctx, "git", append([]string{"-C", repo}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/bin\n\ngo 1.24\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "main.go"), []byte("package main\nfunc main() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "gek.yaml"), []byte("version: 1\nfail_on_gate: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git("init", "-q")
	git("add", ".")
	git("commit", "-q", "-m", "init")
	base := git("rev-parse", "HEAD")

	// Edit gek.yaml -> High GATE-CONFIG finding.
	if err := os.WriteFile(filepath.Join(repo, "gek.yaml"), []byte("version: 1\nfail_on_gate: true\n# edit\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Project fail_on_gate: true -> exit 1.
	cmd := exec.CommandContext(ctx, bin, "diff", "--dir", repo, "--base", base, "--format", "json")
	out, err := cmd.CombinedOutput()
	if err == nil || cmd.ProcessState.ExitCode() != 1 {
		t.Fatalf("project fail_on_gate=true want exit 1, got %d (err=%v)\n%s", cmd.ProcessState.ExitCode(), err, out)
	}

	// Explicit --fail-on-gate=false overrides project true -> exit 0.
	cmd = exec.CommandContext(ctx, bin, "diff", "--dir", repo, "--base", base, "--fail-on-gate=false", "--format", "json")
	out, err = cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("explicit --fail-on-gate=false want exit 0, got %d (err=%v)\n%s", cmd.ProcessState.ExitCode(), err, out)
	}

	// Standalone gate-integrity --strict fails on any finding even with malformed gek.yaml.
	if err := os.WriteFile(filepath.Join(repo, "gek.yaml"), []byte("version: [broken\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd = exec.CommandContext(ctx, bin, "gate-integrity", "--repo", repo, "--strict")
	out, err = cmd.CombinedOutput()
	if err == nil || cmd.ProcessState.ExitCode() != 1 {
		t.Fatalf("gate-integrity --strict with malformed gek.yaml want exit 1, got %d (err=%v)\n%s", cmd.ProcessState.ExitCode(), err, out)
	}
}

func TestCLIDiffRespectsProjectMultiModuleOff(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	ctx := context.Background()
	repo := t.TempDir()
	git := func(args ...string) string {
		cmd := exec.CommandContext(ctx, "git", append([]string{"-C", repo}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/mm\n\ngo 1.24\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "main.go"), []byte("package main\nfunc main() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "sub", "go.mod"), []byte("module example.com/sub\n\ngo 1.24\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "go.work"), []byte("go 1.24\n\nuse .\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "gek.yaml"), []byte("version: 1\nmulti_module: off\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git("init", "-q")
	git("add", ".")
	git("commit", "-q", "-m", "init")
	base := git("rev-parse", "HEAD")

	// With project multi_module: off, partial go.work must NOT fail diff (exit 0).
	var out, errBuf bytes.Buffer
	code := Run([]string{"diff", "--dir", repo, "--base", base, "--format", "json"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("diff with project multi_module: off want exit 0, got %d (err=%s)\n%s", code, errBuf.String(), out.String())
	}
	var doc struct {
		Context struct {
			MultiModule string `json:"multi_module"`
		} `json:"context"`
	}
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out.String())
	}
	if doc.Context.MultiModule != "off" {
		t.Fatalf("diff context.multi_module=%q, want off", doc.Context.MultiModule)
	}
}

func TestCLICompareProjectDigestNonComparable(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "base.json")
	cur := filepath.Join(dir, "cur.json")
	writeComparableAuditJSON(t, base, nil, []string{})
	writeComparableAuditJSON(t, cur, nil, []string{})

	// Mutate current report's config_digests to simulate a comment-only gek.yaml edit.
	raw, err := os.ReadFile(base)
	if err != nil {
		t.Fatal(err)
	}
	var bDoc, cDoc map[string]any
	if err := json.Unmarshal(raw, &bDoc); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &cDoc); err != nil {
		t.Fatal(err)
	}
	bDoc["config_digests"].(map[string]any)["project:gek"] = strings.Repeat("1", 64)
	cDoc["config_digests"].(map[string]any)["project:gek"] = strings.Repeat("2", 64)
	bd, _ := json.Marshal(bDoc)
	cd, _ := json.Marshal(cDoc)
	if err := os.WriteFile(base, bd, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cur, cd, 0o600); err != nil {
		t.Fatal(err)
	}

	var out, errBuf bytes.Buffer
	if code := Run([]string{"compare", "--baseline", base, "--current", cur, "--format", "json"}, &out, &errBuf); code != 0 {
		t.Fatalf("compare exit %d: %s", code, errBuf.String())
	}
	var cmp report.Comparison
	if err := json.Unmarshal(out.Bytes(), &cmp); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out.String())
	}
	if cmp.Comparable || len(cmp.Reasons) == 0 || !strings.Contains(strings.Join(cmp.Reasons, " "), "project:gek") {
		t.Fatalf("expected non-comparable citing project:gek, got %+v", cmp)
	}
	if len(cmp.New) != 0 || len(cmp.Fixed) != 0 || len(cmp.Existing) != 0 {
		t.Fatalf("must not fabricate counts on non-comparable report: %+v", cmp)
	}
}
