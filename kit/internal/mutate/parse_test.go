package mutate_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/trems/go-engineering-kit/kit/internal/mutate"
)

func loadFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return b
}

func mutateFixtureMap(t *testing.T, name string, fn func(m map[string]any)) []byte {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(loadFixture(t, name), &m); err != nil {
		t.Fatalf("unmarshal %s: %v", name, err)
	}
	fn(m)
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal %s: %v", name, err)
	}
	return b
}

func TestParseCapturedDiffSurvivorFixture(t *testing.T) {
	raw := loadFixture(t, "gremlins_v0.10.2_diff_survivor.json")
	mr, err := mutate.ParseGremlinsReport(raw, ".", 0)
	if err != nil {
		t.Fatalf("ParseGremlinsReport failed: %v", err)
	}
	if mr.GoModule != "example.com/spikemod" {
		t.Fatalf("GoModule = %q, want example.com/spikemod", mr.GoModule)
	}
	if !mr.BaselineVerified || !mr.VerdictPass || mr.VerdictExitCode != 0 {
		t.Fatalf("unexpected verdict/baseline: verified=%v pass=%v exit=%d", mr.BaselineVerified, mr.VerdictPass, mr.VerdictExitCode)
	}
	c := mr.Totals
	if c.TotalDiscovered != 9 || c.InScope != 6 || c.OutOfDiffSkipped != 3 {
		t.Fatalf("scope counts = total:%d in_scope:%d out_of_diff:%d, want 9/6/3", c.TotalDiscovered, c.InScope, c.OutOfDiffSkipped)
	}
	if c.Killed != 3 || c.Lived != 2 || c.NotCovered != 1 || c.Skipped != 3 {
		t.Fatalf("status counts = %+v, want K=3 L=2 NC=1 S=3", c)
	}
	if c.Tested != 5 || c.MatchedFiles != 1 {
		t.Fatalf("tested=%d matched=%d, want 5/1", c.Tested, c.MatchedFiles)
	}
	if mr.Efficacy == nil || *mr.Efficacy < 59.99 || *mr.Efficacy > 60.01 {
		t.Fatalf("efficacy = %v, want ~60.0", mr.Efficacy)
	}
	if mr.Coverage == nil || *mr.Coverage < 83.32 || *mr.Coverage > 83.34 {
		t.Fatalf("coverage = %v, want ~83.33", mr.Coverage)
	}
	// Hotspots must contain only LIVED (2) and NOT COVERED (1).
	if len(mr.Hotspots) != 3 {
		t.Fatalf("hotspots len = %d, want 3: %+v", len(mr.Hotspots), mr.Hotspots)
	}
	for _, h := range mr.Hotspots {
		if h.Status != "LIVED" && h.Status != "NOT COVERED" {
			t.Fatalf("unexpected hotspot status %q", h.Status)
		}
		if h.MutantID == "" || h.Mutator == "" || h.File == "" || h.Line <= 0 {
			t.Fatalf("incomplete hotspot %+v", h)
		}
	}
}

func TestParseCapturedCleanDiffFixture(t *testing.T) {
	raw := loadFixture(t, "gremlins_v0.10.2_clean_diff.json")
	mr, err := mutate.ParseGremlinsReport(raw, ".", 0)
	if err != nil {
		t.Fatalf("ParseGremlinsReport failed: %v", err)
	}
	if mr.Totals.TotalDiscovered != 9 || mr.Totals.InScope != 0 || mr.Totals.OutOfDiffSkipped != 9 {
		t.Fatalf("unexpected scope counts: %+v", mr.Totals)
	}
	if mr.Efficacy != nil {
		t.Fatalf("zero-denominator efficacy must be nil, got %v", *mr.Efficacy)
	}
	if mr.Coverage != nil {
		t.Fatalf("zero-denominator coverage must be nil, got %v", *mr.Coverage)
	}
	if mr.Status != mutate.StatusNothingToMutate {
		t.Fatalf("status = %q, want %q", mr.Status, mutate.StatusNothingToMutate)
	}
}

func TestParseCapturedSmallCLIFixture(t *testing.T) {
	raw := loadFixture(t, "gremlins_v0.10.2_small_cli.json")
	mr, err := mutate.ParseGremlinsReport(raw, ".", 0)
	if err != nil {
		t.Fatalf("ParseGremlinsReport failed: %v", err)
	}
	if mr.Totals.TotalDiscovered != 27 || mr.Totals.Killed != 22 || mr.Totals.Lived != 2 || mr.Totals.NotCovered != 3 {
		t.Fatalf("unexpected totals: %+v", mr.Totals)
	}
	if mr.Efficacy == nil || *mr.Efficacy < 91.66 || *mr.Efficacy > 91.67 {
		t.Fatalf("efficacy = %v, want ~91.67", mr.Efficacy)
	}
}

func TestParseAcceptsAdditiveFieldsInSchema1(t *testing.T) {
	raw := mutateFixtureMap(t, "gremlins_v0.10.2_diff_survivor.json", func(m map[string]any) {
		m["future_additive_field"] = map[string]any{"hello": "world"}
	})
	if _, err := mutate.ParseGremlinsReport(raw, ".", 0); err != nil {
		t.Fatalf("expected additive field in schema 1 to be accepted, got: %v", err)
	}
}

func TestParseRejectsInvalidReports(t *testing.T) {
	cases := []struct {
		name         string
		raw          []byte
		upstreamExit int
		wantSubstr   string
	}{
		{
			name:       "empty",
			raw:        nil,
			wantSubstr: "empty",
		},
		{
			name:       "truncated",
			raw:        []byte(`{"schema_version": 1, "go_module": "x"`),
			wantSubstr: "json",
		},
		{
			name: "wrong schema version",
			raw: mutateFixtureMap(t, "gremlins_v0.10.2_diff_survivor.json", func(m map[string]any) {
				m["schema_version"] = 2
			}),
			wantSubstr: "schema",
		},
		{
			name: "missing baseline_verified",
			raw: mutateFixtureMap(t, "gremlins_v0.10.2_diff_survivor.json", func(m map[string]any) {
				delete(m, "baseline_verified")
			}),
			wantSubstr: "baseline_verified",
		},
		{
			name: "baseline_verified false on exit 0",
			raw: mutateFixtureMap(t, "gremlins_v0.10.2_diff_survivor.json", func(m map[string]any) {
				m["baseline_verified"] = false
			}),
			wantSubstr: "baseline",
		},
		{
			name: "missing verdict",
			raw: mutateFixtureMap(t, "gremlins_v0.10.2_diff_survivor.json", func(m map[string]any) {
				delete(m, "verdict")
			}),
			wantSubstr: "verdict",
		},
		{
			name: "missing config",
			raw: mutateFixtureMap(t, "gremlins_v0.10.2_diff_survivor.json", func(m map[string]any) {
				delete(m, "config")
			}),
			wantSubstr: "config",
		},
		{
			name: "unknown mutation status",
			raw: mutateFixtureMap(t, "gremlins_v0.10.2_diff_survivor.json", func(m map[string]any) {
				files := m["files"].([]any)
				f0 := files[0].(map[string]any)
				muts := f0["mutations"].([]any)
				muts[0].(map[string]any)["status"] = "MYSTERY"
			}),
			wantSubstr: "status",
		},
		{
			name: "negative count",
			raw: mutateFixtureMap(t, "gremlins_v0.10.2_diff_survivor.json", func(m map[string]any) {
				m["mutants_killed"] = -1
			}),
			wantSubstr: "negative",
		},
		{
			name: "mismatched total",
			raw: mutateFixtureMap(t, "gremlins_v0.10.2_diff_survivor.json", func(m map[string]any) {
				m["mutants_total"] = 99
			}),
			wantSubstr: "total",
		},
		{
			name: "mismatched killed count vs entries",
			raw: mutateFixtureMap(t, "gremlins_v0.10.2_diff_survivor.json", func(m map[string]any) {
				m["mutants_killed"] = 4
				m["mutants_lived"] = 1
			}),
			wantSubstr: "count",
		},
		{
			name: "verdict pass false on exit 0",
			raw: mutateFixtureMap(t, "gremlins_v0.10.2_diff_survivor.json", func(m map[string]any) {
				v := m["verdict"].(map[string]any)
				v["pass"] = false
			}),
			upstreamExit: 0,
			wantSubstr:   "verdict",
		},
		{
			name: "verdict exit_code mismatch",
			raw: mutateFixtureMap(t, "gremlins_v0.10.2_diff_survivor.json", func(m map[string]any) {
				v := m["verdict"].(map[string]any)
				v["exit_code"] = 10
			}),
			upstreamExit: 0,
			wantSubstr:   "exit",
		},
		{
			name: "path escape outside module",
			raw: mutateFixtureMap(t, "gremlins_v0.10.2_diff_survivor.json", func(m map[string]any) {
				files := m["files"].([]any)
				files[0].(map[string]any)["file_name"] = "../escape.go"
			}),
			wantSubstr: "path",
		},
		{
			name: "absolute path in file_name",
			raw: mutateFixtureMap(t, "gremlins_v0.10.2_diff_survivor.json", func(m map[string]any) {
				files := m["files"].([]any)
				files[0].(map[string]any)["file_name"] = "/etc/passwd.go"
			}),
			wantSubstr: "path",
		},
		{
			name: "diff file path escape",
			raw: mutateFixtureMap(t, "gremlins_v0.10.2_diff_survivor.json", func(m map[string]any) {
				d := m["diff"].(map[string]any)
				d["files"] = []any{map[string]any{"file_name": "../outside.go", "changes": []any{}, "walked": true}}
			}),
			wantSubstr: "path",
		},
		{
			name: "ambient threshold efficacy leaked",
			raw: mutateFixtureMap(t, "gremlins_v0.10.2_diff_survivor.json", func(m map[string]any) {
				cfg := m["config"].(map[string]any)
				cfg["unleash.threshold.efficacy"] = "80"
			}),
			wantSubstr: "config",
		},
		{
			name: "ambient fail-on leaked",
			raw: mutateFixtureMap(t, "gremlins_v0.10.2_diff_survivor.json", func(m map[string]any) {
				cfg := m["config"].(map[string]any)
				cfg["unleash.fail-on"] = "timed-out"
			}),
			wantSubstr: "config",
		},
		{
			name: "ambient cache-dir leaked",
			raw: mutateFixtureMap(t, "gremlins_v0.10.2_diff_survivor.json", func(m map[string]any) {
				cfg := m["config"].(map[string]any)
				cfg["unleash.cache-dir"] = "/tmp/cache"
			}),
			wantSubstr: "config",
		},
		{
			name: "ambient exclude-files leaked",
			raw: mutateFixtureMap(t, "gremlins_v0.10.2_diff_survivor.json", func(m map[string]any) {
				cfg := m["config"].(map[string]any)
				cfg["unleash.exclude-files"] = []any{"foo_gen.go"}
			}),
			wantSubstr: "config",
		},
		{
			name: "ambient coverage-profile leaked",
			raw: mutateFixtureMap(t, "gremlins_v0.10.2_diff_survivor.json", func(m map[string]any) {
				cfg := m["config"].(map[string]any)
				cfg["unleash.coverage-profile"] = "cov.out"
			}),
			wantSubstr: "config",
		},
		{
			name: "ambient package thresholds leaked",
			raw: mutateFixtureMap(t, "gremlins_v0.10.2_diff_survivor.json", func(m map[string]any) {
				cfg := m["config"].(map[string]any)
				cfg["unleash.threshold.packages"] = map[string]any{"example.com/x": map[string]any{"efficacy": 90}}
			}),
			wantSubstr: "config",
		},
		{
			name: "tested mismatch",
			raw: mutateFixtureMap(t, "gremlins_v0.10.2_diff_survivor.json", func(m map[string]any) {
				v := m["verdict"].(map[string]any)
				v["tested"] = 99
			}),
			wantSubstr: "tested",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := mutate.ParseGremlinsReport(tc.raw, ".", tc.upstreamExit)
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantSubstr)
			}
			if !strings.Contains(strings.ToLower(err.Error()), tc.wantSubstr) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.wantSubstr)
			}
		})
	}
}
