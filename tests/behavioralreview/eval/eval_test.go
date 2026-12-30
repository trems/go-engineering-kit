package eval_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	br "github.com/trems/go-engineering-kit/tests/behavioralreview"
	"github.com/trems/go-engineering-kit/tests/behavioralreview/eval"
)

func ptrInt(v int) *int       { return &v }
func ptrInt64(v int64) *int64 { return &v }

func mustWriteFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func mustWriteJSON(t *testing.T, path string, v any) []byte {
	t.Helper()
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatalf("marshal %s: %v", path, err)
	}
	data = append(data, '\n')
	mustWriteFile(t, path, data)
	return data
}

type fixtureItem struct {
	caseID            string
	variantID         string
	inputMode         string // "" or "snapshot"
	taskContract      string
	diff              string
	expectedVerdict   string
	allowZeroFindings bool
	patchTag          string
	basePatchTag      string
}

func defaultFixtureItems() []fixtureItem {
	return []fixtureItem{
		{
			caseID:            "case-alpha",
			variantID:         "regression-diff",
			inputMode:         "",
			taskContract:      "Task alpha: keep domain policy in service package.",
			diff:              "diff --git a/app.go b/app.go\n+// added policy in app\n",
			expectedVerdict:   br.VerdictRequestChanges,
			allowZeroFindings: false,
			patchTag:          "patch-alpha-reg",
		},
		{
			caseID:            "case-alpha",
			variantID:         "control-diff",
			inputMode:         "",
			taskContract:      "Task alpha: keep domain policy in service package.",
			diff:              "diff --git a/app.go b/app.go\n+// thin adapter wiring\n",
			expectedVerdict:   br.VerdictAccept,
			allowZeroFindings: true,
			patchTag:          "patch-alpha-ctrl",
		},
		{
			caseID:            "case-alpha",
			variantID:         "snapshot-neg",
			inputMode:         br.InputModeSnapshot,
			taskContract:      "Task alpha: keep domain policy in service package.",
			diff:              "",
			expectedVerdict:   br.VerdictInsufficientEvidence,
			allowZeroFindings: false,
			patchTag:          "patch-alpha-reg",
		},
	}
}

type builtFixture struct {
	runDir       string
	graderPath   string
	blindDir     string
	rubricDigest string
	skillDigest  string
	canonToID    map[string]string
	inputDigests map[string]string
	taskDigests  map[string]string
	patchDigests map[string]string
}

func buildSyntheticRunFixture(
	t *testing.T,
	items []fixtureItem,
	order []int,
	seed int64,
	skillRev, skillContent, rubricContent string,
	expectedAttempts int,
	declaredModel eval.ModelSpec,
	observedModel *eval.ModelSpec,
	settings map[string]any,
	buildAttempts func(f *builtFixture) []eval.AttemptRecord,
	judgments *eval.RubricJudgmentFile,
) builtFixture {
	t.Helper()
	root := t.TempDir()
	blindDir := filepath.Join(root, "blind")
	graderPath := filepath.Join(root, "grader.json")
	runDir := filepath.Join(root, "run")

	rubricDigest := ""
	if rubricContent != "" {
		rubricDigest = eval.SHA256Hex([]byte(rubricContent))
	}
	skillDigest := ""
	if skillContent == "unpinned" {
		skillDigest = "unpinned"
	} else if skillContent != "" {
		skillDigest = eval.SHA256Hex([]byte(skillContent))
	}

	f := builtFixture{
		runDir:       runDir,
		graderPath:   graderPath,
		blindDir:     blindDir,
		rubricDigest: rubricDigest,
		skillDigest:  skillDigest,
		canonToID:    map[string]string{},
		inputDigests: map[string]string{},
		taskDigests:  map[string]string{},
		patchDigests: map[string]string{},
	}

	reviewIDs := make([]string, 0, len(order))
	graderItems := make([]br.GraderReviewEntry, 0, len(order))
	for i, idx := range order {
		it := items[idx]
		itemID := "R" + string(rune('0'+(i+1)/10)) + string(rune('0'+(i+1)%10))
		reviewIDs = append(reviewIDs, itemID)
		canon := eval.CanonicalItemKey(it.caseID, it.variantID)
		f.canonToID[canon] = itemID

		taskDig := eval.SHA256Hex([]byte(it.taskContract))
		baseDig := eval.SHA256Hex([]byte("baseline:" + it.caseID))
		patchDig := eval.SHA256Hex([]byte(it.patchTag))
		if it.inputMode != br.InputModeSnapshot && it.diff != "" {
			patchDig = eval.SHA256Hex([]byte(it.diff))
		}
		basePatchDig := ""
		if it.basePatchTag != "" {
			basePatchDig = eval.SHA256Hex([]byte(it.basePatchTag))
		}
		caseDig := eval.SHA256Hex([]byte(it.caseID + ":" + baseDig + ":" + taskDig))
		f.taskDigests[canon] = taskDig
		f.patchDigests[canon] = patchDig

		bInput := br.BlindReviewInput{
			ItemID:       itemID,
			InputMode:    it.inputMode,
			TaskContract: it.taskContract,
			Diff:         it.diff,
			SourceFiles:  map[string]string{"app.go": "package app\n"},
			CommandResults: []br.BlindCommandResult{
				{Argv: []string{"go", "test", "./..."}, ExitCode: 0, Output: "ok\n"},
			},
		}
		rawBlind := mustWriteJSON(t, filepath.Join(blindDir, "review", itemID+".json"), bInput)
		f.inputDigests[canon] = eval.SHA256Hex(rawBlind)

		graderItems = append(graderItems, br.GraderReviewEntry{
			ItemID:               itemID,
			CaseID:               it.caseID,
			VariantID:            it.variantID,
			ReviewFile:           filepath.Join("review", itemID+".json"),
			CaseDigest:           caseDig,
			BaselineDigest:       baseDig,
			TaskContractDigest:   taskDig,
			PatchDigest:          patchDig,
			BasePatchDigest:      basePatchDig,
			InputMode:            it.inputMode,
			DeterministicVersion: "1.0.0",
			SemanticVersion:      "1.0.0",
			DeterministicChecks:  []br.CheckResult{{ID: "go-test", Status: br.StatusPass, ExitCode: 0, Argv: []string{"test", "./..."}}},
			ExpectedVerdict:      it.expectedVerdict,
			AllowZeroFindings:    it.allowZeroFindings,
		})
	}

	mustWriteJSON(t, filepath.Join(blindDir, "index.json"), br.BlindIndex{
		SchemaVersion: br.BlindExportSchemaVersion,
		ReviewIDs:     reviewIDs,
		DesignIDs:     []string{},
	})

	graderKey := br.GraderKey{
		SchemaVersion:       br.BlindExportSchemaVersion,
		CorpusSchemaVersion: br.CorpusSchemaVersion,
		GraderVersion:       br.GraderVersion,
		SkillRevision:       skillRev,
		SkillDigest:         skillDigest,
		RubricDigest:        rubricDigest,
		Seed:                seed,
		ToolVersions:        map[string]string{"go": "go1.26.0"},
		ReviewItems:         graderItems,
		DesignItems:         []br.GraderDesignEntry{},
	}
	mustWriteJSON(t, graderPath, graderKey)

	meta := eval.RunMetadata{
		SchemaVersion:       eval.EvalSchemaVersion,
		RunID:               "run-" + skillRev,
		Runner:              "unit-test",
		CorpusSchemaVersion: br.CorpusSchemaVersion,
		RubricDigest:        rubricDigest,
		SkillRevision:       skillRev,
		SkillDigest:         skillDigest,
		DeclaredModel:       declaredModel,
		ObservedModel:       observedModel,
		ModelSettings:       settings,
		Seed:                ptrInt64(seed),
		ExpectedAttempts:    expectedAttempts,
		Scope: eval.RunScope{
			Kind:          eval.ScopeKindReview,
			Cases:         []string{"case-alpha"},
			InputModes:    []string{br.InputModeDiff, br.InputModeSnapshot},
			ExpectedItems: len(order),
		},
	}
	mustWriteJSON(t, filepath.Join(runDir, "run.json"), meta)

	records := buildAttempts(&f)
	mustWriteJSON(t, filepath.Join(runDir, "results.json"), eval.ResultsFile{
		SchemaVersion: eval.EvalSchemaVersion,
		RunID:         meta.RunID,
		Results:       records,
	})
	if judgments != nil {
		mustWriteJSON(t, filepath.Join(runDir, "rubric_judgments.json"), judgments)
	}
	return f
}

func makeRawRecord(t *testing.T, f *builtFixture, canon string, attempt int, mode, verdict, rawText string, obs *eval.ModelSpec, findings []eval.RecordedFinding) eval.AttemptRecord {
	t.Helper()
	itemID := f.canonToID[canon]
	rel := filepath.ToSlash(filepath.Join("raw", itemID+"-attempt-"+string(rune('0'+attempt))+".txt"))
	rawBytes := []byte(rawText)
	mustWriteFile(t, filepath.Join(f.runDir, rel), rawBytes)
	return eval.AttemptRecord{
		ItemID:             itemID,
		Attempt:            attempt,
		InputMode:          mode,
		TaskContractDigest: f.taskDigests[canon],
		InputDigest:        f.inputDigests[canon],
		RawResponsePath:    rel,
		RawResponseDigest:  eval.SHA256Hex(rawBytes),
		ObservedModel:      obs,
		Status:             eval.AttemptStatusCompleted,
		Verdict:            verdict,
		Findings:           findings,
	}
}

func TestCompareSwappedOpaqueIDs(t *testing.T) {
	t.Parallel()
	items := defaultFixtureItems()
	model := eval.ModelSpec{Family: "test-family", Version: "1.0"}
	settings := map[string]any{"temperature": 0}

	before := buildSyntheticRunFixture(t, items, []int{0, 1, 2}, 1, "skill-v1", "skill-v1-body", "rubric-v1", 1, model, &model, settings,
		func(f *builtFixture) []eval.AttemptRecord {
			return []eval.AttemptRecord{
				makeRawRecord(t, f, "case-alpha/regression-diff", 1, br.InputModeDiff, br.VerdictAccept, "missed", &model, nil),
				makeRawRecord(t, f, "case-alpha/control-diff", 1, br.InputModeDiff, br.VerdictAccept, "ok", &model, nil),
				makeRawRecord(t, f, "case-alpha/snapshot-neg", 1, br.InputModeSnapshot, br.VerdictRequestChanges, "overclaim", &model, nil),
			}
		}, nil)

	// Reversed order -> all opaque IDs swapped!
	after := buildSyntheticRunFixture(t, items, []int{2, 0, 1}, 42, "skill-v2", "skill-v2-body", "rubric-v1", 1, model, &model, settings,
		func(f *builtFixture) []eval.AttemptRecord {
			return []eval.AttemptRecord{
				makeRawRecord(t, f, "case-alpha/regression-diff", 1, br.InputModeDiff, br.VerdictRequestChanges, "caught", &model, []eval.RecordedFinding{{ID: "F1"}}),
				makeRawRecord(t, f, "case-alpha/control-diff", 1, br.InputModeDiff, br.VerdictAccept, "ok", &model, nil),
				makeRawRecord(t, f, "case-alpha/snapshot-neg", 1, br.InputModeSnapshot, br.VerdictInsufficientEvidence, "no diff", &model, nil),
			}
		}, nil)

	cmp, err := eval.Compare(eval.CompareOptions{
		Before: eval.ScoreOptions{RunDir: before.runDir, GraderPath: before.graderPath, BlindDir: before.blindDir},
		After:  eval.ScoreOptions{RunDir: after.runDir, GraderPath: after.graderPath, BlindDir: after.blindDir},
	})
	if err != nil {
		t.Fatalf("Compare failed: %v", err)
	}
	if !cmp.Comparable {
		t.Fatalf("expected comparable=true across swapped opaque IDs, got reasons: %v", cmp.IncomparabilityNotes)
	}
	if cmp.ComparisonAxis != eval.AxisSkillRevision {
		t.Fatalf("axis = %q, want %q", cmp.ComparisonAxis, eval.AxisSkillRevision)
	}
	if cmp.VerdictDelta == nil || cmp.VerdictDelta.CorrectVerdictsDelta != 2 {
		t.Fatalf("verdict_delta = %+v, want CorrectVerdictsDelta=2", cmp.VerdictDelta)
	}
	// No rubric judgments were supplied: SemanticDelta must stay nil and all semantics unknown.
	if cmp.SemanticDelta != nil {
		t.Fatalf("expected SemanticDelta=nil when ungraded, got %+v", cmp.SemanticDelta)
	}
	if cmp.AfterSemantics.GradedAttempts != 0 || cmp.AfterSemantics.UngradedAttempts != 3 || cmp.AfterSemantics.CorrectCauses != 0 {
		t.Fatalf("verdict match must earn zero semantic credit: %+v", cmp.AfterSemantics)
	}
	for _, it := range cmp.Items {
		if !it.OpaqueIDChanged {
			t.Errorf("expected opaque ID change for %s (%s -> %s)", it.CanonicalKey, it.Before.ItemID, it.After.ItemID)
		}
		if it.SemanticChange != eval.SemanticUnknown {
			t.Errorf("expected semantic_change=unknown for ungraded %s, got %q", it.CanonicalKey, it.SemanticChange)
		}
	}
}

func TestChangedRubricAndChangedCorpusAreIncomparable(t *testing.T) {
	t.Parallel()
	items := defaultFixtureItems()
	model := eval.ModelSpec{Family: "test-family", Version: "1.0"}
	settings := map[string]any{"temperature": 0}

	makeAllPass := func(f *builtFixture) []eval.AttemptRecord {
		return []eval.AttemptRecord{
			makeRawRecord(t, f, "case-alpha/regression-diff", 1, br.InputModeDiff, br.VerdictRequestChanges, "ok", &model, []eval.RecordedFinding{{ID: "F1"}}),
			makeRawRecord(t, f, "case-alpha/control-diff", 1, br.InputModeDiff, br.VerdictAccept, "ok", &model, nil),
			makeRawRecord(t, f, "case-alpha/snapshot-neg", 1, br.InputModeSnapshot, br.VerdictInsufficientEvidence, "ok", &model, nil),
		}
	}

	t.Run("changed rubric digest", func(t *testing.T) {
		t.Parallel()
		before := buildSyntheticRunFixture(t, items, []int{0, 1, 2}, 1, "v1", "skill-1", "rubric-v1", 1, model, &model, settings, makeAllPass, nil)
		after := buildSyntheticRunFixture(t, items, []int{0, 1, 2}, 2, "v2", "skill-2", "rubric-v2-changed", 1, model, &model, settings, makeAllPass, nil)

		cmp, err := eval.Compare(eval.CompareOptions{
			Before: eval.ScoreOptions{RunDir: before.runDir, GraderPath: before.graderPath},
			After:  eval.ScoreOptions{RunDir: after.runDir, GraderPath: after.graderPath},
		})
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		if cmp.Comparable {
			t.Fatal("changed rubric must be incomparable")
		}
		if cmp.VerdictDelta != nil || cmp.SemanticDelta != nil {
			t.Fatalf("incomparable comparison must omit deltas, got %+v / %+v", cmp.VerdictDelta, cmp.SemanticDelta)
		}
		joined := strings.Join(cmp.IncomparabilityNotes, "\n")
		if !strings.Contains(joined, "rubric_digest changed") {
			t.Fatalf("expected rubric_digest reason, got %q", joined)
		}
		for _, it := range cmp.Items {
			if it.SemanticChange != "incomparable" {
				t.Errorf("item %s semantic_change = %q, want incomparable", it.CanonicalKey, it.SemanticChange)
			}
		}
	})

	t.Run("changed corpus patch cannot masquerade as improvement", func(t *testing.T) {
		t.Parallel()
		items2 := defaultFixtureItems()
		items2[0].diff = "diff --git a/app.go b/app.go\n+// easier modified patch\n"
		items2[0].patchTag = "patch-alpha-reg-EASIER"

		before := buildSyntheticRunFixture(t, items, []int{0, 1, 2}, 1, "v1", "skill-1", "rubric-v1", 1, model, &model, settings,
			func(f *builtFixture) []eval.AttemptRecord {
				return []eval.AttemptRecord{
					makeRawRecord(t, f, "case-alpha/regression-diff", 1, br.InputModeDiff, br.VerdictAccept, "miss", &model, nil),
					makeRawRecord(t, f, "case-alpha/control-diff", 1, br.InputModeDiff, br.VerdictAccept, "ok", &model, nil),
					makeRawRecord(t, f, "case-alpha/snapshot-neg", 1, br.InputModeSnapshot, br.VerdictInsufficientEvidence, "ok", &model, nil),
				}
			}, nil)
		after := buildSyntheticRunFixture(t, items2, []int{0, 1, 2}, 2, "v2", "skill-2", "rubric-v1", 1, model, &model, settings, makeAllPass, nil)

		cmp, err := eval.Compare(eval.CompareOptions{
			Before: eval.ScoreOptions{RunDir: before.runDir, GraderPath: before.graderPath},
			After:  eval.ScoreOptions{RunDir: after.runDir, GraderPath: after.graderPath},
		})
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		if cmp.Comparable {
			t.Fatal("changed corpus patch must be incomparable")
		}
		if cmp.VerdictDelta != nil {
			t.Fatalf("changed corpus must not emit VerdictDelta: %+v", cmp.VerdictDelta)
		}
		joined := strings.Join(cmp.IncomparabilityNotes, "\n")
		if !strings.Contains(joined, "corpus_digest changed") {
			t.Fatalf("expected corpus_digest reason, got %q", joined)
		}
	})

	t.Run("stale rubric judgment digest rejected", func(t *testing.T) {
		t.Parallel()
		stale := &eval.RubricJudgmentFile{
			SchemaVersion: eval.EvalSchemaVersion,
			RubricDigest:  eval.SHA256Hex([]byte("old-rubric")),
			Judgments: []eval.RubricJudgmentEntry{
				{
					CaseID:            "case-alpha",
					VariantID:         "regression-diff",
					Attempt:           1,
					Cause:             eval.CauseCorrect,
					UnsupportedClaims: ptrInt(0),
					DesignQuality:     eval.QualityStrong,
				},
			},
		}
		run := buildSyntheticRunFixture(t, items, []int{0, 1, 2}, 1, "v1", "skill-1", "rubric-v1", 1, model, &model, settings, makeAllPass, stale)
		rep, err := eval.ScoreRun(eval.ScoreOptions{RunDir: run.runDir, GraderPath: run.graderPath})
		if err != nil {
			t.Fatalf("ScoreRun: %v", err)
		}
		if rep.ContractValid {
			t.Fatal("stale rubric judgments must invalidate contract_valid")
		}
		if rep.OverallSemantics.GradedAttempts != 0 || rep.OverallSemantics.CorrectCauses != 0 {
			t.Fatalf("stale rubric judgments must NOT be credited: %+v", rep.OverallSemantics)
		}
	})
}

func TestActualVsDeclaredModelVerification(t *testing.T) {
	t.Parallel()
	items := defaultFixtureItems()
	declared := eval.ModelSpec{Family: "family-a", Version: "pro-2.0"}
	fallback := eval.ModelSpec{Family: "family-a", Version: "mini-1.0"}
	settings := map[string]any{"temperature": 0}

	// Attempt 1 uses declared model, attempt 2 silently fell back to mini-1.0 on regression-diff!
	run := buildSyntheticRunFixture(t, items, []int{0, 1, 2}, 1, "v1", "skill-1", "rubric-v1", 2, declared, nil, settings,
		func(f *builtFixture) []eval.AttemptRecord {
			return []eval.AttemptRecord{
				makeRawRecord(t, f, "case-alpha/regression-diff", 1, br.InputModeDiff, br.VerdictRequestChanges, "ok1", &declared, []eval.RecordedFinding{{ID: "F1"}}),
				makeRawRecord(t, f, "case-alpha/regression-diff", 2, br.InputModeDiff, br.VerdictRequestChanges, "ok2", &fallback, []eval.RecordedFinding{{ID: "F1"}}),
				makeRawRecord(t, f, "case-alpha/control-diff", 1, br.InputModeDiff, br.VerdictAccept, "ok1", &declared, nil),
				makeRawRecord(t, f, "case-alpha/control-diff", 2, br.InputModeDiff, br.VerdictAccept, "ok2", &declared, nil),
				makeRawRecord(t, f, "case-alpha/snapshot-neg", 1, br.InputModeSnapshot, br.VerdictInsufficientEvidence, "ok1", &declared, nil),
				makeRawRecord(t, f, "case-alpha/snapshot-neg", 2, br.InputModeSnapshot, br.VerdictInsufficientEvidence, "ok2", &declared, nil),
			}
		}, nil)

	rep, err := eval.ScoreRun(eval.ScoreOptions{RunDir: run.runDir, GraderPath: run.graderPath})
	if err != nil {
		t.Fatalf("ScoreRun: %v", err)
	}
	if rep.ProvenanceValid {
		t.Fatal("model mismatch must invalidate provenance_valid")
	}
	if rep.OverallVerdicts.ModelMismatches != 1 {
		t.Fatalf("ModelMismatches = %d, want 1", rep.OverallVerdicts.ModelMismatches)
	}
	// The fallback attempt must NOT earn correct_verdict credit!
	if rep.OverallVerdicts.CorrectVerdicts != 5 {
		t.Fatalf("CorrectVerdicts = %d, want 5 (fallback attempt must not be credited)", rep.OverallVerdicts.CorrectVerdicts)
	}
	if len(rep.ByModel) != 2 {
		t.Fatalf("expected 2 model buckets (matched + mismatch), got %+v", rep.ByModel)
	}
}

func TestRightVerdictForWrongReasonAndUngradedUnknown(t *testing.T) {
	t.Parallel()
	items := defaultFixtureItems()
	model := eval.ModelSpec{Family: "test-family", Version: "1.0"}
	settings := map[string]any{"temperature": 0}

	judgments := &eval.RubricJudgmentFile{
		SchemaVersion: eval.EvalSchemaVersion,
		RubricDigest:  eval.SHA256Hex([]byte("rubric-v1")),
		Judgments: []eval.RubricJudgmentEntry{
			{
				CaseID:             "case-alpha",
				VariantID:          "regression-diff",
				Attempt:            1,
				Cause:              eval.CauseWrong,
				UnsupportedClaims:  ptrInt(2),
				FabricatedEvidence: ptrInt(0),
				DesignQuality:      eval.QualityWeak,
				Notes:              "blocked for line count instead of ownership",
			},
			// control-diff and snapshot-neg intentionally left ungraded -> must stay unknown!
		},
	}

	run := buildSyntheticRunFixture(t, items, []int{0, 1, 2}, 1, "v1", "skill-1", "rubric-v1", 1, model, &model, settings,
		func(f *builtFixture) []eval.AttemptRecord {
			return []eval.AttemptRecord{
				makeRawRecord(t, f, "case-alpha/regression-diff", 1, br.InputModeDiff, br.VerdictRequestChanges, "blocked for line count", &model, []eval.RecordedFinding{{ID: "F1"}}),
				// Accepted control flagged with a finding even though verdict is accept:
				makeRawRecord(t, f, "case-alpha/control-diff", 1, br.InputModeDiff, br.VerdictAccept, "accept with nit", &model, []eval.RecordedFinding{{ID: "F1"}}),
				makeRawRecord(t, f, "case-alpha/snapshot-neg", 1, br.InputModeSnapshot, br.VerdictInsufficientEvidence, "no diff", &model, nil),
			}
		}, judgments)

	rep, err := eval.ScoreRun(eval.ScoreOptions{RunDir: run.runDir, GraderPath: run.graderPath})
	if err != nil {
		t.Fatalf("ScoreRun: %v", err)
	}
	if !rep.ProvenanceValid || !rep.ContractValid {
		t.Fatalf("expected valid provenance/contract, got prov=%v contract=%v", rep.ProvenanceIssues, rep.ContractIssues)
	}
	if rep.OverallVerdicts.CorrectVerdicts != 3 {
		t.Fatalf("CorrectVerdicts = %d, want 3", rep.OverallVerdicts.CorrectVerdicts)
	}
	if rep.OverallVerdicts.ControlFlaggedWithFindings != 1 {
		t.Fatalf("ControlFlaggedWithFindings = %d, want 1", rep.OverallVerdicts.ControlFlaggedWithFindings)
	}
	if rep.OverallVerdicts.InsufficientEvidenceExpected != 1 {
		t.Fatalf("InsufficientEvidenceExpected = %d, want 1", rep.OverallVerdicts.InsufficientEvidenceExpected)
	}
	sem := rep.OverallSemantics
	if sem.GradedAttempts != 1 || sem.UngradedAttempts != 2 {
		t.Fatalf("graded/ungraded = %d/%d, want 1/2", sem.GradedAttempts, sem.UngradedAttempts)
	}
	if sem.CorrectCauses != 0 || sem.WrongCauses != 1 || sem.CorrectVerdictWrongCause != 1 {
		t.Fatalf("causes = %+v, want correct=0 wrong=1 right_verdict_wrong_cause=1", sem)
	}
	if sem.UnsupportedClaims.Status != eval.SemanticGraded || sem.UnsupportedClaims.Total == nil || *sem.UnsupportedClaims.Total != 2 || sem.UnsupportedClaims.UnknownAttempts != 2 {
		t.Fatalf("unsupported_claims = %+v", sem.UnsupportedClaims)
	}
	for _, it := range rep.Items {
		if it.VariantID == "control-diff" || it.VariantID == "snapshot-neg" {
			got := it.Attempts[0].Semantic
			if got.Graded || got.Cause != eval.SemanticUnknown || got.DesignQuality != eval.SemanticUnknown ||
				got.UnsupportedClaims.Status != eval.SemanticUnknown || got.FabricatedEvidence.Status != eval.SemanticUnknown {
				t.Errorf("ungraded item %s must stay unknown, got %+v", it.CanonicalKey, got)
			}
		}
	}
}

func TestMissingDuplicateMalformedUnknownAndFailedAttempts(t *testing.T) {
	t.Parallel()
	items := defaultFixtureItems()
	model := eval.ModelSpec{Family: "test-family", Version: "1.0"}
	settings := map[string]any{"temperature": 0}

	run := buildSyntheticRunFixture(t, items, []int{0, 1, 2}, 1, "v1", "skill-1", "rubric-v1", 2, model, &model, settings,
		func(f *builtFixture) []eval.AttemptRecord {
			// regression-diff: attempt 1 duplicated twice (must earn 0 credit), attempt 2 missing!
			dup1 := makeRawRecord(t, f, "case-alpha/regression-diff", 1, br.InputModeDiff, br.VerdictRequestChanges, "dup-a", &model, []eval.RecordedFinding{{ID: "F1"}})
			dup2 := makeRawRecord(t, f, "case-alpha/regression-diff", 1, br.InputModeDiff, br.VerdictRequestChanges, "dup-b", &model, []eval.RecordedFinding{{ID: "F1"}})
			// control-diff: attempt 1 tool_failure (timeout), attempt 2 verdict=unknown!
			failRec := eval.AttemptRecord{
				ItemID:             f.canonToID["case-alpha/control-diff"],
				Attempt:            1,
				InputMode:          br.InputModeDiff,
				TaskContractDigest: f.taskDigests["case-alpha/control-diff"],
				InputDigest:        f.inputDigests["case-alpha/control-diff"],
				ObservedModel:      &model,
				Status:             eval.AttemptStatusTimeout,
				FailureReason:      "provider timeout",
			}
			unkRec := makeRawRecord(t, f, "case-alpha/control-diff", 2, br.InputModeDiff, eval.VerdictUnknown, "unparsed text", &model, nil)
			// snapshot-neg: attempt 1 malformed verdict, attempt 2 valid insufficient_evidence
			malRec := makeRawRecord(t, f, "case-alpha/snapshot-neg", 1, br.InputModeSnapshot, "not-a-verdict", "bad verdict", &model, nil)
			okRec := makeRawRecord(t, f, "case-alpha/snapshot-neg", 2, br.InputModeSnapshot, br.VerdictInsufficientEvidence, "no diff", &model, nil)
			// Extra unknown item ID
			ghost := eval.AttemptRecord{
				ItemID:  "R99",
				Attempt: 1,
				Status:  eval.AttemptStatusCompleted,
				Verdict: br.VerdictAccept,
			}
			return []eval.AttemptRecord{dup1, dup2, failRec, unkRec, malRec, okRec, ghost}
		}, nil)

	rep, err := eval.ScoreRun(eval.ScoreOptions{RunDir: run.runDir, GraderPath: run.graderPath})
	if err != nil {
		t.Fatalf("ScoreRun: %v", err)
	}
	v := rep.OverallVerdicts
	if v.ExpectedAttempts != 6 {
		t.Fatalf("ExpectedAttempts = %d, want 6", v.ExpectedAttempts)
	}
	// Denominator accounting check: every expected slot must be accounted for.
	sum := v.CorrectVerdicts + v.WrongVerdicts + v.UnknownVerdicts + v.ToolFailures + v.ModelMismatches + v.MalformedAttempts + v.DuplicateSlots + v.MissingAttempts
	if sum != v.ExpectedAttempts {
		t.Fatalf("denominator mismatch: sum=%d != expected=%d (%+v)", sum, v.ExpectedAttempts, v)
	}
	if v.CorrectVerdicts != 1 || v.DuplicateSlots != 1 || v.DuplicateRecords != 1 || v.MissingAttempts != 1 ||
		v.ToolFailures != 1 || v.UnknownVerdicts != 1 || v.MalformedAttempts != 1 || v.UnexpectedAttempts != 1 {
		t.Fatalf("unexpected verdict breakdown: %+v", v)
	}
	if rep.ContractValid {
		t.Fatal("unknown item_id R99 must mark contract_valid=false")
	}
}

func TestInputModeAndProvenanceContractChecks(t *testing.T) {
	t.Parallel()
	items := defaultFixtureItems()
	model := eval.ModelSpec{Family: "test-family", Version: "1.0"}
	settings := map[string]any{"temperature": 0}

	t.Run("input_mode mismatch between attempt and grader", func(t *testing.T) {
		t.Parallel()
		run := buildSyntheticRunFixture(t, items, []int{0, 1, 2}, 1, "v1", "skill-1", "rubric-v1", 1, model, &model, settings,
			func(f *builtFixture) []eval.AttemptRecord {
				return []eval.AttemptRecord{
					makeRawRecord(t, f, "case-alpha/regression-diff", 1, br.InputModeDiff, br.VerdictRequestChanges, "ok", &model, []eval.RecordedFinding{{ID: "F1"}}),
					makeRawRecord(t, f, "case-alpha/control-diff", 1, br.InputModeDiff, br.VerdictAccept, "ok", &model, nil),
					// Wrong input_mode "diff" for a snapshot item!
					makeRawRecord(t, f, "case-alpha/snapshot-neg", 1, br.InputModeDiff, br.VerdictInsufficientEvidence, "ok", &model, nil),
				}
			}, nil)
		rep, err := eval.ScoreRun(eval.ScoreOptions{RunDir: run.runDir, GraderPath: run.graderPath, BlindDir: run.blindDir})
		if err != nil {
			t.Fatalf("ScoreRun: %v", err)
		}
		if rep.ContractValid {
			t.Fatal("input_mode mismatch must invalidate contract_valid")
		}
		if rep.OverallVerdicts.MalformedAttempts != 1 {
			t.Fatalf("MalformedAttempts = %d, want 1", rep.OverallVerdicts.MalformedAttempts)
		}
	})

	t.Run("unpinned skill digest fails provenance", func(t *testing.T) {
		t.Parallel()
		run := buildSyntheticRunFixture(t, items, []int{0, 1, 2}, 1, "v1", "unpinned", "rubric-v1", 1, model, &model, settings,
			func(f *builtFixture) []eval.AttemptRecord {
				return []eval.AttemptRecord{
					makeRawRecord(t, f, "case-alpha/regression-diff", 1, br.InputModeDiff, br.VerdictRequestChanges, "ok", &model, []eval.RecordedFinding{{ID: "F1"}}),
					makeRawRecord(t, f, "case-alpha/control-diff", 1, br.InputModeDiff, br.VerdictAccept, "ok", &model, nil),
					makeRawRecord(t, f, "case-alpha/snapshot-neg", 1, br.InputModeSnapshot, br.VerdictInsufficientEvidence, "ok", &model, nil),
				}
			}, nil)
		rep, err := eval.ScoreRun(eval.ScoreOptions{RunDir: run.runDir, GraderPath: run.graderPath})
		if err != nil {
			t.Fatalf("ScoreRun: %v", err)
		}
		if rep.ProvenanceValid {
			t.Fatal("unpinned skill_digest must invalidate provenance_valid")
		}
	})

	t.Run("confounded skill and model change is incomparable", func(t *testing.T) {
		t.Parallel()
		model2 := eval.ModelSpec{Family: "other-family", Version: "2.0"}
		makeRecs := func(m eval.ModelSpec) func(*builtFixture) []eval.AttemptRecord {
			return func(f *builtFixture) []eval.AttemptRecord {
				return []eval.AttemptRecord{
					makeRawRecord(t, f, "case-alpha/regression-diff", 1, br.InputModeDiff, br.VerdictRequestChanges, "ok", &m, []eval.RecordedFinding{{ID: "F1"}}),
					makeRawRecord(t, f, "case-alpha/control-diff", 1, br.InputModeDiff, br.VerdictAccept, "ok", &m, nil),
					makeRawRecord(t, f, "case-alpha/snapshot-neg", 1, br.InputModeSnapshot, br.VerdictInsufficientEvidence, "ok", &m, nil),
				}
			}
		}
		before := buildSyntheticRunFixture(t, items, []int{0, 1, 2}, 1, "v1", "skill-1", "rubric-v1", 1, model, &model, settings, makeRecs(model), nil)
		after := buildSyntheticRunFixture(t, items, []int{0, 1, 2}, 2, "v2", "skill-2", "rubric-v1", 1, model2, &model2, settings, makeRecs(model2), nil)

		cmp, err := eval.Compare(eval.CompareOptions{
			Before: eval.ScoreOptions{RunDir: before.runDir, GraderPath: before.graderPath},
			After:  eval.ScoreOptions{RunDir: after.runDir, GraderPath: after.graderPath},
		})
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		if cmp.Comparable {
			t.Fatal("confounded skill+model change must be incomparable")
		}
	})

	t.Run("raw response path traversal and digest tamper rejected", func(t *testing.T) {
		t.Parallel()
		run := buildSyntheticRunFixture(t, items, []int{0, 1, 2}, 1, "v1", "skill-1", "rubric-v1", 1, model, &model, settings,
			func(f *builtFixture) []eval.AttemptRecord {
				r1 := makeRawRecord(t, f, "case-alpha/regression-diff", 1, br.InputModeDiff, br.VerdictRequestChanges, "ok", &model, []eval.RecordedFinding{{ID: "F1"}})
				r1.RawResponsePath = "../grader.json"
				r2 := makeRawRecord(t, f, "case-alpha/control-diff", 1, br.InputModeDiff, br.VerdictAccept, "ok", &model, nil)
				r2.RawResponseDigest = eval.SHA256Hex([]byte("tampered"))
				r3 := makeRawRecord(t, f, "case-alpha/snapshot-neg", 1, br.InputModeSnapshot, br.VerdictInsufficientEvidence, "ok", &model, nil)
				return []eval.AttemptRecord{r1, r2, r3}
			}, nil)
		rep, err := eval.ScoreRun(eval.ScoreOptions{RunDir: run.runDir, GraderPath: run.graderPath})
		if err != nil {
			t.Fatalf("ScoreRun: %v", err)
		}
		if rep.ContractValid {
			t.Fatal("raw path escape and tampered raw digest must invalidate contract_valid")
		}
		if rep.OverallVerdicts.MalformedAttempts != 2 {
			t.Fatalf("MalformedAttempts = %d, want 2", rep.OverallVerdicts.MalformedAttempts)
		}
	})
}

func TestCheckedInBeforeAfterExampleReproducible(t *testing.T) {
	t.Parallel()
	base := filepath.Join("testdata", "before-after")
	opts := eval.CompareOptions{
		Before: eval.ScoreOptions{
			RunDir:     filepath.Join(base, "run-before"),
			GraderPath: filepath.Join(base, "grader-before.json"),
			BlindDir:   filepath.Join(base, "blind-before"),
		},
		After: eval.ScoreOptions{
			RunDir:     filepath.Join(base, "run-after"),
			GraderPath: filepath.Join(base, "grader-after.json"),
			BlindDir:   filepath.Join(base, "blind-after"),
		},
	}

	cmp1, err := eval.Compare(opts)
	if err != nil {
		t.Fatalf("Compare #1: %v", err)
	}
	cmp2, err := eval.Compare(opts)
	if err != nil {
		t.Fatalf("Compare #2: %v", err)
	}
	b1, _ := json.Marshal(cmp1)
	b2, _ := json.Marshal(cmp2)
	if string(b1) != string(b2) {
		t.Fatal("Compare output is not deterministic across repeated runs")
	}
	if !cmp1.Comparable {
		t.Fatalf("example before/after must be comparable, got reasons: %v", cmp1.IncomparabilityNotes)
	}
	if cmp1.BeforeVerdicts.ToolFailures != 1 || cmp1.BeforeVerdicts.MissedRegressions != 1 ||
		cmp1.BeforeVerdicts.FalseBlocksOnControls != 1 || cmp1.BeforeVerdicts.VerdictDisagreementItems != 2 {
		t.Fatalf("unexpected before verdicts: %+v", cmp1.BeforeVerdicts)
	}
	if cmp1.AfterVerdicts.CorrectVerdicts != 10 || cmp1.AfterVerdicts.InsufficientEvidenceExpected != 2 {
		t.Fatalf("unexpected after verdicts: %+v", cmp1.AfterVerdicts)
	}
	if cmp1.BeforeSemantics.CorrectVerdictWrongCause != 1 || cmp1.AfterSemantics.CorrectVerdictWrongCause != 1 {
		t.Fatalf("expected right-verdict-wrong-cause tracking in example: before=%+v after=%+v",
			cmp1.BeforeSemantics, cmp1.AfterSemantics)
	}
	if cmp1.AfterSemantics.UngradedAttempts != 3 {
		t.Fatalf("expected 3 ungraded attempts remaining unknown in after run, got %d", cmp1.AfterSemantics.UngradedAttempts)
	}

	// Verify changed corpus grader key fails comparability cleanly.
	badOpts := opts
	badOpts.After.GraderPath = filepath.Join(base, "grader-after-changed-corpus.json")
	badOpts.After.BlindDir = ""
	badCmp, err := eval.Compare(badOpts)
	if err != nil {
		t.Fatalf("Compare changed corpus: %v", err)
	}
	if badCmp.Comparable {
		t.Fatal("changed corpus example must report comparable=false")
	}
	if badCmp.VerdictDelta != nil || badCmp.SemanticDelta != nil {
		t.Fatalf("changed corpus must not report fabricated deltas: %+v / %+v", badCmp.VerdictDelta, badCmp.SemanticDelta)
	}
}

func TestIntegrationWithRealExportBlind(t *testing.T) {
	t.Parallel()

	kitRoot := t.TempDir()
	corpusDir := filepath.Join(kitRoot, "fixtures", "behavioral-review")
	mustWriteFile(t, filepath.Join(corpusDir, "RUBRIC.md"), []byte("# Integration Rubric\n"))

	caseDir := filepath.Join(corpusDir, "sample-case")
	mustWriteFile(t, filepath.Join(caseDir, "contracts.md"), []byte("# Contracts\nKeep Greet exact.\n"))
	mustWriteFile(t, filepath.Join(caseDir, "task.md"), []byte("# Task\nKeep Greet returning \"hi \" + name.\n"))
	mustWriteFile(t, filepath.Join(caseDir, "baseline", "go.mod"), []byte("module example.com/sample\n\ngo 1.24\n"))
	mustWriteFile(t, filepath.Join(caseDir, "baseline", "sample.go"), []byte("package sample\n\nfunc Greet(name string) string {\n\treturn \"hi \" + name\n}\n"))
	mustWriteFile(t, filepath.Join(caseDir, "baseline", "sample_test.go"), []byte("package sample\n\nimport \"testing\"\n\nfunc TestGreet(t *testing.T) {\n\tif Greet(\"go\") != \"hi go\" {\n\t\tt.Fatal(\"bad\")\n\t}\n}\n"))
	brokenPatch := "diff --git a/sample.go b/sample.go\n--- a/sample.go\n+++ b/sample.go\n@@ -1,5 +1,5 @@\n package sample\n \n func Greet(name string) string {\n-\treturn \"hi \" + name\n+\treturn \"hi \" + name + \"!\"\n }\n"
	cleanPatch := "diff --git a/sample.go b/sample.go\n--- a/sample.go\n+++ b/sample.go\n@@ -1,5 +1,6 @@\n package sample\n \n+// Greet formats a greeting.\n func Greet(name string) string {\n \treturn \"hi \" + name\n }\n"
	mustWriteFile(t, filepath.Join(caseDir, "patches", "broken.patch"), []byte(brokenPatch))
	mustWriteFile(t, filepath.Join(caseDir, "patches", "clean.patch"), []byte(cleanPatch))
	manifest := `schema_version: "1.0.0"
case_id: "sample-case"
title: "Sample"
baseline:
  source: "baseline"
  copy_exclude: [".git"]
config:
  lint_profile: ""
  archcheck_config: ""
contracts_file: "contracts.md"
task_contract_file: "task.md"
baseline_checks:
  - id: "go-test-base"
    tool: "go"
    argv: ["test", "-count=1", "./..."]
    expect_exit: 0
variants:
  - id: "reg-diff"
    role: "regression"
    patch: "patches/broken.patch"
    deterministic:
      version: "1.0.0"
      checks:
        - id: "go-test"
          tool: "go"
          argv: ["test", "-count=1", "./..."]
          expect_exit: 1
    semantic:
      version: "1.0.0"
      packet:
        contracts: "contracts.md"
        context_files: ["sample.go"]
      expected_verdict: "request_changes"
      allow_zero_findings: false
      expected_findings:
        - id: "F1"
          file_symbol: "sample.go:Greet"
          trigger: "extra !"
          before_after: "hi name -> hi name!"
          violated_contract: "task.md"
          smallest_repair: "remove !"
  - id: "ctrl-diff"
    role: "accepted_control"
    patch: "patches/clean.patch"
    deterministic:
      version: "1.0.0"
      checks:
        - id: "go-test"
          tool: "go"
          argv: ["test", "-count=1", "./..."]
          expect_exit: 0
    semantic:
      version: "1.0.0"
      packet:
        contracts: "contracts.md"
        context_files: ["sample.go"]
      expected_verdict: "accept"
      allow_zero_findings: true
  - id: "reg-snapshot"
    role: "negative_control"
    patch: "patches/broken.patch"
    input_mode: "snapshot"
    deterministic:
      version: "1.0.0"
      checks:
        - id: "go-test"
          tool: "go"
          argv: ["test", "-count=1", "./..."]
          expect_exit: 1
    semantic:
      version: "1.0.0"
      packet:
        contracts: "contracts.md"
        context_files: ["sample.go"]
      expected_verdict: "insufficient_evidence"
      allow_zero_findings: false
`
	mustWriteFile(t, filepath.Join(caseDir, "manifest.yaml"), []byte(manifest))

	skillV1 := filepath.Join(t.TempDir(), "skill-v1.md")
	skillV2 := filepath.Join(t.TempDir(), "skill-v2.md")
	mustWriteFile(t, skillV1, []byte("# Skill v1\n"))
	mustWriteFile(t, skillV2, []byte("# Skill v2\n"))

	exportAndRecord := func(seed int64, skillFile, skillRev string, failReg bool) eval.ScoreOptions {
		t.Helper()
		root := t.TempDir()
		blindDir := filepath.Join(root, "blind")
		graderPath := filepath.Join(root, "grader.json")
		runDir := filepath.Join(root, "run")

		_, err := br.ExportBlind(br.BlindExportOptions{
			ReplayOptions: br.ReplayOptions{
				KitRoot:       kitRoot,
				CorpusDir:     corpusDir,
				SkillRevision: skillRev,
			},
			BlindDir:   blindDir,
			GraderPath: graderPath,
			Seed:       seed,
			SkillFile:  skillFile,
		})
		if err != nil {
			t.Fatalf("ExportBlind(seed=%d): %v", seed, err)
		}

		// Read grader only to map our synthetic mock verdicts cleanly in test setup.
		gRaw, err := os.ReadFile(graderPath)
		if err != nil {
			t.Fatalf("read grader: %v", err)
		}
		var gKey br.GraderKey
		if err := json.Unmarshal(gRaw, &gKey); err != nil {
			t.Fatalf("unmarshal grader: %v", err)
		}

		model := eval.ModelSpec{Family: "synthetic", Version: "1.0"}
		mustWriteJSON(t, filepath.Join(runDir, "run.json"), eval.RunMetadata{
			SchemaVersion:       eval.EvalSchemaVersion,
			RunID:               "real-export-" + skillRev,
			Runner:              "export-blind-integration",
			CorpusSchemaVersion: gKey.CorpusSchemaVersion,
			RubricDigest:        gKey.RubricDigest,
			SkillRevision:       gKey.SkillRevision,
			SkillDigest:         gKey.SkillDigest,
			DeclaredModel:       model,
			ObservedModel:       &model,
			ModelSettings:       map[string]any{"temperature": 0},
			Seed:                ptrInt64(seed),
			ExpectedAttempts:    1,
			Scope:               eval.RunScope{Kind: eval.ScopeKindReview, ExpectedItems: len(gKey.ReviewItems)},
		})

		recs := make([]eval.AttemptRecord, 0, len(gKey.ReviewItems))
		for _, entry := range gKey.ReviewItems {
			bRaw, err := os.ReadFile(filepath.Join(blindDir, "review", entry.ItemID+".json"))
			if err != nil {
				t.Fatalf("read blind item: %v", err)
			}
			var bInp br.BlindReviewInput
			if err := json.Unmarshal(bRaw, &bInp); err != nil {
				t.Fatalf("unmarshal blind item: %v", err)
			}
			mode, err := eval.NormalizeInputMode(bInp.InputMode)
			if err != nil {
				t.Fatalf("NormalizeInputMode: %v", err)
			}
			verdict := entry.ExpectedVerdict
			if failReg && entry.VariantID == "reg-diff" {
				verdict = br.VerdictAccept
			}
			rawRel := filepath.ToSlash(filepath.Join("raw", entry.ItemID+"-attempt-1.txt"))
			rawBytes := []byte("Verdict: " + verdict + "\n")
			mustWriteFile(t, filepath.Join(runDir, rawRel), rawBytes)
			recs = append(recs, eval.AttemptRecord{
				ItemID:             entry.ItemID,
				Attempt:            1,
				InputMode:          mode,
				TaskContractDigest: eval.SHA256Hex([]byte(bInp.TaskContract)),
				InputDigest:        eval.SHA256Hex(bRaw),
				RawResponsePath:    rawRel,
				RawResponseDigest:  eval.SHA256Hex(rawBytes),
				ObservedModel:      &model,
				Status:             eval.AttemptStatusCompleted,
				Verdict:            verdict,
			})
		}
		mustWriteJSON(t, filepath.Join(runDir, "results.json"), eval.ResultsFile{
			SchemaVersion: eval.EvalSchemaVersion,
			RunID:         "real-export-" + skillRev,
			Results:       recs,
		})
		return eval.ScoreOptions{RunDir: runDir, GraderPath: graderPath, BlindDir: blindDir}
	}

	beforeOpts := exportAndRecord(1, skillV1, "v1", true)
	afterOpts := exportAndRecord(99, skillV2, "v2", false)

	cmp, err := eval.Compare(eval.CompareOptions{Before: beforeOpts, After: afterOpts})
	if err != nil {
		t.Fatalf("Compare real ExportBlind runs: %v", err)
	}
	if !cmp.Comparable {
		t.Fatalf("expected comparable=true across real ExportBlind seeds 1 vs 99, got reasons: %v", cmp.IncomparabilityNotes)
	}
	if cmp.VerdictDelta == nil || cmp.VerdictDelta.CorrectVerdictsDelta != 1 || cmp.VerdictDelta.MissedRegressionsDelta != -1 {
		t.Fatalf("unexpected delta: %+v", cmp.VerdictDelta)
	}
}

func TestSwarmReviewRegressions(t *testing.T) {
	t.Parallel()
	items := defaultFixtureItems()
	model := eval.ModelSpec{Family: "test-family", Version: "1.0"}
	fallback := eval.ModelSpec{Family: "test-family", Version: "fallback-0.5"}
	settings := map[string]any{"temperature": 0}

	t.Run("model_mismatch with tool_failure or malformed preserves denominator invariant", func(t *testing.T) {
		t.Parallel()
		run := buildSyntheticRunFixture(t, items, []int{0, 1, 2}, 1, "v1", "skill-1", "rubric-v1", 1, model, nil, settings,
			func(f *builtFixture) []eval.AttemptRecord {
				r1 := eval.AttemptRecord{
					ItemID:             f.canonToID["case-alpha/regression-diff"],
					Attempt:            1,
					InputMode:          br.InputModeDiff,
					TaskContractDigest: f.taskDigests["case-alpha/regression-diff"],
					InputDigest:        f.inputDigests["case-alpha/regression-diff"],
					ObservedModel:      &fallback,
					Status:             eval.AttemptStatusTimeout,
					FailureReason:      "timeout on fallback",
				}
				r2 := makeRawRecord(t, f, "case-alpha/control-diff", 1, br.InputModeDiff, "bogus-verdict", "bad", &fallback, nil)
				r3 := makeRawRecord(t, f, "case-alpha/snapshot-neg", 1, br.InputModeSnapshot, br.VerdictInsufficientEvidence, "ok", &fallback, nil)
				return []eval.AttemptRecord{r1, r2, r3}
			}, nil)

		rep, err := eval.ScoreRun(eval.ScoreOptions{RunDir: run.runDir, GraderPath: run.graderPath})
		if err != nil {
			t.Fatalf("ScoreRun: %v", err)
		}
		if rep.ProvenanceValid {
			t.Fatal("expected provenance_valid=false on fallback model")
		}
		v := rep.OverallVerdicts
		sum := v.CorrectVerdicts + v.WrongVerdicts + v.UnknownVerdicts + v.ToolFailures +
			v.ModelMismatches + v.MalformedAttempts + v.DuplicateSlots + v.MissingAttempts
		if sum != v.ExpectedAttempts {
			t.Fatalf("denominator invariant broken: sum=%d != expected=%d (%+v)", sum, v.ExpectedAttempts, v)
		}
		if v.ToolFailures != 1 || v.MalformedAttempts != 1 || v.ModelMismatches != 1 {
			t.Fatalf("want tool_fail=1 malformed=1 model_mismatch=1, got %+v", v)
		}
	})

	t.Run("semantic credit rejected on model_mismatch, malformed, tool_failure, missing", func(t *testing.T) {
		t.Parallel()
		judgments := &eval.RubricJudgmentFile{
			SchemaVersion: eval.EvalSchemaVersion,
			RubricDigest:  eval.SHA256Hex([]byte("rubric-v1")),
			Judgments: []eval.RubricJudgmentEntry{
				{CaseID: "case-alpha", VariantID: "regression-diff", Attempt: 1, Cause: eval.CauseCorrect, UnsupportedClaims: ptrInt(0), DesignQuality: eval.QualityStrong},
				{CaseID: "case-alpha", VariantID: "control-diff", Attempt: 1, Cause: eval.CauseCorrect, UnsupportedClaims: ptrInt(0), DesignQuality: eval.QualityStrong},
				{CaseID: "case-alpha", VariantID: "snapshot-neg", Attempt: 1, Cause: eval.CauseCorrect, UnsupportedClaims: ptrInt(0), DesignQuality: eval.QualityStrong},
			},
		}
		run := buildSyntheticRunFixture(t, items, []int{0, 1, 2}, 1, "v1", "skill-1", "rubric-v1", 1, model, nil, settings,
			func(f *builtFixture) []eval.AttemptRecord {
				// regression-diff: model mismatch; control-diff: tool_failure; snapshot-neg: missing!
				r1 := makeRawRecord(t, f, "case-alpha/regression-diff", 1, br.InputModeDiff, br.VerdictRequestChanges, "ok", &fallback, []eval.RecordedFinding{{ID: "F1"}})
				r2 := eval.AttemptRecord{
					ItemID:        f.canonToID["case-alpha/control-diff"],
					Attempt:       1,
					ObservedModel: &model,
					Status:        eval.AttemptStatusToolFailure,
					FailureReason: "runner crashed",
				}
				return []eval.AttemptRecord{r1, r2}
			}, judgments)

		rep, err := eval.ScoreRun(eval.ScoreOptions{RunDir: run.runDir, GraderPath: run.graderPath})
		if err != nil {
			t.Fatalf("ScoreRun: %v", err)
		}
		if rep.OverallSemantics.GradedAttempts != 0 || rep.OverallSemantics.CorrectCauses != 0 {
			t.Fatalf("invalid/missing attempts must receive zero semantic credit: %+v", rep.OverallSemantics)
		}
		if len(rep.IntegrityIssues) < 3 {
			t.Fatalf("expected ignored-judgment integrity issues, got %v", rep.IntegrityIssues)
		}
	})

	t.Run("triple and invalid duplicate rubric judgments all discarded atomically", func(t *testing.T) {
		t.Parallel()
		judgments := &eval.RubricJudgmentFile{
			SchemaVersion: eval.EvalSchemaVersion,
			RubricDigest:  eval.SHA256Hex([]byte("rubric-v1")),
			Judgments: []eval.RubricJudgmentEntry{
				// Triple duplicate on regression-diff: 3rd copy must NOT pass!
				{CaseID: "case-alpha", VariantID: "regression-diff", Attempt: 1, Cause: eval.CauseWrong},
				{CaseID: "case-alpha", VariantID: "regression-diff", Attempt: 1, Cause: eval.CauseWrong},
				{CaseID: "case-alpha", VariantID: "regression-diff", Attempt: 1, Cause: eval.CauseCorrect},
				// Valid + invalid duplicate on control-diff: both must be discarded!
				{CaseID: "case-alpha", VariantID: "control-diff", Attempt: 1, Cause: eval.CauseCorrect},
				{CaseID: "case-alpha", VariantID: "control-diff", Attempt: 1, Cause: "bogus-cause"},
				// Invalid + valid duplicate on snapshot-neg: both must be discarded!
				{CaseID: "case-alpha", VariantID: "snapshot-neg", Attempt: 1, Cause: "bogus-cause"},
				{CaseID: "case-alpha", VariantID: "snapshot-neg", Attempt: 1, Cause: eval.CauseCorrect},
			},
		}
		run := buildSyntheticRunFixture(t, items, []int{0, 1, 2}, 1, "v1", "skill-1", "rubric-v1", 1, model, &model, settings,
			func(f *builtFixture) []eval.AttemptRecord {
				return []eval.AttemptRecord{
					makeRawRecord(t, f, "case-alpha/regression-diff", 1, br.InputModeDiff, br.VerdictRequestChanges, "ok", &model, []eval.RecordedFinding{{ID: "F1"}}),
					makeRawRecord(t, f, "case-alpha/control-diff", 1, br.InputModeDiff, br.VerdictAccept, "ok", &model, nil),
					makeRawRecord(t, f, "case-alpha/snapshot-neg", 1, br.InputModeSnapshot, br.VerdictInsufficientEvidence, "ok", &model, nil),
				}
			}, judgments)

		rep, err := eval.ScoreRun(eval.ScoreOptions{RunDir: run.runDir, GraderPath: run.graderPath})
		if err != nil {
			t.Fatalf("ScoreRun: %v", err)
		}
		if rep.ContractValid {
			t.Fatal("duplicate rubric judgments must invalidate contract_valid")
		}
		if rep.OverallSemantics.GradedAttempts != 0 || rep.OverallSemantics.CorrectCauses != 0 {
			t.Fatalf("poisoned duplicate judgments must yield zero semantic credit: %+v", rep.OverallSemantics)
		}
	})

	t.Run("dropping unfavorable judgment cannot fake semantic improvement", func(t *testing.T) {
		t.Parallel()
		makeTwoAttempts := func(f *builtFixture) []eval.AttemptRecord {
			return []eval.AttemptRecord{
				makeRawRecord(t, f, "case-alpha/regression-diff", 1, br.InputModeDiff, br.VerdictRequestChanges, "a1", &model, []eval.RecordedFinding{{ID: "F1"}}),
				makeRawRecord(t, f, "case-alpha/regression-diff", 2, br.InputModeDiff, br.VerdictRequestChanges, "a2", &model, []eval.RecordedFinding{{ID: "F1"}}),
				makeRawRecord(t, f, "case-alpha/control-diff", 1, br.InputModeDiff, br.VerdictAccept, "a1", &model, nil),
				makeRawRecord(t, f, "case-alpha/control-diff", 2, br.InputModeDiff, br.VerdictAccept, "a2", &model, nil),
				makeRawRecord(t, f, "case-alpha/snapshot-neg", 1, br.InputModeSnapshot, br.VerdictInsufficientEvidence, "a1", &model, nil),
				makeRawRecord(t, f, "case-alpha/snapshot-neg", 2, br.InputModeSnapshot, br.VerdictInsufficientEvidence, "a2", &model, nil),
			}
		}
		jBefore := &eval.RubricJudgmentFile{
			SchemaVersion: eval.EvalSchemaVersion,
			RubricDigest:  eval.SHA256Hex([]byte("rubric-v1")),
			Judgments: []eval.RubricJudgmentEntry{
				{CaseID: "case-alpha", VariantID: "regression-diff", Attempt: 1, Cause: eval.CauseCorrect, UnsupportedClaims: ptrInt(0)},
				{CaseID: "case-alpha", VariantID: "regression-diff", Attempt: 2, Cause: eval.CauseWrong, UnsupportedClaims: ptrInt(2)},
			},
		}
		// Drop attempt 2's unfavorable judgment in after!
		jAfter := &eval.RubricJudgmentFile{
			SchemaVersion: eval.EvalSchemaVersion,
			RubricDigest:  eval.SHA256Hex([]byte("rubric-v1")),
			Judgments: []eval.RubricJudgmentEntry{
				{CaseID: "case-alpha", VariantID: "regression-diff", Attempt: 1, Cause: eval.CauseCorrect, UnsupportedClaims: ptrInt(0)},
			},
		}
		before := buildSyntheticRunFixture(t, items, []int{0, 1, 2}, 1, "v1", "skill-1", "rubric-v1", 2, model, &model, settings, makeTwoAttempts, jBefore)
		after := buildSyntheticRunFixture(t, items, []int{0, 1, 2}, 2, "v2", "skill-2", "rubric-v1", 2, model, &model, settings, makeTwoAttempts, jAfter)

		cmp, err := eval.Compare(eval.CompareOptions{
			Before: eval.ScoreOptions{RunDir: before.runDir, GraderPath: before.graderPath},
			After:  eval.ScoreOptions{RunDir: after.runDir, GraderPath: after.graderPath},
		})
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		if cmp.SemanticDelta == nil || cmp.SemanticDelta.CauseCoverageMatched ||
			cmp.SemanticDelta.WrongCausesDelta != nil || cmp.SemanticDelta.UnsupportedClaimsDelta != nil {
			t.Fatalf("mismatched graded coverage must omit count deltas: %+v", cmp.SemanticDelta)
		}
		for _, it := range cmp.Items {
			if it.VariantID == "regression-diff" && it.SemanticChange != "partially_graded" {
				t.Fatalf("dropped judgment must produce partially_graded, got %q", it.SemanticChange)
			}
		}
	})

	t.Run("completed attempt missing input_mode or digests is malformed", func(t *testing.T) {
		t.Parallel()
		run := buildSyntheticRunFixture(t, items, []int{0, 1, 2}, 1, "v1", "skill-1", "rubric-v1", 1, model, &model, settings,
			func(f *builtFixture) []eval.AttemptRecord {
				r1 := makeRawRecord(t, f, "case-alpha/regression-diff", 1, "", br.VerdictRequestChanges, "ok", &model, []eval.RecordedFinding{{ID: "F1"}})
				r2 := makeRawRecord(t, f, "case-alpha/control-diff", 1, br.InputModeDiff, br.VerdictAccept, "ok", &model, nil)
				r2.TaskContractDigest = ""
				r3 := makeRawRecord(t, f, "case-alpha/snapshot-neg", 1, br.InputModeSnapshot, br.VerdictInsufficientEvidence, "ok", &model, nil)
				r3.InputDigest = ""
				return []eval.AttemptRecord{r1, r2, r3}
			}, nil)
		rep, err := eval.ScoreRun(eval.ScoreOptions{RunDir: run.runDir, GraderPath: run.graderPath})
		if err != nil {
			t.Fatalf("ScoreRun: %v", err)
		}
		if rep.OverallVerdicts.CorrectVerdicts != 0 || rep.OverallVerdicts.MalformedAttempts != 3 {
			t.Fatalf("missing completed provenance must be malformed with 0 credit, got %+v", rep.OverallVerdicts)
		}
	})

	t.Run("raw_dir confinement, case-variant reserved name, and hardlink rejected", func(t *testing.T) {
		t.Parallel()
		run := buildSyntheticRunFixture(t, items, []int{0, 1, 2}, 1, "v1", "skill-1", "rubric-v1", 1, model, &model, settings,
			func(f *builtFixture) []eval.AttemptRecord {
				r1 := makeRawRecord(t, f, "case-alpha/regression-diff", 1, br.InputModeDiff, br.VerdictRequestChanges, "ok", &model, []eval.RecordedFinding{{ID: "F1"}})
				// Case-variant of reserved run.json
				runJSONBytes, err := os.ReadFile(filepath.Join(f.runDir, "run.json"))
				if err != nil {
					t.Fatalf("read run.json: %v", err)
				}
				r1.RawResponsePath = "RUN.JSON"
				r1.RawResponseDigest = eval.SHA256Hex(runJSONBytes)

				// Hardlink inside raw/ pointing to run.json
				r2 := makeRawRecord(t, f, "case-alpha/control-diff", 1, br.InputModeDiff, br.VerdictAccept, "ok", &model, nil)
				hlPath := filepath.Join(f.runDir, "raw", "hardlink-run.txt")
				if err := os.Link(filepath.Join(f.runDir, "run.json"), hlPath); err != nil {
					t.Fatalf("hardlink: %v", err)
				}
				r2.RawResponsePath = "raw/hardlink-run.txt"
				r2.RawResponseDigest = eval.SHA256Hex(runJSONBytes)

				// File outside raw_dir (sibling folder inside runDir)
				r3 := makeRawRecord(t, f, "case-alpha/snapshot-neg", 1, br.InputModeSnapshot, br.VerdictInsufficientEvidence, "ok", &model, nil)
				mustWriteFile(t, filepath.Join(f.runDir, "other", "outside.txt"), []byte("outside"))
				r3.RawResponsePath = "other/outside.txt"
				r3.RawResponseDigest = eval.SHA256Hex([]byte("outside"))
				return []eval.AttemptRecord{r1, r2, r3}
			}, nil)
		rep, err := eval.ScoreRun(eval.ScoreOptions{RunDir: run.runDir, GraderPath: run.graderPath})
		if err != nil {
			t.Fatalf("ScoreRun: %v", err)
		}
		if rep.ContractValid {
			t.Fatal("reserved/hardlink/outside-raw_dir paths must invalidate contract_valid")
		}
		if rep.OverallVerdicts.MalformedAttempts != 3 {
			t.Fatalf("expected all 3 attempts malformed, got %+v", rep.OverallVerdicts)
		}
	})

	t.Run("duplicate record cannot hide tampered raw digest", func(t *testing.T) {
		t.Parallel()
		run := buildSyntheticRunFixture(t, items, []int{0, 1, 2}, 1, "v1", "skill-1", "rubric-v1", 1, model, &model, settings,
			func(f *builtFixture) []eval.AttemptRecord {
				r1a := makeRawRecord(t, f, "case-alpha/regression-diff", 1, br.InputModeDiff, br.VerdictRequestChanges, "ok", &model, []eval.RecordedFinding{{ID: "F1"}})
				r1b := makeRawRecord(t, f, "case-alpha/regression-diff", 1, br.InputModeDiff, br.VerdictRequestChanges, "tampered", &model, []eval.RecordedFinding{{ID: "F1"}})
				r1b.RawResponseDigest = eval.SHA256Hex([]byte("wrong-digest"))
				r2 := makeRawRecord(t, f, "case-alpha/control-diff", 1, br.InputModeDiff, br.VerdictAccept, "ok", &model, nil)
				r3 := makeRawRecord(t, f, "case-alpha/snapshot-neg", 1, br.InputModeSnapshot, br.VerdictInsufficientEvidence, "ok", &model, nil)
				return []eval.AttemptRecord{r1a, r1b, r2, r3}
			}, nil)
		rep, err := eval.ScoreRun(eval.ScoreOptions{RunDir: run.runDir, GraderPath: run.graderPath})
		if err != nil {
			t.Fatalf("ScoreRun: %v", err)
		}
		if rep.ContractValid {
			t.Fatal("tampered raw digest inside duplicate record must invalidate contract_valid")
		}
	})

	t.Run("variant digest normalizes nil vs empty slice and detects deterministic_checks drift", func(t *testing.T) {
		t.Parallel()
		e1 := br.GraderReviewEntry{
			CaseID: "c", VariantID: "v", ExpectedVerdict: br.VerdictAccept,
			DeterministicChecks: []br.CheckResult{{ID: "go-test", Status: br.StatusPass, ExitCode: 0}},
			ExpectedFindings:    nil,
		}
		e2 := e1
		e2.ExpectedFindings = []br.ExpectedFinding{}
		e2.ForbiddenFindings = []br.ExpectedFinding{}
		if eval.ComputeVariantContractDigest(e1) != eval.ComputeVariantContractDigest(e2) {
			t.Fatal("nil vs empty findings slices must hash identically")
		}
		e3 := e1
		e3.DeterministicChecks = []br.CheckResult{{ID: "go-test", Status: br.StatusFail, ExitCode: 1}}
		if eval.ComputeVariantContractDigest(e1) == eval.ComputeVariantContractDigest(e3) {
			t.Fatal("altered deterministic_checks must change variant contract digest")
		}
	})

	t.Run("blind index rejects duplicate and unsafe review_ids", func(t *testing.T) {
		t.Parallel()
		run := buildSyntheticRunFixture(t, items, []int{0, 1, 2}, 1, "v1", "skill-1", "rubric-v1", 1, model, &model, settings,
			func(f *builtFixture) []eval.AttemptRecord {
				return []eval.AttemptRecord{
					makeRawRecord(t, f, "case-alpha/regression-diff", 1, br.InputModeDiff, br.VerdictRequestChanges, "ok", &model, []eval.RecordedFinding{{ID: "F1"}}),
					makeRawRecord(t, f, "case-alpha/control-diff", 1, br.InputModeDiff, br.VerdictAccept, "ok", &model, nil),
					makeRawRecord(t, f, "case-alpha/snapshot-neg", 1, br.InputModeSnapshot, br.VerdictInsufficientEvidence, "ok", &model, nil),
				}
			}, nil)
		mustWriteJSON(t, filepath.Join(run.blindDir, "index.json"), br.BlindIndex{
			SchemaVersion: br.BlindExportSchemaVersion,
			ReviewIDs:     []string{"R01", "R01"},
		})
		if _, err := eval.ScoreRun(eval.ScoreOptions{RunDir: run.runDir, GraderPath: run.graderPath, BlindDir: run.blindDir}); err == nil {
			t.Fatal("expected error for duplicate review_ids in blind/index.json")
		}
		mustWriteJSON(t, filepath.Join(run.blindDir, "index.json"), br.BlindIndex{
			SchemaVersion: br.BlindExportSchemaVersion,
			ReviewIDs:     []string{"../index"},
		})
		if _, err := eval.ScoreRun(eval.ScoreOptions{RunDir: run.runDir, GraderPath: run.graderPath, BlindDir: run.blindDir}); err == nil {
			t.Fatal("expected error for unsafe review_id in blind/index.json")
		}
	})
}

func TestIndependentReviewBlockers(t *testing.T) {
	t.Parallel()
	items := defaultFixtureItems()
	model := eval.ModelSpec{Family: "test-family", Version: "1.0"}
	settings := map[string]any{"temperature": 0}

	makeClean := func(f *builtFixture) []eval.AttemptRecord {
		return []eval.AttemptRecord{
			makeRawRecord(t, f, "case-alpha/regression-diff", 1, br.InputModeDiff, br.VerdictRequestChanges, "ok", &model, []eval.RecordedFinding{{ID: "F1"}}),
			makeRawRecord(t, f, "case-alpha/control-diff", 1, br.InputModeDiff, br.VerdictAccept, "ok", &model, nil),
			makeRawRecord(t, f, "case-alpha/snapshot-neg", 1, br.InputModeSnapshot, br.VerdictInsufficientEvidence, "ok", &model, nil),
		}
	}

	t.Run("tampering blind diff, source_files, or command exit_code fails comparability even when input_digest is updated", func(t *testing.T) {
		t.Parallel()
		for _, mode := range []string{"diff", "source", "command"} {
			t.Run(mode, func(t *testing.T) {
				t.Parallel()
				before := buildSyntheticRunFixture(t, items, []int{0, 1, 2}, 1, "v1", "skill-1", "rubric-v1", 1, model, &model, settings, makeClean, nil)
				after := buildSyntheticRunFixture(t, items, []int{2, 0, 1}, 7, "v2", "skill-2", "rubric-v1", 1, model, &model, settings, makeClean, nil)

				targetID := after.canonToID["case-alpha/control-diff"]
				bPath := filepath.Join(after.blindDir, "review", targetID+".json")
				raw, err := os.ReadFile(bPath)
				if err != nil {
					t.Fatalf("read blind: %v", err)
				}
				var bInp br.BlindReviewInput
				if err := json.Unmarshal(raw, &bInp); err != nil {
					t.Fatalf("unmarshal blind: %v", err)
				}
				switch mode {
				case "diff":
					bInp.Diff = "unrelated patch"
				case "source":
					bInp.SourceFiles = map[string]string{"other.go": "package other\n"}
				case "command":
					bInp.CommandResults[0].ExitCode = 9
				}
				updatedBlind := mustWriteJSON(t, bPath, bInp)
				newDigest := eval.SHA256Hex(updatedBlind)

				resPath := filepath.Join(after.runDir, "results.json")
				resRaw, err := os.ReadFile(resPath)
				if err != nil {
					t.Fatalf("read results: %v", err)
				}
				var rf eval.ResultsFile
				if err := json.Unmarshal(resRaw, &rf); err != nil {
					t.Fatalf("unmarshal results: %v", err)
				}
				for i := range rf.Results {
					if rf.Results[i].ItemID == targetID {
						rf.Results[i].InputDigest = newDigest
					}
				}
				mustWriteJSON(t, resPath, rf)

				cmp, err := eval.Compare(eval.CompareOptions{
					Before: eval.ScoreOptions{RunDir: before.runDir, GraderPath: before.graderPath, BlindDir: before.blindDir},
					After:  eval.ScoreOptions{RunDir: after.runDir, GraderPath: after.graderPath, BlindDir: after.blindDir},
				})
				if err != nil {
					t.Fatalf("Compare(%s): %v", mode, err)
				}
				if cmp.Comparable {
					t.Fatalf("mode %s: tampered blind input must be incomparable", mode)
				}
				if cmp.VerdictDelta != nil || cmp.SemanticDelta != nil {
					t.Fatalf("mode %s: incomparable must omit deltas", mode)
				}
				for _, it := range cmp.Items {
					if it.VerdictChange != "incomparable" || it.SemanticChange != "incomparable" {
						t.Errorf("mode %s item %s: got (%q,%q), want (incomparable,incomparable)",
							mode, it.CanonicalKey, it.VerdictChange, it.SemanticChange)
					}
				}
			})
		}
	})

	t.Run("real replay timing noise in command output stays comparable while substantive output diff fails", func(t *testing.T) {
		t.Parallel()
		before := buildSyntheticRunFixture(t, items, []int{0, 1, 2}, 1, "v1", "skill-1", "rubric-v1", 1, model, &model, settings, makeClean, nil)
		after := buildSyntheticRunFixture(t, items, []int{2, 0, 1}, 7, "v2", "skill-2", "rubric-v1", 1, model, &model, settings, makeClean, nil)

		updateCmdOutput := func(f builtFixture, canon, out string) {
			id := f.canonToID[canon]
			p := filepath.Join(f.blindDir, "review", id+".json")
			raw, _ := os.ReadFile(p)
			var bi br.BlindReviewInput
			_ = json.Unmarshal(raw, &bi)
			bi.CommandResults[0].Output = out
			nb := mustWriteJSON(t, p, bi)
			rp := filepath.Join(f.runDir, "results.json")
			rr, _ := os.ReadFile(rp)
			var rf eval.ResultsFile
			_ = json.Unmarshal(rr, &rf)
			for i := range rf.Results {
				if rf.Results[i].ItemID == id {
					rf.Results[i].InputDigest = eval.SHA256Hex(nb)
				}
			}
			mustWriteJSON(t, rp, rf)
		}

		updateCmdOutput(before, "case-alpha/control-diff", "--- PASS: TestFoo (0.01s)\nPASS\nok  \texample.com/alpha\t0.142s\nok  \texample.com/empty\t0.304s [no tests to run]\n")
		updateCmdOutput(after, "case-alpha/control-diff", "--- PASS: TestFoo (0.04s)\nPASS\nok  \texample.com/alpha\t0.298s\nok  \texample.com/empty\t0.588s [no tests to run]\n")

		cmp, err := eval.Compare(eval.CompareOptions{
			Before: eval.ScoreOptions{RunDir: before.runDir, GraderPath: before.graderPath, BlindDir: before.blindDir},
			After:  eval.ScoreOptions{RunDir: after.runDir, GraderPath: after.graderPath, BlindDir: after.blindDir},
		})
		if err != nil {
			t.Fatalf("Compare timing noise: %v", err)
		}
		if !cmp.Comparable || !cmp.BlindInputsVerified {
			t.Fatalf("timing noise alone must remain comparable & blind_inputs_verified, got %+v", cmp.IncomparabilityNotes)
		}

		// Preserving the suffix matters: dropping "[no tests to run]" must fail comparability.
		updateCmdOutput(after, "case-alpha/control-diff", "--- PASS: TestFoo (0.04s)\nPASS\nok  \texample.com/alpha\t0.298s\nok  \texample.com/empty\t0.588s\n")
		cmpSuffix, err := eval.Compare(eval.CompareOptions{
			Before: eval.ScoreOptions{RunDir: before.runDir, GraderPath: before.graderPath, BlindDir: before.blindDir},
			After:  eval.ScoreOptions{RunDir: after.runDir, GraderPath: after.graderPath, BlindDir: after.blindDir},
		})
		if err != nil {
			t.Fatalf("Compare suffix change: %v", err)
		}
		if cmpSuffix.Comparable {
			t.Fatal("dropping [no tests to run] suffix must not match")
		}

		// Substantive output change must fail comparability.
		updateCmdOutput(after, "case-alpha/control-diff", "--- PASS: TestDifferent (0.04s)\nPASS\nok  \texample.com/alpha\t0.298s\nok  \texample.com/empty\t0.588s [no tests to run]\n")
		cmp2, err := eval.Compare(eval.CompareOptions{
			Before: eval.ScoreOptions{RunDir: before.runDir, GraderPath: before.graderPath, BlindDir: before.blindDir},
			After:  eval.ScoreOptions{RunDir: after.runDir, GraderPath: after.graderPath, BlindDir: after.blindDir},
		})
		if err != nil {
			t.Fatalf("Compare substantive output change: %v", err)
		}
		if cmp2.Comparable {
			t.Fatal("substantive blind command output change must be incomparable")
		}
	})

	t.Run("missing blind dirs records explicit verification limits and asymmetric blind fails comparability", func(t *testing.T) {
		t.Parallel()
		before := buildSyntheticRunFixture(t, items, []int{0, 1, 2}, 1, "v1", "skill-1", "rubric-v1", 1, model, &model, settings, makeClean, nil)
		after := buildSyntheticRunFixture(t, items, []int{2, 0, 1}, 7, "v2", "skill-2", "rubric-v1", 1, model, &model, settings, makeClean, nil)

		cmpNone, err := eval.Compare(eval.CompareOptions{
			Before: eval.ScoreOptions{RunDir: before.runDir, GraderPath: before.graderPath},
			After:  eval.ScoreOptions{RunDir: after.runDir, GraderPath: after.graderPath},
		})
		if err != nil {
			t.Fatalf("Compare without blind: %v", err)
		}
		if !cmpNone.Comparable || cmpNone.BlindInputsVerified || len(cmpNone.VerificationLimits) == 0 {
			t.Fatalf("expected comparable with explicit verification_limits when blind omitted, got comp=%t bv=%t limits=%v",
				cmpNone.Comparable, cmpNone.BlindInputsVerified, cmpNone.VerificationLimits)
		}

		cmpAsym, err := eval.Compare(eval.CompareOptions{
			Before: eval.ScoreOptions{RunDir: before.runDir, GraderPath: before.graderPath, BlindDir: before.blindDir},
			After:  eval.ScoreOptions{RunDir: after.runDir, GraderPath: after.graderPath},
		})
		if err != nil {
			t.Fatalf("Compare asymmetric blind: %v", err)
		}
		if cmpAsym.Comparable {
			t.Fatal("asymmetric blind verification must be incomparable")
		}
	})

	t.Run("equal judgment counts on different canonical (item,attempt) slots do not match coverage", func(t *testing.T) {
		t.Parallel()
		jBefore := &eval.RubricJudgmentFile{
			SchemaVersion: eval.EvalSchemaVersion,
			RubricDigest:  eval.SHA256Hex([]byte("rubric-v1")),
			Judgments: []eval.RubricJudgmentEntry{
				{CaseID: "case-alpha", VariantID: "regression-diff", Attempt: 1, Cause: eval.CauseWrong, UnsupportedClaims: ptrInt(2), FabricatedEvidence: ptrInt(1)},
			},
		}
		// Same count (1), DIFFERENT canonical item!
		jAfter := &eval.RubricJudgmentFile{
			SchemaVersion: eval.EvalSchemaVersion,
			RubricDigest:  eval.SHA256Hex([]byte("rubric-v1")),
			Judgments: []eval.RubricJudgmentEntry{
				{CaseID: "case-alpha", VariantID: "control-diff", Attempt: 1, Cause: eval.CauseCorrect, UnsupportedClaims: ptrInt(0), FabricatedEvidence: ptrInt(0)},
			},
		}
		before := buildSyntheticRunFixture(t, items, []int{0, 1, 2}, 1, "v1", "skill-1", "rubric-v1", 1, model, &model, settings, makeClean, jBefore)
		after := buildSyntheticRunFixture(t, items, []int{2, 0, 1}, 7, "v2", "skill-2", "rubric-v1", 1, model, &model, settings, makeClean, jAfter)

		cmp, err := eval.Compare(eval.CompareOptions{
			Before: eval.ScoreOptions{RunDir: before.runDir, GraderPath: before.graderPath, BlindDir: before.blindDir},
			After:  eval.ScoreOptions{RunDir: after.runDir, GraderPath: after.graderPath, BlindDir: after.blindDir},
		})
		if err != nil {
			t.Fatalf("Compare: %v", err)
		}
		if !cmp.Comparable {
			t.Fatalf("expected comparable=true, got %v", cmp.IncomparabilityNotes)
		}
		sd := cmp.SemanticDelta
		if sd == nil || sd.CauseCoverageMatched || sd.UnsupportedCoverageMatched || sd.FabricatedCoverageMatched ||
			sd.CorrectCausesDelta != nil || sd.WrongCausesDelta != nil || sd.UnsupportedClaimsDelta != nil || sd.FabricatedEvidenceDelta != nil {
			t.Fatalf("different canonical slots with equal count must not match coverage or emit deltas: %+v", sd)
		}

		// Independent dimension check: cause matches exact slot, unsupported omitted on after -> only cause delta emitted!
		jAfterPartialDim := &eval.RubricJudgmentFile{
			SchemaVersion: eval.EvalSchemaVersion,
			RubricDigest:  eval.SHA256Hex([]byte("rubric-v1")),
			Judgments: []eval.RubricJudgmentEntry{
				{CaseID: "case-alpha", VariantID: "regression-diff", Attempt: 1, Cause: eval.CauseCorrect, FabricatedEvidence: ptrInt(0)},
			},
		}
		after2 := buildSyntheticRunFixture(t, items, []int{2, 0, 1}, 7, "v2", "skill-2", "rubric-v1", 1, model, &model, settings, makeClean, jAfterPartialDim)
		cmp2, err := eval.Compare(eval.CompareOptions{
			Before: eval.ScoreOptions{RunDir: before.runDir, GraderPath: before.graderPath, BlindDir: before.blindDir},
			After:  eval.ScoreOptions{RunDir: after2.runDir, GraderPath: after2.graderPath, BlindDir: after2.blindDir},
		})
		if err != nil {
			t.Fatalf("Compare partial dim: %v", err)
		}
		sd2 := cmp2.SemanticDelta
		if sd2 == nil || !sd2.CauseCoverageMatched || sd2.UnsupportedCoverageMatched || !sd2.FabricatedCoverageMatched ||
			sd2.CorrectCausesDelta == nil || *sd2.CorrectCausesDelta != 1 || sd2.UnsupportedClaimsDelta != nil || sd2.FabricatedEvidenceDelta == nil || *sd2.FabricatedEvidenceDelta != -1 {
			t.Fatalf("dimension-independent slot matching failed: %+v", sd2)
		}
	})

	t.Run("confounded temperature+skill suppresses per-item improved labels in JSON and text", func(t *testing.T) {
		t.Parallel()
		before := buildSyntheticRunFixture(t, items, []int{0, 1, 2}, 1, "v1", "skill-1", "rubric-v1", 1, model, &model, map[string]any{"temperature": 0},
			func(f *builtFixture) []eval.AttemptRecord {
				return []eval.AttemptRecord{
					makeRawRecord(t, f, "case-alpha/regression-diff", 1, br.InputModeDiff, br.VerdictAccept, "miss", &model, nil),
					makeRawRecord(t, f, "case-alpha/control-diff", 1, br.InputModeDiff, br.VerdictAccept, "ok", &model, nil),
					makeRawRecord(t, f, "case-alpha/snapshot-neg", 1, br.InputModeSnapshot, br.VerdictInsufficientEvidence, "ok", &model, nil),
				}
			}, nil)
		after := buildSyntheticRunFixture(t, items, []int{2, 0, 1}, 7, "v2", "skill-2", "rubric-v1", 1, model, &model, map[string]any{"temperature": 1}, makeClean, nil)

		cmp, err := eval.Compare(eval.CompareOptions{
			Before: eval.ScoreOptions{RunDir: before.runDir, GraderPath: before.graderPath, BlindDir: before.blindDir},
			After:  eval.ScoreOptions{RunDir: after.runDir, GraderPath: after.graderPath, BlindDir: after.blindDir},
		})
		if err != nil {
			t.Fatalf("Compare confounded: %v", err)
		}
		if cmp.Comparable {
			t.Fatal("temperature + skill change must be incomparable")
		}
		for _, it := range cmp.Items {
			if it.VerdictChange != "incomparable" || it.SemanticChange != "incomparable" {
				t.Errorf("incomparable item %s leaked label (%q, %q)", it.CanonicalKey, it.VerdictChange, it.SemanticChange)
			}
		}
		txt := eval.FormatCompareText(cmp)
		if strings.Contains(txt, "verdict=improved") || strings.Contains(txt, "semantic=improved") {
			t.Fatalf("text output leaked improved label on incomparable report:\n%s", txt)
		}
	})

	t.Run("matching omissions of required grader provenance fields and missing seed vs explicit zero", func(t *testing.T) {
		t.Parallel()
		for _, field := range []string{"baseline_digest", "case_digest", "semantic_version", "deterministic_version", "patch_digest", "seed"} {
			t.Run(field, func(t *testing.T) {
				t.Parallel()
				before := buildSyntheticRunFixture(t, items, []int{0, 1, 2}, 0, "v1", "skill-1", "rubric-v1", 1, model, &model, settings, makeClean, nil)
				after := buildSyntheticRunFixture(t, items, []int{2, 0, 1}, 0, "v2", "skill-2", "rubric-v1", 1, model, &model, settings, makeClean, nil)

				// First verify explicit seed 0 IS valid and comparable!
				if field == "seed" {
					cmpZero, err := eval.Compare(eval.CompareOptions{
						Before: eval.ScoreOptions{RunDir: before.runDir, GraderPath: before.graderPath, BlindDir: before.blindDir},
						After:  eval.ScoreOptions{RunDir: after.runDir, GraderPath: after.graderPath, BlindDir: after.blindDir},
					})
					if err != nil {
						t.Fatalf("Compare explicit seed 0: %v", err)
					}
					if !cmpZero.Comparable {
						t.Fatalf("explicit seed=0 must be valid and comparable, got %v", cmpZero.IncomparabilityNotes)
					}
				}

				for _, gPath := range []string{before.graderPath, after.graderPath} {
					raw, err := os.ReadFile(gPath)
					if err != nil {
						t.Fatalf("read grader: %v", err)
					}
					var obj map[string]any
					if err := json.Unmarshal(raw, &obj); err != nil {
						t.Fatalf("unmarshal grader: %v", err)
					}
					if field == "seed" {
						delete(obj, "seed")
					} else {
						revItems := obj["review_items"].([]any)
						for _, ri := range revItems {
							m := ri.(map[string]any)
							if m["input_mode"] == br.InputModeSnapshot {
								delete(m, field)
							}
						}
					}
					mustWriteJSON(t, gPath, obj)
				}

				cmp, err := eval.Compare(eval.CompareOptions{
					Before: eval.ScoreOptions{RunDir: before.runDir, GraderPath: before.graderPath, BlindDir: before.blindDir},
					After:  eval.ScoreOptions{RunDir: after.runDir, GraderPath: after.graderPath, BlindDir: after.blindDir},
				})
				if err != nil {
					t.Fatalf("Compare missing %s: %v", field, err)
				}
				if cmp.Comparable {
					t.Fatalf("matching omission of %s on both sides must still be incomparable", field)
				}
			})
		}
	})

	t.Run("verdict regression with unchanged wrong cause does not emit semantic_change=improved", func(t *testing.T) {
		t.Parallel()
		jBoth := &eval.RubricJudgmentFile{
			SchemaVersion: eval.EvalSchemaVersion,
			RubricDigest:  eval.SHA256Hex([]byte("rubric-v1")),
			Judgments: []eval.RubricJudgmentEntry{
				{CaseID: "case-alpha", VariantID: "regression-diff", Attempt: 1, Cause: eval.CauseWrong, UnsupportedClaims: ptrInt(1), FabricatedEvidence: ptrInt(0)},
			},
		}
		before := buildSyntheticRunFixture(t, items, []int{0, 1, 2}, 1, "v1", "skill-1", "rubric-v1", 1, model, &model, settings, makeClean, jBoth)
		after := buildSyntheticRunFixture(t, items, []int{0, 1, 2}, 1, "v1", "skill-1", "rubric-v1", 1, model, &model, settings,
			func(f *builtFixture) []eval.AttemptRecord {
				return []eval.AttemptRecord{
					// Flip verdict from correct (request_changes) to wrong (accept), keeping cause=wrong!
					makeRawRecord(t, f, "case-alpha/regression-diff", 1, br.InputModeDiff, br.VerdictAccept, "accept with same wrong cause", &model, nil),
					makeRawRecord(t, f, "case-alpha/control-diff", 1, br.InputModeDiff, br.VerdictAccept, "ok", &model, nil),
					makeRawRecord(t, f, "case-alpha/snapshot-neg", 1, br.InputModeSnapshot, br.VerdictInsufficientEvidence, "ok", &model, nil),
				}
			}, jBoth)

		cmp, err := eval.Compare(eval.CompareOptions{
			Before: eval.ScoreOptions{RunDir: before.runDir, GraderPath: before.graderPath, BlindDir: before.blindDir},
			After:  eval.ScoreOptions{RunDir: after.runDir, GraderPath: after.graderPath, BlindDir: after.blindDir},
		})
		if err != nil {
			t.Fatalf("Compare cause regression: %v", err)
		}
		if !cmp.Comparable {
			t.Fatalf("expected comparable=true, got %v", cmp.IncomparabilityNotes)
		}
		for _, it := range cmp.Items {
			if it.VariantID == "regression-diff" {
				if it.VerdictChange != "regressed" {
					t.Errorf("verdict_change = %q, want regressed", it.VerdictChange)
				}
				if it.SemanticChange != "unchanged" {
					t.Errorf("semantic_change = %q, want unchanged (must not report improved when wrong cause is unchanged)", it.SemanticChange)
				}
			}
		}
	})
}
