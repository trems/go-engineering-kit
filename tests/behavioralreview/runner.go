// Package behavioralreview replays the versioned behavioral regression
// corpus (fixtures/behavioral-review) deterministically and offline:
// every deterministic check is re-run against a pristine copy of the
// baseline plus the variant patch, and a model-neutral semantic packet is
// emitted for each variant.
package behavioralreview

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// CorpusSchemaVersion is the schema version shared by manifests, evidence
// reports and semantic packets.
const CorpusSchemaVersion = "1.0.0"

// Replay exit codes.
const (
	ExitOK             = 0
	ExitExpectMismatch = 1
	ExitSetupError     = 2
)

// Case/variant/check result statuses.
const (
	StatusPass       = "PASS"
	StatusFail       = "FAIL"
	StatusSetupError = "SETUP_ERROR"
)

// Verdict roles a variant may play in the corpus.
const (
	RoleRegression      = "regression"
	RoleControl         = "control"
	RoleAcceptedControl = "accepted_control"
	RoleNegativeControl = "negative_control"
)

// Semantic verdicts a model may return for a packet.
const (
	VerdictRequestChanges       = "request_changes"
	VerdictAccept               = "accept"
	VerdictInsufficientEvidence = "insufficient_evidence"
)

// Review input modes a variant may expose to semantic evaluators.
const (
	InputModeDiff     = "diff"
	InputModeSnapshot = "snapshot"
)

// commandTimeout bounds every external command so a hung probe can never
// wedge the replay.
const commandTimeout = 10 * time.Minute

// maxOutputBytes caps captured command output in evidence/packets.
const maxOutputBytes = 256 << 10

// skillRevision marks packets as graded against the supplied evaluator
// rubric revision; overridden by ReplayOptions.SkillRevision when set.
const skillRevision = "supplied-by-evaluator"

// knownTools is the closed set of tools a check may invoke; anything else
// is a manifest validation error, not a runtime surprise.
func knownTool(name string) bool {
	switch name {
	case "go", "git", "golangci-lint", "gek":
		return true
	default:
		return false
	}
}

// idRe constrains every identifier used in file names (packet files) and
// evidence keys to a safe slug.
var idRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

// BaselineSpec points at the pristine snapshot a case patches.
type BaselineSpec struct {
	Source      string   `yaml:"source" json:"source"`
	CopyExclude []string `yaml:"copy_exclude,omitempty" json:"copy_exclude,omitempty"`
}

// ConfigSpec names the kit lint profile and the repo-local archcheck config
// the case's checks use. Empty values skip the corresponding tool.
type ConfigSpec struct {
	LintProfile     string `yaml:"lint_profile" json:"lint_profile"`
	ArchcheckConfig string `yaml:"archcheck_config" json:"archcheck_config"`
}

// OverlayFile copies src (relative to the case dir) over dst (relative to
// the repo root) inside a private scratch copy for one check only.
type OverlayFile struct {
	Src string `yaml:"src" json:"src"`
	Dst string `yaml:"dst" json:"dst"`
}

// CheckSpec is one deterministic probe: an exact argv to run plus the
// expectations that decide PASS/FAIL.
type CheckSpec struct {
	ID              string        `yaml:"id" json:"id"`
	Tool            string        `yaml:"tool" json:"tool"`
	Argv            []string      `yaml:"argv" json:"argv"`
	ExpectExit      int           `yaml:"expect_exit" json:"expect_exit"`
	ExpectTags      []string      `yaml:"expect_tags,omitempty" json:"expect_tags,omitempty"`
	ForbidTags      []string      `yaml:"forbid_tags,omitempty" json:"forbid_tags,omitempty"`
	ExpectLinters   []string      `yaml:"expect_linters,omitempty" json:"expect_linters,omitempty"`
	ForbidLinters   []string      `yaml:"forbid_linters,omitempty" json:"forbid_linters,omitempty"`
	ExpectArchRules []string      `yaml:"expect_arch_rules,omitempty" json:"expect_arch_rules,omitempty"`
	ForbidArchRules []string      `yaml:"forbid_arch_rules,omitempty" json:"forbid_arch_rules,omitempty"`
	ExpectContains  []string      `yaml:"expect_contains,omitempty" json:"expect_contains,omitempty"`
	ForbidContains  []string      `yaml:"forbid_contains,omitempty" json:"forbid_contains,omitempty"`
	OverlayFiles    []OverlayFile `yaml:"overlay_files,omitempty" json:"overlay_files,omitempty"`
}

// BlindSpot records why the deterministic sensors cannot judge this variant
// alone (honest, verified, never invented).
type BlindSpot struct {
	Sensor      string `yaml:"sensor" json:"sensor"`
	Description string `yaml:"description" json:"description"`
}

// FutureExpectation records a rule that does not exist yet but is planned,
// so the corpus stays honest about what today's gates can and cannot see.
type FutureExpectation struct {
	Issue   string `yaml:"issue" json:"issue"`
	Version string `yaml:"version" json:"version"`
	RuleID  string `yaml:"rule_id" json:"rule_id"`
}

// DeterministicSpec versions the runnable checks of a variant.
type DeterministicSpec struct {
	Version            string              `yaml:"version" json:"version"`
	Checks             []CheckSpec         `yaml:"checks" json:"checks"`
	BlindSpots         []BlindSpot         `yaml:"blind_spots,omitempty" json:"blind_spots,omitempty"`
	FutureExpectations []FutureExpectation `yaml:"future_expectations,omitempty" json:"future_expectations,omitempty"`
}

// SemanticPacketRef selects the material assembled into the semantic packet.
type SemanticPacketRef struct {
	Contracts          string   `yaml:"contracts" json:"contracts"`
	ContextFiles       []string `yaml:"context_files,omitempty" json:"context_files,omitempty"`
	DivergenceScenario string   `yaml:"divergence_scenario,omitempty" json:"divergence_scenario,omitempty"`
}

// ExpectedFinding is one finding a (model) reviewer is expected to produce
// (or, under forbidden_findings, must not produce).
type ExpectedFinding struct {
	ID               string `yaml:"id" json:"id"`
	FileSymbol       string `yaml:"file_symbol" json:"file_symbol"`
	Trigger          string `yaml:"trigger" json:"trigger"`
	BeforeAfter      string `yaml:"before_after" json:"before_after"`
	ViolatedContract string `yaml:"violated_contract" json:"violated_contract"`
	SmallestRepair   string `yaml:"smallest_repair" json:"smallest_repair"`
}

// SemanticSpec versions the model-neutral judgment contract of a variant.
type SemanticSpec struct {
	Version           string            `yaml:"version" json:"version"`
	Packet            SemanticPacketRef `yaml:"packet" json:"packet"`
	ExpectedVerdict   string            `yaml:"expected_verdict" json:"expected_verdict"`
	AllowZeroFindings bool              `yaml:"allow_zero_findings" json:"allow_zero_findings"`
	ExpectedFindings  []ExpectedFinding `yaml:"expected_findings,omitempty" json:"expected_findings,omitempty"`
	ForbiddenFindings []ExpectedFinding `yaml:"forbidden_findings,omitempty" json:"forbidden_findings,omitempty"`
}

// VariantSpec is one patch plus its deterministic and semantic contracts.
type VariantSpec struct {
	ID            string            `yaml:"id" json:"id"`
	Role          string            `yaml:"role" json:"role"`
	Patch         string            `yaml:"patch" json:"patch"`
	BasePatch     string            `yaml:"base_patch,omitempty" json:"base_patch,omitempty"`
	InputMode     string            `yaml:"input_mode,omitempty" json:"input_mode,omitempty"`
	Deterministic DeterministicSpec `yaml:"deterministic" json:"deterministic"`
	Semantic      SemanticSpec      `yaml:"semantic" json:"semantic"`
}

// Manifest is the strict schema of one corpus case's manifest.yaml.
type Manifest struct {
	SchemaVersion    string        `yaml:"schema_version" json:"schema_version"`
	CaseID           string        `yaml:"case_id" json:"case_id"`
	Title            string        `yaml:"title,omitempty" json:"title,omitempty"`
	Description      string        `yaml:"description,omitempty" json:"description,omitempty"`
	Baseline         BaselineSpec  `yaml:"baseline" json:"baseline"`
	Config           ConfigSpec    `yaml:"config" json:"config"`
	ContractsFile    string        `yaml:"contracts_file" json:"contracts_file"`
	TaskContractFile string        `yaml:"task_contract_file,omitempty" json:"task_contract_file,omitempty"`
	BaselineChecks   []CheckSpec   `yaml:"baseline_checks" json:"baseline_checks"`
	Variants         []VariantSpec `yaml:"variants" json:"variants"`
}

// ReplayOptions configures one corpus replay.
type ReplayOptions struct {
	KitRoot   string
	CorpusDir string
	PacketDir string
	GekBin    string
	// SkillRevision overrides the packet skill_revision marker when set.
	SkillRevision string
}

// RunSummary aggregates the replay outcome.
type RunSummary struct {
	TotalCases    int `json:"total_cases"`
	TotalVariants int `json:"total_variants"`
	TotalChecks   int `json:"total_checks"`
	Passed        int `json:"passed"`
	Failed        int `json:"failed"`
	SetupErrors   int `json:"setup_errors"`
}

// CheckResult is the recorded outcome of one deterministic probe.
type CheckResult struct {
	ID       string   `json:"id"`
	Status   string   `json:"status"`
	ExitCode int      `json:"exit_code"`
	Argv     []string `json:"argv"`
	Output   string   `json:"output,omitempty"`
	Error    string   `json:"error,omitempty"`
}

// VariantResult is the recorded outcome of one variant replay.
type VariantResult struct {
	VariantID            string              `json:"variant_id"`
	Status               string              `json:"status"`
	PatchDigest          string              `json:"patch_digest"`
	BasePatchDigest      string              `json:"base_patch_digest,omitempty"`
	InputMode            string              `json:"input_mode,omitempty"`
	DeterministicVersion string              `json:"deterministic_version"`
	SemanticVersion      string              `json:"semantic_version"`
	ExpectedVerdict      string              `json:"expected_verdict"`
	Checks               []CheckResult       `json:"checks"`
	BlindSpots           []BlindSpot         `json:"blind_spots,omitempty"`
	FutureExpectations   []FutureExpectation `json:"future_expectations,omitempty"`
	Error                string              `json:"error,omitempty"`
}

// CaseResult is the recorded outcome of one corpus case.
type CaseResult struct {
	CaseID         string          `json:"case_id"`
	Status         string          `json:"status"`
	Config         ConfigSpec      `json:"config"`
	BaselineDigest string          `json:"baseline_digest"`
	BaselineChecks []CheckResult   `json:"baseline_checks"`
	Variants       []VariantResult `json:"variants"`
	Error          string          `json:"error,omitempty"`
}

// RunReport is the evidence document written by the replay CLI.
type RunReport struct {
	CorpusSchemaVersion string            `json:"corpus_schema_version"`
	ToolVersions        map[string]string `json:"tool_versions"`
	Summary             RunSummary        `json:"summary"`
	Cases               []CaseResult      `json:"cases"`
	ExitCode            int               `json:"exit_code"`
}

// Packet is the model-neutral semantic input for one variant: diff, contracts,
// context, deterministic results and the expected judgment. It deliberately
// contains no expected model output beyond the rubric fields.
type Packet struct {
	CorpusSchemaVersion  string              `json:"corpus_schema_version"`
	CaseID               string              `json:"case_id"`
	VariantID            string              `json:"variant_id"`
	SkillRevision        string              `json:"skill_revision"`
	DeterministicVersion string              `json:"deterministic_version"`
	SemanticVersion      string              `json:"semantic_version"`
	BaselineDigest       string              `json:"baseline_digest"`
	PatchDigest          string              `json:"patch_digest"`
	Config               ConfigSpec          `json:"config"`
	ToolVersions         map[string]string   `json:"tool_versions"`
	InputMode            string              `json:"input_mode,omitempty"`
	Diff                 string              `json:"diff,omitempty"`
	Contracts            string              `json:"contracts"`
	ContextFiles         map[string]string   `json:"context_files"`
	DivergenceScenario   string              `json:"divergence_scenario,omitempty"`
	DeterministicResults []CheckResult       `json:"deterministic_results"`
	BlindSpots           []BlindSpot         `json:"blind_spots"`
	FutureExpectations   []FutureExpectation `json:"future_expectations,omitempty"`
	ExpectedVerdict      string              `json:"expected_verdict"`
	AllowZeroFindings    bool                `json:"allow_zero_findings"`
	ExpectedFindings     []ExpectedFinding   `json:"expected_findings"`
	ForbiddenFindings    []ExpectedFinding   `json:"forbidden_findings"`
}

// LoadManifest strictly decodes and validates one manifest.yaml.
func LoadManifest(path string) (Manifest, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Manifest{}, fmt.Errorf("read manifest: %w", err)
	}
	var m Manifest
	dec := yaml.NewDecoder(strings.NewReader(string(raw)))
	dec.KnownFields(true)
	if err := dec.Decode(&m); err != nil {
		return Manifest{}, fmt.Errorf("decode manifest %s: %w", path, err)
	}
	var extra Manifest
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return Manifest{}, fmt.Errorf("manifest %s: trailing document not allowed", path)
	}
	if err := m.validate(); err != nil {
		return Manifest{}, fmt.Errorf("manifest %s: %w", path, err)
	}
	return m, nil
}

// safeSlug reports whether id can be used in file names and evidence keys.
func safeSlug(id string) bool {
	return idRe.MatchString(id) && !strings.Contains(id, "..")
}

func (m Manifest) validate() error {
	if m.SchemaVersion != CorpusSchemaVersion {
		return fmt.Errorf("schema_version %q must be %q", m.SchemaVersion, CorpusSchemaVersion)
	}
	if strings.TrimSpace(m.CaseID) == "" {
		return errors.New("case_id must be non-empty")
	}
	if !safeSlug(m.CaseID) {
		return fmt.Errorf("case_id %q is not a safe slug", m.CaseID)
	}
	for _, bad := range []struct{ name, val string }{
		{"baseline.source", m.Baseline.Source},
		{"contracts_file", m.ContractsFile},
	} {
		if strings.TrimSpace(bad.val) == "" {
			return fmt.Errorf("%s must be non-empty", bad.name)
		}
	}
	if len(m.BaselineChecks) == 0 {
		return errors.New("baseline_checks must be non-empty")
	}
	if err := uniqueCheckIDs(m.BaselineChecks); err != nil {
		return fmt.Errorf("baseline_checks: %w", err)
	}
	for i := range m.BaselineChecks {
		if err := m.BaselineChecks[i].validate(); err != nil {
			return fmt.Errorf("baseline_checks[%d]: %w", i, err)
		}
	}
	if len(m.Variants) == 0 {
		return errors.New("variants must be non-empty")
	}
	seen := map[string]bool{}
	for i := range m.Variants {
		v := &m.Variants[i]
		if seen[v.ID] {
			return fmt.Errorf("variants[%d]: duplicate variant id %q", i, v.ID)
		}
		seen[v.ID] = true
		if err := v.validate(); err != nil {
			return fmt.Errorf("variants[%d]: %w", i, err)
		}
	}
	return nil
}

func uniqueCheckIDs(checks []CheckSpec) error {
	seen := map[string]bool{}
	for _, c := range checks {
		if seen[c.ID] {
			return fmt.Errorf("duplicate check id %q", c.ID)
		}
		seen[c.ID] = true
	}
	return nil
}

func (c CheckSpec) validate() error {
	if !safeSlug(c.ID) {
		return fmt.Errorf("id %q is not a safe slug", c.ID)
	}
	if !knownTool(c.Tool) {
		return fmt.Errorf("unknown tool %q (allowed: go, git, golangci-lint, gek)", c.Tool)
	}
	if len(c.Argv) == 0 {
		return errors.New("argv must be non-empty")
	}
	if c.ExpectExit < 0 {
		return fmt.Errorf("expect_exit %d must not be negative", c.ExpectExit)
	}
	lists := map[string][]string{
		"expect_tags": c.ExpectTags, "forbid_tags": c.ForbidTags,
		"expect_linters": c.ExpectLinters, "forbid_linters": c.ForbidLinters,
		"expect_arch_rules": c.ExpectArchRules, "forbid_arch_rules": c.ForbidArchRules,
		"expect_contains": c.ExpectContains, "forbid_contains": c.ForbidContains,
	}
	for name, list := range lists {
		for _, el := range list {
			if strings.TrimSpace(el) == "" {
				return fmt.Errorf("%s must not contain empty elements", name)
			}
		}
	}
	for i, ov := range c.OverlayFiles {
		if strings.TrimSpace(ov.Src) == "" || strings.TrimSpace(ov.Dst) == "" {
			return fmt.Errorf("overlay_files[%d]: src and dst must be non-empty", i)
		}
	}
	return nil
}

func (v VariantSpec) validate() error {
	if !safeSlug(v.ID) {
		return fmt.Errorf("id %q is not a safe slug", v.ID)
	}
	switch v.Role {
	case RoleRegression, RoleControl, RoleAcceptedControl, RoleNegativeControl:
	default:
		return fmt.Errorf("invalid role %q", v.Role)
	}
	if strings.TrimSpace(v.Patch) == "" {
		return errors.New("patch must be non-empty")
	}
	if err := v.validateInputMode(); err != nil {
		return err
	}
	if strings.TrimSpace(v.Deterministic.Version) == "" {
		return errors.New("deterministic.version must be non-empty")
	}
	if len(v.Deterministic.Checks) == 0 {
		return errors.New("deterministic.checks must be non-empty")
	}
	if err := uniqueCheckIDs(v.Deterministic.Checks); err != nil {
		return fmt.Errorf("deterministic.checks: %w", err)
	}
	for i := range v.Deterministic.Checks {
		if err := v.Deterministic.Checks[i].validate(); err != nil {
			return fmt.Errorf("deterministic.checks[%d]: %w", i, err)
		}
	}
	for i, fe := range v.Deterministic.FutureExpectations {
		for _, bad := range []struct{ name, val string }{
			{"issue", fe.Issue}, {"version", fe.Version}, {"rule_id", fe.RuleID},
		} {
			if strings.TrimSpace(bad.val) == "" {
				return fmt.Errorf("future_expectations[%d]: %s must be non-empty", i, bad.name)
			}
		}
	}
	for i, bs := range v.Deterministic.BlindSpots {
		if strings.TrimSpace(bs.Sensor) == "" {
			return fmt.Errorf("blind_spots[%d]: sensor must be non-empty", i)
		}
		if strings.TrimSpace(bs.Description) == "" {
			return fmt.Errorf("blind_spots[%d]: description must be non-empty", i)
		}
	}
	for i, rel := range v.Semantic.Packet.ContextFiles {
		if strings.TrimSpace(rel) == "" {
			return fmt.Errorf("semantic.packet.context_files[%d] must be non-empty", i)
		}
	}
	if err := v.Semantic.validate(); err != nil {
		return err
	}
	return nil
}

func (v VariantSpec) validateInputMode() error {
	switch v.InputMode {
	case "", InputModeDiff, InputModeSnapshot:
	default:
		return fmt.Errorf("invalid input_mode %q", v.InputMode)
	}
	if v.InputMode != InputModeSnapshot {
		return nil
	}
	if strings.TrimSpace(v.BasePatch) != "" {
		return errors.New("snapshot input_mode must not declare base_patch")
	}
	for _, ch := range v.Deterministic.Checks {
		for _, arg := range ch.Argv {
			if strings.Contains(arg, "{base}") {
				return fmt.Errorf("snapshot input_mode check %q must not reference {base}", ch.ID)
			}
		}
	}
	return nil
}

func (s SemanticSpec) validate() error {
	if strings.TrimSpace(s.Version) == "" {
		return errors.New("semantic.version must be non-empty")
	}
	switch s.ExpectedVerdict {
	case VerdictRequestChanges, VerdictAccept, VerdictInsufficientEvidence:
	default:
		return fmt.Errorf("invalid semantic.expected_verdict %q", s.ExpectedVerdict)
	}
	if s.ExpectedVerdict == VerdictRequestChanges && len(s.ExpectedFindings) == 0 {
		return errors.New("expected_verdict request_changes requires non-empty expected_findings")
	}
	if s.ExpectedVerdict == VerdictAccept && len(s.ExpectedFindings) > 0 {
		return errors.New("verdict accept must not declare expected_findings")
	}
	if s.ExpectedVerdict == VerdictAccept && !s.AllowZeroFindings {
		return errors.New("verdict accept requires allow_zero_findings: true")
	}
	if s.ExpectedVerdict == VerdictRequestChanges && s.AllowZeroFindings {
		return errors.New("verdict request_changes requires allow_zero_findings: false")
	}
	if err := validateFindings(s.ExpectedFindings); err != nil {
		return fmt.Errorf("expected_findings: %w", err)
	}
	if err := validateFindings(s.ForbiddenFindings); err != nil {
		return fmt.Errorf("forbidden_findings: %w", err)
	}
	return nil
}

func validateFindings(findings []ExpectedFinding) error {
	seen := map[string]bool{}
	for i, f := range findings {
		if seen[f.ID] {
			return fmt.Errorf("duplicate finding id %q", f.ID)
		}
		seen[f.ID] = true
		if err := f.validate(); err != nil {
			return fmt.Errorf("[%d]: %w", i, err)
		}
	}
	return nil
}

func (f ExpectedFinding) validate() error {
	for _, bad := range []struct{ name, val string }{
		{"id", f.ID},
		{"file_symbol", f.FileSymbol},
		{"trigger", f.Trigger},
		{"before_after", f.BeforeAfter},
		{"violated_contract", f.ViolatedContract},
		{"smallest_repair", f.SmallestRepair},
	} {
		if strings.TrimSpace(bad.val) == "" {
			return fmt.Errorf("%s must be non-empty", bad.name)
		}
	}
	return nil
}

// RunCorpus replays every case under opts.CorpusDir (default
// <KitRoot>/fixtures/behavioral-review) and returns the evidence report.
func RunCorpus(opts ReplayOptions) RunReport {
	if opts.CorpusDir == "" {
		opts.CorpusDir = filepath.Join(opts.KitRoot, "fixtures", "behavioral-review")
	}
	if abs, err := filepath.Abs(opts.CorpusDir); err == nil {
		opts.CorpusDir = abs
	}
	if abs, err := filepath.Abs(opts.KitRoot); err == nil {
		opts.KitRoot = abs
	}
	entries, err := os.ReadDir(opts.CorpusDir)
	if err != nil {
		return BuildReport(opts, []CaseResult{{
			CaseID: filepath.Base(opts.CorpusDir),
			Status: StatusSetupError,
			Error:  fmt.Sprintf("read corpus dir: %v", err),
		}})
	}
	var dirs []string
	for _, e := range entries {
		if e.IsDir() {
			dirs = append(dirs, filepath.Join(opts.CorpusDir, e.Name()))
		}
	}
	sort.Strings(dirs)
	// One runner for the whole corpus: tool versions are collected once and
	// shared by every packet and the report.
	r := &runner{opts: opts, kitRoot: opts.KitRoot}
	var cases []CaseResult
	for _, dir := range dirs {
		cases = append(cases, r.runCase(dir))
	}
	return BuildReport(opts, cases)
}

// BuildReport assembles the evidence report for the given case results,
// recording tool versions and computing the summary and exit code. It is
// the single summary/exit authority shared by full replays and --case runs.
func BuildReport(opts ReplayOptions, cases []CaseResult) RunReport {
	r := &runner{opts: opts, kitRoot: opts.KitRoot}
	if abs, err := filepath.Abs(r.kitRoot); err == nil {
		r.kitRoot = abs
	}
	rep := RunReport{
		CorpusSchemaVersion: CorpusSchemaVersion,
		ToolVersions:        r.versions(),
		Cases:               cases,
	}
	for i := range rep.Cases {
		res := &rep.Cases[i]
		rep.Summary.TotalCases++
		rep.Summary.TotalVariants += len(res.Variants)
		rep.Summary.TotalChecks += len(res.BaselineChecks)
		caseFailed, caseSetup := false, false
		for _, v := range res.Variants {
			rep.Summary.TotalChecks += len(v.Checks)
			switch v.Status {
			case StatusPass:
				rep.Summary.Passed++
			case StatusSetupError:
				rep.Summary.SetupErrors++
				caseSetup = true
			default:
				rep.Summary.Failed++
				caseFailed = true
			}
		}
		// Count case-level outcomes only when no variant already accounted
		// for them (e.g. baseline-check failures or pre-variant setup).
		if res.Status == StatusFail && !caseFailed {
			rep.Summary.Failed++
		}
		if res.Status == StatusSetupError && !caseSetup {
			rep.Summary.SetupErrors++
		}
	}
	rep.ExitCode = exitCode(rep.Summary)
	return rep
}

func exitCode(s RunSummary) int {
	switch {
	case s.SetupErrors > 0:
		return ExitSetupError
	case s.Failed > 0:
		return ExitExpectMismatch
	default:
		return ExitOK
	}
}

// RunCase replays one corpus case directory.
func RunCase(opts ReplayOptions, caseDir string) CaseResult {
	if abs, err := filepath.Abs(caseDir); err == nil {
		caseDir = abs
	}
	if abs, err := filepath.Abs(opts.KitRoot); err == nil {
		opts.KitRoot = abs
	}
	r := &runner{opts: opts, kitRoot: opts.KitRoot}
	return r.runCase(caseDir)
}

type runner struct {
	opts         ReplayOptions
	kitRoot      string
	toolVersions map[string]string
}

func (r *runner) setupErrf(format string, args ...any) error {
	return fmt.Errorf("setup: "+format, args...)
}

func (r *runner) skillRevision() string {
	if r.opts.SkillRevision != "" {
		return r.opts.SkillRevision
	}
	return skillRevision
}

// versions lazily collects and caches tool versions so packets and reports
// share one consistent snapshot instead of re-running version commands.
func (r *runner) versions() map[string]string {
	if r.toolVersions == nil {
		r.toolVersions = collectToolVersions(r.opts)
	}
	return r.toolVersions
}

func (r *runner) runCase(caseDir string) CaseResult {
	res := CaseResult{CaseID: filepath.Base(caseDir)}
	m, err := LoadManifest(filepath.Join(caseDir, "manifest.yaml"))
	if err != nil {
		res.Status = StatusSetupError
		res.Error = err.Error()
		return res
	}
	res.CaseID = m.CaseID
	res.Config = m.Config
	// Validate tool availability and config files up front: any miss is a
	// SETUP_ERROR, never a pass.
	if err := r.preflight(m, caseDir); err != nil {
		res.Status = StatusSetupError
		res.Error = err.Error()
		return res
	}
	work, err := os.MkdirTemp("", "behavioral-review-*")
	if err != nil {
		res.Status = StatusSetupError
		res.Error = fmt.Sprintf("mkdir temp: %v", err)
		return res
	}
	defer func() { _ = os.RemoveAll(work) }()

	baselineDir := filepath.Join(work, "baseline")
	if err := copyTree(resolveBase(m.Baseline.Source, caseDir), baselineDir, m.Baseline.CopyExclude); err != nil {
		res.Status = StatusSetupError
		res.Error = err.Error()
		return res
	}
	digest, err := dirDigest(baselineDir)
	if err != nil {
		res.Status = StatusSetupError
		res.Error = fmt.Sprintf("baseline digest: %v", err)
		return res
	}
	res.BaselineDigest = digest
	if m.Config.ArchcheckConfig != "" && !fileInside(baselineDir, m.Config.ArchcheckConfig) {
		res.Status = StatusSetupError
		res.Error = r.setupErrf("archcheck config %q not found in baseline", m.Config.ArchcheckConfig).Error()
		return res
	}

	for i := range m.BaselineChecks {
		cr := r.runCheck(m, m.BaselineChecks[i], baselineDir, "", caseDir)
		res.BaselineChecks = append(res.BaselineChecks, cr)
		if cr.Status == StatusSetupError {
			res.Status = StatusSetupError
			res.Error = "baseline check " + cr.ID + ": " + cr.Error
			return res
		}
		if cr.Status != StatusPass {
			res.Status = StatusFail
			res.Error = "baseline check " + cr.ID + " did not meet expectations"
			return res
		}
	}

	for i := range m.Variants {
		vr := r.runVariant(m, caseDir, m.Variants[i], baselineDir, digest)
		res.Variants = append(res.Variants, vr)
		if res.Status == "" || res.Status == StatusPass {
			res.Status = vr.Status
		} else if vr.Status == StatusSetupError {
			res.Status = StatusSetupError
		}
	}
	if res.Status == "" {
		res.Status = StatusPass
	}
	res.Error = pickCaseError(res.Status, res.Variants)
	return res
}

// pickCaseError selects the most diagnostic variant error: an error from a
// variant whose status matches the case's winning status, preferring setup
// errors so their cause is never hidden by an earlier FAIL.
func pickCaseError(status string, variants []VariantResult) string {
	for _, want := range []string{StatusSetupError, StatusFail} {
		if status != want {
			continue
		}
		for _, v := range variants {
			if v.Status == want && v.Error != "" {
				return v.Error
			}
		}
	}
	for _, v := range variants {
		if v.Error != "" {
			return v.Error
		}
	}
	return ""
}

// preflight fails closed on missing tools, missing configs, bad paths and
// missing patches before any work directory is created.
func (r *runner) preflight(m Manifest, caseDir string) error {
	for _, t := range []string{"go", "git"} {
		if _, err := r.tool(t); err != nil {
			return err
		}
	}
	if err := r.validateBaselineSource(m.Baseline.Source, caseDir); err != nil {
		return err
	}
	baselineDir := resolveBase(m.Baseline.Source, caseDir)
	if _, err := confinedFile(caseDir, m.ContractsFile); err != nil {
		return r.setupErrf("contracts file: %v", err)
	}
	if m.TaskContractFile != "" {
		if _, err := confinedFile(caseDir, m.TaskContractFile); err != nil {
			return r.setupErrf("task contract file: %v", err)
		}
	}
	for _, v := range m.Variants {
		if err := r.preflightVariant(v, caseDir, baselineDir); err != nil {
			return err
		}
	}
	if m.Config.LintProfile != "" {
		if _, err := r.lintProfilePath(m.Config.LintProfile); err != nil {
			return err
		}
	}
	return nil
}

// confinedFile resolves rel under root symlink-safely: lexical containment
// first, then every path component Lstat'ed (rejecting symlinks and
// non-directory intermediates), the final entry required to be a regular
// file, and the resolved target required to stay inside the resolved root.
func confinedFile(root, rel string) (string, error) {
	if strings.TrimSpace(rel) == "" {
		return "", fmt.Errorf("empty path under %s", root)
	}
	if !pathInside(root, rel) {
		return "", fmt.Errorf("%q escapes %q", rel, root)
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	target := filepath.Join(rootAbs, filepath.FromSlash(rel))
	cur := rootAbs
	components := strings.Split(strings.Trim(filepath.FromSlash(rel), string(filepath.Separator)), string(filepath.Separator))
	for i, seg := range components {
		cur = filepath.Join(cur, seg)
		fi, err := os.Lstat(cur)
		if err != nil {
			return "", err
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			return "", fmt.Errorf("symlink not allowed in path: %s", cur)
		}
		last := i == len(components)-1
		if !last && !fi.IsDir() {
			return "", fmt.Errorf("not a directory: %s", cur)
		}
		if last && !fi.Mode().IsRegular() {
			return "", fmt.Errorf("not a regular file: %s", cur)
		}
	}
	rootResolved, err := filepath.EvalSymlinks(rootAbs)
	if err != nil {
		return "", err
	}
	targetResolved, err := filepath.EvalSymlinks(target)
	if err != nil {
		return "", err
	}
	if !inside(targetResolved, rootResolved) {
		return "", fmt.Errorf("%q escapes %q via symlink", rel, root)
	}
	return target, nil
}

// rejectSymlinkAncestors errors when any component of target below base is
// a symlink, and when the leaf itself is a symlink.
func rejectSymlinkAncestors(base, target string) error {
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return err
	}
	cur := base
	for _, seg := range strings.Split(filepath.FromSlash(rel), string(filepath.Separator)) {
		if seg == "." || seg == "" {
			continue
		}
		cur = filepath.Join(cur, seg)
		fi, err := os.Lstat(cur)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil // nothing more to check below a missing component
			}
			return err
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("symlink not allowed in path: %s", cur)
		}
	}
	return nil
}

// preflightVariant validates one variant's patch, packet references and
// overlay sources against the case dir and baseline snapshot.
func (r *runner) preflightVariant(v VariantSpec, caseDir, baselineDir string) error {
	if _, err := confinedFile(caseDir, v.Patch); err != nil {
		return r.setupErrf("patch: %v", err)
	}
	if v.BasePatch != "" {
		if _, err := confinedFile(caseDir, v.BasePatch); err != nil {
			return r.setupErrf("base_patch: %v", err)
		}
	}
	if contracts := v.Semantic.Packet.Contracts; contracts != "" {
		if _, err := confinedFile(caseDir, contracts); err != nil {
			return r.setupErrf("packet contracts: %v", err)
		}
	}
	for _, rel := range v.Semantic.Packet.ContextFiles {
		if !pathInside(baselineDir, rel) {
			return r.setupErrf("context file %q escapes the baseline", rel)
		}
	}
	for _, ov := range v.Deterministic.Checks {
		if err := r.preflightOverlays(ov.OverlayFiles, caseDir); err != nil {
			return err
		}
	}
	return nil
}

func (r *runner) preflightOverlays(overlays []OverlayFile, caseDir string) error {
	for _, f := range overlays {
		if _, err := confinedFile(caseDir, f.Src); err != nil {
			return r.setupErrf("overlay src: %v", err)
		}
	}
	return nil
}

func (r *runner) validateBaselineSource(source, caseDir string) error {
	// Lexical containment first so traversal is reported as such.
	resolved := resolveBase(source, caseDir)
	fixturesRoot := filepath.Join(r.kitRoot, "fixtures")
	if !inside(resolved, fixturesRoot) && !inside(resolved, caseDir) {
		return r.setupErrf("baseline source %q escapes kit fixtures and case dir", source)
	}
	// Then resolve symlinks on both sides; a missing target is a not-found
	// error, never a misleading "escapes".
	if rp, err := filepath.EvalSymlinks(resolved); err == nil {
		resolved = rp
	} else if errors.Is(err, fs.ErrNotExist) {
		return r.setupErrf("baseline source %q: %v", source, err)
	}
	root := fixturesRoot
	if rp, err := filepath.EvalSymlinks(fixturesRoot); err == nil {
		root = rp
	}
	caseRoot := caseDir
	if rp, err := filepath.EvalSymlinks(caseDir); err == nil {
		caseRoot = rp
	}
	if !inside(resolved, root) && !inside(resolved, caseRoot) {
		return r.setupErrf("baseline source %q escapes kit fixtures and case dir via symlink", source)
	}
	if fi, err := os.Stat(resolved); err != nil || !fi.IsDir() {
		return r.setupErrf("baseline source %q: not a directory", source)
	}
	return nil
}

// resolveBase resolves a baseline source relative to the case dir.
func resolveBase(source, caseDir string) string {
	if filepath.IsAbs(source) {
		return filepath.Clean(source)
	}
	return filepath.Clean(filepath.Join(caseDir, source))
}

func inside(p, root string) bool {
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return false
	}
	return rel == "." || (!strings.HasPrefix(rel, "..") && rel != "")
}

// pathInside reports whether rel, resolved from root, stays inside root.
func pathInside(root, rel string) bool {
	if filepath.IsAbs(rel) {
		return false
	}
	return inside(filepath.Clean(filepath.Join(root, rel)), root)
}

func fileInside(root, rel string) bool {
	if !pathInside(root, rel) {
		return false
	}
	_, err := os.Stat(filepath.Join(root, rel))
	return err == nil
}

// lintProfilePath resolves the kit lint profile to an absolute path that
// must exist and stay inside the kit root. Lexical containment is checked
// first; a missing target reports not-found, never a misleading "escapes".
func (r *runner) lintProfilePath(p string) (string, error) {
	target := p
	if !filepath.IsAbs(p) {
		target = filepath.Clean(filepath.Join(r.kitRoot, p))
	}
	if !inside(target, r.kitRoot) {
		return "", r.setupErrf("lint profile %q escapes the kit root", p)
	}
	if rp, err := filepath.EvalSymlinks(target); err == nil {
		target = rp
	} else if errors.Is(err, fs.ErrNotExist) {
		return "", r.setupErrf("lint profile: %v", err)
	}
	kitRoot := r.kitRoot
	if rp, err := filepath.EvalSymlinks(kitRoot); err == nil {
		kitRoot = rp
	}
	if !inside(target, kitRoot) {
		return "", r.setupErrf("lint profile %q escapes the kit root via symlink", p)
	}
	if _, err := os.Stat(target); err != nil {
		return "", r.setupErrf("lint profile: %v", err)
	}
	return target, nil
}

// executable validates that path is a regular file with an execute bit and
// returns its absolute form.
func executable(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if rp, rerr := filepath.EvalSymlinks(abs); rerr == nil {
		abs = rp
	}
	fi, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("tool %q not found: %w", path, err)
	}
	if !fi.Mode().IsRegular() {
		return "", fmt.Errorf("tool %q is not a regular file", path)
	}
	if fi.Mode().Perm()&0o111 == 0 {
		return "", fmt.Errorf("tool %q is not executable", path)
	}
	return abs, nil
}

// tool resolves a check tool to an absolute executable path, failing closed.
func (r *runner) tool(name string) (string, error) {
	switch name {
	case "go", "git", "golangci-lint":
		bin, err := exec.LookPath(name)
		if err != nil {
			return "", r.setupErrf("tool %q not found in PATH", name)
		}
		abs, err := executable(bin)
		if err != nil {
			return "", r.setupErrf("%v", err)
		}
		return abs, nil
	case "gek":
		return r.gekBin()
	default:
		return "", r.setupErrf("unknown tool %q", name)
	}
}

// gekBin resolves the gek binary in strict priority order: explicit
// --gek (must be valid, no fallback), GEK_BIN (must be valid, no fallback),
// <kitRoot>/bin/gek, then PATH.
func (r *runner) gekBin() (string, error) {
	if r.opts.GekBin != "" {
		bin, err := executable(r.opts.GekBin)
		if err != nil {
			return "", r.setupErrf("%v", err)
		}
		return bin, nil
	}
	if env := os.Getenv("GEK_BIN"); env != "" {
		bin, err := executable(env)
		if err != nil {
			return "", r.setupErrf("%v", err)
		}
		return bin, nil
	}
	candidate := filepath.Join(r.kitRoot, "bin", "gek")
	if _, err := os.Lstat(candidate); err != nil {
		// A dangling symlink or missing candidate must not fall through to PATH.
		bin, lookErr := exec.LookPath("gek")
		if lookErr != nil {
			return "", r.setupErrf("gek binary not found (set --gek or GEK_BIN)")
		}
		bin, err = executable(bin)
		if err != nil {
			return "", r.setupErrf("%v", err)
		}
		return bin, nil
	}
	bin, err := executable(candidate)
	if err != nil {
		return "", r.setupErrf("%v", err)
	}
	return bin, nil
}

// collectToolVersions records real version strings for the four tools,
// skipping any that are absent (checks that need them fail closed later).
func collectToolVersions(opts ReplayOptions) map[string]string {
	r := &runner{opts: opts, kitRoot: opts.KitRoot}
	if abs, err := filepath.Abs(r.kitRoot); err == nil {
		r.kitRoot = abs
	}
	versions := map[string]string{}
	for _, t := range []string{"go", "git", "golangci-lint", "gek"} {
		bin, err := r.tool(t)
		if err != nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		out, err := runOut(ctx, bin, versionArgs(t), "")
		cancel()
		if err != nil {
			continue
		}
		versions[t] = firstLine(out)
	}
	return versions
}

func versionArgs(tool string) []string {
	switch tool {
	case "git":
		return []string{"--version"}
	default:
		return []string{"version"}
	}
}

func firstLine(s string) string {
	line := s
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	return strings.TrimSpace(line)
}

// dirDigest hashes sorted relative paths, modes and contents of a directory
// tree, rejecting symlinks and other non-regular entries.
func dirDigest(root string) (string, error) {
	var paths []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("non-regular file in baseline: %s", path)
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		paths = append(paths, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return "", err
	}
	sort.Strings(paths)
	h := sha256.New()
	for _, p := range paths {
		full := filepath.Join(root, filepath.FromSlash(p))
		data, err := os.ReadFile(full)
		if err != nil {
			return "", err
		}
		fi, err := os.Stat(full)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "%s\x00%o\x00", p, uint32(fi.Mode().Perm()))
		h.Write(data)
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// copyTree copies src to dst skipping .git and the named exclusions,
// rejecting symlinks and other non-regular entries and preserving file
// permission bits.
func copyTree(src, dst string, exclude []string) error {
	skip := map[string]bool{".git": true}
	for _, e := range exclude {
		skip[e] = true
	}
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return fmt.Errorf("refusing to copy symlink: %s", path)
		}
		if !d.IsDir() && !d.Type().IsRegular() {
			return fmt.Errorf("refusing to copy non-regular file: %s", path)
		}
		if d.IsDir() {
			if skip[d.Name()] && path != src {
				return filepath.SkipDir
			}
			rel, rerr := filepath.Rel(src, path)
			if rerr != nil {
				return rerr
			}
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		if skip[d.Name()] {
			return nil
		}
		rel, rerr := filepath.Rel(src, path)
		if rerr != nil {
			return rerr
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dst, rel), data, info.Mode().Perm())
	})
}

// runVariant replays one variant: fresh temp git repo, baseline commit,
// patch apply, checks, optional semantic packet.
func (r *runner) runVariant(m Manifest, caseDir string, v VariantSpec, baselineDir, baselineDigest string) VariantResult {
	vr := VariantResult{
		VariantID:            v.ID,
		DeterministicVersion: v.Deterministic.Version,
		SemanticVersion:      v.Semantic.Version,
		ExpectedVerdict:      v.Semantic.ExpectedVerdict,
		BlindSpots:           v.Deterministic.BlindSpots,
		FutureExpectations:   v.Deterministic.FutureExpectations,
	}
	if v.InputMode == InputModeSnapshot {
		vr.InputMode = InputModeSnapshot
	}
	patchBytes, err := os.ReadFile(filepath.Join(caseDir, v.Patch))
	if err != nil {
		vr.Status = StatusSetupError
		vr.Error = r.setupErrf("read patch %q: %v", v.Patch, err).Error()
		return vr
	}
	sum := sha256.Sum256(patchBytes)
	vr.PatchDigest = hex.EncodeToString(sum[:])

	var basePatchPath string
	if v.BasePatch != "" {
		basePatchPath = filepath.Join(caseDir, v.BasePatch)
		basePatchBytes, berr := os.ReadFile(basePatchPath)
		if berr != nil {
			vr.Status = StatusSetupError
			vr.Error = r.setupErrf("read base_patch %q: %v", v.BasePatch, berr).Error()
			return vr
		}
		bsum := sha256.Sum256(basePatchBytes)
		vr.BasePatchDigest = hex.EncodeToString(bsum[:])
	}

	work, err := os.MkdirTemp("", "behavioral-review-*")
	if err != nil {
		vr.Status = StatusSetupError
		vr.Error = fmt.Sprintf("mkdir temp: %v", err)
		return vr
	}
	defer func() { _ = os.RemoveAll(work) }()
	repo := filepath.Join(work, "repo")
	if err := copyTree(baselineDir, repo, nil); err != nil {
		vr.Status = StatusSetupError
		vr.Error = err.Error()
		return vr
	}
	base, err := r.setupRepo(repo)
	if err != nil {
		vr.Status = StatusSetupError
		vr.Error = err.Error()
		return vr
	}
	if basePatchPath != "" {
		base, err = r.applyBaseDivergence(repo, basePatchPath, base)
		if err != nil {
			vr.Status = StatusSetupError
			vr.Error = err.Error()
			return vr
		}
	}
	if err := r.applyPatch(repo, filepath.Join(caseDir, v.Patch)); err != nil {
		vr.Status = StatusSetupError
		vr.Error = err.Error()
		return vr
	}
	for i := range v.Deterministic.Checks {
		cr := r.runCheck(m, v.Deterministic.Checks[i], repo, base, caseDir)
		vr.Checks = append(vr.Checks, cr)
		if cr.Status == StatusSetupError {
			vr.Status = StatusSetupError
			vr.Error = "check " + cr.ID + ": " + cr.Error
			return vr
		}
	}
	vr.Status = StatusPass
	for _, cr := range vr.Checks {
		if cr.Status != StatusPass {
			vr.Status = StatusFail
			vr.Error = "check " + cr.ID + " did not meet expectations"
			break
		}
	}
	if r.opts.PacketDir != "" {
		if err := r.writePacket(m, caseDir, v, vr, baselineDigest, repo, string(patchBytes)); err != nil {
			vr.Status = StatusSetupError
			vr.Error = err.Error()
		}
	}
	return vr
}

// setupRepo turns dir into a git repository with one baseline commit and
// returns the baseline SHA.
func (r *runner) setupRepo(dir string) (string, error) {
	git, err := r.tool("git")
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	env := append(os.Environ(),
		"GIT_AUTHOR_NAME=replay", "GIT_AUTHOR_EMAIL=replay@invalid",
		"GIT_COMMITTER_NAME=replay", "GIT_COMMITTER_EMAIL=replay@invalid",
		"GIT_AUTHOR_DATE=2006-01-02T15:04:05Z", "GIT_COMMITTER_DATE=2006-01-02T15:04:05Z",
	)
	steps := [][]string{
		{"init", "-q"},
		{"config", "commit.gpgsign", "false"},
		{"add", "-A"},
		{"commit", "-q", "-m", "baseline"},
	}
	for _, args := range steps {
		if _, err := runOutEnv(ctx, git, args, dir, env); err != nil {
			return "", r.setupErrf("git %s: %v", strings.Join(args, " "), err)
		}
	}
	out, err := runOutEnv(ctx, git, []string{"rev-parse", "HEAD"}, dir, env)
	if err != nil {
		return "", r.setupErrf("git rev-parse HEAD: %v", err)
	}
	return strings.TrimSpace(out), nil
}

func (r *runner) applyBaseDivergence(repo, basePatchPath, mergeBase string) (string, error) {
	if err := r.applyAndCommitPatch(repo, basePatchPath, "base_patch", "base update", "2006-01-02T15:05:05Z"); err != nil {
		return "", err
	}
	git, err := r.tool("git")
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	out, err := runOut(ctx, git, []string{"rev-parse", "HEAD"}, repo)
	if err != nil {
		return "", r.setupErrf("git rev-parse base HEAD: %v", err)
	}
	if _, err := runOut(ctx, git, []string{"checkout", "-q", "--detach", mergeBase}, repo); err != nil {
		return "", r.setupErrf("git checkout merge-base: %v", err)
	}
	return strings.TrimSpace(out), nil
}

func (r *runner) applyPatch(repo, patchPath string) error {
	return r.applyAndCommitPatch(repo, patchPath, "patch", "patch", "2006-01-02T15:04:05Z")
}

func (r *runner) applyAndCommitPatch(repo, patchPath, label, commitMsg, timestamp string) error {
	git, err := r.tool("git")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	if _, err := runOut(ctx, git, []string{"apply", "--check", patchPath}, repo); err != nil {
		return r.setupErrf("%s %s does not apply: %v", label, filepath.Base(patchPath), err)
	}
	if _, err := runOut(ctx, git, []string{"apply", patchPath}, repo); err != nil {
		return r.setupErrf("%s apply failed: %v", label, err)
	}
	env := append(os.Environ(),
		"GIT_AUTHOR_NAME=replay", "GIT_AUTHOR_EMAIL=replay@invalid",
		"GIT_COMMITTER_NAME=replay", "GIT_COMMITTER_EMAIL=replay@invalid",
		"GIT_AUTHOR_DATE="+timestamp, "GIT_COMMITTER_DATE="+timestamp,
	)
	if _, err := runOutEnv(ctx, git, []string{"add", "-A"}, repo, env); err != nil {
		return r.setupErrf("git add after %s: %v", label, err)
	}
	if _, err := runOutEnv(ctx, git, []string{"commit", "-q", "-m", commitMsg}, repo, env); err != nil {
		return r.setupErrf("git commit after %s: %v", label, err)
	}
	return nil
}

// runCheck expands placeholders, resolves the tool, runs the probe (in a
// scratch copy when overlay_files are declared) and judges the outcome.
func (r *runner) runCheck(m Manifest, spec CheckSpec, repo, base, caseDir string) CheckResult {
	cr := CheckResult{ID: spec.ID, ExitCode: -1}
	setupErr := func(err error) CheckResult {
		cr.Status = StatusSetupError
		cr.Error = err.Error()
		return cr
	}
	// Overlay scratch selection happens BEFORE placeholder expansion so
	// {repo} points at the overlaid scratch tree, not the shared repo.
	workdir := repo
	if len(spec.OverlayFiles) > 0 {
		scratch, err := r.prepareScratch(spec, caseDir, repo)
		if err != nil {
			return setupErr(err)
		}
		defer func() { _ = os.RemoveAll(scratch) }()
		workdir = scratch
	}
	expanded, err := r.expandCheckArgv(m, spec, workdir, base)
	if err != nil {
		return setupErr(err)
	}
	cr.Argv = expanded
	bin, err := r.tool(spec.Tool)
	if err != nil {
		return setupErr(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	out, err := runOut(ctx, bin, expanded, workdir)
	// Timeout/cancellation must be classified before any *exec.ExitError
	// inspection: exec.CommandContext kills the child, so Run returns an
	// ExitError with ExitCode -1 and ctx.Err() is the real cause.
	if ctxErr := ctx.Err(); ctxErr != nil {
		return setupErr(fmt.Errorf("run %s: %w", spec.Tool, ctxErr))
	}
	if err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			// Permission denied, exec format, not found: the probe never
			// produced a real exit status, so this is a setup failure,
			// never an expectation mismatch.
			return setupErr(fmt.Errorf("run %s: %w", spec.Tool, err))
		}
		cr.ExitCode = ee.ExitCode()
	} else {
		cr.ExitCode = 0
	}
	cr.Output = truncate(out)
	if !expectationsMet(spec, out, cr.ExitCode) {
		cr.Status = StatusFail
		return cr
	}
	cr.Status = StatusPass
	return cr
}

func (r *runner) expandCheckArgv(m Manifest, spec CheckSpec, workdir, base string) ([]string, error) {
	expanded := make([]string, 0, len(spec.Argv))
	for _, arg := range spec.Argv {
		val, err := r.expandCheckArg(m, arg, workdir, base)
		if err != nil {
			return nil, err
		}
		expanded = append(expanded, val)
	}
	return expanded, nil
}

func (r *runner) expandCheckArg(m Manifest, arg, workdir, base string) (string, error) {
	switch arg {
	case "{repo}":
		return workdir, nil
	case "{base}":
		if base == "" {
			return "", r.setupErrf("{base} used without a base commit")
		}
		return base, nil
	case "{lint_profile}":
		return r.lintProfilePath(m.Config.LintProfile)
	case "{archcheck_config}":
		if m.Config.ArchcheckConfig == "" {
			return "", r.setupErrf("{archcheck_config} used but config.archcheck_config is empty")
		}
		if _, err := confinedFile(workdir, m.Config.ArchcheckConfig); err != nil {
			return "", r.setupErrf("archcheck config: %v", err)
		}
		return m.Config.ArchcheckConfig, nil
	default:
		if strings.Contains(arg, "{base}") {
			if base == "" {
				return "", r.setupErrf("{base} used without a base commit")
			}
			return strings.ReplaceAll(arg, "{base}", base), nil
		}
		return arg, nil
	}
}

// prepareScratch copies the patched worktree into a fresh scratch dir and
// applies the check's overlay files there, so probe files are visible to
// exactly one check. The caller removes the returned dir.
func (r *runner) prepareScratch(spec CheckSpec, caseDir, repo string) (string, error) {
	scratch, err := os.MkdirTemp("", "behavioral-review-*")
	if err != nil {
		return "", err
	}
	cleanup := func(e error) (string, error) {
		_ = os.RemoveAll(scratch)
		return "", e
	}
	if err := copyTree(repo, scratch, nil); err != nil {
		return cleanup(err)
	}
	for _, f := range spec.OverlayFiles {
		if !pathInside(scratch, f.Dst) {
			return cleanup(r.setupErrf("overlay dst %q escapes the repo", f.Dst))
		}
		// Reject symlinked ancestors and leaves before any write.
		dst := filepath.Join(scratch, filepath.FromSlash(f.Dst))
		if err := rejectSymlinkAncestors(scratch, dst); err != nil {
			return cleanup(r.setupErrf("overlay dst: %v", err))
		}
		if fi, lerr := os.Lstat(dst); lerr == nil && fi.Mode()&fs.ModeSymlink != 0 {
			return cleanup(r.setupErrf("overlay dst %q is a symlink", f.Dst))
		}
		data, err := confinedFile(caseDir, f.Src)
		if err != nil {
			return cleanup(r.setupErrf("overlay src: %v", err))
		}
		content, err := os.ReadFile(data)
		if err != nil {
			return cleanup(err)
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return cleanup(err)
		}
		if err := os.WriteFile(dst, content, 0o644); err != nil {
			return cleanup(err)
		}
	}
	return scratch, nil
}

func truncate(s string) string {
	if len(s) > maxOutputBytes {
		return s[:maxOutputBytes]
	}
	return s
}

func expectationsMet(spec CheckSpec, output string, exitCode int) bool {
	if exitCode != spec.ExpectExit {
		return false
	}
	for _, tag := range spec.ExpectTags {
		if !tagPresent(output, tag) {
			return false
		}
	}
	for _, tag := range spec.ForbidTags {
		if tagPresent(output, tag) {
			return false
		}
	}
	for _, l := range spec.ExpectLinters {
		if !strings.Contains(output, "("+l+")") {
			return false
		}
	}
	for _, l := range spec.ForbidLinters {
		if strings.Contains(output, "("+l+")") {
			return false
		}
	}
	for _, rule := range spec.ExpectArchRules {
		if !tagPresent(output, rule) {
			return false
		}
	}
	for _, rule := range spec.ForbidArchRules {
		if tagPresent(output, rule) {
			return false
		}
	}
	for _, sub := range spec.ExpectContains {
		if !strings.Contains(output, sub) {
			return false
		}
	}
	for _, sub := range spec.ForbidContains {
		if strings.Contains(output, sub) {
			return false
		}
	}
	return true
}

// tagPresent matches [TAG] tokens (gek/golangci markers) and bare line
// prefixes (go test "FAIL", "ok", "--- FAIL:") so forbidden plain words are
// caught too.
func tagPresent(output, tag string) bool {
	if strings.Contains(output, "["+tag+"]") {
		return true
	}
	re, err := regexp.Compile(`(?m)^\s*` + regexp.QuoteMeta(tag) + `([\s:]|$)`)
	return err == nil && re.MatchString(output)
}

// writePacket assembles and writes the model-neutral semantic packet.
func (r *runner) writePacket(m Manifest, caseDir string, v VariantSpec, vr VariantResult, baselineDigest, repo, diff string) error {
	p := Packet{
		CorpusSchemaVersion:  CorpusSchemaVersion,
		CaseID:               m.CaseID,
		VariantID:            v.ID,
		SkillRevision:        r.skillRevision(),
		DeterministicVersion: v.Deterministic.Version,
		SemanticVersion:      v.Semantic.Version,
		BaselineDigest:       baselineDigest,
		PatchDigest:          vr.PatchDigest,
		Config:               m.Config,
		ToolVersions:         r.versions(),
		ContextFiles:         map[string]string{},
		DivergenceScenario:   v.Semantic.Packet.DivergenceScenario,
		DeterministicResults: vr.Checks,
		BlindSpots:           v.Deterministic.BlindSpots,
		FutureExpectations:   v.Deterministic.FutureExpectations,
		ExpectedVerdict:      v.Semantic.ExpectedVerdict,
		AllowZeroFindings:    v.Semantic.AllowZeroFindings,
		ExpectedFindings:     v.Semantic.ExpectedFindings,
		ForbiddenFindings:    v.Semantic.ForbiddenFindings,
	}
	if v.InputMode == InputModeSnapshot {
		p.InputMode = InputModeSnapshot
	} else {
		p.Diff = diff
	}
	contracts := v.Semantic.Packet.Contracts
	if contracts == "" {
		contracts = m.ContractsFile
	}
	contractsPath, err := confinedFile(caseDir, contracts)
	if err != nil {
		return r.setupErrf("packet contracts: %v", err)
	}
	data, err := os.ReadFile(contractsPath)
	if err != nil {
		return r.setupErrf("packet contracts %q: %v", contracts, err)
	}
	p.Contracts = string(data)
	for _, rel := range v.Semantic.Packet.ContextFiles {
		// Post-patch read: reject patch-created symlinks that could leak
		// host files into the packet.
		contextPath, err := confinedFile(repo, rel)
		if err != nil {
			return r.setupErrf("context file: %v", err)
		}
		data, err := os.ReadFile(contextPath)
		if err != nil {
			return r.setupErrf("context file %q: %v", rel, err)
		}
		p.ContextFiles[rel] = string(data)
	}
	if err := os.MkdirAll(r.opts.PacketDir, 0o755); err != nil {
		return r.setupErrf("packet dir: %v", err)
	}
	name := m.CaseID + "__" + v.ID + ".json"
	if !pathInside(r.opts.PacketDir, name) {
		return r.setupErrf("packet name %q escapes the packet dir", name)
	}
	out, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal packet: %w", err)
	}
	if err := os.WriteFile(filepath.Join(r.opts.PacketDir, name), out, 0o644); err != nil {
		return fmt.Errorf("write packet: %w", err)
	}
	return nil
}

// runOut runs argv with combined output capture; a non-zero exit is returned
// as *exec.ExitError so callers can inspect the exit code.
func runOut(ctx context.Context, bin string, args []string, dir string) (string, error) {
	return runOutEnv(ctx, bin, args, dir, nil)
}

func runOutEnv(ctx context.Context, bin string, args []string, dir string, env []string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	cmd.Env = env
	var buf strings.Builder
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	return buf.String(), err
}
