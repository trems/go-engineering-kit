package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIDoctorWarningsProblemsAndExits(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not installed")
	}
	if _, err := exec.LookPath("golangci-lint"); err != nil {
		t.Skip("golangci-lint not installed")
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/doccli\n\ngo 1.26.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Valid v2 config with risky setting -> warning only, exit 0.
	riskyCfg := "version: \"2\"\nissues:\n  uniq-by-line: true\nlinters:\n  exclusions:\n    presets:\n      - std-error-handling\n"
	if err := os.WriteFile(filepath.Join(dir, ".golangci.yml"), []byte(riskyCfg), 0o600); err != nil {
		t.Fatal(err)
	}

	var out, errBuf bytes.Buffer
	code := Run([]string{"doctor", "--dir", dir, "--format", "json"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("warning-only run want exit 0, got %d: %s\n%s", code, errBuf.String(), out.String())
	}
	var doc struct {
		Warnings []string `json:"warnings"`
		Problems []string `json:"problems"`
	}
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out.String())
	}
	if len(doc.Warnings) < 2 {
		t.Fatalf("expected warnings for preset and uniq-by-line, got %v", doc.Warnings)
	}
	if len(doc.Problems) != 0 {
		t.Fatalf("expected no problems, got %v", doc.Problems)
	}

	// Text and markdown distinguish warnings from problems.
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"doctor", "--dir", dir, "--format", "text"}, &out, &errBuf); code != 0 {
		t.Fatalf("text warning-only want exit 0, got %d", code)
	}
	if !strings.Contains(out.String(), "Warnings:") || strings.Contains(out.String(), "Problems:") {
		t.Fatalf("text output mismatch:\n%s", out.String())
	}
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"doctor", "--dir", dir, "--format", "markdown"}, &out, &errBuf); code != 0 {
		t.Fatalf("markdown warning-only want exit 0, got %d", code)
	}
	if !strings.Contains(out.String(), "## Warnings") || strings.Contains(out.String(), "## Problems") {
		t.Fatalf("markdown output mismatch:\n%s", out.String())
	}

	// Invalid archcheck.yaml -> problem, exit 1.
	if err := os.WriteFile(filepath.Join(dir, "archcheck.yaml"), []byte("version: 1\nunknown_field: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"doctor", "--dir", dir, "--format", "json"}, &out, &errBuf); code != 1 {
		t.Fatalf("invalid archcheck want exit 1, got %d: %s\n%s", code, errBuf.String(), out.String())
	}
	doc = struct {
		Warnings []string `json:"warnings"`
		Problems []string `json:"problems"`
	}{}
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out.String())
	}
	if len(doc.Problems) == 0 {
		t.Fatalf("expected problems for invalid archcheck.yaml, got none")
	}

	// Invalid flag / missing config path -> exit 2.
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"doctor", "--dir", dir, "--config", filepath.Join(dir, "missing.yml")}, &out, &errBuf); code != 2 {
		t.Fatalf("missing --config want exit 2, got %d", code)
	}
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"doctor", "--dir", dir, "--bogus-flag"}, &out, &errBuf); code != 2 {
		t.Fatalf("bogus flag want exit 2, got %d", code)
	}
}
