package adopt

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	kitassets "github.com/trems/go-engineering-kit"
)

func run(t *testing.T, target, profile string, apply bool) (string, int, report) {
	t.Helper()
	out, code, err := Run(context.Background(), Options{Target: target, Profile: profile, Apply: apply, Format: "json"})
	if err != nil {
		t.Fatalf("Run(profile=%s apply=%v): %v\n%s", profile, apply, err, out)
	}
	var rep report
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out)
	}
	return out, code, rep
}

func actionOf(t *testing.T, rep report, file string) string {
	t.Helper()
	for _, a := range rep.Actions {
		if a.File == file {
			return a.Action
		}
	}
	t.Fatalf("no action for %s in %+v", file, rep.Actions)
	return ""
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

// TestDryRunWritesNothing pins the default: without Apply nothing is written.
func TestDryRunWritesNothing(t *testing.T) {
	target := t.TempDir()
	before := listFiles(t, target)
	_, code, rep := run(t, target, "standard", false)
	if code != 0 {
		t.Fatalf("code=%d", code)
	}
	if listFiles(t, target) == nil || len(listFiles(t, target)) != len(before) {
		t.Fatal("dry run changed the target")
	}
	if rep.Counts.Written != 0 || rep.Counts.Created != 3 {
		t.Fatalf("counts: %+v", rep.Counts)
	}
	if actionOf(t, rep, ".golangci.yml") != ActionCreate {
		t.Fatalf("want create, got %s", actionOf(t, rep, ".golangci.yml"))
	}
}

// TestApplyCreatesEmbeddedContents pins the exact file set and bytes:
// minimal/standard adopt 3 files, strict 4, and no shell scripts ship.
func TestApplyCreatesEmbeddedContents(t *testing.T) {
	for _, tc := range []struct {
		profile string
		want    []string
	}{
		{"minimal", []string{".golangci.yml", "Makefile.kit", "AGENTS.md"}},
		{"standard", []string{".golangci.yml", "Makefile.kit", "AGENTS.md"}},
		{"strict", []string{".golangci.yml", "archcheck.yaml", "Makefile.kit", "AGENTS.md"}},
	} {
		t.Run(tc.profile, func(t *testing.T) {
			target := t.TempDir()
			_, code, rep := run(t, target, tc.profile, true)
			if code != 0 {
				t.Fatalf("code=%d", code)
			}
			got := listFiles(t, target)
			if len(got) != len(tc.want) {
				t.Fatalf("got files %v, want %v", fileNames(got), tc.want)
			}
			for _, name := range tc.want {
				if got[name] != embedded(t, tc.profile, name) {
					t.Fatalf("%s does not match the embedded asset", name)
				}
			}
			for name := range got {
				if strings.HasSuffix(name, ".sh") {
					t.Fatalf("shell scripts are retired, got %s", name)
				}
			}
			if rep.Counts.Written != len(tc.want) {
				t.Fatalf("written=%d, want %d", rep.Counts.Written, len(tc.want))
			}
		})
	}
}

func fileNames(files map[string]string) []string {
	out := make([]string, 0, len(files))
	for name := range files {
		out = append(out, name)
	}
	return out
}

// TestSecondRunIdempotent: re-running on an adopted repo reports identical
// and writes nothing.
func TestSecondRunIdempotent(t *testing.T) {
	target := t.TempDir()
	if _, code, _ := run(t, target, "standard", true); code != 0 {
		t.Fatal("first apply failed")
	}
	before := listFiles(t, target)
	_, code, rep := run(t, target, "standard", true)
	if code != 0 {
		t.Fatalf("second run code=%d", code)
	}
	for _, name := range []string{".golangci.yml", "Makefile.kit", "AGENTS.md"} {
		if got := actionOf(t, rep, name); got != ActionIdentical {
			t.Fatalf("%s: want identical, got %s", name, got)
		}
	}
	if rep.Counts.Written != 0 || rep.Counts.Created != 0 {
		t.Fatalf("counts: %+v", rep.Counts)
	}
	after := listFiles(t, target)
	if len(after) != len(before) {
		t.Fatal("second run wrote files")
	}
}

// TestModifiedFileStagedAsKitNew: an existing modified file is never
// overwritten; the kit copy lands in <file>.kit-new.
func TestModifiedFileStagedAsKitNew(t *testing.T) {
	target := t.TempDir()
	original := "local: true\n"
	if err := os.WriteFile(filepath.Join(target, ".golangci.yml"), []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	_, code, rep := run(t, target, "standard", true)
	if code != 0 {
		t.Fatalf("code=%d", code)
	}
	if actionOf(t, rep, ".golangci.yml") != ActionKitNew {
		t.Fatalf("want kit-new, got %s", actionOf(t, rep, ".golangci.yml"))
	}
	if data, _ := os.ReadFile(filepath.Join(target, ".golangci.yml")); string(data) != original {
		t.Fatal("existing file was overwritten")
	}
	if data, _ := os.ReadFile(filepath.Join(target, ".golangci.yml.kit-new")); string(data) != embedded(t, "standard", ".golangci.yml") {
		t.Fatal(".kit-new staging does not match the embedded asset")
	}
}

// TestModifiedKitNewPreserved: an edited .kit-new file is never overwritten
// and fails the apply run; a dry run reports it but exits 0.
func TestModifiedKitNewPreserved(t *testing.T) {
	target := t.TempDir()
	if err := os.WriteFile(filepath.Join(target, ".golangci.yml"), []byte("local: true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, ".golangci.yml.kit-new"), []byte("my merge in progress\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, code, rep := run(t, target, "standard", false)
	if code != 0 {
		t.Fatalf("dry run code=%d\n%s", code, out)
	}
	if actionOf(t, rep, ".golangci.yml") != ActionKitNewPreserve {
		t.Fatalf("want kit-new-preserve, got %s", actionOf(t, rep, ".golangci.yml"))
	}
	staged := filepath.Join(target, ".golangci.yml.kit-new")
	_, code, _ = run(t, target, "standard", true)
	if code != 1 {
		t.Fatalf("apply code=%d, want 1", code)
	}
	if data, _ := os.ReadFile(staged); string(data) != "my merge in progress\n" {
		t.Fatal("edited .kit-new was overwritten")
	}
}

// TestAlternateConfigShadowing: with .golangci.yaml present, .golangci.yml
// is never created (it would shadow the yaml config); it stages as .kit-new.
func TestAlternateConfigShadowing(t *testing.T) {
	target := t.TempDir()
	if err := os.WriteFile(filepath.Join(target, ".golangci.yaml"), []byte("alt: true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, code, rep := run(t, target, "standard", true)
	if code != 0 {
		t.Fatalf("code=%d", code)
	}
	if actionOf(t, rep, ".golangci.yml") != ActionAltKitNew {
		t.Fatalf("want alt-kit-new, got %s", actionOf(t, rep, ".golangci.yml"))
	}
	if _, err := os.Stat(filepath.Join(target, ".golangci.yml")); err == nil {
		t.Fatal(".golangci.yml must not be created when .golangci.yaml exists")
	}
	if data, _ := os.ReadFile(filepath.Join(target, ".golangci.yml.kit-new")); string(data) != embedded(t, "standard", ".golangci.yml") {
		t.Fatal(".golangci.yml.kit-new does not match the embedded asset")
	}
	if data, _ := os.ReadFile(filepath.Join(target, ".golangci.yaml")); string(data) != "alt: true\n" {
		t.Fatal("alternate config was touched")
	}
}

// TestBothSpellingsWarning: duplicate configs are called out loudly.
func TestBothSpellingsWarning(t *testing.T) {
	target := t.TempDir()
	for _, name := range []string{".golangci.yml", ".golangci.yaml"} {
		if err := os.WriteFile(filepath.Join(target, name), []byte("x: true\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out, code, _ := run(t, target, "standard", false)
	if code != 0 {
		t.Fatalf("code=%d", code)
	}
	if !strings.Contains(out, "both .golangci.yml and .golangci.yaml exist") {
		t.Fatalf("missing both-spellings warning:\n%s", out)
	}
}

// TestSymlinkedTargetFailsClosed: adopt must refuse to write through a
// symlinked target directory, before creating anything anywhere.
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
	out, code, err := Run(context.Background(), Options{Target: link, Profile: "strict", Apply: true})
	if err == nil || code != 2 {
		t.Fatalf("code=%d err=%v\n%s", code, err, out)
	}
	for _, dir := range []string{escape, root} {
		if files := listFiles(t, dir); len(files) != 0 {
			t.Fatalf("%s: files created through the link: %v", dir, fileNames(files))
		}
	}
}

// TestLinkedParentFailsClosedBeforeAnyWrite pins the atomic preflight: a
// symlinked parent on a LATER plan item aborts the whole run even though an
// earlier item would be a plain create — nothing is written anywhere.
func TestLinkedParentFailsClosedBeforeAnyWrite(t *testing.T) {
	target := t.TempDir()
	escape := filepath.Join(target, "escape")
	if err := os.MkdirAll(escape, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(escape, filepath.Join(target, "sub")); err != nil {
		t.Fatal(err)
	}
	items := []PlanItem{
		{Dest: ".golangci.yml", Action: ActionCreate},
		{Dest: "sub/AGENTS.md"}, // linked parent strictly inside the target
	}
	err := preflight(target, items)
	if err == nil || !strings.Contains(err.Error(), "linked parent") {
		t.Fatalf("want linked-parent failure, got %v", err)
	}
	// The earlier create in the plan must not have been written either.
	if _, statErr := os.Stat(filepath.Join(target, ".golangci.yml")); statErr == nil {
		t.Fatal("files were written despite the preflight failure")
	}
	if files := listFiles(t, escape); len(files) != 0 {
		t.Fatalf("symlink destination received files: %v", fileNames(files))
	}
}

// TestSymlinkDestinationSkipped: a symlink (dangling or not) at a
// destination is skipped, never written through.
func TestSymlinkDestinationSkipped(t *testing.T) {
	target := t.TempDir()
	outside := filepath.Join(target, "outside.txt")
	if err := os.Symlink(outside, filepath.Join(target, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	_, code, rep := run(t, target, "standard", true)
	if code != 0 {
		t.Fatalf("code=%d", code)
	}
	if actionOf(t, rep, "AGENTS.md") != ActionSkip {
		t.Fatalf("want skip, got %s", actionOf(t, rep, "AGENTS.md"))
	}
	if _, err := os.Lstat(outside); err == nil {
		t.Fatal("symlink destination was followed")
	}
	if data, _ := os.ReadFile(filepath.Join(target, ".golangci.yml")); data == nil {
		t.Fatal("other files were not created")
	}
}

// TestGitignoreWarnings: adopted files matching .gitignore are warned about.
func TestGitignoreWarnings(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	target := t.TempDir()
	if err := os.WriteFile(filepath.Join(target, ".gitignore"), []byte(".golangci.yml\nAGENTS.md\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(context.Background(), "git", "init", "-q", target)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("git init failed: %v\n%s", err, out)
	}
	out, code, rep := run(t, target, "strict", false)
	if code != 0 {
		t.Fatalf("code=%d\n%s", code, out)
	}
	joined := strings.Join(rep.Warnings, "\n")
	if !strings.Contains(joined, ".gitignore ignores .golangci.yml") || !strings.Contains(joined, ".gitignore ignores AGENTS.md") {
		t.Fatalf("missing gitignore warnings:\n%s", out)
	}
}

// TestRunsFromUnrelatedCwd: adopt works with no kit checkout and never
// consults the CWD for profiles or binaries.
func TestRunsFromUnrelatedCwd(t *testing.T) {
	cwd := t.TempDir()
	os.MkdirAll(filepath.Join(cwd, "profiles", "strict"), 0o755)
	os.WriteFile(filepath.Join(cwd, "profiles", "strict", ".golangci.yml"), []byte("decoy\n"), 0o644)
	t.Chdir(cwd)

	target := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	out, code, _ := run(t, target, "strict", true)
	if code != 0 {
		t.Fatalf("code=%d\n%s", code, out)
	}
	if data, _ := os.ReadFile(filepath.Join(target, ".golangci.yml")); string(data) == "decoy\n" {
		t.Fatal("adopted file came from the CWD, not the embedded assets")
	}
}

// TestCancelledContextFailsClosed: cancellation at entry (and during the
// git preflight warnings) exits 2 and writes nothing.
func TestCancelledContextFailsClosed(t *testing.T) {
	target := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out, code, err := Run(ctx, Options{Target: target, Profile: "standard", Apply: true})
	if code != 2 || !errors.Is(err, context.Canceled) {
		t.Fatalf("want exit 2 + Canceled, got code=%d err=%v\n%s", code, err, out)
	}
	if files := listFiles(t, target); len(files) != 0 {
		t.Fatalf("files written despite cancellation: %v", fileNames(files))
	}
}

// TestJSONAndInvalidInput covers the JSON contract and the fail-closed
// validation paths.
func TestJSONAndInvalidInput(t *testing.T) {
	target := t.TempDir()
	out, code, err := Run(context.Background(), Options{Target: target, Profile: "standard", Format: "json"})
	if err != nil || code != 0 {
		t.Fatalf("code=%d err=%v", code, err)
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(out), &raw); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	for _, key := range []string{"target", "profile", "apply", "actions", "warnings", "counts"} {
		if _, ok := raw[key]; !ok {
			t.Fatalf("JSON missing %q:\n%s", key, out)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tc := range []Options{
		{Target: target, Profile: "bogus"},
		{Target: target, Profile: ""},
		{Target: target, Profile: "standard", Format: "yaml"},
		{Target: filepath.Join(target, "missing"), Profile: "standard"},
		{Target: target, Profile: "standard"},
	} {
		if tc.Profile == "standard" && tc.Format == "" {
			_, code, err = Run(ctx, tc)
		} else {
			_, code, err = Run(context.Background(), tc)
		}
		if err == nil || code != 2 {
			t.Fatalf("want exit 2 for %+v, got code=%d err=%v", tc, code, err)
		}
	}
}
