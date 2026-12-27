package metrics

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/trems/go-engineering-kit/kit/internal/diff"
	"github.com/trems/go-engineering-kit/kit/internal/modules"
	"github.com/trems/go-engineering-kit/kit/internal/report"
)

func TestCollectDeltaSubdirAndNestedRootAndExactFanIn(t *testing.T) {
	// C1 case 1: --dir points to gitRoot/service (subdir of git root).
	// I1: untouched importer service/internal/api imports service/internal/core ->
	//     core Before/After InternalFanIn must be 1 (exact, not 0 lower bound).
	// C1 case 2 + M1: nested module root file service/nested/root.go -> Package ".".
	gitRoot := t.TempDir()
	runGit(t, gitRoot, "init", "-b", "main")
	runGit(t, gitRoot, "config", "user.email", "test@example.com")
	runGit(t, gitRoot, "config", "user.name", "Test")

	svcDir := filepath.Join(gitRoot, "service")
	nestedDir := filepath.Join(svcDir, "nested")
	writeModFile(t, svcDir, "go.mod", "module example.com/svc\n\ngo 1.26.0\n")
	writeModFile(t, svcDir, "internal/core/core.go", "package core\nfunc Run() int {\n\tx := 1\n\treturn x\n}\n")
	writeModFile(t, svcDir, "internal/api/api.go", "package api\nimport \"example.com/svc/internal/core\"\nfunc Handle() int { return core.Run() }\n")
	writeModFile(t, nestedDir, "go.mod", "module example.com/nested\n\ngo 1.26.0\n")
	writeModFile(t, nestedDir, "root.go", "package nested\nfunc One() int { return 1 }\n")
	runGit(t, gitRoot, "add", ".")
	runGit(t, gitRoot, "commit", "-m", "base")
	base := runGit(t, gitRoot, "rev-parse", "HEAD")

	// Modify service/internal/core (leaving internal/api untouched!) and service/nested/root.go.
	writeModFile(t, svcDir, "internal/core/core.go", "package core\nfunc Run() int { return 1 }\nfunc Extra() int { return 2 }\n")
	writeModFile(t, nestedDir, "root.go", "package nested\nfunc One() int { return 1 }\nfunc Two() int { return 2 }\n")

	changes, err := diff.Compute(context.Background(), gitRoot, base)
	if err != nil {
		t.Fatalf("diff.Compute: %v", err)
	}
	// Simulate --dir = gitRoot/service: mod.RelDir is relative to service, NOT gitRoot.
	mods := []modules.Module{
		{AbsDir: svcDir, RelDir: ".", ModulePath: "example.com/svc", GoModPath: filepath.Join(svcDir, "go.mod")},
		{AbsDir: nestedDir, RelDir: "nested", ModulePath: "example.com/nested", GoModPath: filepath.Join(nestedDir, "go.mod")},
	}
	delta, err := CollectDelta(context.Background(), gitRoot, base, mods, nil, changes)
	if err != nil {
		t.Fatalf("CollectDelta: %v", err)
	}
	byKey := map[string]report.PackageMetricsDelta{}
	for _, p := range delta.Packages {
		byKey[p.Module+":"+p.Package] = p
	}
	core, ok := byKey[".:internal/core"]
	if !ok {
		t.Fatalf("missing .:internal/core in %+v", delta.Packages)
	}
	if core.Status != "modified" {
		t.Errorf("core.Status = %q, want modified", core.Status)
	}
	if core.Before.InternalFanIn != 1 || core.After.InternalFanIn != 1 {
		t.Errorf("core fan_in before=%d after=%d, want 1/1 (exact from untouched importer)", core.Before.InternalFanIn, core.After.InternalFanIn)
	}
	nroot, ok := byKey["nested:."]
	if !ok {
		t.Fatalf("missing nested:. in %+v", delta.Packages)
	}
	if nroot.Status != "modified" {
		t.Errorf("nested root Status = %q, want modified", nroot.Status)
	}
	if nroot.After.ExportedSymbols != 2 || nroot.Before.ExportedSymbols != 1 {
		t.Errorf("nested root exported before=%d after=%d, want 1/2", nroot.Before.ExportedSymbols, nroot.After.ExportedSymbols)
	}
}

func TestCollectDeltaModulePathChangeUsesBaselineModulePath(t *testing.T) {
	root := t.TempDir()
	runGit(t, root, "init", "-b", "main")
	runGit(t, root, "config", "user.email", "test@example.com")
	runGit(t, root, "config", "user.name", "Test")

	writeModFile(t, root, "go.mod", "module example.com/old\n\ngo 1.26.0\n")
	writeModFile(t, root, "internal/dep/dep.go", "package dep\nfunc D() int { return 1 }\n")
	writeModFile(t, root, "internal/app/app.go", "package app\nimport \"example.com/old/internal/dep\"\nfunc A() int { return dep.D() }\n")
	runGit(t, root, "add", ".")
	runGit(t, root, "commit", "-m", "base")
	base := runGit(t, root, "rev-parse", "HEAD")

	// Rename module path old -> new and add a small edit to app.go.
	writeModFile(t, root, "go.mod", "module example.com/new\n\ngo 1.26.0\n")
	writeModFile(t, root, "internal/app/app.go", "package app\nimport \"example.com/new/internal/dep\"\nfunc A() int { return dep.D() + 1 }\n")

	changes, err := diff.Compute(context.Background(), root, base)
	if err != nil {
		t.Fatalf("diff.Compute: %v", err)
	}
	mods := []modules.Module{
		{AbsDir: root, RelDir: ".", ModulePath: "example.com/new", GoModPath: filepath.Join(root, "go.mod")},
	}
	delta, err := CollectDelta(context.Background(), root, base, mods, nil, changes)
	if err != nil {
		t.Fatalf("CollectDelta: %v", err)
	}
	var app *report.PackageMetricsDelta
	for i := range delta.Packages {
		if delta.Packages[i].Package == "internal/app" {
			app = &delta.Packages[i]
		}
	}
	if app == nil {
		t.Fatalf("missing internal/app delta: %+v", delta.Packages)
	}
	if app.Before.InternalFanOut != 1 || app.After.InternalFanOut != 1 {
		t.Errorf("app fan_out before=%d after=%d, want 1/1 across module rename", app.Before.InternalFanOut, app.After.InternalFanOut)
	}
}

func TestCollectDeltaNewlyAddedModuleSucceeds(t *testing.T) {
	// I3 regression: go.mod exists on disk in working tree but NOT at mergeBase.
	root := t.TempDir()
	runGit(t, root, "init", "-b", "main")
	runGit(t, root, "config", "user.email", "test@example.com")
	runGit(t, root, "config", "user.name", "Test")

	writeModFile(t, root, "go.mod", "module example.com/root\n\ngo 1.26.0\n")
	writeModFile(t, root, "main.go", "package main\nfunc main() {}\n")
	runGit(t, root, "add", ".")
	runGit(t, root, "commit", "-m", "base")
	base := runGit(t, root, "rev-parse", "HEAD")

	// Add a brand-new nested module after base.
	newMod := filepath.Join(root, "newmod")
	writeModFile(t, newMod, "go.mod", "module example.com/newmod\n\ngo 1.26.0\n")
	writeModFile(t, newMod, "hello.go", "package newmod\nfunc Hello() string { return \"hi\" }\n")

	changes, err := diff.Compute(context.Background(), root, base)
	if err != nil {
		t.Fatalf("diff.Compute: %v", err)
	}
	mods := []modules.Module{
		{AbsDir: root, RelDir: ".", ModulePath: "example.com/root", GoModPath: filepath.Join(root, "go.mod")},
		{AbsDir: newMod, RelDir: "newmod", ModulePath: "example.com/newmod", GoModPath: filepath.Join(newMod, "go.mod")},
	}
	delta, err := CollectDelta(context.Background(), root, base, mods, nil, changes)
	if err != nil {
		t.Fatalf("CollectDelta failed on newly added module: %v", err)
	}
	if len(delta.Packages) != 1 || delta.Packages[0].Module != "newmod" || delta.Packages[0].Package != "." || delta.Packages[0].Status != "added" {
		t.Fatalf("unexpected delta packages: %+v", delta.Packages)
	}
}
