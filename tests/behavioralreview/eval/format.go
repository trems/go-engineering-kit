package eval

import (
	"fmt"
	"strings"
)

// FormatScoreText renders a concise, deterministic text summary for one scored run.
func FormatScoreText(rep ScoreReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Offline Behavioral Review Score (%s)\n", rep.Provenance.RunID)
	fmt.Fprintf(&b, "  skill:           %s (%s)\n", rep.Provenance.SkillRevision, shortDigest(rep.Provenance.SkillDigest))
	fmt.Fprintf(&b, "  declared_model:  %s\n", modelLabel(rep.Provenance.DeclaredModel))
	if rep.Provenance.ObservedModel != nil {
		fmt.Fprintf(&b, "  observed_model:  %s\n", modelLabel(*rep.Provenance.ObservedModel))
	} else {
		fmt.Fprintf(&b, "  observed_model:  per-attempt\n")
	}
	fmt.Fprintf(&b, "  corpus_digest:   %s\n", shortDigest(rep.Provenance.CorpusDigest))
	fmt.Fprintf(&b, "  rubric_digest:   %s\n", shortDigest(rep.Provenance.RubricDigest))
	if rep.Provenance.Seed != nil {
		fmt.Fprintf(&b, "  seed/attempts:   seed=%d expected_attempts=%d blind_verified=%t judgments=%t\n",
			*rep.Provenance.Seed, rep.Provenance.ExpectedAttempts, rep.Provenance.BlindVerified, rep.Provenance.JudgmentsLoaded)
	}
	fmt.Fprintf(&b, "  provenance_ok:   %t\n", rep.ProvenanceValid)
	fmt.Fprintf(&b, "  contract_ok:     %t\n", rep.ContractValid)

	writeIssuesSection(&b, "Provenance issues", rep.ProvenanceIssues)
	writeIssuesSection(&b, "Contract issues", rep.ContractIssues)
	writeIssuesSection(&b, "Integrity issues", rep.IntegrityIssues)
	writeIssuesSection(&b, "Verification limits", rep.VerificationLimits)

	fmt.Fprintf(&b, "\nVerdicts (separate from semantics)\n")
	writeVerdictMetricsLine(&b, "  overall", rep.OverallVerdicts)

	fmt.Fprintf(&b, "\nSemantics (recorded rubric judgments only; ungraded stays unknown)\n")
	writeSemanticMetricsLine(&b, "  overall", rep.OverallSemantics)

	writeGroupsSection(&b, "By model", rep.ByModel)
	writeGroupsSection(&b, "By skill", rep.BySkill)
	writeGroupsSection(&b, "By attempt", rep.ByAttempt)
	writeGroupsSection(&b, "By input_mode", rep.ByInputMode)

	fmt.Fprintf(&b, "\nPer-item breakdown (%d items)\n", len(rep.Items))
	for _, item := range rep.Items {
		fmt.Fprintf(&b, "  - %s [%s, %s, expect=%s]: correct=%d/%d wrong=%d missed_reg=%d false_block=%d tool_fail=%d missing=%d disagree=%t | sem_graded=%d/%d cause(ok=%d,wrong=%d,unk=%d) right_verdict_wrong_cause=%d\n",
			item.CanonicalKey, item.ItemID, item.InputMode, item.ExpectedVerdict,
			item.Verdicts.CorrectVerdicts, item.Verdicts.ExpectedAttempts,
			item.Verdicts.WrongVerdicts, item.Verdicts.MissedRegressions,
			item.Verdicts.FalseBlocksOnControls, item.Verdicts.ToolFailures,
			item.Verdicts.MissingAttempts, item.VerdictDisagreement,
			item.Semantics.GradedAttempts, item.Semantics.TotalAttempts,
			item.Semantics.CorrectCauses, item.Semantics.WrongCauses,
			item.Semantics.CauseUnknownAttempts, item.Semantics.CorrectVerdictWrongCause)
	}
	return b.String()
}

// FormatCompareText renders a concise, deterministic text comparison of two runs.
func FormatCompareText(rep CompareReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Offline Behavioral Review Comparison\n")
	fmt.Fprintf(&b, "  comparable:      %t (axis=%s, blind_inputs_verified=%t)\n", rep.Comparable, rep.ComparisonAxis, rep.BlindInputsVerified)
	fmt.Fprintf(&b, "  before:          run=%s skill=%s (%s) model=%s seed=%s\n",
		rep.Before.RunID, rep.Before.SkillRevision, shortDigest(rep.Before.SkillDigest),
		modelLabel(rep.Before.DeclaredModel), formatSeedPtr(rep.Before.Seed))
	fmt.Fprintf(&b, "  after:           run=%s skill=%s (%s) model=%s seed=%s\n",
		rep.After.RunID, rep.After.SkillRevision, shortDigest(rep.After.SkillDigest),
		modelLabel(rep.After.DeclaredModel), formatSeedPtr(rep.After.Seed))
	fmt.Fprintf(&b, "  corpus_digest:   %s -> %s\n", shortDigest(rep.Before.CorpusDigest), shortDigest(rep.After.CorpusDigest))
	fmt.Fprintf(&b, "  rubric_digest:   %s -> %s\n", shortDigest(rep.Before.RubricDigest), shortDigest(rep.After.RubricDigest))

	if !rep.Comparable {
		writeIssuesSection(&b, "Incomparability reasons (no deltas reported)", rep.IncomparabilityNotes)
	}
	writeIssuesSection(&b, "Verification limits", rep.VerificationLimits)

	fmt.Fprintf(&b, "\nVerdicts (separate from semantics)\n")
	writeVerdictMetricsLine(&b, "  before", rep.BeforeVerdicts)
	writeVerdictMetricsLine(&b, "  after ", rep.AfterVerdicts)
	if rep.VerdictDelta != nil {
		fmt.Fprintf(&b, "  delta : correct=%+d wrong=%+d missed_reg=%+d false_block=%+d tool_fail=%+d missing=%+d disagree_items=%+d\n",
			rep.VerdictDelta.CorrectVerdictsDelta, rep.VerdictDelta.WrongVerdictsDelta,
			rep.VerdictDelta.MissedRegressionsDelta, rep.VerdictDelta.FalseBlocksOnControlsDelta,
			rep.VerdictDelta.ToolFailuresDelta, rep.VerdictDelta.MissingAttemptsDelta,
			rep.VerdictDelta.VerdictDisagreementItemsDelta)
	}

	fmt.Fprintf(&b, "\nSemantics (recorded rubric judgments only; ungraded stays unknown)\n")
	writeSemanticMetricsLine(&b, "  before", rep.BeforeSemantics)
	writeSemanticMetricsLine(&b, "  after ", rep.AfterSemantics)
	if rep.SemanticDelta != nil {
		fmt.Fprintf(&b, "  delta : graded=%+d ungraded=%+d coverage_matched(cause=%t,unsup=%t,fab=%t) correct_causes=%s wrong_causes=%s right_verdict_wrong_cause=%s unsupported=%s fabricated=%s\n",
			rep.SemanticDelta.GradedAttemptsDelta, rep.SemanticDelta.UngradedAttemptsDelta,
			rep.SemanticDelta.CauseCoverageMatched, rep.SemanticDelta.UnsupportedCoverageMatched, rep.SemanticDelta.FabricatedCoverageMatched,
			formatOptionalDelta(rep.SemanticDelta.CorrectCausesDelta),
			formatOptionalDelta(rep.SemanticDelta.WrongCausesDelta),
			formatOptionalDelta(rep.SemanticDelta.CorrectVerdictWrongCauseDelta),
			formatOptionalDelta(rep.SemanticDelta.UnsupportedClaimsDelta),
			formatOptionalDelta(rep.SemanticDelta.FabricatedEvidenceDelta))
	} else if rep.Comparable {
		fmt.Fprintf(&b, "  delta : unknown (no recorded rubric judgments)\n")
	}

	writeGroupsSection(&b, "By model", rep.ByModel)
	writeGroupsSection(&b, "By skill", rep.BySkill)
	writeGroupsSection(&b, "By attempt", rep.ByAttempt)
	writeGroupsSection(&b, "By input_mode", rep.ByInputMode)

	fmt.Fprintf(&b, "\nPer-item changes (%d items)\n", len(rep.Items))
	for _, item := range rep.Items {
		bID, aID := "-", "-"
		bSummary, aSummary := "missing", "missing"
		if item.Before != nil {
			bID = item.Before.ItemID
			bSummary = fmt.Sprintf("ok=%d/%d fail=%d cause=%d/%d(unk=%d)",
				item.Before.Verdicts.CorrectVerdicts, item.Before.Verdicts.ExpectedAttempts,
				item.Before.Verdicts.ToolFailures,
				item.Before.Semantics.CorrectCauses, item.Before.Semantics.CauseGradedAttempts,
				item.Before.Semantics.CauseUnknownAttempts)
		}
		if item.After != nil {
			aID = item.After.ItemID
			aSummary = fmt.Sprintf("ok=%d/%d fail=%d cause=%d/%d(unk=%d)",
				item.After.Verdicts.CorrectVerdicts, item.After.Verdicts.ExpectedAttempts,
				item.After.Verdicts.ToolFailures,
				item.After.Semantics.CorrectCauses, item.After.Semantics.CauseGradedAttempts,
				item.After.Semantics.CauseUnknownAttempts)
		}
		fmt.Fprintf(&b, "  - %s [%s->%s, %s, expect=%s]: verdict=%s semantic=%s | before(%s) after(%s)\n",
			item.CanonicalKey, bID, aID, item.InputMode, item.ExpectedVerdict,
			item.VerdictChange, item.SemanticChange, bSummary, aSummary)
	}
	return b.String()
}

func writeIssuesSection(b *strings.Builder, title string, issues []string) {
	if len(issues) == 0 {
		return
	}
	fmt.Fprintf(b, "\n%s (%d)\n", title, len(issues))
	for _, issue := range issues {
		fmt.Fprintf(b, "  - %s\n", issue)
	}
}

func writeVerdictMetricsLine(b *strings.Builder, label string, v VerdictMetrics) {
	fmt.Fprintf(b, "%s: correct=%d/%d (scored=%d) wrong=%d unknown=%d missed_reg=%d/%d false_block=%d/%d ctrl_findings=%d insuff_ev=%d(exp=%d,unexp=%d) tool_fail=%d model_mismatch=%d malformed=%d dup_slots=%d(dup_rec=%d) missing=%d unexpected=%d disagree=%d/%d(outcome=%d)\n",
		label,
		v.CorrectVerdicts, v.ExpectedAttempts, v.ScoredAttempts,
		v.WrongVerdicts, v.UnknownVerdicts,
		v.MissedRegressions, v.RegressionExpectedAttempts,
		v.FalseBlocksOnControls, v.ControlExpectedAttempts,
		v.ControlFlaggedWithFindings,
		v.InsufficientEvidenceTotal, v.InsufficientEvidenceExpected, v.InsufficientEvidenceUnexpected,
		v.ToolFailures, v.ModelMismatches, v.MalformedAttempts,
		v.DuplicateSlots, v.DuplicateRecords, v.MissingAttempts, v.UnexpectedAttempts,
		v.VerdictDisagreementItems, v.MultiAttemptItems, v.OutcomeDisagreementItems)
}

func writeSemanticMetricsLine(b *strings.Builder, label string, s SemanticMetrics) {
	fmt.Fprintf(b, "%s: graded=%d/%d (ungraded=%d) cause(correct=%d partial=%d wrong=%d na=%d unknown=%d) right_verdict_wrong_cause=%d unsupported=%s fabricated=%s design_quality(strong=%d adeq=%d weak=%d na=%d unk=%d)\n",
		label,
		s.GradedAttempts, s.TotalAttempts, s.UngradedAttempts,
		s.CorrectCauses, s.PartialCauses, s.WrongCauses, s.NotApplicableCauses, s.CauseUnknownAttempts,
		s.CorrectVerdictWrongCause,
		formatSummaryCount(s.UnsupportedClaims),
		formatSummaryCount(s.FabricatedEvidence),
		s.DesignQuality.Strong, s.DesignQuality.Adequate, s.DesignQuality.Weak,
		s.DesignQuality.NotApplicable, s.DesignQuality.Unknown)
}

func writeGroupsSection(b *strings.Builder, title string, groups []GroupSummary) {
	if len(groups) == 0 {
		return
	}
	fmt.Fprintf(b, "\n%s\n", title)
	for _, g := range groups {
		fmt.Fprintf(b, "  [%s] items=%d | verdicts ok=%d/%d wrong=%d missed_reg=%d/%d false_block=%d/%d tool_fail=%d missing=%d | sem graded=%d/%d causes_ok=%d wrong=%d unk=%d\n",
			g.Key, g.ItemCount,
			g.Verdicts.CorrectVerdicts, g.Verdicts.ExpectedAttempts, g.Verdicts.WrongVerdicts,
			g.Verdicts.MissedRegressions, g.Verdicts.RegressionExpectedAttempts,
			g.Verdicts.FalseBlocksOnControls, g.Verdicts.ControlExpectedAttempts,
			g.Verdicts.ToolFailures, g.Verdicts.MissingAttempts,
			g.Semantics.GradedAttempts, g.Semantics.TotalAttempts,
			g.Semantics.CorrectCauses, g.Semantics.WrongCauses, g.Semantics.CauseUnknownAttempts)
	}
}

func formatSummaryCount(sc SemanticSummaryCount) string {
	if sc.Status != SemanticGraded || sc.Total == nil {
		return fmt.Sprintf("unknown(0/%d)", sc.GradedAttempts+sc.UnknownAttempts)
	}
	return fmt.Sprintf("%d(%d/%d graded)", *sc.Total, sc.GradedAttempts, sc.GradedAttempts+sc.UnknownAttempts)
}

func formatOptionalDelta(d *int) string {
	if d == nil {
		return SemanticUnknown
	}
	return fmt.Sprintf("%+d", *d)
}

func formatSeedPtr(seed *int64) string {
	if seed == nil {
		return "missing"
	}
	return fmt.Sprintf("%d", *seed)
}
