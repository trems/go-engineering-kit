package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/trems/go-engineering-kit/archcheck"
)

func TestCLIInitDiscover(t *testing.T) {
	var out, stderr bytes.Buffer
	if code := Run([]string{"init", "--help"}, &out, &stderr); code != 0 || !strings.Contains(stderr.String(), "discover") {
		t.Fatalf("help code=%d err=%s", code, stderr.String())
	}
	for _, profile := range []string{"minimal", "standard"} {
		target := t.TempDir()
		out.Reset()
		stderr.Reset()
		if code := Run([]string{"init", "--profile", profile, "--discover", "--apply", "--target", target}, &out, &stderr); code != 2 || out.Len() != 0 {
			t.Fatalf("invalid profile code=%d stdout=%s", code, out.String())
		}
		entries, err := os.ReadDir(target)
		if err != nil || len(entries) != 0 {
			t.Fatal("invalid combination wrote files")
		}
	}
	target := t.TempDir()
	if err := os.WriteFile(filepath.Join(target, "go.mod"), []byte("module example.com/discover\n\ngo 1.26.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(target, "pkg/core"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "pkg/core/core.go"), []byte("package core\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	stderr.Reset()
	if code := Run([]string{"init", "--target", target, "--profile", "strict", "--discover", "--format", "json"}, &out, &stderr); code != 0 {
		t.Fatalf("preview code=%d err=%s", code, stderr.String())
	}
	var rep struct {
		Configs []struct {
			Destination string `json:"destination"`
			Content     string `json:"content"`
		} `json:"discovered_configs"`
	}
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatal(err)
	}
	if len(rep.Configs) != 1 || rep.Configs[0].Destination != "archcheck.yaml" || !strings.Contains(rep.Configs[0].Content, "example.com/discover/pkg/core") {
		t.Fatalf("incomplete JSON: %s", out.String())
	}
	if err := archcheck.ValidateConfig([]byte(rep.Configs[0].Content)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(target, "archcheck.yaml")); !os.IsNotExist(err) {
		t.Fatal("preview wrote config")
	}
}

func TestDiscoveredConfigEnforcesActualNonstandardDomain(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "gek")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", bin, "./kit/cmd/gek")
	build.Dir = filepath.Join("..", "..", "..")
	if raw, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, raw)
	}
	target := t.TempDir()
	if err := os.CopyFS(target, os.DirFS(filepath.Join("..", "..", "..", "fixtures", "nonstandard-layout"))); err != nil {
		t.Fatal(err)
	}
	preview := exec.CommandContext(t.Context(), bin, "init", "--target", target, "--profile", "strict", "--discover", "--format", "json")
	preview.Dir = t.TempDir()
	raw, err := preview.Output()
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	var rep struct {
		Configs []struct {
			Content string `json:"content"`
		} `json:"discovered_configs"`
	}
	if err := json.Unmarshal(raw, &rep); err != nil {
		t.Fatal(err)
	}
	if len(rep.Configs) != 1 {
		t.Fatalf("missing config: %s", raw)
	}
	config := filepath.Join(target, "discovered.yaml")
	if err := os.WriteFile(config, []byte(rep.Configs[0].Content), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, source string
		wantCode     int
	}{
		{"pure-domain", "package core\nimport \"fmt\"\nfunc DiscoveryProbe() string { return fmt.Sprint(1) }\n", 0},
		{"forbidden-http", "package core\nimport \"net/http\"\nfunc DiscoveryProbe() string { return http.MethodGet }\n", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(target, "pkg/core/discovery_probe.go"), []byte(tc.source), 0o644); err != nil {
				t.Fatal(err)
			}
			cmd := exec.CommandContext(t.Context(), bin, "archcheck", "-config", config, "./pkg/core")
			cmd.Dir = target
			result, err := cmd.CombinedOutput()
			code := 0
			if err != nil {
				exit, ok := err.(*exec.ExitError)
				if !ok {
					t.Fatal(err)
				}
				code = exit.ExitCode()
			}
			if code != tc.wantCode {
				t.Fatalf("code=%d want=%d err=%v\n%s", code, tc.wantCode, err, result)
			}
			if tc.wantCode == 3 && !strings.Contains(string(result), "[ARCH004]") {
				t.Fatalf("missing domain diagnostic: %s", result)
			}
		})
	}
}
