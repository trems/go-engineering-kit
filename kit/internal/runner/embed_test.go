package runner

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	kitassets "github.com/trems/go-engineering-kit"
	"github.com/trems/go-engineering-kit/kit/internal/diff"
	"github.com/trems/go-engineering-kit/kit/internal/modules"
)

// glCapture records one golangci-lint invocation: argv, the -c config path,
// and the config content captured at call time (temp configs are removed by
// the time the gate command returns).
type glCapture struct {
	call    call
	cfg     string
	content string
}

func captureGL(store *[]glCapture) func(c call) Result {
	return func(c call) Result {
		if c.name != "golangci-lint" {
			return Result{ExitCode: 1, Err: os.ErrNotExist}
		}
		g := glCapture{call: c, cfg: cfgArg(c)}
		if g.cfg != "" {
			if data, err := os.ReadFile(g.cfg); err == nil {
				g.content = string(data)
			}
		}
		*store = append(*store, g)
		return Result{ExitCode: 0, Stdout: []byte(`{"Issues":[]}`)}
	}
}

func cfgArg(c call) string {
	for i, a := range c.args {
		if a == "-c" && i+1 < len(c.args) {
			return c.args[i+1]
		}
	}
	return ""
}

func auditWithCapturedGL(t *testing.T, opts Options) []glCapture {
	t.Helper()
	var got []glCapture
	opts.Exec = &fakeExec{run: captureGL(&got)}
	out, code, err := Audit(opts)
	if err != nil || code != 0 {
		t.Fatalf("audit code=%d err=%v\n%s", code, err, out)
	}
	if len(got) != 1 {
		t.Fatalf("want 1 golangci-lint call, got %d", len(got))
	}
	return got
}

func strictEmbeddedWant(t *testing.T) string {
	t.Helper()
	raw, err := kitassets.ProfileConfig("strict")
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestEmbeddedProfileResolutionWithoutKitRoot(t *testing.T) {
	// Consumer repo with NO kit checkout, NO local .golangci.yml, NO --config:
	// the embedded strict profile (a dotfile!) must win via a temp file.
	dir := t.TempDir()
	write(t, filepath.Join(dir, "go.mod"), "module example.com/m\n\ngo 1.26.0\n")
	write(t, filepath.Join(dir, "x.go"), "package m\n")
	if _, err := exec.LookPath("golangci-lint"); err != nil {
		t.Skip("golangci-lint not installed")
	}
	// Real golangci-lint run against the embedded profile proves the temp
	// config is valid YAML (fake executors cannot prove that).
	out, code, err := Audit(Options{Dir: dir, Profile: "strict", Format: "text"})
	if err != nil || code != 0 {
		t.Fatalf("embedded profile audit code=%d err=%v\n%s", code, err, out)
	}
}

func TestEmbeddedProfileTempFileRewriteAndCleanup(t *testing.T) {
	dir := t.TempDir()
	evalDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "go.mod"), "module example.com/m\n\ngo 1.26.0\n")
	write(t, filepath.Join(dir, "x.go"), "package m\n")
	caps := auditWithCapturedGL(t, Options{Dir: dir, Profile: "strict", Format: "text", Env: []string{"PATH=/bin"}})
	c := caps[0]
	if c.cfg == "" {
		t.Fatalf("golangci-lint ran without -c: %v", c.call.args)
	}
	if strings.Contains(c.cfg, embeddedConfigPrefix) {
		t.Fatalf("embedded sentinel leaked into argv: %v", c.call.args)
	}
	// Temp config lives outside the target repo.
	if !filepath.IsAbs(c.cfg) || strings.HasPrefix(diff.EvalSymlinks(c.cfg), evalDir) {
		t.Fatalf("config should be a temp file outside the repo: %q", c.cfg)
	}
	if !strings.Contains(strings.Join(c.call.args, " "), "--path-mode=abs") {
		t.Fatalf("embedded profile must pass --path-mode=abs like disk profiles: %v", c.call.args)
	}
	// Non-git target dir: strict's relative-path-mode: cfg becomes gomod.
	want := strings.ReplaceAll(strictEmbeddedWant(t), "relative-path-mode: cfg", "relative-path-mode: gomod")
	if c.content != want {
		t.Fatalf("temp config content mismatch:\n%s", c.content)
	}
	// The temp file must be cleaned up when Audit returns.
	if _, err := os.Stat(c.cfg); !os.IsNotExist(err) {
		t.Fatalf("temp profile config leaked: %s (stat err=%v)", c.cfg, err)
	}
}

func TestEmbeddedProfileGitrootRewriteAndCleanup(t *testing.T) {
	repo := t.TempDir()
	gitCmd(t, repo, "init", "-q", ".")
	write(t, filepath.Join(repo, "go.mod"), "module example.com/m\n\ngo 1.26.0\n")
	write(t, filepath.Join(repo, "x.go"), "package m\n")
	gitCmd(t, repo, "add", "-A")
	gitCmd(t, repo, "commit", "-qm", "base")
	caps := auditWithCapturedGL(t, Options{Dir: repo, Profile: "strict", Format: "text", Env: []string{"PATH=/bin"}})
	content := caps[0].content
	if !strings.Contains(content, "relative-path-mode: gitroot") || strings.Contains(content, "relative-path-mode: cfg") {
		t.Fatalf("git target must rewrite cfg -> gitroot:\n%s", content)
	}
	if _, err := os.Stat(caps[0].cfg); !os.IsNotExist(err) {
		t.Fatalf("temp profile config leaked: %s (stat err=%v)", caps[0].cfg, err)
	}
}

func TestLocalConfigNeverRewritten(t *testing.T) {
	// A user's local .golangci.yml is passed through verbatim (no temp copy,
	// no relative-path-mode rewrite) even with an explicit kitRoot.
	repo := t.TempDir()
	evalRepo, err := filepath.EvalSymlinks(repo)
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(repo, "go.mod"), "module example.com/m\n\ngo 1.26.0\n")
	write(t, filepath.Join(repo, "x.go"), "package m\n")
	write(t, filepath.Join(repo, ".golangci.yml"), "version: \"2\"\nrun:\n  relative-path-mode: cfg\n")
	kitRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(kitRoot, "profiles", "strict"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(kitRoot, "profiles", "strict", ".golangci.yml"), "version: \"2\"\n")
	caps := auditWithCapturedGL(t, Options{
		Dir: repo, Profile: "strict", KitRoot: kitRoot, Format: "text",
		Env: []string{"PATH=/bin"},
	})
	c := caps[0]
	if got, want := c.cfg, filepath.Join(evalRepo, ".golangci.yml"); got != want {
		t.Fatalf("local config must win over kit profile: got %q want %q", got, want)
	}
	if strings.Contains(strings.Join(c.call.args, " "), "--path-mode=abs") {
		t.Fatalf("local config must not get profile path-mode rewrite: %v", c.call.args)
	}
	if c.content != "version: \"2\"\nrun:\n  relative-path-mode: cfg\n" {
		t.Fatalf("local config must stay unrewritten:\n%s", c.content)
	}
}

func TestNoImplicitCWDDiscoveryDecoysIgnored(t *testing.T) {
	// An unrelated CWD containing a decoy profiles/<profile>/.golangci.yml and
	// a decoy bin/archcheck must influence nothing when --kit-root is empty:
	// the embedded profile is used and archcheck resolves from PATH.
	decoy := t.TempDir()
	write(t, filepath.Join(decoy, "profiles", "strict", ".golangci.yml"), "version: \"2\"\n# decoy profile\n")
	decoyBin := filepath.Join(decoy, "bin", "archcheck")
	write(t, decoyBin, "#!/bin/sh\necho decoy-archcheck-must-not-run >&2\nexit 42\n")
	if err := os.Chmod(decoyBin, 0o755); err != nil {
		t.Fatal(err)
	}
	// PATH archcheck: a marker script that is the legitimate resolution target.
	pathBin := t.TempDir()
	marker := filepath.Join(pathBin, "archcheck")
	write(t, marker, "#!/bin/sh\n")
	if err := os.Chmod(marker, 0o755); err != nil {
		t.Fatal(err)
	}

	t.Chdir(decoy)
	// 1. Config resolution: cwd decoy must not shadow the embedded profile.
	p := &prepared{opts: Options{Profile: "strict"}, root: decoy}
	cfg, err := p.resolveGolangciConfig(modules.Module{AbsDir: decoy, RelDir: "."})
	if err != nil {
		t.Fatal(err)
	}
	if cfg != embeddedConfigPath("strict") {
		t.Fatalf("cwd decoy must not be picked up, got config %q", cfg)
	}
	if p.kitRoot != "" {
		t.Fatalf("kitRoot must stay empty without --kit-root, got %q", p.kitRoot)
	}
	// 2. Binary resolution: explicit --archcheck-bin wins over everything.
	p2 := &prepared{opts: Options{ArchcheckBin: marker}}
	if inv, err := p2.resolveArchcheckInvocation(); err != nil || inv.Bin != marker || inv.Source != "flag" {
		t.Fatalf("explicit --archcheck-bin = %+v err=%v", inv, err)
	}
	// 3. Without explicit flags the built-in gek archcheck wins, never cwd/bin/archcheck or PATH.
	t.Setenv("PATH", pathBin)
	p3 := &prepared{}
	if inv, err := p3.resolveArchcheckInvocation(); err != nil || inv.Source != "built-in" || inv.Bin == decoyBin || inv.Bin == marker {
		t.Fatalf("built-in archcheck = %+v err=%v (decoys %q / %q must be ignored)", inv, err, decoyBin, marker)
	}
	// 4. Full flow from the decoy cwd: embedded profile materialized to a
	// temp file, not the decoy config.
	target := t.TempDir()
	write(t, filepath.Join(target, "go.mod"), "module example.com/m\n\ngo 1.26.0\n")
	write(t, filepath.Join(target, "x.go"), "package m\n")
	caps := auditWithCapturedGL(t, Options{
		Dir: target, Profile: "strict", Format: "text",
		Env: []string{"PATH=" + pathBin},
	})
	if strings.Contains(caps[0].content, "decoy profile") {
		t.Fatalf("decoy cwd profile leaked into the run:\n%s", caps[0].content)
	}
	if !strings.Contains(caps[0].content, "STRICT enforcement profile") {
		t.Fatalf("expected embedded strict profile content, got:\n%.200s", caps[0].content)
	}
	if !filepath.IsAbs(caps[0].cfg) || strings.HasPrefix(diff.EvalSymlinks(caps[0].cfg), diff.EvalSymlinks(decoy)) {
		t.Fatalf("config must be a temp file, not the decoy: %q", caps[0].cfg)
	}
}
