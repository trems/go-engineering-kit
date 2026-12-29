package runner

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/trems/go-engineering-kit/kit/internal/diff"
)

// TestMain doubles as the helper-process entry point for the symlinked
// executable built-in archcheck resolution test.
func TestMain(m *testing.M) {
	if os.Getenv("GEK_RESOLVE_HELPER") == "1" {
		inv, err := ResolveArchcheck("")
		fmt.Printf("%s|%s|%s|%v\n", inv.Bin, strings.Join(inv.Prefix, ","), inv.Source, err == nil)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func writeFileT(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeExecT(t *testing.T, path string) {
	t.Helper()
	writeFileT(t, path, "#!/bin/sh\nexit 0\n")
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestResolveArchcheckExplicitFlag(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "archcheck")
	writeExecT(t, bin)
	inv, err := ResolveArchcheck(bin)
	if err != nil || inv.Bin != bin || len(inv.Prefix) != 0 || inv.Source != "flag" {
		t.Fatalf("got %+v err=%v", inv, err)
	}
	// A non-executable or missing explicit binary must fail closed.
	if err := os.Chmod(bin, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveArchcheck(bin); err == nil {
		t.Fatal("want error for non-executable --archcheck-bin")
	}
	if _, err := ResolveArchcheck(filepath.Join(dir, "nope")); err == nil {
		t.Fatal("want error for missing --archcheck-bin")
	}
}

// TestResolveArchcheckDefaultsToBuiltInAndIgnoresDecoys pins the single-binary
// default and the no-implicit-CWD-discovery rule: decoy bin/archcheck on CWD
// or PATH is never consulted, and decoy profiles/ in CWD is ignored.
func TestResolveArchcheckDefaultsToBuiltInAndIgnoresDecoys(t *testing.T) {
	decoy := t.TempDir()
	writeExecT(t, filepath.Join(decoy, "bin", "archcheck"))
	writeExecT(t, filepath.Join(decoy, "archcheck"))
	writeFileT(t, filepath.Join(decoy, "profiles", "standard", ".golangci.yml"), "decoy: true\n")
	t.Chdir(decoy)
	t.Setenv("PATH", decoy)

	inv, err := ResolveArchcheck("")
	if err != nil {
		t.Fatalf("ResolveArchcheck default: %v", err)
	}
	if inv.Source != "built-in" || strings.Join(inv.Prefix, ",") != "archcheck" {
		t.Fatalf("want built-in gek archcheck, got %+v", inv)
	}
	if strings.HasPrefix(inv.Bin, diff.EvalSymlinks(decoy)) {
		t.Fatalf("decoy archcheck leaked into resolution: %+v", inv)
	}

	path, source, err := ResolveEffectiveGolangciConfig(decoy, decoy, "standard", "", "")
	if err != nil || path != embeddedConfigPath("standard") || source != "embedded" {
		t.Fatalf("cwd profiles/ must be ignored: got %q %q %v", path, source, err)
	}
}

// TestResolveArchcheckCanonicalizesSymlinkedExecutable runs a helper process
// through a symlinked executable: built-in resolution canonicalizes the
// running executable and ignores decoy archcheck binaries in either directory.
func TestResolveArchcheckCanonicalizesSymlinkedExecutable(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Skip("cannot locate test binary")
	}
	realDir := t.TempDir()
	linkDir := t.TempDir()
	realExe := filepath.Join(realDir, "worker.test")
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Skipf("cannot read test binary: %v", err)
	}
	if err := os.WriteFile(realExe, data, 0o755); err != nil {
		t.Fatal(err)
	}
	writeExecT(t, filepath.Join(realDir, "archcheck"))
	writeExecT(t, filepath.Join(linkDir, "archcheck"))
	if err := os.Symlink(realExe, filepath.Join(linkDir, "gek")); err != nil {
		t.Fatal(err)
	}

	cmd := exec.CommandContext(context.Background(), filepath.Join(linkDir, "gek"))
	cmd.Env = append(os.Environ(), "GEK_RESOLVE_HELPER=1")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("helper: %v\n%s", err, out)
	}
	got := strings.TrimSpace(string(out))
	want := fmt.Sprintf("%s|archcheck|built-in|true", filepath.Join(diff.EvalSymlinks(realDir), "worker.test"))
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestResolveEffectiveGolangciConfigPrecedence(t *testing.T) {
	root := t.TempDir()
	mod := filepath.Join(root, "svc")
	writeFileT(t, filepath.Join(mod, ".golangci.yml"), "local: true\n")
	kitRoot := t.TempDir()
	writeFileT(t, filepath.Join(kitRoot, "profiles", "strict", ".golangci.yml"), "kit: true\n")

	// Flag wins over everything.
	path, source, err := ResolveEffectiveGolangciConfig(mod, root, "strict", "custom.yml", kitRoot)
	if err != nil || path != "custom.yml" || source != "flag" {
		t.Fatalf("flag: got %q %q %v", path, source, err)
	}
	// Nearest local config beats kit-root.
	path, source, err = ResolveEffectiveGolangciConfig(mod, root, "strict", "", kitRoot)
	if err != nil || path != diff.EvalSymlinks(filepath.Join(mod, ".golangci.yml")) || source != "local" {
		t.Fatalf("local: got %q %q %v", path, source, err)
	}
	// Kit-root profile config beats embedded.
	path, source, err = ResolveEffectiveGolangciConfig(root, root, "strict", "", kitRoot)
	if err != nil || path != filepath.Join(kitRoot, "profiles", "strict", ".golangci.yml") || source != "kit-root" {
		t.Fatalf("kit-root: got %q %q %v", path, source, err)
	}
	// Embedded sentinel is the final fallback.
	path, source, err = ResolveEffectiveGolangciConfig(root, root, "minimal", "", "")
	if err != nil || path != embeddedConfigPath("minimal") || source != "embedded" {
		t.Fatalf("embedded: got %q %q %v", path, source, err)
	}
	// Unknown profile fails closed.
	if _, _, err := ResolveEffectiveGolangciConfig(root, root, "bogus", "", ""); err == nil {
		t.Fatal("want error for unknown profile")
	}
}

func TestResolveTagsSource(t *testing.T) {
	tests := []struct {
		name      string
		flagValue string
		env       []string
		wantTags  []string
		wantSrc   string
	}{
		{"none", "", []string{"PATH=/bin"}, nil, "none"},
		{"flag", "a,b", []string{"KIT_GO_TAGS=c"}, []string{"a", "b"}, "flag"},
		{"kit", "", []string{"KIT_GO_TAGS=e2e"}, []string{"e2e"}, "KIT_GO_TAGS"},
		{"goflags", "", []string{"GOFLAGS=-mod=readonly -tags=slow"}, []string{"slow"}, "GOFLAGS"},
		{"goflags-no-tags-yield", "", []string{"GOFLAGS=-ldflags=-tags=x"}, nil, "none"},
		{"goflags-bare-tag-token", "", []string{"GOFLAGS=-tags"}, nil, "none"},
		{"kit-empty-list", "", []string{"KIT_GO_TAGS= , "}, nil, "none"},
		{"flag-empty-list", " , ", []string{"KIT_GO_TAGS=e2e"}, nil, "none"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tags, src := ResolveTagsSource(tt.flagValue, tt.env)
			if src != tt.wantSrc || strings.Join(tags, ",") != strings.Join(tt.wantTags, ",") {
				t.Fatalf("got %v %q, want %v %q", tags, src, tt.wantTags, tt.wantSrc)
			}
		})
	}
}
