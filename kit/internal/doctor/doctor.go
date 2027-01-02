// Package doctor implements `gek doctor`: read-only diagnostics for a repo's
// effective configs, tooling, module coverage and build tags. It shares the
// runner resolvers, so it never discovers CWD profiles/ or bin/archcheck.
package doctor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	kitassets "github.com/trems/go-engineering-kit"
	"github.com/trems/go-engineering-kit/archcheck"
	"github.com/trems/go-engineering-kit/kit/internal/modules"
	"github.com/trems/go-engineering-kit/kit/internal/mutate"
	"github.com/trems/go-engineering-kit/kit/internal/projectcfg"
	"github.com/trems/go-engineering-kit/kit/internal/runner"
	"github.com/trems/go-engineering-kit/kit/internal/version"
	"gopkg.in/yaml.v3"
)

// Options configures a diagnostic run.
type Options struct {
	Dir             string // default "."
	Profile         string // minimal | standard | strict (default "standard")
	Config          string
	ArchcheckConfig string
	ArchcheckBin    string
	KitRoot         string
	Tags            string
	MultiModule     string // auto | on | off (default "auto")
	Format          string // text | json | markdown (default "text")
	Env             []string
	GekConfig       string
	GekConfigSet    bool
	Set             projectcfg.Presence
}

// Tool is one external tool diagnostic.
type Tool struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	Version  string `json:"version,omitempty"`
	Source   string `json:"source,omitempty"`
	Required bool   `json:"required"`
	Found    bool   `json:"found"`
}

// ModuleReport is the effective-config view of one active module.
type ModuleReport struct {
	RelDir         string `json:"module"`
	ModulePath     string `json:"path"`
	GolangciConfig string `json:"golangci_config"`
	GolangciSource string `json:"golangci_source"`
	ArchcheckConf  string `json:"archcheck_config,omitempty"`
}

// GoWorkReport describes go.work coverage gaps.
type GoWorkReport struct {
	Path    string   `json:"path"`
	Missing []string `json:"missing,omitempty"`
	Invalid []string `json:"invalid,omitempty"`
}

// ProjectConfigValues are the resolved effective values contributed by the
// project config layer.
type ProjectConfigValues struct {
	Profile        string   `json:"profile"`
	Tags           []string `json:"tags"`
	MultiModule    string   `json:"multi_module"`
	SeverityConfig string   `json:"severity_config"`
	FailOnAdvisory bool     `json:"fail_on_advisory"`
	FailOnGate     bool     `json:"fail_on_gate"`
	CleanPackages  []string `json:"clean_packages"`
}

// ProjectConfigReport reports the discovered gek.yaml and the provenance of
// every resolved field.
type ProjectConfigReport struct {
	Path    string              `json:"path"`
	Sources map[string]string   `json:"sources"`
	Values  ProjectConfigValues `json:"values"`
}

// Report is the full doctor diagnostic (also the JSON document).
type Report struct {
	Dir           string               `json:"dir"`
	Profile       string               `json:"profile"`
	MultiModule   string               `json:"multi_module"`
	Tags          []string             `json:"tags,omitempty"`
	TagSource     string               `json:"tag_source"`
	ProjectConfig *ProjectConfigReport `json:"project_config"`
	CgoEnabled    string               `json:"cgo_enabled,omitempty"`
	RaceNote      string               `json:"race_note,omitempty"`
	Tools         []Tool               `json:"tools"`
	Modules       []ModuleReport       `json:"modules"`
	Discovered    int                  `json:"discovered_modules"`
	Active        int                  `json:"active_modules"`
	GoWork        *GoWorkReport        `json:"go_work,omitempty"`
	Orphans       []string             `json:"orphan_go_files,omitempty"`
	Problems      []string             `json:"problems,omitempty"`
	Warnings      []string             `json:"warnings,omitempty"`
}

// Run collects diagnostics and returns the rendered report, the process
// exit code (0 healthy or warnings-only, 1 any problem — missing tool,
// invalid config, failed verify or incomplete coverage — and 2 invalid
// input or cancellation), and an error for the exit-2 cases.
func Run(ctx context.Context, opts Options) (string, int, error) {
	if err := ctx.Err(); err != nil {
		return "", 2, err
	}
	rep, problems, warnings, err := diagnose(ctx, opts)
	if err != nil {
		return "", 2, err
	}
	// Cancellation during the probes must not render as a healthy report.
	if err := ctx.Err(); err != nil {
		return "", 2, err
	}
	if len(problems) > 0 {
		rep.Problems = problems
	}
	rep.Warnings = sortedUnique(warnings)
	out, err := render(opts.Format, *rep)
	if err != nil {
		return "", 2, err
	}
	code := 0
	if len(problems) > 0 {
		code = 1
	}
	return out, code, nil
}

// validateOptions fills documented defaults and fails closed on invalid
// enum flags, paths, and directories.
func validateOptions(opts *Options) error {
	if opts.Dir == "" {
		opts.Dir = "."
	}
	if opts.Format == "" {
		opts.Format = "text"
	}
	switch opts.Format {
	case "text", "json", "markdown":
	default:
		return fmt.Errorf("invalid --format %q (want text, json or markdown)", opts.Format)
	}
	// profile/multi-module defaults and enum validation happen in
	// projectcfg.Resolve, which also distinguishes explicit empty flags.
	dir, err := filepath.Abs(opts.Dir)
	if err != nil {
		return err
	}
	if fi, statErr := os.Stat(dir); statErr != nil || !fi.IsDir() {
		return fmt.Errorf("directory not found: %s", opts.Dir)
	}
	opts.Dir = dir
	if opts.KitRoot != "" {
		if fi, statErr := os.Stat(opts.KitRoot); statErr != nil || !fi.IsDir() {
			return fmt.Errorf("kit root not found: %s", opts.KitRoot)
		}
	}
	for _, item := range []struct{ path, what string }{
		{opts.Config, "golangci-lint config"},
		{opts.ArchcheckConfig, "archcheck config"},
	} {
		if item.path == "" {
			continue
		}
		if fi, statErr := os.Stat(item.path); statErr != nil || fi.IsDir() {
			return fmt.Errorf("%s not found: %s", item.what, item.path)
		}
	}
	if opts.ArchcheckBin != "" {
		if fi, statErr := os.Stat(opts.ArchcheckBin); statErr != nil || fi.IsDir() || fi.Mode()&0o111 == 0 {
			return fmt.Errorf("archcheck binary not executable: %s", opts.ArchcheckBin)
		}
	}
	return nil
}

// diagnose collects the full report; error is reserved for exit-2 failures.
func diagnose(ctx context.Context, opts Options) (*Report, []string, []string, error) {
	if err := validateOptions(&opts); err != nil {
		return nil, nil, nil, err
	}
	env := opts.Env
	if env == nil {
		env = os.Environ()
	}
	// Project config resolves before anything else: a broken gek.yaml must
	// fail closed (exit 2) and its values feed every reported default.
	sel, err := projectcfg.Discover(ctx, opts.Dir, opts.GekConfig, opts.GekConfigSet)
	if err != nil {
		return nil, nil, nil, err
	}
	res, err := projectcfg.Resolve(sel, projectcfg.Input{
		Profile:        opts.Profile,
		Tags:           opts.Tags,
		MultiModule:    opts.MultiModule,
		SeverityConfig: "",
		Env:            env,
		Set:            opts.Set,
	})
	if err != nil {
		return nil, nil, nil, err
	}
	opts.Profile = res.Profile
	opts.MultiModule = res.MultiModule
	dir := opts.Dir
	rep := &Report{
		Dir:         dir,
		Profile:     opts.Profile,
		MultiModule: opts.MultiModule,
		ProjectConfig: &ProjectConfigReport{
			Path: orNonePath(sel.Path),
			Sources: map[string]string{
				"profile":          res.ProfileSource,
				"tags":             res.TagSource,
				"multi_module":     res.MultiSource,
				"severity_config":  res.SeveritySource,
				"fail_on_advisory": res.AdvisorySource,
				"fail_on_gate":     res.GateSource,
				"clean_packages":   res.CleanPackagesSource,
			},
			Values: ProjectConfigValues{
				Profile:        res.Profile,
				Tags:           nonNilStrings(res.Tags),
				MultiModule:    res.MultiModule,
				SeverityConfig: res.SeverityConfig,
				FailOnAdvisory: res.FailOnAdvisory,
				FailOnGate:     res.FailOnGate,
				CleanPackages:  nonNilStrings(res.CleanPackages),
			},
		},
		Tools:   make([]Tool, 0, 4),
		Modules: make([]ModuleReport, 0),
	}
	active, problems, err := diagnoseModules(opts, rep)
	if err != nil {
		return nil, nil, nil, err
	}
	archcheckRequired, err := diagnoseConfigs(opts, dir, active, rep)
	if err != nil {
		return nil, nil, nil, err
	}
	warnings, err := diagnoseTools(ctx, opts, env, dir, archcheckRequired, rep, &problems)
	if err != nil {
		return nil, nil, nil, err
	}
	selWarnings, err := diagnoseSelectors(ctx, opts, dir, sel, res, active, rep)
	if err != nil {
		return nil, nil, nil, err
	}
	warnings = append(warnings, selWarnings...)
	rep.Tags, rep.TagSource = res.Tags, res.TagSource
	// CGO is not a problem: requirements depend on platform and packages
	// (e.g. Go 1.27+ darwin/arm64 supports -race with CGO_ENABLED=0, whereas
	// Linux requires CGO_ENABLED=1; packages importing "C" always need CGO).
	switch envLookup(env, "CGO_ENABLED") {
	case "0":
		rep.CgoEnabled = "0"
		rep.RaceNote = "CGO_ENABLED=0 — 'gek verify'/'test-race' may require CGO_ENABLED=1 and a C compiler depending on platform and packages (e.g. Linux); 'gek check'/'diff' also depend on package CGO needs"
	case "1":
		rep.CgoEnabled = "1"
	}
	return rep, problems, warnings, nil
}

// diagnoseModules discovers modules, selects the active set and checks
// go.work/orphan coverage (skipped entirely for --multi-module off).
func diagnoseModules(opts Options, rep *Report) ([]modules.Module, []string, error) {
	all, err := modules.Discover(opts.Dir)
	if err != nil {
		return nil, nil, err
	}
	rep.Discovered = len(all)
	var problems []string
	var active []modules.Module
	switch opts.MultiModule {
	case "off":
		gomod := filepath.Join(opts.Dir, "go.mod")
		if mp, mpErr := modules.ReadModulePath(gomod); mpErr == nil {
			active = []modules.Module{{AbsDir: opts.Dir, RelDir: ".", ModulePath: mp, GoModPath: gomod}}
		} else {
			problems = append(problems, fmt.Sprintf("no go.mod in %s (--multi-module off needs a root module)", opts.Dir))
		}
	default:
		active = all
		if len(active) == 0 {
			problems = append(problems, fmt.Sprintf("no Go modules found under %s", opts.Dir))
		}
	}
	rep.Active = len(active)
	// --multi-module off explicitly opts out of multi-module coverage.
	if opts.MultiModule == "off" || len(all) == 0 {
		return active, problems, nil
	}
	goWorkPath, missing, invalid, covErr := modules.CheckGoWorkCoverage(opts.Dir, all)
	if covErr != nil {
		return nil, nil, covErr
	}
	if goWorkPath != "" {
		rep.GoWork = &GoWorkReport{Path: goWorkPath, Missing: missing, Invalid: invalid}
		if len(missing) > 0 {
			problems = append(problems, fmt.Sprintf("go.work %s is missing use entries for %s", goWorkPath, strings.Join(missing, ", ")))
		}
		if len(invalid) > 0 {
			problems = append(problems, fmt.Sprintf("go.work %s has invalid use entries: %s", goWorkPath, strings.Join(invalid, ", ")))
		}
	}
	orphans, orphanErr := modules.FindOrphanGoFiles(opts.Dir, active)
	if orphanErr != nil {
		return nil, nil, orphanErr
	}
	// Symlinked .go entries are never inventoried (they may point outside the
	// selected roots); they must not fail module coverage either.
	orphans = regularOrphans(opts.Dir, orphans)
	if len(orphans) > 0 {
		rep.Orphans = orphans
		problems = append(problems, fmt.Sprintf("go files outside every discovered module under %s: %s", opts.Dir, strings.Join(orphans, ", ")))
	}
	return active, problems, nil
}

// regularOrphans drops orphan entries that are symlinks: a symlinked .go
// file physically inside the tree resolves (ForFile) to its target and would
// be misreported as outside every module, although structural checks ignore
// symlinks on purpose. Lstat errors keep the entry (fail-visible).
func regularOrphans(root string, orphans []string) []string {
	absRoot := modules.EvalSymlinks(root)
	regular := orphans[:0]
	for _, rel := range orphans {
		if fi, err := os.Lstat(filepath.Join(absRoot, filepath.FromSlash(rel))); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			continue
		}
		regular = append(regular, rel)
	}
	return regular
}

// diagnoseConfigs resolves the effective configs per active module and
// reports whether the archcheck binary is required.
func diagnoseConfigs(opts Options, dir string, active []modules.Module, rep *Report) (bool, error) {
	archcheckRequired := opts.ArchcheckConfig != ""
	for _, m := range active {
		mr := ModuleReport{RelDir: m.RelDir, ModulePath: m.ModulePath}
		cfg, source, err := runner.ResolveEffectiveGolangciConfig(m.AbsDir, dir, opts.Profile, opts.Config, opts.KitRoot)
		if err != nil {
			return false, err
		}
		mr.GolangciConfig, mr.GolangciSource = cfg, source
		if opts.ArchcheckConfig != "" {
			mr.ArchcheckConf = opts.ArchcheckConfig
		} else {
			mr.ArchcheckConf = modules.ResolveArchcheckConfig(m.AbsDir, dir)
		}
		if mr.ArchcheckConf != "" {
			archcheckRequired = true
		}
		rep.Modules = append(rep.Modules, mr)
	}
	return archcheckRequired, nil
}

// diagnoseTools probes go, golangci-lint, archcheck and git, appending a
// problem for every required tool that is missing. Every lookup and probe is
// bound to env: nothing resolves or executes via the process PATH. It then
// verifies the effective configs and checks toolchain drift, returning the
// collected warnings; error is reserved for cancellation (exit 2).
func diagnoseTools(ctx context.Context, opts Options, env []string, dir string, archcheckRequired bool, rep *Report, problems *[]string) ([]string, error) {
	execer := runner.OSExecutor{}
	probeVersion := func(path string, args ...string) string {
		if path == "" {
			return "" // not in env's PATH: never probe a different binary
		}
		res := execer.Run(ctx, dir, env, path, args...)
		if res.Err != nil || res.ExitCode != 0 {
			return ""
		}
		return strings.TrimSpace(strings.SplitN(string(res.Stdout), "\n", 2)[0])
	}
	goPath := lookPath(env, "go")
	goBanner := probeVersion(goPath, "version")
	rep.Tools = append(rep.Tools, toolInfo("go", goPath, true, "", goBanner))
	glPath := lookPath(env, "golangci-lint")
	glBanner := probeVersion(glPath, "version")
	rep.Tools = append(rep.Tools, toolInfo("golangci-lint", glPath, true, "", glBanner))

	var ac Tool
	if opts.ArchcheckBin != "" {
		ac = toolInfo("archcheck", opts.ArchcheckBin, archcheckRequired, "flag", probeVersion(opts.ArchcheckBin, "-version"))
	} else {
		ac = Tool{
			Name:     "archcheck",
			Path:     "gek archcheck",
			Source:   "built-in",
			Required: archcheckRequired,
			Found:    true,
			Version:  version.Current().Version,
		}
	}
	rep.Tools = append(rep.Tools, ac)

	gitPath := lookPath(env, "git")
	git := toolInfo("git", gitPath, false, "", "")
	if gitPath != "" {
		res := execer.Run(ctx, dir, env, gitPath, "rev-parse", "--is-inside-work-tree")
		git.Version = fmt.Sprintf("inside work tree: %v", res.ExitCode == 0 && strings.TrimSpace(string(res.Stdout)) == "true")
	}
	rep.Tools = append(rep.Tools, git)

	// Gremlins is opt-in (`gek mutate`): optional tool, warnings only — an
	// absent or wrong-version binary must never fail doctor.
	gp := mutate.ProbeGremlins(ctx, env, "", execer)
	rep.Tools = append(rep.Tools, Tool{
		Name: "gremlins", Path: gp.Path, Required: false,
		Found: gp.Found, Version: gp.Version,
	})

	for _, tl := range rep.Tools {
		if tl.Required && !tl.Found {
			*problems = append(*problems, fmt.Sprintf("required tool %s not found", tl.Name))
		}
	}
	var warnings []string
	if gp.Found && !gp.Supported {
		warnings = append(warnings, fmt.Sprintf(
			"optional tool gremlins %s is not the pinned %s — `gek mutate` will refuse to run; install with %s",
			gp.Path, mutate.PinnedGremlinsVersion, mutate.GremlinsInstallHint))
	}
	warnings = append(warnings, driftWarnings(goPath != "", goBanner, glPath != "", glBanner)...)
	cfgWarnings, err := verifyEffectiveConfigs(ctx, opts, env, dir, glPath, rep, problems)
	if err != nil {
		return nil, err
	}
	return append(warnings, cfgWarnings...), nil
}

// driftWarnings compares the detected tool versions against the verified
// versions from kit/internal/version; any mismatch (or unparseable banner
// from an installed tool) warns but never fails the run. Missing tools stay
// problems only — no duplicate drift warning.
func driftWarnings(goFound bool, goBanner string, glFound bool, glBanner string) []string {
	var warnings []string
	if goFound {
		if detected, ok := parseGoBannerVersion(goBanner); ok {
			if detected != version.SupportedGo {
				warnings = append(warnings, fmt.Sprintf(
					"toolchain drift: detected go %s, but the verified version is go%s — set 'toolchain go%s' in go.mod or install the matching Go toolchain",
					detected, version.SupportedGo, version.SupportedGo))
			}
		} else {
			warnings = append(warnings, fmt.Sprintf(
				"could not parse go version banner %q; the verified version is go%s", goBanner, version.SupportedGo))
		}
	}
	if glFound {
		if detected, ok := parseGolangciBannerVersion(glBanner); ok {
			if detected != version.SupportedGolangciLint {
				warnings = append(warnings, fmt.Sprintf(
					"toolchain drift: detected golangci-lint %s, but the verified version is %s — pin golangci-lint to the supported version",
					detected, version.SupportedGolangciLint))
			}
		} else {
			warnings = append(warnings, fmt.Sprintf(
				"could not parse golangci-lint version banner %q; the verified version is %s", glBanner, version.SupportedGolangciLint))
		}
	}
	return warnings
}

// bannerVersionPattern matches strict version tokens: digits separated by
// single dots with an optional prerelease (rc/beta/alpha) or build suffix.
var bannerVersionPattern = regexp.MustCompile(`^\d+(\.\d+)+((rc|beta|alpha)[0-9A-Za-z.-]*|[+-][0-9A-Za-z.:-]+)?$`)

// parseGoBannerVersion extracts the version token after "go version go"
// (no leading-v form: "go version gov1.2" is unparseable).
func parseGoBannerVersion(banner string) (string, bool) {
	rest, ok := strings.CutPrefix(banner, "go version go")
	if !ok {
		return "", false
	}
	return bannerVersionToken(rest)
}

// parseGolangciBannerVersion extracts the version token after
// "golangci-lint has version " (stripping an optional leading v), never the
// "built with goX.Y.Z" suffix.
func parseGolangciBannerVersion(banner string) (string, bool) {
	rest, ok := strings.CutPrefix(banner, "golangci-lint has version ")
	if !ok {
		return "", false
	}
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return "", false
	}
	return bannerVersionToken(strings.TrimPrefix(fields[0], "v"))
}

// bannerVersionToken takes the first whitespace-delimited token, trims
// trailing ",;" punctuation, and accepts it only when it fully matches the
// strict version pattern; prerelease and build suffixes are kept so they
// compare as drift against the verified version.
func bannerVersionToken(rest string) (string, bool) {
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return "", false
	}
	tok := strings.TrimRight(fields[0], ",;")
	return tok, bannerVersionPattern.MatchString(tok)
}

// effectiveConfig groups one distinct effective golangci config with the
// active modules that resolve to it.
type effectiveConfig struct {
	source  string   // display path or embedded:<profile> sentinel
	modules []string // RelDir attribution
}

// verifyEffectiveConfigs validates every distinct effective golangci config
// (config verify + risky-setting audit) and every distinct effective
// archcheck config (strict parse), attributed to the modules using them.
// Embedded profiles are materialized to a temp file for config verify and the
// temp path is replaced by the logical sentinel in all output. error is
// reserved for cancellation (exit 2).
func verifyEffectiveConfigs(ctx context.Context, opts Options, env []string, dir, glPath string, rep *Report, problems *[]string) ([]string, error) {
	golangci, archCfgs := collectEffectiveConfigs(opts, rep)

	var warnings []string
	execer := runner.OSExecutor{}
	for _, key := range sortedKeys(golangci) {
		w, err := verifyGolangciConfig(ctx, execer, env, dir, glPath, golangci[key], problems)
		if err != nil {
			return nil, err
		}
		warnings = append(warnings, w...)
	}

	for _, key := range sortedKeys(archCfgs) {
		ec := archCfgs[key]
		data, err := os.ReadFile(ec.source)
		if err != nil {
			*problems = append(*problems, fmt.Sprintf("archcheck config %s unreadable: %v (used by %s)", ec.source, err, attribution(ec.modules)))
			continue
		}
		if err := archcheck.ValidateConfig(data); err != nil {
			*problems = append(*problems, fmt.Sprintf(
				"archcheck config %s invalid (used by %s): %v", ec.source, attribution(ec.modules), err))
		}
	}
	return warnings, nil
}

// collectEffectiveConfigs deduplicates the distinct effective configs across
// active modules (keyed by canonical path via modules.EvalSymlinks, or the
// embedded:<profile> sentinel as-is), tracking module attribution; explicit
// flags are always included so they are validated even without active modules.
func collectEffectiveConfigs(opts Options, rep *Report) (map[string]*effectiveConfig, map[string]*effectiveConfig) {
	golangci := map[string]*effectiveConfig{}
	archcheck := map[string]*effectiveConfig{}
	// key must be canonical for non-embedded paths so symlinked, relative, or
	// /var/folders-vs-/private/var variants of one file collapse into one entry.
	add := func(m map[string]*effectiveConfig, key, source, mod string) {
		if key == "" {
			return
		}
		if _, embedded := runner.EmbeddedProfileName(key); !embedded {
			key = modules.EvalSymlinks(key)
		}
		ec := m[key]
		if ec == nil {
			ec = &effectiveConfig{source: source}
			m[key] = ec
		}
		if mod != "" && !contains(ec.modules, mod) {
			ec.modules = append(ec.modules, mod)
		}
	}
	for _, mr := range rep.Modules {
		add(golangci, mr.GolangciConfig, mr.GolangciConfig, mr.RelDir)
		add(archcheck, mr.ArchcheckConf, mr.ArchcheckConf, mr.RelDir)
	}
	add(golangci, opts.Config, opts.Config, "")
	add(archcheck, opts.ArchcheckConfig, opts.ArchcheckConfig, "")
	return golangci, archcheck
}

// verifyGolangciConfig loads, verifies and audits one distinct effective
// golangci config; returned warnings cover risky settings. error is reserved
// for cancellation and temp-file failures (exit 2).
func verifyGolangciConfig(ctx context.Context, execer runner.OSExecutor, env []string, dir, glPath string, ec *effectiveConfig, problems *[]string) ([]string, error) {
	var data []byte
	var verifyPath string
	profile, embedded := runner.EmbeddedProfileName(ec.source)
	if embedded {
		b, err := kitassets.ProfileConfig(profile)
		if err != nil {
			*problems = append(*problems, fmt.Sprintf("golangci-lint config %s: %v (used by %s)", ec.source, err, attribution(ec.modules)))
			return nil, nil
		}
		data = b
	} else {
		// The child resolves -c against dir, not the process CWD: always pass
		// a canonical absolute path while displaying the original source.
		verifyPath = modules.EvalSymlinks(ec.source)
		b, err := os.ReadFile(verifyPath)
		if err != nil {
			*problems = append(*problems, fmt.Sprintf("golangci-lint config %s unreadable: %v (used by %s)", ec.source, err, attribution(ec.modules)))
			return nil, nil
		}
		data = b
	}
	if glPath == "" {
		return nil, nil // missing golangci-lint is already a problem
	}
	if embedded {
		// config verify needs a real file; never leak the temp path.
		tmpPath, err := materializeConfig(data)
		if err != nil {
			return nil, err
		}
		defer func() { _ = os.Remove(tmpPath) }()
		verifyPath = tmpPath
	}
	res := execer.Run(ctx, dir, env, glPath, "config", "verify", "-c", verifyPath)
	// Cancellation during verify must exit 2, not render as a problem.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if res.Err != nil || res.ExitCode != 0 {
		out := strings.TrimSpace(verifyOutput(res))
		// Never leak the temp profile filename; a real config's path stays.
		if embedded {
			out = sanitizeTempPath(out, verifyPath, ec.source)
		}
		*problems = append(*problems, fmt.Sprintf(
			"golangci-lint config %s failed config verify (used by %s): %s",
			ec.source, attribution(ec.modules), orSilent(out)))
		return nil, nil
	}
	return auditGolangciSettings(ec.source, data), nil
}

// verifyOutput joins the non-empty trimmed stdout, stderr and exec error so a
// failed run never degrades to "(no output)" while carrying the real cause.
func verifyOutput(res runner.Result) string {
	var parts []string
	for _, part := range []string{string(res.Stdout), string(res.Stderr)} {
		if s := strings.TrimSpace(part); s != "" {
			parts = append(parts, s)
		}
	}
	if res.Err != nil {
		if s := strings.TrimSpace(res.Err.Error()); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, "\n")
}

// sanitizeTempPath replaces the temp file's raw path, its canonical form and
// its basename with the logical source, whatever form the tool echoes back.
func sanitizeTempPath(out, tmpPath, logicalSource string) string {
	// Longest (canonical) form first: the raw path is a suffix of it.
	out = strings.ReplaceAll(out, modules.EvalSymlinks(tmpPath), logicalSource)
	out = strings.ReplaceAll(out, tmpPath, logicalSource)
	out = strings.ReplaceAll(out, filepath.Base(tmpPath), logicalSource)
	return out
}

// materializeConfig writes config bytes to a temp file for external tools
// that require a path; the caller removes the file. Errors never carry the
// temp filename (os errors unwrap to the bare errno).
func materializeConfig(data []byte) (string, error) {
	f, err := os.CreateTemp("", "kit-doctor-profile-*.golangci.yml")
	if err != nil {
		return "", fmt.Errorf("create temp profile config: %w", err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(f.Name())
		// Report the bare errno: a *fs.PathError string would leak the temp path.
		return "", fmt.Errorf("write temp profile config: %w", pathErrorCause(err))
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(f.Name())
		return "", fmt.Errorf("close temp profile config: %w", pathErrorCause(err))
	}
	return f.Name(), nil
}

// pathErrorCause strips the path from a *fs.PathError so temp filenames never
// reach error output.
func pathErrorCause(err error) error {
	var perr *fs.PathError
	if errors.As(err, &perr) {
		return perr.Err
	}
	return err
}

// auditGolangciSettings decodes valid golangci config bytes with structured
// YAML (anchors, aliases and <<: merges handled by yaml.v3) and warns about
// settings that silently suppress diagnostics. All YAML documents are
// audited; decode errors are skipped: config verify already passed and the
// audit must never invent problems.
func auditGolangciSettings(source string, data []byte) []string {
	var warnings []string
	presetWarned, uniqWarned := false, false
	dec := yaml.NewDecoder(bytes.NewReader(data))
	for {
		var doc struct {
			Linters struct {
				Exclusions struct {
					Presets []string `yaml:"presets"`
				} `yaml:"exclusions"`
			} `yaml:"linters"`
			Issues struct {
				UniqByLine *bool `yaml:"uniq-by-line"`
			} `yaml:"issues"`
		}
		if err := dec.Decode(&doc); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			// A *yaml.TypeError still leaves valid sibling fields decoded and
			// the decoder advanced: audit this doc and continue.
			var typeErr *yaml.TypeError
			if !errors.As(err, &typeErr) {
				break
			}
		}
		if !presetWarned {
			for _, preset := range doc.Linters.Exclusions.Presets {
				if preset != "std-error-handling" {
					continue
				}
				warnings = append(warnings, fmt.Sprintf(
					"golangci-lint config %s: linters.exclusions.presets includes std-error-handling, which suppresses selected error-handling diagnostics (e.g. ignored Close() errors from errcheck); remove the preset and use narrowly justified exclusions instead",
					source))
				presetWarned = true
				break
			}
		}
		if !uniqWarned && doc.Issues.UniqByLine != nil && *doc.Issues.UniqByLine {
			warnings = append(warnings, fmt.Sprintf(
				"golangci-lint config %s: issues.uniq-by-line: true hides multiple diagnostics on one line; set issues.uniq-by-line: false",
				source))
			uniqWarned = true
		}
	}
	return warnings
}

func attribution(modules []string) string {
	if len(modules) == 0 {
		return "no active module"
	}
	return strings.Join(modules, ", ")
}

func orSilent(s string) string {
	if strings.TrimSpace(s) == "" {
		return "(no output)"
	}
	return s
}

func contains(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}

func sortedKeys(m map[string]*effectiveConfig) []string {
	paths := make([]string, 0, len(m))
	for p := range m {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	return paths
}

// envLookup returns the last value for key in env (child-process env dedup
// is last-wins), or "" when absent.
func envLookup(env []string, key string) string {
	prefix := key + "="
	for i := len(env) - 1; i >= 0; i-- {
		if strings.HasPrefix(env[i], prefix) {
			return env[i][len(prefix):]
		}
	}
	return ""
}

// lookPath resolves name against env's PATH (last-wins PATH=). Empty and
// non-absolute entries are skipped: doctor never discovers tools via the CWD.
func lookPath(env []string, name string) string {
	for _, dir := range filepath.SplitList(envLookup(env, "PATH")) {
		if !filepath.IsAbs(dir) {
			continue
		}
		candidate := filepath.Join(dir, name)
		if fi, err := os.Stat(candidate); err == nil && fi.Mode().IsRegular() && fi.Mode()&0o111 != 0 {
			return candidate
		}
	}
	return ""
}

func toolInfo(name, path string, required bool, source, version string) Tool {
	return Tool{Name: name, Path: path, Required: required, Source: source, Found: path != "", Version: version}
}

func render(format string, rep Report) (string, error) {
	switch format {
	case "json":
		data, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			return "", err
		}
		return string(data) + "\n", nil
	case "markdown":
		return renderMarkdown(rep), nil
	default:
		return renderText(rep), nil
	}
}

func profileLabel(rep Report) string {
	for _, m := range rep.Modules {
		if m.GolangciSource == "embedded" || m.GolangciSource == "kit-root" {
			return "profile"
		}
	}
	if len(rep.Modules) > 0 {
		return "fallback profile"
	}
	return "profile"
}

func renderText(rep Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "gek doctor — %s\n", rep.Dir)
	fmt.Fprintf(&b, "%s: %s  multi-module: %s  tags: %s", profileLabel(rep), rep.Profile, rep.MultiModule, rep.TagSource)
	if len(rep.Tags) > 0 {
		fmt.Fprintf(&b, " (%s)", strings.Join(rep.Tags, ","))
	}
	b.WriteString("\n")
	if rep.ProjectConfig != nil {
		fmt.Fprintf(&b, "project config: %s\n", rep.ProjectConfig.Path)
		for _, kv := range projectConfigLines(rep.ProjectConfig) {
			fmt.Fprintf(&b, "  %s: %s\n", kv[0], kv[1])
		}
	}
	b.WriteString("\nTools:\n")
	for _, tl := range rep.Tools {
		fmt.Fprintf(&b, "  %-14s %s", tl.Name, orNone(tl.Path))
		if tl.Source != "" && tl.Found {
			fmt.Fprintf(&b, " [%s]", tl.Source)
		}
		if tl.Required {
			b.WriteString(" (required)")
		}
		if tl.Version != "" {
			fmt.Fprintf(&b, " — %s", tl.Version)
		}
		b.WriteString("\n")
	}
	if rep.RaceNote != "" {
		fmt.Fprintf(&b, "\nRace note: %s\n", rep.RaceNote)
	}
	fmt.Fprintf(&b, "\nModules (%d discovered, %d active):\n", rep.Discovered, rep.Active)
	for _, m := range rep.Modules {
		fmt.Fprintf(&b, "  %-20s %s\n", m.RelDir, m.ModulePath)
		fmt.Fprintf(&b, "    golangci: %s [%s]\n", m.GolangciConfig, m.GolangciSource)
		if m.ArchcheckConf != "" {
			fmt.Fprintf(&b, "    archcheck: %s\n", m.ArchcheckConf)
		}
	}
	if rep.GoWork != nil {
		fmt.Fprintf(&b, "\ngo.work: %s\n", rep.GoWork.Path)
		if len(rep.GoWork.Missing) > 0 {
			fmt.Fprintf(&b, "  missing use entries: %s\n", strings.Join(rep.GoWork.Missing, ", "))
		}
		if len(rep.GoWork.Invalid) > 0 {
			fmt.Fprintf(&b, "  invalid use entries: %s\n", strings.Join(rep.GoWork.Invalid, ", "))
		}
	}
	if len(rep.Orphans) > 0 {
		fmt.Fprintf(&b, "\nOrphan .go files: %s\n", strings.Join(rep.Orphans, ", "))
	}
	if len(rep.Warnings) > 0 {
		b.WriteString("\nWarnings:\n")
		for _, w := range rep.Warnings {
			fmt.Fprintf(&b, "  - %s\n", w)
		}
	}
	if len(rep.Problems) > 0 {
		b.WriteString("\nProblems:\n")
		for _, p := range rep.Problems {
			fmt.Fprintf(&b, "  - %s\n", p)
		}
	}
	return b.String()
}

func renderMarkdown(rep Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# gek doctor — `%s`\n\n", rep.Dir)
	fmt.Fprintf(&b, "- %s: `%s`\n- multi-module: `%s`\n- tags: `%s`", profileLabel(rep), rep.Profile, rep.MultiModule, rep.TagSource)
	if len(rep.Tags) > 0 {
		fmt.Fprintf(&b, " (`%s`)", strings.Join(rep.Tags, ","))
	}
	if rep.ProjectConfig != nil {
		fmt.Fprintf(&b, "\n- project config: `%s`", rep.ProjectConfig.Path)
		for _, kv := range projectConfigLines(rep.ProjectConfig) {
			fmt.Fprintf(&b, "\n  - %s: %s", kv[0], kv[1])
		}
	}
	if rep.RaceNote != "" {
		fmt.Fprintf(&b, "\n- race note: %s", rep.RaceNote)
	}
	b.WriteString("\n\n## Tools\n\n| tool | path | source | required | version |\n|---|---|---|---|---|\n")
	for _, tl := range rep.Tools {
		req := ""
		if tl.Required {
			req = "yes"
		}
		fmt.Fprintf(&b, "| %s | `%s` | %s | %s | %s |\n", tl.Name, orNone(tl.Path), tl.Source, req, tl.Version)
	}
	fmt.Fprintf(&b, "\n## Modules (%d discovered, %d active)\n", rep.Discovered, rep.Active)
	for _, m := range rep.Modules {
		fmt.Fprintf(&b, "\n- **%s** (`%s`)\n  - golangci: `%s` [%s]\n", m.RelDir, m.ModulePath, m.GolangciConfig, m.GolangciSource)
		if m.ArchcheckConf != "" {
			fmt.Fprintf(&b, "  - archcheck: `%s`\n", m.ArchcheckConf)
		}
	}
	if rep.GoWork != nil {
		fmt.Fprintf(&b, "\n## go.work\n\n`%s`\n", rep.GoWork.Path)
		if len(rep.GoWork.Missing) > 0 {
			fmt.Fprintf(&b, "- missing use entries: %s\n", strings.Join(rep.GoWork.Missing, ", "))
		}
		if len(rep.GoWork.Invalid) > 0 {
			fmt.Fprintf(&b, "- invalid use entries: %s\n", strings.Join(rep.GoWork.Invalid, ", "))
		}
	}
	if len(rep.Orphans) > 0 {
		fmt.Fprintf(&b, "\n## Orphan .go files\n\n%s\n", strings.Join(mapList(rep.Orphans), " "))
	}
	if len(rep.Warnings) > 0 {
		b.WriteString("\n## Warnings\n\n")
		for _, w := range rep.Warnings {
			fmt.Fprintf(&b, "- %s\n", w)
		}
	}
	if len(rep.Problems) > 0 {
		b.WriteString("\n## Problems\n\n")
		for _, p := range rep.Problems {
			fmt.Fprintf(&b, "- %s\n", p)
		}
	}
	return b.String()
}

func mapList(items []string) []string {
	out := make([]string, len(items))
	for i, s := range items {
		out[i] = "`" + s + "`"
	}
	return out
}

func orNone(s string) string {
	if s == "" {
		return "(not found)"
	}
	return s
}

// orNonePath renders an absent project config path as "none".
func orNonePath(p string) string {
	if p == "" {
		return "none"
	}
	return p
}

// nonNilStrings guarantees a non-nil slice so JSON always emits "tags": [].
func nonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

// sortedUnique returns the warnings sorted and deduplicated: report output is
// deterministic and one warning per distinct fact.
func sortedUnique(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	sort.Strings(in)
	out := in[:1]
	for _, w := range in[1:] {
		if w != out[len(out)-1] {
			out = append(out, w)
		}
	}
	return out
}

// projectConfigLines renders the effective value and source of every
// resolved project-config field (explicit empty values stay visible).
func projectConfigLines(pc *ProjectConfigReport) [][2]string {
	v := pc.Values
	tags := strings.Join(v.Tags, ",")
	if len(v.Tags) == 0 {
		tags = "none"
	}
	cleanPkgs := strings.Join(v.CleanPackages, ",")
	if len(v.CleanPackages) == 0 {
		cleanPkgs = "none"
	}
	sev := v.SeverityConfig
	if sev == "" {
		sev = "(none)"
	}
	return [][2]string{
		{"profile", fmt.Sprintf("%s [%s]", v.Profile, pc.Sources["profile"])},
		{"tags", fmt.Sprintf("%s [%s]", tags, pc.Sources["tags"])},
		{"multi_module", fmt.Sprintf("%s [%s]", v.MultiModule, pc.Sources["multi_module"])},
		{"severity_config", fmt.Sprintf("%s [%s]", sev, pc.Sources["severity_config"])},
		{"fail_on_advisory", fmt.Sprintf("%t [%s]", v.FailOnAdvisory, pc.Sources["fail_on_advisory"])},
		{"fail_on_gate", fmt.Sprintf("%t [%s]", v.FailOnGate, pc.Sources["fail_on_gate"])},
		{"clean_packages", fmt.Sprintf("%s [%s]", cleanPkgs, pc.Sources["clean_packages"])},
	}
}
