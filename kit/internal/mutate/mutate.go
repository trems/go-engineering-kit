package mutate

import (
	"context"
	buildinfo "debug/buildinfo"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/trems/go-engineering-kit/kit/internal/diff"
	"github.com/trems/go-engineering-kit/kit/internal/modules"
	"github.com/trems/go-engineering-kit/kit/internal/runner"
)

// PinnedGremlinsVersion is the only Gremlins version `gek mutate` accepts.
const PinnedGremlinsVersion = "v0.10.2"

// GremlinsInstallHint is appended to every version/lookup failure so the fix
// is always one copy-paste away.
const GremlinsInstallHint = "go install github.com/go-gremlins/gremlins/cmd/gremlins@" + PinnedGremlinsVersion

// DefaultTimeout bounds the whole `gek mutate` invocation.
const DefaultTimeout = 10 * time.Minute

// MaxCompactHotspots caps LIVED/NOT COVERED hotspots in compact formats.
const MaxCompactHotspots = 10

// Report statuses.
const (
	StatusCompleted       = "completed"
	StatusNothingToMutate = "nothing-to-mutate"
	StatusNotMeasured     = "not-measured"
	StatusIncomplete      = "incomplete"
	StatusError           = "error"
)

// Modes.
const (
	modeDiff = "diff"
	modeAll  = "all"
)

// Options configures one `gek mutate` run.
type Options struct {
	Dir         string
	Base        string
	BaseSet     bool // --base was passed explicitly (even empty)
	All         bool
	Tags        string
	MultiModule string // auto | on | off (default auto)
	Format      string // text | json | markdown | summary | agent (default text)
	MinEfficacy float64
	GremlinsBin string
	Timeout     time.Duration
	TimeoutSet  bool
	Env         []string
	Context     context.Context
}

// gremlinsModulePath is the gremlins module path whose build metadata must
// match the pinned version (bi.Main for `go install ...@v0.10.2`, which
// reports `dev` from --version; bi.Deps for vendored/embedded builds).
const gremlinsModulePath = "github.com/go-gremlins/gremlins"

// caveat is rendered on every completed report: surviving mutants are
// evidence, not proof.
const caveat = "surviving mutant is evidence to inspect, not proof of a defect"

// contextOf resolves the run context: the caller-provided one, or Background
// for direct API use.
func contextOf(opts Options) context.Context {
	if opts.Context != nil {
		return opts.Context
	}
	return context.Background()
}

// validateRunOptions fails closed on invalid flags before touching git or
// any binary.
func validateRunOptions(opts *Options) error {
	if math.IsNaN(opts.MinEfficacy) || math.IsInf(opts.MinEfficacy, 0) || opts.MinEfficacy < 0 || opts.MinEfficacy > 100 {
		return fmt.Errorf("invalid --min-efficacy %v (want 0..100)", opts.MinEfficacy)
	}
	if opts.Timeout < 0 || (opts.TimeoutSet && opts.Timeout == 0) {
		return fmt.Errorf("invalid --timeout %s (must be positive)", opts.Timeout)
	}
	if opts.Format == "" {
		opts.Format = "text"
	}
	switch opts.Format {
	case "text", "json", "markdown", "summary", "agent":
	default:
		return fmt.Errorf("invalid --format %q (want text, json, markdown, summary or agent)", opts.Format)
	}
	if opts.MultiModule == "" {
		opts.MultiModule = "auto"
	}
	switch opts.MultiModule {
	case "auto", "on", "off":
	default:
		return fmt.Errorf("invalid --multi-module %q (want auto, on or off)", opts.MultiModule)
	}
	if opts.All && (opts.BaseSet || strings.TrimSpace(opts.Base) != "") {
		return errors.New("--all cannot be combined with --base (they select disjoint modes)")
	}
	if opts.Timeout <= 0 {
		opts.Timeout = DefaultTimeout
	}
	return nil
}

// envValue returns the last value for key in env, or "".
func envValue(env []string, key string) string {
	prefix := key + "="
	for i := len(env) - 1; i >= 0; i-- {
		if strings.HasPrefix(env[i], prefix) {
			return env[i][len(prefix):]
		}
	}
	return ""
}

// lookPathEnv resolves name against env's PATH only (absolute dirs): nothing
// resolves via the process PATH so explicit env stays authoritative.
func lookPathEnv(env []string, name string) string {
	for _, dir := range filepath.SplitList(envValue(env, "PATH")) {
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

// stripGremlinsEnv removes every GREMLINS_* variable: ambient settings were
// proven to override even an explicit --config.
func stripGremlinsEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if strings.HasPrefix(kv, "GREMLINS_") {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// resolveGremlinsBin canonicalizes the binary path: an explicit bare name
// resolves against env's PATH, a relative path against the caller's working
// directory — so the same absolute binary is used for --version and for every
// module invocation inside the chdir'd snapshot.
func resolveGremlinsBin(opts Options, env []string) (string, error) {
	bin := opts.GremlinsBin
	if bin == "" {
		bin = lookPathEnv(env, "gremlins")
		if bin == "" {
			return "", fmt.Errorf("gremlins not found on PATH. Install the pinned version: %s", GremlinsInstallHint)
		}
		return bin, nil
	}
	if !filepath.IsAbs(bin) && !strings.ContainsRune(bin, filepath.Separator) {
		// Bare binary name: resolve against env's PATH only — never fall
		// back to the caller's working directory.
		p := lookPathEnv(env, bin)
		if p == "" {
			return "", fmt.Errorf("gremlins binary %q not found on PATH. Install the pinned version: %s", bin, GremlinsInstallHint)
		}
		return p, nil
	}
	abs, err := filepath.Abs(bin)
	if err != nil {
		return "", fmt.Errorf("resolve --gremlins-bin %s: %w", bin, err)
	}
	return abs, nil
}

// buildinfoGremlinsVersion reads Go build metadata for bin and requires the
// binary's main module to be the gremlins module itself (a `go install
// github.com/go-gremlins/gremlins/cmd/gremlins@v0.10.2` build, which reports
// `dev` from --version) with no replace directive. Wrapper binaries that
// merely import gremlins (bi.Main naming a different module) are rejected.
func buildinfoGremlinsVersion(bin string) (version string, found, readOK bool) {
	bi, err := buildinfo.ReadFile(bin)
	if err != nil {
		return "", false, false
	}
	if bi.Main.Path == gremlinsModulePath && bi.Main.Replace == nil {
		return bi.Main.Version, true, true
	}
	return "", false, true
}

// gremlinsVersionError verifies the binary is exactly Gremlins v0.10.2,
// cross-checking the --version banner against Go build metadata when the
// binary carries any: a readable buildinfo must name the pinned gremlins
// module, and a dev banner is only accepted with matching build metadata.
func gremlinsVersionError(ctx context.Context, exec runner.Executor, env []string, bin string) error {
	res := exec.Run(ctx, "", env, bin, "--version")
	if res.Err != nil {
		return fmt.Errorf("gremlins --version failed for %s: %w. Install the pinned version: %s", bin, res.Err, GremlinsInstallHint)
	}
	if res.ExitCode != 0 {
		return fmt.Errorf("gremlins --version exited %d for %s. Install the pinned version: %s", res.ExitCode, bin, GremlinsInstallHint)
	}
	return verifyGremlinsBanner(bin, firstLine(string(res.Stdout)))
}

// verifyGremlinsBanner validates one captured --version banner against the
// pin and the binary's build metadata.
func verifyGremlinsBanner(bin, banner string) error {
	ver, ok := bannerVersion(banner)
	if !ok {
		return fmt.Errorf("unrecognized gremlins version banner %q from %s. Install the pinned version: %s", banner, bin, GremlinsInstallHint)
	}
	biVer, biFound, biRead := buildinfoGremlinsVersion(bin)
	if biRead {
		if !biFound || biVer != PinnedGremlinsVersion {
			got := "no gremlins module in build info"
			if biFound {
				got = biVer
			}
			return fmt.Errorf("gremlins %s build info identifies %s, want %s (banner %q). Install the pinned version: %s",
				bin, got, PinnedGremlinsVersion, banner, GremlinsInstallHint)
		}
		if ver != PinnedGremlinsVersion && ver != "dev" {
			return fmt.Errorf("gremlins %s banner reports %s but build info identifies %s — contradictory version. Install the pinned version: %s",
				bin, ver, biVer, GremlinsInstallHint)
		}
		return nil
	}
	if ver != PinnedGremlinsVersion {
		return fmt.Errorf("gremlins %s reports version %s, want %s. Install the pinned version: %s", bin, ver, PinnedGremlinsVersion, GremlinsInstallHint)
	}
	return nil
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return s
}

// bannerVersion extracts the version token from "gremlins version X ...".
func bannerVersion(banner string) (string, bool) {
	rest, ok := strings.CutPrefix(banner, "gremlins version ")
	if !ok {
		return "", false
	}
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return "", false
	}
	return fields[0], true
}

// resolveRoot pins the target directory to its canonical absolute form.
func resolveRoot(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	root := diff.EvalSymlinks(abs)
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("directory not found: %s", dir)
	}
	return root, nil
}

// copyTree copies src (including .git history) into dst with ctx
// cancellation. Symlinks are recreated only when they are relative and
// resolve inside src; absolute, dangling, cyclic, and escaping links fail
// closed. A `.git` regular file (linked worktree pointer) is materialized as
// self-contained snapshot git metadata instead of being copied verbatim.
func copyTree(ctx context.Context, src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		rel, relErr := filepath.Rel(src, p)
		if relErr != nil {
			return relErr
		}
		target := filepath.Join(dst, rel)
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			return copySymlink(p, rel, target, src)
		case d.IsDir():
			return os.MkdirAll(target, 0o755)
		case rel == ".git" && d.Type().IsRegular():
			// Top-level linked-worktree pointer: .git is a file into the
			// caller's repository — never copy it verbatim. Nested files
			// named .git (e.g. submodule pointers) fall through to the
			// regular-file copy below.
			return materializeWorktreeGit(ctx, p, dst)
		case !d.Type().IsRegular():
			return fmt.Errorf("unsupported non-regular file in snapshot: %s", rel)
		default:
			return copyRegularFile(p, target)
		}
	})
}

// copySymlink recreates one relative, in-repo symlink; anything absolute,
// dangling, cyclic, or escaping fails closed.
func copySymlink(p, rel, target, src string) error {
	link, err := os.Readlink(p)
	if err != nil {
		return err
	}
	if filepath.IsAbs(link) {
		return fmt.Errorf("symlink %s has an absolute target (%s) — refusing to snapshot it", rel, link)
	}
	resolved, err := filepath.EvalSymlinks(filepath.Join(filepath.Dir(p), link))
	if err != nil {
		return fmt.Errorf("symlink %s is dangling or cyclic (%s)", rel, link)
	}
	if !withinDir(src, resolved) {
		return fmt.Errorf("symlink %s escapes the repository root (%s)", rel, link)
	}
	return os.Symlink(link, target)
}

func copyRegularFile(p, target string) error {
	info, err := dInfo(p)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	return os.WriteFile(target, data, info.Mode().Perm())
}

func dInfo(p string) (fs.FileInfo, error) {
	return os.Lstat(p)
}

// materializeWorktreeGit replaces a linked worktree's top-level `.git`
// pointer file with a self-contained snapshot `.git` directory: a copy of the
// common git dir (objects, refs, config), the worktree's HEAD and index, and
// no path pointing back at the caller's repository.
func materializeWorktreeGit(ctx context.Context, ptrFile, snapRoot string) error {
	data, err := os.ReadFile(ptrFile)
	if err != nil {
		return err
	}
	gitdir, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir:")
	if !ok {
		return fmt.Errorf("unrecognized .git pointer file in snapshot source")
	}
	gitdir = strings.TrimSpace(gitdir)
	if !filepath.IsAbs(gitdir) {
		gitdir = filepath.Join(filepath.Dir(ptrFile), gitdir)
	}
	gitdir, err = filepath.EvalSymlinks(gitdir)
	if err != nil {
		return fmt.Errorf("resolve worktree gitdir: %w", err)
	}
	common := gitdir
	if c, cerr := os.ReadFile(filepath.Join(gitdir, "commondir")); cerr == nil {
		cc := strings.TrimSpace(string(c))
		if filepath.IsAbs(cc) {
			common = cc
		} else {
			common = filepath.Clean(filepath.Join(gitdir, cc))
		}
	} else if !errors.Is(cerr, fs.ErrNotExist) {
		return fmt.Errorf("read worktree commondir: %w", cerr)
	}
	common, err = filepath.EvalSymlinks(common)
	if err != nil {
		return fmt.Errorf("resolve worktree common git dir: %w", err)
	}
	snapGit := filepath.Join(snapRoot, ".git")
	if err := copyTree(ctx, common, snapGit); err != nil {
		return fmt.Errorf("materialize snapshot git dir: %w", err)
	}
	// Stale worktree registrations reference the caller's paths.
	if err := os.RemoveAll(filepath.Join(snapGit, "worktrees")); err != nil {
		return err
	}
	// External object stores and a caller-pointing core.worktree would let
	// the snapshot read (or resolve against) the caller's live repository.
	if err := checkSnapshotGitIsolation(snapGit); err != nil {
		return err
	}
	if err := copyRegularFile(filepath.Join(gitdir, "HEAD"), filepath.Join(snapGit, "HEAD")); err != nil {
		return fmt.Errorf("materialize snapshot git HEAD: %w", err)
	}
	if err := copyRegularFile(filepath.Join(gitdir, "index"), filepath.Join(snapGit, "index")); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("materialize snapshot git index: %w", err)
		}
		// A freshly created worktree may have no index yet.
		_ = os.Remove(filepath.Join(snapGit, "index"))
	}
	return nil
}

// checkSnapshotGitIsolation fails closed when the copied common git dir would
// pull objects or worktree resolution from outside the snapshot.
func checkSnapshotGitIsolation(snapGit string) error {
	if _, err := os.Stat(filepath.Join(snapGit, "objects", "info", "alternates")); err == nil {
		return fmt.Errorf("snapshot git dir declares objects/info/alternates (external object store)")
	}
	config, err := os.ReadFile(filepath.Join(snapGit, "config"))
	if err != nil {
		return err
	}
	section := ""
	for _, line := range strings.Split(string(config), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.Trim(strings.ToLower(line), "[]")
			continue
		}
		if section == "core" {
			key, _, _ := strings.Cut(line, "=")
			if strings.EqualFold(strings.TrimSpace(key), "worktree") {
				return fmt.Errorf("snapshot git config declares core.worktree (caller worktree escape)")
			}
		}
	}
	return nil
}

// withinDir reports whether path lies inside dir (or is dir itself).
func withinDir(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// checkEscapingConfigs rejects go.mod replace directives and go.work
// use/replace entries whose local paths leave the repository root, before any
// snapshot is made or tool is run.
func checkEscapingConfigs(ctx context.Context, root string) error {
	var firstFailure error
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if d.IsDir() {
			if p != root && isSkipConfigDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if firstFailure == nil {
			switch filepath.Base(p) {
			case "go.mod":
				firstFailure = checkGoModReplaces(p, root)
			case "go.work":
				firstFailure = checkGoWorkEntries(p, root)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return firstFailure
}

func isSkipConfigDir(name string) bool {
	switch name {
	case ".git", "vendor", "testdata", "node_modules":
		return true
	}
	return false
}

// stripGoComment removes a `//` comment that is not inside a quoted string.
func stripGoComment(line string) string {
	var quote byte
	for i := 0; i < len(line); i++ {
		c := line[i]
		if quote != 0 {
			if c == '\\' {
				i++
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		switch {
		case c == '"' || c == '`' || c == '\'':
			quote = c
		case c == '/' && i+1 < len(line) && line[i+1] == '/':
			return line[:i]
		}
	}
	return line
}

// checkGoModReplaces scans go.mod replace targets; local (path) targets must
// stay inside root. Comment lines mentioning replace are ignored.
func checkGoModReplaces(path, root string) error {
	lines, err := readLines(path)
	if err != nil {
		return err
	}
	for _, line := range lines {
		stripped := strings.TrimSpace(stripGoComment(line))
		_, target, ok := strings.Cut(stripped, "=>")
		if !ok {
			continue
		}
		if err := checkLocalPathTarget(target, filepath.Dir(path), root, "go.mod replace"); err != nil {
			return err
		}
	}
	return nil
}

// checkGoWorkEntries scans go.work use and replace entries against root.
func checkGoWorkEntries(path, root string) error {
	uses, err := modules.ParseGoWork(path)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	for _, use := range uses {
		abs := use
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(dir, abs)
		}
		if !withinDir(root, filepath.Clean(abs)) {
			return fmt.Errorf("go.work use entry %s escapes the repository root", use)
		}
	}
	lines, err := readLines(path)
	if err != nil {
		return err
	}
	for _, line := range lines {
		stripped := strings.TrimSpace(stripGoComment(line))
		_, target, ok := strings.Cut(stripped, "=>")
		if !ok {
			continue
		}
		if err := checkLocalPathTarget(target, dir, root, "go.work replace"); err != nil {
			return err
		}
	}
	return nil
}

// checkLocalPathTarget validates one replace target: only local paths
// (./, ../, /) are constrained; module-path targets are fine.
func checkLocalPathTarget(raw, baseDir, root, what string) error {
	target := strings.TrimSpace(raw)
	target = strings.Trim(target, "`\"")
	if target == "" {
		return nil
	}
	if !strings.HasPrefix(target, ".") && !filepath.IsAbs(target) {
		return nil
	}
	abs := target
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(baseDir, abs)
	}
	if !withinDir(root, filepath.Clean(abs)) {
		return fmt.Errorf("%s target %s escapes the repository root", what, target)
	}
	return nil
}

func readLines(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return strings.Split(string(data), "\n"), nil
}

// moduleRun is one gremlins invocation over one module.
type moduleRun struct {
	mod   modules.Module
	files []string
}

// Run executes the full `gek mutate` flow and returns the rendered report,
// the process exit code (0 pass, 1 below --min-efficacy, 2 fail-closed), and
// an error for the exit-2 cases. The whole invocation — version probe, git
// resolution, snapshot copy, and all module runs — is bounded by --timeout.
func Run(opts Options) (string, int, error) {
	ctx := contextOf(opts)
	if err := ctx.Err(); err != nil {
		return "", 2, err
	}
	if opts.Dir == "" {
		opts.Dir = "."
	}
	if err := validateRunOptions(&opts); err != nil {
		return "", 2, err
	}
	runCtx, cancel := context.WithTimeout(ctx, opts.Timeout)
	defer cancel()

	env := opts.Env
	if env == nil {
		env = os.Environ()
	}
	childEnv := stripGremlinsEnv(env)
	exec := runner.OSExecutor{}

	bin, err := resolveGremlinsBin(opts, env)
	if err != nil {
		return "", 2, err
	}
	if err := gremlinsVersionError(runCtx, exec, env, bin); err != nil {
		return "", 2, err
	}

	root, err := resolveRoot(opts.Dir)
	if err != nil {
		return "", 2, err
	}

	mode := modeDiff
	scanRoot := root
	mergeBase := ""
	var changedGo []string
	if opts.All {
		mode = modeAll
	} else {
		scanRoot, mergeBase, changedGo, err = resolveDiffScope(runCtx, env, root, opts)
		if err != nil {
			return "", 2, err
		}
		sort.Strings(changedGo)
		if scanRoot != root {
			changedGo = filterWithinDir(changedGo, scanRoot, root)
		}
	}
	if err := checkEscapingConfigs(runCtx, scanRoot); err != nil {
		return "", 2, err
	}

	runs, err := planModuleRuns(opts, scanRoot, root, changedGo)
	if err != nil {
		return "", 2, err
	}

	rep, err := executeRuns(runCtx, exec, runParams{
		opts: opts, scanRoot: scanRoot, env: childEnv, bin: bin,
		mode: mode, mergeBase: mergeBase, runs: runs,
	})
	if err != nil {
		return renderFailureReport(runCtx, rep, opts.Format, err)
	}
	Aggregate(rep, opts.MinEfficacy)
	out, err := Render(rep, opts.Format)
	if err != nil {
		return "", 2, err
	}
	return out, rep.ExitCode, nil
}

// renderFailureReport renders the partial report for a failed run: timeout
// or cancellation yields StatusIncomplete, anything else StatusError — both
// exit 2 with the reason attached. Completed module results are folded into
// totals/files/hotspots; failed and unrun modules stay listed in Modules.
func renderFailureReport(runCtx context.Context, rep *Report, format string, err error) (string, int, error) {
	if rep == nil {
		return "", 2, err
	}
	if runCtx.Err() != nil {
		rep.Status = StatusIncomplete
		rep.Reason = fmt.Sprintf("run incomplete (timeout or cancellation): %v", err)
	} else {
		rep.Status = StatusError
		rep.Reason = err.Error()
	}
	rep.ExitCode = 2
	foldModules(rep)
	rep.Efficacy = pct(rep.Totals.Killed, rep.Totals.Killed+rep.Totals.Lived)
	rep.Coverage = pct(rep.Totals.Killed+rep.Totals.Lived, rep.Totals.InScope)
	out, rerr := Render(rep, format)
	if rerr != nil {
		return "", 2, errors.Join(err, rerr)
	}
	return out, 2, err
}

// resolveDiffScope resolves the diff-mode scope: git root, merge-base and the
// sorted repo-relative changed .go files. The scan root is the git root (the
// snapshot must carry the whole repo with history) even when --dir points at
// a nested module directory; the caller scopes changed files to --dir.
func resolveDiffScope(ctx context.Context, env []string, root string, opts Options) (scanRoot, mergeBase string, changedGo []string, err error) {
	gitRoot, err := diff.FindGitRoot(ctx, root)
	if err != nil {
		return "", "", nil, err
	}
	getenv := func(key string) string { return envValue(env, key) }
	bl, err := diff.ResolveBaseline(ctx, gitRoot, opts.Base, getenv)
	if err != nil {
		return "", "", nil, err
	}
	if bl.Shallow {
		return "", "", nil, fmt.Errorf("shallow clone: mutation testing needs full history for the merge-base (git fetch --unshallow or GIT_DEPTH: 0)")
	}
	set, err := diff.Compute(ctx, gitRoot, bl.MergeBase)
	if err != nil {
		return "", "", nil, err
	}
	return gitRoot, bl.MergeBase, set.GoFiles(), nil
}

// filterWithinDir keeps only repo-relative changed files inside dir.
func filterWithinDir(files []string, scanRoot, dir string) []string {
	out := make([]string, 0, len(files))
	for _, f := range files {
		if withinDir(dir, filepath.Join(scanRoot, f)) {
			out = append(out, f)
		}
	}
	return out
}

// runParams carries the validated inputs to executeRuns.
type runParams struct {
	opts      Options
	scanRoot  string // snapshot source: git root (diff mode) or --dir (all mode)
	env       []string
	bin       string
	mode      string
	mergeBase string
	runs      []moduleRun
}

// planModuleRuns maps changed .go files onto discovered modules (diff mode)
// or selects every module (all mode). Partial go.work coverage and orphan
// .go files fail closed in both modes (multi-module auto/on).
func planModuleRuns(opts Options, scanRoot, dir string, changedGo []string) ([]moduleRun, error) {
	if opts.MultiModule == "off" {
		return singleModuleRun(dir, changedGo)
	}
	mods, err := modules.Discover(scanRoot)
	if err != nil {
		return nil, err
	}
	if err := checkModuleCoverage(scanRoot, mods); err != nil {
		return nil, err
	}
	if opts.All {
		if len(mods) == 0 {
			return nil, fmt.Errorf("no Go modules found under %s", scanRoot)
		}
		runs := make([]moduleRun, 0, len(mods))
		for _, m := range mods {
			runs = append(runs, moduleRun{mod: m})
		}
		return runs, nil
	}
	return assignChangedFiles(mods, scanRoot, changedGo)
}

// checkModuleCoverage fails closed on partial go.work coverage or orphan .go
// files, mirroring the shared runner gate.
func checkModuleCoverage(scanRoot string, mods []modules.Module) error {
	goWorkPath, missing, invalid, err := modules.CheckGoWorkCoverage(scanRoot, mods)
	if err != nil {
		return err
	}
	if goWorkPath != "" && (len(missing) > 0 || len(invalid) > 0) {
		return fmt.Errorf("go.work %s does not cover every module (missing: %v, invalid: %v)", goWorkPath, missing, invalid)
	}
	orphans, err := modules.FindOrphanGoFiles(scanRoot, mods)
	if err != nil {
		return err
	}
	if len(orphans) > 0 {
		return fmt.Errorf("go files outside every discovered module under %s: %s", scanRoot, strings.Join(orphans, ", "))
	}
	return nil
}

// singleModuleRun is the --multi-module off path: the module at dir owns all
// changed files.
func singleModuleRun(dir string, changedGo []string) ([]moduleRun, error) {
	gomod := filepath.Join(dir, "go.mod")
	mp, err := modules.ReadModulePath(gomod)
	if err != nil {
		return nil, fmt.Errorf("no go.mod in %s (--multi-module off needs a root module)", dir)
	}
	return []moduleRun{{mod: modules.Module{AbsDir: dir, RelDir: ".", ModulePath: mp, GoModPath: gomod}, files: changedGo}}, nil
}

// assignChangedFiles groups changed .go files by their owning module; a
// changed file outside every module fails closed.
func assignChangedFiles(mods []modules.Module, scanRoot string, changedGo []string) ([]moduleRun, error) {
	byModule := map[*modules.Module]*moduleRun{}
	var order []*moduleRun
	for _, f := range changedGo {
		m := modules.ForFile(mods, scanRoot, filepath.Join(scanRoot, f))
		if m == nil {
			return nil, fmt.Errorf("changed go file outside every discovered module under %s: %s (fix module coverage or pass --multi-module off)", scanRoot, f)
		}
		run := byModule[m]
		if run == nil {
			run = &moduleRun{mod: *m}
			byModule[m] = run
			order = append(order, run)
		}
		run.files = append(run.files, f)
	}
	runs := make([]moduleRun, 0, len(order))
	for _, run := range order {
		runs = append(runs, *run)
	}
	return runs, nil
}

// executeRuns snapshots the repository, runs gremlins per module serially
// under the whole-run timeout, and parses each report. The partial report is
// returned alongside any error so completed module results survive.
func executeRuns(ctx context.Context, exec runner.Executor, p runParams) (*Report, error) {
	rep := &Report{
		Mode:            p.mode,
		Dir:             p.opts.Dir,
		MultiModule:     p.opts.MultiModule,
		Timeout:         p.opts.Timeout.String(),
		GremlinsVersion: PinnedGremlinsVersion,
		Modules:         []ModuleResult{},
		Files:           []FileSummary{},
		Hotspots:        []Hotspot{},
		Caveat:          caveat,
	}
	tmpRoot, err := os.MkdirTemp("", "gek-mutate-")
	if err != nil {
		return rep, fmt.Errorf("create mutate temp root: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpRoot) }()
	snap := filepath.Join(tmpRoot, "snapshot")
	if err := copyTree(ctx, p.scanRoot, snap); err != nil {
		return rep, err
	}
	cfgPath := filepath.Join(tmpRoot, "isolated.gremlins.yaml")
	// Empty isolated config: a module-root .gremlins.yaml must never win.
	if err := os.WriteFile(cfgPath, nil, 0o644); err != nil {
		return rep, fmt.Errorf("write isolated gremlins config: %w", err)
	}

	tags := strings.Join(runner.ResolveTags(p.opts.Tags, p.env), ",")
	for i, run := range p.runs {
		outPath := filepath.Join(tmpRoot, fmt.Sprintf("report-%s.json", sanitizeRel(run.mod.RelDir)))
		mapDir := filepath.Join(tmpRoot, fmt.Sprintf("testmap-%s", sanitizeRel(run.mod.RelDir)))
		if err := os.MkdirAll(mapDir, 0o755); err != nil {
			return rep, fmt.Errorf("create test-map dir: %w", err)
		}
		mr, err := runGremlinsModule(ctx, exec, p, run, snap, cfgPath, outPath, mapDir, tags)
		if err != nil {
			// Record the failing module and every unrun one so the failure
			// report accounts for the whole plan; the failing module gets
			// incomplete (timeout/cancellation) or error, the rest incomplete.
			failed := StatusError
			if ctx.Err() != nil {
				failed = StatusIncomplete
			}
			rep.Modules = append(rep.Modules, ModuleResult{Module: run.mod.RelDir, Status: failed})
			for _, rest := range p.runs[i+1:] {
				rep.Modules = append(rep.Modules, ModuleResult{Module: rest.mod.RelDir, Status: StatusIncomplete})
			}
			return rep, err
		}
		rep.Modules = append(rep.Modules, mr)
	}
	return rep, nil
}

// sanitizeRel makes a module rel-dir safe for temp filenames.
func sanitizeRel(rel string) string {
	r := strings.ReplaceAll(rel, "/", "-")
	if r == "." || r == "" {
		return "root"
	}
	return r
}

// gremlinsArgs builds the isolated gremlins argv: pinned invocation shape
// with external --config/--output/--test-map-dir.
func gremlinsArgs(mergeBase, cfgPath, outPath, mapDir, tags string) []string {
	args := []string{"unleash"}
	if mergeBase != "" {
		args = append(args, "--diff", mergeBase)
	}
	args = append(args, "--config", cfgPath, "--output", outPath, "--test-map-dir", mapDir)
	if tags != "" {
		args = append(args, "--tags", tags)
	}
	return args
}

// runGremlinsModule runs one gremlins invocation and parses its report.
func runGremlinsModule(ctx context.Context, exec runner.Executor, p runParams, run moduleRun, snap, cfgPath, outPath, mapDir, tags string) (ModuleResult, error) {
	rel, err := filepath.Rel(p.scanRoot, run.mod.AbsDir)
	if err != nil || strings.HasPrefix(rel, "..") {
		return ModuleResult{}, fmt.Errorf("module %s is not inside the snapshot root", run.mod.RelDir)
	}
	dir := snap
	if rel != "." {
		dir = filepath.Join(snap, rel)
	}
	args := gremlinsArgs(p.mergeBase, cfgPath, outPath, mapDir, tags)
	res := exec.Run(ctx, dir, p.env, p.bin, args...)
	if res.Err != nil || ctx.Err() != nil {
		return ModuleResult{}, fmt.Errorf("gremlins run incomplete (timeout, cancellation or start failure) for module %s: %w",
			run.mod.RelDir, orStartErr(res.Err, ctx.Err()))
	}
	if res.ExitCode != 0 {
		return ModuleResult{}, fmt.Errorf("gremlins exited %d for module %s (fail-closed; only exit 0 is trusted): %s",
			res.ExitCode, run.mod.RelDir, truncateOne(strings.TrimSpace(string(res.Stderr)), 500))
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		return ModuleResult{}, fmt.Errorf("gremlins exited 0 but wrote no report for module %s: %w", run.mod.RelDir, err)
	}
	mr, err := ParseGremlinsReport(data, run.mod.RelDir, res.ExitCode)
	if err != nil {
		return ModuleResult{}, fmt.Errorf("module %s: %w", run.mod.RelDir, err)
	}
	return mr, nil
}

func orStartErr(resErr, ctxErr error) error {
	if resErr != nil {
		return resErr
	}
	return ctxErr
}

func truncateOne(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	return s[:limit] + "..."
}
