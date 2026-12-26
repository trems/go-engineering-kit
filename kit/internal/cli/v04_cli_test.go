package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIVersion(t *testing.T) {
	var out, errBuf bytes.Buffer
	if code := Run([]string{"version", "--format", "json"}, &out, &errBuf); code != 0 {
		t.Fatalf("version json exit %d: %s", code, errBuf.String())
	}
	var doc map[string]any
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatalf("invalid version json: %v\n%s", err, out.String())
	}
	if _, ok := doc["version"]; !ok {
		t.Fatalf("missing version field: %v", doc)
	}
	if sup, ok := doc["supported"].(map[string]any); !ok || sup["archcheck"] != doc["version"] {
		t.Fatalf("supported.archcheck must match version: %v", doc)
	}
}

func TestCLIExplain(t *testing.T) {
	var out, errBuf bytes.Buffer
	if code := Run([]string{"explain", "ARCH002"}, &out, &errBuf); code != 0 {
		t.Fatalf("explain ARCH002 exit %d: %s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "crossconv") || !strings.Contains(out.String(), "allow_to_basic") {
		t.Fatalf("unexpected ARCH002 explain output:\n%s", out.String())
	}
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"explain", "--list"}, &out, &errBuf); code != 0 {
		t.Fatalf("explain --list exit %d: %s", code, errBuf.String())
	}
	for _, id := range []string{"ARCH001", "ARCH002", "ARCH003", "ARCH004", "ARCH005"} {
		if !strings.Contains(out.String(), id) {
			t.Errorf("explain --list missing %s", id)
		}
	}
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"explain", "ARCH999"}, &out, &errBuf); code != 2 {
		t.Fatalf("expected exit 2 for unknown rule, got %d", code)
	}
	// Flags after positional rule ID also work.
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"explain", "arch002", "--format", "json"}, &out, &errBuf); code != 0 {
		t.Fatalf("explain trailing --format exit %d: %s", code, errBuf.String())
	}
	var doc map[string]any
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil || doc["id"] != "ARCH002" {
		t.Fatalf("unexpected trailing-flag explain json: err=%v doc=%v", err, doc)
	}
}

func TestCLIUpgradeDryRunAndConflict(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/demo\n\ngo 1.26.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errBuf bytes.Buffer
	if code := Run([]string{"upgrade", "--target", dir, "--profile", "standard", "--dry-run"}, &out, &errBuf); code != 0 {
		t.Fatalf("upgrade dry-run exit %d: %s", code, errBuf.String())
	}
	if _, err := os.Stat(filepath.Join(dir, ".golangci.yml")); !os.IsNotExist(err) {
		t.Fatalf("upgrade --dry-run must not write files")
	}
	out.Reset()
	errBuf.Reset()
	if code := Run([]string{"upgrade", "--target", dir, "--profile", "standard", "--dry-run", "--apply"}, &out, &errBuf); code != 2 {
		t.Fatalf("expected exit 2 for --dry-run --apply conflict, got %d", code)
	}
}
