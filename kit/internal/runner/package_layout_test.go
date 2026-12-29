package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

var (
	gekBinOnce sync.Once
	gekBinPath string
	gekBinErr  error
)

func testGekBinary(t *testing.T) string {
	t.Helper()
	gekBinOnce.Do(func() {
		dir, err := os.MkdirTemp("", "gek-i21-test-*")
		if err != nil {
			gekBinErr = err
			return
		}
		bin := filepath.Join(dir, "gek")
		cmd := exec.CommandContext(context.Background(), "go", "build", "-o", bin, "../../cmd/gek")
		var out bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &out
		if err := cmd.Run(); err != nil {
			gekBinErr = fmt.Errorf("build gek: %w\n%s", err, out.String())
			return
		}
		gekBinPath = bin
	})
	if gekBinErr != nil {
		t.Fatal(gekBinErr)
	}
	return gekBinPath
}

func runRealArchcheckExec(gekBin string) Executor {
	return &fakeExec{run: func(c call) Result {
		if c.name == "golangci-lint" {
			return Result{ExitCode: 0, Stdout: []byte(`{"Issues":[]}`)}
		}
		if c.name == "archcheck" || c.name == gekBin || filepath.Base(c.name) == "gek" {
			args := c.args
			if len(args) == 0 || args[0] != "archcheck" {
				args = append([]string{"archcheck"}, c.args...)
			}
			cmd := exec.CommandContext(context.Background(), gekBin, args...)
			cmd.Dir = c.dir
			if len(c.env) > 0 {
				cmd.Env = c.env
			}
			var stdout, stderr bytes.Buffer
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			err := cmd.Run()
			code := 0
			if err != nil {
				if ee, ok := err.(*exec.ExitError); ok {
					code = ee.ExitCode()
					err = nil
				}
			}
			return Result{ExitCode: code, Stdout: stdout.Bytes(), Stderr: stderr.Bytes(), Err: err}
		}
		if c.name == "go" {
			return Result{ExitCode: 0}
		}
		return Result{ExitCode: 1, Err: os.ErrNotExist}
	}}
}

func TestPackageLayoutRunnerFormatsAndSeverityOverrides(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "go.mod"), "module example.com/app\n\ngo 1.26.0\n")
	write(t, filepath.Join(dir, "archcheck.yaml"), `version: 1
package_layout:
  enabled: true
  severity: blocking
  allowed_packages:
    - "**/internal/domain/**"
boundaries:
  - name: domain-no-infra
    from: ["**/internal/domain/**"]
    deny_imports: ["net/http"]
    severity: blocking
`)
	bin := dummyBin(t)
	archJSON := fmt.Sprintf(`{
		"example.com/app/internal/helpers": {
			"domainboundary": [
				{"posn":%q,"message":"[ARCH004] domainboundary (unlisted-package): package example.com/app/internal/helpers is not allowed"}
			]
		},
		"example.com/app/internal/domain": {
			"domainboundary": [
				{"posn":%q,"message":"[ARCH004] domainboundary (domain-no-infra): must not import net/http"}
			]
		}
	}`,
		filepath.Join(dir, "internal", "helpers", "a.go")+":1:1",
		filepath.Join(dir, "internal", "domain", "d.go")+":3:8",
	)
	fe := &fakeExec{run: func(c call) Result {
		if c.name == "archcheck" {
			return Result{ExitCode: 0, Stdout: []byte(archJSON)}
		}
		return Result{ExitCode: 0}
	}}

	for _, format := range []string{"text", "json", "gitlab", "sarif", "summary", "agent"} {
		t.Run("format_"+format, func(t *testing.T) {
			out, code, err := CheckArchitecture(Options{
				Dir:             dir,
				ArchcheckConfig: filepath.Join(dir, "archcheck.yaml"),
				ArchcheckBin:    bin,
				Format:          format,
				Exec:            fe,
			})
			if err != nil || code != 1 {
				t.Fatalf("%s: code=%d err=%v\n%s", format, code, err, out)
			}
			if !strings.Contains(out, "ARCH004:unlisted-package") && format != "summary" {
				t.Fatalf("%s: missing ARCH004:unlisted-package:\n%s", format, out)
			}
			if format == "summary" && !strings.Contains(out, "ARCH004:unlisted-package") && !strings.Contains(out, "unlisted-package") {
				t.Fatalf("summary: missing unlisted-package:\n%s", out)
			}
		})
	}

	t.Run("runner --rule-severity overrides only unlisted-package", func(t *testing.T) {
		onlyLayout := fmt.Sprintf(`{
			"example.com/app/internal/helpers": {
				"domainboundary": [
					{"posn":%q,"message":"[ARCH004] domainboundary (unlisted-package): not allowed"}
				]
			}
		}`, filepath.Join(dir, "internal", "helpers", "a.go")+":1:1")
		feLayout := &fakeExec{run: func(c call) Result {
			if c.name == "archcheck" {
				return Result{ExitCode: 0, Stdout: []byte(onlyLayout)}
			}
			return Result{ExitCode: 0}
		}}
		out, code, err := CheckArchitecture(Options{
			Dir:             dir,
			ArchcheckConfig: filepath.Join(dir, "archcheck.yaml"),
			ArchcheckBin:    bin,
			RuleSeverity:    []string{"ARCH004:unlisted-package=advisory"},
			Format:          "json",
			Exec:            feLayout,
		})
		if err != nil || code != 0 {
			t.Fatalf("advisory override should exit 0: code=%d err=%v\n%s", code, err, out)
		}
		if !strings.Contains(out, `"severity": "advisory"`) || !strings.Contains(out, `"rule": "ARCH004:unlisted-package"`) {
			t.Fatalf("unexpected json:\n%s", out)
		}

		// With both findings present, overriding unlisted-package to advisory keeps domain-no-infra blocking (exit 1).
		out, code, err = CheckArchitecture(Options{
			Dir:             dir,
			ArchcheckConfig: filepath.Join(dir, "archcheck.yaml"),
			ArchcheckBin:    bin,
			RuleSeverity:    []string{"ARCH004:unlisted-package=advisory"},
			Format:          "json",
			Exec:            fe,
		})
		if err != nil || code != 1 {
			t.Fatalf("other blocking boundary must still exit 1: code=%d err=%v\n%s", code, err, out)
		}
		var rep struct {
			Findings []struct {
				Rule     string `json:"rule"`
				Severity string `json:"severity"`
			} `json:"findings"`
		}
		if err := json.Unmarshal([]byte(out), &rep); err != nil {
			t.Fatalf("invalid json: %v\n%s", err, out)
		}
		seen := map[string]string{}
		for _, f := range rep.Findings {
			seen[f.Rule] = f.Severity
		}
		if seen["ARCH004:unlisted-package"] != "advisory" || seen["ARCH004:domain-no-infra"] != "blocking" {
			t.Fatalf("unexpected severities: %+v", seen)
		}
	})
}

func TestPackageLayoutDiffScenarios(t *testing.T) {
	gekBin := testGekBinary(t)
	archCfg := `version: 1
package_layout:
  enabled: true
  severity: blocking
  allowed_packages:
    - "**/internal/domain/**"
    - "**/internal/service/**"
  reason: "use declared layers"
boundaries: []
`
	initLayoutRepo := func(t *testing.T) (string, string) {
		t.Helper()
		repo := t.TempDir()
		gitCmd(t, repo, "init", "-q", ".")
		write(t, filepath.Join(repo, "go.mod"), "module example.com/app\n\ngo 1.26.0\n")
		write(t, filepath.Join(repo, ".golangci.yml"), "version: \"2\"\n")
		write(t, filepath.Join(repo, "archcheck.yaml"), archCfg)
		write(t, filepath.Join(repo, "internal", "domain", "order.go"), "package domain\n\ntype Order struct{}\n")
		gitCmd(t, repo, "add", "-A")
		gitCmd(t, repo, "commit", "-qm", "base")
		base := gitCmd(t, repo, "rev-parse", "HEAD")
		return repo, base
	}

	countLayout := func(t *testing.T, out string) []string {
		t.Helper()
		var rep struct {
			Findings []struct {
				Rule string `json:"rule"`
				File string `json:"file"`
				Line int    `json:"line"`
			} `json:"findings"`
		}
		if err := json.Unmarshal([]byte(out), &rep); err != nil {
			t.Fatalf("invalid json: %v\n%s", err, out)
		}
		var hits []string
		for _, f := range rep.Findings {
			if f.Rule == "ARCH004:unlisted-package" {
				hits = append(hits, fmt.Sprintf("%s:%d", filepath.ToSlash(f.File), f.Line))
			}
		}
		return hits
	}

	t.Run("new single-file unlisted package with no imports", func(t *testing.T) {
		repo, base := initLayoutRepo(t)
		write(t, filepath.Join(repo, "internal", "helpers", "h.go"), "package helpers\n\nfunc H() int { return 1 }\n")
		gitCmd(t, repo, "add", "-A")

		out, code, err := Diff(Options{
			Dir: repo, Base: base,
			Config:          filepath.Join(repo, ".golangci.yml"),
			ArchcheckConfig: filepath.Join(repo, "archcheck.yaml"),
			ArchcheckBin:    gekBin,
			Format:          "json",
			Exec:            runRealArchcheckExec(gekBin),
		})
		if err != nil || code != 1 {
			t.Fatalf("diff code=%d err=%v\n%s", code, err, out)
		}
		hits := countLayout(t, out)
		if len(hits) != 1 || hits[0] != "internal/helpers/h.go:1" {
			t.Fatalf("diff hits = %v, want [internal/helpers/h.go:1]", hits)
		}

		fullOut, fullCode, fullErr := CheckArchitecture(Options{
			Dir: repo, ArchcheckConfig: filepath.Join(repo, "archcheck.yaml"),
			ArchcheckBin: gekBin, Format: "json", Exec: runRealArchcheckExec(gekBin),
		})
		if fullErr != nil || fullCode != 1 {
			t.Fatalf("full check code=%d err=%v\n%s", fullCode, fullErr, fullOut)
		}
		if fullHits := countLayout(t, fullOut); len(fullHits) != 1 {
			t.Fatalf("full check hits = %v, want 1", fullHits)
		}
	})

	t.Run("new multi-file unlisted package with no imports reports once on first file", func(t *testing.T) {
		repo, base := initLayoutRepo(t)
		write(t, filepath.Join(repo, "internal", "helpers", "z.go"), "package helpers\n\nfunc Z() int { return 2 }\n")
		write(t, filepath.Join(repo, "internal", "helpers", "a.go"), "package helpers\n\nfunc A() int { return 1 }\n")
		gitCmd(t, repo, "add", "-A")

		out, code, err := Diff(Options{
			Dir: repo, Base: base,
			Config:          filepath.Join(repo, ".golangci.yml"),
			ArchcheckConfig: filepath.Join(repo, "archcheck.yaml"),
			ArchcheckBin:    gekBin,
			Format:          "json",
			Exec:            runRealArchcheckExec(gekBin),
		})
		if err != nil || code != 1 {
			t.Fatalf("diff code=%d err=%v\n%s", code, err, out)
		}
		hits := countLayout(t, out)
		if len(hits) != 1 || hits[0] != "internal/helpers/a.go:1" {
			t.Fatalf("diff hits = %v, want [internal/helpers/a.go:1]", hits)
		}
	})

	t.Run("pure move into unlisted directory is reported by diff", func(t *testing.T) {
		repo, base := initLayoutRepo(t)
		if err := os.MkdirAll(filepath.Join(repo, "internal", "helpers"), 0o755); err != nil {
			t.Fatal(err)
		}
		gitCmd(t, repo, "mv", "internal/domain/order.go", "internal/helpers/order.go")

		out, code, err := Diff(Options{
			Dir: repo, Base: base,
			Config:          filepath.Join(repo, ".golangci.yml"),
			ArchcheckConfig: filepath.Join(repo, "archcheck.yaml"),
			ArchcheckBin:    gekBin,
			Format:          "json",
			Exec:            runRealArchcheckExec(gekBin),
		})
		if err != nil || code != 1 {
			t.Fatalf("diff code=%d err=%v\n%s", code, err, out)
		}
		hits := countLayout(t, out)
		if len(hits) != 1 || hits[0] != "internal/helpers/order.go:1" {
			t.Fatalf("pure move diff hits = %v, want [internal/helpers/order.go:1]", hits)
		}
	})

	t.Run("unrelated edit in pre-existing unlisted package stays hunk-filtered", func(t *testing.T) {
		repo := t.TempDir()
		gitCmd(t, repo, "init", "-q", ".")
		write(t, filepath.Join(repo, "go.mod"), "module example.com/app\n\ngo 1.26.0\n")
		write(t, filepath.Join(repo, ".golangci.yml"), "version: \"2\"\n")
		write(t, filepath.Join(repo, "archcheck.yaml"), archCfg)
		write(t, filepath.Join(repo, "internal", "helpers", "h.go"), "package helpers\n\n// padding\n// padding\n// padding\n// padding\n// padding\nfunc H() int { return 1 }\n")
		gitCmd(t, repo, "add", "-A")
		gitCmd(t, repo, "commit", "-qm", "base with pre-existing unlisted pkg")
		base := gitCmd(t, repo, "rev-parse", "HEAD")

		write(t, filepath.Join(repo, "internal", "helpers", "h.go"), "package helpers\n\n// padding\n// padding\n// padding\n// padding\n// padding\nfunc H() int { return 2 }\n")
		gitCmd(t, repo, "add", "-A")

		out, code, err := Diff(Options{
			Dir: repo, Base: base,
			Config:          filepath.Join(repo, ".golangci.yml"),
			ArchcheckConfig: filepath.Join(repo, "archcheck.yaml"),
			ArchcheckBin:    gekBin,
			Format:          "json",
			Exec:            runRealArchcheckExec(gekBin),
		})
		if err != nil || code != 0 {
			t.Fatalf("unrelated edit in pre-existing unlisted pkg should stay hunk-filtered: code=%d err=%v\n%s", code, err, out)
		}
		if hits := countLayout(t, out); len(hits) != 0 {
			t.Fatalf("expected 0 layout hits for unrelated edit, got %v", hits)
		}
	})
}
