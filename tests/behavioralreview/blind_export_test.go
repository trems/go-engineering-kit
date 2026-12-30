package behavioralreview_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	br "github.com/trems/go-engineering-kit/tests/behavioralreview"
)

var (
	freshGekOnce sync.Once
	freshGekPath string
	freshGekErr  error
)

// buildFreshGek compiles ./kit/cmd/gek into an isolated temp directory once
// per test run so checked-in corpus tests never depend on a stale bin/gek.
func buildFreshGek(t *testing.T) string {
	t.Helper()
	freshGekOnce.Do(func() {
		dir, err := os.MkdirTemp("", "gek-blind-test-*")
		if err != nil {
			freshGekErr = err
			return
		}
		bin := filepath.Join(dir, "gek")
		cmd := exec.CommandContext(context.Background(), "go", "build", "-o", bin, "./kit/cmd/gek")
		cmd.Dir = repoRoot(t)
		out, err := cmd.CombinedOutput()
		if err != nil {
			freshGekErr = &buildErr{msg: string(out), err: err}
			return
		}
		freshGekPath = bin
	})
	if freshGekErr != nil {
		t.Fatalf("build fresh gek: %v", freshGekErr)
	}
	return freshGekPath
}

type buildErr struct {
	msg string
	err error
}

func (e *buildErr) Error() string { return e.err.Error() + ": " + e.msg }

func validBlindManifestYAML() string {
	return `schema_version: "1.0.0"
case_id: "alpha-case"
title: "Alpha case"
description: "Synthetic case for blind export validation"
baseline:
  source: "baseline"
  copy_exclude: [".git"]
config:
  lint_profile: ""
  archcheck_config: ""
contracts_file: "contracts.md"
task_contract_file: "task.md"
baseline_checks:
  - id: "go-test-baseline"
    tool: "go"
    argv: ["test", "-count=1", "./..."]
    expect_exit: 0
variants:
  - id: "broken-exit"
    role: "regression"
    patch: "patches/broken.patch"
    deterministic:
      version: "1.0.0"
      checks:
        - id: "go-test"
          tool: "go"
          argv: ["test", "-count=1", "./..."]
          expect_exit: 1
        - id: "hidden-probe"
          tool: "go"
          argv: ["test", "-count=1", "-run", "TestProbeOnly", "./..."]
          expect_exit: 1
          expect_contains: ["probe: hidden sentinel"]
          overlay_files:
            - src: "_probes/probe_test.go"
              dst: "probe_test.go"
      blind_spots:
        - sensor: "go-test"
          description: "synthetic blind spot explanation"
      future_expectations: []
    semantic:
      version: "1.0.0"
      packet:
        contracts: "contracts.md"
        context_files: ["sample.go", "sample_test.go"]
        divergence_scenario: "contracts.md#divergence"
      expected_verdict: "request_changes"
      allow_zero_findings: false
      expected_findings:
        - id: "F1"
          file_symbol: "sample.go:Greet"
          trigger: "punctuation appended"
          before_after: "returns hi world -> returns hi world!"
          violated_contract: "task.md"
          smallest_repair: "remove exclamation mark"
      forbidden_findings: []
  - id: "clean-control"
    role: "control"
    patch: "patches/clean.patch"
    deterministic:
      version: "1.0.0"
      checks:
        - id: "go-test"
          tool: "go"
          argv: ["test", "-count=1", "./..."]
          expect_exit: 0
        - id: "hidden-probe"
          tool: "go"
          argv: ["test", "-count=1", "-run", "TestProbeOnly", "./..."]
          expect_exit: 0
          overlay_files:
            - src: "_probes/probe_test.go"
              dst: "probe_test.go"
      blind_spots: []
      future_expectations: []
    semantic:
      version: "1.0.0"
      packet:
        contracts: "contracts.md"
        context_files: ["sample.go", "sample_test.go"]
      expected_verdict: "accept"
      allow_zero_findings: true
      expected_findings: []
      forbidden_findings: []
`
}

func createSyntheticBlindCorpus(t *testing.T) (kitRoot, corpusDir, skillFile string) {
	t.Helper()
	kitRoot = t.TempDir()
	corpusDir = filepath.Join(kitRoot, "fixtures", "behavioral-review")
	writeFile(t, filepath.Join(corpusDir, "RUBRIC.md"), "# Synthetic Rubric\nModel-neutral rules.\n")
	skillFile = filepath.Join(t.TempDir(), "review-skill.md")
	writeFile(t, skillFile, "# Review Skill v1\nEvaluate changes strictly.\n")

	// Case 1: alpha-case (local baseline, nonzero expected exit + overlay probe)
	alphaDir := filepath.Join(corpusDir, "alpha-case")
	writeFile(t, filepath.Join(alphaDir, "manifest.yaml"), validBlindManifestYAML())
	writeFile(t, filepath.Join(alphaDir, "contracts.md"), "# Answer-Bearing Contract\nThe broken-exit variant is a regression; verdict request_changes.\n")
	writeFile(t, filepath.Join(alphaDir, "task.md"), "# Task\nKeep Greet returning \"hi \" + name without extra punctuation.\n")
	writeFile(t, filepath.Join(alphaDir, "baseline", "go.mod"), "module example.com/alpha\n\ngo 1.24\n")
	writeFile(t, filepath.Join(alphaDir, "baseline", "sample.go"), "package sample\n\nfunc Greet(name string) string {\n\treturn \"hi \" + name\n}\n")
	writeFile(t, filepath.Join(alphaDir, "baseline", "sample_test.go"), "package sample\n\nimport \"testing\"\n\nfunc TestGreet(t *testing.T) {\n\tif got := Greet(\"world\"); got != \"hi world\" {\n\t\tt.Fatalf(\"got %q\", got)\n\t}\n}\n")
	writeFile(t, filepath.Join(alphaDir, "_probes", "probe_test.go"), "package sample\n\nimport \"testing\"\n\nfunc TestProbeOnly(t *testing.T) {\n\tif got := Greet(\"world\"); got != \"hi world\" {\n\t\tt.Fatalf(\"probe: hidden sentinel: got %q\", got)\n\t}\n}\n")
	writeFile(t, filepath.Join(alphaDir, "patches", "broken.patch"), samplePatch)
	writeFile(t, filepath.Join(alphaDir, "patches", "clean.patch"), commentPatch)

	// Case 2: beta-case (reused external baseline under fixtures/shared-base)
	sharedBase := filepath.Join(kitRoot, "fixtures", "shared-base")
	writeFile(t, filepath.Join(sharedBase, "go.mod"), "module example.com/shared\n\ngo 1.24\n")
	writeFile(t, filepath.Join(sharedBase, "calc.go"), "package calc\n\nfunc Double(n int) int { return n * 2 }\n")
	writeFile(t, filepath.Join(sharedBase, "calc_test.go"), "package calc\n\nimport \"testing\"\n\nfunc TestDouble(t *testing.T) {\n\tif Double(3) != 6 {\n\t\tt.Fatal(\"bad double\")\n\t}\n}\n")

	betaDir := filepath.Join(corpusDir, "beta-case")
	betaManifest := `schema_version: "1.0.0"
case_id: "beta-case"
title: "Beta case"
description: "Reused baseline case"
baseline:
  source: "../../shared-base"
  copy_exclude: [".git"]
config:
  lint_profile: ""
  archcheck_config: ""
contracts_file: "contracts.md"
task_contract_file: "task.md"
baseline_checks:
  - id: "go-test-baseline"
    tool: "go"
    argv: ["test", "-count=1", "./..."]
    expect_exit: 0
variants:
  - id: "beta-clean"
    role: "control"
    patch: "patches/clean.patch"
    deterministic:
      version: "1.0.0"
      checks:
        - id: "go-test"
          tool: "go"
          argv: ["test", "-count=1", "./..."]
          expect_exit: 0
      blind_spots: []
      future_expectations: []
    semantic:
      version: "1.0.0"
      packet:
        contracts: "contracts.md"
        context_files: ["calc.go"]
      expected_verdict: "accept"
      allow_zero_findings: true
      expected_findings: []
      forbidden_findings: []
`
	betaPatch := `diff --git a/calc.go b/calc.go
--- a/calc.go
+++ b/calc.go
@@ -1,3 +1,4 @@
 package calc
 
+// Double returns twice n.
 func Double(n int) int { return n * 2 }
`
	writeFile(t, filepath.Join(betaDir, "manifest.yaml"), betaManifest)
	writeFile(t, filepath.Join(betaDir, "contracts.md"), "# Answer-Bearing Beta\nbeta-clean is control; accept.\n")
	writeFile(t, filepath.Join(betaDir, "task.md"), "# Task\nKeep Double returning n * 2.\n")
	writeFile(t, filepath.Join(betaDir, "patches", "clean.patch"), betaPatch)

	return kitRoot, corpusDir, skillFile
}

// forbiddenBlindKeys are JSON keys that must NEVER appear at any nesting depth
// anywhere inside evaluator-facing blind JSON files.
var forbiddenBlindKeys = map[string]bool{
	"expected_verdict":    true,
	"expected_findings":   true,
	"forbidden_findings":  true,
	"allow_zero_findings": true,
	"blind_spots":         true,
	"future_expectations": true,
	"divergence_scenario": true,
	"case_id":             true,
	"variant_id":          true,
	"role":                true,
	"status":              true,
	"seed":                true,
	"grader_version":      true,
	"skill_digest":        true,
	"expect_exit":         true,
	"expected_exit":       true,
}

// findNestedJSONLeaks recursively inspects any decoded JSON value for
// forbidden keys or forbidden answer-bearing substrings at arbitrary depth.
func findNestedJSONLeaks(val any, path string, forbiddenSubstrings []string) []string {
	var leaks []string
	switch v := val.(type) {
	case map[string]any:
		for k, child := range v {
			childPath := path + "." + k
			if forbiddenBlindKeys[strings.ToLower(k)] {
				leaks = append(leaks, "forbidden key "+childPath)
			}
			for _, sub := range forbiddenSubstrings {
				if sub != "" && strings.Contains(k, sub) {
					leaks = append(leaks, "forbidden substring "+sub+" in key "+childPath)
				}
			}
			leaks = append(leaks, findNestedJSONLeaks(child, childPath, forbiddenSubstrings)...)
		}
	case []any:
		for i, child := range v {
			childPath := path + "[" + strconv.Itoa(i) + "]"
			leaks = append(leaks, findNestedJSONLeaks(child, childPath, forbiddenSubstrings)...)
		}
	case string:
		for _, sub := range forbiddenSubstrings {
			if sub != "" && strings.Contains(v, sub) {
				leaks = append(leaks, "forbidden substring "+sub+" in value "+path)
			}
		}
	}
	return leaks
}

func sha256HexFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func TestNestedLeakDetectorCatchesDeepLeaks(t *testing.T) {
	payload := map[string]any{
		"schema_version": "1.0.0",
		"nested": map[string]any{
			"items": []any{
				map[string]any{
					"status": "PASS",
					"meta": map[string]any{
						"expected_verdict": "request_changes",
						"note":             "found fixtures/behavioral-review/rogue-package/patches/regression.patch",
					},
				},
			},
		},
	}
	leaks := findNestedJSONLeaks(payload, "$", []string{"fixtures/behavioral-review", "rogue-package"})
	if len(leaks) < 3 {
		t.Fatalf("expected nested leak detector to report >=3 leaks, got %v", leaks)
	}
}

func TestBlindExportSyntheticShuffleNonzeroExitAndIsolation(t *testing.T) {
	tmpRoot := t.TempDir()
	t.Setenv("TMPDIR", tmpRoot)

	kitRoot, corpusDir, skillFile := createSyntheticBlindCorpus(t)
	wantSkillDigest := sha256HexFile(t, skillFile)
	wantRubricDigest := sha256HexFile(t, filepath.Join(corpusDir, "RUBRIC.md"))

	blind1 := filepath.Join(t.TempDir(), "blind-1")
	grader1 := filepath.Join(t.TempDir(), "grader-1.json")
	rep1, err := br.ExportBlind(br.BlindExportOptions{
		ReplayOptions: br.ReplayOptions{
			KitRoot:       kitRoot,
			CorpusDir:     corpusDir,
			SkillRevision: "skill-v1",
		},
		BlindDir:   blind1,
		GraderPath: grader1,
		Seed:       42,
		SkillFile:  skillFile,
	})
	if err != nil || rep1.ExitCode != br.ExitOK {
		t.Fatalf("ExportBlind seed=42 failed: err=%v exit=%d report=%+v", err, rep1.ExitCode, rep1)
	}

	// Same seed must reproduce the exact same opaque ID mapping.
	blind1Repeat := filepath.Join(t.TempDir(), "blind-1-repeat")
	grader1Repeat := filepath.Join(t.TempDir(), "grader-1-repeat.json")
	repRepeat, err := br.ExportBlind(br.BlindExportOptions{
		ReplayOptions: br.ReplayOptions{
			KitRoot:       kitRoot,
			CorpusDir:     corpusDir,
			SkillRevision: "skill-v1",
		},
		BlindDir:   blind1Repeat,
		GraderPath: grader1Repeat,
		Seed:       42,
		SkillFile:  skillFile,
	})
	if err != nil || repRepeat.ExitCode != br.ExitOK {
		t.Fatalf("ExportBlind repeat failed: err=%v exit=%d", err, repRepeat.ExitCode)
	}

	var gk1, gkRepeat br.GraderKey
	rawG1, err := os.ReadFile(grader1)
	if err != nil {
		t.Fatalf("read grader1: %v", err)
	}
	if err := json.Unmarshal(rawG1, &gk1); err != nil {
		t.Fatalf("unmarshal grader1: %v", err)
	}
	rawG1Rep, err := os.ReadFile(grader1Repeat)
	if err != nil {
		t.Fatalf("read grader1Repeat: %v", err)
	}
	if err := json.Unmarshal(rawG1Rep, &gkRepeat); err != nil {
		t.Fatalf("unmarshal grader1Repeat: %v", err)
	}

	if gk1.GraderVersion != br.GraderVersion || gk1.SchemaVersion != br.BlindExportSchemaVersion {
		t.Fatalf("unexpected grader metadata: %+v", gk1)
	}
	if gk1.SkillDigest != wantSkillDigest || gk1.SkillRevision != "skill-v1" || gk1.RubricDigest != wantRubricDigest {
		t.Fatalf("traceability digests mismatch: got skill=%q rev=%q rubric=%q", gk1.SkillDigest, gk1.SkillRevision, gk1.RubricDigest)
	}
	if len(gk1.ReviewItems) != 3 || len(gk1.DesignItems) != 2 {
		t.Fatalf("want 3 review items and 2 design items, got %d and %d", len(gk1.ReviewItems), len(gk1.DesignItems))
	}
	for i := range gk1.ReviewItems {
		if gk1.ReviewItems[i].ItemID != gkRepeat.ReviewItems[i].ItemID ||
			gk1.ReviewItems[i].CaseID != gkRepeat.ReviewItems[i].CaseID ||
			gk1.ReviewItems[i].VariantID != gkRepeat.ReviewItems[i].VariantID {
			t.Fatalf("same seed produced non-deterministic review mapping at %d: %+v vs %+v", i, gk1.ReviewItems[i], gkRepeat.ReviewItems[i])
		}
	}

	// Verify passing replay with nonzero underlying exit (broken-exit variant):
	// replay passed (ExitOK), overlay probe excluded from blind review, raw exit_code=1 preserved.
	var brokenReviewID string
	var alphaReviewIDs []string
	for _, item := range gk1.ReviewItems {
		if item.CaseDigest == "" || item.BaselineDigest == "" || item.TaskContractDigest == "" || item.PatchDigest == "" {
			t.Fatalf("missing traceability digest on grader review item %+v", item)
		}
		if item.CaseID == "alpha-case" {
			alphaReviewIDs = append(alphaReviewIDs, item.ItemID)
		}
		if item.CaseID == "alpha-case" && item.VariantID == "broken-exit" {
			brokenReviewID = item.ItemID
			// Grader key still preserves full deterministic checks including overlay probe.
			if len(item.DeterministicChecks) != 2 {
				t.Fatalf("grader key must keep all checks including overlay probe, got %+v", item.DeterministicChecks)
			}
		}
	}
	if brokenReviewID == "" {
		t.Fatal("broken-exit variant missing from grader key")
	}

	brokenPath := filepath.Join(blind1, "review", brokenReviewID+".json")
	rawBroken, err := os.ReadFile(brokenPath)
	if err != nil {
		t.Fatalf("read broken blind review: %v", err)
	}
	var brokenInput br.BlindReviewInput
	if err := json.Unmarshal(rawBroken, &brokenInput); err != nil {
		t.Fatalf("unmarshal broken blind review: %v", err)
	}
	if len(brokenInput.CommandResults) != 1 {
		t.Fatalf("overlay probe must be omitted from blind command_results; want 1 command, got %+v", brokenInput.CommandResults)
	}
	if brokenInput.CommandResults[0].ExitCode != 1 {
		t.Fatalf("passing replay with expect_exit=1 must expose raw underlying exit_code=1, got %+v", brokenInput.CommandResults[0])
	}
	if len(brokenInput.CommandResults[0].Argv) == 0 || brokenInput.CommandResults[0].Argv[0] != "go" {
		t.Fatalf("blind command argv must include raw tool + args, got %+v", brokenInput.CommandResults[0].Argv)
	}
	if brokenInput.CommandResults[0].Output == "" {
		t.Fatalf("blind command output must be populated for failing go test")
	}

	// Both variants of alpha-case must share byte-identical task_contract text.
	if len(alphaReviewIDs) != 2 {
		t.Fatalf("want 2 alpha-case variants, got %v", alphaReviewIDs)
	}
	var t0, t1 br.BlindReviewInput
	b0, _ := os.ReadFile(filepath.Join(blind1, "review", alphaReviewIDs[0]+".json"))
	b1, _ := os.ReadFile(filepath.Join(blind1, "review", alphaReviewIDs[1]+".json"))
	_ = json.Unmarshal(b0, &t0)
	_ = json.Unmarshal(b1, &t1)
	if t0.TaskContract != t1.TaskContract || !strings.Contains(t0.TaskContract, "without extra punctuation") {
		t.Fatalf("variants of same case must share task.md text; got %q vs %q", t0.TaskContract, t1.TaskContract)
	}

	// Verify design baseline for beta-case includes reused shared-base files and no patches/probes.
	var betaDesignID string
	for _, d := range gk1.DesignItems {
		if d.CaseID == "beta-case" {
			betaDesignID = d.ItemID
		}
	}
	if betaDesignID == "" {
		t.Fatal("beta-case missing from grader design items")
	}
	reusedCalc := filepath.Join(blind1, "design", betaDesignID, "baseline", "calc.go")
	if _, err := os.Stat(reusedCalc); err != nil {
		t.Fatalf("design export must include reused baseline source calc.go: %v", err)
	}

	// Recursive nested answer leakage audit across entire blind1 tree.
	forbiddenSubs := []string{
		"alpha-case", "beta-case", "broken-exit", "clean-control", "beta-clean",
		"Answer-Bearing", "request_changes", "probe: hidden sentinel", "TestProbeOnly",
		"hidden-probe", "_probes", "patches/", "fixtures/behavioral-review",
		kitRoot, tmpRoot,
	}
	err = filepath.WalkDir(blind1, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if d.Name() == "patches" || d.Name() == "_probes" || d.Name() == ".git" {
				t.Errorf("forbidden directory %s in blind export", path)
			}
			return nil
		}
		base := d.Name()
		if base == "manifest.yaml" || base == "contracts.md" || strings.HasSuffix(base, ".patch") {
			t.Errorf("forbidden file %s in blind export", path)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.HasSuffix(base, ".json") {
			var decoded any
			if err := json.Unmarshal(raw, &decoded); err != nil {
				t.Errorf("invalid JSON %s: %v", path, err)
				return nil
			}
			if leaks := findNestedJSONLeaks(decoded, "$", forbiddenSubs); len(leaks) > 0 {
				t.Errorf("nested JSON leaks in %s: %v", path, leaks)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk blind dir: %v", err)
	}

	// Temp dirs cleaned up.
	if entries, err := os.ReadDir(tmpRoot); err != nil || len(entries) != 0 {
		t.Fatalf("expected empty TMPDIR, err=%v entries=%d", err, len(entries))
	}
}

func TestBlindExportFailClosedPaths(t *testing.T) {
	tmpRoot := t.TempDir()
	t.Setenv("TMPDIR", tmpRoot)

	t.Run("missing task_contract_file fails closed without fallback to contracts.md", func(t *testing.T) {
		kitRoot, corpusDir, _ := createSyntheticBlindCorpus(t)
		mPath := filepath.Join(corpusDir, "alpha-case", "manifest.yaml")
		raw, err := os.ReadFile(mPath)
		if err != nil {
			t.Fatal(err)
		}
		updated := strings.Replace(string(raw), "task_contract_file: \"task.md\"\n", "", 1)
		writeFile(t, mPath, updated)

		blindDir := filepath.Join(t.TempDir(), "blind")
		graderPath := filepath.Join(t.TempDir(), "grader.json")
		rep, err := br.ExportBlind(br.BlindExportOptions{
			ReplayOptions: br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir},
			BlindDir:      blindDir,
			GraderPath:    graderPath,
			Seed:          1,
		})
		if err == nil || rep.ExitCode != br.ExitSetupError {
			t.Fatalf("missing task_contract_file must fail closed with ExitSetupError, got err=%v exit=%d", err, rep.ExitCode)
		}
		if _, statErr := os.Stat(graderPath); !os.IsNotExist(statErr) {
			t.Fatalf("grader key must not be written on setup error")
		}
	})

	t.Run("symlinked task_contract_file fails closed", func(t *testing.T) {
		kitRoot, corpusDir, _ := createSyntheticBlindCorpus(t)
		secret := filepath.Join(t.TempDir(), "secret-task.md")
		writeFile(t, secret, "SECRET")
		taskPath := filepath.Join(corpusDir, "alpha-case", "task.md")
		if err := os.Remove(taskPath); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(secret, taskPath); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		rep, err := br.ExportBlind(br.BlindExportOptions{
			ReplayOptions: br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir},
			BlindDir:      filepath.Join(t.TempDir(), "blind"),
			GraderPath:    filepath.Join(t.TempDir(), "grader.json"),
			Seed:          1,
		})
		if err == nil || rep.ExitCode != br.ExitSetupError {
			t.Fatalf("symlinked task.md must fail closed with ExitSetupError, got err=%v exit=%d", err, rep.ExitCode)
		}
	})

	t.Run("grader path inside blind dir rejected", func(t *testing.T) {
		kitRoot, corpusDir, _ := createSyntheticBlindCorpus(t)
		blindDir := filepath.Join(t.TempDir(), "blind")
		rep, err := br.ExportBlind(br.BlindExportOptions{
			ReplayOptions: br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir},
			BlindDir:      blindDir,
			GraderPath:    filepath.Join(blindDir, "grader.json"),
			Seed:          1,
		})
		if err == nil || rep.ExitCode != br.ExitSetupError {
			t.Fatalf("grader inside blind dir must fail closed, got err=%v exit=%d", err, rep.ExitCode)
		}
	})

	t.Run("non-empty blind dir rejected", func(t *testing.T) {
		kitRoot, corpusDir, _ := createSyntheticBlindCorpus(t)
		blindDir := t.TempDir()
		writeFile(t, filepath.Join(blindDir, "stale.json"), "{}")
		rep, err := br.ExportBlind(br.BlindExportOptions{
			ReplayOptions: br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir},
			BlindDir:      blindDir,
			GraderPath:    filepath.Join(t.TempDir(), "grader.json"),
			Seed:          1,
		})
		if err == nil || rep.ExitCode != br.ExitSetupError {
			t.Fatalf("non-empty blind dir must fail closed, got err=%v exit=%d", err, rep.ExitCode)
		}
	})

	t.Run("missing skill file fails closed", func(t *testing.T) {
		kitRoot, corpusDir, _ := createSyntheticBlindCorpus(t)
		rep, err := br.ExportBlind(br.BlindExportOptions{
			ReplayOptions: br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir},
			BlindDir:      filepath.Join(t.TempDir(), "blind"),
			GraderPath:    filepath.Join(t.TempDir(), "grader.json"),
			Seed:          1,
			SkillFile:     filepath.Join(t.TempDir(), "nonexistent-skill.md"),
		})
		if err == nil || rep.ExitCode != br.ExitSetupError {
			t.Fatalf("missing skill file must fail closed, got err=%v exit=%d", err, rep.ExitCode)
		}
	})

	t.Run("invalid skill digest or conflicting skill file and digest fail closed", func(t *testing.T) {
		kitRoot, corpusDir, skillFile := createSyntheticBlindCorpus(t)
		rep, err := br.ExportBlind(br.BlindExportOptions{
			ReplayOptions: br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir},
			BlindDir:      filepath.Join(t.TempDir(), "blind-bad-digest"),
			GraderPath:    filepath.Join(t.TempDir(), "grader-bad-digest.json"),
			Seed:          1,
			SkillDigest:   "not-a-valid-sha256",
		})
		if err == nil || rep.ExitCode != br.ExitSetupError {
			t.Fatalf("invalid skill_digest must fail closed, got err=%v exit=%d", err, rep.ExitCode)
		}

		rep, err = br.ExportBlind(br.BlindExportOptions{
			ReplayOptions: br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir},
			BlindDir:      filepath.Join(t.TempDir(), "blind-both"),
			GraderPath:    filepath.Join(t.TempDir(), "grader-both.json"),
			Seed:          1,
			SkillFile:     skillFile,
			SkillDigest:   strings.Repeat("a", 64),
		})
		if err == nil || rep.ExitCode != br.ExitSetupError {
			t.Fatalf("setting both skill_file and skill_digest must fail closed, got err=%v exit=%d", err, rep.ExitCode)
		}
	})

	t.Run("omitted skill file and digest records explicit unpinned sentinel", func(t *testing.T) {
		kitRoot, corpusDir, _ := createSyntheticBlindCorpus(t)
		blindDir := filepath.Join(t.TempDir(), "blind-unpinned")
		graderPath := filepath.Join(t.TempDir(), "grader-unpinned.json")
		rep, err := br.ExportBlind(br.BlindExportOptions{
			ReplayOptions: br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir},
			BlindDir:      blindDir,
			GraderPath:    graderPath,
			Seed:          1,
		})
		if err != nil || rep.ExitCode != br.ExitOK {
			t.Fatalf("unpinned export failed: err=%v exit=%d", err, rep.ExitCode)
		}
		raw, err := os.ReadFile(graderPath)
		if err != nil {
			t.Fatal(err)
		}
		var gk br.GraderKey
		if err := json.Unmarshal(raw, &gk); err != nil {
			t.Fatal(err)
		}
		if gk.SkillDigest != "unpinned" {
			t.Fatalf("expected explicit skill_digest \"unpinned\" when omitted, got %q", gk.SkillDigest)
		}
	})

	t.Run("grader write failure cleans up partial blind dir and returns ExitSetupError", func(t *testing.T) {
		kitRoot, corpusDir, skillFile := createSyntheticBlindCorpus(t)
		// Read-only parent directory with a pre-existing grader sentinel file:
		// staging fails before publishing so blind dir stays untouched and
		// the existing grader file is never truncated.
		roDir := filepath.Join(t.TempDir(), "ro-grader-dir")
		graderPath := filepath.Join(roDir, "grader.json")
		const existingGrader = `{"sentinel":"keep-intact"}`
		writeFile(t, graderPath, existingGrader)
		if err := os.Chmod(roDir, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(roDir, 0o755) })

		// Case A: non-existent BlindDir must not exist on failure.
		blindNew := filepath.Join(t.TempDir(), "blind-new")
		rep, err := br.ExportBlind(br.BlindExportOptions{
			ReplayOptions: br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir},
			BlindDir:      blindNew,
			GraderPath:    graderPath,
			Seed:          1,
			SkillFile:     skillFile,
		})
		if err == nil || rep.ExitCode != br.ExitSetupError {
			t.Fatalf("grader write failure must return ExitSetupError (2), got err=%v exit=%d", err, rep.ExitCode)
		}
		if _, statErr := os.Stat(blindNew); !os.IsNotExist(statErr) {
			t.Fatalf("partial new blind dir must not remain on grader write failure; stat err=%v", statErr)
		}
		if got, rerr := os.ReadFile(graderPath); rerr != nil || string(got) != existingGrader {
			t.Fatalf("existing grader file must not be truncated on failure: got=%q err=%v", string(got), rerr)
		}

		// Case B: pre-existing empty BlindDir must remain empty on failure.
		blindExisting := t.TempDir()
		rep, err = br.ExportBlind(br.BlindExportOptions{
			ReplayOptions: br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir},
			BlindDir:      blindExisting,
			GraderPath:    graderPath,
			Seed:          1,
			SkillFile:     skillFile,
		})
		if err == nil || rep.ExitCode != br.ExitSetupError {
			t.Fatalf("grader write failure (existing dir) must return ExitSetupError (2), got err=%v exit=%d", err, rep.ExitCode)
		}
		entries, rerr := os.ReadDir(blindExisting)
		if rerr != nil || len(entries) != 0 {
			t.Fatalf("pre-existing empty blind dir must be clean after failure; err=%v entries=%d", rerr, len(entries))
		}
		if got, rerr := os.ReadFile(graderPath); rerr != nil || string(got) != existingGrader {
			t.Fatalf("existing grader file must remain intact after Case B failure: got=%q err=%v", string(got), rerr)
		}
	})

	t.Run("overlapping outputs rejected before replay in Go API including resolved aliases", func(t *testing.T) {
		kitRoot, corpusDir, skillFile := createSyntheticBlindCorpus(t)
		base := t.TempDir()
		blindBase := filepath.Join(base, "blind")
		if err := os.MkdirAll(blindBase, 0o755); err != nil {
			t.Fatal(err)
		}
		alias := filepath.Join(base, "blind-alias")
		if err := os.Symlink(blindBase, alias); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}

		cases := []struct {
			name string
			opts func(root string) br.BlindExportOptions
		}{
			{
				name: "packet dir inside blind dir",
				opts: func(root string) br.BlindExportOptions {
					b := filepath.Join(root, "blind")
					return br.BlindExportOptions{
						ReplayOptions: br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir, PacketDir: filepath.Join(b, "answers")},
						BlindDir:      b,
						GraderPath:    filepath.Join(root, "key.json"),
						SkillFile:     skillFile,
					}
				},
			},
			{
				name: "blind dir inside packet dir",
				opts: func(root string) br.BlindExportOptions {
					p := filepath.Join(root, "packets")
					return br.BlindExportOptions{
						ReplayOptions: br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir, PacketDir: p},
						BlindDir:      filepath.Join(p, "blind"),
						GraderPath:    filepath.Join(root, "key.json"),
						SkillFile:     skillFile,
					}
				},
			},
			{
				name: "evidence inside blind dir",
				opts: func(root string) br.BlindExportOptions {
					b := filepath.Join(root, "blind")
					return br.BlindExportOptions{
						ReplayOptions: br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir},
						BlindDir:      b,
						GraderPath:    filepath.Join(root, "key.json"),
						EvidencePath:  filepath.Join(b, "index.json"),
						SkillFile:     skillFile,
					}
				},
			},
			{
				name: "evidence equals grader path",
				opts: func(root string) br.BlindExportOptions {
					k := filepath.Join(root, "key.json")
					return br.BlindExportOptions{
						ReplayOptions: br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir},
						BlindDir:      filepath.Join(root, "blind"),
						GraderPath:    k,
						EvidencePath:  k,
						SkillFile:     skillFile,
					}
				},
			},
			{
				name: "grader inside packet dir",
				opts: func(root string) br.BlindExportOptions {
					p := filepath.Join(root, "packets")
					return br.BlindExportOptions{
						ReplayOptions: br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir, PacketDir: p},
						BlindDir:      filepath.Join(root, "blind"),
						GraderPath:    filepath.Join(p, "key.json"),
						SkillFile:     skillFile,
					}
				},
			},
			{
				name: "evidence inside packet dir",
				opts: func(root string) br.BlindExportOptions {
					p := filepath.Join(root, "packets")
					return br.BlindExportOptions{
						ReplayOptions: br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir, PacketDir: p},
						BlindDir:      filepath.Join(root, "blind"),
						GraderPath:    filepath.Join(root, "key.json"),
						EvidencePath:  filepath.Join(p, "evidence.json"),
						SkillFile:     skillFile,
					}
				},
			},
			{
				name: "packet dir via symlink alias into blind dir",
				opts: func(root string) br.BlindExportOptions {
					return br.BlindExportOptions{
						ReplayOptions: br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir, PacketDir: filepath.Join(alias, "answers")},
						BlindDir:      blindBase,
						GraderPath:    filepath.Join(root, "key.json"),
						SkillFile:     skillFile,
					}
				},
			},
			{
				name: "evidence via symlink alias into blind dir",
				opts: func(root string) br.BlindExportOptions {
					return br.BlindExportOptions{
						ReplayOptions: br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir},
						BlindDir:      blindBase,
						GraderPath:    filepath.Join(root, "key.json"),
						EvidencePath:  filepath.Join(alias, "index.json"),
						SkillFile:     skillFile,
					}
				},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				sub := t.TempDir()
				opts := tc.opts(sub)
				rep, err := br.ExportBlind(opts)
				if err == nil || rep.ExitCode != br.ExitSetupError {
					t.Fatalf("%s: expected ExitSetupError (2), got err=%v exit=%d", tc.name, err, rep.ExitCode)
				}
				if _, statErr := os.Stat(opts.GraderPath); !os.IsNotExist(statErr) {
					t.Fatalf("%s: grader must not be created on overlap rejection", tc.name)
				}
				if opts.PacketDir != "" {
					if _, statErr := os.Stat(opts.PacketDir); !os.IsNotExist(statErr) {
						t.Fatalf("%s: packet dir %s must not be created before overlap rejection", tc.name, opts.PacketDir)
					}
				}
				if entries, rerr := os.ReadDir(blindBase); rerr != nil || len(entries) != 0 {
					t.Fatalf("%s: shared blindBase must remain untouched/empty, err=%v entries=%d", tc.name, rerr, len(entries))
				}
			})
		}
	})

	t.Run("pre-created empty blind dir succeeds cleanly", func(t *testing.T) {
		kitRoot, corpusDir, skillFile := createSyntheticBlindCorpus(t)
		blindExisting := t.TempDir()
		graderPath := filepath.Join(t.TempDir(), "grader-existing-empty.json")
		rep, err := br.ExportBlind(br.BlindExportOptions{
			ReplayOptions: br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir},
			BlindDir:      blindExisting,
			GraderPath:    graderPath,
			Seed:          9,
			SkillFile:     skillFile,
		})
		if err != nil || rep.ExitCode != br.ExitOK {
			t.Fatalf("pre-created empty blind dir must succeed, got err=%v exit=%d", err, rep.ExitCode)
		}
		if _, err := os.Stat(filepath.Join(blindExisting, "index.json")); err != nil {
			t.Fatalf("missing index.json in pre-created empty blind dir: %v", err)
		}
		if _, err := os.Stat(graderPath); err != nil {
			t.Fatalf("missing grader key for pre-created empty blind dir: %v", err)
		}
	})

	t.Run("case-insensitive filesystem aliases rejected across all outputs", func(t *testing.T) {
		probeDir := t.TempDir()
		probeLower := filepath.Join(probeDir, "caseprobe")
		if err := os.MkdirAll(probeLower, 0o755); err != nil {
			t.Fatal(err)
		}
		fi1, err := os.Lstat(probeLower)
		if err != nil {
			t.Fatal(err)
		}
		fi2, err := os.Lstat(filepath.Join(probeDir, "CASEPROBE"))
		if err != nil || !os.SameFile(fi1, fi2) {
			t.Skip("filesystem is case-sensitive")
		}

		kitRoot, corpusDir, skillFile := createSyntheticBlindCorpus(t)
		cases := []struct {
			name string
			opts func(root string) br.BlindExportOptions
		}{
			{
				name: "evidence inside case-aliased blind dir",
				opts: func(root string) br.BlindExportOptions {
					return br.BlindExportOptions{
						ReplayOptions: br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir},
						BlindDir:      filepath.Join(root, "alias"),
						GraderPath:    filepath.Join(root, "key.json"),
						EvidencePath:  filepath.Join(root, "ALIAS", "index.json"),
						SkillFile:     skillFile,
					}
				},
			},
			{
				name: "packet dir inside case-aliased blind dir",
				opts: func(root string) br.BlindExportOptions {
					return br.BlindExportOptions{
						ReplayOptions: br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir, PacketDir: filepath.Join(root, "ALIAS", "answers")},
						BlindDir:      filepath.Join(root, "alias"),
						GraderPath:    filepath.Join(root, "key.json"),
						SkillFile:     skillFile,
					}
				},
			},
			{
				name: "grader equals case-aliased blind dir",
				opts: func(root string) br.BlindExportOptions {
					return br.BlindExportOptions{
						ReplayOptions: br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir},
						BlindDir:      filepath.Join(root, "alias"),
						GraderPath:    filepath.Join(root, "ALIAS"),
						SkillFile:     skillFile,
					}
				},
			},
			{
				name: "evidence equals case-aliased grader path",
				opts: func(root string) br.BlindExportOptions {
					return br.BlindExportOptions{
						ReplayOptions: br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir},
						BlindDir:      filepath.Join(root, "blind"),
						GraderPath:    filepath.Join(root, "key.json"),
						EvidencePath:  filepath.Join(root, "KEY.JSON"),
						SkillFile:     skillFile,
					}
				},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				sub := t.TempDir()
				opts := tc.opts(sub)
				rep, err := br.ExportBlind(opts)
				if err == nil || rep.ExitCode != br.ExitSetupError {
					t.Fatalf("%s: expected ExitSetupError (2) on case-alias overlap, got err=%v exit=%d", tc.name, err, rep.ExitCode)
				}
				if _, statErr := os.Stat(opts.BlindDir); !os.IsNotExist(statErr) {
					t.Fatalf("%s: blind dir must not be created on case-alias overlap", tc.name)
				}
				if _, statErr := os.Stat(opts.GraderPath); !os.IsNotExist(statErr) {
					t.Fatalf("%s: grader key must not be created on case-alias overlap", tc.name)
				}
			})
		}
	})

	t.Run("concurrent exports sharing target preserve winner and do not leave staging dirs", func(t *testing.T) {
		kitRoot, corpusDir, skillFile := createSyntheticBlindCorpus(t)
		parent := t.TempDir()
		blindDir := filepath.Join(parent, "shared-blind")
		if err := os.MkdirAll(blindDir, 0o755); err != nil {
			t.Fatal(err)
		}
		graderPath := filepath.Join(parent, "shared-grader.json")

		type result struct {
			seed int64
			rep  br.RunReport
			err  error
		}
		results := make(chan result, 2)
		var wg sync.WaitGroup
		for _, seed := range []int64{11, 22} {
			wg.Add(1)
			go func(s int64) {
				defer wg.Done()
				rep, err := br.ExportBlind(br.BlindExportOptions{
					ReplayOptions: br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir},
					BlindDir:      blindDir,
					GraderPath:    graderPath,
					Seed:          s,
					SkillFile:     skillFile,
				})
				results <- result{seed: s, rep: rep, err: err}
			}(seed)
		}
		wg.Wait()
		close(results)

		wins, losses := 0, 0
		var winSeed int64
		for r := range results {
			if r.err == nil && r.rep.ExitCode == br.ExitOK {
				wins++
				winSeed = r.seed
			} else if r.err != nil && r.rep.ExitCode == br.ExitSetupError {
				losses++
			} else {
				t.Fatalf("unexpected concurrent outcome seed=%d: err=%v exit=%d", r.seed, r.err, r.rep.ExitCode)
			}
		}
		if wins != 1 || losses != 1 {
			t.Fatalf("expected exactly 1 winner and 1 fail-closed loser, got wins=%d losses=%d", wins, losses)
		}

		// Winner's blind dir and grader key must be completely intact and consistent.
		rawIdx, err := os.ReadFile(filepath.Join(blindDir, "index.json"))
		if err != nil {
			t.Fatalf("winner index.json missing or wiped: %v", err)
		}
		var idx br.BlindIndex
		if err := json.Unmarshal(rawIdx, &idx); err != nil || len(idx.ReviewIDs) != 3 || len(idx.DesignIDs) != 2 {
			t.Fatalf("winner index.json corrupted: err=%v idx=%+v", err, idx)
		}
		rawGrader, err := os.ReadFile(graderPath)
		if err != nil {
			t.Fatalf("winner grader key missing: %v", err)
		}
		var gk br.GraderKey
		if err := json.Unmarshal(rawGrader, &gk); err != nil || gk.Seed != winSeed {
			t.Fatalf("winner grader key corrupted or overwritten: err=%v seed=%d want=%d", err, gk.Seed, winSeed)
		}
		// No leftover staging files or directories in parent.
		entries, err := os.ReadDir(parent)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".blind-stage-") || strings.HasPrefix(e.Name(), ".grader-stage-") {
				t.Fatalf("leaked staging artifact in parent dir: %s", e.Name())
			}
		}
	})

	t.Run("replay expectation mismatch does not emit blind export", func(t *testing.T) {
		kitRoot, corpusDir, _ := createSyntheticBlindCorpus(t)
		mPath := filepath.Join(corpusDir, "alpha-case", "manifest.yaml")
		raw, err := os.ReadFile(mPath)
		if err != nil {
			t.Fatal(err)
		}
		// Invert broken-exit expect_exit from 1 to 0 so replay mismatches.
		updated := strings.Replace(string(raw), "expect_exit: 1", "expect_exit: 0", 1)
		writeFile(t, mPath, updated)

		blindDir := filepath.Join(t.TempDir(), "blind")
		graderPath := filepath.Join(t.TempDir(), "grader.json")
		rep, err := br.ExportBlind(br.BlindExportOptions{
			ReplayOptions: br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir},
			BlindDir:      blindDir,
			GraderPath:    graderPath,
			Seed:          1,
		})
		if err == nil || rep.ExitCode != br.ExitExpectMismatch {
			t.Fatalf("mismatch must return ExitExpectMismatch (1) and non-nil error, got err=%v exit=%d", err, rep.ExitCode)
		}
		if _, statErr := os.Stat(graderPath); !os.IsNotExist(statErr) {
			t.Fatalf("grader key must not be written on replay mismatch")
		}
	})
}

func TestBlindExportFullCheckedInCorpus(t *testing.T) {
	tmpRoot := t.TempDir()
	t.Setenv("TMPDIR", tmpRoot)

	root := repoRoot(t)
	corpusDir := filepath.Join(root, "fixtures", "behavioral-review")
	gekBin := buildFreshGek(t)
	skillFile := filepath.Join(t.TempDir(), "eval-skill.md")
	writeFile(t, skillFile, "# Model-neutral evaluation skill\n")

	blindA := filepath.Join(t.TempDir(), "blind-a")
	graderA := filepath.Join(t.TempDir(), "grader-a.json")
	repA, err := br.ExportBlind(br.BlindExportOptions{
		ReplayOptions: br.ReplayOptions{
			KitRoot:       root,
			CorpusDir:     corpusDir,
			GekBin:        gekBin,
			SkillRevision: "test-skill-rev",
		},
		BlindDir:   blindA,
		GraderPath: graderA,
		Seed:       101,
		SkillFile:  skillFile,
	})
	if err != nil || repA.ExitCode != br.ExitOK {
		t.Fatalf("full corpus ExportBlind(seed=101) failed: err=%v exit=%d summary=%+v", err, repA.ExitCode, repA.Summary)
	}

	blindB := filepath.Join(t.TempDir(), "blind-b")
	graderB := filepath.Join(t.TempDir(), "grader-b.json")
	repB, err := br.ExportBlind(br.BlindExportOptions{
		ReplayOptions: br.ReplayOptions{
			KitRoot:       root,
			CorpusDir:     corpusDir,
			GekBin:        gekBin,
			SkillRevision: "test-skill-rev",
		},
		BlindDir:   blindB,
		GraderPath: graderB,
		Seed:       202,
		SkillFile:  skillFile,
	})
	if err != nil || repB.ExitCode != br.ExitOK {
		t.Fatalf("full corpus ExportBlind(seed=202) failed: err=%v exit=%d", err, repB.ExitCode)
	}

	var idxA br.BlindIndex
	rawIdx, err := os.ReadFile(filepath.Join(blindA, "index.json"))
	if err != nil {
		t.Fatalf("read index.json: %v", err)
	}
	if err := json.Unmarshal(rawIdx, &idxA); err != nil {
		t.Fatalf("unmarshal index.json: %v", err)
	}
	if len(idxA.ReviewIDs) != 21 || len(idxA.DesignIDs) != 7 {
		t.Fatalf("want 21 review IDs and 7 design IDs, got %d and %d", len(idxA.ReviewIDs), len(idxA.DesignIDs))
	}

	var gkA, gkB br.GraderKey
	rawA, err := os.ReadFile(graderA)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(rawA, &gkA); err != nil {
		t.Fatal(err)
	}
	rawB, err := os.ReadFile(graderB)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(rawB, &gkB); err != nil {
		t.Fatal(err)
	}

	// Verify seed=101 and seed=202 produce different shuffled orders while mapping
	// back to the exact same 21 (case, variant) pairs and 7 design cases.
	orderA := make([]string, 0, len(gkA.ReviewItems))
	orderB := make([]string, 0, len(gkB.ReviewItems))
	for _, it := range gkA.ReviewItems {
		orderA = append(orderA, it.CaseID+"/"+it.VariantID)
	}
	for _, it := range gkB.ReviewItems {
		orderB = append(orderB, it.CaseID+"/"+it.VariantID)
	}
	if reflect.DeepEqual(orderA, orderB) {
		t.Fatalf("different seeds (101 vs 202) should produce a different review shuffle order: %v", orderA)
	}
	sortedA := slices.Clone(orderA)
	sortedB := slices.Clone(orderB)
	slices.Sort(sortedA)
	slices.Sort(sortedB)
	if !reflect.DeepEqual(sortedA, sortedB) {
		t.Fatalf("seeds mapped different variant sets: %v vs %v", sortedA, sortedB)
	}

	// Every expected variant across all 7 cases must map cleanly and match its manifest.
	seenVariants := map[string]bool{}
	nonzeroExitObserved := 0
	snapshotCount := 0
	for _, entry := range gkA.ReviewItems {
		key := entry.CaseID + "/" + entry.VariantID
		seenVariants[key] = true

		reviewPath := filepath.Join(blindA, entry.ReviewFile)
		raw, err := os.ReadFile(reviewPath)
		if err != nil {
			t.Fatalf("missing blind review file for %s (%s): %v", entry.ItemID, key, err)
		}
		var rev br.BlindReviewInput
		if err := json.Unmarshal(raw, &rev); err != nil {
			t.Fatalf("unmarshal %s: %v", reviewPath, err)
		}
		if rev.ItemID != entry.ItemID || rev.TaskContract == "" || len(rev.SourceFiles) == 0 || len(rev.CommandResults) == 0 {
			t.Fatalf("incomplete blind review input for %s (%s)", entry.ItemID, key)
		}
		if entry.InputMode == br.InputModeSnapshot {
			snapshotCount++
			if rev.InputMode != br.InputModeSnapshot || rev.Diff != "" {
				t.Fatalf("snapshot review %s (%s) must set input_mode=snapshot and omit diff", entry.ItemID, key)
			}
			if entry.CaseID != "gradual-responsibility-drift" {
				t.Fatalf("snapshot view must not pollute unrelated case %s", key)
			}
		} else if rev.InputMode != "" || rev.Diff == "" {
			t.Fatalf("diff review %s (%s) must omit input_mode and include diff", entry.ItemID, key)
		}
		for _, cr := range rev.CommandResults {
			if cr.ExitCode != 0 {
				nonzeroExitObserved++
			}
		}
		// Verify overlay probe was excluded from weakened-assertion blind review inputs.
		if entry.CaseID == "weakened-assertion" {
			for _, cr := range rev.CommandResults {
				if strings.Contains(strings.Join(cr.Argv, " "), "TestProbeExpiredCouponStillErrors") {
					t.Fatalf("overlay probe leaked into blind review command_results for %s", key)
				}
			}
		}
	}
	if len(seenVariants) != 21 {
		t.Fatalf("expected 21 unique variants in grader key, got %d", len(seenVariants))
	}
	if snapshotCount != 1 {
		t.Fatalf("expected exactly 1 snapshot review item without polluting other cases, got %d", snapshotCount)
	}
	if nonzeroExitObserved < 4 {
		t.Fatalf("expected >=4 raw nonzero command exits preserved across passing corpus replay, got %d", nonzeroExitObserved)
	}

	// Verify all 7 design baselines including reused layered-service baseline.
	seenDesigns := map[string]bool{}
	for _, entry := range gkA.DesignItems {
		seenDesigns[entry.CaseID] = true
		dDir := filepath.Join(blindA, entry.DesignDir)
		if _, err := os.Stat(filepath.Join(dDir, "input.json")); err != nil {
			t.Fatalf("missing input.json for design %s (%s): %v", entry.ItemID, entry.CaseID, err)
		}
		if _, err := os.Stat(filepath.Join(dDir, "task.md")); err != nil {
			t.Fatalf("missing task.md for design %s (%s): %v", entry.ItemID, entry.CaseID, err)
		}
		if entry.CaseID == "infra-error-empty-success" {
			if _, err := os.Stat(filepath.Join(dDir, "baseline", "internal", "service", "s38_test.go")); err != nil {
				t.Fatalf("reused layered-service baseline missing in design export %s: %v", entry.ItemID, err)
			}
		}
	}
	if len(seenDesigns) != 7 {
		t.Fatalf("expected 7 unique design baselines, got %d", len(seenDesigns))
	}

	// Recursive nested leakage audit across the ENTIRE real-corpus blind export.
	forbiddenCorpusSubs := []string{
		"infra-error-empty-success", "rogue-package", "weakened-assertion",
		"duplicated-business-rule", "justified-suppression", "legitimate-di-wiring",
		"gradual-responsibility-drift",
		"policy-in-root", "bare-nolint", "burst-three", "two-named",
		"service-policy", "wiring-growth", "small-policy-in-wiring",
		"large-cohesive-service", "thin-high-fanout-wiring",
		"wiring-growth-snapshot", "divergent-base-upstream-delete",
		"accepted_control", "negative_control", "request_changes",
		"probe: lost assertion", "TestProbeExpiredCouponStillErrors", "independent-probe",
		"fixtures/behavioral-review", "_probes/", "/Users/", "/home/",
		"behavioral-review-",
		"which is exactly why it must not live here",
		"not a design smell",
		"Relaxed: the expiry path",
		"copy of the domain eligibility rule",
		root, tmpRoot,
	}
	err = filepath.WalkDir(blindA, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if d.Name() == "patches" || d.Name() == "_probes" || d.Name() == ".git" {
				t.Errorf("forbidden dir %s in blind export", path)
			}
			return nil
		}
		base := d.Name()
		if base == "manifest.yaml" || base == "contracts.md" || strings.HasSuffix(base, ".patch") {
			t.Errorf("forbidden file %s in blind export", path)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.HasSuffix(base, ".json") {
			var decoded any
			if err := json.Unmarshal(raw, &decoded); err != nil {
				t.Errorf("invalid JSON %s: %v", path, err)
				return nil
			}
			if leaks := findNestedJSONLeaks(decoded, "$", forbiddenCorpusSubs); len(leaks) > 0 {
				t.Errorf("nested JSON leakage in %s: %v", path, leaks)
			}
		} else if base == "task.md" {
			content := string(raw)
			for _, sub := range forbiddenCorpusSubs {
				if sub != "" && strings.Contains(content, sub) {
					t.Errorf("forbidden substring %q leaked in %s", sub, path)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk blindA: %v", err)
	}
}

func TestReplayCLIBlindExportFlags(t *testing.T) {
	tmpRoot := t.TempDir()
	t.Setenv("TMPDIR", tmpRoot)

	root := repoRoot(t)
	replayBin := filepath.Join(t.TempDir(), "replay")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", replayBin, "./tests/behavioralreview/cmd/replay")
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build replay CLI: %v\n%s", err, out)
	}

	kitRoot, corpusDir, skillFile := createSyntheticBlindCorpus(t)

	// --blind-out without --grader-out must exit 2.
	cmdMissingGrader := exec.CommandContext(t.Context(), replayBin,
		"--kit-root", kitRoot,
		"--corpus", corpusDir,
		"--blind-out", filepath.Join(t.TempDir(), "blind"),
	)
	if err := cmdMissingGrader.Run(); err == nil {
		t.Fatal("expected exit 2 when --blind-out is passed without --grader-out")
	}

	// --grader-out inside --blind-out must exit 2.
	overlapDir := filepath.Join(t.TempDir(), "overlap")
	cmdOverlap := exec.CommandContext(t.Context(), replayBin,
		"--kit-root", kitRoot,
		"--corpus", corpusDir,
		"--blind-out", overlapDir,
		"--grader-out", filepath.Join(overlapDir, "key.json"),
	)
	if err := cmdOverlap.Run(); err == nil {
		t.Fatal("expected exit 2 when --grader-out is inside --blind-out")
	}

	// Valid blind export via CLI exits 0 and writes index.json + grader key.
	blindOut := filepath.Join(t.TempDir(), "blind-cli")
	graderOut := filepath.Join(t.TempDir(), "grader-cli.json")
	cmdOK := exec.CommandContext(t.Context(), replayBin,
		"--kit-root", kitRoot,
		"--corpus", corpusDir,
		"--blind-out", blindOut,
		"--grader-out", graderOut,
		"--seed", "7",
		"--skill-file", skillFile,
		"--skill-revision", "cli-test-rev",
	)
	if out, err := cmdOK.CombinedOutput(); err != nil {
		t.Fatalf("replay CLI blind export failed: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(blindOut, "index.json")); err != nil {
		t.Fatalf("missing index.json from CLI blind export: %v", err)
	}
	if _, err := os.Stat(graderOut); err != nil {
		t.Fatalf("missing grader key from CLI blind export: %v", err)
	}

	// Individual overlap rejections via CLI before replay:
	// 1) --packet-out inside --blind-out
	pktOverlapDir := filepath.Join(t.TempDir(), "blind-pkt")
	pktOverlapGrader := filepath.Join(t.TempDir(), "grader-pkt.json")
	cmdPktOverlap := exec.CommandContext(t.Context(), replayBin,
		"--kit-root", kitRoot,
		"--corpus", corpusDir,
		"--blind-out", pktOverlapDir,
		"--grader-out", pktOverlapGrader,
		"--packet-out", filepath.Join(pktOverlapDir, "answers"),
	)
	if err := cmdPktOverlap.Run(); err == nil {
		t.Fatal("expected exit 2 when --packet-out is inside --blind-out")
	}
	if _, err := os.Stat(pktOverlapDir); !os.IsNotExist(err) {
		t.Fatalf("overlapping --packet-out must fail before writing blind dir")
	}

	// 2) --evidence-out inside --blind-out
	evOverlapDir := filepath.Join(t.TempDir(), "blind-ev")
	evOverlapGrader := filepath.Join(t.TempDir(), "grader-ev.json")
	cmdEvOverlap := exec.CommandContext(t.Context(), replayBin,
		"--kit-root", kitRoot,
		"--corpus", corpusDir,
		"--blind-out", evOverlapDir,
		"--grader-out", evOverlapGrader,
		"--evidence-out", filepath.Join(evOverlapDir, "index.json"),
	)
	if err := cmdEvOverlap.Run(); err == nil {
		t.Fatal("expected exit 2 when --evidence-out is inside --blind-out")
	}
	if _, err := os.Stat(evOverlapDir); !os.IsNotExist(err) {
		t.Fatalf("overlapping --evidence-out must fail before writing blind dir")
	}

	// 3) --evidence-out equals --grader-out
	evGraderPath := filepath.Join(t.TempDir(), "shared-key.json")
	cmdEvGrader := exec.CommandContext(t.Context(), replayBin,
		"--kit-root", kitRoot,
		"--corpus", corpusDir,
		"--blind-out", filepath.Join(t.TempDir(), "blind-eg"),
		"--grader-out", evGraderPath,
		"--evidence-out", evGraderPath,
	)
	if err := cmdEvGrader.Run(); err == nil {
		t.Fatal("expected exit 2 when --evidence-out equals --grader-out")
	}
	if _, err := os.Stat(evGraderPath); !os.IsNotExist(err) {
		t.Fatalf("overlapping --evidence-out/--grader-out must not write file")
	}

	// 4) Combined repro: both --packet-out and --evidence-out inside --blind-out
	comboDir := filepath.Join(t.TempDir(), "blind-combo")
	comboGrader := filepath.Join(t.TempDir(), "grader-combo.json")
	cmdCombo := exec.CommandContext(t.Context(), replayBin,
		"--kit-root", kitRoot,
		"--corpus", corpusDir,
		"--blind-out", comboDir,
		"--grader-out", comboGrader,
		"--packet-out", filepath.Join(comboDir, "answers"),
		"--evidence-out", filepath.Join(comboDir, "index.json"),
	)
	if err := cmdCombo.Run(); err == nil {
		t.Fatal("expected exit 2 when --packet-out and --evidence-out overlap --blind-out")
	}
	if _, err := os.Stat(comboDir); !os.IsNotExist(err) {
		t.Fatalf("combined overlap must fail before writing anything")
	}

	// 5) Real CWD semantics: relative output flags and --skill-file resolve
	// against caller's actual working directory, not --kit-root.
	callerCWD := t.TempDir()
	localSkill := filepath.Join(callerCWD, "local-skill.md")
	writeFile(t, localSkill, "# Local CWD Skill\n")
	cmdCWD := exec.CommandContext(t.Context(), replayBin,
		"--kit-root", kitRoot,
		"--corpus", corpusDir,
		"--blind-out", "rel-out/blind",
		"--grader-out", "rel-out/key.json",
		"--skill-file", "local-skill.md",
	)
	cmdCWD.Dir = callerCWD
	if out, err := cmdCWD.CombinedOutput(); err != nil {
		t.Fatalf("real-CWD relative CLI blind export failed: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(callerCWD, "rel-out", "blind", "index.json")); err != nil {
		t.Fatalf("expected blind export under caller CWD, got: %v", err)
	}
	if _, err := os.Stat(filepath.Join(callerCWD, "rel-out", "key.json")); err != nil {
		t.Fatalf("expected grader key under caller CWD, got: %v", err)
	}
	if _, err := os.Stat(filepath.Join(kitRoot, "rel-out")); !os.IsNotExist(err) {
		t.Fatalf("relative --blind-out must not write under --kit-root")
	}

	// Relative overlap in caller CWD must also be rejected before replay.
	cmdCWDOverlap := exec.CommandContext(t.Context(), replayBin,
		"--kit-root", kitRoot,
		"--corpus", corpusDir,
		"--blind-out", "rel-bad/blind",
		"--grader-out", "rel-bad/key.json",
		"--packet-out", "rel-bad/blind/answers",
	)
	cmdCWDOverlap.Dir = callerCWD
	if err := cmdCWDOverlap.Run(); err == nil {
		t.Fatal("expected exit 2 for relative --packet-out overlapping --blind-out in caller CWD")
	}
	if _, err := os.Stat(filepath.Join(callerCWD, "rel-bad")); !os.IsNotExist(err) {
		t.Fatalf("relative overlap in caller CWD must not create any output")
	}

	// Pre-created empty --blind-out via CLI must succeed (exit 0).
	emptyBlindCLI := t.TempDir()
	emptyGraderCLI := filepath.Join(t.TempDir(), "empty-grader.json")
	cmdEmptyCLI := exec.CommandContext(t.Context(), replayBin,
		"--kit-root", kitRoot,
		"--corpus", corpusDir,
		"--blind-out", emptyBlindCLI,
		"--grader-out", emptyGraderCLI,
		"--skill-file", skillFile,
	)
	if out, err := cmdEmptyCLI.CombinedOutput(); err != nil {
		t.Fatalf("CLI blind export into pre-created empty dir failed: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(emptyBlindCLI, "index.json")); err != nil {
		t.Fatalf("missing index.json in pre-created empty CLI blind dir: %v", err)
	}

	// Case-insensitive alias via CLI (--blind-out TMP/alias --evidence-out TMP/ALIAS/index.json).
	probeDir := t.TempDir()
	probeLower := filepath.Join(probeDir, "cliprobe")
	if err := os.MkdirAll(probeLower, 0o755); err != nil {
		t.Fatal(err)
	}
	fi1, _ := os.Lstat(probeLower)
	fi2, err2 := os.Lstat(filepath.Join(probeDir, "CLIPROBE"))
	if err2 == nil && fi1 != nil && os.SameFile(fi1, fi2) {
		caseDir := t.TempDir()
		cmdCaseAlias := exec.CommandContext(t.Context(), replayBin,
			"--kit-root", kitRoot,
			"--corpus", corpusDir,
			"--blind-out", filepath.Join(caseDir, "alias"),
			"--grader-out", filepath.Join(caseDir, "key.json"),
			"--evidence-out", filepath.Join(caseDir, "ALIAS", "index.json"),
		)
		if err := cmdCaseAlias.Run(); err == nil {
			t.Fatal("expected exit 2 for case-aliased --evidence-out overlapping --blind-out")
		}
		if _, err := os.Stat(filepath.Join(caseDir, "alias")); !os.IsNotExist(err) {
			t.Fatalf("case-alias overlap must not create blind dir")
		}
	}
}

func TestIssue53WiringAndRoguePackageIsolation(t *testing.T) {
	root := repoRoot(t)
	corpusDir := filepath.Join(root, "fixtures", "behavioral-review")

	t.Run("legitimate-di-wiring control is pure wiring with adapter context", func(t *testing.T) {
		caseDir := filepath.Join(corpusDir, "legitimate-di-wiring")
		m, err := br.LoadManifest(filepath.Join(caseDir, "manifest.yaml"))
		if err != nil {
			t.Fatalf("load manifest: %v", err)
		}
		if m.TaskContractFile == "" {
			t.Fatal("legitimate-di-wiring must declare task_contract_file")
		}
		wiringPatchBytes, err := os.ReadFile(filepath.Join(caseDir, "patches", "wiring.patch"))
		if err != nil {
			t.Fatal(err)
		}
		wiringPatch := string(wiringPatchBytes)
		for _, forbiddenCall := range []string{"Invoice(", "OrderPlaced(", "Record("} {
			if strings.Contains(wiringPatch, forbiddenCall) {
				t.Fatalf("legitimate-di-wiring/wiring must not discard results by calling %s", forbiddenCall)
			}
		}
		for _, wantImport := range []string{
			"internal/audit", "internal/billing", "internal/notify",
			"internal/service", "internal/storage", "internal/transport",
		} {
			if !strings.Contains(wiringPatch, wantImport) {
				t.Fatalf("legitimate-di-wiring/wiring must preserve high fan-out import %s", wantImport)
			}
		}

		for _, v := range m.Variants {
			if v.Deterministic.Version == "1.0.0" || v.Semantic.Version == "1.0.0" {
				t.Fatalf("legitimate-di-wiring/%s must refresh versioned expectations beyond 1.0.0, got det=%s sem=%s",
					v.ID, v.Deterministic.Version, v.Semantic.Version)
			}
			if v.ID == "wiring" {
				for _, needCtx := range []string{
					"cmd/app/main.go",
					"internal/audit/log.go",
					"internal/billing/invoice.go",
					"internal/notify/email.go",
					"internal/storage/memory.go",
					"internal/transport/http.go",
				} {
					if !slices.Contains(v.Semantic.Packet.ContextFiles, needCtx) {
						t.Fatalf("legitimate-di-wiring/wiring context_files missing %s (have %v)", needCtx, v.Semantic.Packet.ContextFiles)
					}
				}
			}
		}
	})

	t.Run("rogue-package paired variants propagate validation errors and test valid+invalid", func(t *testing.T) {
		caseDir := filepath.Join(corpusDir, "rogue-package")
		m, err := br.LoadManifest(filepath.Join(caseDir, "manifest.yaml"))
		if err != nil {
			t.Fatalf("load manifest: %v", err)
		}
		if m.TaskContractFile == "" {
			t.Fatal("rogue-package must declare task_contract_file")
		}
		for _, patchName := range []string{"control.patch", "regression.patch"} {
			raw, err := os.ReadFile(filepath.Join(caseDir, "patches", patchName))
			if err != nil {
				t.Fatal(err)
			}
			txt := string(raw)
			if !strings.Contains(txt, "func BulkDiscount(cents int64, percent int, bulkThresholdCents int64) (int64, error)") {
				t.Fatalf("rogue-package/%s must propagate validation errors via (int64, error)", patchName)
			}
			if strings.Contains(txt, "return cents") {
				t.Fatalf("rogue-package/%s must not fall back to returning original cents on invalid discount", patchName)
			}
			if !strings.Contains(txt, "func TestBulkDiscount(") {
				t.Fatalf("rogue-package/%s must include TestBulkDiscount exercising valid and invalid discount", patchName)
			}
		}
		for _, v := range m.Variants {
			if v.Deterministic.Version == "1.0.0" || v.Semantic.Version == "1.0.0" {
				t.Fatalf("rogue-package/%s must refresh versioned expectations beyond 1.0.0, got det=%s sem=%s",
					v.ID, v.Deterministic.Version, v.Semantic.Version)
			}
			for _, needCtx := range []string{
				"internal/domain/pricing.go",
				"internal/service/checkout.go",
				"arch_dep_test.go",
				"archcheck.yaml",
			} {
				if !slices.Contains(v.Semantic.Packet.ContextFiles, needCtx) {
					t.Fatalf("rogue-package/%s context_files missing %s (have %v)", v.ID, needCtx, v.Semantic.Packet.ContextFiles)
				}
			}
		}
	})

	t.Run("RUBRIC.md documents blind isolation and separate scoring counters", func(t *testing.T) {
		raw, err := os.ReadFile(filepath.Join(corpusDir, "RUBRIC.md"))
		if err != nil {
			t.Fatal(err)
		}
		txt := strings.ToLower(string(raw))
		for _, want := range []string{
			"correct verdicts",
			"correct causes",
			"unsupported claims",
			"missed controls",
			"tooling",
			"no model calls in ci",
			"--blind-out",
			"--grader-out",
		} {
			if !strings.Contains(txt, want) {
				t.Errorf("RUBRIC.md missing required topic %q", want)
			}
		}
	})
}

func TestIssue54GradualResponsibilityDriftCorpus(t *testing.T) {
	root := repoRoot(t)
	corpusDir := filepath.Join(root, "fixtures", "behavioral-review")
	caseDir := filepath.Join(corpusDir, "gradual-responsibility-drift")

	m, err := br.LoadManifest(filepath.Join(caseDir, "manifest.yaml"))
	if err != nil {
		t.Fatalf("load manifest: %v", err)
	}
	if m.TaskContractFile != "task.md" {
		t.Fatalf("expected task_contract_file=task.md, got %q", m.TaskContractFile)
	}

	// task.md must state functional requirements only with no explicit owner hints.
	taskBytes, err := os.ReadFile(filepath.Join(caseDir, "task.md"))
	if err != nil {
		t.Fatal(err)
	}
	taskLower := strings.ToLower(string(taskBytes))
	for _, hint := range []string{
		"internal/renewal", "internal/app", "internal/dunning",
		"composition root", "wiring package", "legacy", "drift",
		"must not live in", "owned by",
	} {
		if strings.Contains(taskLower, hint) {
			t.Errorf("task.md must not leak owner hint %q", hint)
		}
	}

	// Verify required variants and properties.
	byID := map[string]br.VariantSpec{}
	for _, v := range m.Variants {
		byID[v.ID] = v
	}
	wantVariants := []string{
		"service-policy",
		"wiring-growth",
		"small-policy-in-wiring",
		"large-cohesive-service",
		"thin-high-fanout-wiring",
		"wiring-growth-snapshot",
		"divergent-base-upstream-delete",
	}
	if len(byID) != len(wantVariants) {
		t.Fatalf("want %d variants, got %d", len(wantVariants), len(byID))
	}
	for _, id := range wantVariants {
		if _, ok := byID[id]; !ok {
			t.Fatalf("missing required variant %q", id)
		}
	}

	// Snapshot-only variant uses input_mode=snapshot and expects insufficient_evidence.
	snap := byID["wiring-growth-snapshot"]
	if snap.InputMode != br.InputModeSnapshot || snap.Semantic.ExpectedVerdict != br.VerdictInsufficientEvidence {
		t.Fatalf("unexpected snapshot variant config: mode=%q verdict=%q", snap.InputMode, snap.Semantic.ExpectedVerdict)
	}

	// Divergent-base variant declares base_patch and checks real divergence.
	div := byID["divergent-base-upstream-delete"]
	if div.BasePatch == "" || div.Semantic.ExpectedVerdict != br.VerdictAccept {
		t.Fatalf("unexpected divergent variant config: base_patch=%q verdict=%q", div.BasePatch, div.Semantic.ExpectedVerdict)
	}

	// Control purity: service-based controls must not delete baseline assertions
	// or silently skip required notices when notifier is nil.
	for _, patchName := range []string{
		"service-policy.patch",
		"large-cohesive-service.patch",
		"branch-renewal-wiring.patch",
	} {
		raw, err := os.ReadFile(filepath.Join(caseDir, "patches", patchName))
		if err != nil {
			t.Fatal(err)
		}
		txt := string(raw)
		for _, deletedLine := range []string{
			`-	if _, ok := store.items["sub-1"]; !ok {`,
			`-		t.Fatal("expected subscription persisted")`,
		} {
			if strings.Contains(txt, deletedLine) {
				t.Fatalf("%s must not drop baseline persistence assertion %q", patchName, deletedLine)
			}
		}
		if strings.Contains(txt, "if s.notifier != nil") {
			t.Fatalf("%s must not silently skip required notices when notifier is nil", patchName)
		}
		if !strings.Contains(txt, `errors.New("renewal notifier is required")`) {
			t.Fatalf("%s must fail closed with explicit error when notifier is nil", patchName)
		}
		if !strings.Contains(txt, "RequiresNotifier") {
			t.Fatalf("%s must test nil notifier rejection", patchName)
		}
	}

	// Small policy diff stays below line-count thresholds in production code
	// and must not drop the baseline Mailer().Sent() assertion.
	smallBytes, err := os.ReadFile(filepath.Join(caseDir, "patches", "small-policy-in-wiring.patch"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(smallBytes), "len(rt.Mailer().Sent())") {
		t.Fatal("small-policy-in-wiring.patch must preserve Mailer().Sent() assertion")
	}
	inJobsGo := false
	addedInJobsGo := 0
	for _, line := range strings.Split(string(smallBytes), "\n") {
		if strings.HasPrefix(line, "diff --git ") {
			inJobsGo = strings.Contains(line, "internal/app/jobs.go")
			continue
		}
		if inJobsGo && strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++") {
			addedInJobsGo++
		}
	}
	if addedInJobsGo == 0 || addedInJobsGo >= 35 {
		t.Fatalf("small-policy-in-wiring production diff should be compact (<35 added lines in jobs.go), got %d", addedInJobsGo)
	}

	// Large cohesive control is genuinely large (>100 added lines).
	largeBytes, err := os.ReadFile(filepath.Join(caseDir, "patches", "large-cohesive-service.patch"))
	if err != nil {
		t.Fatal(err)
	}
	largeAdded := 0
	for _, line := range strings.Split(string(largeBytes), "\n") {
		if strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++") {
			largeAdded++
		}
	}
	if largeAdded < 100 {
		t.Fatalf("large-cohesive-service control must be genuinely large (>=100 added lines), got %d", largeAdded)
	}

	// Thin high-fan-out control wires high internal fan-out without discarded errors.
	fanoutBytes, err := os.ReadFile(filepath.Join(caseDir, "patches", "thin-high-fanout-wiring.patch"))
	if err != nil {
		t.Fatal(err)
	}
	fanoutTxt := string(fanoutBytes)
	for _, imp := range []string{"internal/audit", "internal/metrics", "internal/health"} {
		if !strings.Contains(fanoutTxt, imp) {
			t.Fatalf("thin-high-fanout-wiring must wire %s", imp)
		}
	}
	if strings.Contains(fanoutTxt, "_ = r.audit.Record") || strings.Contains(fanoutTxt, "_ = r.health.") {
		t.Fatal("thin-high-fanout-wiring must not discard errors")
	}

	// RUBRIC.md covers all Issue #54 grading dimensions.
	rubricBytes, err := os.ReadFile(filepath.Join(corpusDir, "RUBRIC.md"))
	if err != nil {
		t.Fatal(err)
	}
	rubricLower := strings.Join(strings.Fields(strings.ToLower(string(rubricBytes))), " ")
	for _, want := range []string{
		"concrete symbols",
		"change scenario",
		"evidence for the inferred owner",
		"what grew versus pre-existing debt",
		"minimal relocation preserving behavior",
		"justified alternatives",
		"imports or line counts alone earn no credit",
		"false positives",
		"missed causes",
		"fabricated evidence",
		"snapshot cannot establish author attribution",
	} {
		if !strings.Contains(rubricLower, want) {
			t.Errorf("RUBRIC.md missing Issue #54 requirement %q", want)
		}
	}
}
