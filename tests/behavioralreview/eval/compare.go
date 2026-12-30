package eval

import (
	"fmt"
	"slices"
	"strings"
)

// Compare scores both runs offline and compares them on canonical task identity
// and variant contract digests even when opaque IDs were shuffled by different seeds.
func Compare(opts CompareOptions) (CompareReport, error) {
	before, err := ScoreRun(opts.Before)
	if err != nil {
		return CompareReport{}, fmt.Errorf("score before run: %w", err)
	}
	after, err := ScoreRun(opts.After)
	if err != nil {
		return CompareReport{}, fmt.Errorf("score after run: %w", err)
	}
	return CompareRuns(before, after), nil
}

// CompareRuns compares two already-scored runs and refuses to emit fabricated
// deltas or misleading per-item change labels when contracts or provenance are
// not comparable.
func CompareRuns(before, after ScoreReport) CompareReport {
	reasons := collectIncomparabilityReasons(before, after)
	axis := detectComparisonAxis(before.Provenance, after.Provenance, &reasons)
	rubricChanged := !strings.EqualFold(before.Provenance.RubricDigest, after.Provenance.RubricDigest)
	items, itemContractMismatch := pairItems(before.Items, after.Items, rubricChanged)
	if itemContractMismatch {
		reasons = append(reasons, "one or more canonical items have mismatched contracts, model-visible blind inputs, or membership between before and after")
	}

	isComparable := len(reasons) == 0
	if !isComparable {
		axis = AxisIncomparable
		for i := range items {
			items[i].VerdictChange = "incomparable"
			items[i].SemanticChange = "incomparable"
		}
	}

	blindInputsVerified := before.Provenance.BlindVerified && after.Provenance.BlindVerified && !itemContractMismatch
	var limits []string
	if !before.Provenance.BlindVerified && !after.Provenance.BlindVerified {
		limits = append(limits, "blind directories not provided: comparison verified grader contract digests only, not actual model-visible blind inputs (diff, source_files, command_results, input_digest)")
	}

	rep := CompareReport{
		SchemaVersion:        EvalSchemaVersion,
		Comparable:           isComparable,
		ComparisonAxis:       axis,
		BlindInputsVerified:  blindInputsVerified,
		VerificationLimits:   limits,
		IncomparabilityNotes: reasons,
		Before:               before.Provenance,
		After:                after.Provenance,
		BeforeVerdicts:       before.OverallVerdicts,
		AfterVerdicts:        after.OverallVerdicts,
		BeforeSemantics:      before.OverallSemantics,
		AfterSemantics:       after.OverallSemantics,
		ByModel:              mergeSideGroups(before.ByModel, after.ByModel),
		BySkill:              mergeSideGroups(before.BySkill, after.BySkill),
		ByAttempt:            mergeSideGroups(before.ByAttempt, after.ByAttempt),
		ByInputMode:          mergeSideGroups(before.ByInputMode, after.ByInputMode),
		Items:                items,
	}

	if isComparable {
		vd := computeVerdictDelta(before.OverallVerdicts, after.OverallVerdicts)
		rep.VerdictDelta = &vd
		if before.OverallSemantics.GradedAttempts > 0 || after.OverallSemantics.GradedAttempts > 0 {
			sd := computeSemanticDelta(before.Items, after.Items, before.OverallSemantics, after.OverallSemantics)
			rep.SemanticDelta = &sd
		}
	}
	return rep
}

func collectIncomparabilityReasons(before, after ScoreReport) []string {
	var reasons []string
	if !before.ProvenanceValid {
		reasons = append(reasons, fmt.Sprintf("before run has invalid or missing provenance: %s", strings.Join(before.ProvenanceIssues, "; ")))
	}
	if !after.ProvenanceValid {
		reasons = append(reasons, fmt.Sprintf("after run has invalid or missing provenance: %s", strings.Join(after.ProvenanceIssues, "; ")))
	}
	if !before.ContractValid {
		reasons = append(reasons, fmt.Sprintf("before run has contract mismatches: %s", strings.Join(before.ContractIssues, "; ")))
	}
	if !after.ContractValid {
		reasons = append(reasons, fmt.Sprintf("after run has contract mismatches: %s", strings.Join(after.ContractIssues, "; ")))
	}
	if before.Provenance.CorpusSchemaVersion != after.Provenance.CorpusSchemaVersion {
		reasons = append(reasons, fmt.Sprintf("corpus_schema_version changed: %q -> %q",
			before.Provenance.CorpusSchemaVersion, after.Provenance.CorpusSchemaVersion))
	}
	if !strings.EqualFold(before.Provenance.CorpusDigest, after.Provenance.CorpusDigest) {
		reasons = append(reasons, fmt.Sprintf("corpus_digest changed: %s -> %s",
			before.Provenance.CorpusDigest, after.Provenance.CorpusDigest))
	}
	if !strings.EqualFold(before.Provenance.RubricDigest, after.Provenance.RubricDigest) {
		reasons = append(reasons, fmt.Sprintf("rubric_digest changed: %s -> %s",
			before.Provenance.RubricDigest, after.Provenance.RubricDigest))
	}
	if !scopesEqual(before.Provenance.Scope, after.Provenance.Scope) {
		reasons = append(reasons, "run scope differs between before and after")
	}
	if before.Provenance.ExpectedAttempts != after.Provenance.ExpectedAttempts {
		reasons = append(reasons, fmt.Sprintf("expected_attempts changed: %d -> %d",
			before.Provenance.ExpectedAttempts, after.Provenance.ExpectedAttempts))
	}
	if before.Provenance.BlindVerified != after.Provenance.BlindVerified {
		reasons = append(reasons, fmt.Sprintf("asymmetric blind verification: before blind_verified=%t vs after blind_verified=%t",
			before.Provenance.BlindVerified, after.Provenance.BlindVerified))
	}
	return reasons
}

func detectComparisonAxis(before, after ProvenanceSummary, reasons *[]string) string {
	skillChanged := !strings.EqualFold(before.SkillDigest, after.SkillDigest)
	modelChanged := !modelsEqual(before.DeclaredModel, after.DeclaredModel)
	settingsChanged := before.ModelSettingsDigest != after.ModelSettingsDigest

	switch {
	case skillChanged && (modelChanged || settingsChanged):
		*reasons = append(*reasons, fmt.Sprintf(
			"confounded comparison: skill_digest changed (%s -> %s) alongside model/settings (%s -> %s)",
			shortDigest(before.SkillDigest), shortDigest(after.SkillDigest),
			modelLabel(before.DeclaredModel), modelLabel(after.DeclaredModel),
		))
		return AxisIncomparable
	case skillChanged:
		return AxisSkillRevision
	case modelChanged || settingsChanged:
		return AxisModelOrSettings
	default:
		return AxisRepeatability
	}
}

func scopesEqual(a, b RunScope) bool {
	if a.Kind != b.Kind || a.ExpectedItems != b.ExpectedItems {
		return false
	}
	return slices.Equal(a.Cases, b.Cases) && slices.Equal(a.InputModes, b.InputModes)
}

func pairItems(beforeItems, afterItems []ItemScore, rubricChanged bool) ([]ItemComparison, bool) {
	beforeMap := make(map[string]ItemScore, len(beforeItems))
	afterMap := make(map[string]ItemScore, len(afterItems))
	keySet := make(map[string]bool, len(beforeItems)+len(afterItems))

	for _, item := range beforeItems {
		beforeMap[item.CanonicalKey] = item
		keySet[item.CanonicalKey] = true
	}
	for _, item := range afterItems {
		afterMap[item.CanonicalKey] = item
		keySet[item.CanonicalKey] = true
	}

	keys := make([]string, 0, len(keySet))
	for k := range keySet {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	out := make([]ItemComparison, 0, len(keys))
	anyMismatch := false
	for _, key := range keys {
		b, hasB := beforeMap[key]
		a, hasA := afterMap[key]
		comp := buildItemComparison(key, b, hasB, a, hasA, rubricChanged)
		if !comp.ContractMatched {
			anyMismatch = true
		}
		out = append(out, comp)
	}
	return out, anyMismatch
}

func buildItemComparison(key string, b ItemScore, hasB bool, a ItemScore, hasA bool, rubricChanged bool) ItemComparison {
	comp := ItemComparison{
		CanonicalKey: key,
	}
	switch {
	case hasB && !hasA:
		comp.CaseID = b.CaseID
		comp.VariantID = b.VariantID
		comp.InputMode = b.InputMode
		comp.ExpectedVerdict = b.ExpectedVerdict
		comp.Before = toSideSnapshot(b)
		comp.ContractMatched = false
		comp.ContractIssues = []string{"item present in before run but missing from after run"}
		comp.VerdictChange = "incomparable"
		comp.SemanticChange = "incomparable"
		return comp
	case !hasB && hasA:
		comp.CaseID = a.CaseID
		comp.VariantID = a.VariantID
		comp.InputMode = a.InputMode
		comp.ExpectedVerdict = a.ExpectedVerdict
		comp.After = toSideSnapshot(a)
		comp.ContractMatched = false
		comp.ContractIssues = []string{"item present in after run but missing from before run"}
		comp.VerdictChange = "incomparable"
		comp.SemanticChange = "incomparable"
		return comp
	}

	comp.CaseID = b.CaseID
	comp.VariantID = b.VariantID
	comp.InputMode = b.InputMode
	comp.ExpectedVerdict = b.ExpectedVerdict
	comp.Before = toSideSnapshot(b)
	comp.After = toSideSnapshot(a)
	comp.OpaqueIDChanged = b.ItemID != a.ItemID

	issues := diffItemContracts(b, a)
	if len(issues) > 0 {
		comp.ContractMatched = false
		comp.ContractIssues = issues
		comp.VerdictChange = "incomparable"
		comp.SemanticChange = "incomparable"
		return comp
	}

	comp.ContractMatched = true
	comp.VerdictChange = classifyItemVerdictChange(b, a)
	if rubricChanged {
		comp.SemanticChange = "incomparable"
	} else {
		comp.SemanticChange = classifyItemSemanticChange(b, a)
	}
	return comp
}

func diffItemContracts(b, a ItemScore) []string {
	var issues []string
	if b.InputMode != a.InputMode {
		issues = append(issues, fmt.Sprintf("input_mode changed: %q -> %q", b.InputMode, a.InputMode))
	}
	if b.TaskContractDigest != a.TaskContractDigest {
		issues = append(issues, "task_contract_digest changed")
	}
	if b.BaselineDigest != a.BaselineDigest {
		issues = append(issues, "baseline_digest changed")
	}
	if b.PatchDigest != a.PatchDigest {
		issues = append(issues, "patch_digest changed")
	}
	if b.BasePatchDigest != a.BasePatchDigest {
		issues = append(issues, "base_patch_digest changed")
	}
	if b.DeterministicVersion != a.DeterministicVersion {
		issues = append(issues, fmt.Sprintf("deterministic_version changed: %q -> %q", b.DeterministicVersion, a.DeterministicVersion))
	}
	if b.SemanticVersion != a.SemanticVersion {
		issues = append(issues, fmt.Sprintf("semantic_version changed: %q -> %q", b.SemanticVersion, a.SemanticVersion))
	}
	if b.ExpectedVerdict != a.ExpectedVerdict {
		issues = append(issues, fmt.Sprintf("expected_verdict changed: %q -> %q", b.ExpectedVerdict, a.ExpectedVerdict))
	}
	if b.AllowZeroFindings != a.AllowZeroFindings {
		issues = append(issues, fmt.Sprintf("allow_zero_findings changed: %t -> %t", b.AllowZeroFindings, a.AllowZeroFindings))
	}
	if len(issues) == 0 && b.VariantContractDigest != a.VariantContractDigest {
		issues = append(issues, "variant contract digest changed (expected/forbidden findings or metadata)")
	}
	if b.BlindInputVerified && a.BlindInputVerified {
		if b.BlindSourceFilesDigest != a.BlindSourceFilesDigest {
			issues = append(issues, "blind model-visible source_files changed")
		}
		if b.BlindCommandsDigest != a.BlindCommandsDigest {
			issues = append(issues, "blind model-visible command_results changed")
		}
		if len(issues) == 0 && b.CanonicalBlindInputDigest != a.CanonicalBlindInputDigest {
			issues = append(issues, "blind model-visible canonical input changed")
		}
	}
	return issues
}

func toSideSnapshot(item ItemScore) *ItemSideSnapshot {
	return &ItemSideSnapshot{
		ItemID:              item.ItemID,
		InputMode:           item.InputMode,
		VerdictDisagreement: item.VerdictDisagreement,
		OutcomeDisagreement: item.OutcomeDisagreement,
		Verdicts:            item.Verdicts,
		Semantics:           item.Semantics,
	}
}

func classifyItemVerdictChange(b, a ItemScore) string {
	bHasFailure := itemHasVerdictFailure(b.Verdicts)
	aHasFailure := itemHasVerdictFailure(a.Verdicts)

	if a.Verdicts.CorrectVerdicts > b.Verdicts.CorrectVerdicts {
		if aHasFailure {
			return "improved_with_failures"
		}
		return "improved"
	}
	if a.Verdicts.CorrectVerdicts < b.Verdicts.CorrectVerdicts {
		if aHasFailure {
			return "regressed_with_failures"
		}
		return "regressed"
	}
	if aHasFailure && !bHasFailure {
		return "degraded_reliability"
	}
	if bHasFailure && !aHasFailure {
		return "recovered_reliability"
	}
	if a.VerdictDisagreement && !b.VerdictDisagreement {
		return "more_disagreement"
	}
	if b.VerdictDisagreement && !a.VerdictDisagreement {
		return "less_disagreement"
	}
	return "unchanged"
}

func itemHasVerdictFailure(v VerdictMetrics) bool {
	return v.ToolFailures > 0 || v.MissingAttempts > 0 || v.MalformedAttempts > 0 ||
		v.DuplicateSlots > 0 || v.ModelMismatches > 0 || v.UnknownVerdicts > 0 ||
		v.UnexpectedAttempts > 0
}

func classifyItemSemanticChange(b, a ItemScore) string {
	if b.Semantics.GradedAttempts == 0 && a.Semantics.GradedAttempts == 0 {
		return SemanticUnknown
	}
	if b.Semantics.GradedAttempts == 0 || a.Semantics.GradedAttempts == 0 {
		return "partially_graded"
	}
	if !sameItemSemanticSlots(b, a) {
		return "partially_graded"
	}
	// Do not use CorrectVerdictWrongCause as a semantic direction: it mixes
	// verdict and semantic axes (a verdict regression with unchanged wrong cause
	// reduces it without any semantic improvement).
	improved := a.Semantics.CorrectCauses > b.Semantics.CorrectCauses ||
		a.Semantics.WrongCauses < b.Semantics.WrongCauses ||
		summaryCountImproved(b.Semantics.UnsupportedClaims, a.Semantics.UnsupportedClaims) ||
		summaryCountImproved(b.Semantics.FabricatedEvidence, a.Semantics.FabricatedEvidence)
	regressed := a.Semantics.CorrectCauses < b.Semantics.CorrectCauses ||
		a.Semantics.WrongCauses > b.Semantics.WrongCauses ||
		summaryCountRegressed(b.Semantics.UnsupportedClaims, a.Semantics.UnsupportedClaims) ||
		summaryCountRegressed(b.Semantics.FabricatedEvidence, a.Semantics.FabricatedEvidence)
	switch {
	case improved && regressed:
		return "mixed"
	case improved:
		return "improved"
	case regressed:
		return "regressed"
	default:
		return "unchanged"
	}
}

func summaryCountImproved(b, a SemanticSummaryCount) bool {
	return b.Status == SemanticGraded && a.Status == SemanticGraded &&
		b.Total != nil && a.Total != nil && *a.Total < *b.Total
}

func summaryCountRegressed(b, a SemanticSummaryCount) bool {
	return b.Status == SemanticGraded && a.Status == SemanticGraded &&
		b.Total != nil && a.Total != nil && *a.Total > *b.Total
}

func sameItemSemanticSlots(b, a ItemScore) bool {
	if b.Semantics.GradedAttempts != a.Semantics.GradedAttempts {
		return false
	}
	return slices.Equal(itemGradedAttempts(b.Attempts, isCauseGraded), itemGradedAttempts(a.Attempts, isCauseGraded)) &&
		slices.Equal(itemGradedAttempts(b.Attempts, isUnsupportedGraded), itemGradedAttempts(a.Attempts, isUnsupportedGraded)) &&
		slices.Equal(itemGradedAttempts(b.Attempts, isFabricatedGraded), itemGradedAttempts(a.Attempts, isFabricatedGraded))
}

func isCauseGraded(a AttemptScore) bool {
	return a.Semantic.Cause != SemanticUnknown
}

func isUnsupportedGraded(a AttemptScore) bool {
	return a.Semantic.UnsupportedClaims.Status == SemanticGraded
}

func isFabricatedGraded(a AttemptScore) bool {
	return a.Semantic.FabricatedEvidence.Status == SemanticGraded
}

func itemGradedAttempts(attempts []AttemptScore, pred func(AttemptScore) bool) []int {
	var out []int
	for _, a := range attempts {
		if pred(a) {
			out = append(out, a.Attempt)
		}
	}
	slices.Sort(out)
	return out
}

func canonicalGradedSlots(items []ItemScore, pred func(AttemptScore) bool) []string {
	var out []string
	for _, it := range items {
		for _, a := range it.Attempts {
			if pred(a) {
				out = append(out, fmt.Sprintf("%s#%d", it.CanonicalKey, a.Attempt))
			}
		}
	}
	slices.Sort(out)
	return out
}

func computeVerdictDelta(before, after VerdictMetrics) VerdictDelta {
	return VerdictDelta{
		CorrectVerdictsDelta:          after.CorrectVerdicts - before.CorrectVerdicts,
		WrongVerdictsDelta:            after.WrongVerdicts - before.WrongVerdicts,
		MissedRegressionsDelta:        after.MissedRegressions - before.MissedRegressions,
		FalseBlocksOnControlsDelta:    after.FalseBlocksOnControls - before.FalseBlocksOnControls,
		ToolFailuresDelta:             after.ToolFailures - before.ToolFailures,
		MissingAttemptsDelta:          after.MissingAttempts - before.MissingAttempts,
		VerdictDisagreementItemsDelta: after.VerdictDisagreementItems - before.VerdictDisagreementItems,
	}
}

func computeSemanticDelta(beforeItems, afterItems []ItemScore, before, after SemanticMetrics) SemanticDelta {
	bCause := canonicalGradedSlots(beforeItems, isCauseGraded)
	aCause := canonicalGradedSlots(afterItems, isCauseGraded)
	causeMatched := len(bCause) > 0 && slices.Equal(bCause, aCause)

	bUnsup := canonicalGradedSlots(beforeItems, isUnsupportedGraded)
	aUnsup := canonicalGradedSlots(afterItems, isUnsupportedGraded)
	unsupMatched := len(bUnsup) > 0 && slices.Equal(bUnsup, aUnsup)

	bFab := canonicalGradedSlots(beforeItems, isFabricatedGraded)
	aFab := canonicalGradedSlots(afterItems, isFabricatedGraded)
	fabMatched := len(bFab) > 0 && slices.Equal(bFab, aFab)

	sd := SemanticDelta{
		GradedAttemptsDelta:        after.GradedAttempts - before.GradedAttempts,
		UngradedAttemptsDelta:      after.UngradedAttempts - before.UngradedAttempts,
		CauseCoverageMatched:       causeMatched,
		UnsupportedCoverageMatched: unsupMatched,
		FabricatedCoverageMatched:  fabMatched,
	}
	if causeMatched {
		cc := after.CorrectCauses - before.CorrectCauses
		wc := after.WrongCauses - before.WrongCauses
		cvwc := after.CorrectVerdictWrongCause - before.CorrectVerdictWrongCause
		sd.CorrectCausesDelta = &cc
		sd.WrongCausesDelta = &wc
		sd.CorrectVerdictWrongCauseDelta = &cvwc
	}
	if unsupMatched && before.UnsupportedClaims.Total != nil && after.UnsupportedClaims.Total != nil {
		d := *after.UnsupportedClaims.Total - *before.UnsupportedClaims.Total
		sd.UnsupportedClaimsDelta = &d
	}
	if fabMatched && before.FabricatedEvidence.Total != nil && after.FabricatedEvidence.Total != nil {
		d := *after.FabricatedEvidence.Total - *before.FabricatedEvidence.Total
		sd.FabricatedEvidenceDelta = &d
	}
	return sd
}

func mergeSideGroups(before, after []GroupSummary) []GroupSummary {
	out := make([]GroupSummary, 0, len(before)+len(after))
	for _, g := range before {
		g.Key = "before:" + g.Key
		out = append(out, g)
	}
	for _, g := range after {
		g.Key = "after:" + g.Key
		out = append(out, g)
	}
	return out
}

func shortDigest(d string) string {
	if len(d) > 12 {
		return d[:12]
	}
	if d == "" {
		return "missing"
	}
	return d
}
