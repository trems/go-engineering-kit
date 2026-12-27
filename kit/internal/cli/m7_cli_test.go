package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/trems/go-engineering-kit/kit/internal/report"
)

func writeComparableAuditJSON(t *testing.T, path string, findings []report.Finding, tags []string) {
	t.Helper()
	rep := report.NewReport("audit", []string{"."}, tags, findings)
	rep.ModulePlan = report.ModulePlan{Discovered: []string{"."}, Selected: []string{"."}, Checked: []string{"."}}
	rep.Context = &report.ReportContext{Profile: "standard", MultiModule: "auto"}
	rep.Versions = map[string]string{"gek": "0.5.0-dev", "gek_commit": "abc1234", "go": "go1.27.4", "go_platform": "linux/amd64", "cgo_enabled": "0", "golangci-lint": "2.16.0"}
	rep.ToolStats = map[string]report.ToolStat{"golangci-lint": {Ran: true, Findings: len(findings)}}
	rep.Complete = true
	rep.ConfigDigests = map[string]string{".:golangci-lint": strings.Repeat("a", 64)}
	rep.PolicyDigest = strings.Repeat("b", 64)
	data, err := report.RenderJSON(rep)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCLICompareComparableAndUnavailable(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "base.json")
	cur := filepath.Join(dir, "cur.json")
	diffTag := filepath.Join(dir, "diff_tag.json")

	fOld := report.Finding{Tool: "golangci-lint", Rule: "errcheck", Severity: "blocking", Module: ".", File: "a.go", Line: 10, Message: "unchecked"}
	fShift := report.Finding{Tool: "golangci-lint", Rule: "errcheck", Severity: "blocking", Module: ".", File: "a.go", Line: 25, Message: "unchecked"}
	fNew := report.Finding{Tool: "golangci-lint", Rule: "ineffassign", Severity: "blocking", Module: ".", File: "b.go", Line: 5, Message: "ineffectual"}
	writeComparableAuditJSON(t, base, []report.Finding{fOld}, []string{})
	writeComparableAuditJSON(t, cur, []report.Finding{fShift, fNew}, []string{})
	writeComparableAuditJSON(t, diffTag, []report.Finding{fShift}, []string{"integration"})

	// Comparable -> 1 existing (line shifted), 1 new, 0 fixed.
	var out, errBuf bytes.Buffer
	if code := Run([]string{"compare", "--baseline", base, "--current", cur, "--format", "json"}, &out, &errBuf); code != 0 {
		t.Fatalf("compare exit %d: %s", code, errBuf.String())
	}
	var cmp report.Comparison
	if err := json.Unmarshal(out.Bytes(), &cmp); err != nil {
		t.Fatalf("invalid compare json: %v\n%s", err, out.String())
	}
	if !cmp.Comparable || len(cmp.Existing) != 1 || len(cmp.New) != 1 || len(cmp.Fixed) != 0 {
		t.Fatalf("unexpected comparison: %+v", cmp)
	}

	// Non-comparable tags -> comparable=false, empty slices.
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"compare", "--baseline", base, "--current", diffTag, "--format", "summary"}, &out, &errBuf); code != 0 {
		t.Fatalf("compare unavailable exit %d: %s", code, errBuf.String())
	}
	if !strings.Contains(strings.ToLower(out.String()), "unavailable") {
		t.Fatalf("expected unavailable message, got:\n%s", out.String())
	}

	// Missing required flag -> exit 2.
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"compare", "--baseline", base}, &out, &errBuf); code != 2 {
		t.Fatalf("expected exit 2 on missing --current, got %d", code)
	}
}

// A stripped, null, or emptied findings array must make the comparison
// unavailable (exit 0, comparable=false, no fabricated delta) — Codex P1 #2.
func TestCLICompareStrippedFindingsUnavailable(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "base.json")

	fOld := report.Finding{Tool: "golangci-lint", Rule: "errcheck", Severity: "blocking", Module: ".", File: "a.go", Line: 10, Message: "unchecked"}
	writeComparableAuditJSON(t, base, []report.Finding{fOld}, []string{})

	raw, err := os.ReadFile(base)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	variants := map[string]json.RawMessage{
		"stripped": nil, // del(.findings)
		"null":     json.RawMessage("null"),
		"empty":    json.RawMessage("[]"),
	}
	for name, value := range variants {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(dir, name+".json")
			cur := map[string]json.RawMessage{}
			if err := json.Unmarshal(raw, &cur); err != nil {
				t.Fatal(err)
			}
			if value == nil {
				delete(cur, "findings")
			} else {
				cur["findings"] = value
			}
			data, err := json.Marshal(cur)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
			var out, errBuf bytes.Buffer
			if code := Run([]string{"compare", "--baseline", base, "--current", path, "--format", "json"}, &out, &errBuf); code != 0 {
				t.Fatalf("compare exit %d: %s", code, errBuf.String())
			}
			var cmp report.Comparison
			if err := json.Unmarshal(out.Bytes(), &cmp); err != nil {
				t.Fatalf("invalid compare json: %v\n%s", err, out.String())
			}
			if cmp.Comparable {
				t.Fatalf("stripped findings must not be comparable: %+v", cmp)
			}
			if !strings.Contains(strings.Join(cmp.Reasons, "; "), "findings") {
				t.Fatalf("expected concrete findings reason, got: %v", cmp.Reasons)
			}
			if len(cmp.New) != 0 || len(cmp.Fixed) != 0 || len(cmp.Existing) != 0 {
				t.Fatalf("unavailable comparison must not fabricate delta: %+v", cmp)
			}
		})
	}
}
