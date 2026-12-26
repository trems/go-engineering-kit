// Package runner orchestrates lint, archcheck, and architecture checks across
// one or more Go modules.
package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"go-engineering-kit/kit/internal/diff"
	"go-engineering-kit/kit/internal/modules"
	"go-engineering-kit/kit/internal/report"
	"go-engineering-kit/kit/internal/severity"
)

// Result is the outcome of one external command.
type Result struct {
	Stdout   []byte
	Stderr   []byte
	ExitCode int
	Err      error
}

// Executor runs an external command in dir with env bound to ctx.
type Executor interface {
	Run(ctx context.Context, dir string, env []string, name string, args ...string) Result
}

// OSExecutor runs commands via os/exec.
type OSExecutor struct{}

// Run implements Executor. Child processes run in their own process group so
// context cancellation kills the whole tree, including grandchildren.
func (OSExecutor) Run(ctx context.Context, dir string, env []string, name string, args ...string) Result {
	if err := ctx.Err(); err != nil {
		return Result{ExitCode: -1, Err: err}
	}
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	if env != nil {
		cmd.Env = env
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		return err
	}
	// shortcut: WaitDelay turns a leaked grandchild holding pipes open into a fail-closed exit 2.
	cmd.WaitDelay = 2 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	res := Result{Stdout: stdout.Bytes(), Stderr: stderr.Bytes()}
	if ctx.Err() != nil {
		res.ExitCode = -1
		res.Err = ctx.Err()
		return res
	}
	if err == nil {
		return res
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		res.ExitCode = ee.ExitCode()
		return res
	}
	res.ExitCode = -1
	res.Err = err
	return res
}

// Options configures all runner commands.
type Options struct {
	Dir                  string
	Base                 string
	Profile              string
	Config               string
	ArchcheckConfig      string
	ArchcheckBin         string
	KitRoot              string
	Tags                 string
	WholeFiles           bool
	MultiModule          string
	RunTaggedTests       bool
	SeverityConfig       string
	RuleSeverity         []string
	FailOnAdvisory       bool
	AllowParallelRunners bool
	ReportOnly           bool
	DesignMetrics        bool
	Fast                 bool
	FailOnGate           bool
	NoGateIntegrity      bool
	Format               string
	Env                  []string
	Exec                 Executor
	Stderr               io.Writer
	Context              context.Context
}

type prepared struct {
	opts           Options
	root           string
	gitRoot        string
	repoRoot       string
	env            []string
	tags           []string
	exec           Executor
	mods           []modules.Module
	discoveredMods []modules.Module
	goWorkPath     string
	goWorkMissing  []string
	goWorkInvalid  []string
	kitRoot        string
	format         string
	ctx            context.Context
}

func envValue(env []string, key string) string {
	prefix := key + "="
	for i := len(env) - 1; i >= 0; i-- {
		if strings.HasPrefix(env[i], prefix) {
			return env[i][len(prefix):]
		}
	}
	return ""
}

func getenvFunc(env []string) func(string) string {
	return func(key string) string { return envValue(env, key) }
}

// ParseTags splits a comma/space separated tag list, deduplicating.
func ParseTags(s string) []string {
	fields := strings.FieldsFunc(s, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n'
	})
	seen := map[string]bool{}
	var out []string
	for _, f := range fields {
		f = strings.Trim(strings.TrimSpace(f), `"'`)
		if f == "" || seen[f] {
			continue
		}
		seen[f] = true
		out = append(out, f)
	}
	return out
}

// ResolveTags resolves build tags: --tags, then KIT_GO_TAGS, then -tags in GOFLAGS.
func ResolveTags(flagValue string, env []string) []string {
	if strings.TrimSpace(flagValue) != "" {
		return ParseTags(flagValue)
	}
	if v := strings.TrimSpace(envValue(env, "KIT_GO_TAGS")); v != "" {
		return ParseTags(v)
	}
	if v := strings.TrimSpace(envValue(env, "GOFLAGS")); v != "" {
		return ParseTags(extractGOFLAGSTags(v))
	}
	return nil
}

func extractGOFLAGSTags(goflags string) string {
	tokens := splitShellish(goflags)
	var collected []string
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if strings.HasPrefix(tok, "-tags=") {
			collected = append(collected, strings.TrimPrefix(tok, "-tags="))
		} else if strings.HasPrefix(tok, "--tags=") {
			collected = append(collected, strings.TrimPrefix(tok, "--tags="))
		} else if tok == "-tags" || tok == "--tags" {
			if i+1 < len(tokens) {
				i++
				collected = append(collected, tokens[i])
			}
		}
	}
	return strings.Join(collected, " ")
}

func splitShellish(s string) []string {
	var out []string
	var cur strings.Builder
	var quote rune
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
	}
	for _, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote = r
		case r == ' ' || r == '\t' || r == '\n':
			flush()
		default:
			cur.WriteRune(r)
		}
	}
	flush()
	return out
}

// EnvWithGOFLAGSTags returns env with GOFLAGS carrying -tags=<tags>, preserving
// other GOFLAGS tokens and not mutating the input slice.
func EnvWithGOFLAGSTags(env []string, tags []string) []string {
	if len(tags) == 0 {
		return env
	}
	existing := envValue(env, "GOFLAGS")
	var kept []string
	tokens := splitShellishKeepQuotes(existing)
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if strings.HasPrefix(tok, "-tags=") || strings.HasPrefix(tok, "--tags=") {
			continue
		}
		if tok == "-tags" || tok == "--tags" {
			i++
			continue
		}
		kept = append(kept, tok)
	}
	kept = append(kept, "-tags="+strings.Join(tags, ","))
	newVal := strings.Join(kept, " ")
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if strings.HasPrefix(kv, "GOFLAGS=") {
			continue
		}
		out = append(out, kv)
	}
	out = append(out, "GOFLAGS="+newVal)
	return out
}

// EnvWithoutGOFLAGSTags returns env with every -tags/--tags token removed
// from GOFLAGS, preserving all other tokens (quoting included) and not
// mutating the input slice.
func EnvWithoutGOFLAGSTags(env []string) []string {
	existing := envValue(env, "GOFLAGS")
	if existing == "" {
		return env
	}
	var kept []string
	tokens := splitShellishKeepQuotes(existing)
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if strings.HasPrefix(tok, "-tags=") || strings.HasPrefix(tok, "--tags=") {
			continue
		}
		if tok == "-tags" || tok == "--tags" {
			i++
			continue
		}
		kept = append(kept, tok)
	}
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if strings.HasPrefix(kv, "GOFLAGS=") {
			continue
		}
		out = append(out, kv)
	}
	if len(kept) > 0 {
		out = append(out, "GOFLAGS="+strings.Join(kept, " "))
	}
	return out
}

// splitShellishKeepQuotes splits on whitespace like splitShellish but keeps
// quote characters inside tokens, so rejoining with spaces is lossless for
// quoted values such as -gcflags='all=-N -l'.
func splitShellishKeepQuotes(s string) []string {
	var out []string
	var cur strings.Builder
	var quote rune
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
	}
	for _, r := range s {
		switch {
		case quote != 0:
			cur.WriteRune(r)
			if r == quote {
				quote = 0
			}
		case r == '\'' || r == '"':
			quote = r
			cur.WriteRune(r)
		case r == ' ' || r == '\t' || r == '\n':
			flush()
		default:
			cur.WriteRune(r)
		}
	}
	flush()
	return out
}

// BuildGoVetArgs builds go vet argv with tags propagated.
func BuildGoVetArgs(tags []string) []string {
	args := []string{"vet"}
	if len(tags) > 0 {
		args = append(args, "-tags="+strings.Join(tags, ","))
	}
	return append(args, "./...")
}

// BuildGoTestArgs builds go test argv with tags and an optional -run pattern.
func BuildGoTestArgs(tags []string, runPattern string) []string {
	args := []string{"test"}
	if len(tags) > 0 {
		args = append(args, "-tags="+strings.Join(tags, ","))
	}
	if runPattern != "" {
		args = append(args, "-run", runPattern)
	}
	return append(args, "./...")
}

// BuildGolangciArgs builds the golangci-lint argv. When newFromRev is non-empty
// it enables incremental mode; wholeFiles is only applied with newFromRev.
func BuildGolangciArgs(config string, allowParallel bool, tags []string, newFromRev string, wholeFiles bool, jsonPath string) []string {
	args := []string{"run"}
	if config != "" {
		args = append(args, "-c", config)
	}
	if allowParallel {
		args = append(args, "--allow-parallel-runners")
	}
	if len(tags) > 0 {
		args = append(args, "--build-tags="+strings.Join(tags, ","))
	}
	// Force read-only mode, enforce exit code 1 on issues, disable issue limits
	// and local incremental filters, and neutralize every configured output
	// format so a local .golangci.yml cannot mutate files or hide new issues.
	args = append(args,
		"--fix=false",
		"--issues-exit-code=1",
		"--new=false",
		"--new-from-patch=",
		"--new-from-merge-base=",
		"--max-same-issues=0",
		"--max-issues-per-linter=0",
		"--uniq-by-line=false",
		"--show-stats=false",
		"--output.json.path="+jsonPath,
		"--output.text.path=/dev/null",
		"--output.tab.path=/dev/null",
		"--output.html.path=/dev/null",
		"--output.checkstyle.path=/dev/null",
		"--output.code-climate.path=/dev/null",
		"--output.junit-xml.path=/dev/null",
		"--output.teamcity.path=/dev/null",
		"--output.sarif.path=/dev/null",
	)
	if newFromRev != "" {
		args = append(args, "--new-from-rev="+newFromRev)
		if wholeFiles {
			args = append(args, "--whole-files")
		}
	} else {
		args = append(args, "--new-from-rev=")
	}
	args = append(args, "./...")
	return args
}

func (p *prepared) resolveGolangciConfig(m modules.Module) (string, error) {
	if p.opts.Config != "" {
		return p.opts.Config, nil
	}
	if cfg := modules.ResolveGolangciConfig(m.AbsDir, p.root); cfg != "" {
		return cfg, nil
	}
	if p.kitRoot != "" {
		candidate := filepath.Join(p.kitRoot, "profiles", p.opts.Profile, ".golangci.yml")
		if fi, err := os.Stat(candidate); err == nil && !fi.IsDir() {
			return candidate, nil
		}
	}
	// No kit checkout: the profile embedded in the gek binary is the final
	// fallback (runGolangci materializes it into a temp file).
	return embeddedConfigPath(p.opts.Profile), nil
}

func (p *prepared) resolveArchcheckConfig(m modules.Module) string {
	if p.opts.ArchcheckConfig != "" {
		return p.opts.ArchcheckConfig
	}
	return modules.ResolveArchcheckConfig(m.AbsDir, p.root)
}

func (p *prepared) resolveArchcheckBin() (string, error) {
	if p.opts.ArchcheckBin != "" {
		return p.opts.ArchcheckBin, nil
	}
	if p.kitRoot != "" {
		candidate := filepath.Join(p.kitRoot, "bin", "archcheck")
		if fi, err := os.Stat(candidate); err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0 {
			return candidate, nil
		}
	}
	// A sibling archcheck next to the trusted gek binary wins over PATH;
	// cwd/bin/archcheck is deliberately never consulted (no implicit CWD
	// discovery).
	if exe, err := os.Executable(); err == nil {
		if resolved := diff.EvalSymlinks(exe); resolved != "" {
			exe = resolved
		}
		candidate := filepath.Join(filepath.Dir(exe), "archcheck")
		if fi, err := os.Stat(candidate); err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0 {
			return candidate, nil
		}
	}
	if bin, err := exec.LookPath("archcheck"); err == nil {
		return bin, nil
	}
	return "", errors.New("archcheck configured but no archcheck binary found; run 'make build-archcheck' or pass --archcheck-bin")
}

func prepare(opts Options, needGit bool, discover bool) (*prepared, error) {
	p := &prepared{opts: opts}
	if err := p.applyDefaults(); err != nil {
		return nil, err
	}
	if err := p.resolveRoot(); err != nil {
		return nil, err
	}
	if err := p.validateInputPaths(); err != nil {
		return nil, err
	}
	if err := p.resolveKitRoot(); err != nil {
		return nil, err
	}
	if err := p.setupExecEnv(); err != nil {
		return nil, err
	}
	if err := p.resolveGitRoots(needGit); err != nil {
		return nil, err
	}
	if discover {
		if err := p.discoverModules(); err != nil {
			return nil, err
		}
	}
	return p, nil
}

// applyDefaults fills unset options with documented defaults and validates
// the enum-valued ones.
func (p *prepared) applyDefaults() error {
	if p.opts.Context != nil {
		p.ctx = p.opts.Context
	} else {
		p.ctx = context.Background()
	}
	if err := p.ctx.Err(); err != nil {
		return err
	}
	if p.opts.Dir == "" {
		p.opts.Dir = "."
	}
	if p.opts.Profile == "" {
		p.opts.Profile = "standard"
	}
	if p.opts.MultiModule == "" {
		p.opts.MultiModule = "auto"
	}
	if p.opts.Format == "" {
		p.opts.Format = "text"
	}
	p.format = p.opts.Format
	switch p.opts.Format {
	case "text", "json", "markdown":
	default:
		return fmt.Errorf("invalid --format %q (want text, json or markdown)", p.opts.Format)
	}
	switch p.opts.Profile {
	case "minimal", "standard", "strict":
	default:
		return fmt.Errorf("unknown profile %q (want minimal, standard or strict)", p.opts.Profile)
	}
	switch p.opts.MultiModule {
	case "auto", "on", "off":
	default:
		return fmt.Errorf("invalid --multi-module %q (want auto, on or off)", p.opts.MultiModule)
	}
	return nil
}

// resolveRoot pins the target directory to its canonical absolute form.
func (p *prepared) resolveRoot() error {
	absDir, err := filepath.Abs(p.opts.Dir)
	if err != nil {
		return err
	}
	p.root = diff.EvalSymlinks(absDir)
	info, err := os.Stat(p.root)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("directory not found: %s", p.opts.Dir)
	}
	return nil
}

// validateInputPaths canonicalizes explicit input paths and checks that
// every configured file/binary exists.
func (p *prepared) validateInputPaths() error {
	p.prepareInputPaths()
	for _, item := range []struct {
		path string
		what string
	}{
		{p.opts.Config, "golangci-lint config"},
		{p.opts.ArchcheckConfig, "archcheck config"},
		{p.opts.SeverityConfig, "severity config"},
	} {
		if item.path == "" {
			continue
		}
		if fi, err := os.Stat(item.path); err != nil || fi.IsDir() {
			return fmt.Errorf("%s not found: %s", item.what, item.path)
		}
	}
	if p.opts.ArchcheckBin == "" {
		return nil
	}
	fi, err := os.Stat(p.opts.ArchcheckBin)
	if err != nil || fi.IsDir() || fi.Mode()&0o111 == 0 {
		return fmt.Errorf("archcheck binary not executable: %s", p.opts.ArchcheckBin)
	}
	return nil
}

// resolveKitRoot pins the kit root: only an explicit --kit-root. There is no
// implicit CWD/exe discovery: an arbitrary repo's cwd/profiles tree must
// never shadow the embedded assets, and cwd/bin/archcheck must never
// silently execute over the installed tool.
func (p *prepared) resolveKitRoot() error {
	if p.opts.KitRoot == "" {
		return nil
	}
	fi, err := os.Stat(p.opts.KitRoot)
	if err != nil || !fi.IsDir() {
		return fmt.Errorf("kit root not found: %s", p.opts.KitRoot)
	}
	p.kitRoot = diff.EvalSymlinks(p.opts.KitRoot)
	return nil
}

// setupExecEnv binds env, build tags, and the command executor, and
// validates the severity layering up front so misconfiguration fails
// before any tool runs.
func (p *prepared) setupExecEnv() error {
	if p.opts.Env != nil {
		p.env = p.opts.Env
	} else {
		p.env = os.Environ()
	}
	p.tags = ResolveTags(p.opts.Tags, p.env)
	p.exec = p.opts.Exec
	if p.exec == nil {
		p.exec = OSExecutor{}
	}
	_, err := severity.New("", p.opts.SeverityConfig, p.opts.RuleSeverity)
	return err
}

// resolveGitRoots locates the git work-tree root: required when the command
// needs git, optional otherwise (repoRoot falls back to the target dir).
func (p *prepared) resolveGitRoots(needGit bool) error {
	if needGit {
		gitRoot, err := diff.FindGitRoot(p.ctx, p.root)
		if err != nil {
			return err
		}
		p.gitRoot = gitRoot
		p.repoRoot = gitRoot
		return nil
	}
	if gitRoot, err := diff.FindGitRoot(p.ctx, p.root); err == nil {
		p.gitRoot = gitRoot
		p.repoRoot = gitRoot
	} else {
		p.repoRoot = p.root
	}
	return nil
}

// discoverModules runs module discovery and the go.work coverage scan.
func (p *prepared) discoverModules() error {
	all, err := modules.Discover(p.root)
	if err != nil {
		return err
	}
	p.discoveredMods = all
	mods, err := p.selectModules()
	if err != nil {
		return err
	}
	p.mods = mods
	if p.opts.MultiModule == "off" {
		return nil
	}
	goWorkPath, missing, invalid, err := modules.CheckGoWorkCoverage(p.root, p.discoveredMods)
	if err != nil {
		return err
	}
	p.goWorkPath, p.goWorkMissing, p.goWorkInvalid = goWorkPath, missing, invalid
	return nil
}

// selectModules resolves the active module list: the root module alone for
// --multi-module off, every discovered module otherwise.
func (p *prepared) selectModules() ([]modules.Module, error) {
	if p.opts.MultiModule == "off" {
		gomod := filepath.Join(p.root, "go.mod")
		mp, err := modules.ReadModulePath(gomod)
		if err != nil {
			return nil, fmt.Errorf("no go.mod in %s (use --dir to point at a Go module)", p.root)
		}
		return []modules.Module{{AbsDir: p.root, RelDir: ".", ModulePath: mp, GoModPath: gomod}}, nil
	}
	if len(p.discoveredMods) == 0 {
		return nil, fmt.Errorf("no Go modules found under %s", p.root)
	}
	return p.discoveredMods, nil
}

func (p *prepared) prepareInputPaths() {
	for _, item := range []struct {
		val   *string
		isDir bool
	}{
		{&p.opts.Config, false},
		{&p.opts.ArchcheckConfig, false},
		{&p.opts.ArchcheckBin, false},
		{&p.opts.KitRoot, true},
		{&p.opts.SeverityConfig, false},
	} {
		v := *item.val
		if v == "" {
			continue
		}
		if !filepath.IsAbs(v) {
			if abs, err := filepath.Abs(v); err == nil {
				v = abs
			}
		}
		if !item.isDir {
			v = diff.EvalSymlinks(v)
		}
		*item.val = v
	}
}

// formatGoWorkError renders go.work coverage problems (missing or invalid
// use entries) as one fail-closed error; nil when coverage is complete.
func formatGoWorkError(goWorkPath string, missing, invalid []string) error {
	if goWorkPath == "" || (len(missing) == 0 && len(invalid) == 0) {
		return nil
	}
	var parts []string
	if len(missing) > 0 {
		parts = append(parts, "missing use entries for "+strings.Join(missing, ", "))
	}
	if len(invalid) > 0 {
		parts = append(parts, "invalid use entries: "+strings.Join(invalid, ", "))
	}
	return fmt.Errorf("go.work %s does not cover every module: %s", goWorkPath, strings.Join(parts, "; "))
}

// formatOrphanError renders .go files under root belonging to no module as
// one fail-closed error; nil when there are none.
func formatOrphanError(root string, orphans []string) error {
	if len(orphans) == 0 {
		return nil
	}
	return fmt.Errorf("go files outside every discovered module under %s: %s", root, strings.Join(orphans, ", "))
}

// checkModuleCoverage is the single source of truth for module coverage
// (the `modules --check-coverage` gate for shell callers): a partial go.work
// or orphan .go files fail closed.
func checkModuleCoverage(root string, mods []modules.Module) error {
	goWorkPath, missing, invalid, err := modules.CheckGoWorkCoverage(root, mods)
	if err != nil {
		return err
	}
	var problems []string
	if err := formatGoWorkError(goWorkPath, missing, invalid); err != nil {
		problems = append(problems, err.Error())
	}
	orphans, err := modules.FindOrphanGoFiles(root, mods)
	if err != nil {
		return err
	}
	if err := formatOrphanError(root, orphans); err != nil {
		problems = append(problems, err.Error())
	}
	if len(problems) == 0 {
		return nil
	}
	return fmt.Errorf("module coverage check failed: %s — fix go.work/orphan files or pass --multi-module off", strings.Join(problems, "; "))
}

// moduleCoverageGuard fails closed (exit 2) when multi-module coverage is
// partial: a go.work that misses modules, names invalid use entries, or
// orphan .go files. Explicit --multi-module off opts out. It delegates to
// the shared checkModuleCoverage so Audit, CheckArchitecture, and the
// `modules --check-coverage` gate share ONE composition.
func (p *prepared) moduleCoverageGuard() error {
	if p.opts.MultiModule == "off" {
		return nil
	}
	return checkModuleCoverage(p.root, p.mods)
}

func (p *prepared) moduleLabels() []string {
	out := make([]string, 0, len(p.mods))
	for _, m := range p.mods {
		out = append(out, m.RelDir)
	}
	return out
}

func (p *prepared) moduleRepoPrefix(m modules.Module) string {
	if p.repoRoot == "" {
		return ""
	}
	rel, err := filepath.Rel(p.repoRoot, m.AbsDir)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return ""
	}
	return filepath.ToSlash(rel)
}

func (p *prepared) fileInModule(repoFile string, m modules.Module) bool {
	if repoFile == "" {
		return false
	}
	if filepath.IsAbs(repoFile) {
		rel, err := filepath.Rel(m.AbsDir, repoFile)
		return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}
	prefix := p.moduleRepoPrefix(m)
	if prefix == "" {
		return true
	}
	return repoFile == prefix || strings.HasPrefix(repoFile, prefix+"/")
}

// displayFile converts a repo-relative path to module-relative for a single
// module, or keeps repo-relative when multiple modules are present.
func (p *prepared) displayFile(repoFile string, m modules.Module) string {
	if filepath.IsAbs(repoFile) {
		if rel, err := filepath.Rel(m.AbsDir, repoFile); err == nil {
			repoFile = filepath.ToSlash(rel)
		}
	}
	if len(p.mods) != 1 {
		return repoFile
	}
	prefix := p.moduleRepoPrefix(m)
	if prefix != "" && strings.HasPrefix(repoFile, prefix+"/") {
		return strings.TrimPrefix(repoFile, prefix+"/")
	}
	return repoFile
}

func (p *prepared) packageOf(repoFile string, m modules.Module) string {
	f := repoFile
	prefix := p.moduleRepoPrefix(m)
	if prefix != "" && strings.HasPrefix(f, prefix+"/") {
		f = strings.TrimPrefix(f, prefix+"/")
	}
	dir := filepath.ToSlash(filepath.Dir(f))
	if dir == "" || dir == "." {
		return "."
	}
	return dir
}

// normalizeFinding fills module/package/file/category and severity. It returns
// the repo-relative path and whether the finding is kept (off rules dropped).
func (p *prepared) finalizeFinding(f report.Finding, rawFile string, m modules.Module, eng *severity.Engine) (report.Finding, string, bool) {
	repoFile := diff.NormalizeToRepo(p.repoRoot, m.AbsDir, rawFile)
	base := f.BaseRule
	if base == "" {
		base = severity.BaseRule(f.Rule)
	}
	lvl, _ := eng.Classify(f.Rule, base, f.TaggedSeverity)
	if lvl == severity.Off {
		return f, repoFile, false
	}
	f.Severity = string(lvl)
	f.Module = m.RelDir
	f.Category = report.Categorize(repoFile, p.repoRoot)
	f.Package = p.packageOf(repoFile, m)
	f.File = p.displayFile(repoFile, m)
	return f, repoFile, true
}

func (p *prepared) render(rep *report.Report) (string, error) {
	switch p.format {
	case "json":
		return report.RenderJSON(rep)
	case "markdown":
		return report.RenderMarkdown(rep), nil
	default:
		return report.RenderText(rep), nil
	}
}

func (p *prepared) baseEnv() []string {
	// Prevent git calls inside tools from rewriting .git/index stat-cache bytes.
	count := 0
	if raw := strings.TrimSpace(envValue(p.env, "GIT_CONFIG_COUNT")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 0 {
			count = n
		}
	}
	out := make([]string, 0, len(p.env)+4)
	for _, kv := range p.env {
		if strings.HasPrefix(kv, "GIT_OPTIONAL_LOCKS=") || strings.HasPrefix(kv, "GIT_CONFIG_COUNT=") {
			continue
		}
		out = append(out, kv)
	}
	out = append(out,
		"GIT_OPTIONAL_LOCKS=0",
		"GIT_CONFIG_COUNT="+strconv.Itoa(count+1),
		fmt.Sprintf("GIT_CONFIG_KEY_%d=diff.autoRefreshIndex", count),
		fmt.Sprintf("GIT_CONFIG_VALUE_%d=false", count),
	)
	return out
}

func (p *prepared) goflagsEnv() []string {
	return EnvWithGOFLAGSTags(p.baseEnv(), p.tags)
}

func runError(tool string, res Result, extra string) error {
	detail := strings.TrimSpace(string(res.Stderr))
	if detail == "" {
		detail = strings.TrimSpace(string(res.Stdout))
	}
	if res.Err != nil {
		return fmt.Errorf("%s failed to run: %w", tool, res.Err)
	}
	if extra != "" {
		extra = ": " + extra
	}
	if detail != "" {
		return fmt.Errorf("%s failed (exit %d)%s: %s", tool, res.ExitCode, extra, truncate(detail, 2000))
	}
	return fmt.Errorf("%s failed (exit %d)%s", tool, res.ExitCode, extra)
}

func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}

func dedupeFindings(findings []report.Finding) []report.Finding {
	seen := map[string]bool{}
	out := findings[:0]
	for _, f := range findings {
		key := f.Tool + "\x00" + f.Rule + "\x00" + f.File + "\x00" + strconv.Itoa(f.Line) + "\x00" + strconv.Itoa(f.Column) + "\x00" + f.Message
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, f)
	}
	return out
}
