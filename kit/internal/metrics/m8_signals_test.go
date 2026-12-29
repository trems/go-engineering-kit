package metrics

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/trems/go-engineering-kit/kit/internal/diff"
	"github.com/trems/go-engineering-kit/kit/internal/modules"
	"github.com/trems/go-engineering-kit/kit/internal/report"
)

func TestLogicalLayerDerivation(t *testing.T) {
	cases := map[string]string{
		".":                        "",
		"":                         "",
		"internal":                 "",
		"pkg":                      "",
		"cmd":                      "",
		"internal/domain":          "internal/domain",
		"internal/domain/order":    "internal/domain",
		"pkg/auth/jwt":             "pkg/auth",
		"cmd/server":               "cmd/server",
		"adapters/pg":              "adapters",
		"service/billing/invoicer": "service",
	}
	for input, want := range cases {
		if got := logicalLayer(input); got != want {
			t.Errorf("logicalLayer(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestLayerCyclesDetectedAndAcyclicClean(t *testing.T) {
	// Positive: internal/domain/a -> internal/service/b and internal/service/c -> internal/domain/d.
	// Go allows this because the packages are distinct, even though the layers form a cycle.
	root := t.TempDir()
	writeModFile(t, root, "go.mod", "module example.com/cycle\n\ngo 1.26.0\n")
	writeModFile(t, root, "internal/domain/d/d.go", "package d\nfunc D() int { return 1 }\n")
	writeModFile(t, root, "internal/service/b/b.go", "package b\nfunc B() int { return 2 }\n")
	writeModFile(t, root, "internal/domain/a/a.go", "package a\nimport \"example.com/cycle/internal/service/b\"\nfunc A() int { return b.B() }\n")
	writeModFile(t, root, "internal/service/c/c.go", "package c\nimport \"example.com/cycle/internal/domain/d\"\nfunc C() int { return d.D() }\n")
	// Intra-layer import (must not produce a self-cycle).
	writeModFile(t, root, "internal/domain/e/e.go", "package e\nimport \"example.com/cycle/internal/domain/d\"\nfunc E() int { return d.D() }\n")

	mods := []modules.Module{{
		AbsDir:     root,
		RelDir:     ".",
		ModulePath: "example.com/cycle",
		GoModPath:  filepath.Join(root, "go.mod"),
	}}
	dm, err := Collect(mods, nil)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if len(dm.LayerCycles) != 1 {
		t.Fatalf("expected 1 layer cycle, got %+v", dm.LayerCycles)
	}
	gotCycle := strings.Join(dm.LayerCycles[0].Layers, " -> ")
	if gotCycle != "internal/domain -> internal/service -> internal/domain" {
		t.Errorf("unexpected cycle layers: %q", gotCycle)
	}
	if len(dm.LayerCycles[0].Edges) != 2 {
		t.Errorf("expected 2 sample edges, got %+v", dm.LayerCycles[0].Edges)
	}
	foundSig := false
	for _, s := range dm.Signals {
		if s.ID == "layer-cycle" {
			foundSig = true
			if !strings.Contains(strings.ToLower(s.Message), "inspect") {
				t.Errorf("layer-cycle signal must start with inspect: %q", s.Message)
			}
		}
	}
	if !foundSig {
		t.Errorf("missing layer-cycle signal in %+v", dm.Signals)
	}

	// Positive non-internal layout: adapters/pg -> api/http -> core/model -> adapters/pg (distinct pkgs).
	ns := t.TempDir()
	writeModFile(t, ns, "go.mod", "module example.com/ns\n\ngo 1.26.0\n")
	writeModFile(t, ns, "adapters/leaf/leaf.go", "package leaf\nfunc L() int { return 1 }\n")
	writeModFile(t, ns, "api/leaf/leaf.go", "package leaf\nfunc L() int { return 1 }\n")
	writeModFile(t, ns, "core/leaf/leaf.go", "package leaf\nfunc L() int { return 1 }\n")
	writeModFile(t, ns, "adapters/pg/pg.go", "package pg\nimport \"example.com/ns/api/leaf\"\nfunc P() int { return leaf.L() }\n")
	writeModFile(t, ns, "api/http/http.go", "package http\nimport \"example.com/ns/core/leaf\"\nfunc H() int { return leaf.L() }\n")
	writeModFile(t, ns, "core/model/model.go", "package model\nimport \"example.com/ns/adapters/leaf\"\nfunc M() int { return leaf.L() }\n")

	nsMods := []modules.Module{{
		AbsDir: ns, RelDir: ".", ModulePath: "example.com/ns", GoModPath: filepath.Join(ns, "go.mod"),
	}}
	dmNS, err := Collect(nsMods, nil)
	if err != nil {
		t.Fatalf("Collect nonstandard: %v", err)
	}
	if len(dmNS.LayerCycles) != 1 {
		t.Fatalf("expected 1 nonstandard layer cycle, got %+v", dmNS.LayerCycles)
	}
	if got := strings.Join(dmNS.LayerCycles[0].Layers, " -> "); got != "adapters -> api -> core -> adapters" {
		t.Errorf("unexpected nonstandard cycle: %q", got)
	}

	// Negative: strictly acyclic layers.
	clean := t.TempDir()
	writeModFile(t, clean, "go.mod", "module example.com/clean\n\ngo 1.26.0\n")
	writeModFile(t, clean, "internal/domain/order/order.go", "package order\nfunc ID() int { return 1 }\n")
	writeModFile(t, clean, "internal/service/svc.go", "package service\nimport \"example.com/clean/internal/domain/order\"\nfunc Run() int { return order.ID() }\n")
	writeModFile(t, clean, "cmd/app/main.go", "package main\nimport \"example.com/clean/internal/service\"\nfunc main() { _ = service.Run() }\n")

	dmClean, err := Collect([]modules.Module{{
		AbsDir: clean, RelDir: ".", ModulePath: "example.com/clean", GoModPath: filepath.Join(clean, "go.mod"),
	}}, nil)
	if err != nil {
		t.Fatalf("Collect clean: %v", err)
	}
	if len(dmClean.LayerCycles) != 0 {
		t.Errorf("expected 0 layer cycles for acyclic layout, got %+v", dmClean.LayerCycles)
	}
}

func TestExportedAPIGrowthDistinctFromDepthRatioDrop(t *testing.T) {
	root := t.TempDir()
	runGit(t, root, "init", "-b", "main")
	runGit(t, root, "config", "user.email", "test@example.com")
	runGit(t, root, "config", "user.name", "Test")

	writeModFile(t, root, "go.mod", "module example.com/apigrowth\n\ngo 1.26.0\n")
	// Before: 1 exported symbol, low LOC -> depth_ratio ~ 3.0
	writeModFile(t, root, "internal/api/api.go", "package api\nfunc A0() int { return 0 }\n")
	writeModFile(t, root, "internal/small/small.go", "package small\nfunc S0() int { return 0 }\n")
	runGit(t, root, "add", ".")
	runGit(t, root, "commit", "-m", "base")
	base := runGit(t, root, "rev-parse", "HEAD")

	// After: internal/api adds 5 hefty exported functions so depth_ratio INCREASES (does NOT drop),
	// proving exported-api-growth is distinct from depth-ratio-drop.
	var big strings.Builder
	big.WriteString("package api\n\n")
	for i := 0; i <= ExportedAPIGrowthMinDelta; i++ {
		fmt.Fprintf(&big, "func A%d() int {\n\tx := %d\n\tx += 1\n\tx += 2\n\tx += 3\n\tx += 4\n\treturn x\n}\n\n", i, i)
	}
	writeModFile(t, root, "internal/api/api.go", big.String())

	// internal/small adds only 1 exported symbol (+1 < min threshold): must NOT fire exported-api-growth.
	writeModFile(t, root, "internal/small/small.go", "package small\nfunc S0() int { return 0 }\nfunc S1() int { return 1 }\n")

	// internal/wideadded is a brand-new package starting with >= ExportedAPIAddedMin symbols.
	var added strings.Builder
	added.WriteString("package wideadded\n\n")
	for i := 0; i < ExportedAPIAddedMin; i++ {
		fmt.Fprintf(&added, "func W%d() int { return %d }\n", i, i)
	}
	writeModFile(t, root, "internal/wideadded/wide.go", added.String())

	changes, err := diff.Compute(context.Background(), root, base)
	if err != nil {
		t.Fatalf("diff.Compute: %v", err)
	}
	mods := []modules.Module{{
		AbsDir: root, RelDir: ".", ModulePath: "example.com/apigrowth", GoModPath: filepath.Join(root, "go.mod"),
	}}
	delta, err := CollectDelta(context.Background(), root, base, mods, nil, changes)
	if err != nil {
		t.Fatalf("CollectDelta: %v", err)
	}

	byPkg := map[string]report.PackageMetricsDelta{}
	for _, p := range delta.Packages {
		byPkg[p.Package] = p
	}
	api := byPkg["internal/api"]
	if api.Delta.DepthRatio < 0 {
		t.Fatalf("test setup error: wanted depth_ratio >= 0, got %v", api.Delta.DepthRatio)
	}
	if !strings.Contains(strings.Join(api.Regressions, ";"), "exported_symbols grew") {
		t.Errorf("expected exported_symbols growth regression on internal/api, got %v", api.Regressions)
	}
	if strings.Contains(strings.Join(api.Regressions, ";"), "depth_ratio dropped") {
		t.Errorf("depth_ratio did not drop, should not have depth_ratio regression: %v", api.Regressions)
	}

	small := byPkg["internal/small"]
	if strings.Contains(strings.Join(small.Regressions, ";"), "exported_symbols grew from") {
		t.Errorf("small +1 change must not fire exported-api-growth: %v", small.Regressions)
	}

	sigPkgs := map[string]bool{}
	for _, s := range delta.Signals {
		if s.ID == "exported-api-growth" {
			sigPkgs[s.Package] = true
		}
	}
	if !sigPkgs["internal/api"] || !sigPkgs["internal/wideadded"] || sigPkgs["internal/small"] {
		t.Errorf("unexpected exported-api-growth signal packages: %+v", sigPkgs)
	}
}

func TestTemporalCouplingGitHistoryAndEdgeCases(t *testing.T) {
	// 1. Outside git repo: gracefully empty, zero error.
	nonGit := t.TempDir()
	writeModFile(t, nonGit, "go.mod", "module example.com/nogit\n\ngo 1.26.0\n")
	writeModFile(t, nonGit, "internal/a/a.go", "package a\nfunc A() {}\n")
	dmNoGit, err := CollectAudit(context.Background(), "", []modules.Module{{
		AbsDir: nonGit, RelDir: ".", ModulePath: "example.com/nogit", GoModPath: filepath.Join(nonGit, "go.mod"),
	}}, nil)
	if err != nil {
		t.Fatalf("CollectAudit non-git: %v", err)
	}
	if len(dmNoGit.TemporalCoupling) != 0 {
		t.Errorf("expected 0 temporal coupling outside git, got %+v", dmNoGit.TemporalCoupling)
	}

	// 2. Repo with unborn HEAD (no commits yet): gracefully empty, zero error.
	unborn := t.TempDir()
	runGit(t, unborn, "init", "-b", "main")
	writeModFile(t, unborn, "go.mod", "module example.com/unborn\n\ngo 1.26.0\n")
	writeModFile(t, unborn, "internal/a/a.go", "package a\nfunc A() {}\n")
	dmUnborn, err := CollectAudit(context.Background(), unborn, []modules.Module{{
		AbsDir: unborn, RelDir: ".", ModulePath: "example.com/unborn", GoModPath: filepath.Join(unborn, "go.mod"),
	}}, nil)
	if err != nil {
		t.Fatalf("CollectAudit unborn HEAD: %v", err)
	}
	if len(dmUnborn.TemporalCoupling) != 0 {
		t.Errorf("expected 0 temporal coupling on unborn HEAD, got %+v", dmUnborn.TemporalCoupling)
	}

	// 3. Repo with real co-change history + bulk commit (>20 pkgs) ignored.
	repo := t.TempDir()
	runGit(t, repo, "init", "-b", "main")
	runGit(t, repo, "config", "user.email", "test@example.com")
	runGit(t, repo, "config", "user.name", "Test")

	writeModFile(t, repo, "go.mod", "module example.com/tc\n\ngo 1.26.0\n")
	writeModFile(t, repo, "internal/alpha/a.go", "package alpha\nfunc A() int { return 0 }\n")
	writeModFile(t, repo, "internal/beta/b.go", "package beta\nfunc B() int { return 0 }\n")
	writeModFile(t, repo, "internal/solo/s.go", "package solo\nfunc S() int { return 0 }\n")
	for i := 0; i < TemporalCouplingMaxPkgsPerCommit+2; i++ {
		writeModFile(t, repo, fmt.Sprintf("internal/bulk%02d/x.go", i), fmt.Sprintf("package bulk%02d\nfunc X() int { return 0 }\n", i))
	}
	runGit(t, repo, "add", ".")
	runGit(t, repo, "commit", "-m", "initial bulk commit")

	// 3 commits touching alpha + beta together -> co_changes=3, commits_a=3, commits_b=3, ratio=1.0.
	for i := 1; i <= TemporalCouplingMinCoChanges; i++ {
		writeModFile(t, repo, "internal/alpha/a.go", fmt.Sprintf("package alpha\nfunc A() int { return %d }\n", i))
		writeModFile(t, repo, "internal/beta/b.go", fmt.Sprintf("package beta\nfunc B() int { return %d }\n", i))
		runGit(t, repo, "add", ".")
		runGit(t, repo, "commit", "-m", fmt.Sprintf("pair change %d", i))
	}
	// 3 bulk commits touching >20 packages (must be ignored by TemporalCouplingMaxPkgsPerCommit).
	for c := 1; c <= TemporalCouplingMinCoChanges; c++ {
		for i := 0; i < TemporalCouplingMaxPkgsPerCommit+2; i++ {
			writeModFile(t, repo, fmt.Sprintf("internal/bulk%02d/x.go", i), fmt.Sprintf("package bulk%02d\nfunc X() int { return %d }\n", i, c))
		}
		runGit(t, repo, "add", ".")
		runGit(t, repo, "commit", "-m", fmt.Sprintf("bulk %d", c))
	}

	mods := []modules.Module{{
		AbsDir: repo, RelDir: ".", ModulePath: "example.com/tc", GoModPath: filepath.Join(repo, "go.mod"),
	}}
	dm, err := CollectAudit(context.Background(), repo, mods, nil)
	if err != nil {
		t.Fatalf("CollectAudit repo: %v", err)
	}
	if len(dm.TemporalCoupling) != 1 {
		t.Fatalf("expected exactly 1 coupled pair (bulk commits ignored), got %+v", dm.TemporalCoupling)
	}
	pair := dm.TemporalCoupling[0]
	if pair.PackageA != "internal/alpha" || pair.PackageB != "internal/beta" || pair.CoChanges != 3 || pair.CouplingRatio != 1.0 {
		t.Errorf("unexpected temporal coupling pair: %+v", pair)
	}
	foundSig := false
	for _, s := range dm.Signals {
		if s.ID == "temporal-coupling" {
			foundSig = true
		}
	}
	if !foundSig {
		t.Errorf("missing temporal-coupling signal in %+v", dm.Signals)
	}

	// 4. Shallow clone of repo: must gracefully skip temporal coupling with zero error.
	shallowDir := filepath.Join(t.TempDir(), "shallow")
	runGit(t, t.TempDir(), "clone", "--depth=1", "file://"+repo, shallowDir)
	dmShallow, err := CollectAudit(context.Background(), shallowDir, []modules.Module{{
		AbsDir: shallowDir, RelDir: ".", ModulePath: "example.com/tc", GoModPath: filepath.Join(shallowDir, "go.mod"),
	}}, nil)
	if err != nil {
		t.Fatalf("CollectAudit shallow: %v", err)
	}
	if len(dmShallow.TemporalCoupling) != 0 {
		t.Errorf("expected shallow clone to skip temporal coupling, got %+v", dmShallow.TemporalCoupling)
	}
}

func TestSuppressionsInventoryAndDelta(t *testing.T) {
	root := t.TempDir()
	runGit(t, root, "init", "-b", "main")
	runGit(t, root, "config", "user.email", "test@example.com")
	runGit(t, root, "config", "user.name", "Test")

	writeModFile(t, root, "go.mod", "module example.com/supp\n\ngo 1.26.0\n")
	// Package with 3 suppressions in audit: 1 nolint + 1 archcheck:dto + 1 t.Skip -> triggers suppression-inventory.
	writeModFile(t, root, "internal/debt/debt.go", `package debt

// archcheck:dto wire payload
type Payload struct {
	Name string
}

// Prose mentioning archcheck:dto must not count.
//nolint:errcheck // justified exception
func Run() string {
	return "//nolint:all and t.Skip() in string literal must not count"
}
`)
	writeModFile(t, root, "internal/debt/debt_test.go", `package debt

import "testing"

func TestDebt(t *testing.T) {
	t.Skip("flaky")
}
`)
	// Generated file with suppressions must be skipped completely.
	writeModFile(t, root, "internal/gen/gen.go", `// Code generated by tool. DO NOT EDIT.
package gen

//nolint:all
// archcheck:dto generated
func Gen() {}
`)
	// Non-testing package with a Skip() method must NOT count as TestSkip.
	writeModFile(t, root, "internal/lexer/lexer.go", `package lexer

type Lexer struct{}

func (l *Lexer) Skip() {}
func Use(l *Lexer) { l.Skip() }
`)
	// Clean package for testing diff additions (test-only PR).
	writeModFile(t, root, "internal/clean/clean.go", "package clean\nfunc Ok() int { return 1 }\n")
	writeModFile(t, root, "internal/clean/clean_test.go", "package clean\nimport \"testing\"\nfunc TestOk(t *testing.T) {}\n")

	runGit(t, root, "add", ".")
	runGit(t, root, "commit", "-m", "base")
	base := runGit(t, root, "rev-parse", "HEAD")

	mods := []modules.Module{{
		AbsDir: root, RelDir: ".", ModulePath: "example.com/supp", GoModPath: filepath.Join(root, "go.mod"),
	}}
	dm, err := Collect(mods, nil)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if len(dm.Suppressions) != 1 {
		t.Fatalf("expected only internal/debt in Suppressions, got %+v", dm.Suppressions)
	}
	sc := dm.Suppressions[0]
	if sc.Package != "internal/debt" || sc.Nolint != 1 || sc.ArchcheckDTO != 1 || sc.TestSkip != 1 || sc.Total != 3 {
		t.Errorf("unexpected suppression count: %+v", sc)
	}
	foundInvSig := false
	for _, s := range dm.Signals {
		if s.ID == "suppression-inventory" && s.Package == "internal/debt" {
			foundInvSig = true
		}
	}
	if !foundInvSig {
		t.Errorf("expected suppression-inventory signal for internal/debt, got %+v", dm.Signals)
	}

	// Diff test: add a t.Skipf in internal/clean/clean_test.go (test-only change) and remove a nolint in internal/debt.
	writeModFile(t, root, "internal/clean/clean_test.go", `package clean

import "testing"

func TestOk(t *testing.T) {
	t.Skipf("temporarily skipped: %s", "wip")
}
`)
	writeModFile(t, root, "internal/debt/debt.go", `package debt

// archcheck:dto wire payload
type Payload struct {
	Name string
}

func Run() string { return "clean" }
`)

	changes, err := diff.Compute(context.Background(), root, base)
	if err != nil {
		t.Fatalf("diff.Compute: %v", err)
	}
	delta, err := CollectDelta(context.Background(), root, base, mods, nil, changes)
	if err != nil {
		t.Fatalf("CollectDelta: %v", err)
	}
	if len(delta.SuppressionDeltas) != 1 {
		t.Fatalf("expected 1 suppression delta (internal/clean only; debt decreased), got %+v", delta.SuppressionDeltas)
	}
	sd := delta.SuppressionDeltas[0]
	if sd.Package != "internal/clean" || sd.Before != 0 || sd.After != 1 || sd.Delta != 1 || sd.SkipDelta != 1 {
		t.Errorf("unexpected suppression delta: %+v", sd)
	}
	foundNewSig := false
	for _, s := range delta.Signals {
		if s.ID == "new-suppressions" && s.Package == "internal/clean" {
			foundNewSig = true
		}
	}
	if !foundNewSig {
		t.Errorf("missing new-suppressions signal in %+v", delta.Signals)
	}
}

func TestGoModParseAndDependencyDrift(t *testing.T) {
	parsed := parseGoMod([]byte(`module example.com/demo

go 1.26.0

require gopkg.in/yaml.v3 v3.0.1

require (
	"github.com/pkg/errors" v0.9.1
	golang.org/x/sys v0.20.0 // indirect
	golang.org/x/tools v0.25.0 // direct with note
)

replace example.com/a => ./a

replace (
	example.com/b => ./b
	example.com/c => ./c
)
`))
	if len(parsed.direct) != 3 || parsed.direct["gopkg.in/yaml.v3"] != "v3.0.1" ||
		parsed.direct["github.com/pkg/errors"] != "v0.9.1" || parsed.direct["golang.org/x/tools"] != "v0.25.0" {
		t.Fatalf("unexpected direct deps: %+v", parsed.direct)
	}
	if len(parsed.indirect) != 1 || parsed.indirect["golang.org/x/sys"] != "v0.20.0" {
		t.Fatalf("unexpected indirect deps: %+v", parsed.indirect)
	}
	if parsed.replaces != 3 {
		t.Fatalf("replaces = %d, want 3", parsed.replaces)
	}

	// End-to-end audit + diff dependency drift (go.mod-only PR, zero .go edits).
	root := t.TempDir()
	runGit(t, root, "init", "-b", "main")
	runGit(t, root, "config", "user.email", "test@example.com")
	runGit(t, root, "config", "user.name", "Test")

	writeModFile(t, root, "go.mod", `module example.com/drift

go 1.26.0

require (
	example.com/keep v1.0.0
	example.com/drop v1.2.0
	example.com/bump v1.0.0
	example.com/trans v0.1.0 // indirect
)
`)
	writeModFile(t, root, "main.go", "package main\nfunc main() {}\n")
	runGit(t, root, "add", ".")
	runGit(t, root, "commit", "-m", "base")
	base := runGit(t, root, "rev-parse", "HEAD")

	mods := []modules.Module{{
		AbsDir: root, RelDir: ".", ModulePath: "example.com/drift", GoModPath: filepath.Join(root, "go.mod"),
	}}
	dm, err := Collect(mods, nil)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if len(dm.Dependencies) != 1 || dm.Dependencies[0].Direct != 3 || dm.Dependencies[0].Indirect != 1 {
		t.Fatalf("unexpected audit Dependencies: %+v", dm.Dependencies)
	}

	// Modify go.mod only: drop example.com/drop, bump example.com/bump, add example.com/fresh,
	// and change an indirect dep (indirect change must not fire direct dependency-drift).
	writeModFile(t, root, "go.mod", `module example.com/drift

go 1.26.0

require (
	example.com/keep v1.0.0
	example.com/bump v1.5.0
	example.com/fresh v2.0.0
	example.com/trans v0.2.0 // indirect
)
`)

	changes, err := diff.Compute(context.Background(), root, base)
	if err != nil {
		t.Fatalf("diff.Compute: %v", err)
	}
	delta, err := CollectDelta(context.Background(), root, base, mods, nil, changes)
	if err != nil {
		t.Fatalf("CollectDelta: %v", err)
	}
	if len(delta.DependencyDrift) != 3 {
		t.Fatalf("expected 3 direct dependency changes, got %+v", delta.DependencyDrift)
	}
	got := map[string]report.DependencyChange{}
	for _, dc := range delta.DependencyDrift {
		got[dc.Dependency] = dc
	}
	if got["example.com/fresh"].Status != "added" || got["example.com/fresh"].After != "v2.0.0" {
		t.Errorf("unexpected added dep: %+v", got["example.com/fresh"])
	}
	if got["example.com/drop"].Status != "removed" || got["example.com/drop"].Before != "v1.2.0" {
		t.Errorf("unexpected removed dep: %+v", got["example.com/drop"])
	}
	if got["example.com/bump"].Status != "changed" || got["example.com/bump"].Before != "v1.0.0" || got["example.com/bump"].After != "v1.5.0" {
		t.Errorf("unexpected changed dep: %+v", got["example.com/bump"])
	}
	if _, hasIndirect := got["example.com/trans"]; hasIndirect {
		t.Errorf("indirect dep change must not appear in direct dependency drift: %+v", got)
	}
	driftSigCount := 0
	for _, s := range delta.Signals {
		if s.ID == "dependency-drift" {
			driftSigCount++
		}
	}
	if driftSigCount != 3 {
		t.Errorf("expected 3 dependency-drift signals, got %d in %+v", driftSigCount, delta.Signals)
	}

	// Verify missing go.mod file does not fail CollectModuleDeps.
	missingDir := t.TempDir()
	if err := os.MkdirAll(missingDir, 0o755); err != nil {
		t.Fatal(err)
	}
	depsMissing, err := collectModuleDeps([]modules.Module{{AbsDir: missingDir, RelDir: ".", GoModPath: filepath.Join(missingDir, "go.mod")}})
	if err != nil || len(depsMissing) != 0 {
		t.Errorf("expected empty deps on missing go.mod, got %+v err=%v", depsMissing, err)
	}
}
