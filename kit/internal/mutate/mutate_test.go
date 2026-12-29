package mutate_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/trems/go-engineering-kit/kit/internal/mutate"
)

func runGitTest(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(context.Background(), "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func initTestRepo(t *testing.T) (dir, base string) {
	t.Helper()
	dir = t.TempDir()
	runGitTest(t, dir, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(dir, "go.mod"), "module example.com/spikemod\n\ngo 1.27.0\n")
	writeFile(t, filepath.Join(dir, "calc.go"), "package spikemod\nfunc Add(a, b int) int { return a + b }\n")
	writeFile(t, filepath.Join(dir, "calc_test.go"), "package spikemod\nimport \"testing\"\nfunc TestAdd(t *testing.T) { if Add(1,2)!=3 { t.Fail() } }\n")
	runGitTest(t, dir, "add", ".")
	runGitTest(t, dir, "commit", "-q", "-m", "base")
	base = runGitTest(t, dir, "rev-parse", "HEAD")
	writeFile(t, filepath.Join(dir, "calc.go"), "package spikemod\nfunc Add(a, b int) int { s := a + b; return s }\n")
	return dir, base
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func writeFakeGremlins(t *testing.T, script string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "gremlins")
	if err := os.WriteFile(p, []byte("#!/usr/bin/env bash\nset -euo pipefail\n"+script+"\n"), 0o755); err != nil {
		t.Fatalf("write fake gremlins: %v", err)
	}
	return p
}

func snapshotHash(t *testing.T, dir string) string {
	t.Helper()
	h := sha256.New()
	st := runGitTest(t, dir, "status", "--porcelain=v1", "-uall")
	idx := runGitTest(t, dir, "diff", "--cached")
	wt := runGitTest(t, dir, "worktree", "list", "--porcelain")
	h.Write([]byte(st + "\n---\n" + idx + "\n---\n" + wt))
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		if d.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		b, _ := os.ReadFile(p)
		h.Write([]byte(rel))
		h.Write(b)
		return nil
	})
	return hex.EncodeToString(h.Sum(nil))
}

func TestRunValidationErrors(t *testing.T) {
	dir, base := initTestRepo(t)
	cases := []struct {
		name string
		opts mutate.Options
	}{
		{"nan threshold", mutate.Options{Dir: dir, Base: base, MinEfficacy: math.NaN()}},
		{"inf threshold", mutate.Options{Dir: dir, Base: base, MinEfficacy: math.Inf(1)}},
		{"neg threshold", mutate.Options{Dir: dir, Base: base, MinEfficacy: -0.1}},
		{"over threshold", mutate.Options{Dir: dir, Base: base, MinEfficacy: 100.1}},
		{"zero timeout", mutate.Options{Dir: dir, Base: base, Timeout: 0, TimeoutSet: true}},
		{"neg timeout", mutate.Options{Dir: dir, Base: base, Timeout: -time.Second, TimeoutSet: true}},
		{"invalid format", mutate.Options{Dir: dir, Base: base, Format: "xml"}},
		{"invalid multi-module", mutate.Options{Dir: dir, Base: base, MultiModule: "maybe"}},
		{"all with explicit base", mutate.Options{Dir: dir, Base: base, BaseSet: true, All: true}},
		{"all with empty explicit base", mutate.Options{Dir: dir, Base: "", BaseSet: true, All: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, code, err := mutate.Run(tc.opts)
			if code != 2 || err == nil {
				t.Fatalf("got code=%d err=%v, want exit 2 with error", code, err)
			}
		})
	}
}

func TestVersionVerificationFailClosed(t *testing.T) {
	dir, base := initTestRepo(t)
	cases := []struct {
		name   string
		banner string
	}{
		{"wrong minor", "gremlins version v0.10.1 darwin/arm64"},
		{"newer patch", "gremlins version v0.10.3 darwin/arm64"},
		{"dev without buildinfo", "gremlins version dev darwin/arm64"},
		{"garbage", "not gremlins"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bin := writeFakeGremlins(t, `echo "`+tc.banner+`"`)
			_, code, err := mutate.Run(mutate.Options{Dir: dir, Base: base, GremlinsBin: bin})
			if code != 2 || err == nil {
				t.Fatalf("banner %q: got code=%d err=%v, want exit 2", tc.banner, code, err)
			}
			if !strings.Contains(err.Error(), mutate.GremlinsInstallHint) {
				t.Fatalf("error missing pinned install hint: %v", err)
			}
		})
	}
	// Missing binary on empty PATH fails exit 2 with install hint.
	_, code, err := mutate.Run(mutate.Options{Dir: dir, Base: base, Env: []string{"PATH=" + t.TempDir()}})
	if code != 2 || err == nil || !strings.Contains(err.Error(), mutate.GremlinsInstallHint) {
		t.Fatalf("missing binary: code=%d err=%v, want exit 2 with hint", code, err)
	}
}

func TestRunIsolatesConfigAndEnvAndPreservesCallerSnapshot(t *testing.T) {
	dir, base := initTestRepo(t)
	// Add staged, unstaged, untracked, and hostile .gremlins.yaml.
	writeFile(t, filepath.Join(dir, "staged.go"), "package spikemod\nfunc S() int { return 1 }\n")
	runGitTest(t, dir, "add", "staged.go")
	writeFile(t, filepath.Join(dir, "untracked.go"), "package spikemod\nfunc U() int { return 2 }\n")
	writeFile(t, filepath.Join(dir, ".gremlins.yaml"), "unleash:\n  threshold:\n    efficacy: 99\n")

	before := snapshotHash(t, dir)
	fixturePath, _ := filepath.Abs(filepath.Join("testdata", "gremlins_v0.10.2_diff_survivor.json"))
	argsLog := filepath.Join(t.TempDir(), "args.txt")
	envLog := filepath.Join(t.TempDir(), "env.txt")
	bin := writeFakeGremlins(t, `
if [[ "${1:-}" == "--version" ]]; then
  echo "gremlins version v0.10.2 linux/amd64"
  exit 0
fi
printf '%s\n' "$@" > "`+argsLog+`"
env > "`+envLog+`"
out=""
prev=""
for a in "$@"; do
  if [[ "$prev" == "--output" ]]; then out="$a"; fi
  prev="$a"
done
cp "`+fixturePath+`" "$out"
`)
	env := append(os.Environ(), "GREMLINS_UNLEASH_THRESHOLD_EFFICACY=99", "GREMLINS_UNLEASH_FAIL_ON=errored")
	out, code, err := mutate.Run(mutate.Options{
		Dir:         dir,
		Base:        base,
		Format:      "json",
		GremlinsBin: bin,
		Env:         env,
	})
	if code != 0 || err != nil {
		t.Fatalf("Run failed: code=%d err=%v out=%s", code, err, out)
	}
	after := snapshotHash(t, dir)
	if before != after {
		t.Fatal("caller repository snapshot/index/worktree changed!")
	}
	argsBytes, _ := os.ReadFile(argsLog)
	argsStr := string(argsBytes)
	for _, want := range []string{"unleash", "--config", "--diff", base, "--test-map-dir", "--output"} {
		if !strings.Contains(argsStr, want) {
			t.Fatalf("gremlins argv missing %q:\n%s", want, argsStr)
		}
	}
	envBytes, _ := os.ReadFile(envLog)
	if strings.Contains(string(envBytes), "GREMLINS_") {
		t.Fatalf("GREMLINS_* env vars leaked into child process:\n%s", envBytes)
	}
}

func TestRunUpstreamExitCodesFailClosed(t *testing.T) {
	dir, base := initTestRepo(t)
	for _, upstream := range []int{1, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 130, 42} {
		t.Run("exit_"+string(rune('0'+upstream%10))+itoa(upstream), func(t *testing.T) {
			bin := writeFakeGremlins(t, `
if [[ "${1:-}" == "--version" ]]; then
  echo "gremlins version v0.10.2 darwin/arm64"
  exit 0
fi
exit `+itoa(upstream)+`
`)
			_, code, err := mutate.Run(mutate.Options{Dir: dir, Base: base, GremlinsBin: bin, Format: "json"})
			if code != 2 || err == nil {
				t.Fatalf("upstream %d: got code=%d err=%v, want exit 2", upstream, code, err)
			}
		})
	}
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func TestRunTimeoutCancelsAndMarksIncomplete(t *testing.T) {
	dir, base := initTestRepo(t)
	before := snapshotHash(t, dir)
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	bin := writeFakeGremlins(t, `
if [[ "${1:-}" == "--version" ]]; then
  echo "gremlins version v0.10.2 darwin/arm64"
  exit 0
fi
sleep 30 &
echo $! > "`+pidFile+`"
wait
`)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	out, code, err := mutate.Run(mutate.Options{
		Dir:         dir,
		Base:        base,
		GremlinsBin: bin,
		Format:      "json",
		Context:     ctx,
	})
	if code != 2 || err == nil {
		t.Fatalf("timeout: got code=%d err=%v, want exit 2", code, err)
	}
	if strings.TrimSpace(out) != "" && !strings.Contains(strings.ToLower(out), "incomplete") {
		t.Fatalf("timeout output should be incomplete, got:\n%s", out)
	}
	if before != snapshotHash(t, dir) {
		t.Fatal("caller snapshot modified after timeout")
	}
}

func TestRunFailClosedGitAndExternalInputs(t *testing.T) {
	// Missing base
	dir, _ := initTestRepo(t)
	bin := writeFakeGremlins(t, `echo "gremlins version v0.10.2 darwin/arm64"`)
	if _, code, err := mutate.Run(mutate.Options{Dir: dir, Base: "nonexistent-ref", GremlinsBin: bin}); code != 2 || err == nil {
		t.Fatalf("missing base: code=%d err=%v, want 2", code, err)
	}

	// Shallow clone
	src, _ := initTestRepo(t)
	writeFile(t, filepath.Join(src, "calc.go"), "package spikemod\nfunc Add(a, b int) int { return a + b + 1 }\n")
	runGitTest(t, src, "add", ".")
	runGitTest(t, src, "commit", "-q", "-m", "second")
	shallow := filepath.Join(t.TempDir(), "shallow")
	runGitTest(t, t.TempDir(), "clone", "--depth", "1", "file://"+src, shallow)
	if _, code, err := mutate.Run(mutate.Options{Dir: shallow, Base: "HEAD", GremlinsBin: bin}); code != 2 || err == nil {
		t.Fatalf("shallow clone: code=%d err=%v, want 2", code, err)
	}

	// External symlink rejected
	extDir := t.TempDir()
	extFile := filepath.Join(extDir, "ext.go")
	writeFile(t, extFile, "package x\n")
	symDir, symBase := initTestRepo(t)
	if err := os.Symlink(extFile, filepath.Join(symDir, "link.go")); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	if _, code, err := mutate.Run(mutate.Options{Dir: symDir, Base: symBase, GremlinsBin: bin}); code != 2 || err == nil {
		t.Fatalf("external symlink: code=%d err=%v, want 2", code, err)
	}

	// External go.mod replace rejected
	repDir, repBase := initTestRepo(t)
	writeFile(t, filepath.Join(repDir, "go.mod"), "module example.com/spikemod\n\ngo 1.27.0\n\nreplace example.com/other => ../other\n")
	if _, code, err := mutate.Run(mutate.Options{Dir: repDir, Base: repBase, GremlinsBin: bin}); code != 2 || err == nil {
		t.Fatalf("external replace: code=%d err=%v, want 2", code, err)
	}
}

func TestRunMultiModuleTagsSerialAndOrphanCheck(t *testing.T) {
	root := t.TempDir()
	runGitTest(t, root, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(root, "mod-a", "go.mod"), "module example.com/moda\n\ngo 1.27.0\n")
	writeFile(t, filepath.Join(root, "mod-a", "a.go"), "package moda\nfunc A() int { return 1 }\n")
	writeFile(t, filepath.Join(root, "mod-b", "go.mod"), "module example.com/modb\n\ngo 1.27.0\n")
	writeFile(t, filepath.Join(root, "mod-b", "b.go"), "package modb\nfunc B() int { return 2 }\n")
	runGitTest(t, root, "add", ".")
	runGitTest(t, root, "commit", "-q", "-m", "base")
	base := runGitTest(t, root, "rev-parse", "HEAD")

	// Modify only mod-a.
	writeFile(t, filepath.Join(root, "mod-a", "a.go"), "package moda\nfunc A() int { return 10 }\n")

	fixturePath, _ := filepath.Abs(filepath.Join("testdata", "gremlins_v0.10.2_diff_survivor.json"))
	callsLog := filepath.Join(t.TempDir(), "calls.txt")
	bin := writeFakeGremlins(t, `
if [[ "${1:-}" == "--version" ]]; then
  echo "gremlins version v0.10.2 darwin/arm64"
  exit 0
fi
echo "$(basename "$PWD"):$*" >> "`+callsLog+`"
out=""
prev=""
for a in "$@"; do
  if [[ "$prev" == "--output" ]]; then out="$a"; fi
  prev="$a"
done
cp "`+fixturePath+`" "$out"
`)
	out, code, err := mutate.Run(mutate.Options{
		Dir:         root,
		Base:        base,
		Tags:        "integration,extra",
		Format:      "json",
		GremlinsBin: bin,
	})
	if code != 0 || err != nil {
		t.Fatalf("multi-module run failed: code=%d err=%v out=%s", code, err, out)
	}
	calls, _ := os.ReadFile(callsLog)
	if !strings.Contains(string(calls), "mod-a:") || strings.Contains(string(calls), "mod-b:") {
		t.Fatalf("expected only mod-a to run, got:\n%s", calls)
	}
	if !strings.Contains(string(calls), "--tags integration,extra") {
		t.Fatalf("expected --tags integration,extra forwarded, got:\n%s", calls)
	}

	// Changed orphan .go file outside every module fails closed exit 2.
	writeFile(t, filepath.Join(root, "orphan.go"), "package orphan\n")
	if _, code, err := mutate.Run(mutate.Options{Dir: root, Base: base, GremlinsBin: bin}); code != 2 || err == nil {
		t.Fatalf("orphan changed .go file: code=%d err=%v, want exit 2", code, err)
	}
}

func TestRunAllModeSkipsBaseResolution(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "go.mod"), "module example.com/spikemod\n\ngo 1.27.0\n")
	writeFile(t, filepath.Join(root, "calc.go"), "package spikemod\nfunc Add(a, b int) int { return a + b }\n")
	fixturePath, _ := filepath.Abs(filepath.Join("testdata", "gremlins_v0.10.2_small_cli.json"))
	argsLog := filepath.Join(t.TempDir(), "args.txt")
	bin := writeFakeGremlins(t, `
if [[ "${1:-}" == "--version" ]]; then
  echo "gremlins version v0.10.2 darwin/arm64"
  exit 0
fi
printf '%s\n' "$@" > "`+argsLog+`"
out=""
prev=""
for a in "$@"; do
  if [[ "$prev" == "--output" ]]; then out="$a"; fi
  prev="$a"
done
cp "`+fixturePath+`" "$out"
`)
	out, code, err := mutate.Run(mutate.Options{
		Dir:         root,
		All:         true,
		Format:      "json",
		GremlinsBin: bin,
	})
	if code != 0 || err != nil {
		t.Fatalf("--all without git repo failed: code=%d err=%v out=%s", code, err, out)
	}
	argsBytes, _ := os.ReadFile(argsLog)
	if strings.Contains(string(argsBytes), "--diff") {
		t.Fatalf("--all must omit --diff, got:\n%s", argsBytes)
	}
}
