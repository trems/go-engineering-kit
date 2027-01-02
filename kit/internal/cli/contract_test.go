package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
)

// contractIsolatedEnv strips ambient kit variables and forces offline module
// resolution so the real binary cannot reach the network or inherit config.
func contractIsolatedEnv(ctx context.Context) []string {
	env := os.Environ()
	out := env[:0]
	for _, kv := range env {
		if strings.HasPrefix(kv, "ARCHCHECK_CONFIG=") ||
			strings.HasPrefix(kv, "ARCHCHECK_MIN_SEVERITY=") ||
			strings.HasPrefix(kv, "GOWORK=") ||
			strings.HasPrefix(kv, "GOPROXY=") ||
			strings.HasPrefix(kv, "KIT_GO_TAGS=") {
			continue
		}
		out = append(out, kv)
	}
	return append(out, "ARCHCHECK_CONFIG=", "ARCHCHECK_MIN_SEVERITY=", "GOWORK=off", "GOPROXY=off")
}

// runGekContract runs the built binary in dir with the isolated env.
func runGekContract(t *testing.T, bin, dir string, args ...string) (string, string, int) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), bin, args...)
	cmd.Dir = dir
	cmd.Env = contractIsolatedEnv(t.Context())
	var stdout, stderr strings.Builder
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

// decoyContractDir creates an unrelated empty temp dir containing decoy
// profiles/ and bin/archcheck artifacts that must be ignored (fail-closed
// contract: no implicit CWD profiles/ or bin/archcheck).
func decoyContractDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "profiles", "minimal", ".golangci.yml"), "version: \"2\"\n# decoy\n")
	writeFile(t, filepath.Join(dir, "bin", "archcheck"), "#!/bin/sh\nexit 42\n")
	if err := os.Chmod(filepath.Join(dir, "bin", "archcheck"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// The gek binary is built exactly once for the whole contract suite, with an
// isolated build env (GOWORK=off, GOPROXY=off).
var (
	contractBinOnce sync.Once
	contractBinPath string
	contractBinErr  error
)

func contractGekBinary(t *testing.T) string {
	t.Helper()
	contractBinOnce.Do(func() {
		dir, err := os.MkdirTemp("", "gek-contract-bin-*")
		if err != nil {
			contractBinErr = err
			return
		}
		contractBinPath = filepath.Join(dir, "gek")
		cmd := exec.CommandContext(context.Background(), "go", "build", "-o", contractBinPath, "../../cmd/gek")
		cmd.Env = contractIsolatedEnv(t.Context())
		if out, buildErr := cmd.CombinedOutput(); buildErr != nil {
			contractBinErr = fmt.Errorf("build gek binary: %w\n%s", buildErr, out)
		}
	})
	if contractBinErr != nil {
		t.Fatalf("%v", contractBinErr)
	}
	return contractBinPath
}

func TestPublicContractCLIInventory(t *testing.T) {
	bin := contractGekBinary(t)
	dir := decoyContractDir(t)

	t.Run("help lists exactly the 20 live subcommands", func(t *testing.T) {
		bin := contractGekBinary(t)
		dir := decoyContractDir(t)

		stdout, _, code := runGekContract(t, bin, dir, "--help")
		if code != 0 {
			t.Fatalf("--help code=%d", code)
		}
		live := map[string]bool{
			"init": true, "doctor": true, "template": true, "diff": true,
			"review-pack": true, "check": true, "verify": true, "audit": true,
			"compare": true, "check-architecture": true, "archcheck": true,
			"arch-query": true, "gate-integrity": true, "modules": true,
			"test": true, "test-race": true, "mutate": true, "upgrade": true,
			"explain": true, "version": true,
		}
		inListing := false
		listed := map[string]bool{}
		for _, line := range strings.Split(stdout, "\n") {
			trimmed := strings.TrimSpace(line)
			switch {
			case trimmed == "Subcommands:":
				inListing = true
				continue
			case strings.HasPrefix(trimmed, "Run \""):
				inListing = false
			}
			if !inListing || trimmed == "" {
				continue
			}
			name := strings.Fields(trimmed)[0]
			if !live[name] {
				t.Errorf("help lists unexpected subcommand %q", name)
			}
			listed[name] = true
		}
		for name := range live {
			if !listed[name] {
				t.Errorf("help missing live subcommand %q", name)
			}
		}
		if strings.Contains(stdout, "kit-engine") || strings.Contains(stdout, "check-changes") {
			t.Errorf("--help mentions retired subcommands:\n%s", stdout)
		}
	})

	t.Run("every subcommand -h exits 0 with usage synopsis on stderr", func(t *testing.T) {
		for _, sub := range []string{
			"init", "doctor", "template", "diff", "review-pack",
			"check", "verify", "audit", "compare", "check-architecture",
			"archcheck", "arch-query", "gate-integrity", "modules", "test",
			"test-race", "mutate", "upgrade", "explain", "version",
		} {
			_, stderr, code := runGekContract(t, bin, dir, sub, "-h")
			if code != 0 {
				t.Errorf("%s -h code=%d stderr=%q", sub, code, stderr)
			}
			if !strings.Contains(stderr, "Usage") {
				t.Errorf("%s -h missing usage synopsis on stderr: %q", sub, stderr)
			}
		}
	})

	t.Run("unknown and retired subcommands exit 2", func(t *testing.T) {
		for _, sub := range []string{"nope", "kit-engine", "check-changes"} {
			stdout, _, code := runGekContract(t, bin, dir, sub)
			if code != 2 {
				t.Errorf("%q code=%d want 2", sub, code)
			}
			if stdout != "" {
				t.Errorf("%q must not print usage on stdout, got:\n%s", sub, stdout)
			}
		}
	})
}

func TestPublicContractCLIFormatSets(t *testing.T) {
	bin := contractGekBinary(t)
	repo := newCLIRepo(t)

	t.Run("gate command rejects bogus format and mentions agent", func(t *testing.T) {
		_, stderr, code := runGekContract(t, bin, repo, "check", "--dir", repo, "--format", "bogus")
		if code != 2 {
			t.Fatalf("check --format bogus code=%d want 2", code)
		}
		if !strings.Contains(stderr, "agent") {
			t.Errorf("format error must mention agent: %q", stderr)
		}
	})

	t.Run("review-pack rejects text gitlab sarif summary agent", func(t *testing.T) {
		for _, format := range []string{"text", "gitlab", "sarif", "summary", "agent"} {
			_, stderr, code := runGekContract(t, bin, repo, "review-pack", "--dir", repo, "--format", format)
			if code != 2 {
				t.Errorf("review-pack --format %s code=%d want 2 (stderr=%q)", format, code, stderr)
			}
		}
	})

	t.Run("mutate rejects gitlab and sarif", func(t *testing.T) {
		for _, format := range []string{"gitlab", "sarif"} {
			_, stderr, code := runGekContract(t, bin, repo, "mutate", "--dir", repo, "--format", format)
			if code != 2 {
				t.Errorf("mutate --format %s code=%d want 2 (stderr=%q)", format, code, stderr)
			}
		}
	})
}

// contractAuditJSON renders one complete, comparable audit report document.
func contractAuditJSON(findings string) string {
	return `{
  "tool": "gek",
  "command": "audit",
  "modules": ["."],
  "tags": [],
  "summary": {"total": 1, "blocking": 1, "advisory": 0, "audit": 0,
    "by_tool": {"golangci-lint": 1}, "by_rule": {"errcheck": 1},
    "by_category": {"prod": 1, "test": 0, "mock": 0, "generated": 0}},
  "findings": [` + findings + `],
  "gate_findings": [],
  "module_plan": {"discovered": ["."], "selected": ["."], "checked": ["."], "skipped": []},
  "complete": true,
  "config_digests": {"golangci-lint:config": "aaa"},
  "policy_digest": "bbb",
  "versions": {"gek": "0.5.0", "gek_commit": "abc", "go": "go1.27",
    "go_platform": "linux/amd64", "cgo_enabled": "0", "golangci-lint": "2.16.0"},
  "tool_stats": {"golangci-lint": {"findings": 1, "exit_code": 1, "ran": true}},
  "context": {"profile": "standard", "multi_module": "on", "dir": "/tmp/contract-repo"}
}`
}

const contractFinding = `{"tool": "golangci-lint", "rule": "errcheck", "severity": "blocking",
  "module": ".", "package": ".", "file": "a.go", "line": 1, "column": 1,
  "category": "prod", "message": "unchecked error"}`

// legacyAuditJSON is a v0.5.0-style audit report: no complete/config_digests/
// policy_digest/versions/tool_stats evidence.
const legacyAuditJSON = `{
  "tool": "gek",
  "command": "audit",
  "modules": ["."],
  "tags": [],
  "summary": {"total": 0, "blocking": 0, "advisory": 0, "audit": 0,
    "by_tool": {}, "by_rule": {}, "by_category": {"prod": 0, "test": 0, "mock": 0, "generated": 0}},
  "findings": [],
  "gate_findings": [],
  "module_plan": {"discovered": ["."], "selected": ["."], "checked": ["."], "skipped": []}
}`

func strPtr(s string) *string { return &s }

func TestPublicContractCompareCLI(t *testing.T) {
	bin := contractGekBinary(t)
	dir := decoyContractDir(t)

	writeJSON := func(t *testing.T, content string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "report.json")
		writeFile(t, path, content)
		return path
	}

	t.Run("positive control comparable", func(t *testing.T) {
		base := writeJSON(t, contractAuditJSON(contractFinding))
		cur := writeJSON(t, contractAuditJSON(contractFinding))
		stdout, stderr, code := runGekContract(t, bin, dir, "compare", "--baseline", base, "--current", cur, "--format", "json")
		if code != 0 {
			t.Fatalf("compare code=%d stderr=%q", code, stderr)
		}
		if stderr != "" {
			t.Errorf("compare must keep stderr empty on success: %q", stderr)
		}
		var doc map[string]any
		if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
			t.Fatalf("compare stdout is not JSON: %v\n%s", err, stdout)
		}
		if doc["comparable"] != true {
			t.Errorf("comparable = %v, want true", doc["comparable"])
		}
		if _, ok := doc["reasons"]; ok {
			t.Errorf("comparable report must omit reasons: %v", doc["reasons"])
		}
		for _, key := range []string{"new", "fixed", "existing"} {
			arr, ok := doc[key].([]any)
			if !ok {
				t.Errorf("%s missing or not an array: %#v", key, doc[key])
				continue
			}
			if key == "existing" && len(arr) != 1 {
				t.Errorf("existing = %d items, want 1", len(arr))
			}
			if key != "existing" && len(arr) != 0 {
				t.Errorf("%s = %d items, want 0", key, len(arr))
			}
		}
	})

	t.Run("legacy report fails closed with comparable false", func(t *testing.T) {
		base := writeJSON(t, legacyAuditJSON)
		cur := writeJSON(t, contractAuditJSON(contractFinding))
		stdout, stderr, code := runGekContract(t, bin, dir, "compare", "--baseline", base, "--current", cur, "--format", "json")
		if code != 0 {
			t.Fatalf("compare code=%d stderr=%q (want 0)", code, stderr)
		}
		var doc map[string]any
		if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
			t.Fatalf("compare stdout is not JSON: %v\n%s", err, stdout)
		}
		if doc["comparable"] != false {
			t.Errorf("comparable = %v, want false", doc["comparable"])
		}
		reasons, ok := doc["reasons"].([]any)
		if !ok || len(reasons) == 0 {
			t.Fatalf("unavailable comparison must list concrete reasons: %#v", doc["reasons"])
		}
		for _, key := range []string{"new", "fixed", "existing"} {
			if arr, ok := doc[key].([]any); !ok || len(arr) != 0 {
				t.Errorf("%s must be an empty array on comparable: false, got %#v", key, doc[key])
			}
		}
	})

	t.Run("invalid unreadable and missing input exits 2 with empty stdout", func(t *testing.T) {
		good := writeJSON(t, legacyAuditJSON)
		cases := []struct {
			name        string
			baseContent *string // nil: never create the baseline file
		}{
			{"syntax error", strPtr(`{"command": "audit",`)},
			{"duplicate key", strPtr(`{"command": "audit", "command": "audit"}`)},
			{"missing file", nil},
			{"empty array", strPtr(`[]`)},
			{"empty object", strPtr(`{}`)},
			{"unknown command", strPtr(`{"command": "bogus"}`)},
		}
		for i := range cases {
			c := &cases[i]
			t.Run(c.name, func(t *testing.T) {
				var base string
				if c.baseContent != nil {
					base = writeJSON(t, *c.baseContent)
				} else {
					base = filepath.Join(t.TempDir(), "gone.json")
				}
				cur := good
				stdout, stderr, code := runGekContract(t, bin, dir, "compare", "--baseline", base, "--current", cur)
				if code != 2 {
					t.Errorf("compare code=%d want 2 (stderr=%q)", code, stderr)
				}
				if stdout != "" {
					t.Errorf("compare must keep stdout empty on exit 2, got:\n%s", stdout)
				}
			})
		}
	})

	t.Run("compare rejects agent gitlab and sarif formats", func(t *testing.T) {
		base := writeJSON(t, legacyAuditJSON)
		for _, format := range []string{"agent", "gitlab", "sarif"} {
			_, stderr, code := runGekContract(t, bin, dir, "compare", "--baseline", base, "--current", base, "--format", format)
			if code != 2 {
				t.Errorf("compare --format %s code=%d want 2 (stderr=%q)", format, code, stderr)
			}
		}
	})
}

func TestPublicContractArchcheckCLI(t *testing.T) {
	bin := contractGekBinary(t)
	dir := decoyContractDir(t)

	t.Run("gek-level flag rejected with exit 2", func(t *testing.T) {
		_, _, code := runGekContract(t, bin, dir, "archcheck", "-gek-config", "x.yaml")
		if code != 2 {
			t.Errorf("archcheck -gek-config code=%d want 2", code)
		}
	})

	t.Run("standalone version exits 0", func(t *testing.T) {
		stdout, _, code := runGekContract(t, bin, dir, "archcheck", "-version")
		if code != 0 {
			t.Fatalf("archcheck -version code=%d want 0", code)
		}
		if strings.TrimSpace(stdout) == "" {
			t.Error("archcheck -version must print a banner on stdout")
		}
	})

	t.Run("mixed config and version fails closed with exit 1", func(t *testing.T) {
		_, _, code := runGekContract(t, bin, dir, "archcheck", "-config", "missing.yaml", "--version")
		if code != 1 {
			t.Errorf("archcheck -config missing.yaml --version code=%d want 1", code)
		}
	})

	t.Run("valid config with unknown multichecker flag exits 2", func(t *testing.T) {
		cfg := filepath.Join(t.TempDir(), "archcheck.yaml")
		writeFile(t, cfg, "version: 1\n")
		_, _, code := runGekContract(t, bin, dir, "archcheck", "-config", cfg, "-totally-unknown-flag")
		if code != 2 {
			t.Errorf("archcheck unknown flag code=%d want 2", code)
		}
	})
}

func TestPublicContractReviewPackCLI(t *testing.T) {
	bin := contractGekBinary(t)
	repo := newCLIRepo(t)

	t.Run("unresolvable base exits 2", func(t *testing.T) {
		stdout, stderr, code := runGekContract(t, bin, repo, "review-pack", "--dir", repo, "--base", "does-not-exist")
		if code != 2 {
			t.Fatalf("review-pack bad base code=%d want 2 (stderr=%q)", code, stderr)
		}
		if stdout != "" {
			t.Errorf("review-pack must keep stdout empty on exit 2, got:\n%s", stdout)
		}
	})

	t.Run("json format on clean repo emits a JSON document on stdout", func(t *testing.T) {
		stdout, stderr, code := runGekContract(t, bin, repo, "review-pack", "--dir", repo, "--format", "json")
		if code != 0 {
			t.Fatalf("review-pack json code=%d stderr=%q\n%s", code, stderr, stdout)
		}
		var doc map[string]any
		if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
			t.Fatalf("review-pack stdout is not a JSON document (stray prose?): %v\n%s", err, stdout)
		}
		if doc["schema_version"] != float64(1) {
			t.Errorf("schema_version = %#v, want 1", doc["schema_version"])
		}
		if _, ok := doc["source_exit_code"].(float64); !ok {
			t.Errorf("source_exit_code must be a number, got %#v", doc["source_exit_code"])
		}
		if doc["complete"] != true {
			t.Errorf("complete = %#v, want true on a clean repo", doc["complete"])
		}
		for _, key := range []string{"changed_files", "architecture_contracts", "checklist", "unavailable"} {
			if _, ok := doc[key].([]any); !ok {
				t.Errorf("%s must be a non-null array, got %#v", key, doc[key])
			}
		}
	})
}

func TestPublicContractMutateCLIFlags(t *testing.T) {
	bin := contractGekBinary(t)
	repo := newCLIRepo(t)

	t.Run("base and all conflict exits 2", func(t *testing.T) {
		_, stderr, code := runGekContract(t, bin, repo, "mutate", "--dir", repo, "--base", "HEAD", "--all")
		if code != 2 {
			t.Errorf("mutate --base --all code=%d want 2 (stderr=%q)", code, stderr)
		}
	})

	t.Run("invalid min-efficacy exits 2", func(t *testing.T) {
		_, stderr, code := runGekContract(t, bin, repo, "mutate", "--dir", repo, "--all", "--min-efficacy", "101")
		if code != 2 {
			t.Errorf("mutate --min-efficacy 101 code=%d want 2 (stderr=%q)", code, stderr)
		}
	})

	t.Run("invalid format exits 2", func(t *testing.T) {
		_, stderr, code := runGekContract(t, bin, repo, "mutate", "--dir", repo, "--all", "--format", "gitlab")
		if code != 2 {
			t.Errorf("mutate --format gitlab code=%d want 2 (stderr=%q)", code, stderr)
		}
	})
}

func TestPublicContractOfflineStandalone(t *testing.T) {
	bin := contractGekBinary(t)
	dir := decoyContractDir(t)

	t.Run("template --list", func(t *testing.T) {
		stdout, stderr, code := runGekContract(t, bin, dir, "template", "--list")
		if code != 0 {
			t.Fatalf("template --list code=%d stderr=%q", code, stderr)
		}
		if !strings.Contains(stdout, "AGENTS.md") || !strings.Contains(stdout, "archcheck.yaml") {
			t.Errorf("template --list missing embedded asset names:\n%s", stdout)
		}
	})

	t.Run("explain ARCH002 --format json", func(t *testing.T) {
		stdout, stderr, code := runGekContract(t, bin, dir, "explain", "ARCH002", "--format", "json")
		if code != 0 {
			t.Fatalf("explain code=%d stderr=%q", code, stderr)
		}
		var doc map[string]any
		if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
			t.Fatalf("explain stdout is not JSON: %v\n%s", err, stdout)
		}
		if doc["id"] != "ARCH002" {
			t.Errorf("explain id = %#v, want ARCH002", doc["id"])
		}
		if _, ok := doc["default_severity"]; !ok {
			t.Errorf("explain JSON missing default_severity: %v", doc)
		}
	})

	t.Run("version --format json", func(t *testing.T) {
		stdout, stderr, code := runGekContract(t, bin, dir, "version", "--format", "json")
		if code != 0 {
			t.Fatalf("version code=%d stderr=%q", code, stderr)
		}
		var doc map[string]any
		if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
			t.Fatalf("version stdout is not JSON: %v\n%s", err, stdout)
		}
		if _, ok := doc["version"]; !ok {
			t.Errorf("version JSON missing version key: %v", doc)
		}
		if _, ok := doc["supported"].(map[string]any); !ok {
			t.Errorf("version JSON missing supported object: %v", doc)
		}
	})
}

func TestPublicContractInitUpgradeDryRun(t *testing.T) {
	bin := contractGekBinary(t)
	dir := decoyContractDir(t)

	t.Run("init has no --dry-run flag and exits 2 on it", func(t *testing.T) {
		_, _, code := runGekContract(t, bin, dir, "init", "--profile", "minimal", "--dry-run")
		if code != 2 {
			t.Errorf("init --dry-run code=%d want 2", code)
		}
	})

	t.Run("upgrade dry-run and apply conflict exits 2", func(t *testing.T) {
		_, stderr, code := runGekContract(t, bin, dir, "upgrade", "--profile", "minimal", "--target", dir, "--dry-run", "--apply")
		if code != 2 {
			t.Errorf("upgrade --dry-run --apply code=%d want 2 (stderr=%q)", code, stderr)
		}
	})

	t.Run("upgrade dry-run mutates nothing", func(t *testing.T) {
		target := t.TempDir()
		_, stderr, code := runGekContract(t, bin, dir, "upgrade", "--profile", "minimal", "--target", target)
		if code != 0 {
			t.Fatalf("upgrade dry-run code=%d stderr=%q", code, stderr)
		}
		entries, err := os.ReadDir(target)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			names := make([]string, 0, len(entries))
			for _, e := range entries {
				names = append(names, e.Name())
			}
			t.Errorf("dry-run must not write into the target, found: %v", names)
		}
	})

	t.Run("apply stages .kit-new without overwriting and preserves local edits with exit 1", func(t *testing.T) {
		target := t.TempDir()
		local := filepath.Join(target, ".golangci.yml")
		writeFile(t, local, "# local edit\n")
		// First apply stages .golangci.yml.kit-new and exits 0 (no preserved edits yet).
		_, stderr, code := runGekContract(t, bin, dir, "init", "--profile", "minimal", "--target", target, "--apply")
		if code != 0 {
			t.Fatalf("first init --apply code=%d stderr=%q", code, stderr)
		}
		staged := filepath.Join(target, ".golangci.yml.kit-new")
		stagedBytes, err := os.ReadFile(staged)
		if err != nil {
			t.Fatalf("apply must stage .golangci.yml.kit-new without touching the local file: %v", err)
		}
		if got, _ := os.ReadFile(local); string(got) != "# local edit\n" {
			t.Errorf("apply overwrote the local .golangci.yml: %q", got)
		}
		// Simulate the consumer editing the staged file: the next apply must
		// preserve it (exit 1) and never roll it back or overwrite the local file.
		writeFile(t, staged, string(stagedBytes)+"# consumer edit\n")
		afterFirstApply := contractDirNames(t, target)
		_, stderr, code = runGekContract(t, bin, dir, "init", "--profile", "minimal", "--target", target, "--apply")
		if code != 1 {
			t.Errorf("second init --apply code=%d want 1 (edited .kit-new preserved), stderr=%q", code, stderr)
		}
		if got := contractDirNames(t, target); strings.Join(got, "\n") != strings.Join(afterFirstApply, "\n") {
			t.Errorf("preserved apply must not add or remove entries: got %v, want %v", got, afterFirstApply)
		}
		after, err := os.ReadFile(staged)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(after), "# consumer edit\n") {
			t.Errorf("staged .kit-new was rolled back or overwritten: %q", after)
		}
		if got, _ := os.ReadFile(local); string(got) != "# local edit\n" {
			t.Errorf("preserved apply overwrote the local .golangci.yml: %q", got)
		}
		// Rollback ownership is manual and trivial: removing the newly staged
		// .kit-new files restores the post-first-apply state minus that file.
		if err := os.Remove(staged); err != nil {
			t.Fatal(err)
		}
		want := make([]string, 0, len(afterFirstApply))
		for _, name := range afterFirstApply {
			if name != ".golangci.yml.kit-new" {
				want = append(want, name)
			}
		}
		if got := contractDirNames(t, target); strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("rollback must restore the pre-apply entries: got %v, want %v", got, want)
		}
	})
}

// contractDirNames lists the sorted top-level entry names of dir.
func contractDirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}
