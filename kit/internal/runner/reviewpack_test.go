package runner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/trems/go-engineering-kit/kit/internal/diff"
	"github.com/trems/go-engineering-kit/kit/internal/modules"
	"github.com/trems/go-engineering-kit/kit/internal/projectcfg"
	"github.com/trems/go-engineering-kit/kit/internal/reviewpack"
)

func initReviewPackRepo(t *testing.T) (string, string) {
	t.Helper()
	repo := t.TempDir()
	gitCmd(t, repo, "init", "-q", ".")
	write(t, filepath.Join(repo, "go.mod"), "module example.com/rp\n\ngo 1.26.0\n")
	write(t, filepath.Join(repo, ".golangci.yml"), "version: \"2\"\n")
	write(t, filepath.Join(repo, "svc", "svc.go"), "package svc\n\nfunc Hello() string { return \"hi\" }\n")
	write(t, filepath.Join(repo, "cmd", "app", "main.go"), "package main\n\nimport \"example.com/rp/svc\"\n\nfunc main() { _ = svc.Hello() }\n")
	write(t, filepath.Join(repo, "old.go"), "package rp\n\nfunc Old() int { return 1 }\n")
	write(t, filepath.Join(repo, "del.go"), "package rp\n\nfunc Del() int { return 1 }\n")
	write(t, filepath.Join(repo, ".gitignore"), "ignored.log\n")
	gitCmd(t, repo, "add", "-A")
	gitCmd(t, repo, "commit", "-qm", "base")
	base := gitCmd(t, repo, "rev-parse", "HEAD")
	return repo, base
}

func snapshotRepo(t *testing.T, repo string) map[string]string {
	t.Helper()
	snap := map[string]string{}
	err := filepath.WalkDir(repo, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(repo, p)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		snap[filepath.ToSlash(rel)] = hex.EncodeToString(sum[:])
		return nil
	})
	if err != nil {
		t.Fatalf("walk repo snapshot: %v", err)
	}
	cmd := exec.CommandContext(context.Background(), "git", "-C", repo, "status", "--porcelain=v1", "-uall")
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git status snapshot: %v", err)
	}
	snap["__git_status__"] = string(out)
	return snap
}

func TestReviewPackSingleCollectionAndBlockingExit0(t *testing.T) {
	repo, base := initReviewPackRepo(t)
	write(t, filepath.Join(repo, "archcheck.yaml"), "version: 1\narchitecture_summary: \"cmd -> svc\"\nprotected_packages: [\"svc\"]\nboundaries:\n  - name: \"svc-no-http\"\n    from: [\"svc\"]\n    deny_imports: [\"net/http\"]\n    reason: \"no transport in svc\"\n")
	write(t, filepath.Join(repo, "svc", "svc.go"), "package svc\n\nfunc Hello() string { return \"updated\" }\n")
	write(t, filepath.Join(repo, "ignored.log"), "keep-me\n")

	var golangciCalls, archCalls, gekCalls int
	ex := &fakeExec{run: func(c call) Result {
		switch {
		case c.name == "golangci-lint":
			golangciCalls++
			return Result{
				ExitCode: 1,
				Stdout:   []byte(`{"Issues":[{"FromLinter":"govet","Text":"bad change","Severity":"error","Pos":{"Filename":"svc/svc.go","Line":3,"Column":1}}]}`),
			}
		case filepath.Base(c.name) == "gek" && len(c.args) > 0 && c.args[0] == "archcheck":
			archCalls++
			return Result{ExitCode: 0, Stdout: []byte("{}")}
		case strings.Contains(c.name, "archcheck"):
			archCalls++
			return Result{ExitCode: 0, Stdout: []byte("{}")}
		case c.name == "gek" || filepath.Base(c.name) == "gek":
			gekCalls++
			return Result{ExitCode: 2}
		default:
			return Result{ExitCode: 0, Stdout: []byte("{}")}
		}
	}}

	before := snapshotRepo(t, repo)
	jsonOut, code, err := ReviewPack(Options{
		Dir:                  repo,
		Base:                 base,
		Format:               "json",
		AllowParallelRunners: true,
		Exec:                 ex,
		ArchcheckBin:         fakeExecBin(t),
	})
	after := snapshotRepo(t, repo)
	if err != nil {
		t.Fatalf("ReviewPack json err: %v", err)
	}
	if code != 0 {
		t.Fatalf("ReviewPack must exit 0 even with blocking findings, got %d", code)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("ReviewPack mutated repository!\nbefore=%v\nafter=%v", before, after)
	}
	if golangciCalls != 1 || archCalls != 1 || gekCalls != 0 {
		t.Fatalf("expected single collection (golangci=1 arch=1 gek=0), got golangci=%d arch=%d gek=%d", golangciCalls, archCalls, gekCalls)
	}

	var pack reviewpack.Pack
	if err := json.Unmarshal([]byte(jsonOut), &pack); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, jsonOut)
	}
	if pack.SchemaVersion != 1 || pack.SourceExitCode != 1 || !pack.Complete {
		t.Fatalf("unexpected pack header: schema=%d srcExit=%d complete=%t unavail=%+v",
			pack.SchemaVersion, pack.SourceExitCode, pack.Complete, pack.Unavailable)
	}
	if pack.Baseline != base {
		t.Fatalf("baseline=%q want full merge-base %q", pack.Baseline, base)
	}
	if pack.Report == nil || pack.Report.Summary.Blocking != 1 || pack.Report.Complete {
		t.Fatalf("unexpected embedded report: %+v", pack.Report)
	}
	if len(pack.ArchitectureContracts) != 1 || pack.ArchitectureContracts[0].Status != "configured" {
		t.Fatalf("unexpected contracts: %+v", pack.ArchitectureContracts)
	}
	if pack.ArchitectureContracts[0].ConfigPath != "archcheck.yaml" {
		t.Fatalf("config_path=%q want archcheck.yaml", pack.ArchitectureContracts[0].ConfigPath)
	}

	// Markdown mode must contain the same evidence (including versions).
	mdOut, mdCode, err := ReviewPack(Options{
		Dir:                  repo,
		Base:                 base,
		Format:               "markdown",
		AllowParallelRunners: true,
		Exec:                 ex,
		ArchcheckBin:         fakeExecBin(t),
	})
	if err != nil || mdCode != 0 {
		t.Fatalf("ReviewPack markdown code=%d err=%v", mdCode, err)
	}
	for _, want := range []string{"Source diff exit code: 1", "blocking=1", base, "svc/svc.go", "svc-no-http", "cmd -&gt; svc"} {
		if !strings.Contains(mdOut, want) {
			t.Errorf("markdown missing %q:\n%s", want, mdOut)
		}
	}
}

func TestReviewPackFileStatusesCleanGateOnlyAndMultiModule(t *testing.T) {
	t.Run("clean no change", func(t *testing.T) {
		repo, base := initReviewPackRepo(t)
		out, code, err := ReviewPack(Options{Dir: repo, Base: base, Format: "json", Exec: cleanExec()})
		if err != nil || code != 0 {
			t.Fatalf("clean ReviewPack code=%d err=%v", code, err)
		}
		var pack reviewpack.Pack
		if err := json.Unmarshal([]byte(out), &pack); err != nil {
			t.Fatalf("invalid json: %v", err)
		}
		if pack.SourceExitCode != 0 || len(pack.ChangedFiles) != 0 || !pack.Complete {
			t.Fatalf("unexpected clean pack: %+v", pack)
		}
		if len(pack.ArchitectureContracts) != 1 || pack.ArchitectureContracts[0].Status != "not_configured" {
			t.Fatalf("absent archcheck.yaml must be not_configured: %+v", pack.ArchitectureContracts)
		}
	})

	t.Run("gate-only non-go change", func(t *testing.T) {
		repo, base := initReviewPackRepo(t)
		write(t, filepath.Join(repo, ".golangci.yml"), "version: \"2\"\n# tweaked\n")
		out, code, err := ReviewPack(Options{Dir: repo, Base: base, Format: "json", Exec: cleanExec()})
		if err != nil || code != 0 {
			t.Fatalf("gate-only ReviewPack code=%d err=%v", code, err)
		}
		var pack reviewpack.Pack
		if err := json.Unmarshal([]byte(out), &pack); err != nil {
			t.Fatalf("invalid json: %v", err)
		}
		if len(pack.ChangedFiles) != 1 || pack.ChangedFiles[0].Path != ".golangci.yml" {
			t.Fatalf("expected .golangci.yml in manifest, got %+v", pack.ChangedFiles)
		}
		if len(pack.Report.GateFindings) == 0 {
			t.Fatalf("expected gate findings, got %+v", pack.Report.GateFindings)
		}
		hasGateChecklist := false
		for _, c := range pack.Checklist {
			if c.ID == "gate-changes" {
				hasGateChecklist = true
			}
		}
		if !hasGateChecklist {
			t.Fatalf("expected gate-changes checklist item, got %+v", pack.Checklist)
		}
	})

	t.Run("rename delete untracked binary", func(t *testing.T) {
		repo, base := initReviewPackRepo(t)
		gitCmd(t, repo, "mv", "old.go", "renamed.go")
		gitCmd(t, repo, "rm", "-q", "del.go")
		write(t, filepath.Join(repo, "new_untracked.go"), "package rp\n\nfunc New() int { return 2 }\n")
		if err := os.WriteFile(filepath.Join(repo, "blob.bin"), []byte{0, 1, 2, 3, 0, 255}, 0o600); err != nil {
			t.Fatalf("write binary: %v", err)
		}
		gitCmd(t, repo, "add", "blob.bin")
		out, code, err := ReviewPack(Options{Dir: repo, Base: base, Format: "json", Exec: cleanExec()})
		if err != nil || code != 0 {
			t.Fatalf("ReviewPack code=%d err=%v", code, err)
		}
		var pack reviewpack.Pack
		if err := json.Unmarshal([]byte(out), &pack); err != nil {
			t.Fatalf("invalid json: %v", err)
		}
		byPath := map[string]reviewpack.ChangedFile{}
		for _, f := range pack.ChangedFiles {
			byPath[f.Path] = f
		}
		if f := byPath["renamed.go"]; f.Status != "renamed" || f.OldPath != "old.go" {
			t.Errorf("renamed entry=%+v", f)
		}
		if f := byPath["del.go"]; f.Status != "deleted" {
			t.Errorf("deleted entry=%+v", f)
		}
		if f := byPath["new_untracked.go"]; f.Status != "untracked" {
			t.Errorf("untracked entry=%+v", f)
		}
		if f := byPath["blob.bin"]; !f.Binary {
			t.Errorf("binary entry=%+v", f)
		}
	})

	t.Run("multi-module off scopes out nested module", func(t *testing.T) {
		repo, _ := initReviewPackRepo(t)
		write(t, filepath.Join(repo, "sub", "go.mod"), "module example.com/sub\n\ngo 1.26.0\n")
		write(t, filepath.Join(repo, "sub", "s.go"), "package sub\n\nfunc S() int { return 1 }\n")
		gitCmd(t, repo, "add", "-A")
		gitCmd(t, repo, "commit", "-qm", "add sub")
		base := gitCmd(t, repo, "rev-parse", "HEAD")
		write(t, filepath.Join(repo, "svc", "svc.go"), "package svc\n\nfunc Hello() string { return \"root\" }\n")
		write(t, filepath.Join(repo, "sub", "s.go"), "package sub\n\nfunc S() int { return 2 }\n")

		out, code, err := ReviewPack(Options{
			Dir: repo, Base: base, MultiModule: "off", Format: "json", Exec: cleanExec(),
		})
		if err != nil || code != 0 {
			t.Fatalf("multi-module off code=%d err=%v", code, err)
		}
		var pack reviewpack.Pack
		if err := json.Unmarshal([]byte(out), &pack); err != nil {
			t.Fatalf("invalid json: %v", err)
		}
		paths := make([]string, 0, len(pack.ChangedFiles))
		for _, f := range pack.ChangedFiles {
			paths = append(paths, f.Path)
		}
		sort.Strings(paths)
		if !reflect.DeepEqual(paths, []string{"svc/svc.go"}) {
			t.Fatalf("multi-module off changed_files=%v want [svc/svc.go]", paths)
		}
	})

	t.Run("multi-module off cross-module rename-out and deleted nested module", func(t *testing.T) {
		repo, _ := initReviewPackRepo(t)
		write(t, filepath.Join(repo, "sub", "go.mod"), "module example.com/sub\n\ngo 1.26.0\n")
		write(t, filepath.Join(repo, "sub", "keep.go"), "package sub\n\nfunc K() int { return 1 }\n")
		write(t, filepath.Join(repo, "dead", "go.mod"), "module example.com/dead\n\ngo 1.26.0\n")
		write(t, filepath.Join(repo, "dead", "d.go"), "package dead\n\nfunc D() int { return 1 }\n")
		gitCmd(t, repo, "add", "-A")
		gitCmd(t, repo, "commit", "-qm", "add nested modules")
		base := gitCmd(t, repo, "rev-parse", "HEAD")

		// Move file from active root into inactive nested module -> synthetic delete of svc/svc.go.
		gitCmd(t, repo, "mv", "svc/svc.go", "sub/svc.go")
		// Delete nested module entirely -> must NOT leak into active root manifest.
		gitCmd(t, repo, "rm", "-rq", "dead")

		out, code, err := ReviewPack(Options{
			Dir: repo, Base: base, MultiModule: "off", Format: "json", Exec: cleanExec(),
		})
		if err != nil || code != 0 {
			t.Fatalf("code=%d err=%v", code, err)
		}
		var pack reviewpack.Pack
		if err := json.Unmarshal([]byte(out), &pack); err != nil {
			t.Fatalf("invalid json: %v", err)
		}
		want := []reviewpack.ChangedFile{{Path: "svc/svc.go", Status: "deleted"}}
		if !reflect.DeepEqual(pack.ChangedFiles, want) {
			t.Fatalf("changed_files=%+v want %+v", pack.ChangedFiles, want)
		}
	})

	t.Run("gek.yaml fail_on_advisory and fail_on_gate policy parity with Diff", func(t *testing.T) {
		repo, base := initReviewPackRepo(t)
		write(t, filepath.Join(repo, "gek.yaml"), "version: 1\nfail_on_advisory: true\nfail_on_gate: true\n")
		write(t, filepath.Join(repo, "svc", "svc.go"), "package svc\n\nfunc Hello() string { return \"adv\" }\n")

		advExec := &fakeExec{run: func(c call) Result {
			if c.name == "golangci-lint" {
				return Result{
					ExitCode: 1,
					Stdout:   []byte(`{"Issues":[{"FromLinter":"revive","Text":"advisory issue","Severity":"warning","Pos":{"Filename":"svc/svc.go","Line":3,"Column":1}}]}`),
				}
			}
			return Result{ExitCode: 0, Stdout: []byte("{}")}
		}}
		_, diffCode, err := Diff(Options{
			Dir: repo, Base: base, Format: "json", RuleSeverity: []string{"revive=advisory"}, Exec: advExec,
		})
		if err != nil || diffCode != 1 {
			t.Fatalf("expected Diff exit 1 under gek.yaml fail_on_advisory, got code=%d err=%v", diffCode, err)
		}
		out, packCode, err := ReviewPack(Options{
			Dir: repo, Base: base, Format: "json", RuleSeverity: []string{"revive=advisory"}, Exec: advExec,
		})
		if err != nil || packCode != 0 {
			t.Fatalf("ReviewPack code=%d err=%v", packCode, err)
		}
		var pack reviewpack.Pack
		if err := json.Unmarshal([]byte(out), &pack); err != nil {
			t.Fatalf("invalid json: %v", err)
		}
		if pack.SourceExitCode != diffCode {
			t.Fatalf("source_exit_code=%d want %d (Diff parity)", pack.SourceExitCode, diffCode)
		}
	})

	t.Run("multi-module auto keeps deleted nested module", func(t *testing.T) {
		repo, _ := initReviewPackRepo(t)
		write(t, filepath.Join(repo, "dead", "go.mod"), "module example.com/dead\n\ngo 1.26.0\n")
		write(t, filepath.Join(repo, "dead", "d.go"), "package dead\n\nfunc D() int { return 1 }\n")
		gitCmd(t, repo, "add", "-A")
		gitCmd(t, repo, "commit", "-qm", "add dead module")
		base := gitCmd(t, repo, "rev-parse", "HEAD")
		gitCmd(t, repo, "rm", "-rq", "dead")

		out, code, err := ReviewPack(Options{
			Dir: repo, Base: base, MultiModule: "auto", Format: "json", Exec: cleanExec(),
		})
		if err != nil || code != 0 {
			t.Fatalf("code=%d err=%v", code, err)
		}
		var pack reviewpack.Pack
		if err := json.Unmarshal([]byte(out), &pack); err != nil {
			t.Fatalf("invalid json: %v", err)
		}
		want := []reviewpack.ChangedFile{
			{Path: "dead/d.go", Status: "deleted"},
			{Path: "dead/go.mod", Status: "deleted"},
		}
		if !reflect.DeepEqual(pack.ChangedFiles, want) {
			t.Fatalf("auto deleted nested module changed_files=%+v want %+v", pack.ChangedFiles, want)
		}
	})

	t.Run("copied files preserve old_path when active and downgrade to added when cross-module inactive", func(t *testing.T) {
		repo, _ := initReviewPackRepo(t)
		write(t, filepath.Join(repo, "sub", "go.mod"), "module example.com/sub\n\ngo 1.26.0\n")
		write(t, filepath.Join(repo, "sub", "src.go"), "package sub\n\nfunc S() int { return 1 }\n")
		gitCmd(t, repo, "add", "-A")
		gitCmd(t, repo, "commit", "-qm", "add sub")
		base := gitCmd(t, repo, "rev-parse", "HEAD")

		// Same-module copy in active root module.
		data, err := os.ReadFile(filepath.Join(repo, "svc", "svc.go"))
		if err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(repo, "svc", "svc_copy.go"), string(data))
		// Cross-module copy from inactive sub into active root.
		subData, err := os.ReadFile(filepath.Join(repo, "sub", "src.go"))
		if err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(repo, "from_sub.go"), string(subData))
		gitCmd(t, repo, "add", "-A")

		// Verify diff.Set marks copies as expected via reviewPackChangedFiles directly
		// (git diff -M without -C omits C entries, so exercise the unit boundary).
		p, err := prepare(Options{Dir: repo, Base: base, MultiModule: "off", Format: "json", Exec: cleanExec()}, true, true, projectcfg.ApplyDiff())
		if err != nil {
			t.Fatalf("prepare: %v", err)
		}
		baselineMods := []modules.Module{
			{AbsDir: p.root, RelDir: ".", ModulePath: "example.com/rp", GoModPath: filepath.Join(p.root, "go.mod")},
			{AbsDir: filepath.Join(p.root, "sub"), RelDir: "sub", ModulePath: "example.com/sub", GoModPath: filepath.Join(p.root, "sub", "go.mod")},
		}
		changes := &diff.Set{
			Files: map[string]*diff.FileChange{
				"svc/svc_copy.go": {Path: "svc/svc_copy.go", OldPath: "svc/svc.go", IsNewFile: true, IsCopied: true},
				"from_sub.go":     {Path: "from_sub.go", OldPath: "sub/src.go", IsNewFile: true, IsCopied: true},
				"sub/vendor/x.go": {Path: "sub/vendor/x.go", IsNewFile: true},
			},
		}
		got, err := reviewPackChangedFiles(p, changes, baselineMods)
		if err != nil {
			t.Fatalf("reviewPackChangedFiles: %v", err)
		}
		want := []reviewpack.ChangedFile{
			{Path: "from_sub.go", Status: "added"},
			{Path: "svc/svc_copy.go", OldPath: "svc/svc.go", Status: "copied"},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("reviewPackChangedFiles copies/skip-dir mismatch:\n got: %+v\nwant: %+v", got, want)
		}
	})

	t.Run("fail_on_gate parity with gate-only findings", func(t *testing.T) {
		repo, base := initReviewPackRepo(t)
		write(t, filepath.Join(repo, "gek.yaml"), "version: 1\nfail_on_gate: true\n")
		write(t, filepath.Join(repo, ".golangci.yml"), "version: \"2\"\n# modified gate\n")

		_, diffCode, err := Diff(Options{Dir: repo, Base: base, Format: "json", Exec: cleanExec()})
		if err != nil || diffCode != 1 {
			t.Fatalf("expected Diff exit 1 under fail_on_gate, got code=%d err=%v", diffCode, err)
		}
		out, packCode, err := ReviewPack(Options{Dir: repo, Base: base, Format: "json", Exec: cleanExec()})
		if err != nil || packCode != 0 {
			t.Fatalf("ReviewPack code=%d err=%v", packCode, err)
		}
		var pack reviewpack.Pack
		if err := json.Unmarshal([]byte(out), &pack); err != nil {
			t.Fatalf("invalid json: %v", err)
		}
		if pack.SourceExitCode != 1 {
			t.Fatalf("source_exit_code=%d want 1 (fail_on_gate parity)", pack.SourceExitCode)
		}
	})

	t.Run("dir subdir scopes out external files", func(t *testing.T) {
		repo, _ := initReviewPackRepo(t)
		write(t, filepath.Join(repo, "sub", "go.mod"), "module example.com/sub\n\ngo 1.26.0\n")
		write(t, filepath.Join(repo, "sub", "s.go"), "package sub\n\nfunc S() int { return 1 }\n")
		gitCmd(t, repo, "add", "-A")
		gitCmd(t, repo, "commit", "-qm", "add sub")
		base := gitCmd(t, repo, "rev-parse", "HEAD")
		write(t, filepath.Join(repo, "svc", "svc.go"), "package svc\n\nfunc Hello() string { return \"outside\" }\n")
		write(t, filepath.Join(repo, "sub", "s.go"), "package sub\n\nfunc S() int { return 2 }\n")

		out, code, err := ReviewPack(Options{
			Dir: filepath.Join(repo, "sub"), Base: base, Format: "json", Exec: cleanExec(),
		})
		if err != nil || code != 0 {
			t.Fatalf("code=%d err=%v", code, err)
		}
		var pack reviewpack.Pack
		if err := json.Unmarshal([]byte(out), &pack); err != nil {
			t.Fatalf("invalid json: %v", err)
		}
		want := []reviewpack.ChangedFile{{Path: "sub/s.go", Status: "modified"}}
		if !reflect.DeepEqual(pack.ChangedFiles, want) {
			t.Fatalf("subdir changed_files=%+v want %+v", pack.ChangedFiles, want)
		}
	})
}

func TestReviewPackFailClosedAndAdvisoryMetricsFailure(t *testing.T) {
	t.Run("missing base exits 2 without mutating repo", func(t *testing.T) {
		repo, _ := initReviewPackRepo(t)
		before := snapshotRepo(t, repo)
		out, code, err := ReviewPack(Options{Dir: repo, Base: "does-not-exist", Format: "json", Exec: cleanExec()})
		after := snapshotRepo(t, repo)
		if err == nil || code != 2 || out != "" {
			t.Fatalf("want exit 2 empty out with err, got code=%d out=%q err=%v", code, out, err)
		}
		if !reflect.DeepEqual(before, after) {
			t.Fatal("failed ReviewPack mutated repo")
		}
	})

	t.Run("invalid archcheck.yaml exits 2", func(t *testing.T) {
		repo, base := initReviewPackRepo(t)
		write(t, filepath.Join(repo, "archcheck.yaml"), "version: 1\nbogus_key: true\n")
		out, code, err := ReviewPack(Options{Dir: repo, Base: base, Format: "json", Exec: cleanExec()})
		if err == nil || code != 2 || out != "" {
			t.Fatalf("want exit 2 empty out on invalid archcheck.yaml, got code=%d out=%q err=%v", code, out, err)
		}
	})

	t.Run("invalid format exits 2", func(t *testing.T) {
		repo, base := initReviewPackRepo(t)
		out, code, err := ReviewPack(Options{Dir: repo, Base: base, Format: "agent", Exec: cleanExec()})
		if err == nil || code != 2 || out != "" {
			t.Fatalf("want exit 2 for unsupported format agent, got code=%d out=%q err=%v", code, out, err)
		}
	})

	t.Run("cancelled context exits 2", func(t *testing.T) {
		repo, base := initReviewPackRepo(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		out, code, err := ReviewPack(Options{Dir: repo, Base: base, Format: "json", Context: ctx, Exec: cleanExec()})
		if err == nil || code != 2 || out != "" {
			t.Fatalf("want exit 2 on cancelled context, got code=%d out=%q err=%v", code, out, err)
		}
	})

	t.Run("context cancelled after lint before metrics exits 2", func(t *testing.T) {
		repo, base := initReviewPackRepo(t)
		write(t, filepath.Join(repo, "svc", "svc.go"), "package svc\n\nfunc Hello() string { return \"cancel\" }\n")
		ctx, cancel := context.WithCancel(context.Background())
		ex := &fakeExec{run: func(c call) Result {
			if c.name == "golangci-lint" {
				cancel()
			}
			return Result{ExitCode: 0}
		}}
		out, code, err := ReviewPack(Options{Dir: repo, Base: base, Format: "json", Context: ctx, Exec: ex})
		if err == nil || code != 2 || out != "" {
			t.Fatalf("want exit 2 on cancellation during metrics, got code=%d out=%q err=%v", code, out, err)
		}
	})

	t.Run("metrics failure emits complete=false and exit 0", func(t *testing.T) {
		repo, base := initReviewPackRepo(t)
		write(t, filepath.Join(repo, "svc", "svc.go"), "package svc\nfunc broken( {\n")
		out, code, err := ReviewPack(Options{Dir: repo, Base: base, Format: "json", Exec: cleanExec()})
		if err != nil || code != 0 {
			t.Fatalf("metrics failure must still emit pack exit 0, got code=%d err=%v", code, err)
		}
		var pack reviewpack.Pack
		if err := json.Unmarshal([]byte(out), &pack); err != nil {
			t.Fatalf("invalid json: %v", err)
		}
		if pack.Complete {
			t.Fatal("expected Complete=false on metrics failure")
		}
		if pack.Report.DesignMetricsDelta != nil {
			t.Fatal("expected nil DesignMetricsDelta on metrics failure")
		}
		hasReason := false
		for _, u := range pack.Unavailable {
			if u.Section == "design_metrics_delta" && u.Status == "unavailable" && u.Reason != "" {
				hasReason = true
			}
		}
		if !hasReason {
			t.Fatalf("missing unavailable design_metrics_delta reason: %+v", pack.Unavailable)
		}
	})

	t.Run("severity override reflected in effective contract", func(t *testing.T) {
		repo, base := initReviewPackRepo(t)
		write(t, filepath.Join(repo, "archcheck.yaml"), "version: 1\nboundaries:\n  - name: \"svc-no-http\"\n    from: [\"svc\"]\n    deny_imports: [\"net/http\"]\n    severity: \"blocking\"\n")
		out, code, err := ReviewPack(Options{
			Dir:          repo,
			Base:         base,
			Format:       "json",
			RuleSeverity: []string{"ARCH004:svc-no-http=advisory"},
			Exec:         cleanExec(),
		})
		if err != nil || code != 0 {
			t.Fatalf("code=%d err=%v", code, err)
		}
		var pack reviewpack.Pack
		if err := json.Unmarshal([]byte(out), &pack); err != nil {
			t.Fatalf("invalid json: %v", err)
		}
		if got := pack.ArchitectureContracts[0].Boundaries[0].Severity; got != "advisory" {
			t.Fatalf("expected overridden effective severity advisory, got %q", got)
		}
	})
}

func fakeExecBin(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "fake-archcheck")
	if err := os.WriteFile(p, []byte("#!/bin/sh\necho '{}'\n"), 0o755); err != nil {
		t.Fatalf("write fake exec bin: %v", err)
	}
	return p
}
