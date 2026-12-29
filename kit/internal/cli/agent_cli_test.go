package cli

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func buildGekBinary(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "gek")
	cmd := exec.CommandContext(context.Background(), "go", "build", "-o", bin, "../../cmd/gek")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build gek binary: %v\n%s", err, out)
	}
	return bin
}

func runGek(t *testing.T, bin string, args ...string) (string, string, int) {
	t.Helper()
	cmd := exec.CommandContext(context.Background(), bin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err == nil {
		return stdout.String(), stderr.String(), 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return stdout.String(), stderr.String(), ee.ExitCode()
	}
	t.Fatalf("run gek %v: %v", args, err)
	return "", "", -1
}

func TestCLIAgentFormatExitParityAndSections(t *testing.T) {
	repo := newCLIRepo(t)
	gekBin := buildGekBinary(t)

	// test / test-race accept --format agent with exit 0.
	for _, sub := range []string{"test", "test-race"} {
		out, errb, code := runGek(t, gekBin, sub, "--dir", repo, "--format", "agent")
		if code != 0 {
			t.Fatalf("%s --format agent code=%d err=%s\n%s", sub, code, errb, out)
		}
		if !strings.Contains(out, "STATUS: PASS") {
			t.Fatalf("%s --format agent missing STATUS: PASS:\n%s", sub, out)
		}
	}

	// diff with gate config edit + bare nolint suppression: exceptions appear
	// before findings and hints are emitted once per tag.
	writeFile(t, filepath.Join(repo, ".golangci.yml"), "version: \"2\"\n# modified\n")
	writeFile(t, filepath.Join(repo, "x.go"), "package m\n\n//nolint\nfunc Add(a, b int) int { return a + b }\n")

	agentOut, agentErr, agentCode := runGek(t, gekBin, "diff", "--dir", repo, "--format", "agent")
	_, jsonErr, jsonCode := runGek(t, gekBin, "diff", "--dir", repo, "--format", "json")
	if agentCode != jsonCode {
		t.Fatalf("diff exit code mismatch: agent=%d json=%d\nagentErr=%s\njsonErr=%s", agentCode, jsonCode, agentErr, jsonErr)
	}
	if !strings.Contains(agentOut, "EXCEPTIONS & SUPPRESSIONS") {
		t.Fatalf("diff --format agent missing EXCEPTIONS & SUPPRESSIONS:\n%s", agentOut)
	}
	for _, want := range []string{"GATE-CONFIG", "BARE-NOLINT", "HINTS"} {
		if !strings.Contains(agentOut, want) {
			t.Errorf("diff --format agent missing %q:\n%s", want, agentOut)
		}
	}

	// With --fail-on-gate, exit code must match across formats (exit 1).
	_, _, agentCode = runGek(t, gekBin, "diff", "--dir", repo, "--fail-on-gate", "--format", "agent")
	_, _, jsonCode = runGek(t, gekBin, "diff", "--dir", repo, "--fail-on-gate", "--format", "json")
	if agentCode != 1 || jsonCode != 1 {
		t.Fatalf("diff --fail-on-gate exit codes: agent=%d json=%d (want 1, 1)", agentCode, jsonCode)
	}

	// check-architecture without archcheck.yaml skips (existing contract: exit 0).
	agentOut, agentErr, agentCode = runGek(t, gekBin, "check-architecture", "--dir", repo, "--format", "agent")
	_, jsonErr, jsonCode = runGek(t, gekBin, "check-architecture", "--dir", repo, "--format", "json")
	if agentCode != jsonCode || agentCode != 0 {
		t.Fatalf("check-architecture no-config mismatch: agent=%d json=%d\nagentErr=%s\njsonErr=%s", agentCode, jsonCode, agentErr, jsonErr)
	}
	if !strings.Contains(agentOut, "STATUS: PASS") {
		t.Fatalf("check-architecture no-config --format agent missing STATUS: PASS:\n%s", agentOut)
	}

	// check-architecture with invalid archcheck.yaml fails closed with matching exit code.
	writeFile(t, filepath.Join(repo, "archcheck.yaml"), "version: 1\narchitecture_summary: 123\n")
	_, agentErr, agentCode = runGek(t, gekBin, "check-architecture", "--dir", repo, "--format", "agent")
	_, jsonErr, jsonCode = runGek(t, gekBin, "check-architecture", "--dir", repo, "--format", "json")
	if agentCode != jsonCode || agentCode == 0 {
		t.Fatalf("check-architecture invalid-config mismatch: agent=%d json=%d\nagentErr=%s\njsonErr=%s", agentCode, jsonCode, agentErr, jsonErr)
	}

	// check-architecture with valid archcheck.yaml runs real built-in gek archcheck and passes.
	writeFile(t, filepath.Join(repo, "archcheck.yaml"), "version: 1\nprotected_packages: [\"**/domain\"]\narchitecture_summary: \"cmd -> service -> domain\"\n")
	agentOut, agentErr, agentCode = runGek(t, gekBin, "check-architecture", "--dir", repo, "--format", "agent")
	if agentCode != 0 {
		t.Fatalf("check-architecture --format agent code=%d err=%s\n%s", agentCode, agentErr, agentOut)
	}
	if !strings.Contains(agentOut, "STATUS: PASS") {
		t.Fatalf("check-architecture --format agent missing STATUS: PASS:\n%s", agentOut)
	}

	// Invalid format error mentions agent.
	_, agentErr, agentCode = runGek(t, gekBin, "check", "--dir", repo, "--format", "bogus")
	if agentCode != 2 {
		t.Fatalf("invalid format code=%d want 2", agentCode)
	}
	if !strings.Contains(agentErr, "agent") {
		t.Fatalf("invalid format error should mention agent: %s", agentErr)
	}

	if _, err := exec.LookPath("golangci-lint"); err != nil {
		return
	}
	// Reset repo so check/verify/audit run cleanly against unmodified config.
	repoClean := newCLIRepo(t)
	writeFile(t, filepath.Join(repoClean, "archcheck.yaml"), "version: 1\nprotected_packages: [\"**/domain\"]\n")
	for _, sub := range []string{"check", "verify", "audit"} {
		agentOut, agentErr, agentCode = runGek(t, gekBin, sub, "--dir", repoClean, "--format", "agent")
		_, jsonErr, jsonCode = runGek(t, gekBin, sub, "--dir", repoClean, "--format", "json")
		if agentCode != jsonCode || agentCode != 0 {
			t.Fatalf("%s exit mismatch: agent=%d json=%d\nagentErr=%s\njsonErr=%s", sub, agentCode, jsonCode, agentErr, jsonErr)
		}
		if !strings.Contains(agentOut, "STATUS: PASS") {
			t.Errorf("%s --format agent missing STATUS: PASS:\n%s", sub, agentOut)
		}
	}
}
