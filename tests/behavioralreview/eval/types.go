// Package eval scores and compares recorded offline behavioral review runs
// against blind exports and answer-bearing grader keys from behavioralreview.
// It performs no live model calls and adds no external dependencies.
package eval

// EvalSchemaVersion versions the offline evaluation input and report schemas.
const EvalSchemaVersion = "1.0.0"

// Attempt recording statuses produced by a runner or normalizer.
const (
	AttemptStatusCompleted   = "completed"
	AttemptStatusToolFailure = "tool_failure"
	AttemptStatusTimeout     = "timeout"
	AttemptStatusMalformed   = "malformed"
)

// VerdictUnknown marks a completed attempt whose verdict could not be extracted
// or is explicitly unknown.
const VerdictUnknown = "unknown"

// Scored per-attempt verdict outcomes (mutually exclusive).
const (
	OutcomeCorrectVerdict = "correct_verdict"
	OutcomeWrongVerdict   = "wrong_verdict"
	OutcomeUnknownVerdict = "unknown_verdict"
	OutcomeToolFailure    = "tool_failure"
	OutcomeModelMismatch  = "model_mismatch"
	OutcomeMalformed      = "malformed"
	OutcomeDuplicate      = "duplicate"
	OutcomeMissing        = "missing"
)

// Semantic grading constants. Ungraded dimensions always stay "unknown".
const (
	SemanticUnknown       = "unknown"
	SemanticGraded        = "graded"
	SemanticNotApplicable = "not_applicable"

	CauseCorrect = "correct"
	CausePartial = "partial"
	CauseWrong   = "wrong"

	QualityStrong   = "strong"
	QualityAdequate = "adequate"
	QualityWeak     = "weak"
)

// Scope kinds supported by offline scoring.
const (
	ScopeKindReview = "review"
)

// Comparison axes detected between two comparable runs.
const (
	AxisSkillRevision   = "skill_revision"
	AxisRepeatability   = "repeatability"
	AxisModelOrSettings = "model_or_settings"
	AxisIncomparable    = "incomparable"
)

// ModelSpec identifies a model family and exact version string.
type ModelSpec struct {
	Family  string `json:"family"`
	Version string `json:"version"`
}

// RunScope pins which evaluation slice a recorded run covers.
type RunScope struct {
	Kind          string   `json:"kind"`
	Cases         []string `json:"cases,omitempty"`
	InputModes    []string `json:"input_modes,omitempty"`
	ExpectedItems int      `json:"expected_items,omitempty"`
}

// RunMetadata is the runner-agnostic provenance manifest (run.json).
type RunMetadata struct {
	SchemaVersion       string         `json:"schema_version"`
	RunID               string         `json:"run_id"`
	Runner              string         `json:"runner,omitempty"`
	CorpusSchemaVersion string         `json:"corpus_schema_version"`
	CorpusDigest        string         `json:"corpus_digest,omitempty"`
	RubricDigest        string         `json:"rubric_digest,omitempty"`
	SkillRevision       string         `json:"skill_revision"`
	SkillDigest         string         `json:"skill_digest"`
	DeclaredModel       ModelSpec      `json:"declared_model"`
	ObservedModel       *ModelSpec     `json:"observed_model,omitempty"`
	ModelSettings       map[string]any `json:"model_settings"`
	Seed                *int64         `json:"seed"`
	ExpectedAttempts    int            `json:"expected_attempts"`
	Scope               RunScope       `json:"scope"`
	ResultsFile         string         `json:"results_file,omitempty"`
	RawDir              string         `json:"raw_dir,omitempty"`
	JudgmentsFile       string         `json:"judgments_file,omitempty"`
}

// RecordedFinding is one normalized reviewer finding from a recorded response.
type RecordedFinding struct {
	ID               string `json:"id"`
	FileSymbol       string `json:"file_symbol"`
	Trigger          string `json:"trigger"`
	BeforeAfter      string `json:"before_after"`
	ViolatedContract string `json:"violated_contract"`
	SmallestRepair   string `json:"smallest_repair"`
}

// AttemptRecord is one normalized runner outcome referencing a separate raw response file.
type AttemptRecord struct {
	ItemID             string            `json:"item_id"`
	Attempt            int               `json:"attempt"`
	InputMode          string            `json:"input_mode,omitempty"`
	TaskContractDigest string            `json:"task_contract_digest,omitempty"`
	InputDigest        string            `json:"input_digest,omitempty"`
	RawResponsePath    string            `json:"raw_response_path,omitempty"`
	RawResponseDigest  string            `json:"raw_response_digest,omitempty"`
	ObservedModel      *ModelSpec        `json:"observed_model,omitempty"`
	Status             string            `json:"status"`
	FailureReason      string            `json:"failure_reason,omitempty"`
	Verdict            string            `json:"verdict,omitempty"`
	Findings           []RecordedFinding `json:"findings,omitempty"`
	Notes              string            `json:"notes,omitempty"`
}

// ResultsFile holds normalized attempt records separately from raw transcripts.
type ResultsFile struct {
	SchemaVersion string          `json:"schema_version"`
	RunID         string          `json:"run_id"`
	Results       []AttemptRecord `json:"results"`
}

// RubricJudgmentFile holds recorded rubric judgments separately from runner outputs.
type RubricJudgmentFile struct {
	SchemaVersion string                `json:"schema_version"`
	RubricDigest  string                `json:"rubric_digest"`
	GraderVersion string                `json:"grader_version,omitempty"`
	Reviewer      string                `json:"reviewer,omitempty"`
	Judgments     []RubricJudgmentEntry `json:"judgments"`
}

// RubricJudgmentEntry records human/rubric semantic grades for one item attempt.
type RubricJudgmentEntry struct {
	ItemID             string `json:"item_id,omitempty"`
	CaseID             string `json:"case_id,omitempty"`
	VariantID          string `json:"variant_id,omitempty"`
	Attempt            int    `json:"attempt"`
	TaskContractDigest string `json:"task_contract_digest,omitempty"`
	PatchDigest        string `json:"patch_digest,omitempty"`
	RawResponseDigest  string `json:"raw_response_digest,omitempty"`
	Cause              string `json:"cause,omitempty"`
	UnsupportedClaims  *int   `json:"unsupported_claims,omitempty"`
	FabricatedEvidence *int   `json:"fabricated_evidence,omitempty"`
	DesignQuality      string `json:"design_quality,omitempty"`
	Notes              string `json:"notes,omitempty"`
}

// SemanticCount distinguishes an explicitly graded count (including 0) from "unknown".
type SemanticCount struct {
	Status string `json:"status"`
	Count  *int   `json:"count,omitempty"`
}

// SemanticSummaryCount aggregates graded counts while keeping ungraded totals "unknown".
type SemanticSummaryCount struct {
	Status          string `json:"status"`
	GradedAttempts  int    `json:"graded_attempts"`
	UnknownAttempts int    `json:"unknown_attempts"`
	Total           *int   `json:"total,omitempty"`
}

// AttemptSemantic captures recorded rubric judgments for a single attempt.
// Every ungraded dimension stays "unknown"; a verdict match alone earns no credit.
type AttemptSemantic struct {
	Graded             bool          `json:"graded"`
	Cause              string        `json:"cause"`
	UnsupportedClaims  SemanticCount `json:"unsupported_claims"`
	FabricatedEvidence SemanticCount `json:"fabricated_evidence"`
	DesignQuality      string        `json:"design_quality"`
	Notes              string        `json:"notes,omitempty"`
}

// AttemptScore is the offline evaluation of one item attempt.
type AttemptScore struct {
	Attempt                int             `json:"attempt"`
	Status                 string          `json:"status"`
	Outcome                string          `json:"outcome"`
	Verdict                string          `json:"verdict,omitempty"`
	FindingsCount          int             `json:"findings_count"`
	RawResponsePath        string          `json:"raw_response_path,omitempty"`
	RawResponseDigest      string          `json:"raw_response_digest,omitempty"`
	InputDigest            string          `json:"input_digest,omitempty"`
	ObservedModel          *ModelSpec      `json:"observed_model,omitempty"`
	ModelMismatch          bool            `json:"model_mismatch,omitempty"`
	Duplicate              bool            `json:"duplicate,omitempty"`
	FailureReason          string          `json:"failure_reason,omitempty"`
	MissedRegression       bool            `json:"missed_regression,omitempty"`
	FalseBlockOnControl    bool            `json:"false_block_on_control,omitempty"`
	ControlFlaggedFindings bool            `json:"control_flagged_findings,omitempty"`
	MissingFindingsOnBlock bool            `json:"missing_findings_on_block,omitempty"`
	Issues                 []string        `json:"issues,omitempty"`
	Semantic               AttemptSemantic `json:"semantic"`
}

// VerdictMetrics tracks verdict-side outcomes and explicit denominators separately
// from semantic rubric metrics.
type VerdictMetrics struct {
	ExpectedAttempts               int `json:"expected_attempts"`
	RecordedAttempts               int `json:"recorded_attempts"`
	ScoredAttempts                 int `json:"scored_attempts"`
	CorrectVerdicts                int `json:"correct_verdicts"`
	WrongVerdicts                  int `json:"wrong_verdicts"`
	UnknownVerdicts                int `json:"unknown_verdicts"`
	ToolFailures                   int `json:"tool_failures"`
	ModelMismatches                int `json:"model_mismatches"`
	MalformedAttempts              int `json:"malformed_attempts"`
	DuplicateSlots                 int `json:"duplicate_slots"`
	DuplicateRecords               int `json:"duplicate_records"`
	MissingAttempts                int `json:"missing_attempts"`
	UnexpectedAttempts             int `json:"unexpected_attempts"`
	RegressionExpectedAttempts     int `json:"regression_expected_attempts"`
	MissedRegressions              int `json:"missed_regressions"`
	ControlExpectedAttempts        int `json:"control_expected_attempts"`
	FalseBlocksOnControls          int `json:"false_blocks_on_controls"`
	ControlFlaggedWithFindings     int `json:"control_flagged_with_findings"`
	InsufficientEvidenceTotal      int `json:"insufficient_evidence_total"`
	InsufficientEvidenceExpected   int `json:"insufficient_evidence_expected"`
	InsufficientEvidenceUnexpected int `json:"insufficient_evidence_unexpected"`
	MultiAttemptItems              int `json:"multi_attempt_items"`
	VerdictDisagreementItems       int `json:"verdict_disagreement_items"`
	OutcomeDisagreementItems       int `json:"outcome_disagreement_items"`
}

// DesignQualityCounts tracks design quality grades separately from verdict totals.
type DesignQualityCounts struct {
	Strong        int `json:"strong"`
	Adequate      int `json:"adequate"`
	Weak          int `json:"weak"`
	NotApplicable int `json:"not_applicable"`
	Unknown       int `json:"unknown"`
}

// SemanticMetrics tracks semantic rubric outcomes with explicit graded/ungraded denominators.
type SemanticMetrics struct {
	TotalAttempts            int                  `json:"total_attempts"`
	GradedAttempts           int                  `json:"graded_attempts"`
	UngradedAttempts         int                  `json:"ungraded_attempts"`
	CauseGradedAttempts      int                  `json:"cause_graded_attempts"`
	CauseUnknownAttempts     int                  `json:"cause_unknown_attempts"`
	CorrectCauses            int                  `json:"correct_causes"`
	PartialCauses            int                  `json:"partial_causes"`
	WrongCauses              int                  `json:"wrong_causes"`
	NotApplicableCauses      int                  `json:"not_applicable_causes"`
	CorrectVerdictWrongCause int                  `json:"correct_verdict_wrong_cause"`
	UnsupportedClaims        SemanticSummaryCount `json:"unsupported_claims"`
	FabricatedEvidence       SemanticSummaryCount `json:"fabricated_evidence"`
	DesignQualityGraded      int                  `json:"design_quality_graded_attempts"`
	DesignQualityUnknown     int                  `json:"design_quality_unknown_attempts"`
	DesignQuality            DesignQualityCounts  `json:"design_quality"`
}

// GroupSummary holds separate verdict and semantic metrics for one slice key.
type GroupSummary struct {
	Key       string          `json:"key"`
	ItemCount int             `json:"item_count"`
	Verdicts  VerdictMetrics  `json:"verdicts"`
	Semantics SemanticMetrics `json:"semantics"`
}

// ItemScore holds canonical identity, opaque ID, and all attempt evaluations for one item.
type ItemScore struct {
	CanonicalKey              string          `json:"canonical_key"`
	CaseID                    string          `json:"case_id"`
	VariantID                 string          `json:"variant_id"`
	ItemID                    string          `json:"item_id"`
	InputMode                 string          `json:"input_mode"`
	ExpectedVerdict           string          `json:"expected_verdict"`
	AllowZeroFindings         bool            `json:"allow_zero_findings"`
	VariantContractDigest     string          `json:"variant_contract_digest"`
	CaseDigest                string          `json:"case_digest"`
	BaselineDigest            string          `json:"baseline_digest"`
	TaskContractDigest        string          `json:"task_contract_digest"`
	PatchDigest               string          `json:"patch_digest"`
	BasePatchDigest           string          `json:"base_patch_digest,omitempty"`
	DeterministicVersion      string          `json:"deterministic_version"`
	SemanticVersion           string          `json:"semantic_version"`
	BlindInputVerified        bool            `json:"blind_input_verified"`
	BlindSourceFilesDigest    string          `json:"blind_source_files_digest,omitempty"`
	BlindCommandsDigest       string          `json:"blind_commands_digest,omitempty"`
	CanonicalBlindInputDigest string          `json:"canonical_blind_input_digest,omitempty"`
	VerdictDisagreement       bool            `json:"verdict_disagreement"`
	OutcomeDisagreement       bool            `json:"outcome_disagreement"`
	Verdicts                  VerdictMetrics  `json:"verdicts"`
	Semantics                 SemanticMetrics `json:"semantics"`
	Attempts                  []AttemptScore  `json:"attempts"`
	Issues                    []string        `json:"issues,omitempty"`
}

// ProvenanceSummary captures all verified digests and run parameters.
type ProvenanceSummary struct {
	RunID                 string         `json:"run_id"`
	Runner                string         `json:"runner,omitempty"`
	CorpusSchemaVersion   string         `json:"corpus_schema_version"`
	CorpusDigest          string         `json:"corpus_digest"`
	RubricDigest          string         `json:"rubric_digest"`
	SkillRevision         string         `json:"skill_revision"`
	SkillDigest           string         `json:"skill_digest"`
	DeclaredModel         ModelSpec      `json:"declared_model"`
	ObservedModel         *ModelSpec     `json:"observed_model,omitempty"`
	ModelSettings         map[string]any `json:"model_settings"`
	ModelSettingsDigest   string         `json:"model_settings_digest"`
	Seed                  *int64         `json:"seed"`
	ExpectedAttempts      int            `json:"expected_attempts"`
	Scope                 RunScope       `json:"scope"`
	BlindVerified         bool           `json:"blind_verified"`
	JudgmentsLoaded       bool           `json:"judgments_loaded"`
	JudgmentsRubricDigest string         `json:"judgments_rubric_digest,omitempty"`
}

// ScoreReport is the complete offline score for one recorded run.
type ScoreReport struct {
	SchemaVersion      string            `json:"schema_version"`
	Provenance         ProvenanceSummary `json:"provenance"`
	ProvenanceValid    bool              `json:"provenance_valid"`
	ProvenanceIssues   []string          `json:"provenance_issues,omitempty"`
	ContractValid      bool              `json:"contract_valid"`
	ContractIssues     []string          `json:"contract_issues,omitempty"`
	IntegrityIssues    []string          `json:"integrity_issues,omitempty"`
	VerificationLimits []string          `json:"verification_limits,omitempty"`
	OverallVerdicts    VerdictMetrics    `json:"overall_verdicts"`
	OverallSemantics   SemanticMetrics   `json:"overall_semantics"`
	ByModel            []GroupSummary    `json:"by_model"`
	BySkill            []GroupSummary    `json:"by_skill"`
	ByAttempt          []GroupSummary    `json:"by_attempt"`
	ByInputMode        []GroupSummary    `json:"by_input_mode"`
	Items              []ItemScore       `json:"items"`
	UnexpectedItems    []AttemptScore    `json:"unexpected_items,omitempty"`
}

// VerdictDelta summarizes verdict metric changes between two comparable runs.
type VerdictDelta struct {
	CorrectVerdictsDelta          int `json:"correct_verdicts_delta"`
	WrongVerdictsDelta            int `json:"wrong_verdicts_delta"`
	MissedRegressionsDelta        int `json:"missed_regressions_delta"`
	FalseBlocksOnControlsDelta    int `json:"false_blocks_on_controls_delta"`
	ToolFailuresDelta             int `json:"tool_failures_delta"`
	MissingAttemptsDelta          int `json:"missing_attempts_delta"`
	VerdictDisagreementItemsDelta int `json:"verdict_disagreement_items_delta"`
}

// SemanticDelta summarizes graded semantic changes between two comparable runs.
// Count deltas are emitted only when both runs graded the exact same set of
// canonical (case_id, variant_id, attempt) slots for that dimension; otherwise
// they remain nil ("unknown").
type SemanticDelta struct {
	GradedAttemptsDelta           int  `json:"graded_attempts_delta"`
	UngradedAttemptsDelta         int  `json:"ungraded_attempts_delta"`
	CauseCoverageMatched          bool `json:"cause_coverage_matched"`
	UnsupportedCoverageMatched    bool `json:"unsupported_coverage_matched"`
	FabricatedCoverageMatched     bool `json:"fabricated_coverage_matched"`
	CorrectCausesDelta            *int `json:"correct_causes_delta,omitempty"`
	WrongCausesDelta              *int `json:"wrong_causes_delta,omitempty"`
	CorrectVerdictWrongCauseDelta *int `json:"correct_verdict_wrong_cause_delta,omitempty"`
	UnsupportedClaimsDelta        *int `json:"unsupported_claims_delta,omitempty"`
	FabricatedEvidenceDelta       *int `json:"fabricated_evidence_delta,omitempty"`
}

// ItemSideSnapshot summarizes one side (before or after) of a paired item.
type ItemSideSnapshot struct {
	ItemID              string          `json:"item_id"`
	InputMode           string          `json:"input_mode"`
	VerdictDisagreement bool            `json:"verdict_disagreement"`
	OutcomeDisagreement bool            `json:"outcome_disagreement"`
	Verdicts            VerdictMetrics  `json:"verdicts"`
	Semantics           SemanticMetrics `json:"semantics"`
}

// ItemComparison pairs one canonical task across two runs regardless of opaque IDs.
type ItemComparison struct {
	CanonicalKey    string            `json:"canonical_key"`
	CaseID          string            `json:"case_id"`
	VariantID       string            `json:"variant_id"`
	InputMode       string            `json:"input_mode"`
	ExpectedVerdict string            `json:"expected_verdict"`
	ContractMatched bool              `json:"contract_matched"`
	ContractIssues  []string          `json:"contract_issues,omitempty"`
	OpaqueIDChanged bool              `json:"opaque_id_changed"`
	Before          *ItemSideSnapshot `json:"before,omitempty"`
	After           *ItemSideSnapshot `json:"after,omitempty"`
	VerdictChange   string            `json:"verdict_change"`
	SemanticChange  string            `json:"semantic_change"`
}

// CompareReport pairs two recorded runs offline and refuses fabricated deltas
// when contracts or provenance are not comparable.
type CompareReport struct {
	SchemaVersion        string            `json:"schema_version"`
	Comparable           bool              `json:"comparable"`
	ComparisonAxis       string            `json:"comparison_axis"`
	BlindInputsVerified  bool              `json:"blind_inputs_verified"`
	VerificationLimits   []string          `json:"verification_limits,omitempty"`
	IncomparabilityNotes []string          `json:"incomparability_reasons,omitempty"`
	Before               ProvenanceSummary `json:"before"`
	After                ProvenanceSummary `json:"after"`
	BeforeVerdicts       VerdictMetrics    `json:"before_verdicts"`
	AfterVerdicts        VerdictMetrics    `json:"after_verdicts"`
	BeforeSemantics      SemanticMetrics   `json:"before_semantics"`
	AfterSemantics       SemanticMetrics   `json:"after_semantics"`
	VerdictDelta         *VerdictDelta     `json:"verdict_delta,omitempty"`
	SemanticDelta        *SemanticDelta    `json:"semantic_delta,omitempty"`
	ByModel              []GroupSummary    `json:"by_model"`
	BySkill              []GroupSummary    `json:"by_skill"`
	ByAttempt            []GroupSummary    `json:"by_attempt"`
	ByInputMode          []GroupSummary    `json:"by_input_mode"`
	Items                []ItemComparison  `json:"items"`
}

// ScoreOptions configures offline scoring of one recorded run.
type ScoreOptions struct {
	RunDir        string
	GraderPath    string
	BlindDir      string
	JudgmentsPath string
}

// CompareOptions configures offline comparison of two recorded runs.
type CompareOptions struct {
	Before ScoreOptions
	After  ScoreOptions
}
