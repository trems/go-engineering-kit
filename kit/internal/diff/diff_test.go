package diff

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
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
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func initRepo(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	gitRun(t, dir, "init", "-q", ".")
	writeFile(t, filepath.Join(dir, "a.go"), "package a\n\nfunc A() int {\n\treturn 1\n}\n")
	writeFile(t, filepath.Join(dir, "b.go"), "package a\n\nfunc B() int {\n\treturn 2\n}\n")
	gitRun(t, dir, "add", "-A")
	gitRun(t, dir, "commit", "-qm", "base")
	return dir, gitRun(t, dir, "rev-parse", "HEAD")
}

func TestComputeHunksAndMatches(t *testing.T) {
	repo, base := initRepo(t)
	// Modify line 4 of a.go and add a line.
	writeFile(t, filepath.Join(repo, "a.go"), "package a\n\nfunc A() int {\n\tx := 1\n\t_ = x\n\treturn 1\n}\n")
	set, err := Compute(t.Context(), repo, base)
	if err != nil {
		t.Fatal(err)
	}
	if !set.Matches("a.go", 4, false) || !set.Matches("a.go", 5, false) {
		t.Fatalf("changed lines should match: %+v", set.Files["a.go"])
	}
	if set.Matches("a.go", 1, false) || set.Matches("a.go", 3, false) {
		t.Fatal("unchanged lines must not match without whole-files")
	}
	if !set.Matches("a.go", 1, true) {
		t.Fatal("whole-files should match any line in a changed file")
	}
	if set.Matches("b.go", 1, false) || set.Matches("b.go", 1, true) {
		t.Fatal("untouched file must not match")
	}
	// Staged edits are included in working tree vs merge-base.
	writeFile(t, filepath.Join(repo, "b.go"), "package a\n\nfunc B() int {\n\treturn 22\n}\n")
	gitRun(t, repo, "add", "b.go")
	set, err = Compute(t.Context(), repo, base)
	if err != nil {
		t.Fatal(err)
	}
	if !set.Matches("b.go", 4, false) {
		t.Fatalf("staged line should match: %+v", set.Files["b.go"])
	}
}

func TestPureRenameDoesNotMatch(t *testing.T) {
	repo, base := initRepo(t)
	gitRun(t, repo, "mv", "a.go", "renamed.go")
	set, err := Compute(t.Context(), repo, base)
	if err != nil {
		t.Fatal(err)
	}
	fc := set.Files["renamed.go"]
	if fc == nil {
		t.Fatalf("renamed file missing from set: %+v", set.Files)
	}
	if !fc.IsRenamed || fc.OldPath != "a.go" || fc.DirChanged() {
		t.Fatalf("rename metadata wrong: %+v", fc)
	}
	if set.Matches("renamed.go", 3, false) {
		t.Fatalf("pure same-dir rename must not match line mode: %+v", fc)
	}
	if !set.Matches("renamed.go", 3, true) {
		t.Fatalf("pure same-dir rename must match with whole-files: %+v", fc)
	}
	if set.Matches("a.go", 3, false) || set.Matches("a.go", 3, true) {
		t.Fatalf("old rename path must not match: %+v", fc)
	}
	// Adding a line to the renamed file matches only the added line.
	writeFile(t, filepath.Join(repo, "renamed.go"), "package a\n\nfunc A() int {\n\treturn 1\n}\n\nfunc Extra() {}\n")
	set, err = Compute(t.Context(), repo, base)
	if err != nil {
		t.Fatal(err)
	}
	if !set.Matches("renamed.go", 7, false) {
		t.Fatalf("added line after rename should match: %+v", set.Files["renamed.go"])
	}
	if set.Matches("renamed.go", 3, false) {
		t.Fatal("unchanged line in renamed file must not match")
	}

	// Cross-directory pure rename matches the destination in both modes.
	xrepo := t.TempDir()
	gitRun(t, xrepo, "init", "-q", ".")
	writeFile(t, filepath.Join(xrepo, "plain", "x.go"), "package plain\n\nfunc F() int {\n\treturn 1\n}\n")
	gitRun(t, xrepo, "add", "-A")
	gitRun(t, xrepo, "commit", "-qm", "base")
	xbase := gitRun(t, xrepo, "rev-parse", "HEAD")
	if err := os.MkdirAll(filepath.Join(xrepo, "domain"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitRun(t, xrepo, "mv", "plain/x.go", "domain/x.go")
	xset, err := Compute(t.Context(), xrepo, xbase)
	if err != nil {
		t.Fatal(err)
	}
	xfc := xset.Files["domain/x.go"]
	if xfc == nil || !xfc.IsRenamed || !xfc.DirChanged() {
		t.Fatalf("cross-dir rename metadata wrong: %+v", xfc)
	}
	if !xset.Matches("domain/x.go", 1, false) || !xset.Matches("domain/x.go", 3, true) {
		t.Fatalf("cross-dir pure rename must match in both modes: %+v", xfc)
	}
	if xset.Matches("plain/x.go", 1, false) || xset.Matches("plain/x.go", 1, true) {
		t.Fatal("cross-dir rename old path must not match")
	}
}

func TestUntrackedGoFileIsNew(t *testing.T) {
	repo, base := initRepo(t)
	writeFile(t, filepath.Join(repo, "new.go"), "package a\n\nfunc New() {}\n")
	writeFile(t, filepath.Join(repo, "notes.txt"), "hi\n")
	set, err := Compute(t.Context(), repo, base)
	if err != nil {
		t.Fatal(err)
	}
	if !set.Matches("new.go", 3, false) {
		t.Fatalf("untracked Go file should match every line: %+v", set.Files["new.go"])
	}
	if _, ok := set.Files["notes.txt"]; ok {
		t.Fatal("non-Go untracked file should not be tracked")
	}
}

func TestDeletedLinesOnlyDoNotMatch(t *testing.T) {
	repo, base := initRepo(t)
	// Remove a line without adding any.
	writeFile(t, filepath.Join(repo, "a.go"), "package a\nfunc A() int {\n\treturn 1\n}\n")
	set, err := Compute(t.Context(), repo, base)
	if err != nil {
		t.Fatal(err)
	}
	fc := set.Files["a.go"]
	if fc == nil {
		t.Fatalf("deletion-only edit missing from set: %+v", set.Files)
	}
	if set.Matches("a.go", 1, false) {
		t.Fatalf("deletion-only edit must not match line mode: %+v", fc)
	}
	if !set.Matches("a.go", 1, true) {
		t.Fatalf("deletion-only edit must match with whole-files: %+v", fc)
	}
}

func TestResolveBaselineExplicitAndErrors(t *testing.T) {
	repo, _ := initRepo(t)
	gitRun(t, repo, "checkout", "-qb", "feature")
	writeFile(t, filepath.Join(repo, "c.go"), "package a\n")
	gitRun(t, repo, "add", "-A")
	gitRun(t, repo, "commit", "-qm", "feature commit")
	env := func(m map[string]string) func(string) string {
		return func(k string) string { return m[k] }
	}
	bl, err := ResolveBaseline(t.Context(), repo, "master", env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if bl.MergeBase == "" || bl.BaseRef != "master" {
		t.Fatalf("unexpected baseline: %+v", bl)
	}
	if _, err := ResolveBaseline(t.Context(), repo, "no-such-ref", env(nil)); err == nil || !strings.Contains(err.Error(), "base revision") {
		t.Fatalf("missing ref error: %v", err)
	}
	// A repo with no conventional baseline ref fails closed.
	nb := t.TempDir()
	gitRun(t, nb, "init", "-q", ".")
	gitRun(t, nb, "checkout", "-qb", "work")
	writeFile(t, filepath.Join(nb, "a.go"), "package a\n")
	gitRun(t, nb, "add", "-A")
	gitRun(t, nb, "commit", "-qm", "work")
	if _, err := ResolveBaseline(t.Context(), nb, "", env(nil)); err == nil || !strings.Contains(err.Error(), "base revision") {
		t.Fatalf("no baseline error: %v", err)
	}
	// Orphan history -> merge-base failure.
	gitRun(t, repo, "checkout", "-q", "--orphan", "stray")
	gitRun(t, repo, "commit", "-q", "--allow-empty", "-m", "orphan")
	gitRun(t, repo, "checkout", "-q", "feature")
	if _, err := ResolveBaseline(t.Context(), repo, "stray", env(nil)); err == nil || !strings.Contains(err.Error(), "merge-base") {
		t.Fatalf("orphan baseline error: %v", err)
	}
	// Env resolution order: CI_MERGE_REQUEST_DIFF_BASE_SHA.
	mb := bl.MergeBase
	bl2, err := ResolveBaseline(t.Context(), repo, "", env(map[string]string{"CI_MERGE_REQUEST_DIFF_BASE_SHA": mb}))
	if err != nil {
		t.Fatal(err)
	}
	if bl2.MergeBase != mb {
		t.Fatalf("env baseline merge-base = %s want %s", bl2.MergeBase, mb)
	}
	// origin/<target> branch.
	gitRun(t, repo, "update-ref", "refs/remotes/origin/master", "master")
	bl3, err := ResolveBaseline(t.Context(), repo, "", env(map[string]string{"CI_MERGE_REQUEST_TARGET_BRANCH_NAME": "master"}))
	if err != nil {
		t.Fatal(err)
	}
	if bl3.BaseRef != "origin/master" || bl3.MergeBase != mb {
		t.Fatalf("target branch baseline: %+v", bl3)
	}
}

func TestShallowCloneFailsClosedWithGITDEPTH(t *testing.T) {
	repo, _ := initRepo(t)
	gitRun(t, repo, "checkout", "-qb", "feature")
	writeFile(t, filepath.Join(repo, "c.go"), "package a\n")
	gitRun(t, repo, "add", "-A")
	gitRun(t, repo, "commit", "-qm", "feature work")
	gitRun(t, repo, "checkout", "-q", "master")
	shallow := filepath.Join(t.TempDir(), "shallow")
	cmd := exec.CommandContext(context.Background(), "git", "clone", "-q", "--depth", "1", "--branch", "feature", "file://"+repo, shallow)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("clone: %v\n%s", err, out)
	}
	_, err := ResolveBaseline(t.Context(), shallow, "origin/master", func(string) string { return "" })
	if err == nil {
		t.Fatal("shallow clone baseline should fail")
	}
	if !strings.Contains(err.Error(), "GIT_DEPTH") || !strings.Contains(err.Error(), "base revision") {
		t.Fatalf("shallow error should mention base revision and GIT_DEPTH: %v", err)
	}
	_, err = ResolveBaseline(t.Context(), shallow, "", func(string) string { return "" })
	if err == nil {
		t.Fatal("shallow clone with no refs should fail")
	}
}

func TestNormalizeToRepo(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "sub", "x.go"), "package x\n")
	cwd := filepath.Join(root, "sub")
	rootCanon := EvalSymlinks(root)
	cases := []struct {
		p, want string
	}{
		{filepath.Join(root, "sub", "x.go"), "sub/x.go"},
		{"x.go", "sub/x.go"},
		{"sub/x.go", "sub/x.go"},
		{"./x.go", "sub/x.go"},
		{"missing.go", "sub/missing.go"},
	}
	for _, tc := range cases {
		if got := NormalizeToRepo(root, cwd, tc.p); got != tc.want {
			t.Errorf("NormalizeToRepo(%q)=%q want %q", tc.p, got, tc.want)
		}
	}
	if EvalSymlinks(root) != rootCanon {
		t.Fatal("canonical root mismatch")
	}
}

func TestNonASCIIAndQuotedPathParsing(t *testing.T) {
	repo, base := initRepo(t)
	name := "caf\u00e9.go"
	writeFile(t, filepath.Join(repo, name), "package a\n\nfunc Cafe() int {\n\treturn 1\n}\n")
	gitRun(t, repo, "add", "-A")
	gitRun(t, repo, "commit", "-qm", "add non-ascii")
	base2 := gitRun(t, repo, "rev-parse", "HEAD")
	writeFile(t, filepath.Join(repo, name), "package a\n\nfunc Cafe() int {\n\treturn 2\n}\n")
	set, err := Compute(t.Context(), repo, base2)
	if err != nil {
		t.Fatal(err)
	}
	fc := set.Files[name]
	if fc == nil {
		t.Fatalf("non-ASCII file missing from diff set: %+v", set.Files)
	}
	if !set.Matches(name, 4, false) || set.Matches(name, 1, false) {
		t.Fatalf("non-ASCII hunk matching wrong: %+v", fc)
	}
	_ = base
	// Quoted path forms are still decoded correctly.
	quoted := `diff --git "a/caf\303\251.go" "b/caf\303\251.go"`
	oldP, newP, ok := ParseDiffGitPaths(quoted)
	if !ok || oldP != name || newP != name {
		t.Fatalf("ParseDiffGitPaths quoted = %q,%q,%v", oldP, newP, ok)
	}
	if got := DecodeGitPath(`"caf\303\251.go"`); got != name {
		t.Fatalf("DecodeGitPath = %q want %q", got, name)
	}
	if p, devNull := ParseFileHeader(`"b/caf\303\251.go"`); devNull || p != name {
		t.Fatalf("ParseFileHeader quoted = %q,%v", p, devNull)
	}
	if _, devNull := ParseFileHeader("/dev/null"); !devNull {
		t.Fatal("ParseFileHeader /dev/null should set devNull")
	}
}

func TestHunkBodyHeaderLookalikesDoNotTruncate(t *testing.T) {
	repo := t.TempDir()
	gitRun(t, repo, "init", "-q", ".")
	gitRun(t, repo, "checkout", "-qb", "work")
	writeFile(t, filepath.Join(repo, "hunk.go"), "package a\n\nfunc H() {\n-- /dev/null\nold()\n}\n")
	gitRun(t, repo, "add", "-A")
	gitRun(t, repo, "commit", "-qm", "base")
	base := gitRun(t, repo, "rev-parse", "HEAD")
	writeFile(t, filepath.Join(repo, "hunk.go"), "package a\n\nfunc H() {\n++ b/decoy.go\nnew()\n}\n")
	set, err := Compute(t.Context(), repo, base)
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := set.Files["decoy.go"]; exists {
		t.Fatalf("hunk body created bogus file: %+v", set.Files)
	}
	fc := set.Files["hunk.go"]
	if fc == nil || fc.IsNewFile {
		t.Fatalf("hunk.go state wrong: %+v", fc)
	}
	// Both replaced lines (4 and 5) are added lines.
	if !set.Matches("hunk.go", 4, false) || !set.Matches("hunk.go", 5, false) {
		t.Fatalf("hunk lines 4-5 should match: %+v", fc)
	}
	if set.Matches("hunk.go", 1, false) {
		t.Fatal("line 1 should not match")
	}
}

func TestFilenameWithSpacesAndTrailingTabHeader(t *testing.T) {
	repo := t.TempDir()
	gitRun(t, repo, "init", "-q", ".")
	writeFile(t, filepath.Join(repo, "a b.go"), "package a\n\nfunc A() int {\n\treturn 1\n}\n")
	gitRun(t, repo, "add", "-A")
	gitRun(t, repo, "commit", "-qm", "base")
	base := gitRun(t, repo, "rev-parse", "HEAD")
	writeFile(t, filepath.Join(repo, "a b.go"), "package a\n\nfunc A() int {\n\treturn 2\n}\n")
	set, err := Compute(t.Context(), repo, base)
	if err != nil {
		t.Fatal(err)
	}
	fc := set.Files["a b.go"]
	if fc == nil {
		t.Fatalf("spaced filename missing: %+v", set.Files)
	}
	if !set.Matches("a b.go", 4, false) || set.Matches("a b.go", 1, false) {
		t.Fatalf("spaced filename hunk matching wrong: %+v", fc)
	}
}

func TestColorAndPrefixConfigIgnored(t *testing.T) {
	repo, base := initRepo(t)
	gitRun(t, repo, "config", "color.ui", "always")
	gitRun(t, repo, "config", "diff.noprefix", "true")
	gitRun(t, repo, "config", "diff.mnemonicPrefix", "true")
	gitRun(t, repo, "config", "diff.relative", "true")
	gitRun(t, repo, "config", "core.quotePath", "true")
	writeFile(t, filepath.Join(repo, "a.go"), "package a\n\nfunc A() int {\n\treturn 2\n}\n")
	set, err := Compute(t.Context(), repo, base)
	if err != nil {
		t.Fatal(err)
	}
	fc := set.Files["a.go"]
	if fc == nil || !set.Matches("a.go", 4, false) || set.Matches("a.go", 1, false) {
		t.Fatalf("color/prefix config broke parsing: %+v", fc)
	}
}

func TestTrickyFilenames(t *testing.T) {
	names := []string{
		`q"uote.go`,
		"caf\u00e9.go",
		"tab\tx.go",
		"-dash.go",
		"line\nbreak.go",
		"dir b/x.go",
	}
	repo := t.TempDir()
	gitRun(t, repo, "init", "-q", ".")
	for _, name := range names {
		writeFile(t, filepath.Join(repo, filepath.FromSlash(name)), "line1\n")
	}
	gitRun(t, repo, "add", "-A")
	gitRun(t, repo, "commit", "-qm", "base")
	base := gitRun(t, repo, "rev-parse", "HEAD")
	for _, name := range names {
		writeFile(t, filepath.Join(repo, filepath.FromSlash(name)), "changed\n")
	}
	set, err := Compute(t.Context(), repo, base)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		fc := set.Files[name]
		if fc == nil {
			t.Errorf("tricky filename %q missing from set: %+v", name, set.Files)
			continue
		}
		if !set.Matches(name, 1, false) || set.Matches(name, 2, false) {
			t.Errorf("tricky filename %q matching wrong: %+v", name, fc)
		}
	}
}

func TestBinaryDiffAlongsideGoEdit(t *testing.T) {
	repo, _ := initRepo(t)
	writeFile(t, filepath.Join(repo, "img.bin"), string([]byte{0x00, 0x01, 0x02, 0x03}))
	gitRun(t, repo, "add", "-A")
	gitRun(t, repo, "commit", "-qm", "add binary")
	base := gitRun(t, repo, "rev-parse", "HEAD")
	writeFile(t, filepath.Join(repo, "a.go"), "package a\n\nfunc A() int {\n\treturn 2\n}\n")
	writeFile(t, filepath.Join(repo, "img.bin"), string([]byte{0x00, 0x01, 0x02, 0x04}))
	set, err := Compute(t.Context(), repo, base)
	if err != nil {
		t.Fatal(err)
	}
	bin := set.Files["img.bin"]
	if bin == nil || !bin.IsBinary {
		t.Fatalf("binary change not marked: %+v", bin)
	}
	if !set.Matches("a.go", 4, false) {
		t.Fatalf("Go edit dropped next to binary diff: %+v", set.Files["a.go"])
	}
}

func TestRenameWithEditSemantics(t *testing.T) {
	repo := t.TempDir()
	gitRun(t, repo, "init", "-q", ".")
	writeFile(t, filepath.Join(repo, "a.go"), "package a\n\nfunc A() int {\n\treturn 1\n}\n")
	gitRun(t, repo, "add", "-A")
	gitRun(t, repo, "commit", "-qm", "base")
	base := gitRun(t, repo, "rev-parse", "HEAD")
	gitRun(t, repo, "mv", "a.go", "renamed.go")
	writeFile(t, filepath.Join(repo, "renamed.go"), "package a\n\nfunc A() int {\n\treturn 2\n}\n")
	set, err := Compute(t.Context(), repo, base)
	if err != nil {
		t.Fatal(err)
	}
	fc := set.Files["renamed.go"]
	if fc == nil || !fc.IsRenamed || fc.DirChanged() {
		t.Fatalf("same-dir rename with edit metadata wrong: %+v", fc)
	}
	if !set.Matches("renamed.go", 4, false) || set.Matches("renamed.go", 1, false) {
		t.Fatalf("same-dir rename with edit should match only edited line: %+v", fc)
	}

	xrepo := t.TempDir()
	gitRun(t, xrepo, "init", "-q", ".")
	baseContent := "package plain\n\nfunc F() {\n\tline1()\n\tline2()\n\tline3()\n\tline4()\n\tline5()\n\tline6()\n}\n"
	writeFile(t, filepath.Join(xrepo, "plain", "x.go"), baseContent)
	gitRun(t, xrepo, "add", "-A")
	gitRun(t, xrepo, "commit", "-qm", "base")
	xbase := gitRun(t, xrepo, "rev-parse", "HEAD")
	if err := os.MkdirAll(filepath.Join(xrepo, "domain"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitRun(t, xrepo, "mv", "plain/x.go", "domain/x.go")
	writeFile(t, filepath.Join(xrepo, "domain", "x.go"), strings.Replace(baseContent, "line3()", "line3new()", 1))
	xset, err := Compute(t.Context(), xrepo, xbase)
	if err != nil {
		t.Fatal(err)
	}
	xfc := xset.Files["domain/x.go"]
	if xfc == nil || !xfc.IsRenamed || !xfc.DirChanged() {
		t.Fatalf("cross-dir rename with edit metadata wrong: %+v", xfc)
	}
	if !xset.Matches("domain/x.go", 1, false) || !xset.Matches("domain/x.go", 7, false) {
		t.Fatalf("cross-dir rename with edit should match full file: %+v", xfc)
	}
}

func TestDeletedFileTrackedAndNeverMatches(t *testing.T) {
	repo, base := initRepo(t)
	if err := os.Remove(filepath.Join(repo, "a.go")); err != nil {
		t.Fatal(err)
	}
	set, err := Compute(t.Context(), repo, base)
	if err != nil {
		t.Fatal(err)
	}
	fc := set.Files["a.go"]
	if fc == nil || !fc.IsDeleted {
		t.Fatalf("deleted file not tracked: %+v", set.Files)
	}
	if set.Matches("a.go", 1, false) || set.Matches("a.go", 1, true) {
		t.Fatalf("deleted file must never match: %+v", fc)
	}
	for _, p := range set.GoFiles() {
		if p == "a.go" {
			t.Fatal("deleted file must not be returned by GoFiles")
		}
	}
}

func TestCopyRecordTreatedAsNew(t *testing.T) {
	entries, err := parseNameStatus("M\x00a.go\x00C100\x00a.go\x00b.go\x00")
	if err != nil {
		t.Fatal(err)
	}
	set, _, err := setFromStatusEntries(entries)
	if err != nil {
		t.Fatal(err)
	}
	fc := set.Files["b.go"]
	if fc == nil || !fc.IsCopied || !fc.IsNewFile || fc.OldPath != "a.go" {
		t.Fatalf("copy record mapping wrong: %+v", fc)
	}
	if !set.Matches("b.go", 99, false) {
		t.Fatalf("copy must match every line: %+v", fc)
	}
	if set.Matches("a.go", 99, false) {
		t.Fatal("copy source modification must remain line-scoped")
	}
}

func TestStrictParserAndCrossCheckFailClosed(t *testing.T) {
	for _, bad := range []string{
		"U\x00a.go\x00",
		"M\x00",
		"M\x00a.go",
		"R\x00a.go\x00b.go\x00",
		"R10x\x00a.go\x00b.go\x00",
		"B\x00a.go\x00",
	} {
		if _, err := parseNameStatus(bad); err == nil {
			t.Errorf("parseNameStatus(%q) should fail", bad)
		}
	}
	badDiffs := map[string]string{
		"ansi":         "diff --git a/a.go b/a.go\n\x1b[1m--- a/a.go\x1b[0m\n+++ b/a.go\n",
		"unrecognized": "diff --git a/a.go b/a.go\nbogus header\n--- a/a.go\n+++ b/a.go\n",
		"bad prefix":   "diff --git a/a.go b/a.go\n--- c/a.go\n+++ b/a.go\n",
		"bad hunk":     "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ bad @@\n",
		"truncated":    "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1,2 +1,2 @@\n+x\n",
	}
	for name, data := range badDiffs {
		if _, err := parseUnifiedDiff(data); err == nil {
			t.Errorf("%s diff should fail closed", name)
		}
	}

	entries, err := parseNameStatus("M\x00a.go\x00")
	if err != nil {
		t.Fatal(err)
	}
	set, byPath, err := setFromStatusEntries(entries)
	if err != nil {
		t.Fatal(err)
	}
	unknown, err := parseUnifiedDiff("diff --git a/a.go b/bogus.go\n--- a/a.go\n+++ b/bogus.go\n@@ -1 +1 @@\n-x\n+y\n")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := applyBulkSections(set, entries, byPath, unknown); err == nil {
		t.Fatal("cross-check must reject section path missing from --name-status")
	}
	mismatch, err := parseUnifiedDiff("diff --git a/other.go b/other.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-x\n+y\n")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := applyBulkSections(set, entries, byPath, mismatch); err == nil {
		t.Fatal("cross-check must reject mismatched diff --git path")
	}
}

func TestNormalizeFindingPathConfigRelative(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "mod")
	writeFile(t, filepath.Join(root, "a b.go"), "package m\n")
	cfgDir := parent
	got := NormalizeFindingPath(root, root, cfgDir, "mod/a b.go")
	if got != "a b.go" {
		t.Fatalf("NormalizeFindingPath config-relative = %q want a b.go", got)
	}
	if got := NormalizeFindingPath(root, root, cfgDir, "a b.go"); got != "a b.go" {
		t.Fatalf("NormalizeFindingPath module-relative = %q", got)
	}
}

func TestGITBinaryPatchParser(t *testing.T) {
	data := "diff --git a/img.bin b/img.bin\n" +
		"index abc1234..def5678 100644\n" +
		"GIT binary patch\n" +
		"literal 4\n" +
		"LcmZQzWMTmT01p5N\n" +
		"\n" +
		"diff --git a/a.go b/a.go\n" +
		"--- a/a.go\n" +
		"+++ b/a.go\n" +
		"@@ -4 +4 @@\n" +
		"-\treturn 1\n" +
		"+\treturn 2\n"
	sections, err := parseUnifiedDiff(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(sections) != 2 {
		t.Fatalf("want 2 sections, got %d", len(sections))
	}
	if !sections[0].isBinary || len(sections[0].hunks) != 0 {
		t.Fatalf("binary patch section wrong: %+v", sections[0])
	}
	if len(sections[1].hunks) != 1 || sections[1].hunks[0] != (LineRange{Start: 4, End: 4}) {
		t.Fatalf("following Go section wrong: %+v", sections[1])
	}
}

func TestTypechangeFileAndSymlink(t *testing.T) {
	t.Run("non-go file to symlink alongside go edit", func(t *testing.T) {
		repo, _ := initRepo(t)
		writeFile(t, filepath.Join(repo, "note.txt"), "hello\n")
		gitRun(t, repo, "add", "-A")
		gitRun(t, repo, "commit", "-qm", "add note")
		base := gitRun(t, repo, "rev-parse", "HEAD")

		if err := os.Remove(filepath.Join(repo, "note.txt")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("target.txt", filepath.Join(repo, "note.txt")); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(repo, "a.go"), "package a\n\nfunc A() int {\n\treturn 42\n}\n")

		set, err := Compute(t.Context(), repo, base)
		if err != nil {
			t.Fatalf("typechange file->symlink failed: %v", err)
		}
		if set.Files["note.txt"] == nil {
			t.Fatalf("note.txt missing from set: %+v", set.Files)
		}
		if !set.Matches("a.go", 4, false) || set.Matches("a.go", 1, false) {
			t.Fatalf("a.go hunk matching wrong: %+v", set.Files["a.go"])
		}
	})

	t.Run("symlink to regular go file tracks added lines", func(t *testing.T) {
		repo, _ := initRepo(t)
		if err := os.Symlink("a.go", filepath.Join(repo, "sym.go")); err != nil {
			t.Fatal(err)
		}
		gitRun(t, repo, "add", "-A")
		gitRun(t, repo, "commit", "-qm", "add sym.go")
		base := gitRun(t, repo, "rev-parse", "HEAD")

		if err := os.Remove(filepath.Join(repo, "sym.go")); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(repo, "sym.go"), "package a\n\nfunc Sym() int {\n\treturn 7\n}\n")

		set, err := Compute(t.Context(), repo, base)
		if err != nil {
			t.Fatalf("typechange symlink->file failed: %v", err)
		}
		if !set.Matches("sym.go", 1, false) || !set.Matches("sym.go", 4, false) {
			t.Fatalf("sym.go new content lines should match: %+v", set.Files["sym.go"])
		}
		if set.Matches("sym.go", 99, false) {
			t.Fatalf("line past new content must not match in line mode: %+v", set.Files["sym.go"])
		}
	})

	t.Run("tricky path typechange uses fetchFileHunks cleanly", func(t *testing.T) {
		repo, _ := initRepo(t)
		tricky := "dir b/note.txt"
		writeFile(t, filepath.Join(repo, filepath.FromSlash(tricky)), "hello\n")
		gitRun(t, repo, "add", "-A")
		gitRun(t, repo, "commit", "-qm", "add tricky note")
		base := gitRun(t, repo, "rev-parse", "HEAD")

		if err := os.Remove(filepath.Join(repo, filepath.FromSlash(tricky))); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("target.txt", filepath.Join(repo, filepath.FromSlash(tricky))); err != nil {
			t.Fatal(err)
		}

		set, err := Compute(t.Context(), repo, base)
		if err != nil {
			t.Fatalf("tricky typechange failed: %v", err)
		}
		if set.Files[tricky] == nil {
			t.Fatalf("%q missing from set: %+v", tricky, set.Files)
		}
	})

	t.Run("malformed typechange sections fail closed", func(t *testing.T) {
		entries, err := parseNameStatus("T\x00note.txt\x00")
		if err != nil {
			t.Fatal(err)
		}
		dupDel := "diff --git a/note.txt b/note.txt\n" +
			"deleted file mode 100644\n--- a/note.txt\n+++ /dev/null\n@@ -1 +0,0 @@\n-a\n" +
			"diff --git a/note.txt b/note.txt\n" +
			"deleted file mode 100644\n--- a/note.txt\n+++ /dev/null\n@@ -1 +0,0 @@\n-a\n"
		set, byPath, err := setFromStatusEntries(entries)
		if err != nil {
			t.Fatal(err)
		}
		secs, err := parseUnifiedDiff(dupDel)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := applyBulkSections(set, entries, byPath, secs); err == nil {
			t.Fatal("duplicate delete half on typechange must fail closed")
		}

		dupNew := "diff --git a/note.txt b/note.txt\n" +
			"new file mode 120000\n--- /dev/null\n+++ b/note.txt\n@@ -0,0 +1 @@\n+x\n" +
			"diff --git a/note.txt b/note.txt\n" +
			"new file mode 120000\n--- /dev/null\n+++ b/note.txt\n@@ -0,0 +1 @@\n+y\n"
		set, byPath, err = setFromStatusEntries(entries)
		if err != nil {
			t.Fatal(err)
		}
		secs, err = parseUnifiedDiff(dupNew)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := applyBulkSections(set, entries, byPath, secs); err == nil {
			t.Fatal("duplicate new half on typechange must fail closed")
		}

		badMix := "diff --git a/note.txt b/note.txt\n" +
			"deleted file mode 100644\nnew file mode 120000\n--- a/note.txt\n+++ b/note.txt\n"
		set, byPath, err = setFromStatusEntries(entries)
		if err != nil {
			t.Fatal(err)
		}
		secs, err = parseUnifiedDiff(badMix)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := applyBulkSections(set, entries, byPath, secs); err == nil {
			t.Fatal("combined deleted+new mode header on typechange must fail closed")
		}

		delAdded := "diff --git a/note.txt b/note.txt\n" +
			"deleted file mode 100644\n--- a/note.txt\n+++ /dev/null\n@@ -0,0 +1 @@\n+x\n"
		set, byPath, err = setFromStatusEntries(entries)
		if err != nil {
			t.Fatal(err)
		}
		secs, err = parseUnifiedDiff(delAdded)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := applyBulkSections(set, entries, byPath, secs); err == nil {
			t.Fatal("typechange delete half with added lines must fail closed")
		}

		threeSecs := "diff --git a/note.txt b/note.txt\n" +
			"deleted file mode 100644\n--- a/note.txt\n+++ /dev/null\n@@ -1 +0,0 @@\n-a\n" +
			"diff --git a/note.txt b/note.txt\n" +
			"new file mode 120000\n--- /dev/null\n+++ b/note.txt\n@@ -0,0 +1 @@\n+x\n" +
			"diff --git a/note.txt b/note.txt\n" +
			"new file mode 120000\n--- /dev/null\n+++ b/note.txt\n@@ -0,0 +1 @@\n+y\n"
		set, byPath, err = setFromStatusEntries(entries)
		if err != nil {
			t.Fatal(err)
		}
		secs, err = parseUnifiedDiff(threeSecs)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := applyBulkSections(set, entries, byPath, secs); err == nil {
			t.Fatal("3-section typechange must fail closed")
		}
	})

	t.Run("quoted tricky corrupt headers fail closed", func(t *testing.T) {
		entries, err := parseNameStatus("M\x00tab\tx.go\x00")
		if err != nil {
			t.Fatal(err)
		}
		set, byPath, err := setFromStatusEntries(entries)
		if err != nil {
			t.Fatal(err)
		}
		data := "diff --git \"a/tab\\tx.go\" \"b/tab\\tx.go\"\n--- a/bogus.go\n+++ b/bogus.go\n@@ -1 +1 @@\n-a\n+b\n"
		secs, err := parseUnifiedDiff(data)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := applyBulkSections(set, entries, byPath, secs); err == nil {
			t.Fatal("mismatched ---/+++ under C-quoted tricky diff --git line must fail closed")
		}

		// Also verify mismatched header when plusPath matches the tricky entry.
		data2 := "diff --git \"a/tab\\tx.go\" \"b/tab\\tx.go\"\n--- a/bogus.go\n+++ \"b/tab\\tx.go\"\n@@ -1 +1 @@\n-a\n+b\n"
		set, byPath, err = setFromStatusEntries(entries)
		if err != nil {
			t.Fatal(err)
		}
		secs, err = parseUnifiedDiff(data2)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := applyBulkSections(set, entries, byPath, secs); err == nil {
			t.Fatal("mismatched --- under C-quoted tricky diff --git line must fail closed")
		}
	})
}

func TestTrickyPathBSlashCollision(t *testing.T) {
	t.Run("mode-only dir b/README.md alongside README.md and a.go", func(t *testing.T) {
		repo, _ := initRepo(t)
		writeFile(t, filepath.Join(repo, "dir b", "README.md"), "tricky\n")
		writeFile(t, filepath.Join(repo, "README.md"), "ordinary\n")
		gitRun(t, repo, "add", "-A")
		gitRun(t, repo, "commit", "-qm", "add readmes")
		base := gitRun(t, repo, "rev-parse", "HEAD")

		if err := os.Chmod(filepath.Join(repo, "dir b", "README.md"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(repo, "README.md"), "ordinary edited\n")
		writeFile(t, filepath.Join(repo, "a.go"), "package a\n\nfunc A() int {\n\treturn 99\n}\n")

		set, err := Compute(t.Context(), repo, base)
		if err != nil {
			t.Fatalf("tricky ' b/' collision failed: %v", err)
		}
		if set.Files["dir b/README.md"] == nil {
			t.Fatalf("dir b/README.md missing: %+v", set.Files)
		}
		if !set.Matches("README.md", 1, false) || set.Matches("README.md", 2, false) {
			t.Fatalf("README.md hunk matching wrong: %+v", set.Files["README.md"])
		}
		if !set.Matches("a.go", 4, false) || set.Matches("a.go", 1, false) {
			t.Fatalf("a.go hunk matching wrong: %+v", set.Files["a.go"])
		}
		if set.Matches("dir b/README.md", 1, false) {
			t.Fatalf("mode-only dir b/README.md must have no line matches: %+v", set.Files["dir b/README.md"])
		}
	})

	t.Run("corrupt duplicate ordinary section still fails closed alongside tricky path", func(t *testing.T) {
		entries, err := parseNameStatus("M\x00dir b/README.md\x00M\x00README.md\x00")
		if err != nil {
			t.Fatal(err)
		}
		set, byPath, err := setFromStatusEntries(entries)
		if err != nil {
			t.Fatal(err)
		}
		data := "diff --git a/README.md b/README.md\n--- a/README.md\n+++ b/README.md\n@@ -1 +1 @@\n-a\n+b\n" +
			"diff --git a/README.md b/README.md\n--- a/README.md\n+++ b/README.md\n@@ -1 +1 @@\n-a\n+c\n"
		secs, err := parseUnifiedDiff(data)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := applyBulkSections(set, entries, byPath, secs); err == nil {
			t.Fatal("duplicate ordinary README.md section must still fail closed")
		}
	})

	t.Run("corrupt headers under tricky diff line still fail closed", func(t *testing.T) {
		entries, err := parseNameStatus("M\x00dir b/README.md\x00M\x00README.md\x00")
		if err != nil {
			t.Fatal(err)
		}
		set, byPath, err := setFromStatusEntries(entries)
		if err != nil {
			t.Fatal(err)
		}
		data := "diff --git a/dir b/README.md b/dir b/README.md\n--- a/README.md\n+++ b/README.md\n@@ -1 +1 @@\n-a\n+b\n"
		secs, err := parseUnifiedDiff(data)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := applyBulkSections(set, entries, byPath, secs); err == nil {
			t.Fatal("mismatched ---/+++ under tricky diff --git line must fail closed")
		}
	})
}

func TestParseUnifiedDiffRejectsMalformedBinaryHeader(t *testing.T) {
	data := "diff --git a/bin.dat b/bin.dat\nBinary files a/bin.dat truncated\n"
	if secs, err := parseUnifiedDiff(data); err == nil {
		t.Fatalf("malformed Binary files header must fail closed, got %+v", secs)
	}
}
