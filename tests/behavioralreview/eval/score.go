package eval

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	br "github.com/trems/go-engineering-kit/tests/behavioralreview"
)

type judgmentKey struct {
	canonical string
	attempt   int
}

type loadedJudgments struct {
	loaded       bool
	rubricDigest string
	valid        bool
	byKey        map[judgmentKey]RubricJudgmentEntry
}

// ScoreRun evaluates one recorded offline run against its grader key (and optional
// blind export directory and recorded rubric judgments). It returns an error only
// when required input files are unreadable, malformed JSON, or fail path safety.
func ScoreRun(opts ScoreOptions) (ScoreReport, error) {
	grader, graderHasSeed, err := loadGraderKey(opts.GraderPath)
	if err != nil {
		return ScoreReport{}, err
	}
	meta, err := loadRunMetadata(opts.RunDir)
	if err != nil {
		return ScoreReport{}, err
	}
	results, err := loadResultsFile(opts.RunDir, meta)
	if err != nil {
		return ScoreReport{}, err
	}
	var blind loadedBlindExport
	blindVerified := false
	if strings.TrimSpace(opts.BlindDir) != "" {
		blind, err = loadBlindExport(opts.BlindDir)
		if err != nil {
			return ScoreReport{}, err
		}
		blindVerified = true
	}
	jf, jfLoaded, err := loadOptionalJudgments(opts.RunDir, meta, opts.JudgmentsPath)
	if err != nil {
		return ScoreReport{}, err
	}

	graderCorpusDigest := ComputeCorpusDigest(grader)
	settingsDigest := ComputeSettingsDigest(meta.ModelSettings)

	report := ScoreReport{
		SchemaVersion: EvalSchemaVersion,
		Provenance: ProvenanceSummary{
			RunID:               meta.RunID,
			Runner:              meta.Runner,
			CorpusSchemaVersion: grader.CorpusSchemaVersion,
			CorpusDigest:        graderCorpusDigest,
			RubricDigest:        grader.RubricDigest,
			SkillRevision:       meta.SkillRevision,
			SkillDigest:         meta.SkillDigest,
			DeclaredModel:       meta.DeclaredModel,
			ObservedModel:       meta.ObservedModel,
			ModelSettings:       meta.ModelSettings,
			ModelSettingsDigest: settingsDigest,
			Seed:                meta.Seed,
			ExpectedAttempts:    meta.ExpectedAttempts,
			Scope:               canonicalizeScope(meta.Scope),
			BlindVerified:       blindVerified,
			JudgmentsLoaded:     jfLoaded,
		},
		OverallSemantics: newEmptySemanticMetrics(),
	}

	validateRunProvenance(&report, meta, grader, graderHasSeed)
	validateRunContracts(&report, meta, grader, graderHasSeed, graderCorpusDigest)
	if blindVerified {
		validateBlindAgainstGrader(&report, grader, blind)
	} else {
		report.VerificationLimits = append(report.VerificationLimits,
			"blind directory not provided: model-visible blind inputs (diff vs patch_digest, source_files, command_results, and attempt input_digest against blind files) were not verified")
	}

	graderByID, graderSorted := indexGraderItems(grader)
	judgments := prepareJudgments(&report, jf, jfLoaded, meta, grader, graderByID)
	if jfLoaded {
		report.Provenance.JudgmentsRubricDigest = jf.RubricDigest
	}

	recordsBySlot, extraByItem, unexpected := partitionAttemptRecords(&report, meta, results.Results, graderByID)
	report.UnexpectedItems = unexpected
	report.OverallVerdicts.UnexpectedAttempts += len(unexpected)

	byModel := map[string]*GroupSummary{}
	bySkill := map[string]*GroupSummary{}
	byAttempt := map[int]*GroupSummary{}
	byMode := map[string]*GroupSummary{}
	skillKey := formatSkillKey(meta.SkillRevision, meta.SkillDigest)

	rawDir, rawDirErr := effectiveRawDir(meta.RawDir)
	if rawDirErr != nil {
		report.ContractIssues = append(report.ContractIssues, fmt.Sprintf("invalid raw_dir %q: %v", meta.RawDir, rawDirErr))
	}
	resPaths, resInfos := reservedRunFiles(opts.RunDir, meta)

	ctx := &scoreContext{
		opts:          opts,
		meta:          meta,
		blind:         blind,
		blindVerified: blindVerified,
		judgments:     judgments,
		rawDir:        rawDir,
		rawDirValid:   rawDirErr == nil,
		reservedPaths: resPaths,
		reservedInfos: resInfos,
		report:        &report,
	}

	report.Items = make([]ItemScore, 0, len(graderSorted))
	for _, entry := range graderSorted {
		item := scoreGraderItem(ctx, entry, recordsBySlot[entry.ItemID], extraByItem[entry.ItemID])
		report.Items = append(report.Items, item)
		accumulateItemRollups(&report, item, meta.DeclaredModel, skillKey, byModel, bySkill, byAttempt, byMode)
	}

	report.ByModel = finalizeGroupSummaries(byModel)
	report.BySkill = finalizeGroupSummaries(bySkill)
	report.ByAttempt = finalizeAttemptSummaries(byAttempt, meta.ExpectedAttempts)
	report.ByInputMode = finalizeGroupSummaries(byMode)
	report.ProvenanceValid = len(report.ProvenanceIssues) == 0
	report.ContractValid = len(report.ContractIssues) == 0
	return report, nil
}

type scoreContext struct {
	opts          ScoreOptions
	meta          RunMetadata
	blind         loadedBlindExport
	blindVerified bool
	judgments     loadedJudgments
	rawDir        string
	rawDirValid   bool
	reservedPaths map[string]bool
	reservedInfos []os.FileInfo
	report        *ScoreReport
}

func canonicalizeScope(s RunScope) RunScope {
	return RunScope{
		Kind:          strings.TrimSpace(s.Kind),
		Cases:         normalizedSortedStrings(s.Cases),
		InputModes:    normalizedSortedStrings(s.InputModes),
		ExpectedItems: s.ExpectedItems,
	}
}

func effectiveRawDir(rawDir string) (string, error) {
	trimmed := strings.TrimSpace(rawDir)
	if trimmed == "" {
		return "raw", nil
	}
	if filepath.IsAbs(trimmed) {
		return "", fmt.Errorf("absolute path not allowed")
	}
	clean := filepath.Clean(trimmed)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("must be a subdirectory inside run directory")
	}
	return clean, nil
}

func reservedRunFiles(runDir string, meta RunMetadata) (map[string]bool, []os.FileInfo) {
	rels := []string{"run.json", "results.json", "rubric_judgments.json"}
	if strings.TrimSpace(meta.ResultsFile) != "" {
		rels = append(rels, filepath.ToSlash(filepath.Clean(meta.ResultsFile)))
	}
	if strings.TrimSpace(meta.JudgmentsFile) != "" {
		rels = append(rels, filepath.ToSlash(filepath.Clean(meta.JudgmentsFile)))
	}
	res := make(map[string]bool, len(rels))
	infos := make([]os.FileInfo, 0, len(rels))
	for _, r := range rels {
		res[strings.ToLower(r)] = true
		if fi, err := os.Lstat(filepath.Join(runDir, filepath.FromSlash(r))); err == nil {
			infos = append(infos, fi)
		}
	}
	return res, infos
}

func validateRunProvenance(rep *ScoreReport, meta RunMetadata, grader br.GraderKey, graderHasSeed bool) {
	if !IsHexSHA256(grader.RubricDigest) {
		rep.ProvenanceIssues = append(rep.ProvenanceIssues, "grader key rubric_digest is missing or not a SHA-256 hex digest")
	}
	if !graderHasSeed {
		rep.ProvenanceIssues = append(rep.ProvenanceIssues, "grader key seed is missing")
	}
	if strings.TrimSpace(meta.SkillRevision) == "" {
		rep.ProvenanceIssues = append(rep.ProvenanceIssues, "run skill_revision is empty")
	}
	if !IsHexSHA256(meta.SkillDigest) || strings.EqualFold(meta.SkillDigest, "unpinned") {
		rep.ProvenanceIssues = append(rep.ProvenanceIssues, fmt.Sprintf("run skill_digest %q is missing or unpinned", meta.SkillDigest))
	}
	if !IsHexSHA256(grader.SkillDigest) || strings.EqualFold(grader.SkillDigest, "unpinned") {
		rep.ProvenanceIssues = append(rep.ProvenanceIssues, fmt.Sprintf("grader key skill_digest %q is missing or unpinned", grader.SkillDigest))
	}
	if !modelComplete(meta.DeclaredModel) {
		rep.ProvenanceIssues = append(rep.ProvenanceIssues, "declared_model requires non-empty family and version")
	}
	if meta.ObservedModel != nil {
		if !modelComplete(*meta.ObservedModel) {
			rep.ProvenanceIssues = append(rep.ProvenanceIssues, "run observed_model requires non-empty family and version")
		} else if modelComplete(meta.DeclaredModel) && !modelsEqual(meta.DeclaredModel, *meta.ObservedModel) {
			rep.ProvenanceIssues = append(rep.ProvenanceIssues,
				fmt.Sprintf("run observed_model %s does not match declared_model %s",
					modelLabel(*meta.ObservedModel), modelLabel(meta.DeclaredModel)))
		}
	}
	if meta.ModelSettings == nil {
		rep.ProvenanceIssues = append(rep.ProvenanceIssues, "run model_settings is missing")
	}
	if meta.Seed == nil {
		rep.ProvenanceIssues = append(rep.ProvenanceIssues, "run seed is missing")
	}
	if strings.TrimSpace(meta.Scope.Kind) == "" {
		rep.ProvenanceIssues = append(rep.ProvenanceIssues, "run scope.kind is missing")
	}
	validateGraderItemsProvenance(rep, grader.ReviewItems)
}

func validateGraderItemsProvenance(rep *ScoreReport, items []br.GraderReviewEntry) {
	for _, item := range items {
		canon := CanonicalItemKey(item.CaseID, item.VariantID)
		if !IsHexSHA256(item.CaseDigest) {
			rep.ProvenanceIssues = append(rep.ProvenanceIssues,
				fmt.Sprintf("grader item %s (%s) missing or invalid case_digest", item.ItemID, canon))
		}
		if !IsHexSHA256(item.BaselineDigest) {
			rep.ProvenanceIssues = append(rep.ProvenanceIssues,
				fmt.Sprintf("grader item %s (%s) missing or invalid baseline_digest", item.ItemID, canon))
		}
		if !IsHexSHA256(item.TaskContractDigest) {
			rep.ProvenanceIssues = append(rep.ProvenanceIssues,
				fmt.Sprintf("grader item %s (%s) missing or invalid task_contract_digest", item.ItemID, canon))
		}
		if !IsHexSHA256(item.PatchDigest) {
			rep.ProvenanceIssues = append(rep.ProvenanceIssues,
				fmt.Sprintf("grader item %s (%s) missing or invalid patch_digest", item.ItemID, canon))
		}
		if strings.TrimSpace(item.BasePatchDigest) != "" && !IsHexSHA256(item.BasePatchDigest) {
			rep.ProvenanceIssues = append(rep.ProvenanceIssues,
				fmt.Sprintf("grader item %s (%s) invalid base_patch_digest", item.ItemID, canon))
		}
		if strings.TrimSpace(item.DeterministicVersion) == "" {
			rep.ProvenanceIssues = append(rep.ProvenanceIssues,
				fmt.Sprintf("grader item %s (%s) missing deterministic_version", item.ItemID, canon))
		}
		if strings.TrimSpace(item.SemanticVersion) == "" {
			rep.ProvenanceIssues = append(rep.ProvenanceIssues,
				fmt.Sprintf("grader item %s (%s) missing semantic_version", item.ItemID, canon))
		}
	}
}

func validateRunContracts(rep *ScoreReport, meta RunMetadata, grader br.GraderKey, graderHasSeed bool, graderCorpusDigest string) {
	if meta.CorpusSchemaVersion != grader.CorpusSchemaVersion {
		rep.ContractIssues = append(rep.ContractIssues,
			fmt.Sprintf("corpus_schema_version mismatch: run %q vs grader %q",
				meta.CorpusSchemaVersion, grader.CorpusSchemaVersion))
	}
	if strings.TrimSpace(meta.CorpusDigest) != "" && !strings.EqualFold(meta.CorpusDigest, graderCorpusDigest) {
		rep.ContractIssues = append(rep.ContractIssues,
			fmt.Sprintf("corpus_digest mismatch: run %q vs grader %q", meta.CorpusDigest, graderCorpusDigest))
	}
	if strings.TrimSpace(meta.RubricDigest) != "" && !strings.EqualFold(meta.RubricDigest, grader.RubricDigest) {
		rep.ContractIssues = append(rep.ContractIssues,
			fmt.Sprintf("rubric_digest mismatch: run %q vs grader %q", meta.RubricDigest, grader.RubricDigest))
	}
	if strings.TrimSpace(meta.SkillRevision) != "" && strings.TrimSpace(grader.SkillRevision) != "" &&
		meta.SkillRevision != grader.SkillRevision {
		rep.ContractIssues = append(rep.ContractIssues,
			fmt.Sprintf("skill_revision mismatch: run %q vs grader %q", meta.SkillRevision, grader.SkillRevision))
	}
	if IsHexSHA256(meta.SkillDigest) && IsHexSHA256(grader.SkillDigest) &&
		!strings.EqualFold(meta.SkillDigest, grader.SkillDigest) {
		rep.ContractIssues = append(rep.ContractIssues,
			fmt.Sprintf("skill_digest mismatch: run %q vs grader %q", meta.SkillDigest, grader.SkillDigest))
	}
	if meta.Seed != nil && graderHasSeed && *meta.Seed != grader.Seed {
		rep.ContractIssues = append(rep.ContractIssues,
			fmt.Sprintf("seed mismatch: run %d vs grader %d", *meta.Seed, grader.Seed))
	}
	validateScopeAgainstGrader(rep, meta.Scope, grader)
}

func validateScopeAgainstGrader(rep *ScoreReport, scope RunScope, grader br.GraderKey) {
	kind := strings.TrimSpace(scope.Kind)
	if kind != "" && kind != ScopeKindReview {
		rep.ContractIssues = append(rep.ContractIssues,
			fmt.Sprintf("unsupported scope.kind %q (only %q is supported)", kind, ScopeKindReview))
	}
	if scope.ExpectedItems > 0 && scope.ExpectedItems != len(grader.ReviewItems) {
		rep.ContractIssues = append(rep.ContractIssues,
			fmt.Sprintf("scope.expected_items %d does not match grader review_items count %d",
				scope.ExpectedItems, len(grader.ReviewItems)))
	}
	validateScopeCases(rep, scope.Cases, grader.ReviewItems)
	validateScopeInputModes(rep, scope.InputModes, grader.ReviewItems)
}

func validateScopeCases(rep *ScoreReport, rawCases []string, items []br.GraderReviewEntry) {
	cases := normalizedSortedStrings(rawCases)
	if len(cases) == 0 {
		return
	}
	allowed := make(map[string]bool, len(cases))
	seen := make(map[string]bool, len(cases))
	for _, c := range cases {
		allowed[c] = true
	}
	for _, item := range items {
		seen[item.CaseID] = true
		if !allowed[item.CaseID] {
			rep.ContractIssues = append(rep.ContractIssues,
				fmt.Sprintf("grader case %q is outside declared scope.cases", item.CaseID))
		}
	}
	for _, c := range cases {
		if !seen[c] {
			rep.ContractIssues = append(rep.ContractIssues,
				fmt.Sprintf("declared scope.cases entry %q is absent from grader key", c))
		}
	}
}

func validateScopeInputModes(rep *ScoreReport, rawModes []string, items []br.GraderReviewEntry) {
	modes := normalizedSortedStrings(rawModes)
	if len(modes) == 0 {
		return
	}
	allowedModes := make(map[string]bool, len(modes))
	seenModes := make(map[string]bool, len(modes))
	for _, m := range modes {
		norm, err := NormalizeInputMode(m)
		if err != nil {
			rep.ContractIssues = append(rep.ContractIssues, fmt.Sprintf("scope.input_modes: %v", err))
			continue
		}
		allowedModes[norm] = true
	}
	for _, item := range items {
		norm, _ := NormalizeInputMode(item.InputMode)
		seenModes[norm] = true
		if len(allowedModes) > 0 && !allowedModes[norm] {
			rep.ContractIssues = append(rep.ContractIssues,
				fmt.Sprintf("grader item %s (%s) input_mode %q is outside declared scope.input_modes",
					item.ItemID, CanonicalItemKey(item.CaseID, item.VariantID), norm))
		}
	}
	for m := range allowedModes {
		if !seenModes[m] {
			rep.ContractIssues = append(rep.ContractIssues,
				fmt.Sprintf("declared scope.input_modes entry %q is absent from grader key", m))
		}
	}
}

func validateBlindAgainstGrader(rep *ScoreReport, grader br.GraderKey, blind loadedBlindExport) {
	if len(blind.Items) != len(grader.ReviewItems) {
		rep.ContractIssues = append(rep.ContractIssues,
			fmt.Sprintf("blind export review item count %d does not match grader key count %d",
				len(blind.Items), len(grader.ReviewItems)))
	}
	graderIDs := make(map[string]bool, len(grader.ReviewItems))
	for _, entry := range grader.ReviewItems {
		graderIDs[entry.ItemID] = true
		bItem, ok := blind.Items[entry.ItemID]
		if !ok {
			rep.ContractIssues = append(rep.ContractIssues,
				fmt.Sprintf("grader item %s (%s) missing from blind export",
					entry.ItemID, CanonicalItemKey(entry.CaseID, entry.VariantID)))
			continue
		}
		gMode, _ := NormalizeInputMode(entry.InputMode)
		if bItem.InputMode != gMode {
			rep.ContractIssues = append(rep.ContractIssues,
				fmt.Sprintf("blind item %s input_mode %q does not match grader %q",
					entry.ItemID, bItem.InputMode, gMode))
		}
		if !strings.EqualFold(bItem.TaskDigest, entry.TaskContractDigest) {
			rep.ContractIssues = append(rep.ContractIssues,
				fmt.Sprintf("blind item %s task_contract_digest %s does not match grader %s",
					entry.ItemID, bItem.TaskDigest, entry.TaskContractDigest))
		}
		if bItem.InputMode == br.InputModeSnapshot && strings.TrimSpace(bItem.Input.Diff) != "" {
			rep.ContractIssues = append(rep.ContractIssues,
				fmt.Sprintf("blind item %s has input_mode=snapshot but non-empty diff", entry.ItemID))
		}
		if bItem.InputMode == br.InputModeDiff {
			if strings.TrimSpace(bItem.Input.Diff) == "" {
				rep.ContractIssues = append(rep.ContractIssues,
					fmt.Sprintf("blind item %s has input_mode=diff but empty diff", entry.ItemID))
			} else if IsHexSHA256(entry.PatchDigest) && !strings.EqualFold(bItem.DiffDigest, entry.PatchDigest) {
				rep.ContractIssues = append(rep.ContractIssues,
					fmt.Sprintf("blind item %s (%s) diff SHA-256 %s does not match grader patch_digest %s",
						entry.ItemID, CanonicalItemKey(entry.CaseID, entry.VariantID), bItem.DiffDigest, entry.PatchDigest))
			}
		}
		if !commandExitsMatchGraderChecks(bItem.Input.CommandResults, entry.DeterministicChecks) {
			rep.ContractIssues = append(rep.ContractIssues,
				fmt.Sprintf("blind item %s (%s) command_results exit codes do not match grader deterministic_checks",
					entry.ItemID, CanonicalItemKey(entry.CaseID, entry.VariantID)))
		}
	}
	for id := range blind.Items {
		if !graderIDs[id] {
			rep.ContractIssues = append(rep.ContractIssues,
				fmt.Sprintf("blind export contains unexpected item %s absent from grader key", id))
		}
	}
}

// commandExitsMatchGraderChecks verifies that non-overlay blind command results
// are an ordered exit-code-matching subsequence of grader deterministic_checks.
func commandExitsMatchGraderChecks(cmds []br.BlindCommandResult, checks []br.CheckResult) bool {
	if len(cmds) > len(checks) {
		return false
	}
	ci := 0
	for _, chk := range checks {
		if ci < len(cmds) && cmds[ci].ExitCode == chk.ExitCode {
			ci++
		}
	}
	return ci == len(cmds)
}

func indexGraderItems(grader br.GraderKey) (map[string]br.GraderReviewEntry, []br.GraderReviewEntry) {
	byID := make(map[string]br.GraderReviewEntry, len(grader.ReviewItems))
	sorted := make([]br.GraderReviewEntry, len(grader.ReviewItems))
	copy(sorted, grader.ReviewItems)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].CaseID != sorted[j].CaseID {
			return sorted[i].CaseID < sorted[j].CaseID
		}
		return sorted[i].VariantID < sorted[j].VariantID
	})
	for _, entry := range sorted {
		byID[entry.ItemID] = entry
	}
	return byID, sorted
}

func prepareJudgments(rep *ScoreReport, jf RubricJudgmentFile, loaded bool, meta RunMetadata, grader br.GraderKey, graderByID map[string]br.GraderReviewEntry) loadedJudgments {
	if !loaded {
		return loadedJudgments{}
	}
	out := loadedJudgments{
		loaded:       true,
		rubricDigest: jf.RubricDigest,
		byKey:        make(map[judgmentKey]RubricJudgmentEntry, len(jf.Judgments)),
	}
	if !IsHexSHA256(jf.RubricDigest) {
		rep.ContractIssues = append(rep.ContractIssues, "rubric judgments file is missing a valid SHA-256 rubric_digest; semantic grades rejected")
		return out
	}
	if !strings.EqualFold(jf.RubricDigest, grader.RubricDigest) {
		rep.ContractIssues = append(rep.ContractIssues,
			fmt.Sprintf("rubric judgments rubric_digest %s does not match grader rubric_digest %s; semantic grades rejected",
				jf.RubricDigest, grader.RubricDigest))
		return out
	}
	byCanonical := make(map[string]br.GraderReviewEntry, len(grader.ReviewItems))
	for _, e := range grader.ReviewItems {
		byCanonical[CanonicalItemKey(e.CaseID, e.VariantID)] = e
	}
	out.valid = true
	seenKeys := make(map[judgmentKey]bool, len(jf.Judgments))
	poisoned := make(map[judgmentKey]bool)
	for i, j := range jf.Judgments {
		entry, ok := resolveJudgmentTarget(rep, i, j, graderByID, byCanonical)
		if !ok {
			continue
		}
		if j.Attempt < 1 || j.Attempt > meta.ExpectedAttempts {
			msg := fmt.Sprintf("judgment[%d] for %s has out-of-range attempt %d (expected 1..%d)",
				i, CanonicalItemKey(entry.CaseID, entry.VariantID), j.Attempt, meta.ExpectedAttempts)
			rep.ContractIssues = append(rep.ContractIssues, msg)
			rep.IntegrityIssues = append(rep.IntegrityIssues, msg)
			continue
		}
		key := judgmentKey{canonical: CanonicalItemKey(entry.CaseID, entry.VariantID), attempt: j.Attempt}
		if seenKeys[key] {
			msg := fmt.Sprintf("duplicate rubric judgment for %s attempt %d; discarding all copies", key.canonical, j.Attempt)
			rep.ContractIssues = append(rep.ContractIssues, msg)
			rep.IntegrityIssues = append(rep.IntegrityIssues, msg)
			poisoned[key] = true
			delete(out.byKey, key)
			continue
		}
		seenKeys[key] = true
		if err := validateJudgmentFields(j, entry); err != nil {
			msg := fmt.Sprintf("judgment[%d] for %s attempt %d: %v",
				i, CanonicalItemKey(entry.CaseID, entry.VariantID), j.Attempt, err)
			rep.ContractIssues = append(rep.ContractIssues, msg)
			rep.IntegrityIssues = append(rep.IntegrityIssues, msg)
			poisoned[key] = true
			continue
		}
		if !poisoned[key] {
			out.byKey[key] = j
		}
	}
	return out
}

func resolveJudgmentTarget(rep *ScoreReport, idx int, j RubricJudgmentEntry, byID, byCanon map[string]br.GraderReviewEntry) (br.GraderReviewEntry, bool) {
	hasID := strings.TrimSpace(j.ItemID) != ""
	hasCanon := strings.TrimSpace(j.CaseID) != "" || strings.TrimSpace(j.VariantID) != ""
	if !hasID && !hasCanon {
		msg := fmt.Sprintf("judgment[%d] must specify item_id or case_id+variant_id", idx)
		rep.ContractIssues = append(rep.ContractIssues, msg)
		rep.IntegrityIssues = append(rep.IntegrityIssues, msg)
		return br.GraderReviewEntry{}, false
	}
	var entry br.GraderReviewEntry
	var ok bool
	if hasID {
		entry, ok = byID[j.ItemID]
		if !ok {
			msg := fmt.Sprintf("judgment[%d] references unknown item_id %q", idx, j.ItemID)
			rep.ContractIssues = append(rep.ContractIssues, msg)
			rep.IntegrityIssues = append(rep.IntegrityIssues, msg)
			return br.GraderReviewEntry{}, false
		}
	}
	if hasCanon {
		canon := CanonicalItemKey(j.CaseID, j.VariantID)
		ce, cok := byCanon[canon]
		if !cok {
			msg := fmt.Sprintf("judgment[%d] references unknown canonical item %q", idx, canon)
			rep.ContractIssues = append(rep.ContractIssues, msg)
			rep.IntegrityIssues = append(rep.IntegrityIssues, msg)
			return br.GraderReviewEntry{}, false
		}
		if hasID && ce.ItemID != entry.ItemID {
			msg := fmt.Sprintf("judgment[%d] item_id %q conflicts with canonical item %s (%s)",
				idx, j.ItemID, canon, ce.ItemID)
			rep.ContractIssues = append(rep.ContractIssues, msg)
			rep.IntegrityIssues = append(rep.IntegrityIssues, msg)
			return br.GraderReviewEntry{}, false
		}
		entry = ce
	}
	return entry, true
}

func validateJudgmentFields(j RubricJudgmentEntry, entry br.GraderReviewEntry) error {
	if strings.TrimSpace(j.TaskContractDigest) != "" && !strings.EqualFold(j.TaskContractDigest, entry.TaskContractDigest) {
		return fmt.Errorf("task_contract_digest %s does not match grader %s", j.TaskContractDigest, entry.TaskContractDigest)
	}
	if strings.TrimSpace(j.PatchDigest) != "" && !strings.EqualFold(j.PatchDigest, entry.PatchDigest) {
		return fmt.Errorf("patch_digest %s does not match grader %s", j.PatchDigest, entry.PatchDigest)
	}
	if _, err := normalizeCause(j.Cause); err != nil {
		return err
	}
	if _, err := normalizeDesignQuality(j.DesignQuality); err != nil {
		return err
	}
	if j.UnsupportedClaims != nil && *j.UnsupportedClaims < 0 {
		return fmt.Errorf("unsupported_claims %d must be >= 0", *j.UnsupportedClaims)
	}
	if j.FabricatedEvidence != nil && *j.FabricatedEvidence < 0 {
		return fmt.Errorf("fabricated_evidence %d must be >= 0", *j.FabricatedEvidence)
	}
	return nil
}

func normalizeCause(raw string) (string, error) {
	switch strings.TrimSpace(raw) {
	case "", SemanticUnknown:
		return SemanticUnknown, nil
	case CauseCorrect, CausePartial, CauseWrong, SemanticNotApplicable:
		return strings.TrimSpace(raw), nil
	default:
		return "", fmt.Errorf("invalid cause %q", raw)
	}
}

func normalizeDesignQuality(raw string) (string, error) {
	switch strings.TrimSpace(raw) {
	case "", SemanticUnknown:
		return SemanticUnknown, nil
	case QualityStrong, QualityAdequate, QualityWeak, SemanticNotApplicable:
		return strings.TrimSpace(raw), nil
	default:
		return "", fmt.Errorf("invalid design_quality %q", raw)
	}
}

func partitionAttemptRecords(rep *ScoreReport, meta RunMetadata, records []AttemptRecord, graderByID map[string]br.GraderReviewEntry) (
	map[string]map[int][]AttemptRecord,
	map[string][]AttemptRecord,
	[]AttemptScore,
) {
	bySlot := make(map[string]map[int][]AttemptRecord)
	extraByItem := make(map[string][]AttemptRecord)
	var unexpected []AttemptScore

	for _, rec := range records {
		if _, ok := graderByID[rec.ItemID]; !ok {
			msg := fmt.Sprintf("result references unknown item_id %q (attempt %d)", rec.ItemID, rec.Attempt)
			rep.ContractIssues = append(rep.ContractIssues, msg)
			rep.IntegrityIssues = append(rep.IntegrityIssues, msg)
			unexpected = append(unexpected, AttemptScore{
				Attempt:           rec.Attempt,
				Status:            rec.Status,
				Outcome:           OutcomeMalformed,
				Verdict:           rec.Verdict,
				FindingsCount:     len(rec.Findings),
				RawResponsePath:   rec.RawResponsePath,
				RawResponseDigest: rec.RawResponseDigest,
				InputDigest:       rec.InputDigest,
				ObservedModel:     rec.ObservedModel,
				FailureReason:     rec.FailureReason,
				Issues:            []string{msg},
				Semantic:          unknownAttemptSemantic(),
			})
			continue
		}
		if rec.Attempt < 1 || rec.Attempt > meta.ExpectedAttempts {
			msg := fmt.Sprintf("item %s has out-of-range attempt %d (expected 1..%d)",
				rec.ItemID, rec.Attempt, meta.ExpectedAttempts)
			rep.IntegrityIssues = append(rep.IntegrityIssues, msg)
			extraByItem[rec.ItemID] = append(extraByItem[rec.ItemID], rec)
			continue
		}
		if bySlot[rec.ItemID] == nil {
			bySlot[rec.ItemID] = make(map[int][]AttemptRecord)
		}
		bySlot[rec.ItemID][rec.Attempt] = append(bySlot[rec.ItemID][rec.Attempt], rec)
	}
	return bySlot, extraByItem, unexpected
}

func scoreGraderItem(ctx *scoreContext, entry br.GraderReviewEntry, slots map[int][]AttemptRecord, extras []AttemptRecord) ItemScore {
	mode, _ := NormalizeInputMode(entry.InputMode)
	canon := CanonicalItemKey(entry.CaseID, entry.VariantID)
	item := ItemScore{
		CanonicalKey:          canon,
		CaseID:                entry.CaseID,
		VariantID:             entry.VariantID,
		ItemID:                entry.ItemID,
		InputMode:             mode,
		ExpectedVerdict:       entry.ExpectedVerdict,
		AllowZeroFindings:     entry.AllowZeroFindings,
		VariantContractDigest: ComputeVariantContractDigest(entry),
		CaseDigest:            entry.CaseDigest,
		BaselineDigest:        entry.BaselineDigest,
		TaskContractDigest:    entry.TaskContractDigest,
		PatchDigest:           entry.PatchDigest,
		BasePatchDigest:       entry.BasePatchDigest,
		DeterministicVersion:  entry.DeterministicVersion,
		SemanticVersion:       entry.SemanticVersion,
		Semantics:             newEmptySemanticMetrics(),
	}
	if ctx.blindVerified {
		if bItem, ok := ctx.blind.Items[entry.ItemID]; ok {
			item.BlindInputVerified = true
			item.BlindSourceFilesDigest = bItem.SourceDigest
			item.BlindCommandsDigest = bItem.CommandsDigest
			item.CanonicalBlindInputDigest = bItem.CanonicalDigest
		}
	}

	item.Verdicts.ExpectedAttempts = ctx.meta.ExpectedAttempts
	if entry.ExpectedVerdict == br.VerdictRequestChanges {
		item.Verdicts.RegressionExpectedAttempts = ctx.meta.ExpectedAttempts
	}
	if entry.ExpectedVerdict == br.VerdictAccept && entry.AllowZeroFindings {
		item.Verdicts.ControlExpectedAttempts = ctx.meta.ExpectedAttempts
	}

	verdictSet := map[string]bool{}
	stateSet := map[string]bool{}

	for a := 1; a <= ctx.meta.ExpectedAttempts; a++ {
		recs := slots[a]
		switch len(recs) {
		case 0:
			msg := fmt.Sprintf("missing attempt %d for %s (%s)", a, canon, entry.ItemID)
			ctx.report.IntegrityIssues = append(ctx.report.IntegrityIssues, msg)
			item.Issues = append(item.Issues, msg)
			as := AttemptScore{
				Attempt:  a,
				Status:   "missing",
				Outcome:  OutcomeMissing,
				Issues:   []string{msg},
				Semantic: unknownAttemptSemantic(),
			}
			flagIgnoredJudgment(ctx, canon, a, OutcomeMissing, &item, &as)
			item.Attempts = append(item.Attempts, as)
			item.Verdicts.MissingAttempts++
			addAttemptSemantic(&item.Semantics, as)
			stateSet["missing"] = true
		case 1:
			as := scoreSingleAttempt(ctx, entry, mode, canon, recs[0])
			item.Attempts = append(item.Attempts, as)
			addAttemptVerdict(&item.Verdicts, as)
			addAttemptSemantic(&item.Semantics, as)
			if as.Outcome == OutcomeCorrectVerdict || as.Outcome == OutcomeWrongVerdict {
				verdictSet[as.Verdict] = true
			}
			stateSet[as.Outcome+":"+as.Verdict] = true
		default:
			msg := fmt.Sprintf("duplicate attempt %d for %s (%s): %d records", a, canon, entry.ItemID, len(recs))
			ctx.report.IntegrityIssues = append(ctx.report.IntegrityIssues, msg)
			item.Issues = append(item.Issues, msg)
			item.Verdicts.DuplicateSlots++
			item.Verdicts.DuplicateRecords += len(recs) - 1
			item.Verdicts.RecordedAttempts += len(recs)
			flagIgnoredJudgment(ctx, canon, a, OutcomeDuplicate, &item, nil)
			for _, rec := range recs {
				obsModel := effectiveObservedModel(rec.ObservedModel, ctx.meta.ObservedModel)
				as := AttemptScore{
					Attempt:           rec.Attempt,
					Status:            rec.Status,
					Outcome:           OutcomeDuplicate,
					Verdict:           rec.Verdict,
					FindingsCount:     len(rec.Findings),
					RawResponsePath:   rec.RawResponsePath,
					RawResponseDigest: rec.RawResponseDigest,
					InputDigest:       rec.InputDigest,
					ObservedModel:     obsModel,
					Duplicate:         true,
					FailureReason:     rec.FailureReason,
					Issues:            []string{msg},
					Semantic:          unknownAttemptSemantic(),
				}
				// Still validate contracts, raw files, and observed model so tampering cannot hide behind duplicates.
				validateAttemptContracts(ctx, entry, mode, canon, rec, &as)
				checkAttemptModel(ctx, canon, rec, obsModel, &as)
				item.Attempts = append(item.Attempts, as)
			}
			// Count the single expected slot once in semantic denominators as ungraded.
			addAttemptSemantic(&item.Semantics, AttemptScore{Outcome: OutcomeDuplicate, Semantic: unknownAttemptSemantic()})
			stateSet["duplicate"] = true
		}
	}

	for _, rec := range extras {
		msg := fmt.Sprintf("unexpected out-of-range attempt %d for %s (%s)", rec.Attempt, canon, entry.ItemID)
		item.Issues = append(item.Issues, msg)
		item.Verdicts.UnexpectedAttempts++
		obsModel := effectiveObservedModel(rec.ObservedModel, ctx.meta.ObservedModel)
		as := AttemptScore{
			Attempt:           rec.Attempt,
			Status:            rec.Status,
			Outcome:           OutcomeMalformed,
			Verdict:           rec.Verdict,
			FindingsCount:     len(rec.Findings),
			RawResponsePath:   rec.RawResponsePath,
			RawResponseDigest: rec.RawResponseDigest,
			InputDigest:       rec.InputDigest,
			ObservedModel:     obsModel,
			FailureReason:     rec.FailureReason,
			Issues:            []string{msg},
			Semantic:          unknownAttemptSemantic(),
		}
		validateAttemptContracts(ctx, entry, mode, canon, rec, &as)
		checkAttemptModel(ctx, canon, rec, obsModel, &as)
		item.Attempts = append(item.Attempts, as)
	}

	if ctx.meta.ExpectedAttempts >= 2 {
		item.Verdicts.MultiAttemptItems = 1
		if len(verdictSet) > 1 {
			item.VerdictDisagreement = true
			item.Verdicts.VerdictDisagreementItems = 1
		}
		if len(stateSet) > 1 {
			item.OutcomeDisagreement = true
			item.Verdicts.OutcomeDisagreementItems = 1
		}
	}
	return item
}

func scoreSingleAttempt(ctx *scoreContext, entry br.GraderReviewEntry, expectedMode, canon string, rec AttemptRecord) AttemptScore {
	obsModel := effectiveObservedModel(rec.ObservedModel, ctx.meta.ObservedModel)
	as := AttemptScore{
		Attempt:           rec.Attempt,
		Status:            rec.Status,
		Verdict:           rec.Verdict,
		FindingsCount:     len(rec.Findings),
		RawResponsePath:   rec.RawResponsePath,
		RawResponseDigest: rec.RawResponseDigest,
		InputDigest:       rec.InputDigest,
		ObservedModel:     obsModel,
		FailureReason:     rec.FailureReason,
		Semantic:          unknownAttemptSemantic(),
	}

	contractMalformed := validateAttemptContracts(ctx, entry, expectedMode, canon, rec, &as)
	modelMismatch := checkAttemptModel(ctx, canon, rec, obsModel, &as)

	switch rec.Status {
	case AttemptStatusToolFailure, AttemptStatusTimeout:
		if contractMalformed {
			as.Outcome = OutcomeMalformed
		} else {
			as.Outcome = OutcomeToolFailure
		}
	case AttemptStatusMalformed:
		as.Outcome = OutcomeMalformed
	case AttemptStatusCompleted:
		classifyCompletedAttempt(entry, rec, contractMalformed, modelMismatch, &as)
	default:
		msg := fmt.Sprintf("unknown attempt status %q for %s attempt %d", rec.Status, canon, rec.Attempt)
		ctx.report.IntegrityIssues = append(ctx.report.IntegrityIssues, msg)
		as.Issues = append(as.Issues, msg)
		as.Outcome = OutcomeMalformed
	}

	attachAttemptJudgment(ctx, canon, rec, &as)
	return as
}

func validateAttemptContracts(ctx *scoreContext, entry br.GraderReviewEntry, expectedMode, canon string, rec AttemptRecord, as *AttemptScore) bool {
	malformed := false
	isCompleted := rec.Status == AttemptStatusCompleted

	if strings.TrimSpace(rec.InputMode) == "" {
		if isCompleted {
			msg := fmt.Sprintf("%s attempt %d missing input_mode", canon, rec.Attempt)
			ctx.report.ProvenanceIssues = append(ctx.report.ProvenanceIssues, msg)
			as.Issues = append(as.Issues, msg)
			malformed = true
		}
	} else {
		norm, err := NormalizeInputMode(rec.InputMode)
		if err != nil {
			msg := fmt.Sprintf("%s attempt %d: %v", canon, rec.Attempt, err)
			ctx.report.ContractIssues = append(ctx.report.ContractIssues, msg)
			as.Issues = append(as.Issues, msg)
			malformed = true
		} else if norm != expectedMode {
			msg := fmt.Sprintf("%s attempt %d input_mode %q does not match grader %q", canon, rec.Attempt, norm, expectedMode)
			ctx.report.ContractIssues = append(ctx.report.ContractIssues, msg)
			as.Issues = append(as.Issues, msg)
			malformed = true
		}
	}

	if strings.TrimSpace(rec.TaskContractDigest) == "" {
		if isCompleted {
			msg := fmt.Sprintf("%s attempt %d missing task_contract_digest", canon, rec.Attempt)
			ctx.report.ProvenanceIssues = append(ctx.report.ProvenanceIssues, msg)
			as.Issues = append(as.Issues, msg)
			malformed = true
		}
	} else if !IsHexSHA256(rec.TaskContractDigest) {
		msg := fmt.Sprintf("%s attempt %d invalid task_contract_digest %q", canon, rec.Attempt, rec.TaskContractDigest)
		ctx.report.ProvenanceIssues = append(ctx.report.ProvenanceIssues, msg)
		as.Issues = append(as.Issues, msg)
		malformed = true
	} else if !strings.EqualFold(rec.TaskContractDigest, entry.TaskContractDigest) {
		msg := fmt.Sprintf("%s attempt %d task_contract_digest %s does not match grader %s",
			canon, rec.Attempt, rec.TaskContractDigest, entry.TaskContractDigest)
		ctx.report.ContractIssues = append(ctx.report.ContractIssues, msg)
		as.Issues = append(as.Issues, msg)
		malformed = true
	}

	if strings.TrimSpace(rec.InputDigest) == "" {
		if isCompleted {
			msg := fmt.Sprintf("%s attempt %d missing input_digest", canon, rec.Attempt)
			ctx.report.ProvenanceIssues = append(ctx.report.ProvenanceIssues, msg)
			as.Issues = append(as.Issues, msg)
			malformed = true
		}
	} else if !IsHexSHA256(rec.InputDigest) {
		msg := fmt.Sprintf("%s attempt %d invalid input_digest %q", canon, rec.Attempt, rec.InputDigest)
		ctx.report.ProvenanceIssues = append(ctx.report.ProvenanceIssues, msg)
		as.Issues = append(as.Issues, msg)
		malformed = true
	} else if ctx.blindVerified {
		if bItem, ok := ctx.blind.Items[entry.ItemID]; ok && !strings.EqualFold(rec.InputDigest, bItem.InputDigest) {
			msg := fmt.Sprintf("%s attempt %d input_digest %s does not match blind input %s",
				canon, rec.Attempt, rec.InputDigest, bItem.InputDigest)
			ctx.report.ContractIssues = append(ctx.report.ContractIssues, msg)
			as.Issues = append(as.Issues, msg)
			malformed = true
		}
	}

	if validateAttemptRawFile(ctx, canon, rec, isCompleted, as) {
		malformed = true
	}
	return malformed
}

func validateAttemptRawFile(ctx *scoreContext, canon string, rec AttemptRecord, required bool, as *AttemptScore) bool {
	rawPath := strings.TrimSpace(rec.RawResponsePath)
	rawDigest := strings.TrimSpace(rec.RawResponseDigest)
	if rawPath == "" {
		if required {
			msg := fmt.Sprintf("%s attempt %d missing raw_response_path", canon, rec.Attempt)
			ctx.report.ProvenanceIssues = append(ctx.report.ProvenanceIssues, msg)
			as.Issues = append(as.Issues, msg)
			return true
		}
		return false
	}
	cleanRel := filepath.Clean(rawPath)
	cleanSlash := filepath.ToSlash(cleanRel)
	if ctx.reservedPaths[strings.ToLower(cleanSlash)] {
		msg := fmt.Sprintf("%s attempt %d raw_response_path %q must be separate from normalized metadata/results", canon, rec.Attempt, rawPath)
		ctx.report.ContractIssues = append(ctx.report.ContractIssues, msg)
		as.Issues = append(as.Issues, msg)
		return true
	}
	if !ctx.rawDirValid || !pathInside(ctx.rawDir, cleanRel) || cleanRel == ctx.rawDir {
		msg := fmt.Sprintf("%s attempt %d raw_response_path %q must reside inside raw_dir %q", canon, rec.Attempt, rawPath, ctx.rawDir)
		ctx.report.ContractIssues = append(ctx.report.ContractIssues, msg)
		as.Issues = append(as.Issues, msg)
		return true
	}
	fullPath, data, err := readConfinedRegularFile(ctx.opts.RunDir, rawPath)
	if err != nil {
		msg := fmt.Sprintf("%s attempt %d unreadable raw_response_path %q: %v", canon, rec.Attempt, rawPath, err)
		ctx.report.ContractIssues = append(ctx.report.ContractIssues, msg)
		ctx.report.IntegrityIssues = append(ctx.report.IntegrityIssues, msg)
		as.Issues = append(as.Issues, msg)
		return true
	}
	if rawFI, serr := os.Lstat(fullPath); serr == nil {
		for _, resFI := range ctx.reservedInfos {
			if os.SameFile(rawFI, resFI) {
				msg := fmt.Sprintf("%s attempt %d raw_response_path %q resolves to a reserved metadata/results file", canon, rec.Attempt, rawPath)
				ctx.report.ContractIssues = append(ctx.report.ContractIssues, msg)
				as.Issues = append(as.Issues, msg)
				return true
			}
		}
	}
	actualDigest := SHA256Hex(data)
	if rawDigest == "" {
		if required {
			msg := fmt.Sprintf("%s attempt %d missing raw_response_digest", canon, rec.Attempt)
			ctx.report.ProvenanceIssues = append(ctx.report.ProvenanceIssues, msg)
			as.Issues = append(as.Issues, msg)
			return true
		}
		return false
	}
	if !strings.EqualFold(rawDigest, actualDigest) {
		msg := fmt.Sprintf("%s attempt %d raw_response_digest %s does not match file SHA-256 %s",
			canon, rec.Attempt, rawDigest, actualDigest)
		ctx.report.ContractIssues = append(ctx.report.ContractIssues, msg)
		ctx.report.IntegrityIssues = append(ctx.report.IntegrityIssues, msg)
		as.Issues = append(as.Issues, msg)
		return true
	}
	return false
}

func checkAttemptModel(ctx *scoreContext, canon string, rec AttemptRecord, obs *ModelSpec, as *AttemptScore) bool {
	isFailure := rec.Status == AttemptStatusToolFailure || rec.Status == AttemptStatusTimeout
	if obs == nil {
		if isFailure {
			return false
		}
		msg := fmt.Sprintf("%s attempt %d missing observed_model provenance", canon, rec.Attempt)
		ctx.report.ProvenanceIssues = append(ctx.report.ProvenanceIssues, msg)
		as.Issues = append(as.Issues, msg)
		as.ModelMismatch = true
		return true
	}
	if !modelComplete(*obs) {
		msg := fmt.Sprintf("%s attempt %d observed_model requires non-empty family and version", canon, rec.Attempt)
		ctx.report.ProvenanceIssues = append(ctx.report.ProvenanceIssues, msg)
		as.Issues = append(as.Issues, msg)
		as.ModelMismatch = true
		return true
	}
	if modelComplete(ctx.meta.DeclaredModel) && !modelsEqual(ctx.meta.DeclaredModel, *obs) {
		msg := fmt.Sprintf("%s attempt %d observed_model %s does not match declared_model %s",
			canon, rec.Attempt, modelLabel(*obs), modelLabel(ctx.meta.DeclaredModel))
		ctx.report.ProvenanceIssues = append(ctx.report.ProvenanceIssues, msg)
		as.Issues = append(as.Issues, msg)
		as.ModelMismatch = true
		return true
	}
	return false
}

func classifyCompletedAttempt(entry br.GraderReviewEntry, rec AttemptRecord, contractMalformed, modelMismatch bool, as *AttemptScore) {
	if contractMalformed {
		as.Outcome = OutcomeMalformed
		return
	}
	if !isValidRecordedVerdict(rec.Verdict) {
		as.Issues = append(as.Issues, fmt.Sprintf("invalid verdict %q", rec.Verdict))
		as.Outcome = OutcomeMalformed
		return
	}
	if modelMismatch {
		as.Outcome = OutcomeModelMismatch
		return
	}
	if rec.Verdict == VerdictUnknown {
		as.Outcome = OutcomeUnknownVerdict
		return
	}
	if rec.Verdict == entry.ExpectedVerdict {
		as.Outcome = OutcomeCorrectVerdict
		if entry.ExpectedVerdict == br.VerdictAccept && entry.AllowZeroFindings && len(rec.Findings) > 0 {
			as.ControlFlaggedFindings = true
		}
		if entry.ExpectedVerdict == br.VerdictRequestChanges && len(rec.Findings) == 0 {
			as.MissingFindingsOnBlock = true
		}
		return
	}
	as.Outcome = OutcomeWrongVerdict
	if entry.ExpectedVerdict == br.VerdictRequestChanges {
		as.MissedRegression = true
	}
	if entry.ExpectedVerdict == br.VerdictAccept && entry.AllowZeroFindings && rec.Verdict == br.VerdictRequestChanges {
		as.FalseBlockOnControl = true
	}
}

func flagIgnoredJudgment(ctx *scoreContext, canon string, attempt int, outcome string, item *ItemScore, as *AttemptScore) {
	if !ctx.judgments.loaded || !ctx.judgments.valid {
		return
	}
	if _, ok := ctx.judgments.byKey[judgmentKey{canonical: canon, attempt: attempt}]; !ok {
		return
	}
	msg := fmt.Sprintf("rubric judgment for %s attempt %d ignored because attempt outcome is %s", canon, attempt, outcome)
	ctx.report.IntegrityIssues = append(ctx.report.IntegrityIssues, msg)
	if item != nil {
		item.Issues = append(item.Issues, msg)
	}
	if as != nil {
		as.Issues = append(as.Issues, msg)
	}
}

func attachAttemptJudgment(ctx *scoreContext, canon string, rec AttemptRecord, as *AttemptScore) {
	if !ctx.judgments.loaded || !ctx.judgments.valid {
		return
	}
	j, ok := ctx.judgments.byKey[judgmentKey{canonical: canon, attempt: rec.Attempt}]
	if !ok {
		return
	}
	// Never award semantic credit to model-mismatched, malformed, or failed attempts.
	switch as.Outcome {
	case OutcomeCorrectVerdict, OutcomeWrongVerdict, OutcomeUnknownVerdict:
	default:
		msg := fmt.Sprintf("rubric judgment for %s attempt %d ignored because attempt outcome is %s", canon, rec.Attempt, as.Outcome)
		ctx.report.IntegrityIssues = append(ctx.report.IntegrityIssues, msg)
		as.Issues = append(as.Issues, msg)
		return
	}
	if strings.TrimSpace(j.RawResponseDigest) != "" && !strings.EqualFold(j.RawResponseDigest, rec.RawResponseDigest) {
		msg := fmt.Sprintf("judgment for %s attempt %d raw_response_digest %s does not match attempt %s; semantic grade rejected",
			canon, rec.Attempt, j.RawResponseDigest, rec.RawResponseDigest)
		ctx.report.ContractIssues = append(ctx.report.ContractIssues, msg)
		ctx.report.IntegrityIssues = append(ctx.report.IntegrityIssues, msg)
		as.Issues = append(as.Issues, msg)
		return
	}
	cause, _ := normalizeCause(j.Cause)
	quality, _ := normalizeDesignQuality(j.DesignQuality)
	sem := AttemptSemantic{
		Cause:              cause,
		UnsupportedClaims:  toSemanticCount(j.UnsupportedClaims),
		FabricatedEvidence: toSemanticCount(j.FabricatedEvidence),
		DesignQuality:      quality,
		Notes:              j.Notes,
	}
	sem.Graded = cause != SemanticUnknown ||
		sem.UnsupportedClaims.Status == SemanticGraded ||
		sem.FabricatedEvidence.Status == SemanticGraded ||
		quality != SemanticUnknown
	as.Semantic = sem
}

func effectiveObservedModel(attemptObs, runObs *ModelSpec) *ModelSpec {
	if attemptObs != nil {
		cp := *attemptObs
		return &cp
	}
	if runObs != nil {
		cp := *runObs
		return &cp
	}
	return nil
}

func unknownAttemptSemantic() AttemptSemantic {
	return AttemptSemantic{
		Graded:             false,
		Cause:              SemanticUnknown,
		UnsupportedClaims:  SemanticCount{Status: SemanticUnknown},
		FabricatedEvidence: SemanticCount{Status: SemanticUnknown},
		DesignQuality:      SemanticUnknown,
	}
}

func toSemanticCount(v *int) SemanticCount {
	if v == nil {
		return SemanticCount{Status: SemanticUnknown}
	}
	cp := *v
	return SemanticCount{Status: SemanticGraded, Count: &cp}
}

func newEmptySemanticMetrics() SemanticMetrics {
	return SemanticMetrics{
		UnsupportedClaims:  SemanticSummaryCount{Status: SemanticUnknown},
		FabricatedEvidence: SemanticSummaryCount{Status: SemanticUnknown},
	}
}

func addAttemptVerdict(m *VerdictMetrics, as AttemptScore) {
	m.RecordedAttempts++
	switch as.Outcome {
	case OutcomeCorrectVerdict:
		m.ScoredAttempts++
		m.CorrectVerdicts++
		if as.Verdict == br.VerdictInsufficientEvidence {
			m.InsufficientEvidenceTotal++
			m.InsufficientEvidenceExpected++
		}
		if as.ControlFlaggedFindings {
			m.ControlFlaggedWithFindings++
		}
	case OutcomeWrongVerdict:
		m.ScoredAttempts++
		m.WrongVerdicts++
		if as.Verdict == br.VerdictInsufficientEvidence {
			m.InsufficientEvidenceTotal++
			m.InsufficientEvidenceUnexpected++
		}
		if as.MissedRegression {
			m.MissedRegressions++
		}
		if as.FalseBlockOnControl {
			m.FalseBlocksOnControls++
		}
	case OutcomeUnknownVerdict:
		m.UnknownVerdicts++
	case OutcomeToolFailure:
		m.ToolFailures++
	case OutcomeModelMismatch:
		m.ModelMismatches++
	case OutcomeMalformed:
		m.MalformedAttempts++
	}
}

func addAttemptSemantic(m *SemanticMetrics, as AttemptScore) {
	m.TotalAttempts++
	if as.Semantic.Graded {
		m.GradedAttempts++
	} else {
		m.UngradedAttempts++
	}
	switch as.Semantic.Cause {
	case CauseCorrect:
		m.CauseGradedAttempts++
		m.CorrectCauses++
	case CausePartial:
		m.CauseGradedAttempts++
		m.PartialCauses++
	case CauseWrong:
		m.CauseGradedAttempts++
		m.WrongCauses++
		if as.Outcome == OutcomeCorrectVerdict {
			m.CorrectVerdictWrongCause++
		}
	case SemanticNotApplicable:
		m.CauseGradedAttempts++
		m.NotApplicableCauses++
	default:
		m.CauseUnknownAttempts++
	}
	addSummaryCount(&m.UnsupportedClaims, as.Semantic.UnsupportedClaims)
	addSummaryCount(&m.FabricatedEvidence, as.Semantic.FabricatedEvidence)
	switch as.Semantic.DesignQuality {
	case QualityStrong:
		m.DesignQualityGraded++
		m.DesignQuality.Strong++
	case QualityAdequate:
		m.DesignQualityGraded++
		m.DesignQuality.Adequate++
	case QualityWeak:
		m.DesignQualityGraded++
		m.DesignQuality.Weak++
	case SemanticNotApplicable:
		m.DesignQualityGraded++
		m.DesignQuality.NotApplicable++
	default:
		m.DesignQualityUnknown++
		m.DesignQuality.Unknown++
	}
}

func addSummaryCount(dst *SemanticSummaryCount, sc SemanticCount) {
	if sc.Status != SemanticGraded || sc.Count == nil {
		dst.UnknownAttempts++
		return
	}
	dst.GradedAttempts++
	dst.Status = SemanticGraded
	cur := 0
	if dst.Total != nil {
		cur = *dst.Total
	}
	next := cur + *sc.Count
	dst.Total = &next
}

func addVerdictMetrics(dst *VerdictMetrics, src VerdictMetrics) {
	dst.ExpectedAttempts += src.ExpectedAttempts
	dst.RecordedAttempts += src.RecordedAttempts
	dst.ScoredAttempts += src.ScoredAttempts
	dst.CorrectVerdicts += src.CorrectVerdicts
	dst.WrongVerdicts += src.WrongVerdicts
	dst.UnknownVerdicts += src.UnknownVerdicts
	dst.ToolFailures += src.ToolFailures
	dst.ModelMismatches += src.ModelMismatches
	dst.MalformedAttempts += src.MalformedAttempts
	dst.DuplicateSlots += src.DuplicateSlots
	dst.DuplicateRecords += src.DuplicateRecords
	dst.MissingAttempts += src.MissingAttempts
	dst.UnexpectedAttempts += src.UnexpectedAttempts
	dst.RegressionExpectedAttempts += src.RegressionExpectedAttempts
	dst.MissedRegressions += src.MissedRegressions
	dst.ControlExpectedAttempts += src.ControlExpectedAttempts
	dst.FalseBlocksOnControls += src.FalseBlocksOnControls
	dst.ControlFlaggedWithFindings += src.ControlFlaggedWithFindings
	dst.InsufficientEvidenceTotal += src.InsufficientEvidenceTotal
	dst.InsufficientEvidenceExpected += src.InsufficientEvidenceExpected
	dst.InsufficientEvidenceUnexpected += src.InsufficientEvidenceUnexpected
	dst.MultiAttemptItems += src.MultiAttemptItems
	dst.VerdictDisagreementItems += src.VerdictDisagreementItems
	dst.OutcomeDisagreementItems += src.OutcomeDisagreementItems
}

func addSemanticMetrics(dst *SemanticMetrics, src SemanticMetrics) {
	dst.TotalAttempts += src.TotalAttempts
	dst.GradedAttempts += src.GradedAttempts
	dst.UngradedAttempts += src.UngradedAttempts
	dst.CauseGradedAttempts += src.CauseGradedAttempts
	dst.CauseUnknownAttempts += src.CauseUnknownAttempts
	dst.CorrectCauses += src.CorrectCauses
	dst.PartialCauses += src.PartialCauses
	dst.WrongCauses += src.WrongCauses
	dst.NotApplicableCauses += src.NotApplicableCauses
	dst.CorrectVerdictWrongCause += src.CorrectVerdictWrongCause
	mergeSummaryCount(&dst.UnsupportedClaims, src.UnsupportedClaims)
	mergeSummaryCount(&dst.FabricatedEvidence, src.FabricatedEvidence)
	dst.DesignQualityGraded += src.DesignQualityGraded
	dst.DesignQualityUnknown += src.DesignQualityUnknown
	dst.DesignQuality.Strong += src.DesignQuality.Strong
	dst.DesignQuality.Adequate += src.DesignQuality.Adequate
	dst.DesignQuality.Weak += src.DesignQuality.Weak
	dst.DesignQuality.NotApplicable += src.DesignQuality.NotApplicable
	dst.DesignQuality.Unknown += src.DesignQuality.Unknown
}

func mergeSummaryCount(dst *SemanticSummaryCount, src SemanticSummaryCount) {
	dst.UnknownAttempts += src.UnknownAttempts
	if src.Status != SemanticGraded || src.Total == nil {
		return
	}
	dst.GradedAttempts += src.GradedAttempts
	dst.Status = SemanticGraded
	cur := 0
	if dst.Total != nil {
		cur = *dst.Total
	}
	next := cur + *src.Total
	dst.Total = &next
}

func accumulateItemRollups(
	rep *ScoreReport,
	item ItemScore,
	declared ModelSpec,
	skillKey string,
	byModel, bySkill map[string]*GroupSummary,
	byAttempt map[int]*GroupSummary,
	byMode map[string]*GroupSummary,
) {
	addVerdictMetrics(&rep.OverallVerdicts, item.Verdicts)
	addSemanticMetrics(&rep.OverallSemantics, item.Semantics)

	skillBucket := ensureGroup(bySkill, skillKey)
	skillBucket.ItemCount++
	addVerdictMetrics(&skillBucket.Verdicts, item.Verdicts)
	addSemanticMetrics(&skillBucket.Semantics, item.Semantics)

	modeBucket := ensureGroup(byMode, item.InputMode)
	modeBucket.ItemCount++
	addVerdictMetrics(&modeBucket.Verdicts, item.Verdicts)
	addSemanticMetrics(&modeBucket.Semantics, item.Semantics)

	seenModelForItem := map[string]bool{}
	seenDupSlotAttempt := map[int]bool{}
	seenDupSlotModel := map[int]bool{}
	modelSlots := map[string]int{}
	modelVerdicts := map[string]map[string]bool{}
	modelStates := map[string]map[string]bool{}
	for _, as := range item.Attempts {
		if as.Attempt < 1 || as.Attempt > rep.Provenance.ExpectedAttempts {
			continue
		}
		mKey := attemptModelBucketKey(declared, as.ObservedModel, as.ModelMismatch)
		mb := ensureGroup(byModel, mKey)
		if !seenModelForItem[mKey] {
			seenModelForItem[mKey] = true
			mb.ItemCount++
		}
		ab := ensureAttemptGroup(byAttempt, as.Attempt)
		firstModelSlot := !seenDupSlotModel[as.Attempt]
		accumulateAttemptIntoGroup(mb, item, as, firstModelSlot, false)
		seenDupSlotModel[as.Attempt] = true
		if !as.Duplicate || firstModelSlot {
			modelSlots[mKey]++
			if modelVerdicts[mKey] == nil {
				modelVerdicts[mKey] = map[string]bool{}
				modelStates[mKey] = map[string]bool{}
			}
			if as.Outcome == OutcomeCorrectVerdict || as.Outcome == OutcomeWrongVerdict {
				modelVerdicts[mKey][as.Verdict] = true
			}
			modelStates[mKey][as.Outcome+":"+as.Verdict] = true
		}
		accumulateAttemptIntoGroup(ab, item, as, !seenDupSlotAttempt[as.Attempt], true)
		seenDupSlotAttempt[as.Attempt] = true
	}
	for mKey, slots := range modelSlots {
		if slots < 2 {
			continue
		}
		mb := byModel[mKey]
		mb.Verdicts.MultiAttemptItems++
		if len(modelVerdicts[mKey]) > 1 {
			mb.Verdicts.VerdictDisagreementItems++
		}
		if len(modelStates[mKey]) > 1 {
			mb.Verdicts.OutcomeDisagreementItems++
		}
	}
}

func accumulateAttemptIntoGroup(g *GroupSummary, item ItemScore, as AttemptScore, firstInSlot, countItem bool) {
	if as.Duplicate {
		g.Verdicts.RecordedAttempts++
		if firstInSlot {
			if countItem {
				g.ItemCount++
			}
			g.Verdicts.ExpectedAttempts++
			addExpectedRole(&g.Verdicts, item)
			g.Verdicts.DuplicateSlots++
			addAttemptSemantic(&g.Semantics, AttemptScore{Outcome: OutcomeDuplicate, Semantic: unknownAttemptSemantic()})
		} else {
			g.Verdicts.DuplicateRecords++
		}
		return
	}
	if countItem {
		g.ItemCount++
	}
	g.Verdicts.ExpectedAttempts++
	addExpectedRole(&g.Verdicts, item)
	if as.Outcome == OutcomeMissing {
		g.Verdicts.MissingAttempts++
	} else {
		addAttemptVerdict(&g.Verdicts, as)
	}
	addAttemptSemantic(&g.Semantics, as)
}

func addExpectedRole(v *VerdictMetrics, item ItemScore) {
	if item.ExpectedVerdict == br.VerdictRequestChanges {
		v.RegressionExpectedAttempts++
	}
	if item.ExpectedVerdict == br.VerdictAccept && item.AllowZeroFindings {
		v.ControlExpectedAttempts++
	}
}

func attemptModelBucketKey(declared ModelSpec, observed *ModelSpec, mismatch bool) string {
	decl := modelLabel(declared)
	if observed == nil {
		return decl + " (observed:unknown)"
	}
	obs := modelLabel(*observed)
	if mismatch || !modelsEqual(declared, *observed) {
		return fmt.Sprintf("declared:%s != observed:%s", decl, obs)
	}
	return obs
}

func formatSkillKey(rev, digest string) string {
	short := digest
	if len(short) > 12 {
		short = short[:12]
	}
	if strings.TrimSpace(rev) == "" {
		rev = "unnamed"
	}
	if strings.TrimSpace(short) == "" {
		short = "unpinned"
	}
	return fmt.Sprintf("%s (%s)", rev, short)
}

func ensureGroup(m map[string]*GroupSummary, key string) *GroupSummary {
	if g, ok := m[key]; ok {
		return g
	}
	g := &GroupSummary{Key: key, Semantics: newEmptySemanticMetrics()}
	m[key] = g
	return g
}

func ensureAttemptGroup(m map[int]*GroupSummary, attempt int) *GroupSummary {
	if g, ok := m[attempt]; ok {
		return g
	}
	g := &GroupSummary{Key: fmt.Sprintf("attempt-%d", attempt), Semantics: newEmptySemanticMetrics()}
	m[attempt] = g
	return g
}

func finalizeGroupSummaries(m map[string]*GroupSummary) []GroupSummary {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := make([]GroupSummary, 0, len(keys))
	for _, k := range keys {
		out = append(out, *m[k])
	}
	return out
}

func finalizeAttemptSummaries(m map[int]*GroupSummary, expectedAttempts int) []GroupSummary {
	out := make([]GroupSummary, 0, expectedAttempts)
	for a := 1; a <= expectedAttempts; a++ {
		if g, ok := m[a]; ok {
			out = append(out, *g)
		} else {
			out = append(out, GroupSummary{
				Key:       fmt.Sprintf("attempt-%d", a),
				Semantics: newEmptySemanticMetrics(),
			})
		}
	}
	return out
}
