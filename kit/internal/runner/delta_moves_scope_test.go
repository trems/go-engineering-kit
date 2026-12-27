package runner

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/trems/go-engineering-kit/kit/internal/diff"
	"github.com/trems/go-engineering-kit/kit/internal/metrics"
	"github.com/trems/go-engineering-kit/kit/internal/modules"
)

type deltaReportJSON struct {
	Notes              []string `json:"notes"`
	DesignMetricsDelta *struct {
		Packages []struct {
			Package string `json:"package"`
			Module  string `json:"module"`
			Status  string `json:"status"`
		} `json:"packages"`
	} `json:"design_metrics_delta"`
}

func runCheckChangesJSON(t *testing.T, opts Options) deltaReportJSON {
	t.Helper()
	out, code, err := Diff(opts)
	if err != nil || code != 0 {
		t.Fatalf("CheckChanges code=%d err=%v\n%s", code, err, out)
	}
	var rep deltaReportJSON
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	return rep
}

func cleanExec() *fakeExec {
	return &fakeExec{run: func(c call) Result {
		if c.name == "golangci-lint" {
			return Result{ExitCode: 0, Stdout: []byte(`{"Issues":[]}`)}
		}
		return Result{ExitCode: 1, Err: os.ErrNotExist}
	}}
}

func TestCheckChangesDeletedNestedModuleDesignMetrics(t *testing.T) {
	repo := t.TempDir()
	gitCmd(t, repo, "init", "-q", ".")
	write(t, filepath.Join(repo, "go.mod"), "module example.com/root\n\ngo 1.26.0\n")
	write(t, filepath.Join(repo, ".golangci.yml"), "version: \"2\"\n")
	write(t, filepath.Join(repo, "app.go"), "package root\n\nfunc App() int { return 1 }\n")
	write(t, filepath.Join(repo, "sub", "go.mod"), "module example.com/sub\n\ngo 1.26.0\n")
	write(t, filepath.Join(repo, "sub", "pkg", "x.go"), "package pkg\n\nfunc X() int { return 1 }\n")
	gitCmd(t, repo, "add", "-A")
	gitCmd(t, repo, "commit", "-qm", "base")
	base := gitCmd(t, repo, "rev-parse", "HEAD")
	gitCmd(t, repo, "rm", "-r", "-q", "sub")

	rep := runCheckChangesJSON(t, Options{
		Dir: repo, Base: base, Config: filepath.Join(repo, ".golangci.yml"),
		AllowParallelRunners: true, Format: "json", Exec: cleanExec(), DesignMetrics: true,
	})
	if rep.DesignMetricsDelta == nil || len(rep.DesignMetricsDelta.Packages) != 1 {
		t.Fatalf("expected one deleted nested module package, got %+v (notes=%v)", rep.DesignMetricsDelta, rep.Notes)
	}
	p := rep.DesignMetricsDelta.Packages[0]
	if p.Module != "sub" || p.Package != "pkg" || p.Status != "deleted" {
		t.Errorf("got %+v, want sub/pkg deleted (not swallowed into root)", p)
	}
	for _, n := range rep.Notes {
		if len(n) >= 13 && n[:13] == "design metric" {
			t.Errorf("unexpected design metrics note: %q", n)
		}
	}
}

func TestCheckChangesDeletedNestedModuleMultiModuleOffNotMisattributed(t *testing.T) {
	repo := t.TempDir()
	gitCmd(t, repo, "init", "-q", ".")
	write(t, filepath.Join(repo, "go.mod"), "module example.com/root\n\ngo 1.26.0\n")
	write(t, filepath.Join(repo, ".golangci.yml"), "version: \"2\"\n")
	write(t, filepath.Join(repo, "app.go"), "package root\n\nfunc App() int { return 1 }\n")
	write(t, filepath.Join(repo, "sub", "go.mod"), "module example.com/sub\n\ngo 1.26.0\n")
	write(t, filepath.Join(repo, "sub", "pkg", "x.go"), "package pkg\n\nfunc X() int { return 1 }\n")
	gitCmd(t, repo, "add", "-A")
	gitCmd(t, repo, "commit", "-qm", "base")
	base := gitCmd(t, repo, "rev-parse", "HEAD")
	gitCmd(t, repo, "rm", "-r", "-q", "sub")

	rep := runCheckChangesJSON(t, Options{
		Dir: repo, Base: base, Config: filepath.Join(repo, ".golangci.yml"),
		MultiModule: "off", AllowParallelRunners: true, Format: "json",
		Exec: cleanExec(), DesignMetrics: true,
	})
	if rep.DesignMetricsDelta != nil && len(rep.DesignMetricsDelta.Packages) != 0 {
		t.Fatalf("inactive deleted nested module must not appear under --multi-module off: %+v", rep.DesignMetricsDelta.Packages)
	}
}

func TestCheckChangesMoveBetweenModulesDesignMetrics(t *testing.T) {
	repo := t.TempDir()
	gitCmd(t, repo, "init", "-q", ".")
	write(t, filepath.Join(repo, ".golangci.yml"), "version: \"2\"\n")
	write(t, filepath.Join(repo, "a", "go.mod"), "module example.com/a\n\ngo 1.26.0\n")
	write(t, filepath.Join(repo, "a", "foo.go"), "package a\n\nfunc Foo() int { return 1 }\n")
	write(t, filepath.Join(repo, "b", "go.mod"), "module example.com/b\n\ngo 1.26.0\n")
	write(t, filepath.Join(repo, "b", "bar.go"), "package b\n\nfunc Bar() int { return 1 }\n")
	gitCmd(t, repo, "add", "-A")
	gitCmd(t, repo, "commit", "-qm", "base")
	base := gitCmd(t, repo, "rev-parse", "HEAD")
	if err := os.Rename(filepath.Join(repo, "a", "foo.go"), filepath.Join(repo, "b", "foo.go")); err != nil {
		t.Fatal(err)
	}
	gitCmd(t, repo, "add", "-A")

	rep := runCheckChangesJSON(t, Options{
		Dir: repo, Base: base, Config: filepath.Join(repo, ".golangci.yml"),
		AllowParallelRunners: true, Format: "json", Exec: cleanExec(), DesignMetrics: true,
	})
	if rep.DesignMetricsDelta == nil {
		t.Fatal("missing design_metrics_delta")
	}
	got := map[string]string{}
	for _, p := range rep.DesignMetricsDelta.Packages {
		got[p.Module+":"+p.Package] = p.Status
	}
	if got["a:."] != "deleted" || got["b:."] != "modified" || len(got) != 2 {
		t.Fatalf("cross-module move attribution wrong: %+v", got)
	}
}

func TestCheckChangesMoveDeletedNestedToRootDesignMetrics(t *testing.T) {
	repo := t.TempDir()
	gitCmd(t, repo, "init", "-q", ".")
	write(t, filepath.Join(repo, "go.mod"), "module example.com/root\n\ngo 1.26.0\n")
	write(t, filepath.Join(repo, ".golangci.yml"), "version: \"2\"\n")
	write(t, filepath.Join(repo, "a", "go.mod"), "module example.com/a\n\ngo 1.26.0\n")
	write(t, filepath.Join(repo, "a", "foo.go"), "package a\n\nfunc Foo() int { return 1 }\n")
	gitCmd(t, repo, "add", "-A")
	gitCmd(t, repo, "commit", "-qm", "base")
	base := gitCmd(t, repo, "rev-parse", "HEAD")
	if err := os.Rename(filepath.Join(repo, "a", "foo.go"), filepath.Join(repo, "foo.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(repo, "a")); err != nil {
		t.Fatal(err)
	}
	gitCmd(t, repo, "add", "-A")

	rep := runCheckChangesJSON(t, Options{
		Dir: repo, Base: base, Config: filepath.Join(repo, ".golangci.yml"),
		AllowParallelRunners: true, Format: "json", Exec: cleanExec(), DesignMetrics: true,
	})
	if rep.DesignMetricsDelta == nil {
		t.Fatal("missing design_metrics_delta")
	}
	got := map[string]string{}
	for _, p := range rep.DesignMetricsDelta.Packages {
		got[p.Module+":"+p.Package] = p.Status
	}
	if got["a:."] != "deleted" || got[".:."] != "added" || len(got) != 2 {
		t.Fatalf("deleted nested -> root move attribution wrong: %+v", got)
	}
}

func TestCheckChangesMoveRootToNewNestedModuleDesignMetrics(t *testing.T) {
	repo := t.TempDir()
	gitCmd(t, repo, "init", "-q", ".")
	write(t, filepath.Join(repo, "go.mod"), "module example.com/root\n\ngo 1.26.0\n")
	write(t, filepath.Join(repo, ".golangci.yml"), "version: \"2\"\n")
	write(t, filepath.Join(repo, "foo.go"), "package root\n\nfunc Foo() int { return 1 }\n")
	gitCmd(t, repo, "add", "-A")
	gitCmd(t, repo, "commit", "-qm", "base")
	base := gitCmd(t, repo, "rev-parse", "HEAD")
	write(t, filepath.Join(repo, "b", "go.mod"), "module example.com/b\n\ngo 1.26.0\n")
	if err := os.Rename(filepath.Join(repo, "foo.go"), filepath.Join(repo, "b", "foo.go")); err != nil {
		t.Fatal(err)
	}
	gitCmd(t, repo, "add", "-A")

	rep := runCheckChangesJSON(t, Options{
		Dir: repo, Base: base, Config: filepath.Join(repo, ".golangci.yml"),
		AllowParallelRunners: true, Format: "json", Exec: cleanExec(), DesignMetrics: true,
	})
	if rep.DesignMetricsDelta == nil {
		t.Fatal("missing design_metrics_delta")
	}
	got := map[string]string{}
	for _, p := range rep.DesignMetricsDelta.Packages {
		got[p.Module+":"+p.Package] = p.Status
	}
	if got[".:."] != "deleted" || got["b:."] != "added" || len(got) != 2 {
		t.Fatalf("root -> new nested move attribution wrong: %+v", got)
	}
}

func TestCheckChangesDeletedNestedModuleOutsideDirDoesNotLeak(t *testing.T) {
	repo := t.TempDir()
	gitCmd(t, repo, "init", "-q", ".")
	write(t, filepath.Join(repo, "go.mod"), "module example.com/root\n\ngo 1.26.0\n")
	write(t, filepath.Join(repo, "main.go"), "package main\n\nfunc main() {}\n")
	svc := filepath.Join(repo, "service")
	write(t, filepath.Join(svc, "go.mod"), "module example.com/svc\n\ngo 1.26.0\n")
	write(t, filepath.Join(svc, ".golangci.yml"), "version: \"2\"\n")
	write(t, filepath.Join(svc, "app.go"), "package svc\n\nfunc App() int { return 1 }\n")
	write(t, filepath.Join(repo, "outside", "go.mod"), "module example.com/outside\n\ngo 1.26.0\n")
	write(t, filepath.Join(repo, "outside", "y.go"), "package outside\n\nfunc Y() int { return 1 }\n")
	gitCmd(t, repo, "add", "-A")
	gitCmd(t, repo, "commit", "-qm", "base")
	base := gitCmd(t, repo, "rev-parse", "HEAD")
	if err := os.RemoveAll(filepath.Join(repo, "outside")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(svc, "app.go"), "package svc\n\nfunc App() int { return 2 }\n")

	rep := runCheckChangesJSON(t, Options{
		Dir: svc, Base: base, Config: filepath.Join(svc, ".golangci.yml"),
		AllowParallelRunners: true, Format: "json", Exec: cleanExec(), DesignMetrics: true,
	})
	if rep.DesignMetricsDelta == nil {
		t.Fatal("missing design_metrics_delta")
	}
	for _, p := range rep.DesignMetricsDelta.Packages {
		if p.Module == "outside" {
			t.Errorf("deleted module outside --dir leaked into delta: %+v", p)
		}
	}
	if len(rep.DesignMetricsDelta.Packages) != 1 || rep.DesignMetricsDelta.Packages[0].Module != "." {
		t.Errorf("expected only service package, got %+v", rep.DesignMetricsDelta.Packages)
	}
}

func TestFilterActiveChangesMoveDeletedNestedToRoot(t *testing.T) {
	root := t.TempDir()
	gitCmd(t, root, "init", "-q", ".")
	nested := filepath.Join(root, "a")
	write(t, filepath.Join(root, "go.mod"), "module example.com/root\n\ngo 1.26.0\n")
	write(t, filepath.Join(nested, "go.mod"), "module example.com/a\n\ngo 1.26.0\n")
	write(t, filepath.Join(nested, "foo.go"), "package a\n\nfunc Foo() int { return 1 }\n")
	gitCmd(t, root, "add", "-A")
	gitCmd(t, root, "commit", "-qm", "base")
	base := gitCmd(t, root, "rev-parse", "HEAD")
	if err := os.Rename(filepath.Join(nested, "foo.go"), filepath.Join(root, "foo.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(nested); err != nil {
		t.Fatal(err)
	}
	gitCmd(t, root, "add", "-A")
	changes, err := diff.Compute(t.Context(), root, base)
	if err != nil {
		t.Fatalf("diff.Compute: %v", err)
	}
	rootMod := modules.Module{AbsDir: root, RelDir: ".", ModulePath: "example.com/root"}

	auto := &prepared{
		gitRoot: root, root: root,
		opts:           Options{MultiModule: "auto"},
		discoveredMods: []modules.Module{rootMod},
		mods:           []modules.Module{rootMod},
	}
	baselineMods, err := metrics.BaselineModules(t.Context(), root, base, root)
	if err != nil {
		t.Fatalf("BaselineModules: %v", err)
	}
	gotAuto := auto.filterActiveChanges(baselineMods, changes)
	fc, ok := gotAuto.Files["foo.go"]
	if !ok || !fc.IsRenamed || fc.OldPath != "a/foo.go" {
		t.Errorf("auto deleted nested move must keep original source owner: %+v", gotAuto.Files)
	}

	off := &prepared{
		gitRoot: root, root: root,
		opts:           Options{MultiModule: "off"},
		discoveredMods: []modules.Module{rootMod},
		mods:           []modules.Module{rootMod},
	}
	gotOff := off.filterActiveChanges(baselineMods, changes)
	offFC, ok := gotOff.Files["foo.go"]
	if !ok || offFC.IsRenamed || offFC.OldPath != "" {
		t.Errorf("off rename-in must strip inactive source half: %+v", gotOff.Files)
	}
	if _, leaked := gotOff.Files["a/foo.go"]; leaked {
		t.Errorf("inactive source must not be misattributed under --multi-module off: %+v", gotOff.Files)
	}
}

func TestFilterActiveChangesDeletedNestedModuleOwnership(t *testing.T) {
	root := t.TempDir()
	gitCmd(t, root, "init", "-q", ".")
	nested := filepath.Join(root, "sub")
	write(t, filepath.Join(root, "go.mod"), "module example.com/root\n\ngo 1.26.0\n")
	write(t, filepath.Join(root, "app.go"), "package root\n")
	write(t, filepath.Join(nested, "go.mod"), "module example.com/sub\n\ngo 1.26.0\n")
	write(t, filepath.Join(nested, "x.go"), "package sub\n")
	gitCmd(t, root, "add", "-A")
	gitCmd(t, root, "commit", "-qm", "base")
	base := gitCmd(t, root, "rev-parse", "HEAD")
	if err := os.RemoveAll(nested); err != nil {
		t.Fatal(err)
	}
	gitCmd(t, root, "add", "-A")
	changes, err := diff.Compute(t.Context(), root, base)
	if err != nil {
		t.Fatalf("diff.Compute: %v", err)
	}
	rootMod := modules.Module{AbsDir: root, RelDir: ".", ModulePath: "example.com/root"}

	auto := &prepared{
		gitRoot: root, root: root,
		opts:           Options{MultiModule: "auto"},
		discoveredMods: []modules.Module{rootMod},
		mods:           []modules.Module{rootMod},
	}
	baselineMods, err := metrics.BaselineModules(t.Context(), root, base, root)
	if err != nil {
		t.Fatalf("BaselineModules: %v", err)
	}
	got := auto.filterActiveChanges(baselineMods, changes)
	if fc, ok := got.Files["sub/x.go"]; !ok || !fc.IsDeleted {
		t.Errorf("deleted nested module file must stay for baseline attribution: %+v", got.Files)
	}

	off := &prepared{
		gitRoot: root, root: root,
		opts:           Options{MultiModule: "off"},
		discoveredMods: []modules.Module{rootMod},
		mods:           []modules.Module{rootMod},
	}
	gotOff := off.filterActiveChanges(baselineMods, changes)
	if _, leaked := gotOff.Files["sub/x.go"]; leaked {
		t.Errorf("inactive deleted nested module must be dropped under --multi-module off: %+v", gotOff.Files)
	}
}
