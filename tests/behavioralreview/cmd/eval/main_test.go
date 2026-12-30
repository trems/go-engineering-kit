package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/trems/go-engineering-kit/tests/behavioralreview/eval"
)

func exampleDir(t *testing.T) string {
	t.Helper()
	return filepath.Join("..", "..", "eval", "testdata", "before-after")
}

func TestCLIScoreAndCompareExample(t *testing.T) {
	t.Parallel()
	ex := exampleDir(t)

	t.Run("score text and json", func(t *testing.T) {
		t.Parallel()
		var out, errBuf bytes.Buffer
		rc := run([]string{
			"score",
			"--run", filepath.Join(ex, "run-before"),
			"--grader", filepath.Join(ex, "grader-before.json"),
			"--blind", filepath.Join(ex, "blind-before"),
			"--format", "json",
		}, &out, &errBuf)
		if rc != 0 {
			t.Fatalf("score rc=%d stderr=%s", rc, errBuf.String())
		}
		var rep eval.ScoreReport
		if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
			t.Fatalf("unmarshal score report: %v", err)
		}
		if !rep.ProvenanceValid || !rep.ContractValid {
			t.Fatalf("expected valid example run, got prov=%v contract=%v", rep.ProvenanceIssues, rep.ContractIssues)
		}
	})

	t.Run("compare writes output file", func(t *testing.T) {
		t.Parallel()
		outFile := filepath.Join(t.TempDir(), "compare.txt")
		var out, errBuf bytes.Buffer
		rc := run([]string{
			"compare",
			"--before-run", filepath.Join(ex, "run-before"),
			"--before-grader", filepath.Join(ex, "grader-before.json"),
			"--before-blind", filepath.Join(ex, "blind-before"),
			"--after-run", filepath.Join(ex, "run-after"),
			"--after-grader", filepath.Join(ex, "grader-after.json"),
			"--after-blind", filepath.Join(ex, "blind-after"),
			"--format", "text",
			"--out", outFile,
			"--fail-on-incomparable",
		}, &out, &errBuf)
		if rc != 0 {
			t.Fatalf("compare rc=%d stderr=%s", rc, errBuf.String())
		}
		data, err := os.ReadFile(outFile)
		if err != nil {
			t.Fatalf("read outFile: %v", err)
		}
		if !strings.Contains(string(data), "comparable:      true") ||
			!strings.Contains(string(data), "ctrl_findings=") ||
			!strings.Contains(string(data), "coverage_matched(cause=false,unsup=false,fab=false)") {
			t.Fatalf("unexpected text output:\n%s", string(data))
		}
	})

	t.Run("out overlapping input or symlink exits 2", func(t *testing.T) {
		t.Parallel()
		var out, errBuf bytes.Buffer
		rc := run([]string{
			"score",
			"--run", filepath.Join(ex, "run-before"),
			"--grader", filepath.Join(ex, "grader-before.json"),
			"--out", filepath.Join(ex, "run-before", "results.json"),
		}, &out, &errBuf)
		if rc != 2 {
			t.Fatalf("expected rc=2 for overlapping --out, got %d", rc)
		}
		tmp := t.TempDir()
		realFile := filepath.Join(tmp, "target.txt")
		if err := os.WriteFile(realFile, []byte("keep"), 0o644); err != nil {
			t.Fatal(err)
		}
		sym := filepath.Join(tmp, "out-link.txt")
		if err := os.Symlink(realFile, sym); err != nil {
			t.Fatal(err)
		}
		rc = run([]string{
			"score",
			"--run", filepath.Join(ex, "run-before"),
			"--grader", filepath.Join(ex, "grader-before.json"),
			"--out", sym,
		}, &out, &errBuf)
		if rc != 2 {
			t.Fatalf("expected rc=2 for symlink --out, got %d", rc)
		}
	})

	t.Run("compare changed corpus with --fail-on-incomparable exits 1", func(t *testing.T) {
		t.Parallel()
		var out, errBuf bytes.Buffer
		rc := run([]string{
			"compare",
			"--before-run", filepath.Join(ex, "run-before"),
			"--before-grader", filepath.Join(ex, "grader-before.json"),
			"--after-run", filepath.Join(ex, "run-after"),
			"--after-grader", filepath.Join(ex, "grader-after-changed-corpus.json"),
			"--format", "json",
			"--fail-on-incomparable",
		}, &out, &errBuf)
		if rc != 1 {
			t.Fatalf("expected rc=1 for incomparable with --fail-on-incomparable, got %d (stderr=%s)", rc, errBuf.String())
		}
		var rep eval.CompareReport
		if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
			t.Fatalf("unmarshal compare report: %v", err)
		}
		if rep.Comparable || rep.VerdictDelta != nil {
			t.Fatalf("expected incomparable with nil delta, got %+v", rep)
		}
	})

	t.Run("invalid flags and missing files exit 2", func(t *testing.T) {
		t.Parallel()
		var out, errBuf bytes.Buffer
		if rc := run([]string{}, &out, &errBuf); rc != 2 {
			t.Fatalf("empty args rc=%d, want 2", rc)
		}
		if rc := run([]string{"unknown"}, &out, &errBuf); rc != 2 {
			t.Fatalf("unknown subcmd rc=%d, want 2", rc)
		}
		if rc := run([]string{"score", "--run", "/nonexistent", "--grader", "/nonexistent"}, &out, &errBuf); rc != 2 {
			t.Fatalf("missing files rc=%d, want 2", rc)
		}
	})
}
