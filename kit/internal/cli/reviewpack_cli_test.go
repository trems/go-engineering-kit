package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/trems/go-engineering-kit/kit/internal/reviewpack"
)

func TestCLIReviewPackHelpAndFlagValidation(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := Run([]string{"--help"}, &stdout, &stderr); code != 0 {
		t.Fatalf("--help code=%d", code)
	}
	if !strings.Contains(stdout.String(), "review-pack") {
		t.Fatalf("top help missing review-pack:\n%s", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := Run([]string{"review-pack", "--help"}, &stdout, &stderr); code != 0 {
		t.Fatalf("review-pack --help code=%d", code)
	}
	help := stdout.String() + stderr.String()
	for _, want := range []string{"--base", "--dir", "--profile", "--tags", "--multi-module", "--format", "markdown", "json"} {
		if !strings.Contains(help, want) {
			t.Errorf("review-pack help missing %q:\n%s", want, help)
		}
	}

	// Reject output-file, apply, no-gate-integrity, and unsupported formats.
	for _, badArgs := range [][]string{
		{"review-pack", "--output", "/tmp/out.md"},
		{"review-pack", "--apply"},
		{"review-pack", "--no-gate-integrity"},
		{"review-pack", "--format", "agent"},
		{"review-pack", "--format", "sarif"},
		{"review-pack", "--multi-module", "bogus"},
		{"review-pack", "extra-pos-arg"},
	} {
		stdout.Reset()
		stderr.Reset()
		if code := Run(badArgs, &stdout, &stderr); code != 2 {
			t.Errorf("Run(%v) code=%d want 2 (stderr=%q)", badArgs, code, stderr.String())
		}
		if stdout.Len() != 0 {
			t.Errorf("Run(%v) must not print pack on error, stdout=%q", badArgs, stdout.String())
		}
	}
}

func TestCLIReviewPackIntegration(t *testing.T) {
	repo := newCLIRepo(t)
	gekBin := buildGekBinary(t)

	// Missing base fails closed with exit 2.
	out, errb, code := runGek(t, gekBin, "review-pack", "--base", "does-not-exist", "--dir", repo)
	if code != 2 || out != "" {
		t.Fatalf("missing base: code=%d out=%q err=%q (want 2, empty out)", code, out, errb)
	}

	// Default format is markdown; exits 0.
	mdOut, errb, code := runGek(t, gekBin, "review-pack", "--dir", repo)
	if code != 0 {
		t.Fatalf("review-pack markdown code=%d err=%s\n%s", code, errb, mdOut)
	}
	for _, want := range []string{"# gek review-pack", "Source diff exit code:", "## Changed Scope", "## Architecture Contracts"} {
		if !strings.Contains(mdOut, want) {
			t.Errorf("markdown output missing %q:\n%s", want, mdOut)
		}
	}

	// JSON format emits schema_version=1 pack.
	jsonOut, errb, code := runGek(t, gekBin, "review-pack", "--dir", repo, "--format", "json")
	if code != 0 {
		t.Fatalf("review-pack json code=%d err=%s\n%s", code, errb, jsonOut)
	}
	var pack reviewpack.Pack
	if err := json.Unmarshal([]byte(jsonOut), &pack); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, jsonOut)
	}
	if pack.SchemaVersion != 1 || pack.Baseline == "" {
		t.Fatalf("unexpected pack: schema=%d baseline=%q", pack.SchemaVersion, pack.Baseline)
	}
}
