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
		".golangci.yml", ".go-kit-version", "Makefile.kit", "AGENTS.md",
		".gitlab-ci.yml", "docs/project-specific-rules.md", ".github/", "ci/",
		"scripts/kit-check.sh",
	}, "\n")+"\n")
	out, code, err := Run(t.Context(), Options{Repo: repo})
	if err != nil || code != 0 {
		t.Fatalf("code=%d err=%v\n%s", code, err, out)
	}
	for _, want := range []string{
		"GITIGNORE-HIDDEN", ".golangci.yml", ".go-kit-version", "Makefile.kit", "AGENTS.md",
		".gitlab-ci.yml", "docs/project-specific-rules.md", ".github/workflows", "ci/",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("gitignore findings missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "scripts/kit-check.sh") {
		t.Errorf("retired script must not be a gate candidate:\n%s", out)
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

func TestGitignoreHiddenFutureGateDirs(t *testing.T) {
	cases := []struct {
		name    string
		pattern string
		want    string
	}{
		{"workflows trailing slash", ".github/workflows/", ".github/workflows/"},
		{"workflows no slash", ".github/workflows", ".github/workflows/"},
		{"github dir", ".github/", ".github/workflows/"},
		{"ci trailing slash", "ci/", "ci/"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := initRepo(t)
			for _, dir := range []string{".github", "ci"} {
				if _, err := os.Stat(filepath.Join(repo, dir)); !os.IsNotExist(err) {
					t.Fatalf("%s must be absent before the check (stat err=%v)", dir, err)
				}
			}
			write(t, filepath.Join(repo, ".gitignore"), tc.pattern+"\n")
			out, code, err := Run(t.Context(), Options{Repo: repo, FailOnFindings: true})
			if err != nil || code != 1 {
				t.Fatalf("code=%d err=%v\n%s", code, err, out)
			}
			if !strings.Contains(out, "[GITIGNORE-HIDDEN] "+tc.want+":") {
				t.Fatalf("missing GITIGNORE-HIDDEN for %s with pattern %q:\n%s", tc.want, tc.pattern, out)
			}
		})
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

func TestIsGitIgnoredExitCodes(t *testing.T) {
	repo := t.TempDir()
	cases := []struct {
		name       string
		script     string
		wantIgnore bool
		wantErr    bool
	}{
		{"exit0 ignored", "#!/bin/sh\nexit 0\n", true, false},
		{"exit1 not ignored", "#!/bin/sh\nexit 1\n", false, false},
		{"exit128 error", "#!/bin/sh\necho 'fatal: simulated check-ignore failure' >&2\nexit 128\n", false, true},
		{"missing git spawn error", "", false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.script == "" {
				t.Setenv("PATH", t.TempDir())
			} else {
				t.Setenv("PATH", stubGit(t, tc.script))
			}
			got, err := isGitIgnored(context.Background(), repo, ".golangci.yml")
			if got != tc.wantIgnore || (err != nil) != tc.wantErr {
				t.Fatalf("isGitIgnored = (%v, %v), want (%v, err=%v)", got, err, tc.wantIgnore, tc.wantErr)
			}
		})
	}
}

func TestRunPropagatesCheckIgnoreError(t *testing.T) {
	repo := initRepo(t)
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := stubGit(t, "#!/bin/sh\nfor a in \"$@\"; do\n  if [ \"$a\" = \"check-ignore\" ]; then\n    echo 'fatal: simulated check-ignore failure' >&2\n    exit 128\n  fi\ndone\nexec "+realGit+" \"$@\"\n")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	_, code, err := Run(t.Context(), Options{Repo: repo})
	if code != 2 || err == nil {
		t.Fatalf("gate Run with check-ignore failure: code=%d err=%v", code, err)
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
