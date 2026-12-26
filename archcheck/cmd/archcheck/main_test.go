package main

import (
	"bytes"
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

func TestExtractMinSeverityFlag(t *testing.T) {
	cases := []struct {
		name      string
		args      []string
		wantValue string
		wantRest  []string
		wantErr   bool
	}{
		{"no flag", []string{"./..."}, "", []string{"./..."}, false},
		{"space form", []string{"-min-severity", "blocking", "./..."}, "blocking", []string{"./..."}, false},
		{"equals form", []string{"-min-severity=advisory", "./..."}, "advisory", []string{"./..."}, false},
		{"double dash form", []string{"--min-severity", "audit", "./..."}, "audit", []string{"./..."}, false},
		{"missing value", []string{"-min-severity"}, "", nil, true},
		{"empty value", []string{"-min-severity=", "./..."}, "", nil, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			value, rest, err := extractMinSeverityFlag(tc.args)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got value=%q rest=%v", value, rest)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if value != tc.wantValue || !reflect.DeepEqual(rest, tc.wantRest) {
				t.Fatalf("got value=%q rest=%v, want value=%q rest=%v", value, rest, tc.wantValue, tc.wantRest)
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
	build := exec.CommandContext(t.Context(), "go", "build", "-o", bin, "./cmd/archcheck")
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
		cmd := exec.CommandContext(t.Context(), "go", "vet", "-vettool="+bin, "./...")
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
		cmd := exec.CommandContext(t.Context(), "go", "vet", "-vettool="+bin, "./...")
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
		cmd := exec.CommandContext(t.Context(), bin, "-config", cfgPath, "./...")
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
		cmd := exec.CommandContext(t.Context(), bin, "./...")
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
		cmd := exec.CommandContext(t.Context(), "go", "vet", "-vettool="+bin, "./...")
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
		cmd := exec.CommandContext(t.Context(), bin, "-config", filepath.Join(t.TempDir(), "nope.yaml"), "./...")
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

	tieredCfg := `version: 1
exclude_generated: true
protected_packages:
  - "**/domain"
  - "**/domain/**"
ctorbypass:
  enabled: true
  severity: advisory
  constructor_prefixes: ["New", "Parse"]
crossconv:
  enabled: true
  severity: audit
domainfields:
  enabled: true
  severity: blocking
  dto_marker: "archcheck:dto"
  require_dto_reason: true
boundaries: []
`
	tieredFiles := map[string]string{
		"domain/domain.go": `package domain

type Task struct {
	id string
}

func NewTask(id string) (*Task, error) { return &Task{id: id}, nil }

type TaskID string

func ParseTaskID(s string) (TaskID, error) { return TaskID(s), nil }

type Order struct {
	Total int
}

func NewOrder(total int) (*Order, error) { return &Order{Total: total}, nil }
`,
		"service/service.go": `package service

import "example.com/e2e/domain"

func Bad(raw string) []any {
	return []any{
		domain.Task{},
		domain.TaskID(raw),
		domain.Order{Total: 1},
	}
}
`,
	}

	t.Run("min severity flag filters tiers and marks diagnostics", func(t *testing.T) {
		dir := writeModule(t, tieredCfg, tieredFiles)
		cases := []struct {
			name   string
			args   []string
			env    []string
			want   []string
			reject []string
			code   int
		}{
			{
				name:   "blocking only",
				args:   []string{"-min-severity", "blocking", "./..."},
				want:   []string{"[ARCH003] domainfields"},
				reject: []string{"[ARCH001]", "[ARCH002]"},
				code:   3,
			},
			{
				name:   "advisory includes blocking",
				args:   []string{"-min-severity=advisory", "./..."},
				want:   []string{"[ARCH001] [advisory] ctorbypass", "[ARCH003] domainfields"},
				reject: []string{"[ARCH002]"},
				code:   3,
			},
			{
				name:   "default audit reports all non-off",
				args:   []string{"./..."},
				want:   []string{"[ARCH001] [advisory] ctorbypass", "[ARCH002] [audit] crossconv", "[ARCH003] domainfields"},
				reject: []string{},
				code:   3,
			},
			{
				name:   "env var min severity",
				args:   []string{"./..."},
				env:    []string{"ARCHCHECK_MIN_SEVERITY=blocking"},
				want:   []string{"[ARCH003] domainfields"},
				reject: []string{"[ARCH001]", "[ARCH002]"},
				code:   3,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				cmd := exec.CommandContext(t.Context(), bin, tc.args...)
				cmd.Dir = dir
				cmd.Env = append(cleanEnv(), tc.env...)
				out, err := cmd.CombinedOutput()
				if !isExitCode(err, tc.code) {
					t.Fatalf("exit = %v, want %d\n%s", err, tc.code, out)
				}
				text := string(out)
				for _, want := range tc.want {
					if !strings.Contains(text, want) {
						t.Errorf("output missing %q:\n%s", want, text)
					}
				}
				for _, reject := range tc.reject {
					if strings.Contains(text, reject) {
						t.Errorf("output should not contain %q:\n%s", reject, text)
					}
				}
			})
		}
	})

	t.Run("min severity filters all findings to clean exit 0", func(t *testing.T) {
		cfgOnlyAdvisory := `version: 1
protected_packages:
  - "**/domain"
  - "**/domain/**"
ctorbypass:
  enabled: true
  severity: advisory
crossconv:
  enabled: false
domainfields:
  enabled: false
boundaries: []
`
		dir := writeModule(t, cfgOnlyAdvisory, map[string]string{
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
		cmd := exec.CommandContext(t.Context(), bin, "-min-severity", "blocking", "./...")
		cmd.Dir = dir
		cmd.Env = cleanEnv()
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("expected clean exit 0, got %v\n%s", err, out)
		}
		if strings.Contains(string(out), "[ARCH001]") {
			t.Errorf("filtered advisory finding was reported:\n%s", out)
		}
	})

	t.Run("invalid min severity fails closed", func(t *testing.T) {
		dir := writeModule(t, tieredCfg, tieredFiles)
		cases := []struct {
			name string
			args []string
			env  []string
		}{
			{"flag", []string{"-min-severity", "bogus", "./..."}, nil},
			{"env", []string{"./..."}, []string{"ARCHCHECK_MIN_SEVERITY=bogus"}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				cmd := exec.CommandContext(t.Context(), bin, tc.args...)
				cmd.Dir = dir
				cmd.Env = append(cleanEnv(), tc.env...)
				out, err := cmd.CombinedOutput()
				if !isExitCode(err, 1) {
					t.Fatalf("exit = %v, want 1\n%s", err, out)
				}
				if !strings.Contains(string(out), "invalid min severity") {
					t.Errorf("error not actionable:\n%s", out)
				}
			})
		}
	})

	t.Run("invalid severity and disabled severity conflict fail closed", func(t *testing.T) {
		cases := []struct {
			name string
			cfg  string
			want string
		}{
			{"unknown severity", "version: 1\nctorbypass:\n  enabled: true\n  severity: warning\n", "invalid"},
			{"disabled with advisory", "version: 1\nctorbypass:\n  enabled: false\n  severity: advisory\n", "enabled is false"},
			{"unknown nested key", "version: 1\nctorbypass:\n  allow_in_path: []\n", "field allow_in_path not found"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				dir := writeModule(t, "", map[string]string{
					"domain/domain.go":   "package domain\n",
					"service/service.go": "package service\n",
				})
				cfgPath := filepath.Join(t.TempDir(), "bad.yaml")
				mustWriteFile(t, cfgPath, tc.cfg)
				cmd := exec.CommandContext(t.Context(), bin, "-config", cfgPath, "./...")
				cmd.Dir = dir
				cmd.Env = cleanEnv()
				out, err := cmd.CombinedOutput()
				if !isExitCode(err, 1) {
					t.Fatalf("exit = %v, want 1\n%s", err, out)
				}
				if !strings.Contains(string(out), tc.want) {
					t.Errorf("output missing %q:\n%s", tc.want, out)
				}
			})
		}
	})
}

func TestIsVersionRequest(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want bool
	}{
		{"bare flag", []string{"-version"}, true},
		{"double dash", []string{"--version"}, true},
		{"with packages", []string{"-version", "./..."}, false},
		{"config plus version must fail closed", []string{"-config", "missing.yaml", "--version", "./..."}, false},
		{"version plus config", []string{"--version", "-config", "a.yaml"}, false},
		{"no flag", []string{"./..."}, false},
		{"analyzer flag untouched", []string{"-ctorbypass.config", "a.yaml", "./..."}, false},
		{"prefix not matched", []string{"-versioned"}, false},
		{"no dash not matched", []string{"version"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isVersionRequest(tc.args); got != tc.want {
				t.Errorf("isVersionRequest(%v) = %v, want %v", tc.args, got, tc.want)
			}
		})
	}
}

func TestPrintVersion(t *testing.T) {
	var buf bytes.Buffer
	printVersion(&buf)
	out := buf.String()
	want := "archcheck " + version + " (commit " + commit + ", built " + date + ", "
	if !strings.HasPrefix(out, want) || !strings.HasSuffix(out, ")\n") {
		t.Errorf("printVersion output = %q, want prefix %q and trailing )\\n", out, want)
	}
	// No redundant "go " literal before runtime.Version() (which is "goX.Y.Z").
	if strings.Contains(out, " go go") {
		t.Errorf("printVersion output contains redundant 'go go': %q", out)
	}
}

func TestBinaryVersionFlag(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test builds archcheck")
	}
	moduleRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "archcheck")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", bin, "./cmd/archcheck")
	build.Dir = moduleRoot
	build.Env = append(os.Environ(), "GOWORK=off")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build archcheck: %v\n%s", err, out)
	}

	t.Run("-version exits 0 with no config or packages", func(t *testing.T) {
		// Run from an empty directory with no archcheck.yaml anywhere: the
		// version path must short-circuit before config discovery.
		cmd := exec.CommandContext(t.Context(), bin, "-version")
		cmd.Dir = t.TempDir()
		cmd.Env = cleanEnv()
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("-version failed: %v\n%s", err, out)
		}
		text := string(out)
		if !strings.HasPrefix(text, "archcheck ") || !strings.Contains(text, "(commit unknown") {
			t.Errorf("unexpected version output:\n%s", text)
		}
	})

	t.Run("--version also exits 0", func(t *testing.T) {
		cmd := exec.CommandContext(t.Context(), bin, "--version")
		cmd.Dir = t.TempDir()
		cmd.Env = cleanEnv()
		if out, err := cmd.Output(); err != nil {
			t.Fatalf("--version failed: %v\n%s", err, out)
		}
	})

	t.Run("-config missing --version mixed args fail closed with exit 1", func(t *testing.T) {
		// Regression: --version among other args must NOT bypass config
		// validation; only a standalone -version exits 0 early.
		cmd := exec.CommandContext(t.Context(), bin, "-config", filepath.Join(t.TempDir(), "nope.yaml"), "--version", "./...")
		cmd.Dir = t.TempDir()
		cmd.Env = cleanEnv()
		out, err := cmd.CombinedOutput()
		if !isExitCode(err, 1) {
			t.Fatalf("exit = %v, want 1 (fail closed)\n%s", err, out)
		}
		if !strings.Contains(string(out), "cannot read config") {
			t.Errorf("output not actionable:\n%s", out)
		}
	})

	t.Run("go vet -vettool does not trigger version output", func(t *testing.T) {
		cfg := "version: 1\nprotected_packages:\n  - \"**/domain\"\n  - \"**/domain/**\"\nctorbypass:\n  enabled: true\n  constructor_prefixes: [\"New\"]\ncrossconv:\n  enabled: false\ndomainfields:\n  enabled: false\nboundaries: []\n"
		dir := writeModule(t, cfg, map[string]string{
			"domain/domain.go":   "package domain\n\ntype Task struct{ id string }\n",
			"service/service.go": "package service\n",
		})
		cmd := exec.CommandContext(t.Context(), "go", "vet", "-vettool="+bin, "./...")
		cmd.Dir = dir
		cmd.Env = cleanEnv()
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("go vet -vettool broke after -version support: %v\n%s", err, out)
		}
		if strings.Contains(string(out), "archcheck ") && strings.Contains(string(out), "(commit") {
			t.Errorf("version banner leaked into vet output:\n%s", out)
		}
	})
}

func cleanEnv() []string {
	env := os.Environ()
	out := env[:0]
	for _, kv := range env {
		if strings.HasPrefix(kv, "ARCHCHECK_CONFIG=") ||
			strings.HasPrefix(kv, "ARCHCHECK_MIN_SEVERITY=") ||
			strings.HasPrefix(kv, "GOWORK=") {
			continue
		}
		out = append(out, kv)
	}
	return append(out, "ARCHCHECK_CONFIG=", "ARCHCHECK_MIN_SEVERITY=", "GOWORK=off")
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
