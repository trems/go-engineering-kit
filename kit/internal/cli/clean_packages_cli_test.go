package cli

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/trems/go-engineering-kit/kit/internal/report"
)

func TestCLIBinaryCleanPackagesRatchetAndFailClosed(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	if _, err := exec.LookPath("golangci-lint"); err != nil {
		t.Skip("golangci-lint not installed")
	}
	ctx := context.Background()
	bin := filepath.Join(t.TempDir(), "gek")
	build := exec.CommandContext(ctx, "go", "build", "-o", bin, "../../cmd/gek")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build gek: %v\n%s", err, out)
	}

	repo := t.TempDir()
	writeFile := func(rel, content string) {
		t.Helper()
		p := filepath.Join(repo, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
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

	writeFile("go.mod", "module example.com/cp\n\ngo 1.24\n")
	writeFile("internal/clean/touched.go", "package clean\n\nimport \"os\"\n\n// OldBad is pre-existing debt.\nfunc OldBad() {\n\tf, _ := os.Create(\"a.txt\")\n\tf.Close()\n}\n")
	writeFile("internal/clean/sibling.go", "package clean\n\nimport \"os\"\n\n// SiblingBad is unchanged sibling debt.\nfunc SiblingBad() {\n\tf, _ := os.Create(\"b.txt\")\n\tf.Close()\n}\n")
	writeFile("internal/legacy/touched.go", "package legacy\n\nimport \"os\"\n\n// LegacyBad is pre-existing legacy debt.\nfunc LegacyBad() {\n\tf, _ := os.Create(\"c.txt\")\n\tf.Close()\n}\n")
	writeFile("gek.yaml", "version: 1\nprofile: minimal\nclean_packages:\n  - internal/clean/**\n")
	git("init", "-q")
	git("add", ".")
	git("commit", "-q", "-m", "baseline")
	base := git("rev-parse", "HEAD")

	// Benign edit to matched file surfaces old unchecked Close.
	writeFile("internal/clean/touched.go", "package clean\n\nimport \"os\"\n\n// OldBad is pre-existing debt.\nfunc OldBad() {\n\tf, _ := os.Create(\"a.txt\")\n\tf.Close()\n}\n\n// benign comment\n")
	// Benign edit to unmatched legacy file does NOT surface old unchecked Close.
	writeFile("internal/legacy/touched.go", "package legacy\n\nimport \"os\"\n\n// LegacyBad is pre-existing legacy debt.\nfunc LegacyBad() {\n\tf, _ := os.Create(\"c.txt\")\n\tf.Close()\n}\n\n// benign comment\n")

	cmd := exec.CommandContext(ctx, bin, "diff", "--dir", repo, "--base", base, "--format", "json")
	out, err := cmd.CombinedOutput()
	if err == nil || cmd.ProcessState.ExitCode() != 1 {
		t.Fatalf("clean_packages diff want exit 1, got %d (err=%v)\n%s", cmd.ProcessState.ExitCode(), err, out)
	}
	var rep report.Report
	if err := json.Unmarshal(out, &rep); err != nil {
		t.Fatalf("bad json: %v\n%s", err, out)
	}
	sawClean, sawSibling, sawLegacy := false, false, false
	for _, f := range rep.Findings {
		switch {
		case strings.Contains(f.File, "internal/clean/touched.go"):
			sawClean = true
		case strings.Contains(f.File, "internal/clean/sibling.go"):
			sawSibling = true
		case strings.Contains(f.File, "internal/legacy/touched.go"):
			sawLegacy = true
		}
	}
	if !sawClean || sawSibling || sawLegacy {
		t.Fatalf("unexpected findings (clean=%v sibling=%v legacy=%v): %+v", sawClean, sawSibling, sawLegacy, rep.Findings)
	}

	// Invalid clean_packages on empty diff exits 2.
	writeFile("gek.yaml", "version: 1\nclean_packages:\n  - internal/a**b\n")
	git("checkout", "--", "internal/clean/touched.go", "internal/legacy/touched.go")
	cmd = exec.CommandContext(ctx, bin, "diff", "--dir", repo, "--base", base, "--format", "json")
	out, err = cmd.CombinedOutput()
	if err == nil || cmd.ProcessState.ExitCode() != 2 {
		t.Fatalf("invalid clean_packages on empty diff want exit 2, got %d (err=%v)\n%s", cmd.ProcessState.ExitCode(), err, out)
	}

	// Changed clean_packages between two audits makes gek compare report comparable: false.
	writeFile("gek.yaml", "version: 1\nprofile: minimal\nclean_packages:\n  - internal/clean/**\n")
	auditA := filepath.Join(t.TempDir(), "a.json")
	auditB := filepath.Join(t.TempDir(), "b.json")
	cmdA := exec.CommandContext(ctx, bin, "audit", "--dir", repo, "--report-only", "--format", "json")
	outA, err := cmdA.Output()
	if err != nil {
		t.Fatalf("audit A failed: %v", err)
	}
	if err := os.WriteFile(auditA, outA, 0o600); err != nil {
		t.Fatal(err)
	}
	writeFile("gek.yaml", "version: 1\nprofile: minimal\nclean_packages:\n  - internal/other/**\n")
	cmdB := exec.CommandContext(ctx, bin, "audit", "--dir", repo, "--report-only", "--format", "json")
	outB, err := cmdB.Output()
	if err != nil {
		t.Fatalf("audit B failed: %v", err)
	}
	if err := os.WriteFile(auditB, outB, 0o600); err != nil {
		t.Fatal(err)
	}
	cmdCmp := exec.CommandContext(ctx, bin, "compare", "--baseline", auditA, "--current", auditB, "--format", "json")
	outCmp, err := cmdCmp.CombinedOutput()
	if err != nil {
		t.Fatalf("compare failed: %v\n%s", err, outCmp)
	}
	var cmp report.Comparison
	if err := json.Unmarshal(outCmp, &cmp); err != nil {
		t.Fatalf("bad compare json: %v\n%s", err, outCmp)
	}
	if cmp.Comparable || !strings.Contains(strings.Join(cmp.Reasons, " "), "policy_digest") {
		t.Fatalf("expected non-comparable citing policy_digest, got %+v", cmp)
	}
}
