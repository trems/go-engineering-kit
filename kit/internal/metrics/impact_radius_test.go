package metrics

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/trems/go-engineering-kit/kit/internal/diff"
	"github.com/trems/go-engineering-kit/kit/internal/modules"
	"github.com/trems/go-engineering-kit/kit/internal/report"
)

func indexDeltaByModPkg(t *testing.T, d *report.DesignMetricsDelta) map[string]report.PackageMetricsDelta {
	t.Helper()
	out := make(map[string]report.PackageMetricsDelta, len(d.Packages))
	for _, p := range d.Packages {
		key := p.Module + ":" + p.Package
		if _, dup := out[key]; dup {
			t.Fatalf("duplicate delta row for %s", key)
		}
		out[key] = p
	}
	return out
}

func assertImpact(t *testing.T, label string, got *report.PackageImpactRadius, fanIn, wantTrans int, wantDirect []string, wantTrunc bool) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s: impact radius is nil, want measured snapshot", label)
	}
	if !wantTrunc && fanIn != len(wantDirect) {
		t.Errorf("%s: internal_fan_in=%d disagrees with len(wantDirect)=%d", label, fanIn, len(wantDirect))
	}
	if wantTrunc && fanIn <= len(wantDirect) {
		t.Errorf("%s: truncated snapshot must have internal_fan_in=%d > len(wantDirect)=%d", label, fanIn, len(wantDirect))
	}
	if got.TransitiveImporters != wantTrans {
		t.Errorf("%s: transitive_importers=%d, want %d", label, got.TransitiveImporters, wantTrans)
	}
	if got.DirectImporters == nil {
		t.Errorf("%s: direct_importers is nil, want non-nil slice", label)
	}
	if !reflect.DeepEqual(got.DirectImporters, wantDirect) {
		t.Errorf("%s: direct_importers=%v, want %v", label, got.DirectImporters, wantDirect)
	}
	if got.DirectImportersTruncated != wantTrunc {
		t.Errorf("%s: direct_importers_truncated=%v, want %v", label, got.DirectImportersTruncated, wantTrunc)
	}
}

func collectDeltaForRepo(t *testing.T, root, base string, tags []string) *report.DesignMetricsDelta {
	t.Helper()
	mods, err := modules.Discover(root)
	if err != nil {
		t.Fatalf("modules.Discover: %v", err)
	}
	changes, err := diff.Compute(context.Background(), root, base)
	if err != nil {
		t.Fatalf("diff.Compute: %v", err)
	}
	delta, err := CollectDelta(context.Background(), root, base, mods, tags, changes)
	if err != nil {
		t.Fatalf("CollectDelta: %v", err)
	}
	return delta
}

func TestImpactRadiusChainDiamondCycleAndDupImports(t *testing.T) {
	t.Run("chain a -> b -> c and duplicate imports across files", func(t *testing.T) {
		root := initGitRepo(t)
		writeModFile(t, root, "go.mod", "module example.com/chain\n\ngo 1.26.0\n")
		writeModFile(t, root, "c/c.go", "package c\nfunc C() int { return 1 }\n")
		writeModFile(t, root, "b/b1.go", "package b\nimport \"example.com/chain/c\"\nfunc B1() int { return c.C() }\n")
		writeModFile(t, root, "b/b2.go", "package b\nimport \"example.com/chain/c\"\nfunc B2() int { return c.C() }\n")
		writeModFile(t, root, "a/a.go", "package a\nimport \"example.com/chain/b\"\nfunc A() int { return b.B1() + b.B2() }\n")
		base := commitBase(t, root)

		writeModFile(t, root, "c/c.go", "package c\nfunc C() int { return 2 }\nfunc Extra() int { return 3 }\n")

		delta := collectDeltaForRepo(t, root, base, nil)
		c := indexDeltaByModPkg(t, delta)[".:c"]
		if c.Status != "modified" {
			t.Fatalf("status=%q, want modified", c.Status)
		}
		if c.ImpactRadius == nil {
			t.Fatal("c.ImpactRadius is nil")
		}
		if c.Before.InternalFanIn != 1 || c.After.InternalFanIn != 1 {
			t.Errorf("fan_in before/after=%d/%d, want 1/1", c.Before.InternalFanIn, c.After.InternalFanIn)
		}
		assertImpact(t, "c.before", c.ImpactRadius.Before, c.Before.InternalFanIn, 2, []string{"b"}, false)
		assertImpact(t, "c.after", c.ImpactRadius.After, c.After.InternalFanIn, 2, []string{"b"}, false)
		if c.Delta.ExportedSymbols != 1 {
			t.Errorf("delta.exported_symbols=%d, want 1", c.Delta.ExportedSymbols)
		}
	})

	t.Run("diamond top -> left,right -> leaf counts shared ancestor once", func(t *testing.T) {
		root := initGitRepo(t)
		writeModFile(t, root, "go.mod", "module example.com/diamond\n\ngo 1.26.0\n")
		writeModFile(t, root, "leaf/leaf.go", "package leaf\nfunc L() int { return 1 }\n")
		writeModFile(t, root, "left/left.go", "package left\nimport \"example.com/diamond/leaf\"\nfunc X() int { return leaf.L() }\n")
		writeModFile(t, root, "right/right.go", "package right\nimport \"example.com/diamond/leaf\"\nfunc Y() int { return leaf.L() }\n")
		writeModFile(t, root, "top/top.go", "package top\nimport (\n\t\"example.com/diamond/left\"\n\t\"example.com/diamond/right\"\n)\nfunc T() int { return left.X() + right.Y() }\n")
		base := commitBase(t, root)

		writeModFile(t, root, "leaf/leaf.go", "package leaf\nfunc L() int { return 2 }\n")

		delta := collectDeltaForRepo(t, root, base, nil)
		leaf := indexDeltaByModPkg(t, delta)[".:leaf"]
		if leaf.ImpactRadius == nil {
			t.Fatal("leaf.ImpactRadius is nil")
		}
		if leaf.After.InternalFanIn != 2 {
			t.Errorf("leaf after internal_fan_in=%d, want 2", leaf.After.InternalFanIn)
		}
		assertImpact(t, "leaf.after", leaf.ImpactRadius.After, leaf.After.InternalFanIn, 3, []string{"left", "right"}, false)
	})

	t.Run("synthetic cycle and self-edge terminate and exclude self", func(t *testing.T) {
		root := initGitRepo(t)
		writeModFile(t, root, "go.mod", "module example.com/cycle\n\ngo 1.26.0\n")
		writeModFile(t, root, "a/a.go", "package a\nimport (\n\t\"example.com/cycle/a\"\n\t\"example.com/cycle/b\"\n)\nfunc A() int { return a.A() + b.B() }\n")
		writeModFile(t, root, "b/b.go", "package b\nimport \"example.com/cycle/a\"\nfunc B() int { return a.A() }\n")
		base := commitBase(t, root)

		writeModFile(t, root, "a/a.go", "package a\nimport (\n\t\"example.com/cycle/a\"\n\t\"example.com/cycle/b\"\n)\nfunc A() int { return a.A() + b.B() + 1 }\n")

		delta := collectDeltaForRepo(t, root, base, nil)
		a := indexDeltaByModPkg(t, delta)[".:a"]
		if a.ImpactRadius == nil {
			t.Fatal("a.ImpactRadius is nil")
		}
		if a.After.InternalFanIn != 1 {
			t.Errorf("a after internal_fan_in=%d, want 1 (self excluded)", a.After.InternalFanIn)
		}
		assertImpact(t, "a.after", a.ImpactRadius.After, a.After.InternalFanIn, 1, []string{"b"}, false)
	})
}

func TestImpactRadiusAddedDeletedIsolatedAndJSONSchema(t *testing.T) {
	root := initGitRepo(t)
	writeModFile(t, root, "go.mod", "module example.com/states\n\ngo 1.26.0\n")
	writeModFile(t, root, "gone/gone.go", "package gone\nfunc G() int { return 1 }\n")
	writeModFile(t, root, "goneuser/u.go", "package goneuser\nimport \"example.com/states/gone\"\nfunc U() int { return gone.G() }\n")
	writeModFile(t, root, "gonesuper/s.go", "package gonesuper\nimport \"example.com/states/goneuser\"\nfunc S() int { return goneuser.U() }\n")
	writeModFile(t, root, "solo/solo.go", "package solo\nfunc S() int { return 1 }\n")
	base := commitBase(t, root)

	if err := os.RemoveAll(filepath.Join(root, "gone")); err != nil {
		t.Fatal(err)
	}
	writeModFile(t, root, "solo/solo.go", "package solo\nfunc S() int { return 2 }\n")
	writeModFile(t, root, "fresh/fresh.go", "package fresh\nfunc F() int { return 1 }\n")

	delta := collectDeltaForRepo(t, root, base, nil)
	byKey := indexDeltaByModPkg(t, delta)

	// Canonical ordering by (module, package).
	for i := 1; i < len(delta.Packages); i++ {
		prev, cur := delta.Packages[i-1], delta.Packages[i]
		if prev.Module > cur.Module || (prev.Module == cur.Module && prev.Package > cur.Package) {
			t.Fatalf("Packages not canonically sorted at %d: %s:%s before %s:%s", i, prev.Module, prev.Package, cur.Module, cur.Package)
		}
	}

	gone := byKey[".:gone"]
	if gone.Status != "deleted" || gone.ImpactRadius == nil {
		t.Fatalf("gone=%+v, want deleted with impact_radius", gone)
	}
	if gone.ImpactRadius.After != nil {
		t.Errorf("deleted gone.ImpactRadius.After=%+v, want nil", gone.ImpactRadius.After)
	}
	assertImpact(t, "gone.before", gone.ImpactRadius.Before, gone.Before.InternalFanIn, 2, []string{"goneuser"}, false)

	fresh := byKey[".:fresh"]
	if fresh.Status != "added" || fresh.ImpactRadius == nil {
		t.Fatalf("fresh=%+v, want added with impact_radius", fresh)
	}
	if fresh.ImpactRadius.Before != nil {
		t.Errorf("added fresh.ImpactRadius.Before=%+v, want nil", fresh.ImpactRadius.Before)
	}
	assertImpact(t, "fresh.after", fresh.ImpactRadius.After, fresh.After.InternalFanIn, 0, []string{}, false)

	solo := byKey[".:solo"]
	if solo.ImpactRadius == nil {
		t.Fatal("solo.ImpactRadius is nil")
	}
	assertImpact(t, "solo.before", solo.ImpactRadius.Before, solo.Before.InternalFanIn, 0, []string{}, false)
	assertImpact(t, "solo.after", solo.ImpactRadius.After, solo.After.InternalFanIn, 0, []string{}, false)

	// Verify exact JSON shape: null for absent side, measured zero never omitted, no exported_symbols_delta.
	raw, err := json.Marshal(delta)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "exported_symbols_delta") {
		t.Fatalf("unexpected exported_symbols_delta key in JSON:\n%s", raw)
	}
	var decoded struct {
		Packages []struct {
			Package      string                     `json:"package"`
			ImpactRadius map[string]json.RawMessage `json:"impact_radius"`
		} `json:"packages"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	rawByPkg := map[string]map[string]json.RawMessage{}
	for _, p := range decoded.Packages {
		rawByPkg[p.Package] = p.ImpactRadius
	}
	if string(rawByPkg["fresh"]["before"]) != "null" {
		t.Errorf("fresh before JSON=%s, want null", rawByPkg["fresh"]["before"])
	}
	if string(rawByPkg["gone"]["after"]) != "null" {
		t.Errorf("gone after JSON=%s, want null", rawByPkg["gone"]["after"])
	}
	if got := string(rawByPkg["solo"]["after"]); !strings.Contains(got, `"transitive_importers":0`) ||
		!strings.Contains(got, `"direct_importers":[]`) ||
		!strings.Contains(got, `"direct_importers_truncated":false`) {
		t.Errorf("solo zero JSON unexpected: %s", got)
	}
}

func TestImpactRadiusRenameAndModuleDirectiveRename(t *testing.T) {
	t.Run("package rename keeps before/after ownership", func(t *testing.T) {
		root := initGitRepo(t)
		writeModFile(t, root, "go.mod", "module example.com/ren\n\ngo 1.26.0\n")
		writeModFile(t, root, "oldpkg/x.go", "package oldpkg\nfunc X() int { return 1 }\n")
		writeModFile(t, root, "caller/c.go", "package caller\nimport \"example.com/ren/oldpkg\"\nfunc C() int { return oldpkg.X() }\n")
		base := commitBase(t, root)

		if err := os.MkdirAll(filepath.Join(root, "newpkg"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(filepath.Join(root, "oldpkg", "x.go"), filepath.Join(root, "newpkg", "x.go")); err != nil {
			t.Fatal(err)
		}
		writeModFile(t, root, "newpkg/x.go", "package newpkg\nfunc X() int { return 1 }\n")
		writeModFile(t, root, "caller/c.go", "package caller\nimport \"example.com/ren/newpkg\"\nfunc C() int { return newpkg.X() }\n")

		delta := collectDeltaForRepo(t, root, base, nil)
		byKey := indexDeltaByModPkg(t, delta)
		oldp := byKey[".:oldpkg"]
		if oldp.Status != "deleted" || oldp.ImpactRadius == nil || oldp.ImpactRadius.After != nil {
			t.Fatalf("oldpkg=%+v, want deleted with nil after impact", oldp)
		}
		assertImpact(t, "oldpkg.before", oldp.ImpactRadius.Before, oldp.Before.InternalFanIn, 1, []string{"caller"}, false)

		newp := byKey[".:newpkg"]
		if newp.Status != "added" || newp.ImpactRadius == nil || newp.ImpactRadius.Before != nil {
			t.Fatalf("newpkg=%+v, want added with nil before impact", newp)
		}
		assertImpact(t, "newpkg.after", newp.ImpactRadius.After, newp.After.InternalFanIn, 1, []string{"caller"}, false)
	})

	t.Run("module directive rename uses baseline module path for before graph", func(t *testing.T) {
		root := initGitRepo(t)
		writeModFile(t, root, "go.mod", "module example.com/oldmod\n\ngo 1.26.0\n")
		writeModFile(t, root, "dep/d.go", "package dep\nfunc D() int { return 1 }\n")
		writeModFile(t, root, "use/u.go", "package use\nimport \"example.com/oldmod/dep\"\nfunc U() int { return dep.D() }\n")
		base := commitBase(t, root)

		writeModFile(t, root, "go.mod", "module example.com/newmod\n\ngo 1.26.0\n")
		writeModFile(t, root, "dep/d.go", "package dep\nfunc D() int { return 2 }\n")
		writeModFile(t, root, "use/u.go", "package use\nimport \"example.com/newmod/dep\"\nfunc U() int { return dep.D() }\n")

		delta := collectDeltaForRepo(t, root, base, nil)
		dep := indexDeltaByModPkg(t, delta)[".:dep"]
		if dep.ImpactRadius == nil {
			t.Fatal("dep.ImpactRadius is nil")
		}
		assertImpact(t, "dep.before", dep.ImpactRadius.Before, dep.Before.InternalFanIn, 1, []string{"use"}, false)
		assertImpact(t, "dep.after", dep.ImpactRadius.After, dep.After.InternalFanIn, 1, []string{"use"}, false)
	})
}

func TestImpactRadiusSelectionParityAndModuleBoundaries(t *testing.T) {
	t.Run("tags, GOOS, generated, and test files match metrics selection", func(t *testing.T) {
		otherOS := "linux"
		if runtime.GOOS == "linux" {
			otherOS = "darwin"
		}
		root := initGitRepo(t)
		writeModFile(t, root, "go.mod", "module example.com/sel\n\ngo 1.26.0\n")
		writeModFile(t, root, "target/t.go", "package target\nfunc T() int { return 1 }\n")
		writeModFile(t, root, "always/a.go", "package always\nimport \"example.com/sel/target\"\nfunc A() int { return target.T() }\n")
		writeModFile(t, root, "tagged/g.go", "//go:build extra\n\npackage tagged\nimport \"example.com/sel/target\"\nfunc G() int { return target.T() }\n")
		writeModFile(t, root, "otheros/o.go", fmt.Sprintf("//go:build %s\n\npackage otheros\nimport \"example.com/sel/target\"\nfunc O() int { return target.T() }\n", otherOS))
		writeModFile(t, root, "gen/g.go", "// Code generated by tool. DO NOT EDIT.\n\npackage gen\nimport \"example.com/sel/target\"\nfunc G() int { return target.T() }\n")
		writeModFile(t, root, "onlytest/o_test.go", "package onlytest\nimport (\n\t\"testing\"\n\t\"example.com/sel/target\"\n)\nfunc TestO(t *testing.T) { _ = target.T() }\n")
		writeModFile(t, root, "ext/e.go", "package ext\nimport (\n\t\"fmt\"\n\t\"example.com/external/pkg\"\n)\nfunc E() { fmt.Println(pkg.X()) }\n")
		writeModFile(t, root, "vendor/example.com/v/v.go", "package v\nimport \"example.com/sel/target\"\nfunc V() int { return target.T() }\n")
		writeModFile(t, root, "onlygen/g.go", "// Code generated by tool. DO NOT EDIT.\n\npackage onlygen\nfunc G() int { return 1 }\n")
		base := commitBase(t, root)

		writeModFile(t, root, "target/t.go", "package target\nfunc T() int { return 2 }\n")
		writeModFile(t, root, "onlygen/g.go", "// Code generated by tool. DO NOT EDIT.\n\npackage onlygen\nfunc G() int { return 2 }\n")

		withoutTags := collectDeltaForRepo(t, root, base, nil)
		byKey := indexDeltaByModPkg(t, withoutTags)
		if _, exists := byKey[".:onlygen"]; exists {
			t.Errorf("generated-only package must emit no delta row")
		}
		target := byKey[".:target"]
		assertImpact(t, "withoutTags.target.after", target.ImpactRadius.After, target.After.InternalFanIn, 1, []string{"always"}, false)

		withTags := collectDeltaForRepo(t, root, base, []string{"extra"})
		targetTagged := indexDeltaByModPkg(t, withTags)[".:target"]
		assertImpact(t, "withTags.target.after", targetTagged.ImpactRadius.After, targetTagged.After.InternalFanIn, 2, []string{"always", "tagged"}, false)
	})

	t.Run("same package dir in nested module never crosses module boundary", func(t *testing.T) {
		root := initGitRepo(t)
		writeModFile(t, root, "go.mod", "module example.com/root\n\ngo 1.26.0\n")
		writeModFile(t, root, "internal/shared/s.go", "package shared\nfunc S() int { return 1 }\n")
		writeModFile(t, root, "internal/use/u.go", "package use\nimport (\n\t\"example.com/root/internal/shared\"\n\t\"example.com/sub/internal/shared\"\n)\nfunc U() int { return shared.S() }\n")
		writeModFile(t, root, "sub/go.mod", "module example.com/sub\n\ngo 1.26.0\n\nreplace example.com/root => ..\n")
		writeModFile(t, root, "sub/internal/shared/s.go", "package shared\nfunc S() int { return 2 }\n")
		writeModFile(t, root, "sub/internal/caller/c.go", "package caller\nimport (\n\t\"example.com/root/internal/shared\"\n\t\"example.com/sub/internal/shared\"\n)\nfunc C() int { return shared.S() }\n")
		base := commitBase(t, root)

		writeModFile(t, root, "internal/shared/s.go", "package shared\nfunc S() int { return 10 }\n")
		writeModFile(t, root, "sub/internal/shared/s.go", "package shared\nfunc S() int { return 20 }\n")

		delta := collectDeltaForRepo(t, root, base, nil)
		byKey := indexDeltaByModPkg(t, delta)
		rootShared := byKey[".:internal/shared"]
		subShared := byKey["sub:internal/shared"]
		assertImpact(t, "root.shared.after", rootShared.ImpactRadius.After, rootShared.After.InternalFanIn, 1, []string{"internal/use"}, false)
		assertImpact(t, "sub.shared.after", subShared.ImpactRadius.After, subShared.After.InternalFanIn, 1, []string{"internal/caller"}, false)
	})

	t.Run("deleted nested module respects multi-module off vs on", func(t *testing.T) {
		root := initGitRepo(t)
		writeModFile(t, root, "go.mod", "module example.com/root\n\ngo 1.26.0\n")
		writeModFile(t, root, "root.go", "package root\nfunc R() int { return 1 }\n")
		writeModFile(t, root, "sub/go.mod", "module example.com/sub\n\ngo 1.26.0\n")
		writeModFile(t, root, "sub/core/c.go", "package core\nfunc C() int { return 1 }\n")
		writeModFile(t, root, "sub/api/a.go", "package api\nimport \"example.com/sub/core\"\nfunc A() int { return core.C() }\n")
		base := commitBase(t, root)

		if err := os.RemoveAll(filepath.Join(root, "sub")); err != nil {
			t.Fatal(err)
		}
		changes, err := diff.Compute(context.Background(), root, base)
		if err != nil {
			t.Fatal(err)
		}
		working, err := modules.Discover(root)
		if err != nil {
			t.Fatal(err)
		}
		baselineMods, err := BaselineModules(context.Background(), root, base, root)
		if err != nil {
			t.Fatal(err)
		}

		// multi-module off: inactive deleted nested module excluded.
		offDelta, err := CollectDeltaWithBaseline(context.Background(), root, base, root, working, baselineMods, false, nil, changes)
		if err != nil {
			t.Fatal(err)
		}
		if len(offDelta.Packages) != 0 {
			t.Errorf("multi-module off leaked deleted nested module: %+v", offDelta.Packages)
		}

		// multi-module on/auto: baseline-only deleted module retains baseline impact.
		onDelta, err := CollectDeltaWithBaseline(context.Background(), root, base, root, working, baselineMods, true, nil, changes)
		if err != nil {
			t.Fatal(err)
		}
		core := indexDeltaByModPkg(t, onDelta)["sub:core"]
		if core.Status != "deleted" || core.ImpactRadius == nil || core.ImpactRadius.After != nil {
			t.Fatalf("sub:core=%+v, want deleted with nil after", core)
		}
		assertImpact(t, "sub:core.before", core.ImpactRadius.Before, core.Before.InternalFanIn, 1, []string{"api"}, false)
	})
}

func TestImpactRadiusTruncationAndCueThresholdBoundary(t *testing.T) {
	makeRepoWithNImporters := func(t *testing.T, n int) (string, string) {
		t.Helper()
		root := initGitRepo(t)
		writeModFile(t, root, "go.mod", "module example.com/imp\n\ngo 1.26.0\n")
		writeModFile(t, root, "target/t.go", "package target\nfunc T() int { return 1 }\n")
		for i := 0; i < n; i++ {
			name := fmt.Sprintf("imp%02d", i)
			writeModFile(t, root, name+"/p.go", fmt.Sprintf("package %s\nimport \"example.com/imp/target\"\nfunc F() int { return target.T() }\n", name))
		}
		return root, commitBase(t, root)
	}

	t.Run("10 vs 11 direct importers truncation", func(t *testing.T) {
		root10, base10 := makeRepoWithNImporters(t, ImpactImporterDisplayLimit)
		writeModFile(t, root10, "target/t.go", "package target\nfunc T() int { return 2 }\n")
		d10 := collectDeltaForRepo(t, root10, base10, nil)
		p10 := indexDeltaByModPkg(t, d10)[".:target"]
		var want10 []string
		for i := 0; i < 10; i++ {
			want10 = append(want10, fmt.Sprintf("imp%02d", i))
		}
		sort.Strings(want10)
		assertImpact(t, "10.after", p10.ImpactRadius.After, p10.After.InternalFanIn, 10, want10, false)

		root11, base11 := makeRepoWithNImporters(t, ImpactImporterDisplayLimit+1)
		writeModFile(t, root11, "target/t.go", "package target\nfunc T() int { return 2 }\n")
		d11 := collectDeltaForRepo(t, root11, base11, nil)
		p11 := indexDeltaByModPkg(t, d11)[".:target"]
		if p11.After.InternalFanIn != 11 {
			t.Errorf("11 importers internal_fan_in=%d, want 11 (uncapped)", p11.After.InternalFanIn)
		}
		assertImpact(t, "11.after", p11.ImpactRadius.After, p11.After.InternalFanIn, 11, want10, true)

		root12, base12 := makeRepoWithNImporters(t, ImpactImporterDisplayLimit+2)
		writeModFile(t, root12, "target/t.go", "package target\nfunc T() int { return 2 }\n")
		d12 := collectDeltaForRepo(t, root12, base12, nil)
		p12 := indexDeltaByModPkg(t, d12)[".:target"]
		if p12.After.InternalFanIn != 12 {
			t.Errorf("12 importers internal_fan_in=%d, want 12 (uncapped)", p12.After.InternalFanIn)
		}
		assertImpact(t, "12.after", p12.ImpactRadius.After, p12.After.InternalFanIn, 12, want10, true)
	})

	t.Run("threshold 4 does not fire, 5 fires on modified only", func(t *testing.T) {
		hasCue := func(d *report.DesignMetricsDelta, pkg string) (report.DesignSignal, bool) {
			for _, s := range d.Signals {
				if s.ID == "high-impact-radius" && s.Package == pkg {
					return s, true
				}
			}
			return report.DesignSignal{}, false
		}

		root4, base4 := makeRepoWithNImporters(t, HighImpactRadiusMin-1)
		writeModFile(t, root4, "target/t.go", "package target\nfunc T() int { return 2 }\n")
		d4 := collectDeltaForRepo(t, root4, base4, nil)
		if sig, ok := hasCue(d4, "target"); ok {
			t.Errorf("threshold %d must not fire cue: %+v", HighImpactRadiusMin-1, sig)
		}

		root5, base5 := makeRepoWithNImporters(t, HighImpactRadiusMin)
		writeModFile(t, root5, "target/t.go", "package target\nfunc T() int { return 2 }\n")
		d5 := collectDeltaForRepo(t, root5, base5, nil)
		sig, ok := hasCue(d5, "target")
		if !ok {
			t.Fatalf("threshold %d must fire high-impact-radius on modified package; signals=%+v", HighImpactRadiusMin, d5.Signals)
		}
		low := strings.ToLower(sig.Message)
		for _, want := range []string{"inspect", "stable", "facade"} {
			if !strings.Contains(low, want) {
				t.Errorf("cue message missing %q: %q", want, sig.Message)
			}
		}

		// Deleted package with 5 baseline importers must NOT fire cue (still retains evidence).
		rootDel, baseDel := makeRepoWithNImporters(t, HighImpactRadiusMin)
		if err := os.RemoveAll(filepath.Join(rootDel, "target")); err != nil {
			t.Fatal(err)
		}
		dDel := collectDeltaForRepo(t, rootDel, baseDel, nil)
		if sig, ok := hasCue(dDel, "target"); ok {
			t.Errorf("deleted package must not fire high-impact-radius: %+v", sig)
		}
		pDel := indexDeltaByModPkg(t, dDel)[".:target"]
		if pDel.ImpactRadius == nil || pDel.ImpactRadius.Before == nil || pDel.ImpactRadius.Before.TransitiveImporters != 5 || pDel.ImpactRadius.After != nil {
			t.Errorf("deleted package lost baseline evidence: %+v", pDel.ImpactRadius)
		}

		// Added package with 5 working-tree importers must NOT fire cue (still retains evidence).
		rootAdd := initGitRepo(t)
		writeModFile(t, rootAdd, "go.mod", "module example.com/add5\n\ngo 1.26.0\n")
		writeModFile(t, rootAdd, "anchor.go", "package add5\n")
		baseAdd := commitBase(t, rootAdd)
		writeModFile(t, rootAdd, "target/t.go", "package target\nfunc T() int { return 1 }\n")
		for i := 0; i < HighImpactRadiusMin; i++ {
			name := fmt.Sprintf("u%02d", i)
			writeModFile(t, rootAdd, name+"/u.go", fmt.Sprintf("package %s\nimport \"example.com/add5/target\"\nfunc F() int { return target.T() }\n", name))
		}
		dAdd := collectDeltaForRepo(t, rootAdd, baseAdd, nil)
		if sig, ok := hasCue(dAdd, "target"); ok {
			t.Errorf("added package must not fire high-impact-radius: %+v", sig)
		}
		pAdd := indexDeltaByModPkg(t, dAdd)[".:target"]
		if pAdd.ImpactRadius == nil || pAdd.ImpactRadius.Before != nil || pAdd.ImpactRadius.After == nil || pAdd.ImpactRadius.After.TransitiveImporters != 5 {
			t.Errorf("added package lost after evidence: %+v", pAdd.ImpactRadius)
		}
	})
}

func TestImpactRadiusSpecAndExplainSSOT(t *testing.T) {
	if HighImpactRadiusMin != 5 {
		t.Errorf("HighImpactRadiusMin=%d, want 5", HighImpactRadiusMin)
	}
	if ImpactImporterDisplayLimit != 10 {
		t.Errorf("ImpactImporterDisplayLimit=%d, want 10", ImpactImporterDisplayLimit)
	}

	for _, ms := range MetricSpecs() {
		if ms.JSONField == "impact_radius" {
			t.Errorf("MetricSpecs must reuse internal_fan_in and not add duplicate impact_radius entry")
		}
	}

	foundCue := false
	for _, c := range DeltaCueSpecs() {
		if c.ID == "high-impact-radius" {
			foundCue = true
			combined := strings.ToLower(c.Condition + " " + c.Hint)
			for _, want := range []string{"5", "10", "modified", "stable", "facade"} {
				if !strings.Contains(combined, want) {
					t.Errorf("high-impact-radius spec missing %q: %+v", want, c)
				}
			}
		}
	}
	if !foundCue {
		t.Fatal("DeltaCueSpecs missing high-impact-radius")
	}

	for _, format := range []string{"text", "json", "markdown"} {
		out, err := Explain(format)
		if err != nil {
			t.Fatalf("Explain(%s): %v", format, err)
		}
		if !strings.Contains(out, "high-impact-radius") || !strings.Contains(out, "5") {
			t.Errorf("Explain(%s) missing high-impact-radius or threshold 5:\n%s", format, out)
		}
	}
}
