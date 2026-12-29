package runner

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/trems/go-engineering-kit/kit/internal/report"
)

func TestDiffImpactRadiusGateInvarianceAndCollectorFailure(t *testing.T) {
	setupRepo := func(t *testing.T, nImporters int) (string, string) {
		t.Helper()
		repo := t.TempDir()
		gitCmd(t, repo, "init", "-q", ".")
		write(t, filepath.Join(repo, "go.mod"), "module example.com/ir\n\ngo 1.26.0\n")
		write(t, filepath.Join(repo, ".golangci.yml"), "version: \"2\"\n")
		write(t, filepath.Join(repo, "target", "t.go"), "package target\n\nfunc T() int { return 1 }\n")
		for i := 0; i < nImporters; i++ {
			name := fmt.Sprintf("imp%02d", i)
			write(t, filepath.Join(repo, name, "i.go"), fmt.Sprintf("package %s\n\nimport \"example.com/ir/target\"\n\nfunc F() int { return target.T() }\n", name))
		}
		gitCmd(t, repo, "add", "-A")
		gitCmd(t, repo, "commit", "-qm", "base")
		base := gitCmd(t, repo, "rev-parse", "HEAD")
		write(t, filepath.Join(repo, "target", "t.go"), "package target\n\nfunc T() int { return 2 }\n")
		return repo, base
	}

	decode := func(t *testing.T, out string) report.Report {
		t.Helper()
		var rep report.Report
		if err := json.Unmarshal([]byte(out), &rep); err != nil {
			t.Fatalf("invalid json: %v\n%s", err, out)
		}
		return rep
	}

	t.Run("high impact radius never changes findings summary or exit code", func(t *testing.T) {
		repo, base := setupRepo(t, 5)
		common := Options{
			Dir: repo, Base: base, Config: filepath.Join(repo, ".golangci.yml"),
			AllowParallelRunners: true, Format: "json", FailOnAdvisory: true,
			Exec: cleanExec(),
		}
		outNo, codeNo, err := Diff(common)
		if err != nil {
			t.Fatalf("Diff without design metrics: %v", err)
		}
		withDM := common
		withDM.DesignMetrics = true
		outYes, codeYes, err := Diff(withDM)
		if err != nil {
			t.Fatalf("Diff with design metrics: %v", err)
		}
		if codeNo != codeYes || codeYes != 0 {
			t.Fatalf("exit codes differ or non-zero: without=%d with=%d", codeNo, codeYes)
		}
		rNo, rYes := decode(t, outNo), decode(t, outYes)
		if rNo.DesignMetricsDelta != nil {
			t.Errorf("design_metrics_delta must be omitted without flag")
		}
		if rYes.DesignMetricsDelta == nil {
			t.Fatal("missing design_metrics_delta with flag")
		}
		if !reflect.DeepEqual(rNo.Findings, rYes.Findings) || !reflect.DeepEqual(rNo.Summary, rYes.Summary) {
			t.Errorf("findings/summary differ:\nwithout=%+v %+v\nwith=%+v %+v", rNo.Findings, rNo.Summary, rYes.Findings, rYes.Summary)
		}
		if len(rYes.GateFindings) != 0 {
			t.Errorf("expected 0 gate findings, got %+v", rYes.GateFindings)
		}
		if len(rYes.DesignMetricsDelta.Packages) != 1 || rYes.DesignMetricsDelta.Packages[0].ImpactRadius == nil {
			t.Fatalf("expected impact_radius on target package, got %+v", rYes.DesignMetricsDelta.Packages)
		}
		foundCue := false
		for _, s := range rYes.DesignMetricsDelta.Signals {
			if s.ID == "high-impact-radius" {
				foundCue = true
			}
		}
		if !foundCue {
			t.Errorf("expected high-impact-radius signal, got %+v", rYes.DesignMetricsDelta.Signals)
		}
	})

	t.Run("blocking finding identical with and without design metrics", func(t *testing.T) {
		repo, base := setupRepo(t, 5)
		blockExec := &fakeExec{run: func(c call) Result {
			if c.name == "golangci-lint" {
				return Result{
					ExitCode: 1,
					Stdout:   []byte(`{"Issues":[{"FromLinter":"govet","Text":"bad","Severity":"error","Pos":{"Filename":"target/t.go","Line":3,"Column":1}}]}`),
				}
			}
			return Result{ExitCode: 1, Err: os.ErrNotExist}
		}}
		common := Options{
			Dir: repo, Base: base, Config: filepath.Join(repo, ".golangci.yml"),
			AllowParallelRunners: true, Format: "json", Exec: blockExec,
		}
		outNo, codeNo, err := Diff(common)
		if err != nil {
			t.Fatalf("Diff without design metrics: %v", err)
		}
		withDM := common
		withDM.DesignMetrics = true
		outYes, codeYes, err := Diff(withDM)
		if err != nil {
			t.Fatalf("Diff with design metrics: %v", err)
		}
		if codeNo != codeYes || codeYes != 1 {
			t.Fatalf("exit codes differ or not 1: without=%d with=%d", codeNo, codeYes)
		}
		rNo, rYes := decode(t, outNo), decode(t, outYes)
		if rYes.Summary.Blocking < 1 {
			t.Fatalf("expected >=1 blocking finding, got %+v", rYes.Summary)
		}
		if !reflect.DeepEqual(rNo.Findings, rYes.Findings) || !reflect.DeepEqual(rNo.Summary, rYes.Summary) {
			t.Errorf("findings/summary differ:\nwithout=%+v %+v\nwith=%+v %+v", rNo.Findings, rNo.Summary, rYes.Findings, rYes.Summary)
		}
	})

	t.Run("collector failure leaves note, absent delta, and unchanged exit code", func(t *testing.T) {
		repo, base := setupRepo(t, 2)
		// Syntax error in untouched file forces CollectDelta parse failure.
		write(t, filepath.Join(repo, "imp00", "i.go"), "package imp00\nfunc broken( {\n")
		common := Options{
			Dir: repo, Base: base, Config: filepath.Join(repo, ".golangci.yml"),
			AllowParallelRunners: true, Format: "json", Exec: cleanExec(), DesignMetrics: true,
		}
		out, code, err := Diff(common)
		if err != nil {
			t.Fatalf("Diff with collector failure: %v", err)
		}
		if code != 0 {
			t.Fatalf("collector failure must not alter exit code, got %d\n%s", code, out)
		}
		rep := decode(t, out)
		if rep.DesignMetricsDelta != nil {
			t.Errorf("collector failure must leave design_metrics_delta absent, got %+v", rep.DesignMetricsDelta)
		}
		hasNote := false
		for _, n := range rep.Notes {
			if strings.Contains(n, "design metrics delta skipped:") {
				hasNote = true
			}
		}
		if !hasNote {
			t.Errorf("expected 'design metrics delta skipped:' note, got %v", rep.Notes)
		}
	})
}
