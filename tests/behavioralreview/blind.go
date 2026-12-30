package behavioralreview

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// BlindExportSchemaVersion versions the evaluator-facing blind export format.
const BlindExportSchemaVersion = "1.0.0"

// GraderVersion versions the answer-bearing grader key format.
const GraderVersion = "1.0.0"

// BlindExportOptions configures one blind evaluation export.
type BlindExportOptions struct {
	ReplayOptions
	BlindDir     string
	GraderPath   string
	EvidencePath string
	Seed         int64
	SkillFile    string
	SkillDigest  string
	CaseIDs      []string
}

// BlindIndex lists the opaque IDs written to a blind export.
type BlindIndex struct {
	SchemaVersion string   `json:"schema_version"`
	ReviewIDs     []string `json:"review_ids"`
	DesignIDs     []string `json:"design_ids"`
}

// BlindCommandResult is one sanitized deterministic command outcome.
type BlindCommandResult struct {
	Argv     []string `json:"argv"`
	ExitCode int      `json:"exit_code"`
	Output   string   `json:"output"`
}

// BlindReviewInput is the answer-free review input for one variant.
type BlindReviewInput struct {
	ItemID         string               `json:"item_id"`
	InputMode      string               `json:"input_mode,omitempty"`
	TaskContract   string               `json:"task_contract"`
	Diff           string               `json:"diff,omitempty"`
	SourceFiles    map[string]string    `json:"source_files"`
	CommandResults []BlindCommandResult `json:"command_results"`
}

// BlindDesignInput is the answer-free design input for one case.
type BlindDesignInput struct {
	ItemID         string `json:"item_id"`
	TaskContract   string `json:"task_contract"`
	BaselineDigest string `json:"baseline_digest"`
}

// GraderReviewEntry maps one opaque review ID back to its answer-bearing case.
type GraderReviewEntry struct {
	ItemID               string              `json:"item_id"`
	CaseID               string              `json:"case_id"`
	VariantID            string              `json:"variant_id"`
	ReviewFile           string              `json:"review_file"`
	CaseDigest           string              `json:"case_digest"`
	BaselineDigest       string              `json:"baseline_digest"`
	TaskContractDigest   string              `json:"task_contract_digest"`
	PatchDigest          string              `json:"patch_digest"`
	BasePatchDigest      string              `json:"base_patch_digest,omitempty"`
	InputMode            string              `json:"input_mode,omitempty"`
	DeterministicVersion string              `json:"deterministic_version"`
	SemanticVersion      string              `json:"semantic_version"`
	DeterministicChecks  []CheckResult       `json:"deterministic_checks"`
	ExpectedVerdict      string              `json:"expected_verdict"`
	AllowZeroFindings    bool                `json:"allow_zero_findings"`
	ExpectedFindings     []ExpectedFinding   `json:"expected_findings,omitempty"`
	ForbiddenFindings    []ExpectedFinding   `json:"forbidden_findings,omitempty"`
	BlindSpots           []BlindSpot         `json:"blind_spots,omitempty"`
	FutureExpectations   []FutureExpectation `json:"future_expectations,omitempty"`
	DivergenceScenario   string              `json:"divergence_scenario,omitempty"`
}

// GraderDesignEntry maps one opaque design ID back to its answer-bearing case.
type GraderDesignEntry struct {
	ItemID              string            `json:"item_id"`
	CaseID              string            `json:"case_id"`
	DesignDir           string            `json:"design_dir"`
	CaseDigest          string            `json:"case_digest"`
	BaselineDigest      string            `json:"baseline_digest"`
	TaskContractDigest  string            `json:"task_contract_digest"`
	VariantPatchDigests map[string]string `json:"variant_patch_digests"`
}

// GraderKey is the answer-bearing key written outside the blind tree.
type GraderKey struct {
	SchemaVersion       string              `json:"schema_version"`
	CorpusSchemaVersion string              `json:"corpus_schema_version"`
	GraderVersion       string              `json:"grader_version"`
	SkillRevision       string              `json:"skill_revision"`
	SkillDigest         string              `json:"skill_digest"`
	RubricDigest        string              `json:"rubric_digest"`
	Seed                int64               `json:"seed"`
	ToolVersions        map[string]string   `json:"tool_versions"`
	ReviewItems         []GraderReviewEntry `json:"review_items"`
	DesignItems         []GraderDesignEntry `json:"design_items"`
}

func blindSetupError(format string, args ...any) (RunReport, error) {
	err := fmt.Errorf(format, args...)
	return RunReport{
		CorpusSchemaVersion: CorpusSchemaVersion,
		ToolVersions:        map[string]string{},
		Summary:             RunSummary{TotalCases: 1, SetupErrors: 1},
		Cases: []CaseResult{{
			CaseID: "blind-export",
			Status: StatusSetupError,
			Error:  err.Error(),
		}},
		ExitCode: ExitSetupError,
	}, err
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func rejectBlindLeafSymlink(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("symlink not allowed: %s", path)
	}
	return nil
}

// resolveBlindPath resolves symlinks in the longest existing prefix so
// overlap checks work even when the target does not exist yet.
func resolveBlindPath(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return filepath.Clean(path)
	}
	abs = filepath.Clean(abs)
	cur := abs
	var tail []string
	for {
		if resolved, rerr := filepath.EvalSymlinks(cur); rerr == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			return resolved
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
}

type blindOutputPath struct {
	name     string
	path     string
	resolved string
	mustDir  bool
	mustFile bool
}

func validateBlindOutputType(name, path string, mustDir, mustFile bool) error {
	fi, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("%s: %w", name, err)
	}
	if mustDir && !fi.IsDir() {
		return fmt.Errorf("%s is not a directory: %s", name, path)
	}
	if mustFile && fi.IsDir() {
		return fmt.Errorf("%s is a directory: %s", name, path)
	}
	return nil
}

func ensureBlindDirEmptyOrAbsent(path string) error {
	fi, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if !fi.IsDir() {
		return fmt.Errorf("blind output path is not a directory: %s", path)
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return err
	}
	if len(entries) > 0 {
		return fmt.Errorf("blind output directory must be empty: %s", path)
	}
	return nil
}

func flipASCIICase(s string) (string, bool) {
	b := []byte(s)
	changed := false
	for i, c := range b {
		switch {
		case c >= 'a' && c <= 'z':
			b[i] = c - ('a' - 'A')
			changed = true
		case c >= 'A' && c <= 'Z':
			b[i] = c + ('a' - 'A')
			changed = true
		}
	}
	return string(b), changed
}

// isCaseInsensitiveVolume reports whether the filesystem backing the longest
// existing ancestor of path treats ASCII letter case as equivalent.
func isCaseInsensitiveVolume(path string) bool {
	cur := filepath.Clean(path)
	for {
		fi, err := os.Lstat(cur)
		if err == nil {
			probe := cur
			for {
				parent := filepath.Dir(probe)
				if parent == probe {
					return false
				}
				if flipped, ok := flipASCIICase(filepath.Base(probe)); ok {
					alt := filepath.Join(parent, flipped)
					altFI, aerr := os.Lstat(alt)
					return aerr == nil && os.SameFile(fi, altFI)
				}
				probe = parent
				fi, err = os.Lstat(probe)
				if err != nil {
					return false
				}
			}
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return false
		}
		cur = parent
	}
}

func blindPathsOverlap(a, b string) bool {
	if inside(a, b) || inside(b, a) {
		return true
	}
	if isCaseInsensitiveVolume(a) || isCaseInsensitiveVolume(b) {
		al, bl := strings.ToLower(a), strings.ToLower(b)
		if inside(al, bl) || inside(bl, al) {
			return true
		}
	}
	return false
}

func validateBlindPaths(opts BlindExportOptions) error {
	if strings.TrimSpace(opts.BlindDir) == "" {
		return errors.New("blind output directory is required")
	}
	if strings.TrimSpace(opts.GraderPath) == "" {
		return errors.New("grader key path is required")
	}
	outputs := []blindOutputPath{
		{name: "blind output directory", path: opts.BlindDir, mustDir: true},
		{name: "grader key path", path: opts.GraderPath, mustFile: true},
	}
	if strings.TrimSpace(opts.PacketDir) != "" {
		outputs = append(outputs, blindOutputPath{name: "packet output directory", path: opts.PacketDir, mustDir: true})
	}
	if strings.TrimSpace(opts.EvidencePath) != "" {
		outputs = append(outputs, blindOutputPath{name: "evidence output path", path: opts.EvidencePath, mustFile: true})
	}
	for i := range outputs {
		out := &outputs[i]
		if err := rejectBlindLeafSymlink(out.path); err != nil {
			return fmt.Errorf("%s: %w", out.name, err)
		}
		if err := validateBlindOutputType(out.name, out.path, out.mustDir, out.mustFile); err != nil {
			return err
		}
		out.resolved = resolveBlindPath(out.path)
	}
	for i := 0; i < len(outputs); i++ {
		for j := i + 1; j < len(outputs); j++ {
			a, b := outputs[i], outputs[j]
			if blindPathsOverlap(a.resolved, b.resolved) {
				return fmt.Errorf("%s and %s must not overlap", a.name, b.name)
			}
		}
	}
	return ensureBlindDirEmptyOrAbsent(opts.BlindDir)
}

func isLowerHexDigest(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}

func readBlindSkillDigest(opts BlindExportOptions) (string, error) {
	if opts.SkillFile != "" && opts.SkillDigest != "" {
		return "", errors.New("skill file and skill digest are mutually exclusive")
	}
	if opts.SkillFile != "" {
		fi, err := os.Lstat(opts.SkillFile)
		if err != nil {
			return "", fmt.Errorf("skill file: %w", err)
		}
		if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
			return "", fmt.Errorf("skill file must be a regular non-symlink file: %s", opts.SkillFile)
		}
		data, err := os.ReadFile(opts.SkillFile)
		if err != nil {
			return "", fmt.Errorf("read skill file: %w", err)
		}
		return sha256Hex(data), nil
	}
	if opts.SkillDigest != "" {
		if !isLowerHexDigest(opts.SkillDigest) {
			return "", errors.New("skill digest must be a 64-character hex SHA-256")
		}
		return strings.ToLower(opts.SkillDigest), nil
	}
	return "unpinned", nil
}

func blindRubricDigest(corpusDir string) (string, error) {
	p := filepath.Join(corpusDir, "RUBRIC.md")
	fi, err := os.Lstat(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return "", fmt.Errorf("RUBRIC.md must be a regular non-symlink file")
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return "", err
	}
	return sha256Hex(data), nil
}

type blindCaseSpec struct {
	dir      string
	manifest Manifest
	task     string
	baseline string
}

func loadBlindCases(corpusDir string, caseIDs []string) ([]blindCaseSpec, error) {
	entries, err := os.ReadDir(corpusDir)
	if err != nil {
		return nil, fmt.Errorf("read corpus dir: %w", err)
	}
	var dirs []string
	for _, e := range entries {
		if e.IsDir() {
			dirs = append(dirs, filepath.Join(corpusDir, e.Name()))
		}
	}
	sort.Strings(dirs)
	wanted := map[string]bool{}
	for _, id := range caseIDs {
		wanted[id] = true
	}
	var specs []blindCaseSpec
	for _, dir := range dirs {
		m, err := LoadManifest(filepath.Join(dir, "manifest.yaml"))
		if err != nil {
			return nil, err
		}
		base := filepath.Base(dir)
		if len(wanted) > 0 && !wanted[m.CaseID] && !wanted[base] {
			continue
		}
		if strings.TrimSpace(m.TaskContractFile) == "" {
			return nil, fmt.Errorf("case %s: task_contract_file is required for blind export", m.CaseID)
		}
		taskPath, err := confinedFile(dir, m.TaskContractFile)
		if err != nil {
			return nil, fmt.Errorf("case %s task contract file: %w", m.CaseID, err)
		}
		taskBytes, err := os.ReadFile(taskPath)
		if err != nil {
			return nil, fmt.Errorf("read task contract file: %w", err)
		}
		specs = append(specs, blindCaseSpec{
			dir:      dir,
			manifest: m,
			task:     string(taskBytes),
			baseline: resolveBase(m.Baseline.Source, dir),
		})
	}
	if len(wanted) > 0 {
		found := map[string]bool{}
		for _, s := range specs {
			found[s.manifest.CaseID] = true
			found[filepath.Base(s.dir)] = true
		}
		for id := range wanted {
			if !found[id] {
				return nil, fmt.Errorf("case %q not found in corpus", id)
			}
		}
	}
	if len(specs) == 0 {
		return nil, fmt.Errorf("no cases found in %s", corpusDir)
	}
	return specs, nil
}

type blindSanitizer struct {
	replacements []string
}

func newBlindSanitizer(paths ...string) *blindSanitizer {
	seen := map[string]bool{}
	var list []string
	add := func(p string) {
		if p == "" || p == "/" || p == "." || seen[p] {
			return
		}
		seen[p] = true
		list = append(list, p)
		if resolved := resolveBlindPath(p); resolved != p {
			if !seen[resolved] {
				seen[resolved] = true
				list = append(list, resolved)
			}
		}
	}
	for _, p := range paths {
		add(p)
	}
	add(os.TempDir())
	sort.Slice(list, func(i, j int) bool { return len(list[i]) > len(list[j]) })
	return &blindSanitizer{replacements: list}
}

var blindTempDirRe = regexp.MustCompile(`behavioral-review-[A-Za-z0-9_-]+(?:/[A-Za-z0-9._-]+)*`)

func (s *blindSanitizer) clean(text string) string {
	out := text
	for _, p := range s.replacements {
		out = strings.ReplaceAll(out, p, ".")
	}
	return blindTempDirRe.ReplaceAllString(out, ".")
}

func blindCommandResults(m Manifest, v VariantSpec, vr VariantResult, san *blindSanitizer) []BlindCommandResult {
	var results []BlindCommandResult
	for i, spec := range v.Deterministic.Checks {
		if len(spec.OverlayFiles) > 0 || i >= len(vr.Checks) {
			continue
		}
		cr := vr.Checks[i]
		argv := make([]string, 0, len(cr.Argv)+1)
		argv = append(argv, spec.Tool)
		for j, expanded := range cr.Argv {
			raw := ""
			if j < len(spec.Argv) {
				raw = spec.Argv[j]
			}
			switch raw {
			case "{repo}":
				expanded = "."
			case "{lint_profile}":
				if m.Config.LintProfile != "" {
					expanded = strings.TrimPrefix(filepath.ToSlash(m.Config.LintProfile), "./")
				}
			default:
				expanded = san.clean(expanded)
			}
			argv = append(argv, expanded)
		}
		results = append(results, BlindCommandResult{
			Argv:     argv,
			ExitCode: cr.ExitCode,
			Output:   san.clean(cr.Output),
		})
	}
	return results
}

func readBlindSourceFiles(r *runner, m Manifest, caseDir string, v VariantSpec) (map[string]string, error) {
	files := map[string]string{}
	if len(v.Semantic.Packet.ContextFiles) == 0 {
		return files, nil
	}
	work, err := os.MkdirTemp("", "blind-export-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(work) }()
	repo := filepath.Join(work, "repo")
	if err := copyTree(resolveBase(m.Baseline.Source, caseDir), repo, m.Baseline.CopyExclude); err != nil {
		return nil, err
	}
	if _, err := r.setupRepo(repo); err != nil {
		return nil, err
	}
	if _, err := confinedFile(caseDir, v.Patch); err != nil {
		return nil, err
	}
	if err := r.applyPatch(repo, filepath.Join(caseDir, v.Patch)); err != nil {
		return nil, err
	}
	for _, rel := range v.Semantic.Packet.ContextFiles {
		p, err := confinedFile(repo, rel)
		if err != nil {
			return nil, err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		files[rel] = string(data)
	}
	return files, nil
}

type blindReviewSource struct {
	caseID         string
	variantID      string
	caseDir        string
	manifest       Manifest
	variant        VariantSpec
	task           string
	baselineDigest string
	variantResult  VariantResult
}

type blindDesignSource struct {
	caseID              string
	caseDir             string
	manifest            Manifest
	task                string
	baseline            string
	baselineDigest      string
	variantPatchDigests map[string]string
}

func newBlindRand(seed int64, stream uint64) *rand.Rand {
	return rand.New(rand.NewPCG(uint64(seed), stream))
}

func blindCaseDigest(m Manifest, baselineDigest, taskDigest string) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s\x00", m.CaseID, m.SchemaVersion, baselineDigest, taskDigest)
	for _, v := range m.Variants {
		fmt.Fprintf(h, "%s\x00%s\x00", v.ID, v.Patch)
		if v.BasePatch != "" || v.InputMode != "" {
			fmt.Fprintf(h, "%s\x00%s\x00", v.BasePatch, v.InputMode)
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// ExportBlind runs the corpus replay and, only when every expectation passes,
// writes evaluator-facing blind inputs plus a separate grader key.
func ExportBlind(opts BlindExportOptions) (RunReport, error) {
	if opts.CorpusDir == "" {
		opts.CorpusDir = filepath.Join(opts.KitRoot, "fixtures", "behavioral-review")
	}
	if abs, err := filepath.Abs(opts.CorpusDir); err == nil {
		opts.CorpusDir = abs
	}
	if abs, err := filepath.Abs(opts.KitRoot); err == nil {
		opts.KitRoot = abs
	}
	if err := validateBlindPaths(opts); err != nil {
		return blindSetupError("%v", err)
	}
	skillDigest, err := readBlindSkillDigest(opts)
	if err != nil {
		return blindSetupError("%v", err)
	}
	rubricDigest, err := blindRubricDigest(opts.CorpusDir)
	if err != nil {
		return blindSetupError("%v", err)
	}
	specs, err := loadBlindCases(opts.CorpusDir, opts.CaseIDs)
	if err != nil {
		return blindSetupError("%v", err)
	}
	caseResults := make([]CaseResult, 0, len(specs))
	for _, spec := range specs {
		caseResults = append(caseResults, RunCase(opts.ReplayOptions, spec.dir))
	}
	rep := BuildReport(opts.ReplayOptions, caseResults)
	if rep.ExitCode != ExitOK {
		return rep, fmt.Errorf("replay failed with exit code %d", rep.ExitCode)
	}

	r := &runner{opts: opts.ReplayOptions, kitRoot: opts.KitRoot}
	reviews, designs, err := gatherBlindSources(specs, rep)
	if err != nil {
		return blindSetupError("%v", err)
	}
	shuffleBlindSources(opts.Seed, reviews, designs)

	index := BlindIndex{SchemaVersion: BlindExportSchemaVersion}
	reviewInputs, reviewResults, reviewIDs, err := buildBlindReviewItems(opts, r, reviews)
	if err != nil {
		return blindSetupError("%v", err)
	}
	index.ReviewIDs = reviewIDs
	designInputs, designEntries, designIDs := buildBlindDesignItems(designs)
	index.DesignIDs = designIDs
	grader := GraderKey{
		SchemaVersion:       BlindExportSchemaVersion,
		CorpusSchemaVersion: CorpusSchemaVersion,
		GraderVersion:       GraderVersion,
		SkillRevision:       r.skillRevision(),
		SkillDigest:         skillDigest,
		RubricDigest:        rubricDigest,
		Seed:                opts.Seed,
		ToolVersions:        rep.ToolVersions,
		ReviewItems:         reviewResults,
		DesignItems:         designEntries,
	}
	if err := publishBlindOutputs(opts, index, reviewInputs, designInputs, designs, grader); err != nil {
		return blindSetupError("%v", err)
	}
	return rep, nil
}

func publishBlindOutputs(opts BlindExportOptions, index BlindIndex, reviews []BlindReviewInput, designs []BlindDesignInput, sources []blindDesignSource, grader GraderKey) error {
	blindAbs, err := filepath.Abs(opts.BlindDir)
	if err != nil {
		return err
	}
	graderAbs, err := filepath.Abs(opts.GraderPath)
	if err != nil {
		return err
	}
	graderBytes, err := json.MarshalIndent(grader, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal grader key: %w", err)
	}

	if err := os.MkdirAll(filepath.Dir(blindAbs), 0o755); err != nil {
		return fmt.Errorf("blind parent dir: %w", err)
	}
	stageBlind, err := os.MkdirTemp(filepath.Dir(blindAbs), ".blind-stage-*")
	if err != nil {
		return fmt.Errorf("create blind staging dir: %w", err)
	}
	defer func() {
		if stageBlind != "" {
			_ = os.RemoveAll(stageBlind)
		}
	}()
	if err := os.Chmod(stageBlind, 0o755); err != nil {
		return fmt.Errorf("chmod blind staging dir: %w", err)
	}
	if err := writeBlindExport(stageBlind, index, reviews, designs, sources); err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(graderAbs), 0o755); err != nil {
		return fmt.Errorf("grader parent dir: %w", err)
	}
	stageGrader, err := writeStagedFile(filepath.Dir(graderAbs), ".grader-stage-*", graderBytes)
	if err != nil {
		return fmt.Errorf("stage grader key: %w", err)
	}
	defer func() {
		if stageGrader != "" {
			_ = os.Remove(stageGrader)
		}
	}()

	// Re-validate targets right before publish so post-preflight races fail closed.
	if err := validateBlindPaths(opts); err != nil {
		return err
	}
	_, statErr := os.Lstat(blindAbs)
	blindExisted := statErr == nil

	ownFiles, ownDirs, err := publishStagedBlind(stageBlind, blindAbs, blindExisted)
	if err != nil {
		return err
	}
	if !blindExisted {
		stageBlind = ""
	}

	if err := rejectBlindLeafSymlink(graderAbs); err != nil {
		rollbackOwnBlindEntries(blindAbs, ownFiles, ownDirs, blindExisted)
		return fmt.Errorf("grader key path: %w", err)
	}
	if err := os.Rename(stageGrader, graderAbs); err != nil {
		rollbackOwnBlindEntries(blindAbs, ownFiles, ownDirs, blindExisted)
		return fmt.Errorf("publish grader key: %w", err)
	}
	stageGrader = ""
	return nil
}

// publishStagedBlind publishes stageBlind to blindAbs safely for both absent
// and pre-created empty target directories. Returns only the files and dirs
// owned by this export so rollback never deletes unrelated concurrent entries.
func publishStagedBlind(stageBlind, blindAbs string, existed bool) ([]string, []string, error) {
	ownFiles, ownDirs, err := collectTreeEntries(stageBlind)
	if err != nil {
		return nil, nil, err
	}
	if !existed {
		// Go os.Rename fails with EEXIST if blindAbs was created concurrently.
		if err := os.Rename(stageBlind, blindAbs); err != nil {
			return nil, nil, fmt.Errorf("publish blind export: %w", err)
		}
		return ownFiles, ownDirs, nil
	}
	indexBytes, err := os.ReadFile(filepath.Join(stageBlind, "index.json"))
	if err != nil {
		return nil, nil, fmt.Errorf("read staged index: %w", err)
	}
	publishedFiles := make([]string, 0, len(ownFiles))
	publishedDirs := make([]string, 0, len(ownDirs))
	rollback := func() {
		rollbackOwnBlindEntries(blindAbs, publishedFiles, publishedDirs, true)
	}
	for _, sub := range []string{"review", "design"} {
		if err := os.Rename(filepath.Join(stageBlind, sub), filepath.Join(blindAbs, sub)); err != nil {
			rollback()
			return nil, nil, fmt.Errorf("publish blind %s dir: %w", sub, err)
		}
		prefix := sub + string(filepath.Separator)
		for _, f := range ownFiles {
			if strings.HasPrefix(f, prefix) {
				publishedFiles = append(publishedFiles, f)
			}
		}
		for _, d := range ownDirs {
			if d == sub || strings.HasPrefix(d, prefix) {
				publishedDirs = append(publishedDirs, d)
			}
		}
	}
	idxPath := filepath.Join(blindAbs, "index.json")
	if err := writeExclusiveFile(idxPath, indexBytes); err != nil {
		rollback()
		return nil, nil, fmt.Errorf("publish blind index: %w", err)
	}
	publishedFiles = append(publishedFiles, "index.json")

	// Reject if any unrelated entry appeared in blindAbs concurrently.
	entries, err := os.ReadDir(blindAbs)
	if err != nil {
		rollback()
		return nil, nil, err
	}
	for _, e := range entries {
		switch e.Name() {
		case "review", "design", "index.json":
		default:
			rollback()
			return nil, nil, fmt.Errorf("blind output directory modified concurrently: unexpected entry %q", e.Name())
		}
	}
	return publishedFiles, publishedDirs, nil
}

func writeExclusiveFile(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}

func writeStagedFile(dir, pattern string, data []byte) (string, error) {
	f, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", err
	}
	name := f.Name()
	cleanup := func(cause error) (string, error) {
		_ = f.Close()
		_ = os.Remove(name)
		return "", cause
	}
	if _, err := f.Write(data); err != nil {
		return cleanup(err)
	}
	if err := f.Chmod(0o644); err != nil {
		return cleanup(err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(name)
		return "", err
	}
	return name, nil
}

func collectTreeEntries(root string) ([]string, []string, error) {
	var files, dirs []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == root {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if d.IsDir() {
			dirs = append(dirs, rel)
		} else {
			files = append(files, rel)
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	sort.Slice(dirs, func(i, j int) bool { return len(dirs[i]) > len(dirs[j]) })
	return files, dirs, nil
}

// rollbackOwnBlindEntries removes only the exact files and empty directories
// published by this export, never deleting unrelated concurrent files.
func rollbackOwnBlindEntries(blindAbs string, ownFiles, ownDirs []string, existed bool) {
	for _, rel := range ownFiles {
		_ = os.Remove(filepath.Join(blindAbs, rel))
	}
	for _, rel := range ownDirs {
		_ = os.Remove(filepath.Join(blindAbs, rel))
	}
	if !existed {
		_ = os.Remove(blindAbs)
	}
}

func gatherBlindSources(specs []blindCaseSpec, rep RunReport) ([]blindReviewSource, []blindDesignSource, error) {
	resultsByCase := map[string]CaseResult{}
	for _, cr := range rep.Cases {
		resultsByCase[cr.CaseID] = cr
	}
	var reviews []blindReviewSource
	var designs []blindDesignSource
	for _, spec := range specs {
		cr, ok := resultsByCase[spec.manifest.CaseID]
		if !ok {
			return nil, nil, fmt.Errorf("missing replay result for case %s", spec.manifest.CaseID)
		}
		patchDigests := map[string]string{}
		for _, v := range spec.manifest.Variants {
			vr, found := findVariantResult(cr.Variants, v.ID)
			if !found {
				return nil, nil, fmt.Errorf("missing replay result for %s/%s", spec.manifest.CaseID, v.ID)
			}
			patchDigests[v.ID] = vr.PatchDigest
			reviews = append(reviews, blindReviewSource{
				caseID:         spec.manifest.CaseID,
				variantID:      v.ID,
				caseDir:        spec.dir,
				manifest:       spec.manifest,
				variant:        v,
				task:           spec.task,
				baselineDigest: cr.BaselineDigest,
				variantResult:  vr,
			})
		}
		designs = append(designs, blindDesignSource{
			caseID:              spec.manifest.CaseID,
			caseDir:             spec.dir,
			manifest:            spec.manifest,
			task:                spec.task,
			baseline:            spec.baseline,
			baselineDigest:      cr.BaselineDigest,
			variantPatchDigests: patchDigests,
		})
	}
	return reviews, designs, nil
}

func findVariantResult(results []VariantResult, variantID string) (VariantResult, bool) {
	for _, candidate := range results {
		if candidate.VariantID == variantID {
			return candidate, true
		}
	}
	return VariantResult{}, false
}

func shuffleBlindSources(seed int64, reviews []blindReviewSource, designs []blindDesignSource) {
	sort.Slice(reviews, func(i, j int) bool {
		if reviews[i].caseID != reviews[j].caseID {
			return reviews[i].caseID < reviews[j].caseID
		}
		return reviews[i].variantID < reviews[j].variantID
	})
	sort.Slice(designs, func(i, j int) bool { return designs[i].caseID < designs[j].caseID })
	newBlindRand(seed, 0x9e3779b97f4a7c15).Shuffle(len(reviews), func(i, j int) {
		reviews[i], reviews[j] = reviews[j], reviews[i]
	})
	newBlindRand(seed, 0x517cc1b727220a95).Shuffle(len(designs), func(i, j int) {
		designs[i], designs[j] = designs[j], designs[i]
	})
}

func buildBlindReviewItems(opts BlindExportOptions, r *runner, reviews []blindReviewSource) ([]BlindReviewInput, []GraderReviewEntry, []string, error) {
	inputs := make([]BlindReviewInput, 0, len(reviews))
	entries := make([]GraderReviewEntry, 0, len(reviews))
	ids := make([]string, 0, len(reviews))
	for i, src := range reviews {
		itemID := fmt.Sprintf("R%02d", i+1)
		ids = append(ids, itemID)
		input, entry, err := buildBlindReviewItem(opts, r, src, itemID)
		if err != nil {
			return nil, nil, nil, err
		}
		inputs = append(inputs, input)
		entries = append(entries, entry)
	}
	return inputs, entries, ids, nil
}

func buildBlindReviewItem(opts BlindExportOptions, r *runner, src blindReviewSource, itemID string) (BlindReviewInput, GraderReviewEntry, error) {
	patchPath, err := confinedFile(src.caseDir, src.variant.Patch)
	if err != nil {
		return BlindReviewInput{}, GraderReviewEntry{}, fmt.Errorf("patch %s: %w", src.variant.ID, err)
	}
	patchBytes, err := os.ReadFile(patchPath)
	if err != nil {
		return BlindReviewInput{}, GraderReviewEntry{}, fmt.Errorf("read patch: %w", err)
	}
	sourceFiles, err := readBlindSourceFiles(r, src.manifest, src.caseDir, src.variant)
	if err != nil {
		return BlindReviewInput{}, GraderReviewEntry{}, fmt.Errorf("source files %s/%s: %w", src.caseID, src.variantID, err)
	}
	san := newBlindSanitizer(opts.KitRoot, opts.CorpusDir, src.caseDir)
	input := BlindReviewInput{
		ItemID:         itemID,
		TaskContract:   src.task,
		SourceFiles:    sourceFiles,
		CommandResults: blindCommandResults(src.manifest, src.variant, src.variantResult, san),
	}
	if src.variant.InputMode == InputModeSnapshot {
		input.InputMode = InputModeSnapshot
	} else {
		input.Diff = string(patchBytes)
	}
	taskDigest := sha256Hex([]byte(src.task))
	entry := GraderReviewEntry{
		ItemID:               itemID,
		CaseID:               src.caseID,
		VariantID:            src.variantID,
		ReviewFile:           filepath.Join("review", itemID+".json"),
		CaseDigest:           blindCaseDigest(src.manifest, src.baselineDigest, taskDigest),
		BaselineDigest:       src.baselineDigest,
		TaskContractDigest:   taskDigest,
		PatchDigest:          src.variantResult.PatchDigest,
		BasePatchDigest:      src.variantResult.BasePatchDigest,
		InputMode:            input.InputMode,
		DeterministicVersion: src.variant.Deterministic.Version,
		SemanticVersion:      src.variant.Semantic.Version,
		DeterministicChecks:  src.variantResult.Checks,
		ExpectedVerdict:      src.variant.Semantic.ExpectedVerdict,
		AllowZeroFindings:    src.variant.Semantic.AllowZeroFindings,
		ExpectedFindings:     src.variant.Semantic.ExpectedFindings,
		ForbiddenFindings:    src.variant.Semantic.ForbiddenFindings,
		BlindSpots:           src.variant.Deterministic.BlindSpots,
		FutureExpectations:   src.variant.Deterministic.FutureExpectations,
		DivergenceScenario:   src.variant.Semantic.Packet.DivergenceScenario,
	}
	return input, entry, nil
}

func buildBlindDesignItems(designs []blindDesignSource) ([]BlindDesignInput, []GraderDesignEntry, []string) {
	inputs := make([]BlindDesignInput, 0, len(designs))
	entries := make([]GraderDesignEntry, 0, len(designs))
	ids := make([]string, 0, len(designs))
	for i, src := range designs {
		itemID := fmt.Sprintf("D%02d", i+1)
		ids = append(ids, itemID)
		taskDigest := sha256Hex([]byte(src.task))
		inputs = append(inputs, BlindDesignInput{
			ItemID:         itemID,
			TaskContract:   src.task,
			BaselineDigest: src.baselineDigest,
		})
		entries = append(entries, GraderDesignEntry{
			ItemID:              itemID,
			CaseID:              src.caseID,
			DesignDir:           filepath.Join("design", itemID),
			CaseDigest:          blindCaseDigest(src.manifest, src.baselineDigest, taskDigest),
			BaselineDigest:      src.baselineDigest,
			TaskContractDigest:  taskDigest,
			VariantPatchDigests: src.variantPatchDigests,
		})
	}
	return inputs, entries, ids
}

func writeBlindExport(blindDir string, index BlindIndex, reviews []BlindReviewInput, designs []BlindDesignInput, sources []blindDesignSource) error {
	if err := os.MkdirAll(filepath.Join(blindDir, "review"), 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(blindDir, "design"), 0o755); err != nil {
		return err
	}
	indexBytes, err := json.MarshalIndent(index, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(blindDir, "index.json"), indexBytes, 0o644); err != nil {
		return err
	}
	for i := range reviews {
		data, err := json.MarshalIndent(reviews[i], "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(blindDir, "review", reviews[i].ItemID+".json"), data, 0o644); err != nil {
			return err
		}
	}
	for i := range designs {
		dir := filepath.Join(blindDir, "design", designs[i].ItemID)
		if err := os.MkdirAll(filepath.Join(dir, "baseline"), 0o755); err != nil {
			return err
		}
		inputBytes, err := json.MarshalIndent(designs[i], "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, "input.json"), inputBytes, 0o644); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, "task.md"), []byte(sources[i].task), 0o644); err != nil {
			return err
		}
		exclude := append([]string{}, sources[i].manifest.Baseline.CopyExclude...)
		exclude = append(exclude, "patches", "_probes", "manifest.yaml", "contracts.md")
		if err := copyTree(sources[i].baseline, filepath.Join(dir, "baseline"), exclude); err != nil {
			return err
		}
	}
	return nil
}
