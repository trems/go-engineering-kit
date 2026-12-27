package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	kitassets "github.com/trems/go-engineering-kit"
)

func TestCLITemplateListAndPrint(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := Run([]string{"template", "--list"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("template --list exit %d: %s", code, errBuf.String())
	}
	listed := out.String()
	for _, want := range []string{"arch_dep_test.go.tmpl", "archcheck.yaml", "Makefile.kit", "AGENTS.md", "profiles/standard/.golangci.yml"} {
		if !strings.Contains(listed, want) {
			t.Errorf("template --list missing %q:\n%s", want, listed)
		}
	}

	out.Reset()
	errBuf.Reset()
	code = Run([]string{"template", "arch_dep_test.go.tmpl"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("template arch_dep_test.go.tmpl exit %d: %s", code, errBuf.String())
	}
	want, err := kitassets.Template("arch_dep_test.go.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out.Bytes(), want) {
		t.Fatalf("template output differs from embedded arch_dep_test.go.tmpl")
	}

	// Profile shorthand works too (includes dotfile .golangci.yml).
	out.Reset()
	errBuf.Reset()
	code = Run([]string{"template", "standard"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("template standard exit %d: %s", code, errBuf.String())
	}
	wantProfile, err := kitassets.ProfileConfig("standard")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out.Bytes(), wantProfile) {
		t.Fatalf("template standard differs from embedded profile")
	}

	// Traversal rejected.
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"template", "../go.mod"}, &out, &errBuf); code != 2 {
		t.Fatalf("expected exit 2 on traversal, got %d", code)
	}
}

func TestCLIInitAndDoctor(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/demo\n\ngo 1.26.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// init dry-run writes nothing.
	var out, errBuf bytes.Buffer
	if code := Run([]string{"init", "--target", dir, "--profile", "standard"}, &out, &errBuf); code != 0 {
		t.Fatalf("init dry-run exit %d: %s", code, errBuf.String())
	}
	if _, err := os.Stat(filepath.Join(dir, ".golangci.yml")); !os.IsNotExist(err) {
		t.Fatalf("dry-run must not write .golangci.yml")
	}

	// init --apply writes 3 files, no scripts/.
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"init", "--target", dir, "--profile", "standard", "--apply"}, &out, &errBuf); code != 0 {
		t.Fatalf("init apply exit %d: %s", code, errBuf.String())
	}
	for _, f := range []string{".golangci.yml", "Makefile.kit", "AGENTS.md"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("missing adopted file %s: %v", f, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "scripts")); !os.IsNotExist(err) {
		t.Errorf("init must not create scripts/")
	}

	// doctor JSON parses cleanly and reports local config.
	out.Reset()
	errBuf.Reset()
	code := Run([]string{"doctor", "--dir", dir, "--profile", "standard", "--format", "json"}, &out, &errBuf)
	var doc map[string]any
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatalf("doctor JSON invalid (exit %d, err %s): %v\n%s", code, errBuf.String(), err, out.String())
	}
	if code != 0 {
		t.Fatalf("doctor exit %d: %s\n%s", code, errBuf.String(), out.String())
	}
}
