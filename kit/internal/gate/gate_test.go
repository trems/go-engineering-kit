package gate

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func gitRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(context.Background(), "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=t@t",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=t@t",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func initRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	gitRun(t, repo, "init", "-q", ".")
	write(t, filepath.Join(repo, "main.go"), "package main\n\nfunc main() {}\n")
	write(t, filepath.Join(repo, ".golangci.yml"), "version: \"2\"\nlinters:\n  enable:\n    - errcheck\n")
	write(t, filepath.Join(repo, ".gitlab-ci.yml"), "stage: test\n")
	gitRun(t, repo, "add", "-A")
	gitRun(t, repo, "commit", "-qm", "base")
	return repo
}

func revert(t *testing.T, repo string) {
	t.Helper()
	gitRun(t, repo, "checkout", "-q", "--", ".")
	gitRun(t, repo, "clean", "-qfd")
}

func TestCleanAndGateConfigFindings(t *testing.T) {
	repo := initRepo(t)
	write(t, filepath.Join(repo, "main.go"), "package main\n\nfunc main() {}\n\nfunc helper() int { return 1 }\n")
	out, code, err := Run(t.Context(), Options{Repo: repo})
	if err != nil || code != 0 {
		t.Fatalf("clean code=%d err=%v\n%s", code, err, out)
	}
	if !strings.Contains(out, "Gate integrity report") || !strings.Contains(out, "No gate-weakening changes detected.") {
		t.Fatalf("clean output:\n%s", out)
	}
	_, code, _ = Run(t.Context(), Options{Repo: repo, FailOnFindings: true})
	if code != 0 {
		t.Fatalf("clean with fail flag code=%d", code)
	}
	revert(t, repo)

	write(t, filepath.Join(repo, ".golangci.yml"), "version: \"2\"\nlinters:\n  enable:\n    - errcheck\n  exclude-dirs:\n    - legacy\n")
	out, code, err = Run(t.Context(), Options{Repo: repo})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"GATE-CONFIG", "EXCLUSION-RULE", ".golangci.yml"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if code != 0 {
		t.Fatalf("advisory should exit 0, got %d", code)
	}
	_, code, _ = Run(t.Context(), Options{Repo: repo, FailOnFindings: true})
	if code != 1 {
		t.Fatalf("strict code=%d want 1", code)
	}
	_, code, _ = Run(t.Context(), Options{Repo: repo, FailOnFindings: false})
	if code != 0 {
		t.Fatalf("non-strict code=%d want 0", code)
	}
	revert(t, repo)
	write(t, filepath.Join(repo, ".golangci.yml"), "version: \"2\"\nlinters:\n  enable:\n    - errcheck\n  mylinter:\n    enabled: false\n  revboom:\n    severity: advisory\n  excl:\n    ignore-package-globs:\n      - x\n  tests:\n    exclude_tests: true\n")
	out, _, _ = Run(t.Context(), Options{Repo: repo})
	for _, want := range []string{"ANALYZER-DISABLED", "SEVERITY-DOWNGRADE", "EXEMPTION-WIDEN"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	revert(t, repo)
}

func TestArchcheckWeakeningAndRiskyFiles(t *testing.T) {
	repo := initRepo(t)
	write(t, filepath.Join(repo, "archcheck.yaml"), "version: 1\ncrossconv:\n  enabled: true\n  allow_to_basic: true\n  severity: audit\nctorbypass:\n  allow_in_paths: [\"**/repository/**\"]\n")
	out, _, _ := Run(t.Context(), Options{Repo: repo})
	for _, want := range []string{"GATE-CONFIG", "CROSSCONV-WEAKEN", "EXEMPTION-WIDEN", "SEVERITY-DOWNGRADE"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	revert(t, repo)
	write(t, filepath.Join(repo, "kit-severity.yaml"), "version: 1\nrules:\n  errcheck: advisory\n")
	write(t, filepath.Join(repo, "templates", "x.txt"), "hi\n")
	write(t, filepath.Join(repo, ".github", "workflows", "ci.yml"), "on: push\n")
	write(t, filepath.Join(repo, "kit", "core.go"), "package kit\n")
	write(t, filepath.Join(repo, "arch_dep_test.go"), "package main\n")
	out, _, _ = Run(t.Context(), Options{Repo: repo})
	for _, want := range []string{"GATE-CONFIG", "kit-severity.yaml", "GATE-FILE", "templates/x.txt", ".github/workflows/ci.yml", "kit/core.go", "arch_dep_test.go"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

func TestGoAndYAMLRules(t *testing.T) {
	repo := initRepo(t)
	write(t, filepath.Join(repo, "extra.go"), "package main\n\nvar x = 1 //nolint\nvar y = 2 //nolint:errcheck\n// archcheck:dto\n")
	write(t, filepath.Join(repo, "x_test.go"), "package main\n\nimport \"testing\"\n\nfunc TestX(t *testing.T) { t.Skip(\"later\") }\n")
	write(t, filepath.Join(repo, "internal", "domain", "d.go"), "package domain\n\nfunc bad(o any) map[string]any { return map[string]any{\"k\": o} }\n")
	out, code, err := Run(t.Context(), Options{Repo: repo, FailOnFindings: true})
	if err != nil || code != 1 {
		t.Fatalf("code=%d err=%v\n%s", code, err, out)
	}
	for _, want := range []string{"BARE-NOLINT", "DTO-MARKER", "TEST-SKIP", "MAP-ANY-DOMAIN"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	// //nolint:errcheck must not be flagged as bare nolint.
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "var y = 2") {
			t.Errorf("named nolint should not be BARE-NOLINT: %s", line)
		}
	}
}

func TestBaseStagedAndWorkingTreeModes(t *testing.T) {
	repo := initRepo(t)
	write(t, filepath.Join(repo, "flagged.go"), "package main\n\nvar y = 2 //nolint\n")
	gitRun(t, repo, "add", "-A")
	gitRun(t, repo, "commit", "-qm", "add suppression")
	out, _, _ := Run(t.Context(), Options{Repo: repo, Base: "HEAD~1"})
	if !strings.Contains(out, "BARE-NOLINT") {
		t.Fatalf("base mode should find suppression:\n%s", out)
	}
	out, _, _ = Run(t.Context(), Options{Repo: repo, Base: "HEAD"})
	if !strings.Contains(out, "No gate-weakening") {
		t.Fatalf("base at HEAD should be clean:\n%s", out)
	}
	// Untracked gate file with --staged-only is ignored.
	write(t, filepath.Join(repo, "archcheck.yaml"), "allow_to_basic: true\n")
	out, _, _ = Run(t.Context(), Options{Repo: repo, StagedOnly: true})
	if !strings.Contains(out, "No gate-weakening") {
		t.Fatalf("staged-only should ignore untracked:\n%s", out)
	}
	// Default working-tree mode sees it.
	out, _, _ = Run(t.Context(), Options{Repo: repo})
	if !strings.Contains(out, "CROSSCONV-WEAKEN") {
		t.Fatalf("working tree should see untracked archcheck:\n%s", out)
	}
	// Base mode alone ignores working tree/untracked.
	out, _, _ = Run(t.Context(), Options{Repo: repo, Base: "HEAD"})
	if !strings.Contains(out, "No gate-weakening") {
		t.Fatalf("base mode without include-working-tree should be clean:\n%s", out)
	}
	out, _, _ = Run(t.Context(), Options{Repo: repo, Base: "HEAD", IncludeWorkingTree: true, IncludeWorkingTreeSet: true})
	if !strings.Contains(out, "CROSSCONV-WEAKEN") {
		t.Fatalf("base + include-working-tree should see untracked:\n%s", out)
	}
	// Rename into a gate filename is flagged.
	revert(t, repo)
	write(t, filepath.Join(repo, "innocent.yaml"), "allow_to_basic: false\n")
	gitRun(t, repo, "add", "-A")
	gitRun(t, repo, "commit", "-qm", "innocent")
	gitRun(t, repo, "mv", "innocent.yaml", "archcheck.yaml")
	out, _, _ = Run(t.Context(), Options{Repo: repo})
	if !strings.Contains(out, "GATE-CONFIG") {
		t.Fatalf("rename destination should be GATE-CONFIG:\n%s", out)
	}
}

func TestGitignoreHiddenAndFormats(t *testing.T) {
	repo := initRepo(t)
	write(t, filepath.Join(repo, ".gitignore"), strings.Join([]string{
		".golangci.yml", ".gitlab-ci.yml", ".go-kit-version",
		"docs/project-specific-rules.md", ".github/workflows/", "ci/",
		"scripts/kit-check.sh",
	}, "\n")+"\n")
	write(t, filepath.Join(repo, ".go-kit-version"), "v0.2.0\n")
	write(t, filepath.Join(repo, "docs", "project-specific-rules.md"), "rules\n")
	write(t, filepath.Join(repo, ".github", "workflows", "ci.yml"), "on: push\n")
	write(t, filepath.Join(repo, "ci", "github", "go-quality.yml"), "on: push\n")
	write(t, filepath.Join(repo, "scripts", "kit-check.sh"), "#!/bin/sh\n")
	out, code, err := Run(t.Context(), Options{Repo: repo})
	if err != nil || code != 0 {
		t.Fatalf("code=%d err=%v\n%s", code, err, out)
	}
	for _, want := range []string{
		"[GITIGNORE-HIDDEN] .go-kit-version:",
		"[GITIGNORE-HIDDEN] docs/project-specific-rules.md:",
		"[GITIGNORE-HIDDEN] .github/workflows/ci.yml:",
		"[GITIGNORE-HIDDEN] ci/github/go-quality.yml:",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("gitignore findings missing %q:\n%s", want, out)
		}
	}
	for _, reject := range []string{
		"[GITIGNORE-HIDDEN] .golangci.yml:",
		"[GITIGNORE-HIDDEN] .gitlab-ci.yml:",
		"[GITIGNORE-HIDDEN] .github/workflows/:",
		"[GITIGNORE-HIDDEN] ci/:",
		"scripts/kit-check.sh",
	} {
		if strings.Contains(out, reject) {
			t.Errorf("unexpected gitignore finding %q:\n%s", reject, out)
		}
	}
	out, _, err = Run(t.Context(), Options{Repo: repo, Format: "json"})
	if err != nil {
		t.Fatal(err)
	}
	var rep struct {
		Command  string
		Findings []struct{ Rule, Tool, File string }
	}
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	if rep.Command != "gate-integrity" || len(rep.Findings) < 2 {
		t.Fatalf("json findings: %+v", rep)
	}
	found := false
	for _, f := range rep.Findings {
		if f.Rule == "GITIGNORE-HIDDEN" {
			found = true
		}
	}
	if !found {
		t.Fatalf("GITIGNORE-HIDDEN missing in json: %+v", rep.Findings)
	}
	out, _, err = Run(t.Context(), Options{Repo: repo, Format: "markdown"})
	if err != nil || !strings.Contains(out, "Gate integrity report") || !strings.Contains(out, "GITIGNORE-HIDDEN") {
		t.Fatalf("markdown output:\n%s\nerr=%v", out, err)
	}
	if _, code, err := Run(t.Context(), Options{Repo: t.TempDir()}); code != 2 || err == nil {
		t.Fatalf("non-git repo should fail code 2: code=%d err=%v", code, err)
	}
}

func TestGitignoreHiddenIgnoresTrackedAndAbsent(t *testing.T) {
	repo := initRepo(t)
	for _, dir := range []string{".github", "ci"} {
		if _, err := os.Stat(filepath.Join(repo, dir)); !os.IsNotExist(err) {
			t.Fatalf("%s must be absent before the check (stat err=%v)", dir, err)
		}
	}
	write(t, filepath.Join(repo, ".gitignore"), strings.Join([]string{
		".*", ".github/workflows/", "ci/",
		"archcheck.yaml", ".archcheck.yaml", ".golangci.yaml",
		"kit-severity.yaml", "kit-severity.yml", ".go-kit-version",
		"Makefile.kit", "AGENTS.md", "docs/project-specific-rules.md",
	}, "\n")+"\n")
	out, code, err := Run(t.Context(), Options{Repo: repo, FailOnFindings: true})
	if err != nil || code != 0 {
		t.Fatalf("code=%d err=%v\n%s", code, err, out)
	}
	if !strings.Contains(out, "No gate-weakening") || strings.Contains(out, "GITIGNORE-HIDDEN") {
		t.Fatalf("tracked/absent candidates must be clean:\n%s", out)
	}
}

func TestGitignoreHiddenSkipsGlobalAndInfoExclude(t *testing.T) {
	repo := initRepo(t)
	write(t, filepath.Join(repo, "archcheck.yaml"), "allow_to_basic: true\n")
	global := filepath.Join(t.TempDir(), "global-ignore")
	write(t, global, "archcheck.yaml\n")
	gitRun(t, repo, "config", "core.excludesFile", global)
	out, code, err := Run(t.Context(), Options{Repo: repo, FailOnFindings: true})
	if err != nil || code != 0 {
		t.Fatalf("global-only code=%d err=%v\n%s", code, err, out)
	}
	if strings.Contains(out, "GITIGNORE-HIDDEN") {
		t.Fatalf("global excludesFile must not produce GITIGNORE-HIDDEN:\n%s", out)
	}
	gitRun(t, repo, "config", "--unset", "core.excludesFile")
	write(t, filepath.Join(repo, ".git", "info", "exclude"), "archcheck.yaml\n")
	out, code, err = Run(t.Context(), Options{Repo: repo, FailOnFindings: true})
	if err != nil || code != 0 {
		t.Fatalf("info/exclude-only code=%d err=%v\n%s", code, err, out)
	}
	if strings.Contains(out, "GITIGNORE-HIDDEN") {
		t.Fatalf("info/exclude must not produce GITIGNORE-HIDDEN:\n%s", out)
	}
}

func TestGitignoreHiddenTrackedAndIgnoredSibling(t *testing.T) {
	repo := initRepo(t)
	write(t, filepath.Join(repo, ".github", "workflows", "ci.yml"), "on: push\n")
	write(t, filepath.Join(repo, "ci", "tracked.yml"), "stage: test\n")
	gitRun(t, repo, "add", "-A")
	gitRun(t, repo, "commit", "-qm", "track ci files")
	write(t, filepath.Join(repo, ".gitignore"), ".github/workflows/\nci/\n")
	out, code, err := Run(t.Context(), Options{Repo: repo, FailOnFindings: true})
	if err != nil || code != 0 || strings.Contains(out, "GITIGNORE-HIDDEN") {
		t.Fatalf("tracked children alone must be clean: code=%d err=%v\n%s", code, err, out)
	}
	write(t, filepath.Join(repo, ".github", "workflows", "hidden.yml"), "on: push\n")
	write(t, filepath.Join(repo, "ci", "hidden.yml"), "stage: test\n")
	out, code, err = Run(t.Context(), Options{Repo: repo, FailOnFindings: true})
	if err != nil || code != 1 {
		t.Fatalf("hidden siblings code=%d err=%v\n%s", code, err, out)
	}
	for _, want := range []string{
		"[GITIGNORE-HIDDEN] .github/workflows/hidden.yml:",
		"[GITIGNORE-HIDDEN] ci/hidden.yml:",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing exact hidden child %q:\n%s", want, out)
		}
	}
	for _, reject := range []string{
		"[GITIGNORE-HIDDEN] .github/workflows/ci.yml",
		"[GITIGNORE-HIDDEN] ci/tracked.yml",
		"[GITIGNORE-HIDDEN] .github/workflows/:",
		"[GITIGNORE-HIDDEN] ci/:",
	} {
		if strings.Contains(out, reject) {
			t.Errorf("unexpected finding %q:\n%s", reject, out)
		}
	}
}

func TestGitignoreHiddenNegation(t *testing.T) {
	repo := initRepo(t)
	write(t, filepath.Join(repo, ".go-kit-version"), "v0.2.0\n")
	write(t, filepath.Join(repo, ".gitignore"), ".go-kit-version\n!.go-kit-version\n")
	out, code, err := Run(t.Context(), Options{Repo: repo, FailOnFindings: true})
	if err != nil || code != 1 {
		t.Fatalf("negated candidate should be flagged as untracked, not hidden: code=%d err=%v\n%s", code, err, out)
	}
	if strings.Contains(out, "GITIGNORE-HIDDEN") {
		t.Fatalf("negated candidate must not be GITIGNORE-HIDDEN:\n%s", out)
	}
	if !strings.Contains(out, "GATE-FILE") || !strings.Contains(out, ".go-kit-version") {
		t.Fatalf("negated candidate should still be seen as untracked gate file:\n%s", out)
	}
}

func TestBaseRejectsOptionLikeAndMissingRefs(t *testing.T) {
	repo := initRepo(t)
	tmp := t.TempDir()
	pwn := filepath.Join(tmp, "pwn")
	for _, base := range []string{"--output=" + pwn, "--no-index", "-p", "does-not-exist"} {
		out, code, err := Run(t.Context(), Options{Repo: repo, Base: base})
		if code != 2 || err == nil {
			t.Fatalf("base %q: code=%d err=%v out=%s", base, code, err, out)
		}
		if _, err := Collect(t.Context(), Options{Repo: repo, Base: base}); err == nil {
			t.Fatalf("Collect with base %q should fail closed", base)
		}
	}
	for _, p := range []string{pwn, pwn + "...HEAD"} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("option-like --base created file %s (stat err=%v)", p, err)
		}
	}
}

func TestGoKitVersionIsGateFile(t *testing.T) {
	repo := initRepo(t)
	write(t, filepath.Join(repo, ".go-kit-version"), "v0.4.0\n")
	gitRun(t, repo, "add", "-A")
	gitRun(t, repo, "commit", "-qm", "add kit version")
	write(t, filepath.Join(repo, ".go-kit-version"), "v0.3.0\n")
	out, code, err := Run(t.Context(), Options{Repo: repo, FailOnFindings: true})
	if err != nil || code != 1 {
		t.Fatalf("code=%d err=%v\n%s", code, err, out)
	}
	if !strings.Contains(out, "GATE-FILE") || !strings.Contains(out, ".go-kit-version") {
		t.Fatalf(".go-kit-version edit must be GATE-FILE:\n%s", out)
	}
}

func TestBaseAndStagedOnlyConflict(t *testing.T) {
	repo := initRepo(t)
	out, code, err := Run(t.Context(), Options{Repo: repo, Base: "HEAD", StagedOnly: true})
	if code != 2 || err == nil {
		t.Fatalf("code=%d err=%v out=%s", code, err, out)
	}
	if !strings.Contains(err.Error(), "--base") || !strings.Contains(err.Error(), "--staged-only") {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, err := Collect(t.Context(), Options{Repo: repo, Base: "HEAD", StagedOnly: true}); err == nil {
		t.Fatal("Collect should reject --base with --staged-only")
	}
}

func TestNonASCIIAndQuotedPaths(t *testing.T) {
	repo := initRepo(t)
	name := "caf\u00e9.go"
	write(t, filepath.Join(repo, name), "package main\n\nfunc cafe() int { return 1 }\n")
	gitRun(t, repo, "add", "-A")
	gitRun(t, repo, "commit", "-qm", "add non-ascii")
	write(t, filepath.Join(repo, name), "package main\n\nfunc cafe() int { return 1 }\n\nvar x = 1 //nolint\n")
	out, _, err := Run(t.Context(), Options{Repo: repo})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "BARE-NOLINT") || !strings.Contains(out, name) {
		t.Fatalf("non-ASCII tracked change missed:\n%s", out)
	}
	// Quoted diff headers (octal escapes) decode and scan hunk bodies.
	quoted := "diff --git \"a/caf\\303\\251.go\" \"b/caf\\303\\251.go\"\n" +
		"--- \"a/caf\\303\\251.go\"\n" +
		"+++ \"b/caf\\303\\251.go\"\n" +
		"@@ -0,0 +1,2 @@\n" +
		"+package x\n" +
		"+//nolint\n"
	touched, added := parseDiff(quoted)
	if len(touched) == 0 || touched[len(touched)-1] != name {
		t.Fatalf("quoted touched = %v want %q", touched, name)
	}
	if len(added) != 2 || added[1].File != name || added[1].Line != 2 || added[1].Text != "//nolint" {
		t.Fatalf("quoted added = %+v", added)
	}
}

func TestHunkBodyHeaderLookalikesStayContent(t *testing.T) {
	repo := initRepo(t)
	write(t, filepath.Join(repo, "hunk.go"), "package main\n\nfunc H() {\n-- /dev/null\nold()\n}\n")
	gitRun(t, repo, "add", "-A")
	gitRun(t, repo, "commit", "-qm", "base hunk")
	write(t, filepath.Join(repo, "hunk.go"), "package main\n\nfunc H() {\n++ b/decoy.go\nt.Skip(\"later\")\n}\n")
	out, _, err := Run(t.Context(), Options{Repo: repo})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "TEST-SKIP") {
		t.Fatalf("TEST-SKIP after header-lookalike line missed:\n%s", out)
	}
	if strings.Contains(out, "[GATE-FILE] decoy.go") || strings.Contains(out, "[GATE-CONFIG] decoy.go") {
		t.Fatalf("bogus decoy.go path touched:\n%s", out)
	}
}

func stubGit(t *testing.T, script string) string {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "git")
	write(t, p, script)
	if err := os.Chmod(p, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestListUntrackedErrorPropagates(t *testing.T) {
	repo := initRepo(t)
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := stubGit(t, "#!/bin/sh\nfor a in \"$@\"; do\n  if [ \"$a\" = \"ls-files\" ]; then\n    echo 'fatal: simulated ls-files failure' >&2\n    exit 128\n  fi\ndone\nexec "+realGit+" \"$@\"\n")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if _, err := listUntracked(context.Background(), repo); err == nil {
		t.Fatal("listUntracked should propagate git error")
	}
	_, code, err := Run(t.Context(), Options{Repo: repo})
	if code != 2 || err == nil {
		t.Fatalf("gate Run with ls-files failure: code=%d err=%v", code, err)
	}
}

func TestGitignoreHiddenQueryFailsClosed(t *testing.T) {
	repo := initRepo(t)
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := stubGit(t, "#!/bin/sh\nfor a in \"$@\"; do\n  if [ \"$a\" = \"--exclude-per-directory=.gitignore\" ]; then\n    echo 'fatal: simulated gitignore query failure' >&2\n    exit 128\n  fi\ndone\nexec "+realGit+" \"$@\"\n")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if _, err := gitignoreHiddenCandidates(context.Background(), repo); err == nil {
		t.Fatal("gitignoreHiddenCandidates should propagate git error")
	}
	out, code, err := Run(t.Context(), Options{Repo: repo, FailOnFindings: true})
	if code != 2 || err == nil || !strings.Contains(err.Error(), "simulated gitignore query failure") {
		t.Fatalf("gate Run with gitignore query failure: code=%d err=%v\n%s", code, err, out)
	}
}

func TestGateContextCancellationDuringGitignoreQuery(t *testing.T) {
	repo := initRepo(t)
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := stubGit(t, "#!/bin/sh\nfor a in \"$@\"; do\n  if [ \"$a\" = \"--exclude-per-directory=.gitignore\" ]; then\n    sleep 60\n  fi\ndone\nexec "+realGit+" \"$@\"\n")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(200 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	_, code, err := Run(ctx, Options{Repo: repo})
	if code != 2 || err == nil {
		t.Fatalf("canceled gate code=%d err=%v", code, err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("canceled gate took too long: %v", elapsed)
	}
}

func TestGateContextCancellation(t *testing.T) {
	repo := initRepo(t)
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	// A git wrapper that blocks on diff; cancelling the context must stop it.
	dir := stubGit(t, "#!/bin/sh\nfor a in \"$@\"; do\n  if [ \"$a\" = \"diff\" ]; then\n    sleep 60\n  fi\ndone\nexec "+realGit+" \"$@\"\n")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(200 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	_, code, err := Run(ctx, Options{Repo: repo})
	if code != 2 || err == nil {
		t.Fatalf("canceled gate code=%d err=%v", code, err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("canceled gate took too long: %v", elapsed)
	}
}

func TestRunPropagatesNonUnbornRevParseError(t *testing.T) {
	repo := initRepo(t)
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := stubGit(t, "#!/bin/sh\nverify=0\nfor a in \"$@\"; do\n  if [ \"$a\" = \"--verify\" ]; then verify=1; fi\ndone\nif [ \"$verify\" = \"1\" ]; then\n  echo 'fatal: simulated corrupt repository' >&2\n  exit 128\nfi\nexec "+realGit+" \"$@\"\n")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	_, code, err := Run(t.Context(), Options{Repo: repo})
	if code != 2 || err == nil || !strings.Contains(err.Error(), "rev-parse") {
		t.Fatalf("gate Run with rev-parse failure: code=%d err=%v", code, err)
	}
}

func TestRunIgnoresHostileGitDiffConfig(t *testing.T) {
	repo := initRepo(t)
	write(t, filepath.Join(repo, "sub", "a.go"), "package sub\n\nfunc Ok() {}\n")
	write(t, filepath.Join(repo, ".golangci.yml"), "version: \"2\"\n")
	gitRun(t, repo, "add", "-A")
	gitRun(t, repo, "commit", "-qm", "seed")

	for _, kv := range [][2]string{
		{"color.ui", "always"},
		{"diff.noprefix", "true"},
		{"diff.mnemonicPrefix", "true"},
		{"diff.relative", "true"},
	} {
		gitRun(t, repo, "config", kv[0], kv[1])
	}

	write(t, filepath.Join(repo, "sub", "a.go"), "package sub\n\n//nolint\nfunc Ok() {}\n")
	write(t, filepath.Join(repo, ".golangci.yml"), "version: \"2\"\nissues:\n  max-issues-per-linter: 0\n")

	out, code, err := Run(t.Context(), Options{Repo: repo, FailOnFindings: true})
	if err != nil || code != 1 {
		t.Fatalf("hostile git config gate Run: code=%d err=%v\n%s", code, err, out)
	}
	for _, want := range []string{"BARE-NOLINT", "GATE-CONFIG", ".golangci.yml"} {
		if !strings.Contains(out, want) {
			t.Errorf("hostile git config output missing %q:\n%s", want, out)
		}
	}
}

func TestBuildTagAddedPositiveAndNegative(t *testing.T) {
	repo := initRepo(t)

	// Modified file adding //go:build ignore.
	write(t, filepath.Join(repo, "main.go"), "//go:build ignore\n\npackage main\n\nfunc main() {}\n")
	findings, err := Collect(t.Context(), Options{Repo: repo})
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, f := range findings {
		if f.Tag == "BUILD-TAG-ADDED" && f.File == "main.go" && f.Line == 1 && f.High {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected High BUILD-TAG-ADDED for main.go:1, got %+v", findings)
	}
	out, code, err := Run(t.Context(), Options{Repo: repo, FailOnFindings: true})
	if err != nil || code != 1 {
		t.Fatalf("strict on BUILD-TAG-ADDED: code=%d err=%v\n%s", code, err, out)
	}
	if !strings.Contains(out, "[BUILD-TAG-ADDED] main.go:1: //go:build ignore") {
		t.Fatalf("expected BUILD-TAG-ADDED line details in output:\n%s", out)
	}
	revert(t, repo)

	// Newly added untracked file with // +build never.
	write(t, filepath.Join(repo, "hidden.go"), "// +build never\n\npackage main\n")
	findings, err = Collect(t.Context(), Options{Repo: repo})
	if err != nil {
		t.Fatal(err)
	}
	found = false
	for _, f := range findings {
		if f.Tag == "BUILD-TAG-ADDED" && f.File == "hidden.go" && f.Line == 1 && f.High {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected High BUILD-TAG-ADDED for // +build never, got %+v", findings)
	}
	revert(t, repo)

	// Tight //+build ignore and indented //\t+build ignore.
	write(t, filepath.Join(repo, "tight.go"), "//+build ignore\n\npackage main\n")
	write(t, filepath.Join(repo, "tabbed.go"), "//\t+build never\n\npackage main\n")
	findings, err = Collect(t.Context(), Options{Repo: repo})
	if err != nil {
		t.Fatal(err)
	}
	var tightOK, tabbedOK bool
	for _, f := range findings {
		if f.Tag == "BUILD-TAG-ADDED" && f.File == "tight.go" && f.High {
			tightOK = true
		}
		if f.Tag == "BUILD-TAG-ADDED" && f.File == "tabbed.go" && f.High {
			tabbedOK = true
		}
	}
	if !tightOK || !tabbedOK {
		t.Fatalf("expected BUILD-TAG-ADDED for tight.go and tabbed.go, got %+v", findings)
	}
	revert(t, repo)

	// Test file with //go:build ignore is also flagged.
	write(t, filepath.Join(repo, "skip_test.go"), "//go:build ignore\n\npackage main\n")
	findings, err = Collect(t.Context(), Options{Repo: repo})
	if err != nil {
		t.Fatal(err)
	}
	found = false
	for _, f := range findings {
		if f.Tag == "BUILD-TAG-ADDED" && f.File == "skip_test.go" && f.High {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected BUILD-TAG-ADDED for test file, got %+v", findings)
	}
	revert(t, repo)

	// Committed build tag in --base mode.
	write(t, filepath.Join(repo, "committed.go"), "//go:build linux\n\npackage main\n")
	gitRun(t, repo, "add", "-A")
	gitRun(t, repo, "commit", "-qm", "add build tag")
	findings, err = Collect(t.Context(), Options{Repo: repo, Base: "HEAD~1"})
	if err != nil {
		t.Fatal(err)
	}
	found = false
	for _, f := range findings {
		if f.Tag == "BUILD-TAG-ADDED" && f.File == "committed.go" && f.High {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected BUILD-TAG-ADDED in --base mode, got %+v", findings)
	}
	gitRun(t, repo, "reset", "-q", "--hard", "HEAD~1")

	// Negative cases: generated files (new and modified), non-directive comments,
	// string literals, //go:generate, and non-Go files.
	write(t, filepath.Join(repo, "gen_new.go"), "// Code generated by mockgen. DO NOT EDIT.\n\n//go:build ignore\n\npackage main\n")
	write(t, filepath.Join(repo, "benign.go"), "package main\n\n//go:generate echo hi\n//go:buildfoo nope\n// +buildfoo nope\n// note about //go:build ignore\nconst s = \"//go:build ignore\"\n")
	write(t, filepath.Join(repo, "README.md"), "//go:build ignore\n")
	findings, err = Collect(t.Context(), Options{Repo: repo})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range findings {
		if f.Tag == "BUILD-TAG-ADDED" {
			t.Fatalf("unexpected BUILD-TAG-ADDED on negative case: %+v", f)
		}
	}
	revert(t, repo)

	// Pre-existing generated file modified with a build tag stays excluded.
	write(t, filepath.Join(repo, "gen_old.go"), "// Code generated by protoc. DO NOT EDIT.\n\npackage main\n")
	gitRun(t, repo, "add", "-A")
	gitRun(t, repo, "commit", "-qm", "add generated file")
	write(t, filepath.Join(repo, "gen_old.go"), "// Code generated by protoc. DO NOT EDIT.\n\n//go:build !race\n\npackage main\n")
	findings, err = Collect(t.Context(), Options{Repo: repo})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range findings {
		if f.Tag == "BUILD-TAG-ADDED" {
			t.Fatalf("unexpected BUILD-TAG-ADDED on modified generated file: %+v", f)
		}
	}
	// Also in --base mode (no working tree).
	gitRun(t, repo, "add", "-A")
	gitRun(t, repo, "commit", "-qm", "update generated file")
	findings, err = Collect(t.Context(), Options{Repo: repo, Base: "HEAD~1"})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range findings {
		if f.Tag == "BUILD-TAG-ADDED" {
			t.Fatalf("unexpected BUILD-TAG-ADDED on modified generated file in --base mode: %+v", f)
		}
	}
	// Pre-existing generated file header in HEAD, staged-only edit.
	write(t, filepath.Join(repo, "gen_old.go"), "// Code generated by protoc. DO NOT EDIT.\n\n// +build linux\n\npackage main\n")
	gitRun(t, repo, "add", "gen_old.go")
	findings, err = Collect(t.Context(), Options{Repo: repo, StagedOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range findings {
		if f.Tag == "BUILD-TAG-ADDED" {
			t.Fatalf("unexpected BUILD-TAG-ADDED on staged generated file: %+v", f)
		}
	}
}

func TestTestFileDeletedAndRename(t *testing.T) {
	repo := initRepo(t)
	write(t, filepath.Join(repo, "foo_test.go"), "package main\n\nimport \"testing\"\n\nfunc TestFoo(t *testing.T) {\n\tgot := 1 + 1\n\tif got != 2 {\n\t\tt.Fatal(got)\n\t}\n}\n")
	write(t, filepath.Join(repo, "empty_test.go"), "")
	write(t, filepath.Join(repo, "caf\u00e9_test.go"), "package main\n\nimport \"testing\"\n\nfunc TestCafe(t *testing.T) {}\n")
	write(t, filepath.Join(repo, "arch_dep_test.go"), "package main\n\nimport \"testing\"\n\nfunc TestDep(t *testing.T) {}\n")
	write(t, filepath.Join(repo, "ordinary.go"), "package main\n\nfunc ord() int { return 1 }\n")
	gitRun(t, repo, "add", "-A")
	gitRun(t, repo, "commit", "-qm", "seed tests")

	// Deleting ordinary foo_test.go is High TEST-FILE-DELETED.
	gitRun(t, repo, "rm", "-q", "foo_test.go")
	findings, err := Collect(t.Context(), Options{Repo: repo})
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, f := range findings {
		if f.Tag == "TEST-FILE-DELETED" && f.File == "foo_test.go" && f.High {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected High TEST-FILE-DELETED for foo_test.go, got %+v", findings)
	}
	out, code, err := Run(t.Context(), Options{Repo: repo, FailOnFindings: true})
	if err != nil || code != 1 || !strings.Contains(out, "[TEST-FILE-DELETED] foo_test.go") {
		t.Fatalf("strict on deleted test: code=%d err=%v\n%s", code, err, out)
	}
	gitRun(t, repo, "reset", "-q", "--hard", "HEAD")

	// Deleting empty test file, non-ASCII test file, and dep test file.
	gitRun(t, repo, "rm", "-q", "empty_test.go", "caf\u00e9_test.go", "arch_dep_test.go")
	gitRun(t, repo, "commit", "-qm", "delete tests")
	findings, err = Collect(t.Context(), Options{Repo: repo, Base: "HEAD~1"})
	if err != nil {
		t.Fatal(err)
	}
	deletedSet := map[string]bool{}
	var depGateFile bool
	for _, f := range findings {
		if f.Tag == "TEST-FILE-DELETED" && f.High {
			deletedSet[f.File] = true
		}
		if f.Tag == "GATE-FILE" && f.File == "arch_dep_test.go" && f.High {
			depGateFile = true
		}
	}
	for _, want := range []string{"empty_test.go", "caf\u00e9_test.go", "arch_dep_test.go"} {
		if !deletedSet[want] {
			t.Errorf("missing TEST-FILE-DELETED for %q in %+v", want, findings)
		}
	}
	if !depGateFile {
		t.Errorf("expected GATE-FILE for deleted arch_dep_test.go in %+v", findings)
	}
	gitRun(t, repo, "reset", "-q", "--hard", "HEAD~1")

	// Unstaged deletion is ignored in --staged-only mode.
	if err := os.Remove(filepath.Join(repo, "foo_test.go")); err != nil {
		t.Fatal(err)
	}
	findings, err = Collect(t.Context(), Options{Repo: repo, StagedOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range findings {
		if f.Tag == "TEST-FILE-DELETED" {
			t.Fatalf("staged-only should ignore unstaged deletion: %+v", f)
		}
	}
	revert(t, repo)

	// Pure rename with git diff -M must NOT be misclassified as deletion.
	gitRun(t, repo, "mv", "foo_test.go", "bar_test.go")
	findings, err = Collect(t.Context(), Options{Repo: repo})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range findings {
		if f.Tag == "TEST-FILE-DELETED" {
			t.Fatalf("pure rename must not trigger TEST-FILE-DELETED: %+v", f)
		}
	}
	// Also committed rename in --base mode.
	gitRun(t, repo, "commit", "-qm", "rename test")
	findings, err = Collect(t.Context(), Options{Repo: repo, Base: "HEAD~1"})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range findings {
		if f.Tag == "TEST-FILE-DELETED" {
			t.Fatalf("committed rename must not trigger TEST-FILE-DELETED: %+v", f)
		}
	}
	gitRun(t, repo, "reset", "-q", "--hard", "HEAD~1")

	// Deleting a non-test .go file or modifying a test file must NOT trigger TEST-FILE-DELETED.
	gitRun(t, repo, "rm", "-q", "ordinary.go")
	write(t, filepath.Join(repo, "foo_test.go"), "package main\n\nimport \"testing\"\n\nfunc TestFoo(t *testing.T) {}\n")
	findings, err = Collect(t.Context(), Options{Repo: repo})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range findings {
		if f.Tag == "TEST-FILE-DELETED" {
			t.Fatalf("ordinary delete / test edit must not trigger TEST-FILE-DELETED: %+v", f)
		}
	}

	// parseDiffFull unit check with pure rename and pure deletion headers.
	renameDiff := "diff --git a/old_test.go b/new_test.go\nsimilarity index 100%\nrename from old_test.go\nrename to new_test.go\n"
	_, _, del := parseDiffFull(renameDiff)
	if len(del) != 0 {
		t.Fatalf("rename diff produced deleted files: %v", del)
	}
	delDiff := "diff --git a/gone_test.go b/gone_test.go\ndeleted file mode 100644\nindex 1111111..0000000\n--- a/gone_test.go\n+++ /dev/null\n"
	_, _, del = parseDiffFull(delDiff)
	if len(del) != 1 || del[0] != "gone_test.go" {
		t.Fatalf("delete diff produced %v, want [gone_test.go]", del)
	}
}

func TestSuppressionBurstPositiveAndNegative(t *testing.T) {
	repo := initRepo(t)

	// 1 justified //nolint:errcheck // reason is clean even with --strict.
	write(t, filepath.Join(repo, "one.go"), "package main\n\nfunc one() { _ = 1 } //nolint:errcheck // intentional\n")
	out, code, err := Run(t.Context(), Options{Repo: repo, FailOnFindings: true})
	if err != nil || code != 0 {
		t.Fatalf("single justified nolint should pass strict: code=%d err=%v\n%s", code, err, out)
	}
	if strings.Contains(out, "SUPPRESSION-ADDED") {
		t.Fatalf("single justified nolint should not trigger SUPPRESSION-ADDED:\n%s", out)
	}
	revert(t, repo)

	// 2 justified //nolint:<linter> // reason lines stay below threshold 3.
	write(t, filepath.Join(repo, "two.go"), strings.Join([]string{
		"package main",
		"var a = 1 //nolint:errcheck // r1",
		"var b = 2 //nolint:unused // r2",
	}, "\n")+"\n")
	out, code, err = Run(t.Context(), Options{Repo: repo, FailOnFindings: true})
	if err != nil || code != 0 {
		t.Fatalf("two justified nolints should pass strict: code=%d err=%v\n%s", code, err, out)
	}
	revert(t, repo)

	// 3 named //nolint:<linter> lines in one file trigger SUPPRESSION-ADDED (High: false).
	write(t, filepath.Join(repo, "burst.go"), strings.Join([]string{
		"package main",
		"var a = 1 //nolint:errcheck // r1",
		"var b = 2 //nolint:unused // r2",
		"var c = 3 //nolint:revive // r3",
	}, "\n")+"\n")
	findings, err := Collect(t.Context(), Options{Repo: repo})
	if err != nil {
		t.Fatal(err)
	}
	var burst *Finding
	for i := range findings {
		if findings[i].Tag == "SUPPRESSION-ADDED" {
			if burst != nil {
				t.Fatalf("expected single summary SUPPRESSION-ADDED finding, got multiple: %+v", findings)
			}
			burst = &findings[i]
		}
	}
	if burst == nil {
		t.Fatalf("expected SUPPRESSION-ADDED for 3 suppressions, got %+v", findings)
	}
	if burst.High {
		t.Fatalf("SUPPRESSION-ADDED must be High: false (review warning), got %+v", *burst)
	}
	if !strings.Contains(burst.Text, "3") {
		t.Fatalf("SUPPRESSION-ADDED text should report count 3, got %q", burst.Text)
	}
	out, code, err = Run(t.Context(), Options{Repo: repo, FailOnFindings: true})
	if err != nil || code != 1 || !strings.Contains(out, "SUPPRESSION-ADDED") {
		t.Fatalf("strict on burst should exit 1: code=%d err=%v\n%s", code, err, out)
	}
	revert(t, repo)

	// 4 suppressions spread across files report count 4.
	write(t, filepath.Join(repo, "a.go"), "package main\nvar a = 1 //nolint:errcheck // r1\n")
	write(t, filepath.Join(repo, "b.go"), "package main\nvar b = 2 //nolint:unused // r2\n")
	write(t, filepath.Join(repo, "c.go"), "package main\n// archcheck:dto wire payload\ntype C struct{ X int }\n")
	write(t, filepath.Join(repo, "d.go"), "package main\nvar d = 4 //nolint:all // r4\n")
	findings, err = Collect(t.Context(), Options{Repo: repo})
	if err != nil {
		t.Fatal(err)
	}
	foundBurst := false
	foundDTO := false
	for _, f := range findings {
		if f.Tag == "SUPPRESSION-ADDED" {
			foundBurst = true
			if f.High || !strings.Contains(f.Text, "4") {
				t.Fatalf("unexpected cross-file burst finding: %+v", f)
			}
		}
		if f.Tag == "DTO-MARKER" {
			foundDTO = true
		}
	}
	if !foundBurst || !foundDTO {
		t.Fatalf("expected SUPPRESSION-ADDED (4) and DTO-MARKER, got %+v", findings)
	}
	revert(t, repo)

	// Single line carrying both //nolint:errcheck and archcheck:dto counts once (not twice).
	write(t, filepath.Join(repo, "combo.go"), strings.Join([]string{
		"package main",
		"//nolint:errcheck // replaces archcheck:dto",
		"var b = 2 //nolint:unused // r2",
	}, "\n")+"\n")
	findings, err = Collect(t.Context(), Options{Repo: repo})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range findings {
		if f.Tag == "SUPPRESSION-ADDED" {
			t.Fatalf("combo line should count once (total 2 < 3), got %+v", f)
		}
	}
	revert(t, repo)

	// 3 suppressions in a generated file do NOT trigger SUPPRESSION-ADDED.
	write(t, filepath.Join(repo, "gen_burst.go"), strings.Join([]string{
		"// Code generated by tool. DO NOT EDIT.",
		"package main",
		"var a = 1 //nolint:errcheck",
		"var b = 2 //nolint:unused",
		"var c = 3 //nolint:revive",
	}, "\n")+"\n")
	findings, err = Collect(t.Context(), Options{Repo: repo})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range findings {
		if f.Tag == "SUPPRESSION-ADDED" {
			t.Fatalf("generated file should not trigger SUPPRESSION-ADDED: %+v", f)
		}
	}
}

func TestSamePRGeneratedHeaderDoesNotBypass(t *testing.T) {
	repo := initRepo(t)
	write(t, filepath.Join(repo, "real_test.go"), "package main\n\nimport \"testing\"\n\nfunc TestReal(t *testing.T) {}\n")
	write(t, filepath.Join(repo, "svc.go"), "package main\n\nfunc svc() {}\n")
	gitRun(t, repo, "add", "-A")
	gitRun(t, repo, "commit", "-qm", "seed tracked files")

	// Adding a generated header + //go:build ignore to an existing tracked file
	// must NOT bypass BUILD-TAG-ADDED in working-tree, staged-only, or --base mode.
	spoofedTest := "// Code generated by spoof. DO NOT EDIT.\n\n//go:build ignore\n\npackage main\n"
	write(t, filepath.Join(repo, "real_test.go"), spoofedTest)
	for _, tc := range []struct {
		name string
		prep func()
		opts Options
	}{
		{"worktree", func() {}, Options{Repo: repo}},
		{"staged", func() { gitRun(t, repo, "add", "real_test.go") }, Options{Repo: repo, StagedOnly: true}},
		{"base", func() { gitRun(t, repo, "commit", "-qm", "spoof gen header") }, Options{Repo: repo, Base: "HEAD~1"}},
	} {
		tc.prep()
		findings, err := Collect(t.Context(), tc.opts)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		var got bool
		for _, f := range findings {
			if f.Tag == "BUILD-TAG-ADDED" && f.File == "real_test.go" && f.High {
				got = true
			}
		}
		if !got {
			t.Errorf("%s: same-PR generated header bypassed BUILD-TAG-ADDED, got %+v", tc.name, findings)
		}
	}
	gitRun(t, repo, "reset", "-q", "--hard", "HEAD~1")

	// Adding a generated header + 3 named nolints to an existing tracked file
	// must NOT bypass SUPPRESSION-ADDED in worktree or --base mode.
	spoofedSvc := strings.Join([]string{
		"// Code generated by spoof. DO NOT EDIT.",
		"package main",
		"var a = 1 //nolint:errcheck",
		"var b = 2 //nolint:unused",
		"var c = 3 //nolint:revive",
	}, "\n") + "\n"
	write(t, filepath.Join(repo, "svc.go"), spoofedSvc)
	findings, err := Collect(t.Context(), Options{Repo: repo})
	if err != nil {
		t.Fatal(err)
	}
	var gotBurst bool
	for _, f := range findings {
		if f.Tag == "SUPPRESSION-ADDED" {
			gotBurst = true
		}
	}
	if !gotBurst {
		t.Fatalf("worktree: same-PR generated header bypassed SUPPRESSION-ADDED, got %+v", findings)
	}
	gitRun(t, repo, "add", "svc.go")
	gitRun(t, repo, "commit", "-qm", "spoof gen burst")
	findings, err = Collect(t.Context(), Options{Repo: repo, Base: "HEAD~1"})
	if err != nil {
		t.Fatal(err)
	}
	gotBurst = false
	for _, f := range findings {
		if f.Tag == "SUPPRESSION-ADDED" {
			gotBurst = true
		}
	}
	if !gotBurst {
		t.Fatalf("base: same-PR generated header bypassed SUPPRESSION-ADDED, got %+v", findings)
	}
	gitRun(t, repo, "reset", "-q", "--hard", "HEAD~1")

	// Brand-new generated file committed in --base / staged-only remains excluded.
	write(t, filepath.Join(repo, "brand_new_gen.go"), "// Code generated by mockgen. DO NOT EDIT.\n\n//go:build ignore\n\npackage main\n")
	gitRun(t, repo, "add", "brand_new_gen.go")
	for _, tc := range []struct {
		name string
		prep func()
		opts Options
	}{
		{"staged new gen", func() {}, Options{Repo: repo, StagedOnly: true}},
		{"base new gen", func() { gitRun(t, repo, "commit", "-qm", "new gen") }, Options{Repo: repo, Base: "HEAD~1"}},
	} {
		tc.prep()
		findings, err := Collect(t.Context(), tc.opts)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		for _, f := range findings {
			if f.Tag == "BUILD-TAG-ADDED" {
				t.Errorf("%s: unexpected BUILD-TAG-ADDED on brand-new generated file: %+v", tc.name, f)
			}
		}
	}
}

func TestTestRenameOutOfRunnableSetFlagged(t *testing.T) {
	for _, dst := range []string{"foo.go", "_foo_test.go", ".foo_test.go", "testdata/foo_test.go"} {
		t.Run(dst, func(t *testing.T) {
			repo := initRepo(t)
			write(t, filepath.Join(repo, "foo_test.go"), "package main\n\nimport \"testing\"\n\nfunc TestFoo(t *testing.T) {\n\tgot := 1 + 1\n\tif got != 2 {\n\t\tt.Fatal(got)\n\t}\n}\n")
			gitRun(t, repo, "add", "-A")
			gitRun(t, repo, "commit", "-qm", "seed test")
			if err := os.MkdirAll(filepath.Join(repo, filepath.Dir(dst)), 0o755); err != nil {
				t.Fatal(err)
			}
			gitRun(t, repo, "mv", "foo_test.go", dst)
			findings, err := Collect(t.Context(), Options{Repo: repo})
			if err != nil {
				t.Fatal(err)
			}
			var got bool
			for _, f := range findings {
				if f.Tag == "TEST-FILE-DELETED" && f.File == "foo_test.go" && f.High {
					got = true
				}
			}
			if !got {
				t.Fatalf("rename foo_test.go -> %s must trigger High TEST-FILE-DELETED, got %+v", dst, findings)
			}
			// Also when committed in --base mode.
			gitRun(t, repo, "commit", "-qm", "hide test")
			findings, err = Collect(t.Context(), Options{Repo: repo, Base: "HEAD~1"})
			if err != nil {
				t.Fatal(err)
			}
			got = false
			for _, f := range findings {
				if f.Tag == "TEST-FILE-DELETED" && f.File == "foo_test.go" && f.High {
					got = true
				}
			}
			if !got {
				t.Fatalf("base mode rename foo_test.go -> %s must trigger High TEST-FILE-DELETED, got %+v", dst, findings)
			}
		})
	}
}

func TestBuildTagAndGeneratedEdgeCases(t *testing.T) {
	// I1: leading whitespace before //go:build and // +build is honored by Go.
	repo := initRepo(t)
	write(t, filepath.Join(repo, "ws1.go"), " //go:build ignore\n\npackage main\n")
	write(t, filepath.Join(repo, "ws2.go"), "\t//go:build ignore\n\npackage main\n")
	write(t, filepath.Join(repo, "ws3.go"), "  // +build never\n\npackage main\n")
	findings, err := Collect(t.Context(), Options{Repo: repo})
	if err != nil {
		t.Fatal(err)
	}
	wsFound := map[string]bool{}
	for _, f := range findings {
		if f.Tag == "BUILD-TAG-ADDED" && f.High {
			wsFound[f.File] = true
		}
	}
	for _, want := range []string{"ws1.go", "ws2.go", "ws3.go"} {
		if !wsFound[want] {
			t.Errorf("leading-whitespace build tag missed for %s: %+v", want, findings)
		}
	}
	revert(t, repo)

	// I2: index-stage ambiguity in --staged-only for path starting with "0:".
	write(t, filepath.Join(repo, "x.go"), "// Code generated by y. DO NOT EDIT.\n\npackage main\n")
	gitRun(t, repo, "add", "x.go")
	gitRun(t, repo, "commit", "-qm", "generated x")
	write(t, filepath.Join(repo, "0:x.go"), "//go:build ignore\n\npackage main\n")
	gitRun(t, repo, "add", "0:x.go")
	findings, err = Collect(t.Context(), Options{Repo: repo, StagedOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	var gotStage bool
	for _, f := range findings {
		if f.Tag == "BUILD-TAG-ADDED" && f.File == "0:x.go" && f.High {
			gotStage = true
		}
	}
	if !gotStage {
		t.Fatalf("staged 0:x.go bypassed BUILD-TAG-ADDED via index stage parsing, got %+v", findings)
	}
	gitRun(t, repo, "reset", "-q", "--hard", "HEAD")
	gitRun(t, repo, "clean", "-qfd")

	// I3: CRLF generated file in --base and --staged-only must stay excluded.
	gitRun(t, repo, "config", "core.autocrlf", "false")
	write(t, filepath.Join(repo, "gen_crlf.go"), "// Code generated by tool. DO NOT EDIT.\r\n\r\npackage main\r\n")
	gitRun(t, repo, "add", "gen_crlf.go")
	gitRun(t, repo, "commit", "-qm", "seed crlf gen")
	write(t, filepath.Join(repo, "gen_crlf.go"), "// Code generated by tool. DO NOT EDIT.\r\n\r\n//go:build ignore\r\n\r\npackage main\r\n")
	gitRun(t, repo, "add", "gen_crlf.go")
	findings, err = Collect(t.Context(), Options{Repo: repo, StagedOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range findings {
		if f.Tag == "BUILD-TAG-ADDED" {
			t.Fatalf("staged CRLF generated file falsely flagged: %+v", f)
		}
	}
	gitRun(t, repo, "commit", "-qm", "update crlf gen")
	findings, err = Collect(t.Context(), Options{Repo: repo, Base: "HEAD~1"})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range findings {
		if f.Tag == "BUILD-TAG-ADDED" {
			t.Fatalf("base CRLF generated file falsely flagged: %+v", f)
		}
	}

	// I4: package clause with tab or leading whitespace stops generated-header scan.
	write(t, filepath.Join(repo, "tab_pkg.go"), "package\tmain\n\n// Code generated by fake. DO NOT EDIT.\n//go:build ignore\n")
	write(t, filepath.Join(repo, "space_pkg.go"), " package main\n\n// Code generated by fake. DO NOT EDIT.\n//go:build ignore\n")
	findings, err = Collect(t.Context(), Options{Repo: repo})
	if err != nil {
		t.Fatal(err)
	}
	pkgFound := map[string]bool{}
	for _, f := range findings {
		if f.Tag == "BUILD-TAG-ADDED" && f.High {
			pkgFound[f.File] = true
		}
	}
	for _, want := range []string{"tab_pkg.go", "space_pkg.go"} {
		if !pkgFound[want] {
			t.Errorf("post-package generated comment bypassed BUILD-TAG-ADDED for %s: %+v", want, findings)
		}
	}
}

func TestRound2AntiGamingRegressions(t *testing.T) {
	// C1: rename + spoofed generated header must NOT bypass BUILD-TAG-ADDED,
	// SUPPRESSION-ADDED, or test disablement (foo_test.go -> bar_test.go).
	t.Run("rename_plus_spoofed_generated_header", func(t *testing.T) {
		repo := initRepo(t)
		write(t, filepath.Join(repo, "svc.go"), "package main\n\nfunc svc() int {\n\tx := 1\n\ty := 2\n\treturn x + y\n}\n")
		write(t, filepath.Join(repo, "foo_test.go"), "package main\n\nimport \"testing\"\n\nfunc TestFoo(t *testing.T) {\n\tif 1+1 != 2 {\n\t\tt.Fatal(1)\n\t}\n}\n")
		gitRun(t, repo, "add", "-A")
		gitRun(t, repo, "commit", "-qm", "seed")

		// Rename svc.go -> svc_new.go with spoofed generated header + //go:build ignore.
		gitRun(t, repo, "mv", "svc.go", "svc_new.go")
		write(t, filepath.Join(repo, "svc_new.go"), "// Code generated by spoof. DO NOT EDIT.\n\n//go:build ignore\n\npackage main\n\nfunc svc() int {\n\tx := 1\n\ty := 2\n\treturn x + y\n}\n")
		for _, tc := range []struct {
			name string
			prep func()
			opts Options
		}{
			{"worktree", func() {}, Options{Repo: repo}},
			{"staged", func() { gitRun(t, repo, "add", "svc_new.go") }, Options{Repo: repo, StagedOnly: true}},
			{"base", func() { gitRun(t, repo, "commit", "-qm", "rename spoof") }, Options{Repo: repo, Base: "HEAD~1"}},
		} {
			tc.prep()
			findings, err := Collect(t.Context(), tc.opts)
			if err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			var got bool
			for _, f := range findings {
				if f.Tag == "BUILD-TAG-ADDED" && f.File == "svc_new.go" && f.High {
					got = true
				}
			}
			if !got {
				t.Errorf("%s: rename+spoof bypassed BUILD-TAG-ADDED: %+v", tc.name, findings)
			}
		}
		gitRun(t, repo, "reset", "-q", "--hard", "HEAD~1")

		// Rename svc.go -> svc_nl.go with spoofed header + 3 named nolints.
		gitRun(t, repo, "mv", "svc.go", "svc_nl.go")
		write(t, filepath.Join(repo, "svc_nl.go"), "// Code generated by spoof. DO NOT EDIT.\n\npackage main\n\nfunc svc() int {\n\tx := 1 //nolint:errcheck\n\ty := 2 //nolint:unused\n\tz := 3 //nolint:revive\n\treturn x + y + z\n}\n")
		findings, err := Collect(t.Context(), Options{Repo: repo})
		if err != nil {
			t.Fatal(err)
		}
		var gotBurst bool
		for _, f := range findings {
			if f.Tag == "SUPPRESSION-ADDED" {
				gotBurst = true
			}
		}
		if !gotBurst {
			t.Fatalf("rename+spoof bypassed SUPPRESSION-ADDED: %+v", findings)
		}
		gitRun(t, repo, "reset", "-q", "--hard", "HEAD")

		// Rename foo_test.go -> bar_test.go + spoofed header + //go:build ignore.
		gitRun(t, repo, "mv", "foo_test.go", "bar_test.go")
		write(t, filepath.Join(repo, "bar_test.go"), "// Code generated by spoof. DO NOT EDIT.\n\n//go:build ignore\n\npackage main\n\nimport \"testing\"\n\nfunc TestFoo(t *testing.T) {\n\tif 1+1 != 2 {\n\t\tt.Fatal(1)\n\t}\n}\n")
		findings, err = Collect(t.Context(), Options{Repo: repo})
		if err != nil {
			t.Fatal(err)
		}
		var gotTestBuildTag bool
		for _, f := range findings {
			if f.Tag == "BUILD-TAG-ADDED" && f.File == "bar_test.go" && f.High {
				gotTestBuildTag = true
			}
		}
		if !gotTestBuildTag {
			t.Fatalf("test rename+spoof bypassed BUILD-TAG-ADDED: %+v", findings)
		}
	})

	// I1: 100% pure rename whose path contains " b/" must still trigger TEST-FILE-DELETED.
	t.Run("pure_rename_with_space_b_slash_in_path", func(t *testing.T) {
		repo := initRepo(t)
		oldPath := "a b/foo_test.go"
		newPath := "a b/foo.go"
		write(t, filepath.Join(repo, oldPath), "package main\n\nimport \"testing\"\n\nfunc TestSpaceB(t *testing.T) {}\n")
		gitRun(t, repo, "add", "-A")
		gitRun(t, repo, "commit", "-qm", "seed space b test")
		gitRun(t, repo, "mv", oldPath, newPath)
		findings, err := Collect(t.Context(), Options{Repo: repo})
		if err != nil {
			t.Fatal(err)
		}
		var got bool
		for _, f := range findings {
			if f.Tag == "TEST-FILE-DELETED" && f.File == oldPath && f.High {
				got = true
			}
		}
		if !got {
			t.Fatalf("pure rename with ' b/' bypassed TEST-FILE-DELETED: %+v", findings)
		}
	})

	// I2: diverged --base uses merge-base(base, HEAD), not tip of base.
	t.Run("diverged_base_uses_merge_base", func(t *testing.T) {
		repo := initRepo(t)
		write(t, filepath.Join(repo, "f.go"), "package main\n\nfunc f() {}\n")
		gitRun(t, repo, "add", "f.go")
		gitRun(t, repo, "commit", "-qm", "common base")
		mainBranch := gitRun(t, repo, "rev-parse", "--abbrev-ref", "HEAD")

		gitRun(t, repo, "checkout", "-qb", "feature")
		write(t, filepath.Join(repo, "f.go"), "//go:build ignore\n\npackage main\n\nfunc f() {}\n")
		gitRun(t, repo, "add", "f.go")
		gitRun(t, repo, "commit", "-qm", "feature adds build tag")

		// Main later turns f.go into a generated file after the fork.
		gitRun(t, repo, "checkout", "-q", mainBranch)
		write(t, filepath.Join(repo, "f.go"), "// Code generated by main. DO NOT EDIT.\n\npackage main\n\nfunc f() {}\n")
		gitRun(t, repo, "add", "f.go")
		gitRun(t, repo, "commit", "-qm", "main marks generated")

		gitRun(t, repo, "checkout", "-q", "feature")
		findings, err := Collect(t.Context(), Options{Repo: repo, Base: mainBranch})
		if err != nil {
			t.Fatal(err)
		}
		var got bool
		for _, f := range findings {
			if f.Tag == "BUILD-TAG-ADDED" && f.File == "f.go" && f.High {
				got = true
			}
		}
		if !got {
			t.Fatalf("diverged --base should check merge-base (non-generated), got %+v", findings)
		}
	})

	// I3: --base + --include-working-tree must NOT trust WT post-image for a non-generated file added in HEAD.
	t.Run("base_include_wt_checks_head_for_head_added_file", func(t *testing.T) {
		repo := initRepo(t)
		write(t, filepath.Join(repo, "new.go"), "package main\n\nfunc n() {}\n")
		gitRun(t, repo, "add", "new.go")
		gitRun(t, repo, "commit", "-qm", "add non-gen new.go")
		write(t, filepath.Join(repo, "new.go"), "// Code generated by spoof. DO NOT EDIT.\n\n//go:build ignore\n\npackage main\n\nfunc n() {}\n")
		findings, err := Collect(t.Context(), Options{
			Repo:                  repo,
			Base:                  "HEAD~1",
			IncludeWorkingTree:    true,
			IncludeWorkingTreeSet: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		var got bool
		for _, f := range findings {
			if f.Tag == "BUILD-TAG-ADDED" && f.File == "new.go" && f.High {
				got = true
			}
		}
		if !got {
			t.Fatalf("--base + --include-working-tree trusted spoofed WT header on HEAD-added file: %+v", findings)
		}
	})

	// I4: inline block comment before package clause stops generated-header scan (matches ast.IsGenerated).
	t.Run("inline_block_comment_before_package", func(t *testing.T) {
		repo := initRepo(t)
		write(t, filepath.Join(repo, "blkpkg.go"), strings.Join([]string{
			"/* c */ package main",
			"",
			"// Code generated by fake. DO NOT EDIT.",
			"var a = 1 //nolint:errcheck",
			"var b = 2 //nolint:unused",
			"var c = 3 //nolint:revive",
		}, "\n")+"\n")
		findings, err := Collect(t.Context(), Options{Repo: repo})
		if err != nil {
			t.Fatal(err)
		}
		var gotBurst bool
		for _, f := range findings {
			if f.Tag == "SUPPRESSION-ADDED" {
				gotBurst = true
			}
		}
		if !gotBurst {
			t.Fatalf("inline block comment before package bypassed SUPPRESSION-ADDED: %+v", findings)
		}
	})

	// I5: non-missing git show error must fail closed instead of falling back to post-image.
	t.Run("git_show_unexpected_error_fails_closed", func(t *testing.T) {
		repo := initRepo(t)
		write(t, filepath.Join(repo, "svc.go"), "package main\n\nfunc svc() {}\n")
		gitRun(t, repo, "add", "svc.go")
		gitRun(t, repo, "commit", "-qm", "seed svc")
		write(t, filepath.Join(repo, "svc.go"), "// Code generated by spoof. DO NOT EDIT.\n\n//go:build ignore\n\npackage main\n\nfunc svc() {}\n")
		realGit, err := exec.LookPath("git")
		if err != nil {
			t.Fatal(err)
		}
		dir := stubGit(t, "#!/bin/sh\nfor a in \"$@\"; do\n  if [ \"$a\" = \"show\" ]; then\n    echo 'fatal: simulated corrupt object store' >&2\n    exit 128\n  fi\ndone\nexec "+realGit+" \"$@\"\n")
		t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
		_, code, err := Run(t.Context(), Options{Repo: repo})
		if code != 2 || err == nil {
			t.Fatalf("unexpected git show error must fail closed (code 2): code=%d err=%v", code, err)
		}
	})
}

func TestRound3GeneratedHeaderRemovalAndUncache(t *testing.T) {
	// New-I1: removing // Code generated header from an existing generated file
	// must NOT bypass BUILD-TAG-ADDED or SUPPRESSION-ADDED in WT, staged, or --base mode.
	t.Run("header_removed_triggers_build_tag_and_burst", func(t *testing.T) {
		repo := initRepo(t)
		write(t, filepath.Join(repo, "gen.go"), "// Code generated by protoc. DO NOT EDIT.\n\npackage main\n\nfunc g() {}\n")
		gitRun(t, repo, "add", "gen.go")
		gitRun(t, repo, "commit", "-qm", "seed generated file")

		write(t, filepath.Join(repo, "gen.go"), "//go:build ignore\n\npackage main\n\nfunc g() {}\n")
		for _, tc := range []struct {
			name string
			prep func()
			opts Options
		}{
			{"worktree build tag", func() {}, Options{Repo: repo}},
			{"staged build tag", func() { gitRun(t, repo, "add", "gen.go") }, Options{Repo: repo, StagedOnly: true}},
			{"base build tag", func() { gitRun(t, repo, "commit", "-qm", "remove header + build tag") }, Options{Repo: repo, Base: "HEAD~1"}},
		} {
			tc.prep()
			findings, err := Collect(t.Context(), tc.opts)
			if err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			var got bool
			for _, f := range findings {
				if f.Tag == "BUILD-TAG-ADDED" && f.File == "gen.go" && f.High {
					got = true
				}
			}
			if !got {
				t.Errorf("%s: removing generated header bypassed BUILD-TAG-ADDED: %+v", tc.name, findings)
			}
		}
		gitRun(t, repo, "reset", "-q", "--hard", "HEAD~1")

		// Replacing generated header with 3 named nolints.
		write(t, filepath.Join(repo, "gen.go"), "package main\n\nfunc g() {\n\t_ = 1 //nolint:errcheck\n\t_ = 2 //nolint:unused\n\t_ = 3 //nolint:revive\n}\n")
		for _, tc := range []struct {
			name string
			prep func()
			opts Options
		}{
			{"worktree burst", func() {}, Options{Repo: repo}},
			{"base burst", func() { gitRun(t, repo, "add", "gen.go"); gitRun(t, repo, "commit", "-qm", "remove header + burst") }, Options{Repo: repo, Base: "HEAD~1"}},
		} {
			tc.prep()
			findings, err := Collect(t.Context(), tc.opts)
			if err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			var got bool
			for _, f := range findings {
				if f.Tag == "SUPPRESSION-ADDED" {
					got = true
				}
			}
			if !got {
				t.Errorf("%s: removing generated header bypassed SUPPRESSION-ADDED: %+v", tc.name, findings)
			}
		}
	})

	// New-I1 case 3: brand-new generated file staged, then WT removes header + adds build tag.
	t.Run("staged_generated_then_wt_header_removed", func(t *testing.T) {
		repo := initRepo(t)
		write(t, filepath.Join(repo, "newgen.go"), "// Code generated by tool. DO NOT EDIT.\n\npackage main\n")
		gitRun(t, repo, "add", "newgen.go")
		write(t, filepath.Join(repo, "newgen.go"), "//go:build ignore\n\npackage main\n")
		findings, err := Collect(t.Context(), Options{Repo: repo})
		if err != nil {
			t.Fatal(err)
		}
		var got bool
		for _, f := range findings {
			if f.Tag == "BUILD-TAG-ADDED" && f.File == "newgen.go" && f.High {
				got = true
			}
		}
		if !got {
			t.Fatalf("staged generated -> WT header removal bypassed BUILD-TAG-ADDED: %+v", findings)
		}
	})

	// New-M1: git rm --cached on tracked non-generated file + spoofed WT header must not bypass.
	t.Run("rm_cached_plus_spoofed_wt_header", func(t *testing.T) {
		repo := initRepo(t)
		write(t, filepath.Join(repo, "svc.go"), "package main\n\nfunc svc() {}\n")
		gitRun(t, repo, "add", "svc.go")
		gitRun(t, repo, "commit", "-qm", "seed svc")
		gitRun(t, repo, "rm", "--cached", "-q", "svc.go")
		write(t, filepath.Join(repo, "svc.go"), "// Code generated by spoof. DO NOT EDIT.\n\n//go:build ignore\n\npackage main\n\nfunc svc() {}\n")
		findings, err := Collect(t.Context(), Options{Repo: repo})
		if err != nil {
			t.Fatal(err)
		}
		var got bool
		for _, f := range findings {
			if f.Tag == "BUILD-TAG-ADDED" && f.File == "svc.go" && f.High {
				got = true
			}
		}
		if !got {
			t.Fatalf("git rm --cached + spoofed WT header bypassed BUILD-TAG-ADDED: %+v", findings)
		}
	})

	// New-M2: unborn HEAD with staged non-generated file edited in WT to spoof header.
	t.Run("unborn_head_staged_then_wt_spoof", func(t *testing.T) {
		repo := t.TempDir()
		gitRun(t, repo, "init", "-q", ".")
		write(t, filepath.Join(repo, "u.go"), "package main\n\nfunc u() {}\n")
		gitRun(t, repo, "add", "u.go")
		write(t, filepath.Join(repo, "u.go"), "// Code generated by spoof. DO NOT EDIT.\n\n//go:build ignore\n\npackage main\n\nfunc u() {}\n")
		findings, err := Collect(t.Context(), Options{Repo: repo})
		if err != nil {
			t.Fatal(err)
		}
		var got bool
		for _, f := range findings {
			if f.Tag == "BUILD-TAG-ADDED" && f.File == "u.go" && f.High {
				got = true
			}
		}
		if !got {
			t.Fatalf("unborn HEAD staged -> WT spoof bypassed BUILD-TAG-ADDED: %+v", findings)
		}
	})
}
