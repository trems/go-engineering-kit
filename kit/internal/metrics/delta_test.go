package metrics

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/trems/go-engineering-kit/kit/internal/diff"
	"github.com/trems/go-engineering-kit/kit/internal/modules"
	"github.com/trems/go-engineering-kit/kit/internal/report"
)

func TestCollectSignalsReviewRadar(t *testing.T) {
	root := t.TempDir()
	writeModFile(t, root, "go.mod", "module example.com/radar\n\ngo 1.26.0\n")

	// Shallow API: >= 8 exported symbols, depth_ratio < 15.
	var sb strings.Builder
	sb.WriteString("package shallow\n\n")
	for i := 0; i < ShallowAPIMinExported; i++ {
		fmt.Fprintf(&sb, "func F%d() int { return %d }\n", i, i)
	}
	writeModFile(t, root, "internal/shallow/shallow.go", sb.String())

	// Wide interface: >= WideInterfaceMinMethods explicit methods.
	var ib strings.Builder
	ib.WriteString("package wide\n\ntype Big interface {\n")
	for i := 0; i < WideInterfaceMinMethods; i++ {
		fmt.Fprintf(&ib, "\tM%d()\n", i)
	}
	ib.WriteString("}\n")
	writeModFile(t, root, "internal/wide/wide.go", ib.String())

	// High fan-out: imports >= HighFanOutMin internal leaf packages.
	var fb strings.Builder
	fb.WriteString("package hub\n\nimport (\n")
	for i := 0; i < HighFanOutMin; i++ {
		writeModFile(t, root, fmt.Sprintf("internal/leaf%d/leaf.go", i), fmt.Sprintf("package leaf%d\nfunc V() int { return %d }\n", i, i))
		fmt.Fprintf(&fb, "\t\"example.com/radar/internal/leaf%d\"\n", i)
	}
	fb.WriteString(")\n\nfunc All() int { return ")
	for i := 0; i < HighFanOutMin; i++ {
		if i > 0 {
			fb.WriteString(" + ")
		}
		fmt.Fprintf(&fb, "leaf%d.V()", i)
	}
	fb.WriteString(" }\n")
	writeModFile(t, root, "internal/hub/hub.go", fb.String())

	// Long function: >= LongFunctionMinLines.
	var lb strings.Builder
	lb.WriteString("package longpkg\n\nfunc Huge() int {\n\tx := 0\n")
	for i := 0; i < LongFunctionMinLines; i++ {
		lb.WriteString("\tx++\n")
	}
	lb.WriteString("\treturn x\n}\n")
	writeModFile(t, root, "internal/longpkg/long.go", lb.String())

	mods := []modules.Module{{
		AbsDir:     root,
		RelDir:     ".",
		ModulePath: "example.com/radar",
		GoModPath:  filepath.Join(root, "go.mod"),
	}}
	dm, err := Collect(mods, nil)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	gotIDs := map[string]bool{}
	for _, sig := range dm.Signals {
		gotIDs[sig.ID] = true
		if !strings.Contains(strings.ToLower(sig.Message), "inspect") {
			t.Errorf("signal %s message should frame as 'inspect', got %q", sig.ID, sig.Message)
		}
	}
	for _, want := range []string{"shallow-api", "wide-interface", "high-fan-out", "long-function"} {
		if !gotIDs[want] {
			t.Errorf("missing signal %q in %+v", want, dm.Signals)
		}
	}
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestCollectDeltaGitReadOnlyAndRegressions(t *testing.T) {
	root := t.TempDir()
	runGit(t, root, "init", "-b", "main")
	runGit(t, root, "config", "user.email", "test@example.com")
	runGit(t, root, "config", "user.name", "Test")

	writeModFile(t, root, "go.mod", "module example.com/delta\n\ngo 1.26.0\n")
	writeModFile(t, root, "internal/dep/dep.go", "package dep\nfunc D() int { return 1 }\n")
	writeModFile(t, root, "internal/core/core.go", `package core

// Run does substantial work behind one exported symbol.
func Run() int {
	a := 1
	b := 2
	c := 3
	d := 4
	e := 5
	return a + b + c + d + e
}

type Reader interface {
	Read()
}
`)
	writeModFile(t, root, "internal/gone/gone.go", "package gone\nfunc Bye() {}\n")
	runGit(t, root, "add", ".")
	runGit(t, root, "commit", "-m", "base")
	base := runGit(t, root, "rev-parse", "HEAD")

	// Modify internal/core: add exported symbol (depth drops), add dep import (fan-out up),
	// widen Reader interface (max_iface up), plus add internal/fresh, delete internal/gone.
	writeModFile(t, root, "internal/core/core.go", `package core

import "example.com/delta/internal/dep"

func Run() int { return dep.D() }
func Extra1() int { return 1 }
func Extra2() int { return 2 }

type Reader interface {
	Read()
	Write()
}
`)
	writeModFile(t, root, "internal/fresh/fresh.go", "package fresh\nfunc New() int { return 1 }\n")
	if err := os.RemoveAll(filepath.Join(root, "internal", "gone")); err != nil {
		t.Fatal(err)
	}

	changes, err := diff.Compute(context.Background(), root, base)
	if err != nil {
		t.Fatalf("diff.Compute: %v", err)
	}
	mods := []modules.Module{{
		AbsDir:     root,
		RelDir:     ".",
		ModulePath: "example.com/delta",
		GoModPath:  filepath.Join(root, "go.mod"),
	}}
	delta, err := CollectDelta(context.Background(), root, base, mods, nil, changes)
	if err != nil {
		t.Fatalf("CollectDelta: %v", err)
	}

	byPkg := map[string]report.PackageMetricsDelta{}
	for _, p := range delta.Packages {
		byPkg[p.Package] = p
	}
	core, ok := byPkg["internal/core"]
	if !ok {
		t.Fatalf("missing internal/core delta: %+v", delta.Packages)
	}
	if core.Status != "modified" {
		t.Errorf("core.Status = %q, want modified", core.Status)
	}
	if core.Delta.ExportedSymbols <= 0 {
		t.Errorf("core.Delta.ExportedSymbols = %d, want >0", core.Delta.ExportedSymbols)
	}
	if core.Delta.DepthRatio >= 0 {
		t.Errorf("core.Delta.DepthRatio = %v, want <0", core.Delta.DepthRatio)
	}
	if core.Delta.InternalFanOut != 1 {
		t.Errorf("core.Delta.InternalFanOut = %d, want 1", core.Delta.InternalFanOut)
	}
	if core.Delta.MaxInterfaceMethods != 1 {
		t.Errorf("core.Delta.MaxInterfaceMethods = %d, want 1", core.Delta.MaxInterfaceMethods)
	}
	if len(core.Regressions) < 3 {
		t.Errorf("expected depth/fan-out/max-iface regressions on core, got %v", core.Regressions)
	}
	if fresh, ok := byPkg["internal/fresh"]; !ok || fresh.Status != "added" {
		t.Errorf("expected added internal/fresh, got %+v (ok=%v)", fresh, ok)
	}
	if gone, ok := byPkg["internal/gone"]; !ok || gone.Status != "deleted" {
		t.Errorf("expected deleted internal/gone, got %+v (ok=%v)", gone, ok)
	}
	if _, untouched := byPkg["internal/dep"]; untouched {
		t.Errorf("untouched package internal/dep must not appear in PR delta")
	}
}
