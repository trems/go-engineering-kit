// Package cli implements the gek command-line interface.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/trems/go-engineering-kit/archcheck"
	"github.com/trems/go-engineering-kit/kit/internal/adopt"
	"github.com/trems/go-engineering-kit/kit/internal/archquery"
	"github.com/trems/go-engineering-kit/kit/internal/doctor"
	"github.com/trems/go-engineering-kit/kit/internal/explain"
	"github.com/trems/go-engineering-kit/kit/internal/gate"
	"github.com/trems/go-engineering-kit/kit/internal/metrics"
	"github.com/trems/go-engineering-kit/kit/internal/mutate"
	"github.com/trems/go-engineering-kit/kit/internal/report"
	"github.com/trems/go-engineering-kit/kit/internal/runner"
	"github.com/trems/go-engineering-kit/kit/internal/upgrade"
	"github.com/trems/go-engineering-kit/kit/internal/version"
)

type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error {
	*s = append(*s, v)
	return nil
}

const topHelp = `gek - unified quality-gate CLI for go-engineering-kit

Usage:
  gek <subcommand> [flags]

Subcommands:
  init                preview or apply embedded configs (non-destructive)
  doctor              diagnose configs (verify + warnings), tools, modules, tags and coverage
  template            print an embedded template or profile config to stdout
  diff                lint/archcheck on changed lines + gate-integrity check
  review-pack         agent review pack from one diff collection (markdown|json)
  check               gofmt, go vet, golangci-lint, go test across modules
  verify              full gate: check + architecture checks + race tests
  audit               full golangci-lint + archcheck report across modules
  compare             compare two complete audit JSON reports (new/fixed/existing)
  check-architecture  archcheck + architecture tests
  archcheck           run built-in architecture analyzers directly (multichecker)
  arch-query          read-only pre-edit policy queries: explain a file's archcheck policy or propose an import edge
  gate-integrity      detect gate-file edits and newly added weakening
  modules             list discovered Go module directories
  test                go test across modules
  test-race           go test -race across modules
  mutate              incremental mutation testing via pinned Gremlins v0.10.2 (opt-in; never part of verify)
  upgrade             preview or stage embedded config updates (offline)
  explain             explain a rule ID offline (ARCH001-ARCH005, gate tags, linters; --list [--category all|archcheck|gate|linter])
  version             print gek version and supported toolchain versions

Run "gek <subcommand> --help" for command flags.
`

// Run executes gek and returns the process exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	return RunContext(context.Background(), args, stdout, stderr)
}

// RunContext executes gek bound to ctx (non-nil); cancellation exits 2.
func RunContext(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if err := ctx.Err(); err != nil {
		fmt.Fprintf(stderr, "gek: %v\n", err)
		return 2
	}
	if len(args) == 0 {
		fmt.Fprint(stdout, topHelp)
		return 0
	}
	sub := args[0]
	var code int
	switch sub {
	case "-h", "--help", "help":
		fmt.Fprint(stdout, topHelp)
		return 0
	case "init":
		code = runInit(ctx, args[1:], stdout, stderr)
	case "doctor":
		code = runDoctor(ctx, args[1:], stdout, stderr)
	case "template":
		code = runTemplate(args[1:], stdout, stderr)
	case "diff":
		code = runDiff(ctx, args[1:], stdout, stderr)
	case "review-pack":
		code = runReviewPack(ctx, args[1:], stdout, stderr)
	case "check":
		code = runCheck(ctx, args[1:], stdout, stderr)
	case "verify":
		code = runVerify(ctx, args[1:], stdout, stderr)
	case "audit":
		code = runAudit(ctx, args[1:], stdout, stderr)
	case "compare":
		code = runCompare(args[1:], stdout, stderr)
	case "check-architecture":
		code = runCheckArchitecture(ctx, args[1:], stdout, stderr)
	case "archcheck":
		// multichecker's flag.Parse os.Exits on unknown flags, killing the
		// calling process (and the test harness); reject gek-level flags
		// before dispatch.
		for _, a := range args[1:] {
			if a == "--" {
				break
			}
			if a == "-gek-config" || a == "--gek-config" ||
				strings.HasPrefix(a, "-gek-config=") || strings.HasPrefix(a, "--gek-config=") {
				fmt.Fprintf(stderr, "gek archcheck: unknown flag -gek-config (project defaults are not used by archcheck)\n")
				return 2
			}
		}
		code = archcheck.Run(args[1:], version.ArchcheckBanner(), stdout, stderr)
	case "arch-query":
		code = runArchQuery(ctx, args[1:], stdout, stderr)
	case "gate-integrity":
		code = runGateIntegrity(ctx, args[1:], stdout, stderr)
	case "modules":
		code = runModules(args[1:], stdout, stderr)
	case "test":
		code = runTest(ctx, "test", false, args[1:], stdout, stderr)
	case "test-race":
		code = runTest(ctx, "test-race", true, args[1:], stdout, stderr)
	case "mutate":
		code = runMutate(ctx, args[1:], stdout, stderr)
	case "upgrade":
		code = runUpgrade(ctx, args[1:], stdout, stderr)
	case "explain":
		code = runExplain(args[1:], stdout, stderr)
	case "version":
		code = version.Run(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "gek: unknown subcommand %q (try --help)\n", sub)
		return 2
	}
	if ctx.Err() != nil {
		return 2
	}
	return code
}

func newFlagSet(name string, stderr io.Writer, synopsis string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintf(stderr, "Usage: gek %s\n\nFlags:\n", synopsis)
		fs.PrintDefaults()
	}
	return fs
}

func parse(fs *flag.FlagSet, args []string) (int, bool) {
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0, true
		}
		return 2, true
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(fs.Output(), "gek: unexpected argument %q\n", fs.Arg(0))
		return 2, true
	}
	return 0, false
}

func emit(out string, code int, err error, stdout, stderr io.Writer) int {
	if err != nil {
		fmt.Fprintf(stderr, "gek: %v\n", err)
	}
	if out != "" {
		fmt.Fprint(stdout, out)
	}
	return code
}

// runnerPresence records which policy-relevant flags were explicitly passed
// so an explicit zero value can override the project config (flag.Set).
func runnerPresence(fs *flag.FlagSet, opts *runner.Options) {
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "gek-config":
			opts.GekConfigSet = true
		case "profile":
			opts.Set.Profile = true
		case "tags":
			opts.Set.Tags = true
		case "multi-module":
			opts.Set.MultiModule = true
		case "severity-config":
			opts.Set.SeverityConfig = true
		case "fail-on-advisory":
			opts.Set.FailOnAdvisory = true
		case "fail-on-gate":
			opts.Set.FailOnGate = true
		}
	})
}

// doctorPresence is runnerPresence for doctor.Options.
func doctorPresence(fs *flag.FlagSet, opts *doctor.Options) {
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "gek-config":
			opts.GekConfigSet = true
		case "profile":
			opts.Set.Profile = true
		case "tags":
			opts.Set.Tags = true
		case "multi-module":
			opts.Set.MultiModule = true
		}
	})
}

// explainMetrics prints the code-as-SSOT metric reference and exits without
// touching go.mod, git, or any linter.
func explainMetrics(format string, stdout, stderr io.Writer) int {
	out, err := metrics.Explain(format)
	if err != nil {
		return emit("", 2, err, stdout, stderr)
	}
	return emit(out, 0, nil, stdout, stderr)
}

func runDiff(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("diff", stderr, "diff [flags]")
	var opts runner.Options
	opts.Context = ctx
	var rules stringList
	fs.StringVar(&opts.Dir, "dir", ".", "target directory (default \".\")")
	fs.StringVar(&opts.Base, "base", "", "base git revision")
	fs.StringVar(&opts.Profile, "profile", "", "minimal | standard | strict (default standard)")
	fs.StringVar(&opts.Config, "config", "", "explicit golangci-lint config")
	fs.StringVar(&opts.GekConfig, "gek-config", "", "explicit gek.yaml project defaults (default: auto-discovered)")
	fs.StringVar(&opts.ArchcheckConfig, "archcheck-config", "", "explicit archcheck.yaml")
	fs.StringVar(&opts.ArchcheckBin, "archcheck-bin", "", "explicit archcheck binary override (default: built-in gek archcheck)")
	fs.StringVar(&opts.KitRoot, "kit-root", "", "go-engineering-kit root (for profiles)")
	fs.StringVar(&opts.Tags, "tags", "", "build tags (comma or space separated; fallback KIT_GO_TAGS, GOFLAGS -tags)")
	fs.BoolVar(&opts.WholeFiles, "whole-files", false, "disable hunk filtering")
	fs.StringVar(&opts.MultiModule, "multi-module", "", "auto | on | off (default auto)")
	fs.StringVar(&opts.SeverityConfig, "severity-config", "", "severity config YAML")
	fs.Var(&rules, "rule-severity", "rule=level override (repeatable)")
	fs.BoolVar(&opts.FailOnAdvisory, "fail-on-advisory", false, "exit 1 when advisory findings exist")
	fs.BoolVar(&opts.FailOnGate, "fail-on-gate", false, "exit 1 when gate-integrity findings exist")
	fs.BoolVar(&opts.NoGateIntegrity, "no-gate-integrity", false, "skip the integrated gate-integrity check")
	fs.BoolVar(&opts.AllowParallelRunners, "allow-parallel-runners", true, "pass --allow-parallel-runners to golangci-lint")
	fs.StringVar(&opts.Format, "format", "text", "text | json | markdown | gitlab | sarif | summary | agent")
	var explain bool
	fs.BoolVar(&explain, "explain-metrics", false, "print metric definitions and thresholds (code-as-SSOT) and exit 0")
	fs.BoolVar(&opts.DesignMetrics, "design-metrics", false, "collect per-package design metrics delta vs the baseline")
	if code, done := parse(fs, args); done {
		return code
	}
	runnerPresence(fs, &opts)

	opts.RuleSeverity = rules
	if explain {
		return explainMetrics(opts.Format, stdout, stderr)
	}
	out, code, err := runner.Diff(opts)
	return emit(out, code, err, stdout, stderr)
}

// runReviewPack assembles the agent review pack; the pack itself always
// exits 0 on success and 2 on fatal setup errors (no findings exit path).
func runReviewPack(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("review-pack --base <rev> --dir <path> --profile <minimal|standard|strict> --tags <tags> --multi-module <auto|on|off> --format markdown|json", stderr, "review-pack --base <rev> --dir <path> --profile <minimal|standard|strict> --tags <tags> --multi-module <auto|on|off> --format markdown|json")
	var opts runner.Options
	opts.Context = ctx
	var rules stringList
	fs.StringVar(&opts.Dir, "dir", ".", "target directory (default \".\")")
	fs.StringVar(&opts.Base, "base", "", "base git revision")
	fs.StringVar(&opts.Profile, "profile", "", "minimal | standard | strict (default standard)")
	fs.StringVar(&opts.Config, "config", "", "explicit golangci-lint config")
	fs.StringVar(&opts.GekConfig, "gek-config", "", "explicit gek.yaml project defaults (default: auto-discovered)")
	fs.StringVar(&opts.ArchcheckConfig, "archcheck-config", "", "explicit archcheck.yaml")
	fs.StringVar(&opts.ArchcheckBin, "archcheck-bin", "", "explicit archcheck binary override (default: built-in gek archcheck)")
	fs.StringVar(&opts.KitRoot, "kit-root", "", "go-engineering-kit root (for profiles)")
	fs.StringVar(&opts.Tags, "tags", "", "build tags (comma or space separated; fallback KIT_GO_TAGS, GOFLAGS -tags)")
	fs.StringVar(&opts.MultiModule, "multi-module", "", "auto | on | off (default auto)")
	fs.StringVar(&opts.SeverityConfig, "severity-config", "", "severity config YAML")
	fs.Var(&rules, "rule-severity", "rule=level override (repeatable)")
	fs.BoolVar(&opts.AllowParallelRunners, "allow-parallel-runners", true, "pass --allow-parallel-runners to golangci-lint")
	fs.StringVar(&opts.Format, "format", "markdown", "markdown | json")
	if code, done := parse(fs, args); done {
		return code
	}
	runnerPresence(fs, &opts)
	opts.RuleSeverity = rules
	out, code, err := runner.ReviewPack(opts)
	return emit(out, code, err, stdout, stderr)
}

func runCheck(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("check", stderr, "check [flags]")
	var opts runner.Options
	opts.Context = ctx
	fs.StringVar(&opts.Dir, "dir", ".", "target directory (default \".\")")
	fs.StringVar(&opts.Profile, "profile", "", "minimal | standard | strict (default standard)")
	fs.StringVar(&opts.Config, "config", "", "explicit golangci-lint config")
	fs.StringVar(&opts.KitRoot, "kit-root", "", "go-engineering-kit root (for profiles)")
	fs.StringVar(&opts.Tags, "tags", "", "build tags (comma or space separated; fallback KIT_GO_TAGS, GOFLAGS -tags)")
	fs.StringVar(&opts.MultiModule, "multi-module", "", "auto | on | off (default auto)")
	fs.BoolVar(&opts.AllowParallelRunners, "allow-parallel-runners", true, "pass --allow-parallel-runners to golangci-lint")
	fs.BoolVar(&opts.Fast, "fast", false, "skip go test (gofmt + go vet + golangci-lint only)")
	fs.StringVar(&opts.Format, "format", "text", "text | json | markdown | gitlab | sarif | summary | agent")
	fs.StringVar(&opts.GekConfig, "gek-config", "", "explicit gek.yaml project defaults (default: auto-discovered)")
	if code, done := parse(fs, args); done {
		return code
	}
	runnerPresence(fs, &opts)
	out, code, err := runner.Check(opts)
	return emit(out, code, err, stdout, stderr)
}

func runVerify(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("verify", stderr, "verify [flags]")
	var opts runner.Options
	opts.Context = ctx
	var rules stringList
	fs.StringVar(&opts.Dir, "dir", ".", "target directory (default \".\")")
	fs.StringVar(&opts.Profile, "profile", "", "minimal | standard | strict (default standard)")
	fs.StringVar(&opts.Config, "config", "", "explicit golangci-lint config")
	fs.StringVar(&opts.ArchcheckConfig, "archcheck-config", "", "explicit archcheck.yaml")
	fs.StringVar(&opts.ArchcheckBin, "archcheck-bin", "", "explicit archcheck binary override (default: built-in gek archcheck)")
	fs.StringVar(&opts.KitRoot, "kit-root", "", "go-engineering-kit root (for profiles)")
	fs.StringVar(&opts.Tags, "tags", "", "build tags (comma or space separated; fallback KIT_GO_TAGS, GOFLAGS -tags)")
	fs.StringVar(&opts.MultiModule, "multi-module", "", "auto | on | off (default auto)")
	fs.BoolVar(&opts.RunTaggedTests, "run-tagged-tests", false, "also run architecture tests declared under build tags")
	fs.StringVar(&opts.SeverityConfig, "severity-config", "", "severity config YAML")
	fs.Var(&rules, "rule-severity", "rule=level override (repeatable)")
	fs.BoolVar(&opts.FailOnAdvisory, "fail-on-advisory", false, "exit 1 when advisory findings exist")
	fs.BoolVar(&opts.AllowParallelRunners, "allow-parallel-runners", true, "pass --allow-parallel-runners to golangci-lint")
	fs.StringVar(&opts.Format, "format", "text", "text | json | markdown | gitlab | sarif | summary | agent")
	fs.StringVar(&opts.GekConfig, "gek-config", "", "explicit gek.yaml project defaults (default: auto-discovered)")
	if code, done := parse(fs, args); done {
		return code
	}
	runnerPresence(fs, &opts)
	opts.RuleSeverity = rules
	out, code, err := runner.Verify(opts)
	return emit(out, code, err, stdout, stderr)
}

func runTest(ctx context.Context, name string, race bool, args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet(name, stderr, name+" [flags]")
	var opts runner.Options
	opts.Context = ctx
	fs.StringVar(&opts.Dir, "dir", ".", "target directory (default \".\")")
	fs.StringVar(&opts.Tags, "tags", "", "build tags (comma or space separated; fallback KIT_GO_TAGS, GOFLAGS -tags)")
	fs.StringVar(&opts.MultiModule, "multi-module", "", "auto | on | off (default auto)")
	fs.StringVar(&opts.Format, "format", "text", "text | json | markdown | gitlab | sarif | summary | agent")
	fs.StringVar(&opts.GekConfig, "gek-config", "", "explicit gek.yaml project defaults (default: auto-discovered)")
	if code, done := parse(fs, args); done {
		return code
	}
	runnerPresence(fs, &opts)
	var out string
	var code int
	var err error
	if race {
		out, code, err = runner.TestRace(opts)
	} else {
		out, code, err = runner.Test(opts)
	}
	return emit(out, code, err, stdout, stderr)
}

func runAudit(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("audit", stderr, "audit [flags]")
	var opts runner.Options
	opts.Context = ctx
	var rules stringList
	fs.StringVar(&opts.Dir, "dir", ".", "target directory (default \".\")")
	fs.StringVar(&opts.Profile, "profile", "", "minimal | standard | strict (default standard)")
	fs.StringVar(&opts.Config, "config", "", "explicit golangci-lint config")
	fs.StringVar(&opts.ArchcheckConfig, "archcheck-config", "", "explicit archcheck.yaml")
	fs.StringVar(&opts.ArchcheckBin, "archcheck-bin", "", "explicit archcheck binary override (default: built-in gek archcheck)")
	fs.StringVar(&opts.KitRoot, "kit-root", "", "go-engineering-kit root (for profiles)")
	fs.StringVar(&opts.Tags, "tags", "", "build tags (comma or space separated; fallback KIT_GO_TAGS, GOFLAGS -tags)")
	fs.StringVar(&opts.MultiModule, "multi-module", "", "auto | on | off (default auto)")
	fs.StringVar(&opts.SeverityConfig, "severity-config", "", "severity config YAML")
	fs.Var(&rules, "rule-severity", "rule=level override (repeatable)")
	fs.BoolVar(&opts.ReportOnly, "report-only", false, "always exit 0 after printing the report")
	fs.BoolVar(&opts.DesignMetrics, "design-metrics", false, "collect structural design telemetry (packages, LOC, fan-in/out)")
	fs.BoolVar(&opts.FailOnAdvisory, "fail-on-advisory", false, "exit 1 when advisory findings exist")
	fs.BoolVar(&opts.AllowParallelRunners, "allow-parallel-runners", true, "pass --allow-parallel-runners to golangci-lint")
	fs.StringVar(&opts.Format, "format", "text", "text | json | markdown | gitlab | sarif | summary | agent")
	var explain bool
	fs.BoolVar(&explain, "explain-metrics", false, "print metric definitions and thresholds (code-as-SSOT) and exit 0")
	fs.StringVar(&opts.GekConfig, "gek-config", "", "explicit gek.yaml project defaults (default: auto-discovered)")
	if code, done := parse(fs, args); done {
		return code
	}
	runnerPresence(fs, &opts)
	opts.RuleSeverity = rules
	if explain {
		return explainMetrics(opts.Format, stdout, stderr)
	}
	out, code, err := runner.Audit(opts)
	return emit(out, code, err, stdout, stderr)
}

func runCheckArchitecture(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("check-architecture", stderr, "check-architecture [flags]")
	var opts runner.Options
	opts.Context = ctx
	var rules stringList
	fs.StringVar(&opts.Dir, "dir", ".", "target directory (default \".\")")
	fs.StringVar(&opts.ArchcheckConfig, "archcheck-config", "", "explicit archcheck.yaml")
	fs.StringVar(&opts.ArchcheckBin, "archcheck-bin", "", "explicit archcheck binary override (default: built-in gek archcheck)")
	fs.StringVar(&opts.KitRoot, "kit-root", "", "go-engineering-kit root (for profiles)")
	fs.StringVar(&opts.Tags, "tags", "", "build tags (comma or space separated; fallback KIT_GO_TAGS, GOFLAGS -tags)")
	fs.StringVar(&opts.MultiModule, "multi-module", "", "auto | on | off (default auto)")
	fs.StringVar(&opts.SeverityConfig, "severity-config", "", "severity config YAML")
	fs.Var(&rules, "rule-severity", "rule=level override (repeatable)")
	fs.BoolVar(&opts.FailOnAdvisory, "fail-on-advisory", false, "exit 1 when advisory findings exist")
	fs.BoolVar(&opts.RunTaggedTests, "run-tagged-tests", false, "also run architecture tests declared under build tags")
	fs.StringVar(&opts.Format, "format", "text", "text | json | markdown | gitlab | sarif | summary | agent")
	fs.StringVar(&opts.GekConfig, "gek-config", "", "explicit gek.yaml project defaults (default: auto-discovered)")
	if code, done := parse(fs, args); done {
		return code
	}
	runnerPresence(fs, &opts)
	opts.RuleSeverity = rules
	out, code, err := runner.CheckArchitecture(opts)
	return emit(out, code, err, stdout, stderr)
}

func runGateIntegrity(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("gate-integrity", stderr, "gate-integrity [flags]")
	opts := gate.Options{}
	var strict bool
	fs.StringVar(&opts.Repo, "repo", ".", "repository directory (default \".\")")
	fs.StringVar(&opts.Base, "base", "", "base git revision (diffs <base>...HEAD)")
	fs.BoolVar(&opts.StagedOnly, "staged-only", false, "inspect only staged changes")
	fs.BoolVar(&opts.IncludeWorkingTree, "include-working-tree", false, "also inspect working tree + untracked (default true when --base is empty)")
	fs.BoolVar(&opts.FailOnFindings, "fail-on-findings", false, "exit 1 when any finding is reported")
	fs.BoolVar(&strict, "strict", false, "alias for --fail-on-findings")
	fs.StringVar(&opts.Format, "format", "text", "text | json | markdown")
	if code, done := parse(fs, args); done {
		return code
	}
	if strict {
		opts.FailOnFindings = true
	}
	visited := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "include-working-tree" {
			visited = true
		}
	})
	opts.IncludeWorkingTreeSet = visited
	out, code, err := gate.Run(ctx, opts)
	return emit(out, code, err, stdout, stderr)
}

func runModules(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("modules", stderr, "modules [--dir <path>] [--format text|json] [--check-coverage]")
	var dir, format string
	var checkCoverage bool
	fs.StringVar(&dir, "dir", ".", "target directory (default \".\")")
	fs.StringVar(&format, "format", "text", "text | json")
	fs.BoolVar(&checkCoverage, "check-coverage", false, "fail (exit 2) on partial go.work coverage or orphan .go files")
	if code, done := parse(fs, args); done {
		return code
	}
	if checkCoverage {
		if err := runner.CheckModuleCoverage(dir); err != nil {
			return emit("", 2, err, stdout, stderr)
		}
		return 0
	}
	dirs, err := runner.ListModules(dir)
	if err != nil {
		return emit("", 2, err, stdout, stderr)
	}
	out, err := runner.RenderModuleList(dirs, format)
	if err != nil {
		return emit("", 2, err, stdout, stderr)
	}
	return emit(out, 0, nil, stdout, stderr)
}

func runInit(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("init", stderr, "init --profile <minimal|standard|strict> [--target <dir>] [--skills] [--discover] [--apply] [--format text|json]")
	var opts adopt.Options
	fs.StringVar(&opts.Target, "target", ".", "target repository directory (default \".\")")
	fs.StringVar(&opts.Profile, "profile", "", "minimal | standard | strict (required)")
	fs.BoolVar(&opts.Skills, "skills", false, "also adopt .agents/skills/gek-{review,design,modularity}/SKILL.md (default false)")
	fs.BoolVar(&opts.Discover, "discover", false, "strict only: propose a tailored archcheck.yaml per discovered module (reviewable heuristic)")
	fs.BoolVar(&opts.Apply, "apply", false, "write non-conflicting files (default is dry-run)")
	fs.StringVar(&opts.Format, "format", "text", "text | json")
	if code, done := parse(fs, args); done {
		return code
	}
	out, code, err := adopt.Run(ctx, opts)
	return emit(out, code, err, stdout, stderr)
}

func runDoctor(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("doctor", stderr, "doctor [flags]")
	var opts doctor.Options
	fs.StringVar(&opts.Dir, "dir", ".", "target directory (default \".\")")
	fs.StringVar(&opts.Profile, "profile", "", "minimal | standard | strict (default standard)")
	fs.StringVar(&opts.Config, "config", "", "explicit golangci-lint config")
	fs.StringVar(&opts.ArchcheckConfig, "archcheck-config", "", "explicit archcheck.yaml")
	fs.StringVar(&opts.ArchcheckBin, "archcheck-bin", "", "explicit archcheck binary")
	fs.StringVar(&opts.KitRoot, "kit-root", "", "explicit go-engineering-kit root")
	fs.StringVar(&opts.Tags, "tags", "", "build tags (comma or space separated; fallback KIT_GO_TAGS, GOFLAGS -tags)")
	fs.StringVar(&opts.MultiModule, "multi-module", "", "auto | on | off (default auto)")
	fs.StringVar(&opts.Format, "format", "text", "text | json | markdown")
	fs.StringVar(&opts.GekConfig, "gek-config", "", "explicit gek.yaml project defaults (default: auto-discovered)")
	if code, done := parse(fs, args); done {
		return code
	}
	doctorPresence(fs, &opts)
	out, code, err := doctor.Run(ctx, opts)
	return emit(out, code, err, stdout, stderr)
}

func runUpgrade(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("upgrade", stderr, "upgrade --profile <minimal|standard|strict> [--target <dir>] [--dry-run] [--apply] [--format text|json]")
	var opts upgrade.Options
	opts.DryRun = true
	fs.StringVar(&opts.Target, "target", ".", "target repository directory (default \".\")")
	fs.StringVar(&opts.Profile, "profile", "", "minimal | standard | strict (required)")
	fs.BoolVar(&opts.DryRun, "dry-run", true, "preview diffs without writing")
	fs.BoolVar(&opts.Apply, "apply", false, "stage updates as *.kit-new without overwriting local edits")
	fs.StringVar(&opts.Format, "format", "text", "text | json")
	if code, done := parse(fs, args); done {
		return code
	}
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "dry-run" {
			opts.DryRunSet = true
		}
	})
	out, code, err := upgrade.Run(ctx, opts)
	return emit(out, code, err, stdout, stderr)
}

func runExplain(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("explain", stderr, "explain [--list [--category all|archcheck|gate|linter]] [--format text|json|markdown] [<RULE_ID>]")
	var list bool
	var format, category string
	fs.BoolVar(&list, "list", false, "list rule IDs (optionally filtered by --category)")
	fs.StringVar(&format, "format", "text", "text | json | markdown")
	fs.StringVar(&category, "category", "", "all | archcheck | gate | linter (only with --list)")
	// Accept flags after the rule ID too (e.g. "gek explain ARCH002 --format json").
	var flagArgs, posArgs []string
	valueFlags := map[string]bool{"-format": true, "--format": true, "-category": true, "--category": true}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			posArgs = append(posArgs, args[i+1:]...)
			break
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			flagArgs = append(flagArgs, a)
			if valueFlags[a] && i+1 < len(args) {
				i++
				flagArgs = append(flagArgs, args[i])
			}
			continue
		}
		posArgs = append(posArgs, a)
	}
	if err := fs.Parse(append(flagArgs, posArgs...)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	categorySet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "category" {
			categorySet = true
		}
	})
	if categorySet && !list {
		fmt.Fprintln(stderr, "gek: --category requires --list")
		return 2
	}
	if list || fs.NArg() == 0 {
		if fs.NArg() > 0 {
			fmt.Fprintln(stderr, "gek: --list does not take a rule ID")
			return 2
		}
		var out string
		var err error
		if categorySet {
			out, err = explain.RenderCategoryList(category, format)
		} else {
			out, err = explain.RenderList(format)
		}
		if err != nil {
			return emit("", 2, err, stdout, stderr)
		}
		return emit(out, 0, nil, stdout, stderr)
	}
	if fs.NArg() > 1 {
		fmt.Fprintf(stderr, "gek: unexpected argument %q (want a single rule ID)\n", fs.Arg(1))
		return 2
	}
	out, err := explain.Explain(fs.Arg(0), format)
	if err != nil {
		return emit("", 2, err, stdout, stderr)
	}
	return emit(out, 0, nil, stdout, stderr)
}

// archQueryHelp is the action-level usage for `gek arch-query` (stderr, so
// agents discover the contract without polluting stdout).
const archQueryHelp = `Usage: gek arch-query explain [flags] <source.go>
       gek arch-query propose [flags] <source.go> <import-path>

Read-only pre-edit policy queries against the resolved archcheck contract.
Flags must come BEFORE positional arguments. No writes, no builds, no
network, and no git history or base-revision dependency: the only external
command ever run is an optional "git rev-parse --show-toplevel" boundary
probe during project-config discovery (absent git falls back to the nearest
go.mod ancestor). The queries never run the analyzers or CI.

Actions:
  explain <source.go>            show module, package import path, config
                                 provenance, protected status, architecture
                                 summary, package_layout membership,
                                 applicable boundaries, and build-selection
                                 limits (exit 0; errors exit 2)
  propose <source.go> <import>   evaluate one prospective import edge with
                                 the [ARCH004] boundary evaluator (exit 0
                                 allowed, 1 denied, 2 error/excluded)

Flags:
  --dir <path>                    target directory (default ".")
  --gek-config <file>             explicit gek.yaml (default: auto-discovered, optional)
  --archcheck-config <file>       explicit archcheck.yaml (default: nearest per owning module)
  --multi-module <auto|on|off>    module selection (default auto)
  --severity-config <file>        severity config YAML
  --rule-severity <rule>=<level>  severity override (repeatable; a configured-off
                                  boundary can never be reactivated)
`

// runArchQuery wires the `gek arch-query` subcommand onto archquery.Explain
// and archquery.Propose. The v1 contract rejects flags after positional
// arguments, so flags are pre-split before flag parsing.
func runArchQuery(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, archQueryHelp)
		return 2
	}
	action := args[0]
	if action == "-h" || action == "--help" || action == "help" {
		fmt.Fprint(stderr, archQueryHelp)
		return 0
	}
	if action != "explain" && action != "propose" {
		fmt.Fprintf(stderr, "gek arch-query: unknown action %q (want explain or propose)\n", action)
		return 2
	}
	flagArgs, posArgs, ok := archQueryArgs(args[1:])
	if !ok {
		fmt.Fprintln(stderr, "gek arch-query: flags must come before positional arguments")
		return 2
	}
	synopsis := "arch-query " + action + " [flags] <source.go>"
	if action == "propose" {
		synopsis = "arch-query propose [flags] <source.go> <import-path>"
	}
	fs := newFlagSet("arch-query "+action, stderr, synopsis)
	var opts archquery.Options
	var rules stringList
	fs.StringVar(&opts.Dir, "dir", ".", "target directory (default \".\")")
	fs.StringVar(&opts.GekConfig, "gek-config", "", "explicit gek.yaml project defaults (default: auto-discovered, optional)")
	fs.StringVar(&opts.ArchcheckConfig, "archcheck-config", "", "explicit archcheck.yaml (default: nearest per owning module)")
	fs.StringVar(&opts.MultiModule, "multi-module", "", "auto | on | off (default auto)")
	fs.StringVar(&opts.SeverityConfig, "severity-config", "", "severity config YAML")
	fs.Var(&rules, "rule-severity", "rule=level override (repeatable)")
	if err := fs.Parse(flagArgs); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "gek-config":
			opts.GekConfigSet = true
		case "archcheck-config":
			opts.ArchcheckConfigSet = true
		case "multi-module":
			opts.MultiModuleSet = true
		case "severity-config":
			opts.SeverityConfigSet = true
		}
	})
	opts.RuleSeverity = rules
	want := 1
	if action == "propose" {
		want = 2
	}
	if len(posArgs) != want {
		fmt.Fprintf(stderr, "gek arch-query %s: want %d positional argument(s) <source.go>%s, got %d\n",
			action, want, pluralTarget(action), len(posArgs))
		return 2
	}
	var res archquery.Result
	var err error
	if action == "explain" {
		res, err = archquery.Explain(ctx, opts, posArgs[0])
	} else {
		res, err = archquery.Propose(ctx, opts, posArgs[0], posArgs[1])
	}
	if err != nil {
		fmt.Fprintf(stderr, "gek arch-query: %v\n", err)
		return 2
	}
	fmt.Fprint(stdout, res.Text)
	return res.Code
}

// pluralTarget names the second positional for propose usage errors.
func pluralTarget(action string) string {
	if action == "propose" {
		return " <import-path>"
	}
	return ""
}

// archQueryArgs pre-splits flags from positionals, consuming each value
// flag's argument (every arch-query flag takes a value except -h/--help) so
// a value that looks positional is not miscounted. ok=false when a flag
// appears after a positional argument (rejected under the v1 contract).
func archQueryArgs(args []string) (flagArgs, posArgs []string, ok bool) {
	terminated := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case terminated:
			posArgs = append(posArgs, a)
		case a == "--":
			terminated = true
		case strings.HasPrefix(a, "-") && a != "-":
			if len(posArgs) > 0 {
				return nil, nil, false
			}
			flagArgs = append(flagArgs, a)
			if a != "-h" && a != "--help" && !strings.Contains(a, "=") && i+1 < len(args) {
				i++
				flagArgs = append(flagArgs, args[i])
			}
		default:
			posArgs = append(posArgs, a)
		}
	}
	return flagArgs, posArgs, true
}

// runMutate wires the `gek mutate` subcommand onto mutate.Run. Explicit
// --base (even empty) and --timeout presence are recorded so validation can
// distinguish explicit values from defaults.
func runMutate(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("mutate", stderr, "mutate [--dir <path>] [--base <rev>] [--all] [--tags <tags>] [--multi-module auto|on|off] [--format text|json|markdown|summary|agent] [--min-efficacy <0..100>] [--gremlins-bin <path>] [--timeout <duration>]")
	var opts mutate.Options
	opts.Context = ctx
	fs.StringVar(&opts.Dir, "dir", ".", "target directory (default \".\")")
	fs.StringVar(&opts.Base, "base", "", "base git revision for merge-base resolution (incompatible with --all)")
	fs.BoolVar(&opts.All, "all", false, "mutate all active modules without base resolution")
	fs.StringVar(&opts.Tags, "tags", "", "build tags forwarded to Gremlins (fallback KIT_GO_TAGS, GOFLAGS -tags)")
	fs.StringVar(&opts.MultiModule, "multi-module", "", "auto | on | off (default auto)")
	fs.StringVar(&opts.Format, "format", "text", "text | json | markdown | summary | agent")
	fs.Float64Var(&opts.MinEfficacy, "min-efficacy", 0, "minimum efficacy percentage 0..100 (0 = audit-only)")
	fs.StringVar(&opts.GremlinsBin, "gremlins-bin", "", "explicit Gremlins binary path (default: lookup gremlins on PATH)")
	fs.DurationVar(&opts.Timeout, "timeout", mutate.DefaultTimeout, "whole-invocation timeout (Go duration)")
	if code, done := parse(fs, args); done {
		return code
	}
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "base":
			opts.BaseSet = true
		case "timeout":
			opts.TimeoutSet = true
		}
	})
	//nolint:contextcheck // Options.Context carries ctx; Run defaults to Background only for direct API use without one
	out, code, err := mutate.Run(opts)
	return emit(out, code, err, stdout, stderr)
}

func runCompare(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("compare", stderr, "compare --baseline <before.json> --current <after.json> [--rename old=new] [--format text|json|markdown|summary]")
	var baselinePath, currentPath, format string
	var renameFlags stringList
	fs.StringVar(&baselinePath, "baseline", "", "baseline audit JSON report (required)")
	fs.StringVar(&currentPath, "current", "", "current audit JSON report (required)")
	fs.Var(&renameFlags, "rename", "old=new path mapping applied to baseline findings (repeatable)")
	fs.StringVar(&format, "format", "text", "text | json | markdown | summary")
	if code, done := parse(fs, args); done {
		return code
	}
	if baselinePath == "" || currentPath == "" {
		return emit("", 2, errors.New("--baseline and --current are required"), stdout, stderr)
	}
	renames := map[string]string{}
	for _, item := range renameFlags {
		oldP, newP, ok := strings.Cut(item, "=")
		if !ok || strings.TrimSpace(oldP) == "" || strings.TrimSpace(newP) == "" {
			return emit("", 2, fmt.Errorf("invalid --rename %q (want old=new)", item), stdout, stderr)
		}
		renames[oldP] = newP
	}
	baseRep, err := report.LoadComparableReport(baselinePath)
	if err != nil {
		return emit("", 2, fmt.Errorf("baseline: %w", err), stdout, stderr)
	}
	curRep, err := report.LoadComparableReport(currentPath)
	if err != nil {
		return emit("", 2, fmt.Errorf("current: %w", err), stdout, stderr)
	}
	cmp := report.CompareReports(baseRep, curRep, renames)
	switch format {
	case "", "text":
		return emit(report.RenderComparisonText(cmp), 0, nil, stdout, stderr)
	case "json":
		data, err := report.RenderComparisonJSON(cmp)
		if err != nil {
			return emit("", 2, err, stdout, stderr)
		}
		return emit(string(data), 0, nil, stdout, stderr)
	case "markdown", "summary":
		return emit(report.RenderComparisonMarkdown(cmp), 0, nil, stdout, stderr)
	default:
		return emit("", 2, fmt.Errorf("invalid --format %q (want text, json, markdown or summary)", format), stdout, stderr)
	}
}
