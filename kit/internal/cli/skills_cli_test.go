package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	kitassets "github.com/trems/go-engineering-kit"
)

func TestCLITemplateSkillsFromOutsideCheckout(t *testing.T) {
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	binDir := t.TempDir()
	bin := filepath.Join(binDir, "gek")
	build := exec.CommandContext(context.Background(), "go", "build", "-o", bin, "./kit/cmd/gek")
	build.Dir = repoRoot
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build gek: %v\n%s", err, out)
	}

	// Run from an unrelated directory containing decoy files to prove bytes come from the embedded binary.
	outside := t.TempDir()
	for _, rel := range []string{"skills/gek-review/SKILL.md", "skills/gek-design/SKILL.md", "skills/gek-modularity/SKILL.md"} {
		decoy := filepath.Join(outside, "templates", filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(decoy), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(decoy, []byte("decoy content\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	listCmd := exec.CommandContext(context.Background(), bin, "template", "--list")
	listCmd.Dir = outside
	listOut, err := listCmd.Output()
	if err != nil {
		t.Fatalf("gek template --list failed: %v", err)
	}
	listed := string(listOut)
	for _, want := range []string{"skills/gek-design/SKILL.md", "skills/gek-modularity/SKILL.md", "skills/gek-review/SKILL.md"} {
		if !strings.Contains(listed, want) {
			t.Fatalf("template --list missing %q:\n%s", want, listed)
		}
	}

	for _, name := range []string{"skills/gek-review/SKILL.md", "skills/gek-design/SKILL.md", "skills/gek-modularity/SKILL.md"} {
		cmd := exec.CommandContext(context.Background(), bin, "template", name)
		cmd.Dir = outside
		got, err := cmd.Output()
		if err != nil {
			t.Fatalf("gek template %s failed: %v", name, err)
		}
		want, err := kitassets.Template(name)
		if err != nil {
			t.Fatalf("kitassets.Template(%s): %v", name, err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("gek template %s output differs from embedded asset", name)
		}
		if strings.Contains(string(got), "decoy content") {
			t.Fatalf("gek template %s read CWD decoy instead of embedded asset", name)
		}
	}
}

func TestCLIInitSkillsFlag(t *testing.T) {
	var out, errBuf bytes.Buffer
	if code := Run([]string{"init", "-h"}, &out, &errBuf); code != 0 {
		t.Fatalf("init -h code=%d", code)
	}
	if !strings.Contains(errBuf.String(), "--skills") && !strings.Contains(errBuf.String(), "-skills") {
		t.Fatalf("init -h missing --skills flag:\n%s", errBuf.String())
	}

	// Default init --profile strict --apply preserves exact 4-file set.
	dirDefault := t.TempDir()
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"init", "--profile", "strict", "--target", dirDefault, "--apply"}, &out, &errBuf); code != 0 {
		t.Fatalf("default init strict apply code=%d err=%s", code, errBuf.String())
	}
	if _, err := os.Lstat(filepath.Join(dirDefault, ".agents")); !os.IsNotExist(err) {
		t.Fatalf("default init must not create .agents")
	}

	// With --skills (dry-run): previews all skill files without writes.
	dirSkills := t.TempDir()
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"init", "--profile", "strict", "--skills", "--target", dirSkills}, &out, &errBuf); code != 0 {
		t.Fatalf("init --skills dry-run code=%d err=%s", code, errBuf.String())
	}
	for _, want := range []string{".agents/skills/gek-review/SKILL.md", ".agents/skills/gek-design/SKILL.md", ".agents/skills/gek-modularity/SKILL.md"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("init --skills dry-run missing %q:\n%s", want, out.String())
		}
	}
	if _, err := os.Lstat(filepath.Join(dirSkills, ".agents")); !os.IsNotExist(err) {
		t.Fatalf("dry-run must not create .agents")
	}
	if _, err := os.Lstat(filepath.Join(dirSkills, ".golangci.yml")); !os.IsNotExist(err) {
		t.Fatalf("dry-run must not create .golangci.yml")
	}

	// With --skills --apply: writes all skill files byte-identical to embedded templates.
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"init", "--profile", "strict", "--skills", "--target", dirSkills, "--apply"}, &out, &errBuf); code != 0 {
		t.Fatalf("init --skills --apply code=%d err=%s", code, errBuf.String())
	}
	for dest, tmpl := range map[string]string{
		".agents/skills/gek-review/SKILL.md":     "skills/gek-review/SKILL.md",
		".agents/skills/gek-design/SKILL.md":     "skills/gek-design/SKILL.md",
		".agents/skills/gek-modularity/SKILL.md": "skills/gek-modularity/SKILL.md",
	} {
		got, err := os.ReadFile(filepath.Join(dirSkills, filepath.FromSlash(dest)))
		if err != nil {
			t.Fatalf("missing %s: %v", dest, err)
		}
		want, err := kitassets.Template(tmpl)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("%s content differs from embedded %s", dest, tmpl)
		}
	}

	// Repeat apply is idempotent.
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"init", "--profile", "strict", "--skills", "--target", dirSkills, "--apply", "--format", "json"}, &out, &errBuf); code != 0 {
		t.Fatalf("repeat init --skills --apply code=%d err=%s", code, errBuf.String())
	}
	var rep struct {
		Counts struct {
			Written int `json:"written"`
			Created int `json:"created"`
		} `json:"counts"`
		Actions []struct {
			File   string `json:"file"`
			Action string `json:"action"`
		} `json:"actions"`
	}
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out.String())
	}
	if rep.Counts.Written != 0 || rep.Counts.Created != 0 {
		t.Fatalf("repeat apply counts=%+v, want 0/0", rep.Counts)
	}
	for _, a := range rep.Actions {
		if a.Action != "identical" {
			t.Fatalf("%s action=%s, want identical", a.File, a.Action)
		}
	}
}
