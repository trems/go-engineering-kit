package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestExtractConfigFlag(t *testing.T) {
	cases := []struct {
		name     string
		args     []string
		wantPath string
		wantRest []string
		wantErr  bool
	}{
		{"no flag", []string{"./..."}, "", []string{"./..."}, false},
		{"space form", []string{"-config", "a.yaml", "./..."}, "a.yaml", []string{"./..."}, false},
		{"equals form", []string{"-config=a.yaml", "-json", "./..."}, "a.yaml", []string{"-json", "./..."}, false},
		{"double dash form", []string{"--config", "a.yaml", "./..."}, "a.yaml", []string{"./..."}, false},
		{"analyzer flag untouched", []string{"-ctorbypass.config", "a.yaml", "./..."}, "", []string{"-ctorbypass.config", "a.yaml", "./..."}, false},
		{"missing value", []string{"-config"}, "", nil, true},
		{"empty value", []string{"-config=", "./..."}, "", nil, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path, rest, err := extractConfigFlag(tc.args)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got path=%q rest=%v", path, rest)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if path != tc.wantPath || !reflect.DeepEqual(rest, tc.wantRest) {
				t.Fatalf("got path=%q rest=%v, want path=%q rest=%v", path, rest, tc.wantPath, tc.wantRest)
			}
		})
	}
}

func TestBinaryAndGoVetIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test builds archcheck and runs go vet")
	}
	moduleRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	binDir := t.TempDir()
	bin := filepath.Join(binDir, "archcheck")
	build := exec.Command("go", "build", "-o", bin, "./cmd/archcheck")
	build.Dir = moduleRoot
	build.Env = append(os.Environ(), "GOWORK=off")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build archcheck: %v\n%s", err, out)
	}

	cfg := `version: 1
exclude_generated: true
protected_packages:
  - "**/domain"
  - "**/domain/**"
ctorbypass:
  enabled: true
  constructor_prefixes: ["New", "Parse"]
  allow_in_external_tests: false
  ignore_types: []
crossconv:
  enabled: true
  allow_to_basic: false
  ignore_types: []
domainfields:
  enabled: true
  dto_marker: "archcheck:dto"
  require_dto_reason: true
  ignore_types: []
boundaries:
  - name: "domain-no-infra"
    from: ["**/domain"]
    deny_imports: ["net/http"]
    allow_imports: []
    reason: "domain must not import transport"
`

	t.Run("go vet -vettool clean module", func(t *testing.T) {
		dir := writeModule(t, cfg, map[string]string{
			"domain/domain.go": `package domain

type Task struct {
	id string
}

func NewTask(id string) (*Task, error) { return &Task{id: id}, nil }

type TaskID string

func ParseTaskID(s string) (TaskID, error) { return TaskID(s), nil }
`,
			"service/service.go": `package service

import "example.com/e2e/domain"

func Use(s string) (*domain.Task, error) {
	if _, err := domain.ParseTaskID(s); err != nil {
		return nil, err
	}
	return domain.NewTask(s)
}
`,
		})
		cmd := exec.Command("go", "vet", "-vettool="+bin, "./...")
		cmd.Dir = dir
		cmd.Env = cleanEnv()
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("go vet clean module failed: %v\n%s", err, out)
		}
	})

	t.Run("go vet -vettool reports findings", func(t *testing.T) {
		dir := writeModule(t, cfg, map[string]string{
			"domain/domain.go": `package domain

type Task struct {
	id string
}

func NewTask(id string) (*Task, error) { return &Task{id: id}, nil }

type TaskID string
`,
			"service/service.go": `package service

import "example.com/e2e/domain"

func Bad(raw string) domain.TaskID {
	_ = domain.Task{}
	return domain.TaskID(raw)
}
`,
		})
		cmd := exec.Command("go", "vet", "-vettool="+bin, "./...")
		cmd.Dir = dir
		cmd.Env = cleanEnv()
		out, err := cmd.CombinedOutput()
		if err == nil {
			t.Fatalf("expected go vet to report findings, output:\n%s", out)
		}
		text := string(out)
		for _, want := range []string{"[ARCH001] ctorbypass", "[ARCH002] crossconv"} {
			if !strings.Contains(text, want) {
				t.Errorf("output missing %q:\n%s", want, text)
			}
		}
	})

	t.Run("explicit -config flag from another directory", func(t *testing.T) {
		dir := writeModule(t, "", map[string]string{
			"domain/domain.go": `package domain

type Task struct {
	id string
}

func NewTask(id string) (*Task, error) { return &Task{id: id}, nil }
`,
			"service/service.go": `package service

import "example.com/e2e/domain"

var _ = domain.Task{}
`,
		})
		cfgPath := filepath.Join(t.TempDir(), "custom.yaml")
		mustWriteFile(t, cfgPath, cfg)
		cmd := exec.Command(bin, "-config", cfgPath, "./...")
		cmd.Dir = dir
		cmd.Env = cleanEnv()
		out, err := cmd.CombinedOutput()
		if err == nil {
			t.Fatalf("expected finding exit code, output:\n%s", out)
		}
		if !strings.Contains(string(out), "[ARCH001] ctorbypass") {
			t.Errorf("output missing ARCH001:\n%s", out)
		}
		if !isExitCode(err, 3) {
			t.Errorf("exit = %v, want checker findings exit code 3\n%s", err, out)
		}
	})

	t.Run("missing config fails closed with exit 1", func(t *testing.T) {
		dir := writeModule(t, "", map[string]string{
			"domain/domain.go": `package domain

type Task struct {
	value string
}

func NewTask(v string) *Task { return &Task{value: v} }
`,
			"service/service.go": `package service

import "example.com/e2e/domain"

var _ = domain.Task{}
`,
		})
		cmd := exec.Command(bin, "./...")
		cmd.Dir = dir
		cmd.Env = cleanEnv()
		out, err := cmd.CombinedOutput()
		if err == nil {
			t.Fatalf("expected failure when no config exists, output:\n%s", out)
		}
		if !isExitCode(err, 1) {
			t.Errorf("exit = %v, want exit code 1\n%s", err, out)
		}
		text := string(out)
		if !strings.Contains(text, "no configuration found") || !strings.Contains(text, "archcheck.yaml") {
			t.Errorf("error not actionable:\n%s", text)
		}
	})

	t.Run("invalid config fails closed with exit 1", func(t *testing.T) {
		dir := writeModule(t, "version: 1\ntypo_field: true\n", map[string]string{
			"domain/domain.go":   "package domain\n",
			"service/service.go": `package service`,
		})
		cmd := exec.Command("go", "vet", "-vettool="+bin, "./...")
		cmd.Dir = dir
		cmd.Env = cleanEnv()
		out, err := cmd.CombinedOutput()
		if err == nil {
			t.Fatalf("expected failure for invalid config, output:\n%s", out)
		}
		if !strings.Contains(string(out), "field typo_field not found") {
			t.Errorf("output missing strict decode error:\n%s", out)
		}
	})

	t.Run("missing explicit -config path exits 1", func(t *testing.T) {
		dir := writeModule(t, "", map[string]string{"domain/domain.go": "package domain\n"})
		cmd := exec.Command(bin, "-config", filepath.Join(t.TempDir(), "nope.yaml"), "./...")
		cmd.Dir = dir
		cmd.Env = cleanEnv()
		out, err := cmd.CombinedOutput()
		if err == nil {
			t.Fatalf("expected failure for missing explicit config, output:\n%s", out)
		}
		if !isExitCode(err, 1) {
			t.Errorf("exit = %v, want exit code 1\n%s", err, out)
		}
		if !strings.Contains(string(out), "cannot read config") {
			t.Errorf("output not actionable:\n%s", out)
		}
	})
}

func cleanEnv() []string {
	env := os.Environ()
	out := env[:0]
	for _, kv := range env {
		if strings.HasPrefix(kv, "ARCHCHECK_CONFIG=") || strings.HasPrefix(kv, "GOWORK=") {
			continue
		}
		out = append(out, kv)
	}
	return append(out, "ARCHCHECK_CONFIG=", "GOWORK=off")
}

func writeModule(t *testing.T, cfg string, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	mustWriteFile(t, filepath.Join(dir, "go.mod"), "module example.com/e2e\n\ngo 1.26\n")
	if cfg != "" {
		mustWriteFile(t, filepath.Join(dir, "archcheck.yaml"), cfg)
	}
	for name, content := range files {
		mustWriteFile(t, filepath.Join(dir, name), content)
	}
	return dir
}

func mustWriteFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func isExitCode(err error, code int) bool {
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return false
	}
	return exitErr.ExitCode() == code
}
