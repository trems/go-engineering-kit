package benchmarks

// Opt-in performance benchmarks (Issue #35): measure gek diff / audit /
// --design-metrics overhead on deterministic synthetic Go corpora.
//
// Benchmarks never run under plain `go test ./...` (they need GEK_BENCH_BIN,
// a pinned golangci-lint, and minutes of wall time). Run them via
// `make benchmark GEK_BENCH_BIN=...` or `go test -bench ./tests/benchmarks`.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const (
	corpusShape      = "chain+diamond-fanin"
	singleModulePath = "example.com/corpus"
	benchProfile     = "minimal"
	// editMarkerOld/New keep every corpus edit byte-identical across runs and
	// equivalent in size/kind, so cold/warm timings stay comparable.
	editMarkerOld    = "\treturn v + 0\n"
	editMarkerNew    = "\treturn v + 1\n"
	goModCachePolicy = "prewarmed local GOMODCACHE; GOPROXY=off; GOSUMDB=off"
	coldCacheDef     = "fresh isolated GOCACHE, GOLANGCI_LINT_CACHE and XDG_CACHE_HOME per timed iteration"
	warmCacheDef     = "dedicated GOCACHE, GOLANGCI_LINT_CACHE and XDG_CACHE_HOME per (corpus, scope, variant, count); 1 unmeasured prewarm run"
)

// CacheMode selects between fresh-per-iteration caches and one prewarmed cache.
type CacheMode string

// Supported cache modes.
const (
	CacheCold CacheMode = "cold"
	CacheWarm CacheMode = "warm"
)

// CorpusSpec describes one synthetic repository.
type CorpusSpec struct {
	ID          string
	Scope       string
	Modules     int
	PkgsPerMod  int
	MultiModule string
}

// CommandVariant is one measured gek invocation shape.
type CommandVariant struct {
	ID            string
	Command       string
	DesignMetrics bool
}

// BenchCase is one cell of the fixed measurement matrix.
type BenchCase struct {
	Corpus  CorpusSpec
	Cache   CacheMode
	Variant CommandVariant
}

// Name is the b.Run name: <corpus>/<scope>/<cache>/<variant>.
func (bc BenchCase) Name() string {
	return bc.Corpus.ID + "/" + bc.Corpus.Scope + "/" + string(bc.Cache) + "/" + bc.Variant.ID
}

// Fixture is a fully written (and, later, git-initialized) synthetic repo.
type Fixture struct {
	Spec                CorpusSpec
	Root                string
	GoWork              string
	Edges               map[string][]string
	BaseSHA             string
	BaselineFingerprint string
	WorkingFingerprint  string
	TotalPackages       int
	TotalFiles          int
	TotalLOC            int
	TouchedFiles        []string
	TouchedPackages     int
}

// ValidationExpect captures everything needed to judge one gek run.
type ValidationExpect struct {
	Variant         CommandVariant
	ExitCode        int
	Stdout          []byte
	ExpectedModules []string
	ExpectedPkgs    int
	RequireNoChange bool
	TimedOut        bool
}

// ToolCacheEnv is an isolated GOCACHE/GOLANGCI_LINT_CACHE/XDG_CACHE_HOME trio.
type ToolCacheEnv struct {
	GoCache    string
	LintCache  string
	XDGCache   string
	goWork     string
	goModCache string
}

// Toolchain is the resolved, verified set of binaries the benchmarks drive.
type Toolchain struct {
	GekBin              string
	GekVersion          string
	GekCommit           string
	GoVersion           string
	GolangciLintVersion string
	GitVersion          string
	GoModCache          string
}

// BenchMetadata is the BENCH_META JSON line logged once per benchmark case.
type BenchMetadata struct {
	Case                string            `json:"case"`
	CorpusID            string            `json:"corpus_id"`
	Scope               string            `json:"scope"`
	Shape               string            `json:"shape"`
	CacheMode           string            `json:"cache_mode"`
	Variant             string            `json:"variant"`
	Command             []string          `json:"command"`
	Profile             string            `json:"profile"`
	Modules             int               `json:"modules"`
	PackagesPerModule   int               `json:"packages_per_module"`
	TotalPackages       int               `json:"total_packages"`
	TotalFiles          int               `json:"total_files"`
	TotalLOC            int               `json:"total_loc"`
	TouchedFiles        int               `json:"touched_files"`
	TouchedPackages     int               `json:"touched_packages"`
	BaselineSHA         string            `json:"baseline_sha"`
	BaselineFingerprint string            `json:"baseline_fingerprint"`
	WorkingFingerprint  string            `json:"working_fingerprint"`
	GekVersion          string            `json:"gek_version"`
	GekCommit           string            `json:"gek_commit"`
	GoVersion           string            `json:"go_version"`
	GolangciLintVersion string            `json:"golangci_lint_version"`
	GitVersion          string            `json:"git_version"`
	GOOS                string            `json:"goos"`
	GOARCH              string            `json:"goarch"`
	CPUCount            int               `json:"cpu_count"`
	CPUModel            string            `json:"cpu_model"`
	CacheDefinition     string            `json:"cache_definition"`
	GoModCachePolicy    string            `json:"gomodcache_policy"`
	GoWork              string            `json:"gowork"`
	EnvOverrides        map[string]string `json:"env_overrides"`
	Repetitions         int               `json:"repetitions"`
}

// FixedMatrix returns the 60-case measurement matrix: 8 corpora/scopes x
// {cold,warm} x {diff-off,diff-on,audit-off,audit-on} (the no-change control
// only runs diff variants).
func FixedMatrix() []BenchCase {
	corpora := []CorpusSpec{
		{ID: "single10", Scope: "one", Modules: 1, PkgsPerMod: 10},
		{ID: "single10", Scope: "pct10", Modules: 1, PkgsPerMod: 10},
		{ID: "single-100", Scope: "one", Modules: 1, PkgsPerMod: 100},
		{ID: "single-100", Scope: "pct10", Modules: 1, PkgsPerMod: 100},
		{ID: "single-100", Scope: "none", Modules: 1, PkgsPerMod: 100},
		{ID: "single-1k", Scope: "one", Modules: 1, PkgsPerMod: 1000},
		{ID: "single-1k", Scope: "pct10", Modules: 1, PkgsPerMod: 1000},
		{ID: "multi100", Scope: "two-mod", Modules: 2, PkgsPerMod: 50, MultiModule: "on"},
	}
	variants := []CommandVariant{
		{ID: "diff-off", Command: "diff", DesignMetrics: false},
		{ID: "diff-on", Command: "diff", DesignMetrics: true},
		{ID: "audit-off", Command: "audit", DesignMetrics: false},
		{ID: "audit-on", Command: "audit", DesignMetrics: true},
	}
	var out []BenchCase
	for _, c := range corpora {
		for _, cache := range []CacheMode{CacheCold, CacheWarm} {
			for _, v := range variants {
				if c.Scope == "none" && v.Command != "diff" {
					continue
				}
				out = append(out, BenchCase{Corpus: c, Cache: cache, Variant: v})
			}
		}
	}
	return out
}

// TouchedCount returns the number of implementation files edited for a scope.
func TouchedCount(pkgsPerMod int, scope string) int {
	switch scope {
	case "one":
		return 1
	case "two-mod":
		return 2
	case "pct10":
		c := (pkgsPerMod + 9) / 10
		if c < 1 {
			c = 1
		}
		return c
	default:
		return 0 // "none" and unknown scopes change nothing
	}
}

type corpusModule struct{ Dir, Path string }

func moduleLayout(spec CorpusSpec) []corpusModule {
	if spec.Modules <= 1 {
		return []corpusModule{{Dir: ".", Path: singleModulePath}}
	}
	mods := make([]corpusModule, 0, spec.Modules)
	for i := 0; i < spec.Modules; i++ {
		name := "mod" + string(rune('a'+i))
		mods = append(mods, corpusModule{Dir: name, Path: name})
	}
	return mods
}

func (m corpusModule) importPath(i int) string { return m.Path + "/internal/" + pkgName(i) }

func pkgName(i int) string { return fmt.Sprintf("pkg%04d", i) }

// pkgDeps implements the chain + repeated diamond/fan-in DAG: i imports i-1,
// and every i>=3 divisible by 3 also imports i-2 and i-3.
func pkgDeps(i int) []int {
	var deps []int
	if i >= 1 {
		deps = append(deps, i-1)
	}
	if i >= 3 && i%3 == 0 {
		deps = append(deps, i-2, i-3)
	}
	return deps
}

func pkgSource(m corpusModule, i int) string {
	name := pkgName(i)
	var b strings.Builder
	fmt.Fprintf(&b, "// Package %s is part of the synthetic performance corpus.\npackage %s\n\n", name, name)
	deps := pkgDeps(i)
	if len(deps) > 0 {
		b.WriteString("import (\n")
		for _, d := range deps {
			fmt.Fprintf(&b, "\t%q\n", m.importPath(d))
		}
		b.WriteString(")\n\n")
	}
	b.WriteString("// buildValue derives the deterministic value from earlier packages; it runs\n// once at init so the recursive fan-in stays linear, not exponential.\nfunc buildValue() int {\n\tv := 7\n")
	for _, d := range deps {
		fmt.Fprintf(&b, "\tv = (v + %s.Value()) %% 1000003\n", pkgName(d))
	}
	b.WriteString("\treturn v + 0\n}\n\n// Value returns the package's deterministic value.\nfunc Value() int { return value }\n\nvar value = buildValue()\n")
	return b.String()
}

func testSource(pkg string) string {
	return "package " + pkg + "\n\nimport \"testing\"\n\nfunc TestValueStable(t *testing.T) {\n\tif Value() < 0 {\n\t\tt.Fatal(\"Value() must stay non-negative\")\n\t}\n}\n"
}

const archcheckYAML = `version: 1
exclude_generated: true
protected_packages:
  - "**/internal/pkg0000"
  - "**/internal/pkg0000/**"
boundaries:
  - name: "synthetic-leaf-no-http"
    from:
      - "**/internal/pkg0000"
      - "**/internal/pkg0000/**"
    deny_imports:
      - "net/http"
    severity: blocking
    reason: "synthetic leaf packages must stay transport-free"
`

// WriteCorpusFiles deterministically writes the synthetic repo into root.
func WriteCorpusFiles(root string, spec CorpusSpec) (*Fixture, error) {
	if spec.Modules < 1 || spec.PkgsPerMod < 1 {
		return nil, fmt.Errorf("invalid corpus spec: %+v", spec)
	}
	mods := moduleLayout(spec)
	fx := &Fixture{Spec: spec, Root: root, Edges: map[string][]string{}, GoWork: "off"}
	for _, m := range mods {
		dir := filepath.Join(root, m.Dir)
		if err := os.MkdirAll(filepath.Join(dir, "internal"), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module "+m.Path+"\n\ngo 1.24\n"), 0o644); err != nil {
			return nil, err
		}
		for i := 0; i < spec.PkgsPerMod; i++ {
			pkgDir := filepath.Join(dir, "internal", pkgName(i))
			if err := os.MkdirAll(pkgDir, 0o755); err != nil {
				return nil, err
			}
			if err := os.WriteFile(filepath.Join(pkgDir, "pkg.go"), []byte(pkgSource(m, i)), 0o644); err != nil {
				return nil, err
			}
			if err := os.WriteFile(filepath.Join(pkgDir, "pkg_test.go"), []byte(testSource(pkgName(i))), 0o644); err != nil {
				return nil, err
			}
			deps := pkgDeps(i)
			depImports := make([]string, 0, len(deps))
			for _, d := range deps {
				depImports = append(depImports, m.importPath(d))
			}
			fx.Edges[m.importPath(i)] = depImports
		}
	}
	if spec.Modules > 1 {
		var work strings.Builder
		work.WriteString("go 1.24\n\nuse (\n")
		for _, m := range mods {
			work.WriteString("\t./" + m.Dir + "\n")
		}
		work.WriteString(")\n")
		if err := os.WriteFile(filepath.Join(root, "go.work"), []byte(work.String()), 0o644); err != nil {
			return nil, err
		}
		fx.GoWork = filepath.Join(root, "go.work")
	}
	if err := os.WriteFile(filepath.Join(root, "archcheck.yaml"), []byte(archcheckYAML), 0o644); err != nil {
		return nil, err
	}
	var err error
	if fx.TotalFiles, fx.TotalLOC, err = countTree(root); err != nil {
		return nil, err
	}
	fx.TotalPackages = spec.Modules * spec.PkgsPerMod
	fp, err := fingerprint(root)
	if err != nil {
		return nil, err
	}
	if fp == "" {
		return nil, fmt.Errorf("empty baseline fingerprint for %s", root)
	}
	fx.BaselineFingerprint = fp
	return fx, nil
}

// ApplyCorpusEdits deterministically edits the working tree per the scope and
// records the resulting fingerprint and touched files on the fixture.
func ApplyCorpusEdits(root string, spec CorpusSpec, fx *Fixture) error {
	files, err := touchedImplFiles(spec)
	if err != nil {
		return err
	}
	fx.TouchedFiles = files
	fx.TouchedPackages = len(files)
	if len(files) == 0 {
		fx.WorkingFingerprint = fx.BaselineFingerprint
		return nil
	}
	for _, rel := range files {
		p := filepath.Join(root, rel)
		data, err := os.ReadFile(p)
		if err != nil {
			return fmt.Errorf("read %s: %w", rel, err)
		}
		updated := strings.Replace(string(data), editMarkerOld, editMarkerNew, 1)
		if updated == string(data) {
			return fmt.Errorf("edit marker not found in %s", rel)
		}
		if err := os.WriteFile(p, []byte(updated), 0o644); err != nil {
			return fmt.Errorf("write %s: %w", rel, err)
		}
	}
	fp, err := fingerprint(root)
	if err != nil {
		return err
	}
	fx.WorkingFingerprint = fp
	return nil
}

func touchedImplFiles(spec CorpusSpec) ([]string, error) {
	switch spec.Scope {
	case "none":
		return nil, nil
	case "one":
		return []string{implFile(moduleLayout(spec)[0], spec.PkgsPerMod-1)}, nil
	case "two-mod":
		var out []string
		for _, m := range moduleLayout(spec) {
			out = append(out, implFile(m, spec.PkgsPerMod-1))
		}
		return out, nil
	case "pct10":
		n := spec.PkgsPerMod
		count := (n + 9) / 10
		if count < 1 {
			count = 1
		}
		out := make([]string, 0, count)
		for k := 0; k < count; k++ {
			idx := n - 1
			if count > 1 {
				idx = (k * (n - 1)) / (count - 1)
			}
			out = append(out, implFile(moduleLayout(spec)[0], idx))
		}
		return out, nil
	default:
		return nil, fmt.Errorf("unknown change scope %q", spec.Scope)
	}
}

func implFile(m corpusModule, i int) string {
	return filepath.Join(m.Dir, "internal", pkgName(i), "pkg.go")
}

// SetupGitFixture writes the corpus and commits a deterministic baseline.
func SetupGitFixture(ctx context.Context, root string, spec CorpusSpec) (*Fixture, error) {
	fx, err := WriteCorpusFiles(root, spec)
	if err != nil {
		return nil, fmt.Errorf("write corpus: %w", err)
	}
	// Fixed identity and dates make BaseSHA byte-reproducible across runs.
	gitEnv := append(os.Environ(),
		"TZ=UTC",
		"GIT_AUTHOR_NAME=Bench Fixture", "GIT_AUTHOR_EMAIL=bench@example.invalid",
		"GIT_COMMITTER_NAME=Bench Fixture", "GIT_COMMITTER_EMAIL=bench@example.invalid",
		"GIT_AUTHOR_DATE=2026-01-01T00:00:00+00:00", "GIT_COMMITTER_DATE=2026-01-01T00:00:00+00:00",
	)
	steps := [][]string{
		{"init", "-q", "-b", "main"},
		{"config", "user.name", "Bench Fixture"},
		{"config", "user.email", "bench@example.invalid"},
		{"config", "commit.gpgsign", "false"},
		{"add", "-A"},
		{"commit", "-q", "-m", "baseline"},
	}
	for _, s := range steps {
		out, err := runOutEnv(ctx, root, gitEnv, "git", s...)
		if err != nil {
			return nil, fmt.Errorf("git %v: %w: %s", s, err, out)
		}
	}
	sha, err := runOutEnv(ctx, root, gitEnv, "git", "rev-parse", "HEAD")
	if err != nil {
		return nil, fmt.Errorf("git rev-parse HEAD: %w: %s", err, sha)
	}
	fx.BaseSHA = strings.TrimSpace(sha)
	return fx, nil
}

// VerifyFixtureCompiles builds every module of the fixture with env,
// including generated _test.go files (go test compiles them; go build does not).
func VerifyFixtureCompiles(ctx context.Context, fx *Fixture, env []string) error {
	args := []string{"test", "-run", "^$", "-vet=off", "-exec=true"}
	if fx.Spec.MultiModule == "on" {
		// In workspace mode `./...` from inside a module dir fails; build each
		// module by pattern from the workspace root instead.
		for _, m := range moduleLayout(fx.Spec) {
			args = append(args, m.Path+"/...")
		}
	} else {
		args = append(args, "./...")
	}
	cmd := exec.CommandContext(ctx, goBin(), args...)
	cmd.Dir = fx.Root
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("go %v in %s: %w: %s", args, fx.Root, err, out)
	}
	return nil
}

// goBin honors a custom GO binary (as `make` does) and defaults to "go".
func goBin() string {
	if g := strings.TrimSpace(os.Getenv("GO")); g != "" {
		return g
	}
	return "go"
}

// FingerprintTree hashes every non-.git file (sorted relpath + content); it
// returns "" when the tree cannot be read.
func FingerprintTree(root string) string {
	fp, err := fingerprint(root)
	if err != nil {
		return ""
	}
	return fp
}

type treeEntry struct {
	rel  string
	data []byte
}

func walkTree(root string) ([]treeEntry, error) {
	var entries []treeEntry
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		data, rerr := os.ReadFile(p)
		if rerr != nil {
			return rerr
		}
		rel, rerr := filepath.Rel(root, p)
		if rerr != nil {
			return rerr
		}
		entries = append(entries, treeEntry{rel: filepath.ToSlash(rel), data: data})
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(entries, func(a, b treeEntry) int { return strings.Compare(a.rel, b.rel) })
	return entries, nil
}

func fingerprint(root string) (string, error) {
	entries, err := walkTree(root)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	for _, e := range entries {
		h.Write([]byte(e.rel))
		h.Write([]byte{0})
		h.Write(e.data)
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func countTree(root string) (files, loc int, err error) {
	entries, err := walkTree(root)
	if err != nil {
		return 0, 0, err
	}
	for _, e := range entries {
		files++
		loc += countLines(e.data)
	}
	return files, loc, nil
}

func countLines(data []byte) int {
	n := bytes.Count(data, []byte("\n"))
	if len(data) > 0 && data[len(data)-1] != '\n' {
		n++
	}
	return n
}

type benchToolStat struct {
	Ran      bool `json:"ran"`
	ExitCode int  `json:"exit_code"`
}

type benchPackageList struct {
	Packages []json.RawMessage `json:"packages"`
}

type benchSummary struct {
	Total int `json:"total"`
}

type benchModulePlan struct {
	Checked []string `json:"checked"`
}

type benchReport struct {
	Tool               string                   `json:"tool"`
	Command            string                   `json:"command"`
	Modules            []string                 `json:"modules"`
	Summary            benchSummary             `json:"summary"`
	Findings           []json.RawMessage        `json:"findings"`
	Complete           bool                     `json:"complete"`
	ModulePlan         benchModulePlan          `json:"module_plan"`
	Notes              []string                 `json:"notes"`
	ToolStats          map[string]benchToolStat `json:"tool_stats"`
	DesignMetrics      *benchPackageList        `json:"design_metrics"`
	DesignMetricsDelta *benchPackageList        `json:"design_metrics_delta"`
}

var forbiddenNoteMarkers = []string{
	"error:", "incomplete", "fatal",
	"design metrics skipped", "design metrics delta skipped",
	"timed out", "timeout",
}

// ValidateRunResult fails closed on any sign that a measured gek run was not
// a clean, complete, correctly-scoped success.
func ValidateRunResult(exp ValidationExpect) error {
	if exp.TimedOut {
		return errors.New("gek invocation timed out")
	}
	if exp.ExitCode != 0 {
		return fmt.Errorf("gek exit code %d, want 0", exp.ExitCode)
	}
	var rep benchReport
	if err := json.Unmarshal(exp.Stdout, &rep); err != nil {
		return fmt.Errorf("gek output is not valid JSON: %w", err)
	}
	if rep.Tool != "gek" {
		return fmt.Errorf("unexpected tool %q in report, want \"gek\"", rep.Tool)
	}
	if rep.Command != exp.Variant.Command {
		return fmt.Errorf("unexpected command %q, want %q", rep.Command, exp.Variant.Command)
	}
	if len(rep.Findings) > 0 {
		return fmt.Errorf("unexpected findings in report: %d finding(s)", len(rep.Findings))
	}
	if rep.Summary.Total != 0 {
		return fmt.Errorf("summary.total %d with empty findings array, want 0", rep.Summary.Total)
	}
	if exp.Variant.Command == "audit" && !rep.Complete {
		return errors.New("audit report is not complete (complete=false)")
	}
	if err := checkNotes(rep.Notes); err != nil {
		return err
	}
	if err := checkToolStats(exp, rep.ToolStats); err != nil {
		return err
	}
	if exp.RequireNoChange {
		if len(rep.Modules) != 0 {
			return fmt.Errorf("module coverage on no-change control: got %v, want empty", rep.Modules)
		}
		if len(rep.ModulePlan.Checked) != 0 {
			return fmt.Errorf("module_plan.checked on no-change control: got %v, want empty", rep.ModulePlan.Checked)
		}
	} else {
		if !sameModules(rep.Modules, exp.ExpectedModules) {
			return fmt.Errorf("module coverage mismatch: got %v, want %v", rep.Modules, exp.ExpectedModules)
		}
		if !sameModules(rep.ModulePlan.Checked, exp.ExpectedModules) {
			return fmt.Errorf("module_plan.checked mismatch: got %v, want %v", rep.ModulePlan.Checked, exp.ExpectedModules)
		}
	}
	return checkMetricsBlock(exp, &rep)
}

// checkToolStats rejects non-zero exits, and on changed runs requires both
// golangci-lint and archcheck to have actually run (a silently skipped tool
// would otherwise degrade the measurement invisibly).
func checkToolStats(exp ValidationExpect, stats map[string]benchToolStat) error {
	for tool, stat := range stats {
		if stat.ExitCode != 0 {
			return fmt.Errorf("tool_stats[%s] exit_code %d, want 0", tool, stat.ExitCode)
		}
	}
	if exp.RequireNoChange {
		return nil // nothing checked, so tools legitimately did not run
	}
	for _, tool := range []string{"golangci-lint", "archcheck"} {
		if stat, ok := stats[tool]; !ok || !stat.Ran {
			return fmt.Errorf("tool_stats[%s] missing or did not run on a changed run", tool)
		}
	}
	return nil
}

func checkNotes(notes []string) error {
	for _, n := range notes {
		low := strings.ToLower(n)
		for _, m := range forbiddenNoteMarkers {
			if strings.Contains(low, m) {
				return fmt.Errorf("gek report note %q contains forbidden marker %q", n, m)
			}
		}
	}
	return nil
}

func sameModules(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	g, w := slices.Clone(got), slices.Clone(want)
	slices.Sort(g)
	slices.Sort(w)
	return slices.Equal(g, w)
}

func checkMetricsBlock(exp ValidationExpect, rep *benchReport) error {
	// Never accept the opposite command's metrics block, whatever the flag.
	if exp.Variant.Command == "diff" && rep.DesignMetrics != nil {
		return errors.New("unexpected design_metrics block on a diff report")
	}
	if exp.Variant.Command == "audit" && rep.DesignMetricsDelta != nil {
		return errors.New("unexpected design_metrics_delta block on an audit report")
	}
	if !exp.Variant.DesignMetrics {
		if exp.Variant.Command == "diff" && rep.DesignMetricsDelta != nil {
			return errors.New("unexpected design_metrics_delta block with --design-metrics off")
		}
		if exp.Variant.Command == "audit" && rep.DesignMetrics != nil {
			return errors.New("unexpected design_metrics block with --design-metrics off")
		}
		return nil
	}
	if exp.Variant.Command == "diff" {
		// gek emits a non-nil (empty) delta even with no changed files; a
		// missing block means a silently skipped collection.
		if rep.DesignMetricsDelta == nil {
			return errors.New("missing design_metrics_delta block with --design-metrics on")
		}
		return checkPkgCount("design_metrics_delta", len(rep.DesignMetricsDelta.Packages), exp)
	}
	if rep.DesignMetrics == nil {
		return errors.New("missing design_metrics block with --design-metrics on")
	}
	return checkPkgCount("design_metrics", len(rep.DesignMetrics.Packages), exp)
}

func checkPkgCount(block string, got int, exp ValidationExpect) error {
	if exp.RequireNoChange {
		if got != 0 {
			return fmt.Errorf("%s package count %d, want 0 for no-change control", block, got)
		}
		return nil
	}
	if exp.ExpectedPkgs > 0 && got != exp.ExpectedPkgs {
		return fmt.Errorf("%s package count %d, want %d", block, got, exp.ExpectedPkgs)
	}
	return nil
}

// NewIsolatedCacheEnv creates a dedicated cache directory triple under baseDir.
func NewIsolatedCacheEnv(baseDir, label, goWork, goModCache string) (*ToolCacheEnv, error) {
	safe := strings.ReplaceAll(label, "/", "-")
	env := &ToolCacheEnv{
		GoCache:    filepath.Join(baseDir, "gocache-"+safe),
		LintCache:  filepath.Join(baseDir, "lintcache-"+safe),
		XDGCache:   filepath.Join(baseDir, "xdgcache-"+safe),
		goWork:     goWork,
		goModCache: goModCache,
	}
	for _, dir := range []string{env.GoCache, env.LintCache, env.XDGCache} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create cache dir %s: %w", dir, err)
		}
	}
	return env, nil
}

// Environ layers the isolated cache/offline overrides over base, dropping any
// base entry it overrides so each key appears exactly once.
func (e *ToolCacheEnv) Environ(base []string) []string {
	override := map[string]string{
		"GOCACHE":             e.GoCache,
		"GOLANGCI_LINT_CACHE": e.LintCache,
		"XDG_CACHE_HOME":      e.XDGCache,
		"GOPROXY":             "off",
		"GOSUMDB":             "off",
		"GOTELEMETRY":         "off",
	}
	if e.goWork != "" {
		override["GOWORK"] = e.goWork
	}
	if e.goModCache != "" {
		override["GOMODCACHE"] = e.goModCache
	}
	out := make([]string, 0, len(base)+len(override))
	for _, kv := range base {
		if k, _, ok := strings.Cut(kv, "="); ok {
			if _, hit := override[k]; hit {
				continue
			}
		}
		out = append(out, kv)
	}
	for _, k := range slices.Sorted(maps.Keys(override)) {
		out = append(out, k+"="+override[k])
	}
	return out
}

type gekVersionJSON struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	GoVersion string `json:"go_version"`
	Supported struct {
		GolangciLint string `json:"golangci_lint"`
	} `json:"supported"`
}

var versionNumRe = regexp.MustCompile(`\bv?(\d+\.\d+\.\d+)\b`)

// ResolveToolchain verifies GEK_BENCH_BIN, git, and the pinned golangci-lint,
// failing with actionable build/install hints instead of ever skipping.
func ResolveToolchain(ctx context.Context, gekBin string) (*Toolchain, error) {
	if strings.TrimSpace(gekBin) == "" {
		return nil, fmt.Errorf("GEK_BENCH_BIN is empty: build the CLI first (go build -o /tmp/gek-benchmark ./kit/cmd/gek) and export GEK_BENCH_BIN=/tmp/gek-benchmark")
	}
	if !filepath.IsAbs(gekBin) {
		return nil, fmt.Errorf("GEK_BENCH_BIN %q must be an absolute path, got a relative path", gekBin)
	}
	fi, err := os.Stat(gekBin)
	if err != nil {
		return nil, fmt.Errorf("GEK_BENCH_BIN %q is not accessible: %w — build it with: go build -o /tmp/gek-benchmark ./kit/cmd/gek", gekBin, err)
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("GEK_BENCH_BIN %q is not a regular file, want an executable gek binary", gekBin)
	}
	if fi.Mode()&0o111 == 0 {
		return nil, fmt.Errorf("GEK_BENCH_BIN %q is not executable (mode %s) — chmod +x or rebuild with: go build -o /tmp/gek-benchmark ./kit/cmd/gek", gekBin, fi.Mode())
	}
	out, err := runOut(ctx, "", gekBin, "version", "-format=json")
	if err != nil {
		return nil, fmt.Errorf("GEK_BENCH_BIN %q: gek version: %w: %s", gekBin, err, out)
	}
	var info gekVersionJSON
	if err := json.Unmarshal([]byte(out), &info); err != nil {
		return nil, fmt.Errorf("GEK_BENCH_BIN %q: parse gek version JSON: %w", gekBin, err)
	}
	if _, err := exec.LookPath("git"); err != nil {
		return nil, fmt.Errorf("git is required by the benchmarks but was not found on PATH: %w", err)
	}
	if _, err := exec.LookPath(goBin()); err != nil {
		return nil, fmt.Errorf("go toolchain %q (GO env or default) is required but was not found on PATH: %w", goBin(), err)
	}
	gitOut, err := runOut(ctx, "", "git", "--version")
	if err != nil {
		return nil, fmt.Errorf("git --version: %w: %s", err, gitOut)
	}
	gitVersion := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(gitOut), "git version"))
	lintPath, err := exec.LookPath("golangci-lint")
	if err != nil {
		return nil, fmt.Errorf("golangci-lint %s (pinned by gek) is required but was not found on PATH: %w", info.Supported.GolangciLint, err)
	}
	lintOut, err := runOut(ctx, "", lintPath, "version")
	if err != nil {
		return nil, fmt.Errorf("golangci-lint version: %w: %s", err, lintOut)
	}
	lintVersion := parseGolangciVersion(lintOut)
	if lintVersion == "" || lintVersion != info.Supported.GolangciLint {
		return nil, fmt.Errorf("golangci-lint version %q does not match the pinned supported version %q reported by gek; install golangci-lint v%s", lintVersion, info.Supported.GolangciLint, info.Supported.GolangciLint)
	}
	goModCache := os.Getenv("GOMODCACHE")
	if goModCache == "" {
		goModCache, err = runOut(ctx, "", goBin(), "env", "GOMODCACHE")
		if err != nil {
			return nil, fmt.Errorf("resolve GOMODCACHE: %w: %s", err, goModCache)
		}
		goModCache = strings.TrimSpace(goModCache)
	}
	return &Toolchain{
		GekBin:              gekBin,
		GekVersion:          info.Version,
		GekCommit:           info.Commit,
		GoVersion:           info.GoVersion,
		GolangciLintVersion: info.Supported.GolangciLint,
		GitVersion:          gitVersion,
		GoModCache:          goModCache,
	}, nil
}

func parseGolangciVersion(out string) string {
	if m := versionNumRe.FindStringSubmatch(out); len(m) > 1 {
		return m[1]
	}
	return ""
}

func runOut(ctx context.Context, dir, name string, args ...string) (string, error) {
	return runOutEnv(ctx, dir, nil, name, args...)
}

func runOutEnv(ctx context.Context, dir string, env []string, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	if env != nil {
		cmd.Env = env
	}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// BenchmarkGEK measures gek diff/audit (--design-metrics on/off) overhead on
// the fixed synthetic corpus matrix. Requires GEK_BENCH_BIN; never skips.
func BenchmarkGEK(b *testing.B) {
	ctx := b.Context()
	tc, err := ResolveToolchain(ctx, os.Getenv("GEK_BENCH_BIN"))
	if err != nil {
		b.Fatalf("resolve toolchain: %v", err)
	}
	fixtures := map[string]*Fixture{}
	fixtureBase := b.TempDir()
	for _, bc := range FixedMatrix() {
		b.Run(bc.Name(), func(b *testing.B) {
			runBenchCase(b, ctx, tc, bc, fixtures, fixtureBase)
		})
	}
}

func runBenchCase(b *testing.B, ctx context.Context, tc *Toolchain, bc BenchCase, fixtures map[string]*Fixture, fixtureBase string) {
	b.Helper()
	key := bc.Corpus.ID + "/" + bc.Corpus.Scope
	fx, ok := fixtures[key]
	if !ok {
		fx = buildFixture(b, ctx, bc.Corpus, fixtureBase)
		fixtures[key] = fx
	}
	args := benchArgs(fx, bc.Variant)
	timeout := commandTimeout(bc.Corpus)
	// gek discovers modules from go.work on disk; the GOWORK env itself must
	// be "off" or golangci-lint's `./...` inside each module dir fails.
	goWorkEnv := "off"
	// Fresh cache base per invocation so cold caches are never reused across
	// -count repeats (testing re-invokes this function per count).
	envBase := b.TempDir()
	var warmEnv *ToolCacheEnv
	if bc.Cache == CacheWarm {
		env, err := NewIsolatedCacheEnv(envBase, bc.Name(), goWorkEnv, tc.GoModCache)
		if err != nil {
			b.Fatalf("warm cache env: %v", err)
		}
		exp, stderr := runCase(ctx, tc, fx, bc.Variant, args, env, timeout)
		if verr := validate(exp, stderr); verr != nil {
			b.Fatalf("warm prewarm: %v", verr)
		}
		assertFingerprint(b, fx)
		warmEnv = env
	}
	// CPU model probe and metadata are outside the timed region; StopTimer
	// ensures ResetTimer leaves the timer stopped before iteration 0 setup
	// (testing.(*B).runN starts the timer before calling the bench func).
	cpuModel := probeCPUModel(ctx)
	envOverrides := map[string]string{
		"GOPROXY": "off", "GOSUMDB": "off", "GOTELEMETRY": "off",
		"GOWORK":     goWorkEnv,
		"GOMODCACHE": tc.GoModCache,
	}
	cacheDef := coldCacheDef
	if warmEnv != nil {
		cacheDef = warmCacheDef
		envOverrides["GOCACHE"] = warmEnv.GoCache
		envOverrides["GOLANGCI_LINT_CACHE"] = warmEnv.LintCache
		envOverrides["XDG_CACHE_HOME"] = warmEnv.XDGCache
	} else {
		envOverrides["GOCACHE"] = "fresh per iteration"
		envOverrides["GOLANGCI_LINT_CACHE"] = "fresh per iteration"
		envOverrides["XDG_CACHE_HOME"] = "fresh per iteration"
	}
	b.StopTimer()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		env := warmEnv
		if env == nil {
			e, err := NewIsolatedCacheEnv(envBase, bc.Name()+"-iter"+strconv.Itoa(i), goWorkEnv, tc.GoModCache)
			if err != nil {
				b.Fatalf("cold cache env: %v", err)
			}
			env = e
		}
		p := prepareRun(ctx, tc, fx, args, env, timeout)
		b.StartTimer()
		runErr := p.cmd.Run()
		b.StopTimer()
		exp, stderr := p.finish(bc.Variant, fx, runErr)
		if verr := validate(exp, stderr); verr != nil {
			b.Fatalf("iteration %d: %v", i, verr)
		}
		assertFingerprint(b, fx)
	}
	meta, err := json.Marshal(buildMetadata(ctx, tc, bc, fx, args, b.N, goWorkEnv, cpuModel, cacheDef, envOverrides))
	if err != nil {
		b.Fatalf("marshal metadata: %v", err)
	}
	b.Logf("BENCH_META %s", meta)
}

// validate wraps ValidateRunResult with stderr context for faster triage.
func validate(exp ValidationExpect, stderr string) error {
	if err := ValidateRunResult(exp); err != nil {
		return fmt.Errorf("%w — stderr: %s", err, stderr)
	}
	return nil
}

func assertFingerprint(b *testing.B, fx *Fixture) {
	b.Helper()
	if fp := FingerprintTree(fx.Root); fp != fx.WorkingFingerprint {
		b.Fatalf("working tree fingerprint changed after run: %q != %q", fp, fx.WorkingFingerprint)
	}
}

func buildFixture(b *testing.B, ctx context.Context, spec CorpusSpec, baseDir string) *Fixture {
	b.Helper()
	root, err := os.MkdirTemp(baseDir, "corpus-"+spec.ID+"-"+spec.Scope+"-")
	if err != nil {
		b.Fatalf("create fixture root: %v", err)
	}
	fctx, cancel := context.WithTimeout(ctx, fixtureTimeout(spec))
	defer cancel()
	fx, err := SetupGitFixture(fctx, root, spec)
	if err != nil {
		b.Fatalf("setup git fixture %s/%s: %v", spec.ID, spec.Scope, err)
	}
	if err := ApplyCorpusEdits(root, spec, fx); err != nil {
		b.Fatalf("apply corpus edits: %v", err)
	}
	env := append(os.Environ(), "GOWORK="+fx.GoWork, "GOPROXY=off", "GOSUMDB=off")
	if err := VerifyFixtureCompiles(fctx, fx, env); err != nil {
		b.Fatalf("verify fixture compiles: %v", err)
	}
	return fx
}

// pendingRun holds one prepared gek invocation. Everything but cmd.Run()
// happens outside the timed region.
type pendingRun struct {
	cmd            *exec.Cmd
	cctx           context.Context
	cancel         context.CancelFunc
	stdout, stderr bytes.Buffer
}

// prepareRun builds the command (context, env, process-group setup) outside
// the timer. Mirrors kit OSExecutor: own process group, group-kill on
// timeout, finite WaitDelay so grandchildren cannot hold the pipes open.
func prepareRun(ctx context.Context, tc *Toolchain, fx *Fixture, args []string, env *ToolCacheEnv, timeout time.Duration) *pendingRun {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	cmd := exec.CommandContext(cctx, tc.GekBin, args...)
	cmd.Dir = fx.Root
	cmd.Env = env.Environ(os.Environ())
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
	cmd.WaitDelay = 2 * time.Second
	p := &pendingRun{cmd: cmd, cctx: cctx, cancel: cancel}
	cmd.Stdout, cmd.Stderr = &p.stdout, &p.stderr
	return p
}

func (p *pendingRun) finish(v CommandVariant, fx *Fixture, runErr error) (ValidationExpect, string) {
	p.cancel()
	exit := 0
	if runErr != nil {
		var ee *exec.ExitError
		if errors.As(runErr, &ee) {
			exit = ee.ExitCode()
		} else {
			exit = -1
		}
	}
	stderrStr := strings.TrimSpace(p.stderr.String())
	if exit == -1 && runErr != nil {
		stderrStr = strings.TrimSpace(stderrStr + " " + runErr.Error())
	}
	expected := expectedModules(fx)
	if fx.TouchedPackages == 0 {
		expected = []string{}
	}
	return ValidationExpect{
		Variant:         v,
		ExitCode:        exit,
		Stdout:          p.stdout.Bytes(),
		ExpectedModules: expected,
		ExpectedPkgs:    expectedPkgs(fx, v),
		RequireNoChange: fx.TouchedPackages == 0,
		TimedOut:        errors.Is(p.cctx.Err(), context.DeadlineExceeded),
	}, stderrStr
}

// runCase is one unmeasured (prewarm/setup) invocation: prepare, run, judge.
func runCase(ctx context.Context, tc *Toolchain, fx *Fixture, v CommandVariant, args []string, env *ToolCacheEnv, timeout time.Duration) (ValidationExpect, string) {
	p := prepareRun(ctx, tc, fx, args, env, timeout)
	runErr := p.cmd.Run()
	return p.finish(v, fx, runErr)
}

func benchArgs(fx *Fixture, v CommandVariant) []string {
	args := []string{v.Command, "--dir", fx.Root, "--profile", benchProfile}
	if v.Command == "diff" {
		args = append(args, "--base", fx.BaseSHA)
	}
	if fx.Spec.MultiModule == "on" {
		args = append(args, "--multi-module", "on")
	}
	if v.DesignMetrics {
		args = append(args, "--design-metrics")
	}
	return append(args, "--format", "json")
}

func expectedModules(fx *Fixture) []string {
	if fx.Spec.MultiModule != "on" {
		return []string{"."}
	}
	mods := moduleLayout(fx.Spec)
	out := make([]string, 0, len(mods))
	for _, m := range mods {
		out = append(out, m.Dir)
	}
	return out
}

func expectedPkgs(fx *Fixture, v CommandVariant) int {
	if !v.DesignMetrics {
		return 0
	}
	if v.Command == "diff" {
		return fx.TouchedPackages
	}
	return fx.TotalPackages
}

func commandTimeout(spec CorpusSpec) time.Duration {
	if spec.PkgsPerMod >= 1000 {
		return 5 * time.Minute
	}
	return 2 * time.Minute
}

func fixtureTimeout(spec CorpusSpec) time.Duration {
	if spec.PkgsPerMod >= 1000 {
		return 10 * time.Minute
	}
	return 3 * time.Minute
}

func buildMetadata(ctx context.Context, tc *Toolchain, bc BenchCase, fx *Fixture, args []string, reps int, goWorkEnv, cpuModel, cacheDef string, envOverrides map[string]string) BenchMetadata {
	return BenchMetadata{
		Case:                bc.Name(),
		CorpusID:            bc.Corpus.ID,
		Scope:               bc.Corpus.Scope,
		Shape:               corpusShape,
		CacheMode:           string(bc.Cache),
		Variant:             bc.Variant.ID,
		Command:             args,
		Profile:             benchProfile,
		Modules:             bc.Corpus.Modules,
		PackagesPerModule:   bc.Corpus.PkgsPerMod,
		TotalPackages:       fx.TotalPackages,
		TotalFiles:          fx.TotalFiles,
		TotalLOC:            fx.TotalLOC,
		TouchedFiles:        len(fx.TouchedFiles),
		TouchedPackages:     fx.TouchedPackages,
		BaselineSHA:         fx.BaseSHA,
		BaselineFingerprint: fx.BaselineFingerprint,
		WorkingFingerprint:  fx.WorkingFingerprint,
		GekVersion:          tc.GekVersion,
		GekCommit:           tc.GekCommit,
		GoVersion:           tc.GoVersion,
		GolangciLintVersion: tc.GolangciLintVersion,
		GitVersion:          tc.GitVersion,
		GOOS:                runtime.GOOS,
		GOARCH:              runtime.GOARCH,
		CPUCount:            runtime.NumCPU(),
		CPUModel:            cpuModel,
		CacheDefinition:     cacheDef,
		GoModCachePolicy:    goModCachePolicy,
		GoWork:              goWorkEnv,
		EnvOverrides:        envOverrides,
		Repetitions:         reps,
	}
}

// probeCPUModel never guesses: when the host model cannot be read it returns
// the explicit "unavailable".
func probeCPUModel(ctx context.Context) string {
	model := "unavailable"
	switch runtime.GOOS {
	case "darwin":
		out, err := runOut(ctx, "", "sysctl", "-n", "machdep.cpu.brand_string")
		if err == nil && strings.TrimSpace(out) != "" {
			model = strings.TrimSpace(out)
		}
	case "linux":
		data, err := os.ReadFile("/proc/cpuinfo")
		if err == nil {
			if m := linuxCPUModel(string(data)); m != "" {
				model = m
			}
		}
	}
	return model
}

func linuxCPUModel(cpuinfo string) string {
	for _, line := range strings.Split(cpuinfo, "\n") {
		if k, v, ok := strings.Cut(line, ":"); ok && strings.TrimSpace(k) == "model name" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
