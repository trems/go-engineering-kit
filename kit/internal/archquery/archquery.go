// Package archquery answers read-only pre-edit policy questions about one Go
// source file: `gek arch-query explain` renders the applicable archcheck
// contract context, and `gek arch-query propose` evaluates one prospective
// import edge with the same evaluator the [ARCH004] analyzer uses. Both are
// configuration-only queries: no writes, no builds, no network, and no git
// history or base-revision dependency — the only external command ever run
// is an optional git rev-parse --show-toplevel boundary probe during
// project-config discovery (with git absent, discovery falls back to the
// nearest go.mod ancestor).
package archquery

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/trems/go-engineering-kit/archcheck"
	"github.com/trems/go-engineering-kit/kit/internal/modules"
	"github.com/trems/go-engineering-kit/kit/internal/projectcfg"
	"github.com/trems/go-engineering-kit/kit/internal/severity"
)

// Options carries the caller's CLI inputs for one arch-query invocation.
// Presence flags distinguish explicit (possibly empty) flag values from
// defaults so projectcfg precedence stays exact.
type Options struct {
	Dir                string
	GekConfig          string
	GekConfigSet       bool
	ArchcheckConfig    string
	ArchcheckConfigSet bool
	MultiModule        string
	MultiModuleSet     bool
	SeverityConfig     string
	SeverityConfigSet  bool
	RuleSeverity       []string
}

// Result is the rendered text of one action plus its exit code (0 allowed /
// informational, 1 denied). Every validation or config failure returns an
// error instead; the CLI prints it and exits 2.
type Result struct {
	Text string
	Code int
}

// query is everything the actions need after a successful resolution.
type query struct {
	root     string
	dirArg   string
	mod      modules.Module
	cfgDisp  string // archcheck config path as displayed (root-relative when possible)
	gekDisp  string // project config path as displayed, "none (…)" when absent
	contract archcheck.Contract
	eval     *archcheck.BoundaryEvaluator
	engine   *severity.Engine
	src      sourceInfo
}

// resolve runs the shared pipeline: directory, project config (optional
// auto-discovered gek.yaml), module discovery and activity, source-path
// validation and classification, archcheck policy resolution, and the
// severity engine. Any failure is a fail-closed exit-2 error.
func resolve(ctx context.Context, opts Options, relSource string) (*query, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dirArg := opts.Dir
	if dirArg == "" {
		dirArg = "."
	}
	absDir, err := filepath.Abs(dirArg)
	if err != nil {
		return nil, err
	}
	root := modules.EvalSymlinks(absDir)
	if fi, statErr := os.Stat(root); statErr != nil || !fi.IsDir() {
		return nil, fmt.Errorf("directory not found: %s", dirArg)
	}
	// Project config: explicit --gek-config must exist; auto-discovered
	// gek.yaml is optional for these read-only queries.
	sel, err := projectcfg.Discover(ctx, dirArg, opts.GekConfig, opts.GekConfigSet)
	if err != nil {
		return nil, err
	}
	gek, err := projectcfg.Resolve(sel, projectcfg.Input{
		MultiModule:    opts.MultiModule,
		SeverityConfig: opts.SeverityConfig,
		Set: projectcfg.Presence{
			MultiModule:    opts.MultiModuleSet,
			SeverityConfig: opts.SeverityConfigSet,
		},
	})
	if err != nil {
		return nil, err
	}
	mods, err := modules.Discover(root)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	src, err := locateSource(root, relSource)
	if err != nil {
		return nil, err
	}
	mod := modules.ForFile(mods, root, src.abs)
	if mod == nil {
		return nil, fmt.Errorf("source %s is not owned by any module discovered under %s", src.rel, dirArg)
	}
	multi := gek.MultiModule
	if multi == "" {
		multi = "auto"
	}
	if multi == "off" && modules.EvalSymlinks(mod.AbsDir) != root {
		return nil, fmt.Errorf(
			"source %s is owned by module %s (%s), which is not active under --multi-module off: only the root module at %s is active",
			src.rel, mod.ModulePath, mod.RelDir, dirArg)
	}
	cfgPath := opts.ArchcheckConfig
	if opts.ArchcheckConfigSet && strings.TrimSpace(cfgPath) == "" {
		return nil, errors.New("--archcheck-config must not be empty (omit the flag to auto-discover per owning module)")
	}
	if cfgPath == "" {
		cfgPath = modules.ResolveArchcheckConfig(filepath.Dir(src.abs), mod.AbsDir)
	}
	if cfgPath == "" {
		return nil, fmt.Errorf(
			"no archcheck policy found for %s (searched from %s up to module root %s): create archcheck.yaml at the module root or pass --archcheck-config",
			src.rel, filepath.Dir(src.rel), mod.RelDir)
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		return nil, err
	}
	contract, err := archcheck.ParseContract(data)
	if err != nil {
		return nil, fmt.Errorf("invalid archcheck config %s: %w", displayPath(root, cfgPath), err)
	}
	eval, err := archcheck.ParseBoundaryEvaluator(data)
	if err != nil {
		return nil, fmt.Errorf("invalid archcheck config %s: %w", displayPath(root, cfgPath), err)
	}
	engine, err := severity.New(cfgPath, gek.SeverityConfig, opts.RuleSeverity)
	if err != nil {
		return nil, err
	}
	if err := classifySource(&src, *mod, contract); err != nil {
		return nil, err
	}
	return &query{
		root:     root,
		dirArg:   dirArg,
		mod:      *mod,
		cfgDisp:  displayPath(root, cfgPath),
		gekDisp:  projectDisplay(root, sel),
		contract: contract,
		eval:     eval,
		engine:   engine,
		src:      src,
	}, nil
}

// displayPath renders path relative to root when it lives below it, else
// verbatim (explicit flags may point outside --dir).
func displayPath(root, path string) string {
	return displayRel(root, path)
}

// projectDisplay renders the resolved project config provenance.
func projectDisplay(root string, sel projectcfg.Selection) string {
	if sel.Path == "" {
		return "none (no auto-discovered gek.yaml; project defaults are optional for arch-query)"
	}
	note := "auto-discovered"
	if sel.FromFlag {
		note = "explicit --gek-config"
	}
	return displayPath(root, sel.Path) + " (" + note + ")"
}
