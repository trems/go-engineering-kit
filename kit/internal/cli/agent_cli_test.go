package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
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

	// With --fail-on-gate, exit code must match across formats (exit 1) and STATUS must be FAIL.
	agentOut, _, agentCode = runGek(t, gekBin, "diff", "--dir", repo, "--fail-on-gate", "--format", "agent")
	_, _, jsonCode = runGek(t, gekBin, "diff", "--dir", repo, "--fail-on-gate", "--format", "json")
	if agentCode != 1 || jsonCode != 1 {
		t.Fatalf("diff --fail-on-gate exit codes: agent=%d json=%d (want 1, 1)", agentCode, jsonCode)
	}
	if !strings.HasPrefix(agentOut, "STATUS: FAIL | cmd=diff |") {
		t.Fatalf("diff --fail-on-gate --format agent must emit STATUS: FAIL header:\n%s", agentOut)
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
		t.Skip("golangci-lint not installed")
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

func runGekWithEnv(t *testing.T, bin string, env []string, args ...string) (string, string, int) {
	t.Helper()
	cmd := exec.CommandContext(context.Background(), bin, args...)
	cmd.Env = env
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

func TestCLIAgentStatusHeaderMatchesExit(t *testing.T) {
	gekBin := buildGekBinary(t)

	t.Run("issue 31 gate-only AGENTS.md replay and format parity", func(t *testing.T) {
		work := t.TempDir()
		runGit := func(args ...string) {
			t.Helper()
			cmd := exec.CommandContext(context.Background(), "git", args...)
			cmd.Dir = work
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}
		runGit("init", "-q")
		runGit("config", "user.name", "GEK regression")
		runGit("config", "user.email", "gek-regression@example.invalid")
		writeFile(t, filepath.Join(work, "go.mod"), "module example.com/statusrepro\n\ngo 1.26.0\n")
		writeFile(t, filepath.Join(work, "add.go"), "package statusrepro\n\nfunc Add(a, b int) int { return a + b }\n")
		writeFile(t, filepath.Join(work, "AGENTS.md"), "# Project rules\n")
		runGit("add", ".")
		runGit("commit", "-qm", "baseline")
		writeFile(t, filepath.Join(work, "AGENTS.md"), "# Project rules\n\nReview gates before merging.\n")

		// Without --fail-on-gate: PASS/0 with gate=1 details retained.
		out, errb, code := runGek(t, gekBin, "diff", "--dir", work, "--base", "HEAD", "--format", "agent")
		if code != 0 {
			t.Fatalf("diff default code=%d err=%s\n%s", code, errb, out)
		}
		firstLine := strings.SplitN(out, "\n", 2)[0]
		wantPass := "STATUS: PASS | cmd=diff | blocking=0 advisory=0 audit=0 gate=1"
		if firstLine != wantPass {
			t.Fatalf("header = %q, want %q\n%s", firstLine, wantPass, out)
		}
		if !strings.Contains(out, "AGENTS.md") || !strings.Contains(out, "GATE-FILE") {
			t.Fatalf("missing gate details:\n%s", out)
		}

		// With --fail-on-gate: FAIL/1 with gate=1 details retained.
		out, errb, code = runGek(t, gekBin, "diff", "--dir", work, "--base", "HEAD", "--fail-on-gate", "--format", "agent")
		if code != 1 {
			t.Fatalf("diff --fail-on-gate code=%d err=%s\n%s", code, errb, out)
		}
		firstLine = strings.SplitN(out, "\n", 2)[0]
		wantFail := "STATUS: FAIL | cmd=diff | blocking=0 advisory=0 audit=0 gate=1"
		if firstLine != wantFail {
			t.Fatalf("header = %q, want %q\n%s", firstLine, wantFail, out)
		}
		if !strings.Contains(out, "AGENTS.md") || !strings.Contains(out, "GATE-FILE") {
			t.Fatalf("missing gate details:\n%s", out)
		}

		// All formats keep exit 1 and valid structured outputs.
		for _, format := range []string{"text", "json", "markdown", "gitlab", "sarif", "summary", "agent"} {
			fout, ferr, fcode := runGek(t, gekBin, "diff", "--dir", work, "--base", "HEAD", "--fail-on-gate", "--format", format)
			if fcode != 1 {
				t.Fatalf("diff --fail-on-gate --format %s code=%d err=%s\n%s", format, fcode, ferr, fout)
			}
			if format == "json" || format == "gitlab" || format == "sarif" {
				if !json.Valid([]byte(fout)) {
					t.Fatalf("format %s invalid JSON:\n%s", format, fout)
				}
			}
		}
	})

	t.Run("fail-closed setup and unavailable race paths never emit PASS", func(t *testing.T) {
		repo := newCLIRepo(t)

		// Missing/unresolvable --base on diff fails closed (exit 2).
		out, _, code := runGek(t, gekBin, "diff", "--dir", repo, "--base", "does-not-exist", "--format", "agent")
		if code != 2 || strings.Contains(out, "STATUS: PASS") {
			t.Fatalf("diff invalid --base code=%d out=%q", code, out)
		}

		// Missing --config on audit --report-only fails closed (exit 2).
		out, _, code = runGek(t, gekBin, "audit", "--dir", repo, "--report-only", "--config", filepath.Join(repo, "missing.yml"), "--format", "agent")
		if code != 2 || strings.Contains(out, "STATUS: PASS") {
			t.Fatalf("audit --report-only missing config code=%d out=%q", code, out)
		}

		// Invalid archcheck.yaml on check-architecture fails closed (exit 2, never PASS).
		writeFile(t, filepath.Join(repo, "archcheck.yaml"), "version: 1\nunknown_key: true\n")
		out, _, code = runGek(t, gekBin, "check-architecture", "--dir", repo, "--format", "agent")
		if code != 2 || strings.Contains(out, "STATUS: PASS") {
			t.Fatalf("check-architecture invalid config code=%d want 2 out=%q", code, out)
		}

		// test-race with GOOS=linux CGO_ENABLED=0 triggers Go's real "requires cgo" error on all platforms (exit 2, STATUS: FAIL).
		env := append(os.Environ(), "GOOS=linux", "CGO_ENABLED=0")
		out, _, code = runGekWithEnv(t, gekBin, env, "test-race", "--dir", repo, "--format", "agent")
		if code != 2 {
			t.Fatalf("test-race GOOS=linux CGO_ENABLED=0 code=%d want 2\nout=%s", code, out)
		}
		if strings.Contains(out, "STATUS: PASS") {
			t.Fatalf("test-race GOOS=linux CGO_ENABLED=0 must not emit STATUS: PASS:\n%s", out)
		}
		if !strings.HasPrefix(out, "STATUS: FAIL | cmd=test-race |") {
			t.Fatalf("test-race GOOS=linux CGO_ENABLED=0 agent header wrong:\n%s", out)
		}
	})

	t.Run("failing test emits STATUS FAIL exit 1 on test and test-race", func(t *testing.T) {
		repo := newCLIRepo(t)
		writeFile(t, filepath.Join(repo, "fail_test.go"), "package m\n\nimport \"testing\"\n\nfunc TestBoom(t *testing.T) { t.Fatal(\"boom\") }\n")
		for _, sub := range []string{"test", "test-race"} {
			out, _, code := runGek(t, gekBin, sub, "--dir", repo, "--format", "agent")
			if code != 1 {
				t.Fatalf("%s failing test code=%d want 1\n%s", sub, code, out)
			}
			if !strings.HasPrefix(out, "STATUS: FAIL | cmd="+sub+" |") {
				t.Fatalf("%s failing test missing STATUS: FAIL header:\n%s", sub, out)
			}
		}
	})

	if _, err := exec.LookPath("golangci-lint"); err != nil {
		t.Skip("golangci-lint not installed")
	}

	t.Run("audit report-only overrides blocking finding to PASS 0 with details", func(t *testing.T) {
		repo := newCLIRepo(t)
		writeFile(t, filepath.Join(repo, "bad.go"), "package m\n\nimport \"os\"\n\nfunc Unchecked() {\n\tos.Setenv(\"K\", \"V\")\n}\n")
		failOut, _, failCode := runGek(t, gekBin, "audit", "--dir", repo, "--format", "agent")
		if failCode != 1 {
			t.Fatalf("audit blocking code=%d want 1\n%s", failCode, failOut)
		}
		if !strings.HasPrefix(failOut, "STATUS: FAIL | cmd=audit |") {
			t.Fatalf("audit blocking header wrong:\n%s", failOut)
		}

		roOut, _, roCode := runGek(t, gekBin, "audit", "--dir", repo, "--report-only", "--format", "agent")
		if roCode != 0 {
			t.Fatalf("audit --report-only code=%d want 0\n%s", roCode, roOut)
		}
		if !strings.HasPrefix(roOut, "STATUS: PASS | cmd=audit |") {
			t.Fatalf("audit --report-only header wrong:\n%s", roOut)
		}
		if strings.Contains(roOut, "blocking=0") || !strings.Contains(roOut, "errcheck") {
			t.Fatalf("audit --report-only must retain blocking counts and details:\n%s", roOut)
		}

		// check and verify with failing test emit STATUS: FAIL exit 1.
		writeFile(t, filepath.Join(repo, "bad.go"), "package m\n")
		writeFile(t, filepath.Join(repo, "fail_test.go"), "package m\n\nimport \"testing\"\n\nfunc TestBoom(t *testing.T) { t.Fatal(\"boom\") }\n")
		for _, sub := range []string{"check", "verify"} {
			out, _, code := runGek(t, gekBin, sub, "--dir", repo, "--format", "agent")
			if code != 1 {
				t.Fatalf("%s failing test code=%d want 1\n%s", sub, code, out)
			}
			if !strings.HasPrefix(out, "STATUS: FAIL | cmd="+sub+" |") {
				t.Fatalf("%s failing test header wrong:\n%s", sub, out)
			}
		}
	})
}
