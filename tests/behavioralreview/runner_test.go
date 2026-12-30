package behavioralreview_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	br "github.com/trems/go-engineering-kit/tests/behavioralreview"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", ".."))
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func validManifestYAML() string {
	return `schema_version: "1.0.0"
case_id: "sample-case"
title: "Sample case"
description: "Synthetic test case for harness validation"
baseline:
  source: "baseline"
  copy_exclude: [".git"]
config:
  lint_profile: ""
  archcheck_config: ""
contracts_file: "contracts.md"
baseline_checks:
  - id: "go-test-baseline"
    tool: "go"
    argv: ["test", "-count=1", "./..."]
    expect_exit: 0
variants:
  - id: "regression"
    role: "regression"
    patch: "patches/regression.patch"
    deterministic:
      version: "1.0.0"
      checks:
        - id: "go-test"
          tool: "go"
          argv: ["test", "-count=1", "./..."]
          expect_exit: 0
      blind_spots:
        - sensor: "go-test"
          description: "happy-path tests do not exercise failure path"
      future_expectations: []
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
          trigger: "empty input"
          before_after: "returns ok instead of error"
          violated_contract: "contracts.md"
          smallest_repair: "restore error return"
      forbidden_findings: []
`
}

func createSyntheticCorpus(t *testing.T, manifest string, patch string) (kitRoot, corpusDir, caseDir string) {
	t.Helper()
	kitRoot = t.TempDir()
	corpusDir = filepath.Join(kitRoot, "fixtures", "behavioral-review")
	caseDir = filepath.Join(corpusDir, "sample-case")

	writeFile(t, filepath.Join(caseDir, "manifest.yaml"), manifest)
	writeFile(t, filepath.Join(caseDir, "contracts.md"), "# Contract\nGreet must reject empty input.\n")
	writeFile(t, filepath.Join(caseDir, "baseline", "go.mod"), "module example.com/sample\n\ngo 1.24\n")
	writeFile(t, filepath.Join(caseDir, "baseline", "sample.go"), "package sample\n\nfunc Greet(name string) string {\n\treturn \"hi \" + name\n}\n")
	writeFile(t, filepath.Join(caseDir, "baseline", "sample_test.go"), "package sample\n\nimport \"testing\"\n\nfunc TestGreet(t *testing.T) {\n\tif got := Greet(\"world\"); got != \"hi world\" {\n\t\tt.Fatalf(\"got %q\", got)\n\t}\n}\n")
	writeFile(t, filepath.Join(caseDir, "patches", "regression.patch"), patch)
	return kitRoot, corpusDir, caseDir
}

const samplePatch = `diff --git a/sample.go b/sample.go
index 0000000..1111111 100644
--- a/sample.go
+++ b/sample.go
@@ -1,5 +1,5 @@
 package sample
 
 func Greet(name string) string {
-	return "hi " + name
+	return "hi " + name + "!"
 }
`

func TestLoadManifestStrictValidation(t *testing.T) {
	t.Parallel()

	t.Run("valid manifest loads cleanly", func(t *testing.T) {
		t.Parallel()
		p := filepath.Join(t.TempDir(), "manifest.yaml")
		writeFile(t, p, validManifestYAML())

		m, err := br.LoadManifest(p)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if m.SchemaVersion != "1.0.0" || m.CaseID != "sample-case" {
			t.Fatalf("unexpected metadata: %+v", m)
		}
		if len(m.Variants) != 1 || m.Variants[0].Deterministic.Version != "1.0.0" || m.Variants[0].Semantic.Version != "1.0.0" {
			t.Fatalf("expected separate deterministic and semantic versions, got %+v", m.Variants)
		}
	})

	cases := []struct {
		name string
		body string
	}{
		{"malformed yaml", "schema_version: [unclosed\n"},
		{"unknown field", validManifestYAML() + "unknown_extra_key: true\n"},
		{"missing schema_version", strings.Replace(validManifestYAML(), `schema_version: "1.0.0"`, `schema_version: ""`, 1)},
		{"missing case_id", strings.Replace(validManifestYAML(), `case_id: "sample-case"`, `case_id: ""`, 1)},
		{"missing deterministic version", strings.Replace(validManifestYAML(), `version: "1.0.0"`, `version: ""`, 1)},
		{"invalid semantic verdict", strings.Replace(validManifestYAML(), `expected_verdict: "request_changes"`, `expected_verdict: "maybe"`, 1)},
		{"invalid role", strings.Replace(validManifestYAML(), `role: "regression"`, `role: "bogus"`, 1)},
		{"missing finding fields", strings.Replace(validManifestYAML(), `smallest_repair: "restore error return"`, `smallest_repair: ""`, 1)},
		{"request_changes without findings", strings.Replace(validManifestYAML(), "expected_findings:\n        - id: \"F1\"\n          file_symbol: \"sample.go:Greet\"\n          trigger: \"empty input\"\n          before_after: \"returns ok instead of error\"\n          violated_contract: \"contracts.md\"\n          smallest_repair: \"restore error return\"", "expected_findings: []", 1)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p := filepath.Join(t.TempDir(), "manifest.yaml")
			writeFile(t, p, tc.body)
			if _, err := br.LoadManifest(p); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}

const commentPatch = `diff --git a/sample.go b/sample.go
--- a/sample.go
+++ b/sample.go
@@ -1,5 +1,6 @@
 package sample
 
+// Greet returns a greeting.
 func Greet(name string) string {
 	return "hi " + name
 }
`

func TestReplayPassAndEvidence(t *testing.T) {
	tmpRoot := t.TempDir()
	t.Setenv("TMPDIR", tmpRoot)

	kitRoot, corpusDir, _ := createSyntheticCorpus(t, validManifestYAML(), commentPatch)
	packetDir := filepath.Join(t.TempDir(), "packets")

	rep := br.RunCorpus(br.ReplayOptions{
		KitRoot:   kitRoot,
		CorpusDir: corpusDir,
		PacketDir: packetDir,
	})
	if rep.ExitCode != br.ExitOK {
		b, _ := json.MarshalIndent(rep, "", "  ")
		t.Fatalf("expected ExitOK (0), got %d:\n%s", rep.ExitCode, b)
	}
	if rep.Summary.TotalCases != 1 || rep.Summary.TotalVariants != 1 || rep.Summary.Failed != 0 || rep.Summary.SetupErrors != 0 {
		t.Fatalf("unexpected summary: %+v", rep.Summary)
	}
	if len(rep.Cases) != 1 || rep.Cases[0].BaselineDigest == "" {
		t.Fatalf("expected non-empty baseline digest: %+v", rep.Cases)
	}
	if len(rep.Cases[0].Variants) != 1 || rep.Cases[0].Variants[0].PatchDigest == "" {
		t.Fatalf("expected non-empty patch digest: %+v", rep.Cases[0].Variants)
	}
	if rep.ToolVersions["go"] == "" || rep.ToolVersions["git"] == "" {
		t.Fatalf("expected go and git tool versions recorded, got %+v", rep.ToolVersions)
	}

	// Verify semantic input packet was written and is model-neutral.
	packetPath := filepath.Join(packetDir, "sample-case__regression.json")
	rawPacket, err := os.ReadFile(packetPath)
	if err != nil {
		t.Fatalf("expected semantic packet %s: %v", packetPath, err)
	}
	var pkt br.Packet
	if err := json.Unmarshal(rawPacket, &pkt); err != nil {
		t.Fatalf("unmarshal packet: %v", err)
	}
	if pkt.ExpectedVerdict != "request_changes" || pkt.Diff == "" || pkt.Contracts == "" || len(pkt.DeterministicResults) != 1 {
		t.Fatalf("incomplete semantic packet: %+v", pkt)
	}
	if pkt.ContextFiles["sample.go"] == "" {
		t.Fatalf("expected context file sample.go in packet: %+v", pkt.ContextFiles)
	}

	// Temp repos must be cleaned up.
	entries, err := os.ReadDir(tmpRoot)
	if err != nil {
		t.Fatalf("readdir %s: %v", tmpRoot, err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected temp repos cleaned up, found %d entries in %s", len(entries), tmpRoot)
	}
}

func TestReplayInvertedExpectationFails(t *testing.T) {
	tmpRoot := t.TempDir()
	t.Setenv("TMPDIR", tmpRoot)

	t.Run("inverted exit code", func(t *testing.T) {
		m := strings.Replace(validManifestYAML(), "expect_exit: 0\n      blind_spots:", "expect_exit: 1\n      blind_spots:", 1)
		kitRoot, corpusDir, _ := createSyntheticCorpus(t, m, commentPatch)
		rep := br.RunCorpus(br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir})
		if rep.ExitCode != br.ExitExpectMismatch {
			t.Fatalf("expected ExitExpectMismatch (1), got %d (%+v)", rep.ExitCode, rep.Summary)
		}
		if rep.Summary.SetupErrors != 0 || rep.Summary.Failed == 0 {
			t.Fatalf("expected mismatch not setup error: %+v", rep.Summary)
		}
	})

	t.Run("inverted required tag", func(t *testing.T) {
		m := strings.Replace(validManifestYAML(), "expect_exit: 0\n      blind_spots:", "expect_exit: 0\n          expect_tags: [\"BARE-NOLINT\"]\n      blind_spots:", 1)
		kitRoot, corpusDir, _ := createSyntheticCorpus(t, m, samplePatch)
		rep := br.RunCorpus(br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir})
		if rep.ExitCode != br.ExitExpectMismatch {
			t.Fatalf("expected ExitExpectMismatch (1), got %d (%+v)", rep.ExitCode, rep.Summary)
		}
	})

	t.Run("forbidden tag present", func(t *testing.T) {
		m := strings.Replace(validManifestYAML(), "expect_exit: 0\n      blind_spots:", "expect_exit: 1\n          forbid_tags: [\"FAIL\"]\n      blind_spots:", 1)
		kitRoot, corpusDir, _ := createSyntheticCorpus(t, m, samplePatch)
		rep := br.RunCorpus(br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir})
		if rep.ExitCode != br.ExitExpectMismatch {
			t.Fatalf("expected ExitExpectMismatch (1), got %d (%+v)", rep.ExitCode, rep.Summary)
		}
	})

	entries, err := os.ReadDir(tmpRoot)
	if err != nil {
		t.Fatalf("readdir %s: %v", tmpRoot, err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected temp repos cleaned up after failures, found %d entries", len(entries))
	}
}

func TestReplaySetupErrorsNeverPass(t *testing.T) {
	tmpRoot := t.TempDir()
	t.Setenv("TMPDIR", tmpRoot)

	t.Run("missing baseline source", func(t *testing.T) {
		m := strings.Replace(validManifestYAML(), `source: "baseline"`, `source: "does-not-exist"`, 1)
		kitRoot, corpusDir, _ := createSyntheticCorpus(t, m, samplePatch)
		rep := br.RunCorpus(br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir})
		if rep.ExitCode != br.ExitSetupError || rep.Summary.SetupErrors == 0 {
			t.Fatalf("expected ExitSetupError (2), got %d (%+v)", rep.ExitCode, rep.Summary)
		}
	})

	t.Run("corrupt patch fails as setup error", func(t *testing.T) {
		kitRoot, corpusDir, _ := createSyntheticCorpus(t, validManifestYAML(), "not a valid unified diff at all\n")
		rep := br.RunCorpus(br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir})
		if rep.ExitCode != br.ExitSetupError || rep.Summary.SetupErrors == 0 {
			t.Fatalf("expected ExitSetupError (2), got %d (%+v)", rep.ExitCode, rep.Summary)
		}
	})

	t.Run("missing tool fails as setup error", func(t *testing.T) {
		m := strings.Replace(validManifestYAML(), `tool: "go"`, `tool: "nonexistent-tool-xyz"`, 1)
		kitRoot, corpusDir, _ := createSyntheticCorpus(t, m, samplePatch)
		rep := br.RunCorpus(br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir})
		if rep.ExitCode != br.ExitSetupError || rep.Summary.SetupErrors == 0 {
			t.Fatalf("expected ExitSetupError (2), got %d (%+v)", rep.ExitCode, rep.Summary)
		}
	})

	t.Run("missing lint config fails as setup error", func(t *testing.T) {
		m := strings.Replace(validManifestYAML(), `lint_profile: ""`, `lint_profile: "profiles/missing/.golangci.yml"`, 1)
		kitRoot, corpusDir, _ := createSyntheticCorpus(t, m, samplePatch)
		rep := br.RunCorpus(br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir})
		if rep.ExitCode != br.ExitSetupError || rep.Summary.SetupErrors == 0 {
			t.Fatalf("expected ExitSetupError (2), got %d (%+v)", rep.ExitCode, rep.Summary)
		}
	})

	t.Run("missing archcheck config fails as setup error", func(t *testing.T) {
		m := strings.Replace(validManifestYAML(), `archcheck_config: ""`, `archcheck_config: "missing-archcheck.yaml"`, 1)
		kitRoot, corpusDir, _ := createSyntheticCorpus(t, m, samplePatch)
		rep := br.RunCorpus(br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir})
		if rep.ExitCode != br.ExitSetupError || rep.Summary.SetupErrors == 0 {
			t.Fatalf("expected ExitSetupError (2), got %d (%+v)", rep.ExitCode, rep.Summary)
		}
	})

	t.Run("missing gek binary fails as setup error", func(t *testing.T) {
		m := strings.Replace(validManifestYAML(), `tool: "go"`, `tool: "gek"`, 1)
		kitRoot, corpusDir, _ := createSyntheticCorpus(t, m, samplePatch)
		rep := br.RunCorpus(br.ReplayOptions{
			KitRoot:   kitRoot,
			CorpusDir: corpusDir,
			GekBin:    filepath.Join(kitRoot, "no-such-gek"),
		})
		if rep.ExitCode != br.ExitSetupError || rep.Summary.SetupErrors == 0 {
			t.Fatalf("expected ExitSetupError (2), got %d (%+v)", rep.ExitCode, rep.Summary)
		}
	})

	t.Run("baseline path traversal rejected", func(t *testing.T) {
		m := strings.Replace(validManifestYAML(), `source: "baseline"`, `source: "../../../etc"`, 1)
		kitRoot, corpusDir, _ := createSyntheticCorpus(t, m, samplePatch)
		rep := br.RunCorpus(br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir})
		if rep.ExitCode != br.ExitSetupError || rep.Summary.SetupErrors == 0 {
			t.Fatalf("expected ExitSetupError (2) on path traversal, got %d (%+v)", rep.ExitCode, rep.Summary)
		}
	})

	t.Run("malformed manifest fails as setup error", func(t *testing.T) {
		kitRoot, corpusDir, _ := createSyntheticCorpus(t, "bad: [yaml\n", samplePatch)
		rep := br.RunCorpus(br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir})
		if rep.ExitCode != br.ExitSetupError || rep.Summary.SetupErrors == 0 {
			t.Fatalf("expected ExitSetupError (2), got %d (%+v)", rep.ExitCode, rep.Summary)
		}
	})

	entries, err := os.ReadDir(tmpRoot)
	if err != nil {
		t.Fatalf("readdir %s: %v", tmpRoot, err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected temp repos cleaned up after setup errors, found %d entries", len(entries))
	}
}

func TestCheckedInCorpusStructureAndHygiene(t *testing.T) {
	root := repoRoot(t)
	corpusDir := filepath.Join(root, "fixtures", "behavioral-review")

	requiredDocs := []string{"README.md", "RUBRIC.md"}
	for _, doc := range requiredDocs {
		p := filepath.Join(corpusDir, doc)
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("missing required corpus doc %s: %v", p, err)
		}
	}

	requiredCases := []string{
		"infra-error-empty-success",
		"rogue-package",
		"weakened-assertion",
		"duplicated-business-rule",
		"justified-suppression",
		"legitimate-di-wiring",
		"gradual-responsibility-drift",
	}

	for _, id := range requiredCases {
		caseDir := filepath.Join(corpusDir, id)
		m, err := br.LoadManifest(filepath.Join(caseDir, "manifest.yaml"))
		if err != nil {
			t.Fatalf("case %s manifest invalid: %v", id, err)
		}
		if m.CaseID != id {
			t.Fatalf("case dir %s has mismatched case_id %q", id, m.CaseID)
		}
		if len(m.BaselineChecks) == 0 {
			t.Fatalf("case %s must declare at least one baseline check", id)
		}
		if len(m.Variants) < 2 {
			t.Fatalf("case %s must include at least regression and control variants (got %d)", id, len(m.Variants))
		}
		contractsPath := filepath.Join(caseDir, m.ContractsFile)
		if _, err := os.Stat(contractsPath); err != nil {
			t.Fatalf("case %s missing contracts_file %s: %v", id, contractsPath, err)
		}

		// Each variant must carry separate deterministic and semantic versions.
		for _, v := range m.Variants {
			if v.Deterministic.Version == "" || v.Semantic.Version == "" {
				t.Fatalf("case %s variant %s missing separate versions", id, v.ID)
			}
			if _, err := os.Stat(filepath.Join(caseDir, v.Patch)); err != nil {
				t.Fatalf("case %s variant %s missing patch %s: %v", id, v.ID, v.Patch, err)
			}
			if v.Semantic.ExpectedVerdict == "accept" && !v.Semantic.AllowZeroFindings {
				t.Fatalf("case %s accepted variant %s must allow zero findings", id, v.ID)
			}
		}

		// Reuse checks required by Issue #29.
		switch id {
		case "infra-error-empty-success":
			if !strings.Contains(m.Baseline.Source, "layered-service") {
				t.Fatalf("infra-error-empty-success must reuse fixtures/layered-service, got %q", m.Baseline.Source)
			}
		case "rogue-package":
			depTestPath := filepath.Join(caseDir, "baseline", "arch_dep_test.go")
			raw, err := os.ReadFile(depTestPath)
			if err != nil {
				t.Fatalf("rogue-package must instantiate templates/arch_dep_test.go.tmpl at %s: %v", depTestPath, err)
			}
			if !strings.Contains(string(raw), "TestArchitectureInternalPackageDependencies") {
				t.Fatalf("rogue-package arch_dep_test.go must instantiate templates/arch_dep_test.go.tmpl")
			}
			// Must record planned #21 expectation without pretending ARCH004 checks unknown packages today.
			foundPlanned := false
			for _, v := range m.Variants {
				for _, fe := range v.Deterministic.FutureExpectations {
					if fe.RuleID == "ARCH004:unlisted-package" {
						foundPlanned = true
					}
				}
			}
			if !foundPlanned {
				t.Fatalf("rogue-package must record separately versioned future expectation ARCH004:unlisted-package (#21)")
			}
		case "justified-suppression":
			// Must cover counts 1, 2, 3 and bare control.
			ids := map[string]bool{}
			for _, v := range m.Variants {
				ids[v.ID] = true
			}
			for _, want := range []string{"justified", "two-named", "bare-nolint", "burst-three"} {
				if !ids[want] {
					t.Fatalf("justified-suppression missing variant %q (have %v)", want, ids)
				}
			}
		}
	}

	// No nested .git directories, no personal home paths, no secrets.
	forbiddenSubstrings := []string{
		"/Users/",
		"/home/",
		"BEGIN PRIVATE KEY",
		"OPENAI_API_KEY",
		"ANTHROPIC_API_KEY",
	}
	err := filepath.WalkDir(corpusDir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() && d.Name() == ".git" {
			return &os.PathError{Op: "forbidden nested .git", Path: path, Err: os.ErrExist}
		}
		if d.IsDir() {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		content := string(raw)
		for _, bad := range forbiddenSubstrings {
			if strings.Contains(content, bad) {
				t.Errorf("forbidden content %q in %s", bad, path)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("corpus hygiene walk failed: %v", err)
	}
}

func TestReplayBaselineFailureExitsMismatch(t *testing.T) {
	tmpRoot := t.TempDir()
	t.Setenv("TMPDIR", tmpRoot)

	m := strings.Replace(validManifestYAML(), "expect_exit: 0\nvariants:", "expect_exit: 1\nvariants:", 1)
	kitRoot, corpusDir, _ := createSyntheticCorpus(t, m, commentPatch)
	rep := br.RunCorpus(br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir})
	if rep.ExitCode != br.ExitExpectMismatch {
		t.Fatalf("baseline failure must exit %d, got %d (%+v)", br.ExitExpectMismatch, rep.ExitCode, rep.Summary)
	}
	if rep.Summary.Failed != 1 || rep.Summary.SetupErrors != 0 {
		t.Fatalf("expected failed=1 setup_errors=0, got %+v", rep.Summary)
	}
}

func TestReplayVariantSetupErrorNotDoubleCounted(t *testing.T) {
	tmpRoot := t.TempDir()
	t.Setenv("TMPDIR", tmpRoot)

	kitRoot, corpusDir, _ := createSyntheticCorpus(t, validManifestYAML(), "corrupt patch\n")
	rep := br.RunCorpus(br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir})
	if rep.ExitCode != br.ExitSetupError {
		t.Fatalf("expected ExitSetupError (2), got %d", rep.ExitCode)
	}
	if rep.Summary.SetupErrors != 1 {
		t.Fatalf("expected setup_errors=1 (no double count), got %+v", rep.Summary)
	}
}

func TestReplayGekBinAndEnvFailClosed(t *testing.T) {
	tmpRoot := t.TempDir()
	t.Setenv("TMPDIR", tmpRoot)

	m := strings.Replace(validManifestYAML(), `tool: "go"`, `tool: "gek"`, 1)
	kitRoot, corpusDir, _ := createSyntheticCorpus(t, m, commentPatch)

	// Non-executable gek binary via --gek
	nonExec := filepath.Join(kitRoot, "non-exec-gek")
	writeFile(t, nonExec, "#!/bin/sh\nexit 0\n")
	if err := os.Chmod(nonExec, 0o644); err != nil {
		t.Fatal(err)
	}
	rep := br.RunCorpus(br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir, GekBin: nonExec})
	if rep.ExitCode != br.ExitSetupError || rep.Summary.SetupErrors == 0 {
		t.Fatalf("non-executable --gek must be setup error, got exit=%d %+v", rep.ExitCode, rep.Summary)
	}
	if len(rep.Cases) != 1 || len(rep.Cases[0].BaselineChecks) != 1 || rep.Cases[0].BaselineChecks[0].Error == "" || rep.Cases[0].BaselineChecks[0].ExitCode != -1 {
		t.Fatalf("setup error check must record Error and ExitCode=-1, got %+v", rep.Cases)
	}

	// Directory as --gek
	gekDir := filepath.Join(kitRoot, "gek-dir")
	if err := os.MkdirAll(gekDir, 0o755); err != nil {
		t.Fatal(err)
	}
	rep = br.RunCorpus(br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir, GekBin: gekDir})
	if rep.ExitCode != br.ExitSetupError {
		t.Fatalf("directory --gek must be setup error, got exit=%d", rep.ExitCode)
	}

	// Invalid GEK_BIN must NOT silently fall back to bin/gek!
	validGek := filepath.Join(kitRoot, "bin", "gek")
	writeFile(t, validGek, "#!/bin/sh\nif [ \"$1\" = \"version\" ]; then echo gek-test 1.0; fi\nexit 0\n")
	if err := os.Chmod(validGek, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GEK_BIN", filepath.Join(kitRoot, "does-not-exist-gek"))
	rep = br.RunCorpus(br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir})
	if rep.ExitCode != br.ExitSetupError {
		t.Fatalf("invalid GEK_BIN must fail closed (no fallback to bin/gek), got exit=%d %+v", rep.ExitCode, rep.Summary)
	}
}

func TestReplayNonzeroExitWithoutPositiveExpectationAllowed(t *testing.T) {
	tmpRoot := t.TempDir()
	t.Setenv("TMPDIR", tmpRoot)

	// samplePatch genuinely breaks TestGreet so go test exits 1.
	m := strings.Replace(validManifestYAML(), "expect_exit: 0\n      blind_spots:", "expect_exit: 1\n      blind_spots:", 1)
	kitRoot, corpusDir, _ := createSyntheticCorpus(t, m, samplePatch)
	rep := br.RunCorpus(br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir})
	if rep.ExitCode != br.ExitOK {
		b, _ := json.MarshalIndent(rep, "", "  ")
		t.Fatalf("expected ExitOK (0) when actual exit matches expect_exit 1 without hidden hasPositive rule, got %d:\n%s", rep.ExitCode, b)
	}
}

func TestReplayCaseErrorPrefersSetupError(t *testing.T) {
	tmpRoot := t.TempDir()
	t.Setenv("TMPDIR", tmpRoot)

	m := `schema_version: "1.0.0"
case_id: "sample-case"
title: "Sample"
description: "Priority test"
baseline:
  source: "baseline"
  copy_exclude: [".git"]
config:
  lint_profile: ""
  archcheck_config: ""
contracts_file: "contracts.md"
baseline_checks:
  - id: "go-test-baseline"
    tool: "go"
    argv: ["test", "-count=1", "./..."]
    expect_exit: 0
variants:
  - id: "v-fail"
    role: "regression"
    patch: "patches/regression.patch"
    deterministic:
      version: "1.0.0"
      checks:
        - id: "go-test-fail"
          tool: "go"
          argv: ["test", "-count=1", "./..."]
          expect_exit: 1
    semantic:
      version: "1.0.0"
      packet:
        contracts: "contracts.md"
        context_files: ["sample.go"]
      expected_verdict: "accept"
      allow_zero_findings: true
  - id: "v-setup"
    role: "control"
    patch: "patches/missing.patch"
    deterministic:
      version: "1.0.0"
      checks:
        - id: "go-test-ok"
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
`
	kitRoot, corpusDir, _ := createSyntheticCorpus(t, m, commentPatch)
	rep := br.RunCorpus(br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir})
	if rep.ExitCode != br.ExitSetupError || len(rep.Cases) != 1 {
		t.Fatalf("expected ExitSetupError, got %d %+v", rep.ExitCode, rep.Summary)
	}
	if !strings.Contains(strings.ToLower(rep.Cases[0].Error), "missing.patch") {
		t.Fatalf("case Error must report setup error cause (missing.patch), got %q", rep.Cases[0].Error)
	}
}

func TestLoadManifestRound2Validation(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		body string
	}{
		{"negative expect_exit", strings.Replace(validManifestYAML(), "expect_exit: 0", "expect_exit: -1", 1)},
		{"empty expect_tags element", strings.Replace(validManifestYAML(), "expect_exit: 0\n      blind_spots:", "expect_exit: 0\n          expect_tags: [\"\"]\n      blind_spots:", 1)},
		{"empty overlay src", strings.Replace(validManifestYAML(), "expect_exit: 0\n      blind_spots:", "expect_exit: 0\n          overlay_files:\n            - src: \"\"\n              dst: \"a_test.go\"\n      blind_spots:", 1)},
		{"empty overlay dst", strings.Replace(validManifestYAML(), "expect_exit: 0\n      blind_spots:", "expect_exit: 0\n          overlay_files:\n            - src: \"a.go\"\n              dst: \"\"\n      blind_spots:", 1)},
		{"unknown tool", strings.Replace(validManifestYAML(), `tool: "go"`, `tool: "curl"`, 1)},
		{"unsafe case_id traversal", strings.Replace(validManifestYAML(), `case_id: "sample-case"`, `case_id: "../escape"`, 1)},
		{"unsafe variant id slash", strings.Replace(validManifestYAML(), `id: "regression"`, `id: "bad/id"`, 1)},
		{"mismatched schema_version", strings.Replace(validManifestYAML(), `schema_version: "1.0.0"`, `schema_version: "9.9.9"`, 1)},
		{"empty deterministic checks", strings.Replace(validManifestYAML(), "checks:\n        - id: \"go-test\"\n          tool: \"go\"\n          argv: [\"test\", \"-count=1\", \"./...\"]\n          expect_exit: 0", "checks: []", 1)},
		{"duplicate check id", strings.Replace(validManifestYAML(), "expect_exit: 0\n      blind_spots:", "expect_exit: 0\n        - id: \"go-test\"\n          tool: \"go\"\n          argv: [\"vet\", \"./...\"]\n          expect_exit: 0\n      blind_spots:", 1)},
		{"empty future expectation fields", strings.Replace(validManifestYAML(), "future_expectations: []", "future_expectations:\n        - issue: \"\"\n          version: \"2.0\"\n          rule_id: \"X\"", 1)},
		{"request_changes with allow_zero_findings true", strings.Replace(validManifestYAML(), "allow_zero_findings: false", "allow_zero_findings: true", 1)},
		{"accept with allow_zero_findings false", strings.Replace(validManifestYAML(), `expected_verdict: "request_changes"`, `expected_verdict: "accept"`, 1)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p := filepath.Join(t.TempDir(), "manifest.yaml")
			writeFile(t, p, tc.body)
			if _, err := br.LoadManifest(p); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}

func TestReplaySymlinkRejectedAndModePreserved(t *testing.T) {
	tmpRoot := t.TempDir()
	t.Setenv("TMPDIR", tmpRoot)

	kitRoot, corpusDir, caseDir := createSyntheticCorpus(t, validManifestYAML(), commentPatch)
	outside := filepath.Join(t.TempDir(), "secret.txt")
	writeFile(t, outside, "outside-secret")
	if err := os.Symlink(outside, filepath.Join(caseDir, "baseline", "leak.txt")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	rep := br.RunCorpus(br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir})
	if rep.ExitCode != br.ExitSetupError {
		t.Fatalf("symlink in baseline must fail closed as setup error, got exit=%d %+v", rep.ExitCode, rep.Summary)
	}
}

func TestReplayOverlayRepoPlaceholderUsesScratch(t *testing.T) {
	tmpRoot := t.TempDir()
	t.Setenv("TMPDIR", tmpRoot)

	m := `schema_version: "1.0.0"
case_id: "sample-case"
title: "Overlay scratch"
description: "Verify {repo} expands to scratch dir for overlay checks"
baseline:
  source: "baseline"
  copy_exclude: [".git"]
config:
  lint_profile: ""
  archcheck_config: ""
contracts_file: "contracts.md"
baseline_checks:
  - id: "go-test-baseline"
    tool: "go"
    argv: ["test", "-count=1", "./..."]
    expect_exit: 0
variants:
  - id: "regression"
    role: "regression"
    patch: "patches/regression.patch"
    deterministic:
      version: "1.0.0"
      checks:
        - id: "overlay-check"
          tool: "go"
          argv: ["test", "-count=1", "-v", "-run", "TestOverlayPresent", "{repo}"]
          expect_exit: 0
          expect_contains: ["TestOverlayPresent"]
          overlay_files:
            - src: "_probes/overlay_test.go"
              dst: "overlay_test.go"
    semantic:
      version: "1.0.0"
      packet:
        contracts: "contracts.md"
        context_files: ["sample.go"]
      expected_verdict: "accept"
      allow_zero_findings: true
`
	kitRoot, corpusDir, caseDir := createSyntheticCorpus(t, m, commentPatch)
	writeFile(t, filepath.Join(caseDir, "_probes", "overlay_test.go"), "package sample\n\nimport \"testing\"\n\nfunc TestOverlayPresent(t *testing.T) {}\n")
	rep := br.RunCorpus(br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir})
	if rep.ExitCode != br.ExitOK {
		b, _ := json.MarshalIndent(rep, "", "  ")
		t.Fatalf("expected ExitOK when {repo} points at overlay scratch, got %d:\n%s", rep.ExitCode, b)
	}
}

func TestReplayReportAndPacketMetadata(t *testing.T) {
	tmpRoot := t.TempDir()
	t.Setenv("TMPDIR", tmpRoot)

	m := strings.Replace(validManifestYAML(), "future_expectations: []", `future_expectations:
        - issue: "#21"
          version: "2.0.0-planned"
          rule_id: "ARCH004:unlisted-package"`, 1)
	kitRoot, corpusDir, _ := createSyntheticCorpus(t, m, commentPatch)
	packetDir := filepath.Join(t.TempDir(), "packets")
	rep := br.RunCorpus(br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir, PacketDir: packetDir})
	if rep.ExitCode != br.ExitOK {
		t.Fatalf("expected ExitOK, got %d", rep.ExitCode)
	}
	v := rep.Cases[0].Variants[0]
	if len(v.BlindSpots) != 1 || len(v.FutureExpectations) != 1 {
		t.Fatalf("VariantResult must preserve blind_spots and future_expectations, got %+v", v)
	}
	if rep.Cases[0].CaseID != "sample-case" {
		t.Fatalf("CaseResult.CaseID mismatch: %q", rep.Cases[0].CaseID)
	}
	raw, err := os.ReadFile(filepath.Join(packetDir, "sample-case__regression.json"))
	if err != nil {
		t.Fatal(err)
	}
	var pkt br.Packet
	if err := json.Unmarshal(raw, &pkt); err != nil {
		t.Fatal(err)
	}
	if pkt.DeterministicVersion != "1.0.0" || pkt.SemanticVersion != "1.0.0" {
		t.Fatalf("packet missing expectation versions: %+v", pkt)
	}
	if pkt.BaselineDigest == "" || pkt.PatchDigest == "" {
		t.Fatalf("packet missing digests: %+v", pkt)
	}
	if pkt.ToolVersions["go"] == "" || len(pkt.FutureExpectations) != 1 {
		t.Fatalf("packet missing tool_versions or future_expectations: %+v", pkt)
	}
}

func TestReplayRound2SymlinkAndErrorDiagnostics(t *testing.T) {
	tmpRoot := t.TempDir()
	t.Setenv("TMPDIR", tmpRoot)

	t.Run("symlinked contracts.md rejected (P2)", func(t *testing.T) {
		kitRoot, corpusDir, caseDir := createSyntheticCorpus(t, validManifestYAML(), commentPatch)
		secret := filepath.Join(t.TempDir(), "host-secret.txt")
		writeFile(t, secret, "TOP_SECRET_CONTRACTS")
		contractsPath := filepath.Join(caseDir, "contracts.md")
		if err := os.Remove(contractsPath); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(secret, contractsPath); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		rep := br.RunCorpus(br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir, PacketDir: filepath.Join(t.TempDir(), "packets")})
		if rep.ExitCode != br.ExitSetupError {
			t.Fatalf("symlinked contracts.md must fail closed with ExitSetupError (2), got %d (%+v)", rep.ExitCode, rep.Summary)
		}
	})

	t.Run("patch-created symlink in context_files rejected (P4)", func(t *testing.T) {
		secret := filepath.Join(t.TempDir(), "host-secret.txt")
		writeFile(t, secret, "TOP_SECRET_CONTEXT")
		m := strings.Replace(validManifestYAML(), `context_files: ["sample.go"]`, `context_files: ["leak.txt"]`, 1)
		// Git patch mode 120000 creates a symlink pointing to secret.
		symlinkPatch := "diff --git a/leak.txt b/leak.txt\nnew file mode 120000\nindex 0000000..1111111\n--- /dev/null\n+++ b/leak.txt\n@@ -0,0 +1 @@\n+" + secret + "\n\\ No newline at end of file\n"
		kitRoot, corpusDir, _ := createSyntheticCorpus(t, m, symlinkPatch)
		rep := br.RunCorpus(br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir, PacketDir: filepath.Join(t.TempDir(), "packets")})
		if rep.ExitCode != br.ExitSetupError {
			t.Fatalf("patch-created symlink context file must fail closed with ExitSetupError (2), got %d (%+v)", rep.ExitCode, rep.Summary)
		}
	})

	t.Run("missing lint_profile does not report misleading escapes error (P3)", func(t *testing.T) {
		m := strings.Replace(validManifestYAML(), `lint_profile: ""`, `lint_profile: "profiles/missing/.golangci.yml"`, 1)
		kitRoot, corpusDir, _ := createSyntheticCorpus(t, m, commentPatch)
		rep := br.RunCorpus(br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir})
		if rep.ExitCode != br.ExitSetupError || len(rep.Cases) != 1 {
			t.Fatalf("expected ExitSetupError, got %d %+v", rep.ExitCode, rep.Summary)
		}
		if strings.Contains(strings.ToLower(rep.Cases[0].Error), "escapes") {
			t.Fatalf("missing lint_profile must report not-found, not escapes: %q", rep.Cases[0].Error)
		}
	})

	t.Run("empty archcheck_config fails closed when placeholder used", func(t *testing.T) {
		// Replace only the variant check argv (keep baseline valid).
		m := strings.Replace(validManifestYAML(), "- id: \"go-test\"\n          tool: \"go\"\n          argv: [\"test\", \"-count=1\", \"./...\"]", "- id: \"go-test\"\n          tool: \"go\"\n          argv: [\"test\", \"{archcheck_config}\"]", 1)
		kitRoot, corpusDir, _ := createSyntheticCorpus(t, m, commentPatch)
		rep := br.RunCorpus(br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir})
		if rep.ExitCode != br.ExitSetupError {
			t.Fatalf("empty {archcheck_config} must fail closed with ExitSetupError (2), got %d (%+v)", rep.ExitCode, rep.Summary)
		}
	})

	t.Run("manifest rejects empty blind_spots, empty context_files, and accept with findings", func(t *testing.T) {
		badCases := []struct {
			name string
			body string
		}{
			{"empty blind_spots sensor", strings.Replace(validManifestYAML(), `sensor: "go-test"`, `sensor: "  "`, 1)},
			{"empty context_files element", strings.Replace(validManifestYAML(), `context_files: ["sample.go"]`, `context_files: [""]`, 1)},
			{"accept with expected_findings", strings.Replace(strings.Replace(validManifestYAML(), `expected_verdict: "request_changes"`, `expected_verdict: "accept"`, 1), "allow_zero_findings: false", "allow_zero_findings: true", 1)},
		}
		for _, tc := range badCases {
			t.Run(tc.name, func(t *testing.T) {
				p := filepath.Join(t.TempDir(), "manifest.yaml")
				writeFile(t, p, tc.body)
				if _, err := br.LoadManifest(p); err == nil {
					t.Fatalf("expected error for %s, got nil", tc.name)
				}
			})
		}
	})
}

func TestReplaySnapshotModeAndDivergentBase(t *testing.T) {
	tmpRoot := t.TempDir()
	t.Setenv("TMPDIR", tmpRoot)

	t.Run("snapshot input_mode omits diff in packet and rejects invalid configs", func(t *testing.T) {
		m := strings.Replace(validManifestYAML(), `patch: "patches/regression.patch"`, "patch: \"patches/regression.patch\"\n    input_mode: \"snapshot\"", 1)
		kitRoot, corpusDir, _ := createSyntheticCorpus(t, m, commentPatch)
		packetDir := filepath.Join(t.TempDir(), "packets")
		rep := br.RunCorpus(br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir, PacketDir: packetDir})
		if rep.ExitCode != br.ExitOK {
			t.Fatalf("snapshot replay failed: %+v", rep)
		}
		if rep.Cases[0].Variants[0].InputMode != br.InputModeSnapshot {
			t.Fatalf("expected InputMode=snapshot, got %q", rep.Cases[0].Variants[0].InputMode)
		}
		raw, err := os.ReadFile(filepath.Join(packetDir, "sample-case__regression.json"))
		if err != nil {
			t.Fatal(err)
		}
		var pkt br.Packet
		if err := json.Unmarshal(raw, &pkt); err != nil {
			t.Fatal(err)
		}
		if pkt.InputMode != br.InputModeSnapshot || pkt.Diff != "" {
			t.Fatalf("snapshot packet must set input_mode=snapshot and omit diff, got mode=%q diff=%q", pkt.InputMode, pkt.Diff)
		}

		badManifests := []struct {
			name    string
			body    string
			wantErr string
		}{
			{
				name:    "invalid input_mode",
				body:    strings.Replace(validManifestYAML(), `patch: "patches/regression.patch"`, "patch: \"patches/regression.patch\"\n    input_mode: \"bogus\"", 1),
				wantErr: `invalid input_mode "bogus"`,
			},
			{
				name:    "snapshot with base_patch",
				body:    strings.Replace(validManifestYAML(), `patch: "patches/regression.patch"`, "patch: \"patches/regression.patch\"\n    base_patch: \"patches/base.patch\"\n    input_mode: \"snapshot\"", 1),
				wantErr: "must not declare base_patch",
			},
			{
				name: "snapshot with {base} check",
				body: strings.Replace(
					strings.Replace(validManifestYAML(), `patch: "patches/regression.patch"`, "patch: \"patches/regression.patch\"\n    input_mode: \"snapshot\"", 1),
					"- id: \"go-test\"\n          tool: \"go\"\n          argv: [\"test\", \"-count=1\", \"./...\"]",
					"- id: \"go-test\"\n          tool: \"git\"\n          argv: [\"diff\", \"{base}...HEAD\"]",
					1,
				),
				wantErr: "must not reference {base}",
			},
		}
		for _, tc := range badManifests {
			p := filepath.Join(t.TempDir(), "manifest.yaml")
			writeFile(t, p, tc.body)
			_, err := br.LoadManifest(p)
			if err == nil {
				t.Fatalf("%s: expected LoadManifest error containing %q, got nil", tc.name, tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("%s: expected error containing %q, got %q", tc.name, tc.wantErr, err.Error())
			}
		}
	})

	t.Run("base_patch builds real divergent git history", func(t *testing.T) {
		t.Setenv("GIT_CONFIG_COUNT", "1")
		t.Setenv("GIT_CONFIG_KEY_0", "init.defaultBranch")
		t.Setenv("GIT_CONFIG_VALUE_0", "change")

		m := `schema_version: "1.0.0"
case_id: "sample-case"
title: "Divergent base test"
description: "Verify base_patch creates real divergent git history"
baseline:
  source: "baseline"
  copy_exclude: [".git"]
config:
  lint_profile: ""
  archcheck_config: ""
contracts_file: "contracts.md"
baseline_checks:
  - id: "go-test-baseline"
    tool: "go"
    argv: ["test", "-count=1", "./..."]
    expect_exit: 0
variants:
  - id: "divergent"
    role: "accepted_control"
    patch: "patches/regression.patch"
    base_patch: "patches/upstream.patch"
    deterministic:
      version: "1.0.0"
      checks:
        - id: "go-test"
          tool: "go"
          argv: ["test", "-count=1", "./..."]
          expect_exit: 0
        - id: "div-count"
          tool: "git"
          argv: ["rev-list", "--left-right", "--count", "{base}...HEAD"]
          expect_exit: 0
          expect_contains: ["1\t1"]
        - id: "div-log"
          tool: "git"
          argv: ["log", "--left-right", "--name-status", "--oneline", "{base}...HEAD"]
          expect_exit: 0
          expect_contains: ["D\textra.txt"]
        - id: "three-dot-clean"
          tool: "git"
          argv: ["diff", "--name-status", "{base}...HEAD"]
          expect_exit: 0
          forbid_contains: ["extra.txt"]
    semantic:
      version: "1.0.0"
      packet:
        contracts: "contracts.md"
        context_files: ["sample.go"]
      expected_verdict: "accept"
      allow_zero_findings: true
`
		kitRoot, corpusDir, caseDir := createSyntheticCorpus(t, m, commentPatch)
		writeFile(t, filepath.Join(caseDir, "baseline", "extra.txt"), "keep\n")
		upstreamDeletePatch := "diff --git a/extra.txt b/extra.txt\ndeleted file mode 100644\n--- a/extra.txt\n+++ /dev/null\n@@ -1 +0,0 @@\n-keep\n"
		writeFile(t, filepath.Join(caseDir, "patches", "upstream.patch"), upstreamDeletePatch)

		rep := br.RunCorpus(br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir})
		if rep.ExitCode != br.ExitOK {
			b, _ := json.MarshalIndent(rep, "", "  ")
			t.Fatalf("divergent base replay failed (%d):\n%s", rep.ExitCode, b)
		}
		if rep.Cases[0].Variants[0].BasePatchDigest == "" {
			t.Fatal("expected non-empty BasePatchDigest for divergent variant")
		}

		// Missing or corrupt base_patch fails closed as ExitSetupError.
		writeFile(t, filepath.Join(caseDir, "patches", "upstream.patch"), "not a patch\n")
		badRep := br.RunCorpus(br.ReplayOptions{KitRoot: kitRoot, CorpusDir: corpusDir})
		if badRep.ExitCode != br.ExitSetupError {
			t.Fatalf("corrupt base_patch must fail closed with ExitSetupError (2), got %d", badRep.ExitCode)
		}
	})
}
