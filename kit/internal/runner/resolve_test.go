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
// executable sibling test.
func TestMain(m *testing.M) {
	if os.Getenv("GEK_RESOLVE_HELPER") == "1" {
		path, source, err := FindArchcheckBin("", "")
		fmt.Printf("%s|%s|%v\n", path, source, err == nil)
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

func TestFindArchcheckBinExplicitFlag(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "archcheck")
	writeExecT(t, bin)
	path, source, err := FindArchcheckBin(bin, "")
	if err != nil || path != bin || source != "flag" {
		t.Fatalf("got %q %q %v", path, source, err)
	}
	// A non-executable or missing explicit binary must fail closed.
	if err := os.Chmod(bin, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := FindArchcheckBin(bin, ""); err == nil {
		t.Fatal("want error for non-executable --archcheck-bin")
	}
	if _, _, err := FindArchcheckBin(filepath.Join(dir, "nope"), ""); err == nil {
		t.Fatal("want error for missing --archcheck-bin")
	}
}

func TestFindArchcheckBinKitRoot(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin", "archcheck")
	writeExecT(t, bin)
	path, source, err := FindArchcheckBin("", dir)
	if err != nil || path != bin || source != "kit-root" {
		t.Fatalf("got %q %q %v", path, source, err)
	}
	// Explicit flag wins over kit-root.
	other := filepath.Join(dir, "other")
	writeExecT(t, other)
	path, source, err = FindArchcheckBin(other, dir)
	if err != nil || path != other || source != "flag" {
		t.Fatalf("flag precedence: got %q %q %v", path, source, err)
	}
}

// TestFindArchcheckBinIgnoresCwdDecoy pins the no-implicit-CWD-discovery
// rule: a decoy bin/archcheck and profiles/ tree in the CWD must never be
// consulted.
func TestFindArchcheckBinIgnoresCwdDecoy(t *testing.T) {
	decoy := t.TempDir()
	writeExecT(t, filepath.Join(decoy, "bin", "archcheck"))
	writeFileT(t, filepath.Join(decoy, "profiles", "standard", ".golangci.yml"), "decoy: true\n")
	t.Chdir(decoy)
	t.Setenv("PATH", "")

	if _, _, err := FindArchcheckBin("", ""); err == nil {
		t.Fatal("cwd bin/archcheck must not be discovered")
	}
	path, source, err := ResolveEffectiveGolangciConfig(decoy, decoy, "standard", "", "")
	if err != nil || path != embeddedConfigPath("standard") || source != "embedded" {
		t.Fatalf("cwd profiles/ must be ignored: got %q %q %v", path, source, err)
	}
}

// TestFindArchcheckBinSiblingCanonicalized runs a helper process through a
// symlinked executable: the sibling lookup must happen next to the
// canonicalized binary, and a decoy sibling next to the symlink is ignored.
func TestFindArchcheckBinSiblingCanonicalized(t *testing.T) {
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
	writeExecT(t, filepath.Join(linkDir, "archcheck")) // decoy next to the symlink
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
	want := fmt.Sprintf("%s|%s|%v", filepath.Join(diff.EvalSymlinks(realDir), "archcheck"), "sibling", true)
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// TestFindArchcheckBinEnvPATH pins env-scoped PATH resolution: last-wins
// PATH=, relative/empty entries skipped, and no leakage from the process
// PATH even when archcheck is installed there.
func TestFindArchcheckBinEnvPATH(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "archcheck")
	writeExecT(t, bin)

	// Relative PATH entries (e.g. cwd/bin) are never consulted.
	decoy := t.TempDir()
	writeExecT(t, filepath.Join(decoy, "bin", "archcheck"))
	t.Chdir(decoy)
	if _, _, err := FindArchcheckBinEnv("", "", []string{"PATH=bin"}); err == nil {
		t.Fatal("relative PATH entry must be skipped")
	}

	// A single absolute entry resolves with source "path".
	path, source, err := FindArchcheckBinEnv("", "", []string{"PATH=" + dir})
	if err != nil || path != bin || source != "path" {
		t.Fatalf("got %q %q %v", path, source, err)
	}

	// Last PATH= wins in both directions.
	if _, _, err := FindArchcheckBinEnv("", "", []string{"PATH=/nonexistent", "PATH=" + dir}); err != nil {
		t.Fatalf("last-wins lookup failed: %v", err)
	}
	if _, _, err := FindArchcheckBinEnv("", "", []string{"PATH=" + dir, "PATH=/nonexistent"}); err == nil {
		t.Fatal("stale first PATH entry must not win")
	}

	// Isolation: a PATH without archcheck must fail even though the process
	// PATH (this host's) may contain one.
	if _, _, err := FindArchcheckBinEnv("", "", []string{"PATH=/nonexistent"}); err == nil {
		t.Fatal("process PATH leaked into the env-scoped lookup")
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
