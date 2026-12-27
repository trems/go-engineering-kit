// Package doctor implements `gek doctor`: read-only diagnostics for a repo's
// effective configs, tooling, module coverage and build tags. It shares the
// runner resolvers, so it never discovers CWD profiles/ or bin/archcheck.
package doctor

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/trems/go-engineering-kit/kit/internal/modules"
	"github.com/trems/go-engineering-kit/kit/internal/runner"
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

// Report is the full doctor diagnostic (also the JSON document).
type Report struct {
	Dir         string         `json:"dir"`
	Profile     string         `json:"profile"`
	MultiModule string         `json:"multi_module"`
	Tags        []string       `json:"tags,omitempty"`
	TagSource   string         `json:"tag_source"`
	CgoEnabled  string         `json:"cgo_enabled,omitempty"`
	RaceNote    string         `json:"race_note,omitempty"`
	Tools       []Tool         `json:"tools"`
	Modules     []ModuleReport `json:"modules"`
	Discovered  int            `json:"discovered_modules"`
	Active      int            `json:"active_modules"`
	GoWork      *GoWorkReport  `json:"go_work,omitempty"`
	Orphans     []string       `json:"orphan_go_files,omitempty"`
	Problems    []string       `json:"problems,omitempty"`
}

// Run collects diagnostics and returns the rendered report, the process
// exit code (0 healthy, 1 missing tool or incomplete coverage, 2 invalid
// input or cancellation), and an error for the exit-2 cases.
func Run(ctx context.Context, opts Options) (string, int, error) {
	if err := ctx.Err(); err != nil {
		return "", 2, err
	}
	rep, problems, err := diagnose(ctx, opts)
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
	if opts.Profile == "" {
		opts.Profile = "standard"
	}
	if opts.MultiModule == "" {
		opts.MultiModule = "auto"
	}
	if opts.Format == "" {
		opts.Format = "text"
	}
	switch opts.Format {
	case "text", "json", "markdown":
	default:
		return fmt.Errorf("invalid --format %q (want text, json or markdown)", opts.Format)
	}
	switch opts.Profile {
	case "minimal", "standard", "strict":
	default:
		return fmt.Errorf("unknown --profile %q (want minimal, standard or strict)", opts.Profile)
	}
	switch opts.MultiModule {
	case "auto", "on", "off":
	default:
		return fmt.Errorf("invalid --multi-module %q (want auto, on or off)", opts.MultiModule)
	}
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
func diagnose(ctx context.Context, opts Options) (*Report, []string, error) {
	if err := validateOptions(&opts); err != nil {
		return nil, nil, err
	}
	env := opts.Env
	if env == nil {
		env = os.Environ()
	}
	dir := opts.Dir
	rep := &Report{
		Dir:         dir,
		Profile:     opts.Profile,
		MultiModule: opts.MultiModule,
		Tools:       make([]Tool, 0, 4),
		Modules:     make([]ModuleReport, 0),
	}
	active, problems, err := diagnoseModules(opts, rep)
	if err != nil {
		return nil, nil, err
	}
	archcheckRequired, err := diagnoseConfigs(opts, dir, active, rep)
	if err != nil {
		return nil, nil, err
	}
	diagnoseTools(ctx, opts, env, dir, archcheckRequired, rep, &problems)
	rep.Tags, rep.TagSource = runner.ResolveTagsSource(opts.Tags, env)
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
	return rep, problems, nil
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
	if len(orphans) > 0 {
		rep.Orphans = orphans
		problems = append(problems, fmt.Sprintf("go files outside every discovered module under %s: %s", opts.Dir, strings.Join(orphans, ", ")))
	}
	return active, problems, nil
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
// bound to env: nothing resolves or executes via the process PATH.
func diagnoseTools(ctx context.Context, opts Options, env []string, dir string, archcheckRequired bool, rep *Report, problems *[]string) {
	execer := runner.OSExecutor{}
	version := func(path string, args ...string) string {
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
	rep.Tools = append(rep.Tools, toolInfo("go", goPath, true, "", version(goPath, "version")))
	glPath := lookPath(env, "golangci-lint")
	rep.Tools = append(rep.Tools, toolInfo("golangci-lint", glPath, true, "", version(glPath, "version")))

	acPath, acSource, acErr := runner.FindArchcheckBinEnv(opts.ArchcheckBin, opts.KitRoot, env)
	acDetail := ""
	if acErr != nil {
		if archcheckRequired {
			// The detailed resolver error replaces the generic entry below.
			*problems = append(*problems, acErr.Error())
			acDetail = acErr.Error()
		}
		acPath, acSource = "", ""
	}
	ac := toolInfo("archcheck", acPath, archcheckRequired, acSource, "")
	if !ac.Found && !archcheckRequired {
		// Missing optional archcheck is a note, not a problem.
		ac.Version = "not required (no archcheck config)"
	}
	rep.Tools = append(rep.Tools, ac)

	gitPath := lookPath(env, "git")
	git := toolInfo("git", gitPath, false, "", "")
	if gitPath != "" {
		res := execer.Run(ctx, dir, env, gitPath, "rev-parse", "--is-inside-work-tree")
		git.Version = fmt.Sprintf("inside work tree: %v", res.ExitCode == 0 && strings.TrimSpace(string(res.Stdout)) == "true")
	}
	rep.Tools = append(rep.Tools, git)
	for _, tl := range rep.Tools {
		isDetailedArchcheck := tl.Name == "archcheck" && acDetail != ""
		if tl.Required && !tl.Found && !isDetailedArchcheck {
			*problems = append(*problems, fmt.Sprintf("required tool %s not found", tl.Name))
		}
	}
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
	b.WriteString("\n\nTools:\n")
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
