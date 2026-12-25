package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHelpAndModules(t *testing.T) {
	var out, errb bytes.Buffer
	if code := Run([]string{"--help"}, &out, &errb); code != 0 {
		t.Fatalf("help code=%d", code)
	}
	for _, want := range []string{"check-changes", "audit", "check-architecture", "gate-integrity", "modules"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("help missing %q", want)
		}
	}
	dir := t.TempDir()
	write := func(rel, content string) {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/root\n\ngo 1.26.0\n")
	write("cmd/tool/go.mod", "module example.com/tool\n\ngo 1.26.0\n")
	write("vendor/v/go.mod", "module example.com/v\n")
	out.Reset()
	errb.Reset()
	if code := Run([]string{"modules", "--dir", dir}, &out, &errb); code != 0 {
		t.Fatalf("modules code=%d err=%s", code, errb.String())
	}
	if got := strings.TrimSpace(out.String()); got != ".\ncmd/tool" {
		t.Fatalf("modules text = %q", got)
	}
	out.Reset()
	if code := Run([]string{"modules", "--dir", dir, "--format", "json"}, &out, &errb); code != 0 {
		t.Fatalf("modules json code=%d", code)
	}
	var dirs []string
	if err := json.Unmarshal(out.Bytes(), &dirs); err != nil {
		t.Fatalf("modules json: %v\n%s", err, out.String())
	}
	if len(dirs) != 2 || dirs[1] != "cmd/tool" {
		t.Fatalf("modules json = %v", dirs)
	}
	if code := Run([]string{"nope"}, &out, &errb); code != 2 {
		t.Fatalf("unknown subcommand code=%d want 2", code)
	}
	if code := Run([]string{"modules", "--dir", dir, "--format", "xml"}, &out, &errb); code != 2 {
		t.Fatalf("bad format code=%d want 2", code)
	}
}

func TestFlagsParseAndErrors(t *testing.T) {
	var out, errb bytes.Buffer
	// -h on subcommand exits 0.
	if code := Run([]string{"audit", "-h"}, &out, &errb); code != 0 {
		t.Fatalf("audit -h code=%d", code)
	}
	// Unknown flag exits 2.
	out.Reset()
	errb.Reset()
	if code := Run([]string{"check-changes", "--nope"}, &out, &errb); code != 2 {
		t.Fatalf("unknown flag code=%d want 2", code)
	}
	// Missing --dir exits 2.
	out.Reset()
	errb.Reset()
	if code := Run([]string{"audit", "--dir", filepath.Join(t.TempDir(), "missing")}, &out, &errb); code != 2 {
		t.Fatalf("missing dir code=%d want 2", code)
	}
}
