package metrics

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/trems/go-engineering-kit/kit/internal/diff"
	"github.com/trems/go-engineering-kit/kit/internal/modules"
	"github.com/trems/go-engineering-kit/kit/internal/report"
)

func deltaSliceAndMap(t *testing.T, delta *report.DesignMetricsDelta) map[string]report.PackageMetricsDelta {
	t.Helper()
	out := make(map[string]report.PackageMetricsDelta, len(delta.Packages))
	for _, p := range delta.Packages {
		key := p.Module + ":" + p.Package
		if _, dup := out[key]; dup {
			t.Fatalf("duplicate delta entry for %s: %+v", key, delta.Packages)
		}
		out[key] = p
	}
	return out
}

func TestCollectDeltaModuleDissolution(t *testing.T) {
	t.Run("sub go.mod deleted and x.go edited", func(t *testing.T) {
		root := initGitRepo(t)
		writeModFile(t, root, "go.mod", "module example.com/repo\n\ngo 1.26.0\n")
		writeModFile(t, root, "sub/go.mod", "module example.com/sub\n\ngo 1.26.0\n")
		writeModFile(t, root, "sub/pkg/x.go", "package pkg\n\nconst X = 1\n")
		base := commitBase(t, root)

		if err := os.Remove(filepath.Join(root, "sub", "go.mod")); err != nil {
			t.Fatal(err)
		}
		writeModFile(t, root, "sub/pkg/x.go", "package pkg\n\nconst X = 2\nconst Y = 3\n")

		mods, err := modules.Discover(root)
		if err != nil {
			t.Fatal(err)
		}
		changes, err := diff.Compute(context.Background(), root, base)
		if err != nil {
			t.Fatalf("diff.Compute: %v", err)
		}
		delta, err := CollectDelta(context.Background(), root, base, mods, nil, changes)
		if err != nil {
			t.Fatalf("CollectDelta: %v", err)
		}
		got := deltaSliceAndMap(t, delta)

		del, ok := got["sub:pkg"]
		if !ok {
			t.Fatalf("missing deleted sub:pkg entry in %+v", delta.Packages)
		}
		if del.Status != "deleted" {
			t.Errorf("sub:pkg status = %q, want deleted", del.Status)
		}
		if del.Before.Files != 1 || del.Before.ExportedSymbols != 1 {
			t.Errorf("sub:pkg before = %+v, want files=1 exported=1", del.Before)
		}
		if del.After.Files != 0 || del.After.ExportedSymbols != 0 {
			t.Errorf("sub:pkg after = %+v, want zeroed (must not read parent-owned file)", del.After)
		}

		add, ok := got[".:sub/pkg"]
		if !ok {
			t.Fatalf("missing added .:sub/pkg entry in %+v", delta.Packages)
		}
		if add.Status != "added" {
			t.Errorf(".:sub/pkg status = %q, want added", add.Status)
		}
		if add.Before.Files != 0 || add.Before.ExportedSymbols != 0 {
			t.Errorf(".:sub/pkg before = %+v, want zeroed", add.Before)
		}
		if add.After.Files != 1 || add.After.ExportedSymbols != 2 {
			t.Errorf(".:sub/pkg after = %+v, want files=1 exported=2", add.After)
		}
		if len(delta.Packages) != 2 {
			t.Errorf("expected exactly 2 delta entries, got %d: %+v", len(delta.Packages), delta.Packages)
		}
	})

	t.Run("sub go.mod deleted and x.go untouched", func(t *testing.T) {
		root := initGitRepo(t)
		writeModFile(t, root, "go.mod", "module example.com/repo\n\ngo 1.26.0\n")
		writeModFile(t, root, "sub/go.mod", "module example.com/sub\n\ngo 1.26.0\n")
		writeModFile(t, root, "sub/pkg/x.go", "package pkg\n\nconst X = 1\n")
		base := commitBase(t, root)

		if err := os.Remove(filepath.Join(root, "sub", "go.mod")); err != nil {
			t.Fatal(err)
		}

		mods, err := modules.Discover(root)
		if err != nil {
			t.Fatal(err)
		}
		changes, err := diff.Compute(context.Background(), root, base)
		if err != nil {
			t.Fatalf("diff.Compute: %v", err)
		}
		delta, err := CollectDelta(context.Background(), root, base, mods, nil, changes)
		if err != nil {
			t.Fatalf("CollectDelta: %v", err)
		}
		got := deltaSliceAndMap(t, delta)

		if p, ok := got["sub:pkg"]; !ok || p.Status != "deleted" || p.Before.Files != 1 || p.After.Files != 0 {
			t.Errorf("sub:pkg = %+v (ok=%v), want deleted 1->0", p, ok)
		}
		if p, ok := got[".:sub/pkg"]; !ok || p.Status != "added" || p.Before.Files != 0 || p.After.Files != 1 {
			t.Errorf(".:sub/pkg = %+v (ok=%v), want added 0->1", p, ok)
		}
		if len(delta.Packages) != 2 {
			t.Errorf("expected exactly 2 delta entries, got %d: %+v", len(delta.Packages), delta.Packages)
		}
	})

	t.Run("sub go.mod and x.go both deleted", func(t *testing.T) {
		root := initGitRepo(t)
		writeModFile(t, root, "go.mod", "module example.com/repo\n\ngo 1.26.0\n")
		writeModFile(t, root, "sub/go.mod", "module example.com/sub\n\ngo 1.26.0\n")
		writeModFile(t, root, "sub/pkg/x.go", "package pkg\n\nconst X = 1\n")
		base := commitBase(t, root)

		if err := os.RemoveAll(filepath.Join(root, "sub")); err != nil {
			t.Fatal(err)
		}

		mods, err := modules.Discover(root)
		if err != nil {
			t.Fatal(err)
		}
		changes, err := diff.Compute(context.Background(), root, base)
		if err != nil {
			t.Fatalf("diff.Compute: %v", err)
		}
		delta, err := CollectDelta(context.Background(), root, base, mods, nil, changes)
		if err != nil {
			t.Fatalf("CollectDelta: %v", err)
		}
		got := deltaSliceAndMap(t, delta)

		if p, ok := got["sub:pkg"]; !ok || p.Status != "deleted" || p.Before.Files != 1 || p.After.Files != 0 {
			t.Errorf("sub:pkg = %+v (ok=%v), want deleted 1->0", p, ok)
		}
		if _, leaked := got[".:sub/pkg"]; leaked {
			t.Errorf("must not emit added .:sub/pkg when files were deleted: %+v", delta.Packages)
		}
		if len(delta.Packages) != 1 {
			t.Errorf("expected exactly 1 delta entry, got %d: %+v", len(delta.Packages), delta.Packages)
		}
	})
}

func TestCollectDeltaModuleInverseSplit(t *testing.T) {
	t.Run("sub go.mod added and x.go edited", func(t *testing.T) {
		root := initGitRepo(t)
		writeModFile(t, root, "go.mod", "module example.com/repo\n\ngo 1.26.0\n")
		writeModFile(t, root, "sub/pkg/x.go", "package pkg\n\nconst X = 1\n")
		base := commitBase(t, root)

		writeModFile(t, root, "sub/go.mod", "module example.com/sub\n\ngo 1.26.0\n")
		writeModFile(t, root, "sub/pkg/x.go", "package pkg\n\nconst X = 2\nconst Y = 3\n")

		mods, err := modules.Discover(root)
		if err != nil {
			t.Fatal(err)
		}
		changes, err := diff.Compute(context.Background(), root, base)
		if err != nil {
			t.Fatalf("diff.Compute: %v", err)
		}
		delta, err := CollectDelta(context.Background(), root, base, mods, nil, changes)
		if err != nil {
			t.Fatalf("CollectDelta: %v", err)
		}
		got := deltaSliceAndMap(t, delta)

		del, ok := got[".:sub/pkg"]
		if !ok {
			t.Fatalf("missing deleted .:sub/pkg entry in %+v", delta.Packages)
		}
		if del.Status != "deleted" || del.Before.Files != 1 || del.Before.ExportedSymbols != 1 || del.After.Files != 0 {
			t.Errorf(".:sub/pkg = %+v, want deleted before=1/1 after=0", del)
		}

		add, ok := got["sub:pkg"]
		if !ok {
			t.Fatalf("missing added sub:pkg entry in %+v", delta.Packages)
		}
		if add.Status != "added" || add.Before.Files != 0 || add.After.Files != 1 || add.After.ExportedSymbols != 2 {
			t.Errorf("sub:pkg = %+v, want added before=0 after=1/2", add)
		}
		if len(delta.Packages) != 2 {
			t.Errorf("expected exactly 2 delta entries, got %d: %+v", len(delta.Packages), delta.Packages)
		}
	})

	t.Run("sub go.mod added and x.go untouched", func(t *testing.T) {
		root := initGitRepo(t)
		writeModFile(t, root, "go.mod", "module example.com/repo\n\ngo 1.26.0\n")
		writeModFile(t, root, "sub/pkg/x.go", "package pkg\n\nconst X = 1\n")
		base := commitBase(t, root)

		writeModFile(t, root, "sub/go.mod", "module example.com/sub\n\ngo 1.26.0\n")
		runGit(t, root, "add", "sub/go.mod")

		mods, err := modules.Discover(root)
		if err != nil {
			t.Fatal(err)
		}
		changes, err := diff.Compute(context.Background(), root, base)
		if err != nil {
			t.Fatalf("diff.Compute: %v", err)
		}
		delta, err := CollectDelta(context.Background(), root, base, mods, nil, changes)
		if err != nil {
			t.Fatalf("CollectDelta: %v", err)
		}
		got := deltaSliceAndMap(t, delta)

		if p, ok := got[".:sub/pkg"]; !ok || p.Status != "deleted" || p.Before.Files != 1 || p.After.Files != 0 {
			t.Errorf(".:sub/pkg = %+v (ok=%v), want deleted 1->0", p, ok)
		}
		if p, ok := got["sub:pkg"]; !ok || p.Status != "added" || p.Before.Files != 0 || p.After.Files != 1 {
			t.Errorf("sub:pkg = %+v (ok=%v), want added 0->1", p, ok)
		}
		if len(delta.Packages) != 2 {
			t.Errorf("expected exactly 2 delta entries, got %d: %+v", len(delta.Packages), delta.Packages)
		}
	})
}

func TestCollectDeltaSameOwnerNotDoubleCounted(t *testing.T) {
	root := initGitRepo(t)
	writeModFile(t, root, "go.mod", "module example.com/repo\n\ngo 1.26.0\n")
	writeModFile(t, root, "pkg/x.go", "package pkg\n\nconst X = 1\n")
	base := commitBase(t, root)

	writeModFile(t, root, "pkg/x.go", "package pkg\n\nconst X = 2\n")
	changes, err := diff.Compute(context.Background(), root, base)
	if err != nil {
		t.Fatalf("diff.Compute: %v", err)
	}
	delta, err := CollectDelta(context.Background(), root, base, rootMod(root), nil, changes)
	if err != nil {
		t.Fatalf("CollectDelta: %v", err)
	}
	if len(delta.Packages) != 1 {
		t.Fatalf("expected exactly 1 delta entry, got %d: %+v", len(delta.Packages), delta.Packages)
	}
	p := delta.Packages[0]
	if p.Module != "." || p.Package != "pkg" || p.Status != "modified" {
		t.Errorf("unexpected delta entry: %+v", p)
	}
}

func TestCollectDeltaWithBaselineMultiModuleOff(t *testing.T) {
	t.Run("dissolution edited", func(t *testing.T) {
		root := initGitRepo(t)
		writeModFile(t, root, "go.mod", "module example.com/repo\n\ngo 1.26.0\n")
		writeModFile(t, root, "sub/go.mod", "module example.com/sub\n\ngo 1.26.0\n")
		writeModFile(t, root, "sub/pkg/x.go", "package pkg\n\nconst X = 1\n")
		base := commitBase(t, root)

		if err := os.Remove(filepath.Join(root, "sub", "go.mod")); err != nil {
			t.Fatal(err)
		}
		writeModFile(t, root, "sub/pkg/x.go", "package pkg\n\nconst X = 2\n")

		baseline, err := BaselineModules(context.Background(), root, base, root)
		if err != nil {
			t.Fatalf("BaselineModules: %v", err)
		}
		changes, err := diff.Compute(context.Background(), root, base)
		if err != nil {
			t.Fatalf("diff.Compute: %v", err)
		}
		delta, err := CollectDeltaWithBaseline(context.Background(), root, base, root, rootMod(root), baseline, false, nil, changes)
		if err != nil {
			t.Fatalf("CollectDeltaWithBaseline: %v", err)
		}
		got := deltaSliceAndMap(t, delta)

		if _, leaked := got["sub:pkg"]; leaked {
			t.Errorf("inactive baseline module sub:pkg must not be emitted with includeBaselineNested=false: %+v", delta.Packages)
		}
		if p, ok := got[".:sub/pkg"]; !ok || p.Status != "added" || p.Before.Files != 0 || p.After.Files != 1 {
			t.Errorf(".:sub/pkg = %+v (ok=%v), want added 0->1", p, ok)
		}
		if len(delta.Packages) != 1 {
			t.Errorf("expected exactly 1 delta entry, got %d: %+v", len(delta.Packages), delta.Packages)
		}
	})

	t.Run("dissolution untouched", func(t *testing.T) {
		root := initGitRepo(t)
		writeModFile(t, root, "go.mod", "module example.com/repo\n\ngo 1.26.0\n")
		writeModFile(t, root, "sub/go.mod", "module example.com/sub\n\ngo 1.26.0\n")
		writeModFile(t, root, "sub/pkg/x.go", "package pkg\n\nconst X = 1\n")
		base := commitBase(t, root)

		if err := os.Remove(filepath.Join(root, "sub", "go.mod")); err != nil {
			t.Fatal(err)
		}

		baseline, err := BaselineModules(context.Background(), root, base, root)
		if err != nil {
			t.Fatalf("BaselineModules: %v", err)
		}
		changes, err := diff.Compute(context.Background(), root, base)
		if err != nil {
			t.Fatalf("diff.Compute: %v", err)
		}
		delta, err := CollectDeltaWithBaseline(context.Background(), root, base, root, rootMod(root), baseline, false, nil, changes)
		if err != nil {
			t.Fatalf("CollectDeltaWithBaseline: %v", err)
		}
		got := deltaSliceAndMap(t, delta)

		if _, leaked := got["sub:pkg"]; leaked {
			t.Errorf("inactive baseline module sub:pkg must not be emitted: %+v", delta.Packages)
		}
		if p, ok := got[".:sub/pkg"]; !ok || p.Status != "added" || p.Before.Files != 0 || p.After.Files != 1 {
			t.Errorf(".:sub/pkg = %+v (ok=%v), want added 0->1", p, ok)
		}
		if len(delta.Packages) != 1 {
			t.Errorf("expected exactly 1 delta entry, got %d: %+v", len(delta.Packages), delta.Packages)
		}
	})

	t.Run("inverse split edited", func(t *testing.T) {
		root := initGitRepo(t)
		writeModFile(t, root, "go.mod", "module example.com/repo\n\ngo 1.26.0\n")
		writeModFile(t, root, "sub/pkg/x.go", "package pkg\n\nconst X = 1\n")
		base := commitBase(t, root)

		writeModFile(t, root, "sub/go.mod", "module example.com/sub\n\ngo 1.26.0\n")
		writeModFile(t, root, "sub/pkg/x.go", "package pkg\n\nconst X = 2\n")

		baseline, err := BaselineModules(context.Background(), root, base, root)
		if err != nil {
			t.Fatalf("BaselineModules: %v", err)
		}
		changes, err := diff.Compute(context.Background(), root, base)
		if err != nil {
			t.Fatalf("diff.Compute: %v", err)
		}
		delta, err := CollectDeltaWithBaseline(context.Background(), root, base, root, rootMod(root), baseline, false, nil, changes)
		if err != nil {
			t.Fatalf("CollectDeltaWithBaseline: %v", err)
		}
		got := deltaSliceAndMap(t, delta)

		if _, leaked := got["sub:pkg"]; leaked {
			t.Errorf("inactive new module sub:pkg must not be emitted: %+v", delta.Packages)
		}
		if p, ok := got[".:sub/pkg"]; !ok || p.Status != "deleted" || p.Before.Files != 1 || p.After.Files != 0 {
			t.Errorf(".:sub/pkg = %+v (ok=%v), want deleted 1->0", p, ok)
		}
		if len(delta.Packages) != 1 {
			t.Errorf("expected exactly 1 delta entry, got %d: %+v", len(delta.Packages), delta.Packages)
		}
	})

	t.Run("inverse split untouched", func(t *testing.T) {
		root := initGitRepo(t)
		writeModFile(t, root, "go.mod", "module example.com/repo\n\ngo 1.26.0\n")
		writeModFile(t, root, "sub/pkg/x.go", "package pkg\n\nconst X = 1\n")
		base := commitBase(t, root)

		writeModFile(t, root, "sub/go.mod", "module example.com/sub\n\ngo 1.26.0\n")
		runGit(t, root, "add", "sub/go.mod")

		baseline, err := BaselineModules(context.Background(), root, base, root)
		if err != nil {
			t.Fatalf("BaselineModules: %v", err)
		}
		changes, err := diff.Compute(context.Background(), root, base)
		if err != nil {
			t.Fatalf("diff.Compute: %v", err)
		}
		delta, err := CollectDeltaWithBaseline(context.Background(), root, base, root, rootMod(root), baseline, false, nil, changes)
		if err != nil {
			t.Fatalf("CollectDeltaWithBaseline: %v", err)
		}
		got := deltaSliceAndMap(t, delta)

		if _, leaked := got["sub:pkg"]; leaked {
			t.Errorf("inactive new module sub:pkg must not be emitted: %+v", delta.Packages)
		}
		if p, ok := got[".:sub/pkg"]; !ok || p.Status != "deleted" || p.Before.Files != 1 || p.After.Files != 0 {
			t.Errorf(".:sub/pkg = %+v (ok=%v), want deleted 1->0", p, ok)
		}
		if len(delta.Packages) != 1 {
			t.Errorf("expected exactly 1 delta entry, got %d: %+v", len(delta.Packages), delta.Packages)
		}
	})
}

func TestCollectDeltaWithBaselineReusesPrefetchedSlice(t *testing.T) {
	root := initGitRepo(t)
	writeModFile(t, root, "go.mod", "module example.com/repo\n\ngo 1.26.0\n")
	writeModFile(t, root, "sub/go.mod", "module example.com/sub\n\ngo 1.26.0\n")
	writeModFile(t, root, "sub/pkg/x.go", "package pkg\n\nconst X = 1\n")
	base := commitBase(t, root)

	if err := os.Remove(filepath.Join(root, "sub", "go.mod")); err != nil {
		t.Fatal(err)
	}
	writeModFile(t, root, "sub/pkg/x.go", "package pkg\n\nconst X = 2\n")

	baseline, err := BaselineModules(context.Background(), root, base, root)
	if err != nil {
		t.Fatalf("BaselineModules: %v", err)
	}
	if len(baseline) != 2 {
		t.Fatalf("expected 2 baseline modules, got %+v", baseline)
	}
	changes, err := diff.Compute(context.Background(), root, base)
	if err != nil {
		t.Fatalf("diff.Compute: %v", err)
	}

	// Pass only root in baselineMods: CollectDeltaWithBaseline must honor the
	// caller's slice instead of re-running BaselineModules behind its back.
	onlyRoot := []modules.Module{baseline[0]}
	delta, err := CollectDeltaWithBaseline(context.Background(), root, base, root, rootMod(root), onlyRoot, true, nil, changes)
	if err != nil {
		t.Fatalf("CollectDeltaWithBaseline: %v", err)
	}
	got := deltaSliceAndMap(t, delta)
	if _, ok := got["sub:pkg"]; ok {
		t.Errorf("CollectDeltaWithBaseline must not rediscover omitted baseline module sub: %+v", delta.Packages)
	}
	if p, ok := got[".:sub/pkg"]; !ok || p.Status != "added" {
		t.Errorf(".:sub/pkg = %+v (ok=%v), want added", p, ok)
	}

	// Full pre-fetched baseline slice produces both sides.
	fullDelta, err := CollectDeltaWithBaseline(context.Background(), root, base, root, rootMod(root), baseline, true, nil, changes)
	if err != nil {
		t.Fatalf("CollectDeltaWithBaseline full: %v", err)
	}
	fullGot := deltaSliceAndMap(t, fullDelta)
	if p, ok := fullGot["sub:pkg"]; !ok || p.Status != "deleted" {
		t.Errorf("full sub:pkg = %+v (ok=%v), want deleted", p, ok)
	}
	if p, ok := fullGot[".:sub/pkg"]; !ok || p.Status != "added" {
		t.Errorf("full .:sub/pkg = %+v (ok=%v), want added", p, ok)
	}
}

func TestCollectDeltaDeleteGeneratedOnlyFileSkipped(t *testing.T) {
	root := initGitRepo(t)
	writeModFile(t, root, "go.mod", "module example.com/repo\n\ngo 1.26.0\n")
	writeModFile(t, root, "internal/genonly/gen.go", "// Code generated by tool. DO NOT EDIT.\n\npackage genonly\n\nfunc G() int { return 1 }\n")
	base := commitBase(t, root)

	if err := os.Remove(filepath.Join(root, "internal", "genonly", "gen.go")); err != nil {
		t.Fatal(err)
	}
	changes, err := diff.Compute(context.Background(), root, base)
	if err != nil {
		t.Fatalf("diff.Compute: %v", err)
	}
	delta, err := CollectDelta(context.Background(), root, base, rootMod(root), nil, changes)
	if err != nil {
		t.Fatalf("CollectDelta: %v", err)
	}
	if len(delta.Packages) != 0 {
		t.Errorf("deleting generated-only file must be skipped, got %+v", delta.Packages)
	}
}
