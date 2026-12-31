package upgrade

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	kitassets "github.com/trems/go-engineering-kit"
	"github.com/trems/go-engineering-kit/kit/internal/adopt"
)

func embedded(t *testing.T, profile, name string) string {
	t.Helper()
	var data []byte
	var err error
	switch name {
	case ".golangci.yml":
		data, err = kitassets.ProfileConfig(profile)
	case "archcheck.yaml":
		data, err = kitassets.StrictArchcheckConfig()
	default:
		data, err = kitassets.Template(name)
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func runJSON(t *testing.T, opts Options) (report, int, error) {
	t.Helper()
	if opts.Format == "" {
		opts.Format = "json"
	}
	out, code, err := Run(context.Background(), opts)
	if err != nil {
		return report{}, code, err
	}
	var rep report
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out)
	}
	return rep, code, nil
}

func actionFor(t *testing.T, rep report, dest string) actionReport {
	t.Helper()
	for _, a := range rep.Actions {
		if a.Dest == dest {
			return a
		}
	}
	t.Fatalf("no action for %s in %+v", dest, rep.Actions)
	return actionReport{}
}

func listFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = string(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestUnifiedDiffIdentical(t *testing.T) {
	got, err := unifiedDiff(context.Background(), "a/x", "b/x", []byte("same\n"), []byte("same\n"))
	if err != nil || got != "" {
		t.Fatalf("got %q err %v, want empty diff", got, err)
	}
}

func TestUnifiedDiffAddedFile(t *testing.T) {
	got, err := unifiedDiff(context.Background(), "/dev/null", "b/new.txt", nil, []byte("one\ntwo\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"--- /dev/null\n+++ b/new.txt\n", "@@ -0,0 +1,2 @@\n", "+one\n+two\n"} {
		if !strings.Contains(got, want) {
			t.Fatalf("diff missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "-one") {
		t.Fatalf("added file must have no removed lines:\n%s", got)
	}
}

func TestUnifiedDiffRemovedLinesAndContext(t *testing.T) {
	var oldLines, newLines []string
	for i := 1; i <= 20; i++ {
		oldLines = append(oldLines, "line "+string(rune('a'+i-1)))
		if i == 10 {
			continue // removed line 10
		}
		if i == 12 {
			newLines = append(newLines, "changed j")
			continue
		}
		newLines = append(newLines, "line "+string(rune('a'+i-1)))
	}
	oldText := strings.Join(oldLines, "\n") + "\n"
	newText := strings.Join(newLines, "\n") + "\n"
	got, err := unifiedDiff(context.Background(), "a/f", "b/f", []byte(oldText), []byte(newText))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"--- a/f\n+++ b/f\n", "@@ -7,9 +7,8 @@", "-line j\n", "-line l\n", "+changed j\n", " line g\n", " line o\n"} {
		if !strings.Contains(got, want) {
			t.Fatalf("diff missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "\n line f\n") || strings.Contains(got, "\n line p\n") {
		t.Fatalf("more than 3 lines of context emitted:\n%s", got)
	}
}

func TestUnifiedDiffNoTrailingNewline(t *testing.T) {
	got, err := unifiedDiff(context.Background(), "a/f", "b/f", []byte("a\nb"), []byte("a\nc"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"-b\n\\ No newline at end of file\n", "+c\n\\ No newline at end of file\n"} {
		if !strings.Contains(got, want) {
			t.Fatalf("diff missing %q:\n%s", want, got)
		}
	}
}

func TestUnifiedDiffCRLFPreservesCR(t *testing.T) {
	got, err := unifiedDiff(context.Background(), "a/f", "b/f", []byte("a\r\nb\r\n"), []byte("c\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"-a\r\n", "-b\r\n", "+c\n"} {
		if !strings.Contains(got, want) {
			t.Fatalf("CRLF diff missing %q:\n%q", want, got)
		}
	}
}

func TestUnifiedDiffHostileAttributesPreservesCR(t *testing.T) {
	dir := t.TempDir()
	attrs := filepath.Join(dir, "attributes")
	if err := os.WriteFile(attrs, []byte("* text=auto\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(dir, "gitconfig")
	if err := os.WriteFile(cfg, []byte("[core]\n\tattributesFile = "+attrs+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	got, err := unifiedDiff(context.Background(), "a/f", "b/f", []byte("a\r\nb\r\n"), []byte("c\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"-a\r\n", "-b\r\n", "+c\n"} {
		if !strings.Contains(got, want) {
			t.Fatalf("hostile-attributes CRLF diff missing %q:\n%q", want, got)
		}
	}
}

func TestUnifiedDiffBinary(t *testing.T) {
	want := "--- a/f\n+++ b/f\nBinary files a/f and b/f differ\n"
	got, err := unifiedDiff(context.Background(), "a/f", "b/f", []byte("local\x00binary\n"), []byte("new\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("git binary diff = %q, want %q", got, want)
	}
	if fallback := fullReplaceDiff("a/f", "b/f", []byte("local\x00binary\n"), []byte("new\n")); fallback != want {
		t.Fatalf("fallback binary diff = %q, want %q", fallback, want)
	}
}

func TestTruncateDiffBoundsOutputAndUTF8(t *testing.T) {
	if got := truncateDiff("small\n"); got != "small\n" {
		t.Fatalf("small diff changed: %q", got)
	}
	// No newline in the first maxDiffBytes: the cut must land on a rune
	// boundary (prefix "x" shifts the two-byte runes onto odd offsets).
	huge := "x" + strings.Repeat("\u00e9", maxDiffBytes)
	got := truncateDiff(huge)
	if !utf8.ValidString(got) {
		t.Fatal("truncated diff is not valid UTF-8")
	}
	if !strings.HasSuffix(got, "\n... diff truncated ...\n") {
		t.Fatalf("missing truncation notice: %q", got[len(got)-60:])
	}
	if len(got) > maxDiffBytes+len("\n... diff truncated ...\n") {
		t.Fatalf("truncated diff too large: %d bytes", len(got))
	}
}

func TestUnifiedDiffNoGitFallbackTruncated(t *testing.T) {
	emptyBin := t.TempDir()
	t.Setenv("PATH", emptyBin)
	big := []byte(strings.Repeat("line with enough text to exceed the limit\n", 4000))
	got, err := unifiedDiff(context.Background(), "a/f", "b/f", big, []byte("new\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(got, "... diff truncated ...\n") {
		t.Fatalf("fallback diff missing truncation notice (len=%d)", len(got))
	}
	if len(got) > maxDiffBytes+len("... diff truncated ...\n") {
		t.Fatalf("fallback diff not bounded: %d bytes", len(got))
	}
	if !strings.HasPrefix(got, "--- a/f\n+++ b/f\n@@ ") {
		t.Fatalf("fallback diff headers wrong:\n%s", got[:80])
	}
}

func TestDryRunBinaryLocalEditShowsBinaryNotice(t *testing.T) {
	target := t.TempDir()
	if err := os.WriteFile(filepath.Join(target, ".golangci.yml"), []byte("local\x00binary\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, code, err := runJSON(t, Options{Target: target, Profile: "standard", DryRun: true, DryRunSet: true})
	if err != nil || code != 0 {
		t.Fatalf("code=%d err=%v", code, err)
	}
	a := actionFor(t, rep, ".golangci.yml")
	wantDiff := "--- a/.golangci.yml\n+++ b/.golangci.yml\nBinary files a/.golangci.yml and b/.golangci.yml differ\n"
	if a.Diff != wantDiff {
		t.Fatalf("binary local edit diff = %q, want %q", a.Diff, wantDiff)
	}
}

func TestDryRunFreshRepoWritesNothing(t *testing.T) {
	target := t.TempDir()
	before := listFiles(t, target)
	rep, code, err := runJSON(t, Options{Target: target, Profile: "standard", DryRun: true, DryRunSet: true})
	if err != nil || code != 0 {
		t.Fatalf("code=%d err=%v", code, err)
	}
	if rep.Mode != "dry-run" || rep.Counts.Create != 3 || rep.Counts.Conflicts != 0 {
		t.Fatalf("report: %+v counts: %+v", rep, rep.Counts)
	}
	if !reflectEqual(before, listFiles(t, target)) {
		t.Fatal("dry-run wrote files")
	}
	a := actionFor(t, rep, ".golangci.yml")
	if a.Action != adopt.ActionCreate || a.Conflict {
		t.Fatalf("action: %+v", a)
	}
	if !strings.Contains(a.Diff, "--- /dev/null\n+++ b/.golangci.yml\n") {
		t.Fatalf("create diff headers wrong:\n%s", a.Diff)
	}
	if !strings.HasPrefix(strings.Split(strings.Split(a.Diff, "@@ ")[1], "\n")[0], "-0,0 +1,") {
		t.Fatalf("create hunk wrong:\n%s", a.Diff)
	}
}

func reflectEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func TestDryRunAlreadyInitialized(t *testing.T) {
	target := t.TempDir()
	if _, _, err := Run(context.Background(), Options{Target: target, Profile: "standard", Apply: true}); err != nil {
		t.Fatal(err)
	}
	rep, code, err := runJSON(t, Options{Target: target, Profile: "standard", DryRun: true, DryRunSet: true})
	if err != nil || code != 0 {
		t.Fatalf("code=%d err=%v", code, err)
	}
	if rep.Counts.Identical != 3 || rep.Counts.Create != 0 || rep.Counts.Conflicts != 0 {
		t.Fatalf("counts: %+v", rep.Counts)
	}
	for _, a := range rep.Actions {
		if a.Action != adopt.ActionIdentical || a.Diff != "" || a.Conflict {
			t.Fatalf("expected identical with empty diff: %+v", a)
		}
	}
}

func TestDryRunLocalEditsShowUnifiedDiff(t *testing.T) {
	target := t.TempDir()
	if _, _, err := Run(context.Background(), Options{Target: target, Profile: "standard", Apply: true}); err != nil {
		t.Fatal(err)
	}
	localCfg := "local-only: true\n"
	localAgents := "# My local agents\n"
	if err := os.WriteFile(filepath.Join(target, ".golangci.yml"), []byte(localCfg), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "AGENTS.md"), []byte(localAgents), 0o644); err != nil {
		t.Fatal(err)
	}
	before := listFiles(t, target)
	rep, code, err := runJSON(t, Options{Target: target, Profile: "standard", DryRun: true, DryRunSet: true})
	if err != nil || code != 0 {
		t.Fatalf("code=%d err=%v", code, err)
	}
	if !reflectEqual(before, listFiles(t, target)) {
		t.Fatal("dry-run wrote files")
	}
	cfg := actionFor(t, rep, ".golangci.yml")
	if cfg.Action != adopt.ActionKitNew || !cfg.Conflict {
		t.Fatalf("action: %+v", cfg)
	}
	if !strings.Contains(cfg.Diff, "--- a/.golangci.yml\n+++ b/.golangci.yml\n") {
		t.Fatalf("headers wrong:\n%s", cfg.Diff)
	}
	if !strings.Contains(cfg.Diff, "-local-only: true\n") {
		t.Fatalf("missing local removal line:\n%s", cfg.Diff)
	}
	embeddedFirst := strings.Split(embedded(t, "standard", ".golangci.yml"), "\n")[0]
	if !strings.Contains(cfg.Diff, "+"+embeddedFirst+"\n") {
		t.Fatalf("missing embedded addition line %q:\n%s", embeddedFirst, cfg.Diff)
	}
	agents := actionFor(t, rep, "AGENTS.md")
	if !strings.Contains(agents.Diff, "-# My local agents\n") || !strings.Contains(agents.Diff, "+#") {
		t.Fatalf("AGENTS.md diff wrong:\n%s", agents.Diff)
	}
}

func TestDryRunAlternateConfigShadowing(t *testing.T) {
	target := t.TempDir()
	if err := os.WriteFile(filepath.Join(target, ".golangci.yaml"), []byte("alt: true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	before := listFiles(t, target)
	rep, code, err := runJSON(t, Options{Target: target, Profile: "standard", DryRun: true, DryRunSet: true})
	if err != nil || code != 0 {
		t.Fatalf("code=%d err=%v", code, err)
	}
	if !reflectEqual(before, listFiles(t, target)) {
		t.Fatal("dry-run wrote files")
	}
	a := actionFor(t, rep, ".golangci.yml")
	if a.Action != adopt.ActionAltKitNew || a.Alt != ".golangci.yaml" || !a.Conflict {
		t.Fatalf("action: %+v", a)
	}
	for _, want := range []string{"--- a/.golangci.yaml\n+++ b/.golangci.yml\n", "-alt: true\n", "+"} {
		if !strings.Contains(a.Diff, want) {
			t.Fatalf("alt diff missing %q:\n%s", want, a.Diff)
		}
	}
	if !strings.Contains(a.Note, ".golangci.yml will NOT be created") {
		t.Fatalf("shadowing note missing: %q", a.Note)
	}
}

func TestApplyPreservesLocalEditsAndRollback(t *testing.T) {
	target := t.TempDir()
	locals := map[string]string{
		".golangci.yml": "local: cfg\n",
		"Makefile.kit":  "local: make\n",
		"AGENTS.md":     "local: agents\n",
	}
	for name, content := range locals {
		if err := os.WriteFile(filepath.Join(target, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	before := listFiles(t, target)
	_, code, err := Run(context.Background(), Options{Target: target, Profile: "standard", Apply: true})
	if err != nil || code != 0 {
		t.Fatalf("code=%d err=%v", code, err)
	}
	after := listFiles(t, target)
	for name, content := range locals {
		if after[name] != content {
			t.Fatalf("%s was modified", name)
		}
		if after[name+".kit-new"] != embedded(t, "standard", name) {
			t.Fatalf("%s.kit-new does not match embedded asset", name)
		}
	}
	for name := range after {
		if strings.HasSuffix(name, ".kit-new") {
			if err := os.Remove(filepath.Join(target, name)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if !reflectEqual(before, listFiles(t, target)) {
		t.Fatal("rollback by deleting .kit-new did not restore pre-upgrade tree")
	}
}

func TestApplyEditedKitNewPreservedFails(t *testing.T) {
	target := t.TempDir()
	if err := os.WriteFile(filepath.Join(target, ".golangci.yml"), []byte("local: true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	merge := "my merge in progress\n"
	if err := os.WriteFile(filepath.Join(target, ".golangci.yml.kit-new"), []byte(merge), 0o644); err != nil {
		t.Fatal(err)
	}
	dry, code, err := runJSON(t, Options{Target: target, Profile: "standard", DryRun: true, DryRunSet: true})
	if err != nil || code != 0 {
		t.Fatalf("dry-run code=%d err=%v", code, err)
	}
	a := actionFor(t, dry, ".golangci.yml")
	if a.Action != adopt.ActionKitNewPreserve || !a.StagingPreserved || !a.Conflict {
		t.Fatalf("dry-run action: %+v", a)
	}
	if dry.Counts.Preserved != 1 || dry.Counts.Conflicts != 1 {
		t.Fatalf("dry-run counts: %+v", dry.Counts)
	}
	if data, _ := os.ReadFile(filepath.Join(target, ".golangci.yml.kit-new")); string(data) != merge {
		t.Fatal("dry-run overwrote edited .kit-new")
	}
	_, code, err = Run(context.Background(), Options{Target: target, Profile: "standard", Apply: true})
	if err != nil || code != 1 {
		t.Fatalf("apply code=%d err=%v, want 1", code, err)
	}
	if data, _ := os.ReadFile(filepath.Join(target, ".golangci.yml.kit-new")); string(data) != merge {
		t.Fatal("apply overwrote edited .kit-new")
	}
	if data, _ := os.ReadFile(filepath.Join(target, ".golangci.yml")); string(data) != "local: true\n" {
		t.Fatal("apply overwrote local file")
	}
}

func TestSymlinkedTargetFailsClosed(t *testing.T) {
	root := t.TempDir()
	escape := filepath.Join(root, "escape")
	if err := os.MkdirAll(escape, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(escape, link); err != nil {
		t.Fatal(err)
	}
	_, code, err := Run(context.Background(), Options{Target: link, Profile: "strict", Apply: true})
	if err == nil || code != 2 {
		t.Fatalf("code=%d err=%v", code, err)
	}
	if files := listFiles(t, escape); len(files) != 0 {
		t.Fatalf("files written through link: %v", files)
	}
}

func TestDryRunAndApplyConflict(t *testing.T) {
	target := t.TempDir()
	_, code, err := Run(context.Background(), Options{
		Target: target, Profile: "standard", DryRun: true, DryRunSet: true, Apply: true,
	})
	if err == nil || code != 2 {
		t.Fatalf("code=%d err=%v, want exit 2", code, err)
	}
	if files := listFiles(t, target); len(files) != 0 {
		t.Fatalf("files written despite flag conflict: %v", files)
	}
}

func TestDefaultModeIsDryRun(t *testing.T) {
	target := t.TempDir()
	rep, code, err := runJSON(t, Options{Target: target, Profile: "strict"})
	if err != nil || code != 0 {
		t.Fatalf("code=%d err=%v", code, err)
	}
	if rep.Mode != "dry-run" || rep.Counts.Create != 4 {
		t.Fatalf("report: %+v", rep)
	}
	if len(listFiles(t, target)) != 0 {
		t.Fatal("default mode wrote files")
	}
}

func TestJSONContractAndApplyText(t *testing.T) {
	target := t.TempDir()
	out, code, err := Run(context.Background(), Options{Target: target, Profile: "standard", DryRun: true, DryRunSet: true, Format: "json"})
	if err != nil || code != 0 {
		t.Fatalf("code=%d err=%v", code, err)
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(out), &raw); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out)
	}
	for _, key := range []string{"target", "profile", "mode", "actions", "warnings", "counts", "rollback_hint"} {
		if _, ok := raw[key]; !ok {
			t.Fatalf("JSON missing %q:\n%s", key, out)
		}
	}
	actions, ok := raw["actions"].([]any)
	if !ok || len(actions) != 3 {
		t.Fatalf("actions not an array of 3:\n%s", out)
	}
	first, ok := actions[0].(map[string]any)
	if !ok {
		t.Fatalf("action not object: %+v", actions[0])
	}
	for _, key := range []string{"dest", "action", "diff", "staging_preserved", "conflict"} {
		if _, ok := first[key]; !ok {
			t.Fatalf("action missing %q:\n%s", key, out)
		}
	}
	counts, ok := raw["counts"].(map[string]any)
	if !ok {
		t.Fatalf("counts not object:\n%s", out)
	}
	for _, key := range []string{"create", "identical", "conflicts", "preserved", "skipped"} {
		if _, ok := counts[key]; !ok {
			t.Fatalf("counts missing %q:\n%s", key, out)
		}
	}

	textTarget := t.TempDir()
	if err := os.WriteFile(filepath.Join(textTarget, ".golangci.yml"), []byte("local: true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	textOut, code, err := Run(context.Background(), Options{Target: textTarget, Profile: "standard", Apply: true})
	if err != nil || code != 0 {
		t.Fatalf("apply code=%d err=%v\n%s", code, err, textOut)
	}
	for _, want := range []string{"mode: APPLY", "rollback: remove newly written file(s):", "existing local and preserved files were not modified", "kit-new"} {
		if !strings.Contains(textOut, want) {
			t.Fatalf("text output missing %q:\n%s", want, textOut)
		}
	}
}

func TestWorksFromUnrelatedCwd(t *testing.T) {
	cwd := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cwd, "profiles", "standard"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cwd, "profiles", "standard", ".golangci.yml"), []byte("decoy\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(cwd)
	target := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	rep, code, err := runJSON(t, Options{Target: target, Profile: "standard", DryRun: true, DryRunSet: true})
	if err != nil || code != 0 {
		t.Fatalf("code=%d err=%v", code, err)
	}
	a := actionFor(t, rep, ".golangci.yml")
	if !strings.Contains(a.Diff, "+"+strings.Split(embedded(t, "standard", ".golangci.yml"), "\n")[0]) || strings.Contains(a.Diff, "+decoy") {
		t.Fatalf("diff came from CWD instead of embedded assets:\n%s", a.Diff)
	}
}

// TestDiffFailureWritesNothing pins evaluation order: every diff is computed
// before ApplyPlan, so a diff failure exits 2 without writing any file.
func TestDiffFailureWritesNothing(t *testing.T) {
	binDir := t.TempDir()
	script := "#!/bin/sh\nexit 2\n"
	if err := os.WriteFile(filepath.Join(binDir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)

	target := t.TempDir()
	_, code, err := Run(context.Background(), Options{Target: target, Profile: "standard", Apply: true})
	if err == nil || code != 2 {
		t.Fatalf("code=%d err=%v, want exit 2 diff failure", code, err)
	}
	if files := listFiles(t, target); len(files) != 0 {
		t.Fatalf("files written despite diff failure: %v", files)
	}
}

// TestRollbackHintStandardToStrictAndExactRestore pins the exact written-path
// rollback hint and that removing only those paths restores the pre-upgrade tree.
func TestRollbackHintStandardToStrictAndExactRestore(t *testing.T) {
	target := t.TempDir()
	if _, code, err := Run(context.Background(), Options{Target: target, Profile: "standard", Apply: true}); err != nil || code != 0 {
		t.Fatalf("init standard code=%d err=%v", code, err)
	}
	// Pre-upgrade state: preserved edited .kit-new for .golangci.yml, local
	// edit needing a fresh stage for Makefile.kit, identical AGENTS.md, and
	// archcheck.yaml absent (will be created by strict).
	preserved := "my preserved merge\n"
	files := map[string]string{
		".golangci.yml":         "local: cfg\n",
		".golangci.yml.kit-new": preserved,
		"Makefile.kit":          "local: make\n",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(target, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	before := listFiles(t, target)
	rep, code, err := runJSON(t, Options{Target: target, Profile: "strict", Apply: true})
	if err != nil || code != 1 {
		t.Fatalf("apply strict code=%d err=%v, want 1 (preserved)", code, err)
	}
	wantHint := "remove newly written file(s): archcheck.yaml, Makefile.kit.kit-new (existing local and preserved files were not modified)"
	if rep.RollbackHint != wantHint {
		t.Fatalf("rollback_hint = %q, want %q", rep.RollbackHint, wantHint)
	}
	if strings.Contains(rep.RollbackHint, ".golangci.yml.kit-new") || strings.Contains(rep.RollbackHint, "*.kit-new") {
		t.Fatalf("hint must not mention preserved/globbed kit-new files: %q", rep.RollbackHint)
	}
	if data, _ := os.ReadFile(filepath.Join(target, ".golangci.yml.kit-new")); string(data) != preserved {
		t.Fatal("preserved .golangci.yml.kit-new was modified")
	}
	paths := strings.Split(strings.TrimSuffix(strings.TrimPrefix(wantHint, "remove newly written file(s): "), " (existing local and preserved files were not modified)"), ", ")
	for _, rel := range paths {
		if err := os.Remove(filepath.Join(target, filepath.FromSlash(rel))); err != nil {
			t.Fatalf("remove hinted path %s: %v", rel, err)
		}
	}
	if !reflectEqual(before, listFiles(t, target)) {
		t.Fatalf("removing only hinted paths did not restore pre-upgrade tree\nbefore=%v\nafter=%v", before, listFiles(t, target))
	}
}

func TestRollbackHintNoFilesWritten(t *testing.T) {
	target := t.TempDir()
	if _, code, err := Run(context.Background(), Options{Target: target, Profile: "standard", Apply: true}); err != nil || code != 0 {
		t.Fatalf("init code=%d err=%v", code, err)
	}
	rep, code, err := runJSON(t, Options{Target: target, Profile: "standard", Apply: true})
	if err != nil || code != 0 {
		t.Fatalf("code=%d err=%v", code, err)
	}
	if rep.RollbackHint != "no files written" {
		t.Fatalf("rollback_hint = %q, want %q", rep.RollbackHint, "no files written")
	}
	out, code, err := Run(context.Background(), Options{Target: target, Profile: "standard", Apply: true})
	if err != nil || code != 0 {
		t.Fatalf("text apply code=%d err=%v", code, err)
	}
	if !strings.Contains(out, "rollback: no files written") {
		t.Fatalf("text missing no-files rollback:\n%s", out)
	}
}

func TestUpgradeIgnoresAdoptedSkillsAndDotAgentsSymlink(t *testing.T) {
	// Locally edited skill under .agents/skills/ must stay untouched by gek upgrade.
	target := t.TempDir()
	skillPath := filepath.Join(target, filepath.FromSlash(".agents/skills/gek-modularity/SKILL.md"))
	if err := os.MkdirAll(filepath.Dir(skillPath), 0o755); err != nil {
		t.Fatal(err)
	}
	localSkill := "# local modularity skill\n"
	if err := os.WriteFile(skillPath, []byte(localSkill), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, code, err := runJSON(t, Options{Target: target, Profile: "strict", Apply: true})
	if err != nil || code != 0 {
		t.Fatalf("upgrade apply code=%d err=%v", code, err)
	}
	if len(rep.Actions) != 4 {
		t.Fatalf("upgrade actions=%d, want 4 (skills excluded)", len(rep.Actions))
	}
	if data, _ := os.ReadFile(skillPath); string(data) != localSkill {
		t.Fatal("upgrade modified local skill file")
	}
	if _, err := os.Lstat(skillPath + ".kit-new"); !os.IsNotExist(err) {
		t.Fatalf("upgrade must not stage skill .kit-new, err=%v", err)
	}

	// Symlinked .agents/ is ignored because upgrade never writes skills.
	target2 := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(target2, ".agents")); err != nil {
		t.Fatal(err)
	}
	_, code, err = runJSON(t, Options{Target: target2, Profile: "strict", Apply: true})
	if err != nil || code != 0 {
		t.Fatalf("upgrade with symlinked .agents code=%d err=%v", code, err)
	}
	if files := listFiles(t, outside); len(files) != 0 {
		t.Fatalf("upgrade wrote through symlinked .agents: %v", files)
	}
}
