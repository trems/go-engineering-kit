package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/trems/go-engineering-kit/kit/internal/report"
)

type call struct {
	name string
	dir  string
	env  []string
	args []string
}

type fakeExec struct {
	calls []call
	run   func(c call) Result
}

func (f *fakeExec) Run(ctx context.Context, dir string, env []string, name string, args ...string) Result {
	c := call{name: filepath.Base(name), dir: dir, env: env, args: append([]string(nil), args...)}
	f.calls = append(f.calls, c)
	res := f.run(c)
	if c.name == "golangci-lint" {
		for _, a := range c.args {
			if path, ok := strings.CutPrefix(a, "--output.json.path="); ok {
				// Simulate golangci-lint writing its JSON document to the isolated file.
				_ = os.WriteFile(path, res.Stdout, 0o600)
				res.Stdout = nil
			}
		}
	}
	return res
}

func (f *fakeExec) last(tool string) *call {
	for i := len(f.calls) - 1; i >= 0; i-- {
		if f.calls[i].name == tool {
			return &f.calls[i]
		}
	}
	return nil
}

func gitCmd(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(context.Background(), "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=t@t",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=t@t",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func dummyBin(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "archcheck")
	write(t, p, "#!/bin/sh\n")
	if err := os.Chmod(p, 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestParseAndResolveTags(t *testing.T) {
	if got := ParseTags("a, b a"); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatalf("ParseTags = %v", got)
	}
	env := []string{"KIT_GO_TAGS=envtag", "GOFLAGS=-mod=mod -tags=goflag"}
	if got := ResolveTags("flagtag, other", env); !reflect.DeepEqual(got, []string{"flagtag", "other"}) {
		t.Fatalf("flag tags = %v", got)
	}
	if got := ResolveTags("", env); !reflect.DeepEqual(got, []string{"envtag"}) {
		t.Fatalf("env tags = %v", got)
	}
	if got := ResolveTags("", []string{"GOFLAGS=-mod=mod -tags=goflag,extra"}); !reflect.DeepEqual(got, []string{"goflag", "extra"}) {
		t.Fatalf("goflags tags = %v", got)
	}
	if got := ResolveTags("", []string{"GOFLAGS=-tags 'a b'"}); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatalf("goflags space tags = %v", got)
	}
	merged := EnvWithGOFLAGSTags([]string{"PATH=/bin", "GOFLAGS=-mod=mod -tags=old"}, []string{"integration"})
	if got := envValue(merged, "GOFLAGS"); got != "-mod=mod -tags=integration" {
		t.Fatalf("merged GOFLAGS = %q", got)
	}
	if len(merged) != 2 {
		t.Fatalf("env duplicate keys: %v", merged)
	}
}

func TestBuildGolangciArgs(t *testing.T) {
	args := BuildGolangciArgs("/cfg.yml", true, []string{"a", "b"}, "abc123", true, "/tmp/out.json")
	want := []string{"run", "-c", "/cfg.yml", "--allow-parallel-runners", "--build-tags=a,b",
		"--fix=false", "--issues-exit-code=1", "--new=false", "--new-from-patch=", "--new-from-merge-base=",
		"--max-same-issues=0", "--max-issues-per-linter=0", "--uniq-by-line=false", "--show-stats=false",
		"--output.json.path=/tmp/out.json",
		"--output.text.path=/dev/null", "--output.tab.path=/dev/null", "--output.html.path=/dev/null",
		"--output.checkstyle.path=/dev/null", "--output.code-climate.path=/dev/null", "--output.junit-xml.path=/dev/null",
		"--output.teamcity.path=/dev/null", "--output.sarif.path=/dev/null",
		"--new-from-rev=abc123", "--whole-files", "./..."}
	if !reflect.DeepEqual(args, want) {
		t.Fatalf("args = %v\nwant %v", args, want)
	}
	args = BuildGolangciArgs("/cfg.yml", false, nil, "", false, "/tmp/out.json")
	want = []string{"run", "-c", "/cfg.yml",
		"--fix=false", "--issues-exit-code=1", "--new=false", "--new-from-patch=", "--new-from-merge-base=",
		"--max-same-issues=0", "--max-issues-per-linter=0", "--uniq-by-line=false", "--show-stats=false",
		"--output.json.path=/tmp/out.json",
		"--output.text.path=/dev/null", "--output.tab.path=/dev/null", "--output.html.path=/dev/null",
		"--output.checkstyle.path=/dev/null", "--output.code-climate.path=/dev/null", "--output.junit-xml.path=/dev/null",
		"--output.teamcity.path=/dev/null", "--output.sarif.path=/dev/null",
		"--new-from-rev=",
		"./..."}
	if !reflect.DeepEqual(args, want) {
		t.Fatalf("args = %v\nwant %v", args, want)
	}
	p := &prepared{env: []string{"PATH=/bin", "GIT_OPTIONAL_LOCKS=1"}}
	benv := p.baseEnv()
	if got := envValue(benv, "GIT_OPTIONAL_LOCKS"); got != "0" {
		t.Fatalf("baseEnv GIT_OPTIONAL_LOCKS = %q, want 0", got)
	}
	if got := envValue(benv, "GIT_CONFIG_COUNT"); got != "1" {
		t.Fatalf("baseEnv GIT_CONFIG_COUNT = %q, want 1", got)
	}
	if got := envValue(benv, "GIT_CONFIG_KEY_0"); got != "diff.autoRefreshIndex" {
		t.Fatalf("baseEnv GIT_CONFIG_KEY_0 = %q, want diff.autoRefreshIndex", got)
	}
	if got := envValue(benv, "GIT_CONFIG_VALUE_0"); got != "false" {
		t.Fatalf("baseEnv GIT_CONFIG_VALUE_0 = %q, want false", got)
	}
	if got := BuildGoVetArgs([]string{"a", "b"}); !reflect.DeepEqual(got, []string{"vet", "-tags=a,b", "./..."}) {
		t.Fatalf("go vet args = %v", got)
	}
	if got := BuildGoTestArgs([]string{"a"}, "TestArch"); !reflect.DeepEqual(got, []string{"test", "-tags=a", "-run", "TestArch", "./..."}) {
		t.Fatalf("go test args = %v", got)
	}
	if got := BuildGoVetArgs(nil); !reflect.DeepEqual(got, []string{"vet", "./..."}) {
		t.Fatalf("go vet args no tags = %v", got)
	}
}

func TestAuditWithFakeTools(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "go.mod"), "module example.com/m\n\ngo 1.26.0\n")
	write(t, filepath.Join(dir, ".golangci.yml"), "version: \"2\"\n")
	write(t, filepath.Join(dir, "archcheck.yaml"), `version: 1
ctorbypass:
  enabled: true
  severity: advisory
`)
	write(t, filepath.Join(dir, "internal", "x.go"), "package internal\n")
	bin := dummyBin(t)
	fe := &fakeExec{run: func(c call) Result {
		switch c.name {
		case "golangci-lint":
			return Result{ExitCode: 1, Stdout: []byte(`{"Issues":[
				{"FromLinter":"errcheck","Text":"unchecked","Pos":{"Filename":"internal/x.go","Line":7,"Column":9}},
				{"FromLinter":"revive","Text":"columnless","Pos":{"Filename":"internal/x_test.go","Line":4,"Column":1}}
			]}`)}
		case "archcheck":
			archJSON := fmt.Sprintf(`{"example.com/m/internal":{"ctorbypass":[{"posn":%q,"message":"[ARCH001] ctorbypass: bypass"},{"posn":%q,"message":"[ARCH002] [advisory] crossconv: conv"}]}}`,
				filepath.Join(dir, "internal", "x.go")+":5:2", filepath.Join(dir, "internal", "x.go")+":6:1")
			return Result{ExitCode: 0, Stdout: []byte(archJSON)}
		}
		return Result{ExitCode: 1, Err: os.ErrNotExist}
	}}
	opts := Options{
		Dir: dir, Config: filepath.Join(dir, ".golangci.yml"),
		ArchcheckConfig: filepath.Join(dir, "archcheck.yaml"), ArchcheckBin: bin,
		Tags: "integration", AllowParallelRunners: true, ReportOnly: true,
		RuleSeverity: []string{"ARCH002=off", "revive=audit"}, Format: "text",
		Env: []string{"PATH=/bin", "HOME=/tmp"}, Exec: fe,
	}
	out, code, err := Audit(opts)
	if err != nil || code != 0 {
		t.Fatalf("audit code=%d err=%v\n%s", code, err, out)
	}
	for _, want := range []string{
		"golangci-lint: 2 findings (exit 1)",
		"archcheck: 1 findings (exit 0)",
		"BLOCKING (1):", "ADVISORY (1):", "AUDIT (1):",
		"(errcheck)", "[ARCH001]", "build tags: integration",
		"audit summary: golangci-lint=2 archcheck=1 blocking=1 advisory=1 audit=1",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("audit output missing %q:\n%s", want, out)
		}
	}
	gl := fe.last("golangci-lint")
	if gl == nil || !strings.Contains(strings.Join(gl.args, " "), "--build-tags=integration") || !strings.Contains(strings.Join(gl.args, " "), "--allow-parallel-runners") {
		t.Fatalf("golangci args: %+v", gl)
	}
	ac := fe.last("archcheck")
	if ac == nil || !strings.Contains(envValue(ac.env, "GOFLAGS"), "-tags=integration") {
		t.Fatalf("archcheck GOFLAGS missing tags: %+v", ac)
	}
	// JSON output and non-report-only exit code.
	opts.ReportOnly = false
	opts.Format = "json"
	out, code, err = Audit(opts)
	if err != nil || code != 1 {
		t.Fatalf("audit non-report-only code=%d err=%v", code, err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(out), &decoded); err != nil {
		t.Fatalf("invalid audit json: %v\n%s", err, out)
	}
	if decoded["command"] != "audit" {
		t.Fatalf("command field: %v", decoded["command"])
	}
}

func TestCheckChangesHunkFilteringAndUntracked(t *testing.T) {
	repo := t.TempDir()
	gitCmd(t, repo, "init", "-q", ".")
	write(t, filepath.Join(repo, "go.mod"), "module example.com/m\n\ngo 1.26.0\n")
	write(t, filepath.Join(repo, ".golangci.yml"), "version: \"2\"\n")
	write(t, filepath.Join(repo, "archcheck.yaml"), "version: 1\n")
	write(t, filepath.Join(repo, "app.go"), "package m\n\nfunc Legacy() {\n\tlegacy()\n}\n\nfunc Keep() int {\n\treturn 1\n}\n")
	gitCmd(t, repo, "add", "-A")
	gitCmd(t, repo, "commit", "-qm", "base")
	base := gitCmd(t, repo, "rev-parse", "HEAD")
	// Add a new line at line 10 and leave the legacy finding at line 4.
	write(t, filepath.Join(repo, "app.go"), "package m\n\nfunc Legacy() {\n\tlegacy()\n}\n\nfunc Keep() int {\n\treturn 1\n}\n\nfunc Added() {\n\tbad()\n}\n")
	write(t, filepath.Join(repo, "new.go"), "package m\n\nfunc Untracked() {\n\tnope()\n}\n")
	bin := dummyBin(t)
	fe := &fakeExec{run: func(c call) Result {
		switch c.name {
		case "golangci-lint":
			return Result{ExitCode: 1, Stdout: []byte(`{"Issues":[
				{"FromLinter":"errcheck","Text":"legacy","Pos":{"Filename":"app.go","Line":4,"Column":2}},
				{"FromLinter":"errcheck","Text":"added","Pos":{"Filename":"app.go","Line":12,"Column":2}},
				{"FromLinter":"errcheck","Text":"untracked","Pos":{"Filename":"new.go","Line":4,"Column":2}}
			]}`)}
		case "archcheck":
			archJSON := fmt.Sprintf(`{"example.com/m":{"ctorbypass":[{"posn":%q,"message":"[ARCH001] ctorbypass: old"},{"posn":%q,"message":"[ARCH001] ctorbypass: fresh"}]}}`,
				filepath.Join(repo, "app.go")+":3:1", filepath.Join(repo, "app.go")+":11:1")
			return Result{ExitCode: 0, Stdout: []byte(archJSON)}
		}
		return Result{ExitCode: 1, Err: os.ErrNotExist}
	}}
	opts := Options{
		Dir: repo, Base: base, Config: filepath.Join(repo, ".golangci.yml"),
		ArchcheckConfig: filepath.Join(repo, "archcheck.yaml"), ArchcheckBin: bin,
		AllowParallelRunners: true, Format: "json", Exec: fe,
	}
	out, code, err := Diff(opts)
	if err != nil || code != 1 {
		t.Fatalf("check-changes code=%d err=%v\n%s", code, err, out)
	}
	var rep struct {
		Modules  []string
		Tags     []string
		Findings []struct {
			Rule, Tool, File, Severity, Message string
			Line                                int
		}
	}
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("bad json: %v\n%s", err, out)
	}
	if len(rep.Findings) != 3 {
		t.Fatalf("want 3 findings (added, untracked, fresh ARCH), got %d: %+v", len(rep.Findings), rep.Findings)
	}
	msgs := map[string]bool{}
	for _, f := range rep.Findings {
		msgs[f.Message] = true
		if f.File == "app.go" && f.Line == 4 {
			t.Errorf("legacy line leaked: %+v", f)
		}
	}
	for _, want := range []string{"added", "untracked", "ctorbypass: fresh"} {
		if !msgs[want] {
			t.Errorf("missing finding %q in %+v", want, rep.Findings)
		}
	}
	// whole-files includes the legacy line.
	opts.WholeFiles = true
	out, _, err = Diff(opts)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "legacy") {
		t.Fatalf("whole-files should include legacy finding:\n%s", out)
	}
	// Severity override: errcheck off -> only arch remains blocking; ARCH001 advisory -> exit 0 unless fail-on-advisory.
	opts.WholeFiles = false
	opts.Format = "text"
	opts.RuleSeverity = []string{"errcheck=off", "ARCH001=advisory"}
	out, code, err = Diff(opts)
	if err != nil || code != 0 {
		t.Fatalf("advisory override code=%d err=%v\n%s", code, err, out)
	}
	if !strings.Contains(out, "ADVISORY") || strings.Contains(out, "(errcheck)") {
		t.Fatalf("unexpected advisory output:\n%s", out)
	}
	opts.FailOnAdvisory = true
	_, code, err = Diff(opts)
	if err != nil || code != 1 {
		t.Fatalf("fail-on-advisory code=%d err=%v", code, err)
	}
}

func TestCheckChangesPureRenameAndBaselineError(t *testing.T) {
	repo := t.TempDir()
	gitCmd(t, repo, "init", "-q", ".")
	write(t, filepath.Join(repo, "go.mod"), "module example.com/m\n\ngo 1.26.0\n")
	write(t, filepath.Join(repo, ".golangci.yml"), "version: \"2\"\n")
	write(t, filepath.Join(repo, "app.go"), "package m\n\nfunc A() {}\n")
	gitCmd(t, repo, "add", "-A")
	gitCmd(t, repo, "commit", "-qm", "base")
	base := gitCmd(t, repo, "rev-parse", "HEAD")
	gitCmd(t, repo, "mv", "app.go", "renamed.go")
	fe := &fakeExec{run: func(c call) Result {
		if c.name == "golangci-lint" {
			return Result{ExitCode: 1, Stdout: []byte(`{"Issues":[{"FromLinter":"errcheck","Text":"x","Pos":{"Filename":"renamed.go","Line":3,"Column":1}}]}`)}
		}
		return Result{ExitCode: 1, Err: os.ErrNotExist}
	}}
	opts := Options{Dir: repo, Base: base, Config: filepath.Join(repo, ".golangci.yml"), AllowParallelRunners: true, Format: "text", Exec: fe}
	out, code, err := Diff(opts)
	if err != nil || code != 0 {
		t.Fatalf("pure rename code=%d err=%v\n%s", code, err, out)
	}
	if strings.Contains(out, "BLOCKING") {
		t.Fatalf("pure rename must not report findings:\n%s", out)
	}
	// Missing baseline fails closed with exit 2.
	opts.Base = "no-such-ref"
	_, code, err = Diff(opts)
	if code != 2 || err == nil || !strings.Contains(err.Error(), "base revision") {
		t.Fatalf("missing base code=%d err=%v", code, err)
	}
}

func TestCheckArchitectureAndTags(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "go.mod"), "module example.com/m\n\ngo 1.26.0\n")
	write(t, filepath.Join(dir, "archcheck.yaml"), "version: 1\n")
	write(t, filepath.Join(dir, "arch_dep_test.go"), "package m\n\nimport \"testing\"\n\nfunc TestPackageDependencies(t *testing.T) {}\n")
	bin := dummyBin(t)
	fe := &fakeExec{run: func(c call) Result {
		if c.name == "archcheck" {
			archJSON := fmt.Sprintf(`{"example.com/m":{"domainboundary":[{"posn":%q,"message":"[ARCH004] domainboundary (no-infra): bad"}]}}`, filepath.Join(dir, "x.go")+":2:1")
			return Result{ExitCode: 0, Stdout: []byte(archJSON)}
		}
		if c.name == "go" {
			return Result{ExitCode: 0}
		}
		return Result{ExitCode: 1, Err: os.ErrNotExist}
	}}
	opts := Options{
		Dir: dir, ArchcheckConfig: filepath.Join(dir, "archcheck.yaml"), ArchcheckBin: bin,
		Tags: "integration", Format: "text", Exec: fe,
		Env: []string{"GOFLAGS=-mod=mod"},
	}
	out, code, err := CheckArchitecture(opts)
	if err != nil || code != 1 {
		t.Fatalf("check-architecture code=%d err=%v\n%s", code, err, out)
	}
	if !strings.Contains(out, "[ARCH004:no-infra]") || !strings.Contains(out, "build tags: integration") {
		t.Fatalf("unexpected output:\n%s", out)
	}
	goCall := fe.last("go")
	if goCall == nil || strings.Contains(strings.Join(goCall.args, " "), "-tags=integration") {
		t.Fatalf("go test should run without analysis tags by default: %+v", goCall)
	}
	if !strings.Contains(envValue(goCall.env, "GOFLAGS"), "-mod=mod") {
		t.Fatalf("go test GOFLAGS must preserve -mod=mod: %q", envValue(goCall.env, "GOFLAGS"))
	}
	ac := fe.last("archcheck")
	if ac == nil || !strings.Contains(envValue(ac.env, "GOFLAGS"), "-tags=integration") {
		t.Fatalf("archcheck GOFLAGS: %+v", ac)
	}
	// Advisory override exits 0; go test failure exits 1.
	fe.run = func(c call) Result {
		if c.name == "archcheck" {
			archJSON := fmt.Sprintf(`{"example.com/m":{"domainboundary":[{"posn":%q,"message":"[ARCH004] domainboundary (no-infra): bad"}]}}`, filepath.Join(dir, "x.go")+":2:1")
			return Result{ExitCode: 0, Stdout: []byte(archJSON)}
		}
		return Result{ExitCode: 1, Stdout: []byte("--- FAIL: TestPackageDependencies\n")}
	}
	opts.RuleSeverity = []string{"ARCH004:no-infra=advisory"}
	out, code, err = CheckArchitecture(opts)
	if err != nil || code != 1 {
		t.Fatalf("go test failure should exit 1: code=%d err=%v\n%s", code, err, out)
	}
	if !strings.Contains(out, "arch-test") || !strings.Contains(out, "architecture tests failed") {
		t.Fatalf("missing arch test finding:\n%s", out)
	}
}

func TestCheckChangesNestedModulePathNormalization(t *testing.T) {
	repo := t.TempDir()
	gitCmd(t, repo, "init", "-q", ".")
	mod := filepath.Join(repo, "cmd", "app")
	write(t, filepath.Join(mod, "go.mod"), "module example.com/app\n\ngo 1.26.0\n")
	write(t, filepath.Join(mod, ".golangci.yml"), "version: \"2\"\n")
	write(t, filepath.Join(mod, "main.go"), "package main\n\nfunc main() {}\n")
	gitCmd(t, repo, "add", "-A")
	gitCmd(t, repo, "commit", "-qm", "base")
	base := gitCmd(t, repo, "rev-parse", "HEAD")
	write(t, filepath.Join(mod, "bad.go"), "package main\n\nfunc bad() {}\n")
	fe := &fakeExec{run: func(c call) Result {
		return Result{ExitCode: 1, Stdout: []byte(`{"Issues":[{"FromLinter":"errcheck","Text":"oops","Pos":{"Filename":"bad.go","Line":3,"Column":1}}]}`)}
	}}
	opts := Options{
		Dir: mod, Base: base, Config: filepath.Join(mod, ".golangci.yml"),
		AllowParallelRunners: true, Format: "json", Exec: fe,
		// Config named relative under nested module is reported module-relative.
	}
	out, code, err := Diff(opts)
	if err != nil || code != 1 {
		t.Fatalf("nested module code=%d err=%v\n%s", code, err, out)
	}
	var rep struct {
		Modules  []string
		Findings []struct{ File, Module, Package string }
	}
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatal(err)
	}
	if len(rep.Findings) != 1 || rep.Findings[0].File != "bad.go" || rep.Findings[0].Module != "." {
		t.Fatalf("nested normalization: %+v", rep)
	}
}

func TestMultimoduleAuditAndConfigErrors(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "go.mod"), "module example.com/root\n\ngo 1.26.0\n")
	write(t, filepath.Join(root, ".golangci.yml"), "version: \"2\"\n")
	write(t, filepath.Join(root, "cmd", "tool", "go.mod"), "module example.com/tool\n\ngo 1.26.0\n")
	write(t, filepath.Join(root, "cmd", "tool", "main.go"), "package main\n")
	nestedDir, err := filepath.EvalSymlinks(filepath.Join(root, "cmd", "tool"))
	if err != nil {
		t.Fatal(err)
	}
	fe := &fakeExec{run: func(c call) Result {
		if c.dir == nestedDir {
			return Result{ExitCode: 1, Stdout: []byte(`{"Issues":[{"FromLinter":"errcheck","Text":"nested","Pos":{"Filename":"main.go","Line":1,"Column":1}}]}`)}
		}
		return Result{ExitCode: 0, Stdout: []byte(`{"Issues":[]}`)}
	}}
	opts := Options{
		Dir: root, Config: filepath.Join(root, ".golangci.yml"),
		AllowParallelRunners: true, ReportOnly: true, Format: "json", Exec: fe,
	}
	out, code, err := Audit(opts)
	if err != nil || code != 0 {
		t.Fatalf("multi audit code=%d err=%v\n%s", code, err, out)
	}
	var rep struct {
		Modules  []string
		Findings []struct{ File, Module, Package string }
	}
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(rep.Modules, []string{".", "cmd/tool"}) {
		t.Fatalf("modules = %v", rep.Modules)
	}
	if len(rep.Findings) != 1 || rep.Findings[0].Module != "cmd/tool" || rep.Findings[0].File != "cmd/tool/main.go" {
		t.Fatalf("multi findings = %+v", rep.Findings)
	}
	// Invalid format / severity config -> exit 2.
	_, code, err = Audit(Options{Dir: root, Format: "xml", Exec: fe})
	if code != 2 || err == nil {
		t.Fatalf("bad format code=%d err=%v", code, err)
	}
	badSev := filepath.Join(root, "sev.yaml")
	write(t, badSev, "version: 1\nrules:\n  errcheck: nope\n")
	_, code, err = Audit(Options{Dir: root, SeverityConfig: badSev, Format: "text", Exec: fe})
	if code != 2 || err == nil || !strings.Contains(err.Error(), "severity") {
		t.Fatalf("bad severity code=%d err=%v", code, err)
	}
	// No local .golangci.yml and no kitRoot: the embedded profile resolves
	// (fallback, not exit 2).
	noCfg := t.TempDir()
	write(t, filepath.Join(noCfg, "go.mod"), "module example.com/nocfg\n\ngo 1.26.0\n")
	out, code, err = Audit(Options{Dir: noCfg, Profile: "strict", Format: "text", Exec: fe})
	if code != 0 || err != nil {
		t.Fatalf("embedded profile fallback code=%d err=%v\n%s", code, err, out)
	}
	// Unknown profiles still fail validation with exit 2.
	_, code, err = Audit(Options{Dir: noCfg, Profile: "bogus", Format: "text", Exec: fe})
	if code != 2 || err == nil {
		t.Fatalf("bad profile code=%d err=%v", code, err)
	}
}

func TestStrictJSONFailuresExit2BeforeReportOnly(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "go.mod"), "module example.com/m\n\ngo 1.26.0\n")
	write(t, filepath.Join(dir, ".golangci.yml"), "version: \"2\"\n")
	write(t, filepath.Join(dir, "x.go"), "package m\n")
	cfg := filepath.Join(dir, ".golangci.yml")
	cases := []struct {
		name string
		res  Result
	}{
		{"truncated", Result{ExitCode: 1, Stdout: []byte(`{"Issues":[{"FromLinter":"errcheck"`)}},
		{"empty object", Result{ExitCode: 0, Stdout: []byte(`{}`)}},
		{"trailing garbage", Result{ExitCode: 0, Stdout: []byte(`{"Issues":[]} trailing`)}},
		{"mixed valid and invalid", Result{ExitCode: 1, Stdout: []byte(`{"Issues":[{"FromLinter":"errcheck","Text":"ok","Pos":{"Filename":"x.go","Line":1,"Column":1}},{"FromLinter":"","Text":"bad","Pos":{"Filename":"x.go","Line":1,"Column":1}}]}`)}},
		{"report error", Result{ExitCode: 0, Stdout: []byte(`{"Issues":[],"Report":{"Error":"leveldb: timeout"}}`)}},
		{"typecheck", Result{ExitCode: 1, Stdout: []byte(`{"Issues":[{"FromLinter":"typecheck","Text":"undefined: Missing","Pos":{"Filename":"x.go","Line":1,"Column":1}}]}`)}},
		{"typecheck exit0", Result{ExitCode: 0, Stdout: []byte(`{"Issues":[{"FromLinter":"typecheck","Text":"undefined: Missing","Pos":{"Filename":"x.go","Line":1,"Column":1}}]}`)}},
		{"exit0 with issues", Result{ExitCode: 0, Stdout: []byte(`{"Issues":[{"FromLinter":"errcheck","Text":"x","Pos":{"Filename":"x.go","Line":1,"Column":1}}]}`)}},
		{"exit1 with no issues", Result{ExitCode: 1, Stdout: []byte(`{"Issues":[]}`)}},
		{"empty output exit1", Result{ExitCode: 1}},
		{"tool exit3", Result{ExitCode: 3, Stdout: []byte(`{"Issues":[]}`)}},
		{"exec error", Result{ExitCode: -1, Err: os.ErrNotExist}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fe := &fakeExec{run: func(c call) Result { return tc.res }}
			opts := Options{Dir: dir, Config: cfg, ReportOnly: true, Format: "text", Exec: fe}
			_, code, err := Audit(opts)
			if code != 2 || err == nil {
				t.Fatalf("audit code=%d err=%v want exit 2", code, err)
			}
		})
	}
}

func TestTypecheckFailsBeforeFilteringAndOverrides(t *testing.T) {
	repo := t.TempDir()
	gitCmd(t, repo, "init", "-q", ".")
	write(t, filepath.Join(repo, "go.mod"), "module example.com/m\n\ngo 1.26.0\n")
	write(t, filepath.Join(repo, ".golangci.yml"), "version: \"2\"\n")
	write(t, filepath.Join(repo, "app.go"), "package m\n\nfunc A() {}\n")
	gitCmd(t, repo, "add", "-A")
	gitCmd(t, repo, "commit", "-qm", "base")
	base := gitCmd(t, repo, "rev-parse", "HEAD")
	write(t, filepath.Join(repo, "app.go"), "package m\n\nfunc A() { Missing() }\n")
	fe := &fakeExec{run: func(c call) Result {
		if c.name == "golangci-lint" {
			// typecheck often anchors the diagnostic at line 1, outside changed lines.
			return Result{ExitCode: 1, Stdout: []byte(`{"Issues":[{"FromLinter":"typecheck","Text":"# example.com/m\n./app.go:3:13: undefined: Missing","Pos":{"Filename":"app.go","Line":1,"Column":1}}]}`)}
		}
		return Result{ExitCode: 1, Err: os.ErrNotExist}
	}}
	opts := Options{
		Dir: repo, Base: base, Config: filepath.Join(repo, ".golangci.yml"),
		RuleSeverity: []string{"typecheck=off"}, Format: "text", Exec: fe,
	}
	_, code, err := Diff(opts)
	if code != 2 || err == nil || !strings.Contains(err.Error(), "typecheck") {
		t.Fatalf("check-changes typecheck code=%d err=%v", code, err)
	}
	if fe.last("archcheck") != nil {
		t.Fatalf("archcheck should not run without archcheck config")
	}
	// Same typecheck error must also fail Audit --report-only, even with severity off.
	opts2 := Options{
		Dir: repo, Config: filepath.Join(repo, ".golangci.yml"), ReportOnly: true,
		RuleSeverity: []string{"typecheck=off"}, Format: "text", Exec: fe,
	}
	_, code, err = Audit(opts2)
	if code != 2 || err == nil || !strings.Contains(err.Error(), "typecheck") {
		t.Fatalf("audit report-only typecheck code=%d err=%v", code, err)
	}
}

func TestArchcheckStrictErrorsExit2(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "go.mod"), "module example.com/m\n\ngo 1.26.0\n")
	write(t, filepath.Join(dir, ".golangci.yml"), "version: \"2\"\n")
	write(t, filepath.Join(dir, "archcheck.yaml"), "version: 1\n")
	write(t, filepath.Join(dir, "x.go"), "package m\n")
	cfg := filepath.Join(dir, ".golangci.yml")
	aconfig := filepath.Join(dir, "archcheck.yaml")
	bin := dummyBin(t)
	cases := []struct {
		name string
		res  Result
	}{
		{"error object exit0", Result{ExitCode: 0, Stdout: []byte(`{"example.com/m":{"ctorbypass":{"error":"analysis skipped due to errors in package"}}}`)}},
		{"error object exit1", Result{ExitCode: 1, Stdout: []byte(`{"example.com/m":{"ctorbypass":{"error":"analysis skipped due to errors in package"}}}`)}},
		{"text mode exit3", Result{ExitCode: 3, Stderr: []byte("x.go:1:1: [ARCH001] ctorbypass: bad\n")}},
		{"malformed JSON", Result{ExitCode: 0, Stdout: []byte(`{"example.com/m":`)}},
		{"trailing garbage", Result{ExitCode: 0, Stdout: []byte(`{} trailing`)}},
		{"empty output", Result{ExitCode: 0}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fe := &fakeExec{run: func(c call) Result {
				switch c.name {
				case "golangci-lint":
					return Result{ExitCode: 0, Stdout: []byte(`{"Issues":[]}`)}
				case "archcheck":
					return tc.res
				}
				return Result{ExitCode: 1, Err: os.ErrNotExist}
			}}
			opts := Options{
				Dir: dir, Config: cfg, ArchcheckConfig: aconfig, ArchcheckBin: bin,
				ReportOnly: true, Format: "text", Exec: fe,
			}
			_, code, err := Audit(opts)
			if code != 2 || err == nil {
				t.Fatalf("audit code=%d err=%v want exit 2", code, err)
			}
			archOpts := Options{
				Dir: dir, ArchcheckConfig: aconfig, ArchcheckBin: bin,
				Format: "text", Exec: fe,
			}
			_, code, err = CheckArchitecture(archOpts)
			if code != 2 || err == nil {
				t.Fatalf("check-architecture code=%d err=%v want exit 2", code, err)
			}
			if fe.last("go") != nil {
				t.Fatalf("go test should not run after archcheck error")
			}
		})
	}
}

func TestCheckChangesDeletedFileRunsModuleAndFailsOnBrokenImport(t *testing.T) {
	repo := t.TempDir()
	gitCmd(t, repo, "init", "-q", ".")
	write(t, filepath.Join(repo, "go.mod"), "module example.com/m\n\ngo 1.26.0\n")
	write(t, filepath.Join(repo, ".golangci.yml"), "version: \"2\"\n")
	write(t, filepath.Join(repo, "keep.go"), "package m\n\nfunc Use() { F() }\n")
	write(t, filepath.Join(repo, "dead.go"), "package m\n\nfunc F() {}\n")
	gitCmd(t, repo, "add", "-A")
	gitCmd(t, repo, "commit", "-qm", "base")
	base := gitCmd(t, repo, "rev-parse", "HEAD")
	gitCmd(t, repo, "rm", "-q", "dead.go")
	fe := &fakeExec{run: func(c call) Result {
		if c.name == "golangci-lint" {
			return Result{ExitCode: 1, Stdout: []byte(`{"Issues":[{"FromLinter":"errcheck","Text":"ghost","Pos":{"Filename":"dead.go","Line":1,"Column":1}}]}`)}
		}
		return Result{ExitCode: 1, Err: os.ErrNotExist}
	}}
	opts := Options{
		Dir: repo, Base: base, Config: filepath.Join(repo, ".golangci.yml"),
		AllowParallelRunners: true, Format: "json", Exec: fe,
	}
	out, code, err := Diff(opts)
	if err != nil || code != 0 {
		t.Fatalf("clean deletion code=%d err=%v\n%s", code, err, out)
	}
	if fe.last("golangci-lint") == nil {
		t.Fatal("deleted .go file must still run the owning module")
	}
	if strings.Contains(out, "nothing to check") || strings.Contains(out, "ghost") {
		t.Fatalf("deleted file deletion result wrong:\n%s", out)
	}
	fe.run = func(c call) Result {
		if c.name == "golangci-lint" {
			return Result{ExitCode: 1, Stdout: []byte(`{"Issues":[{"FromLinter":"typecheck","Text":"./keep.go:3:13: undefined: F","Pos":{"Filename":"keep.go","Line":3,"Column":13}}]}`)}
		}
		return Result{ExitCode: 1, Err: os.ErrNotExist}
	}
	opts.Format = "text"
	_, code, err = Diff(opts)
	if code != 2 || err == nil || !strings.Contains(err.Error(), "typecheck") {
		t.Fatalf("broken deletion code=%d err=%v want exit 2 typecheck", code, err)
	}
}

func TestCheckChangesDeletedNestedModuleDoesNotCrash(t *testing.T) {
	repo := t.TempDir()
	gitCmd(t, repo, "init", "-q", ".")
	write(t, filepath.Join(repo, "go.mod"), "module example.com/root\n\ngo 1.26.0\n")
	write(t, filepath.Join(repo, ".golangci.yml"), "version: \"2\"\n")
	write(t, filepath.Join(repo, "app.go"), "package root\n")
	write(t, filepath.Join(repo, "sub", "go.mod"), "module example.com/sub\n\ngo 1.26.0\n")
	write(t, filepath.Join(repo, "sub", "x.go"), "package sub\n")
	gitCmd(t, repo, "add", "-A")
	gitCmd(t, repo, "commit", "-qm", "base")
	base := gitCmd(t, repo, "rev-parse", "HEAD")
	gitCmd(t, repo, "rm", "-r", "-q", "sub")
	fe := &fakeExec{run: func(c call) Result {
		if c.name == "golangci-lint" {
			return Result{ExitCode: 0, Stdout: []byte(`{"Issues":[]}`)}
		}
		return Result{ExitCode: 1, Err: os.ErrNotExist}
	}}
	opts := Options{
		Dir: repo, Base: base, Config: filepath.Join(repo, ".golangci.yml"),
		AllowParallelRunners: true, Format: "text", Exec: fe,
	}
	out, code, err := Diff(opts)
	if err != nil || code != 0 {
		t.Fatalf("deleted nested module code=%d err=%v\n%s", code, err, out)
	}
	if fe.last("golangci-lint") == nil {
		t.Fatal("remaining root module should still run")
	}
	if strings.Contains(out, "nothing to check") {
		t.Fatalf("deleted nested module must not short-circuit:\n%s", out)
	}
}

func TestCheckChangesGoModTriggersOwningModule(t *testing.T) {
	repo := t.TempDir()
	gitCmd(t, repo, "init", "-q", ".")
	write(t, filepath.Join(repo, "go.mod"), "module example.com/root\n\ngo 1.26.0\n")
	write(t, filepath.Join(repo, ".golangci.yml"), "version: \"2\"\n")
	write(t, filepath.Join(repo, "app.go"), "package root\n\nfunc A() {}\n")
	nested := filepath.Join(repo, "cmd", "tool")
	write(t, filepath.Join(nested, "go.mod"), "module example.com/tool\n\ngo 1.26.0\n")
	write(t, filepath.Join(nested, "main.go"), "package main\n\nfunc main() {}\n")
	gitCmd(t, repo, "add", "-A")
	gitCmd(t, repo, "commit", "-qm", "base")
	base := gitCmd(t, repo, "rev-parse", "HEAD")
	write(t, filepath.Join(nested, "go.mod"), "module example.com/tool\n\ngo 1.26.0\n// touch\n")
	fe := &fakeExec{run: func(c call) Result {
		if c.name == "golangci-lint" {
			return Result{ExitCode: 1, Stdout: []byte(`{"Issues":[
				{"FromLinter":"errcheck","Text":"old-root","Pos":{"Filename":"app.go","Line":1,"Column":1}},
				{"FromLinter":"errcheck","Text":"old-nested","Pos":{"Filename":"main.go","Line":1,"Column":1}}
			]}`)}
		}
		return Result{ExitCode: 1, Err: os.ErrNotExist}
	}}
	opts := Options{
		Dir: repo, Base: base, Config: filepath.Join(repo, ".golangci.yml"),
		AllowParallelRunners: true, Format: "text", Exec: fe,
	}
	out, code, err := Diff(opts)
	if err != nil || code != 0 {
		t.Fatalf("go.mod-only code=%d err=%v\n%s", code, err, out)
	}
	if strings.Contains(out, "nothing to check") || strings.Contains(out, "BLOCKING") {
		t.Fatalf("go.mod-only output wrong:\n%s", out)
	}
	var glCalls []call
	for _, c := range fe.calls {
		if c.name == "golangci-lint" {
			glCalls = append(glCalls, c)
		}
	}
	wantDir, err := filepath.EvalSymlinks(nested)
	if err != nil {
		t.Fatal(err)
	}
	if len(glCalls) != 1 || glCalls[0].dir != wantDir {
		t.Fatalf("go.mod change should run only owning nested module: %+v", glCalls)
	}
}

func TestCheckChangesGoWorkTriggersAllModules(t *testing.T) {
	repo := t.TempDir()
	gitCmd(t, repo, "init", "-q", ".")
	write(t, filepath.Join(repo, "go.mod"), "module example.com/root\n\ngo 1.26.0\n")
	write(t, filepath.Join(repo, ".golangci.yml"), "version: \"2\"\n")
	write(t, filepath.Join(repo, "app.go"), "package root\n")
	nested := filepath.Join(repo, "cmd", "tool")
	write(t, filepath.Join(nested, "go.mod"), "module example.com/tool\n\ngo 1.26.0\n")
	write(t, filepath.Join(nested, "main.go"), "package main\n")
	write(t, filepath.Join(repo, "go.work"), "go 1.26.0\n\nuse (\n\t.\n\t./cmd/tool\n)\n")
	gitCmd(t, repo, "add", "-A")
	gitCmd(t, repo, "commit", "-qm", "base")
	base := gitCmd(t, repo, "rev-parse", "HEAD")
	write(t, filepath.Join(repo, "go.work"), "go 1.26.0\n\nuse (\n\t.\n\t./cmd/tool\n)\n// touch\n")
	fe := &fakeExec{run: func(c call) Result {
		if c.name == "golangci-lint" {
			return Result{ExitCode: 0, Stdout: []byte(`{"Issues":[]}`)}
		}
		return Result{ExitCode: 1, Err: os.ErrNotExist}
	}}
	opts := Options{
		Dir: repo, Base: base, Config: filepath.Join(repo, ".golangci.yml"),
		AllowParallelRunners: true, Format: "text", Exec: fe,
	}
	out, code, err := Diff(opts)
	if err != nil || code != 0 {
		t.Fatalf("go.work-only code=%d err=%v\n%s", code, err, out)
	}
	if strings.Contains(out, "nothing to check") {
		t.Fatalf("go.work change must not short-circuit:\n%s", out)
	}
	dirs := map[string]bool{}
	for _, c := range fe.calls {
		if c.name == "golangci-lint" {
			dirs[c.dir] = true
		}
	}
	for _, d := range []string{repo, nested} {
		eval, err := filepath.EvalSymlinks(d)
		if err != nil {
			t.Fatal(err)
		}
		if !dirs[eval] {
			t.Fatalf("go.work change missed module %s; ran %v", eval, dirs)
		}
	}
	if len(dirs) != 2 {
		t.Fatalf("go.work change should run exactly 2 modules: %v", dirs)
	}
}

func TestCheckChangesStagedErrorUndoneInWorkingTree(t *testing.T) {
	repo := t.TempDir()
	gitCmd(t, repo, "init", "-q", ".")
	write(t, filepath.Join(repo, "go.mod"), "module example.com/m\n\ngo 1.26.0\n")
	write(t, filepath.Join(repo, ".golangci.yml"), "version: \"2\"\n")
	clean := "package m\n\nfunc A() {}\n"
	write(t, filepath.Join(repo, "app.go"), clean)
	gitCmd(t, repo, "add", "-A")
	gitCmd(t, repo, "commit", "-qm", "base")
	base := gitCmd(t, repo, "rev-parse", "HEAD")
	write(t, filepath.Join(repo, "app.go"), "package m\n\nfunc A() { Missing() }\n")
	gitCmd(t, repo, "add", "app.go")
	write(t, filepath.Join(repo, "app.go"), clean)
	fe := &fakeExec{run: func(c call) Result {
		if c.name == "golangci-lint" {
			return Result{ExitCode: 1, Stdout: []byte(`{"Issues":[{"FromLinter":"typecheck","Text":"undefined: Missing","Pos":{"Filename":"app.go","Line":3,"Column":1}}]}`)}
		}
		return Result{ExitCode: 1, Err: os.ErrNotExist}
	}}
	opts := Options{
		Dir: repo, Base: base, Config: filepath.Join(repo, ".golangci.yml"),
		AllowParallelRunners: true, Format: "text", Exec: fe,
	}
	out, code, err := Diff(opts)
	if err != nil || code != 0 {
		t.Fatalf("staged error undone in worktree code=%d err=%v\n%s", code, err, out)
	}
	if fe.last("golangci-lint") != nil {
		t.Fatal("working tree matches baseline; module should not run")
	}
	if !strings.Contains(out, "nothing to check") {
		t.Fatalf("expected nothing-to-check note:\n%s", out)
	}
}

func TestCheckChangesCrossDirRenameMatchesWholeFile(t *testing.T) {
	repo := t.TempDir()
	gitCmd(t, repo, "init", "-q", ".")
	write(t, filepath.Join(repo, "go.mod"), "module example.com/m\n\ngo 1.26.0\n")
	write(t, filepath.Join(repo, ".golangci.yml"), "version: \"2\"\n")
	write(t, filepath.Join(repo, "plain", "x.go"), "package plain\n\nfunc F() {}\n")
	gitCmd(t, repo, "add", "-A")
	gitCmd(t, repo, "commit", "-qm", "base")
	base := gitCmd(t, repo, "rev-parse", "HEAD")
	if err := os.MkdirAll(filepath.Join(repo, "domain"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitCmd(t, repo, "mv", "plain/x.go", "domain/x.go")
	fe := &fakeExec{run: func(c call) Result {
		if c.name == "golangci-lint" {
			return Result{ExitCode: 1, Stdout: []byte(`{"Issues":[{"FromLinter":"errcheck","Text":"moved","Pos":{"Filename":"domain/x.go","Line":1,"Column":1}}]}`)}
		}
		return Result{ExitCode: 1, Err: os.ErrNotExist}
	}}
	opts := Options{
		Dir: repo, Base: base, Config: filepath.Join(repo, ".golangci.yml"),
		AllowParallelRunners: true, Format: "text", Exec: fe,
	}
	out, code, err := Diff(opts)
	if err != nil || code != 1 || !strings.Contains(out, "moved") {
		t.Fatalf("cross-dir rename code=%d err=%v\n%s", code, err, out)
	}
}

func TestCheckChangesConfigRelativeFindingPath(t *testing.T) {
	parent := t.TempDir()
	repo := filepath.Join(parent, "mod")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(parent, "plain.golangci.yml")
	write(t, filepath.Join(repo, "go.mod"), "module example.com/m\n\ngo 1.26.0\n")
	write(t, cfg, "version: \"2\"\n")
	write(t, filepath.Join(repo, "a b.go"), "package m\n")
	gitCmd(t, repo, "init", "-q", ".")
	gitCmd(t, repo, "add", "-A")
	gitCmd(t, repo, "commit", "-qm", "base")
	base := gitCmd(t, repo, "rev-parse", "HEAD")
	write(t, filepath.Join(repo, "a b.go"), "package m\n\nfunc A() {}\n")
	fe := &fakeExec{run: func(c call) Result {
		if c.name == "golangci-lint" {
			return Result{ExitCode: 1, Stdout: []byte(`{"Issues":[{"FromLinter":"errcheck","Text":"relpath","Pos":{"Filename":"mod/a b.go","Line":3,"Column":1}}]}`)}
		}
		return Result{ExitCode: 1, Err: os.ErrNotExist}
	}}
	opts := Options{Dir: repo, Base: base, Config: cfg, AllowParallelRunners: true, Format: "text", Exec: fe}
	out, code, err := Diff(opts)
	if err != nil || code != 1 || !strings.Contains(out, "a b.go") || !strings.Contains(out, "relpath") {
		t.Fatalf("config-relative path code=%d err=%v\n%s", code, err, out)
	}
}

func TestCheckChangesNonRootDirExternalChangeReportsNothingToCheck(t *testing.T) {
	repo := t.TempDir()
	sub := filepath.Join(repo, "sub")
	other := filepath.Join(repo, "other")
	write(t, filepath.Join(sub, "go.mod"), "module example.com/sub\n\ngo 1.26.0\n")
	write(t, filepath.Join(sub, ".golangci.yml"), "version: \"2\"\n")
	write(t, filepath.Join(sub, "main.go"), "package main\n\nfunc main() {}\n")
	write(t, filepath.Join(other, "x.go"), "package other\n\nfunc X() int { return 1 }\n")
	gitCmd(t, repo, "init", "-q", ".")
	gitCmd(t, repo, "add", "-A")
	gitCmd(t, repo, "commit", "-qm", "base")
	base := gitCmd(t, repo, "rev-parse", "HEAD")

	// Modify only a Go file outside --dir sub.
	write(t, filepath.Join(other, "x.go"), "package other\n\nfunc X() int { return 2 }\n")
	fe := &fakeExec{run: func(c call) Result {
		t.Fatalf("unexpected tool run %s %v", c.name, c.args)
		return Result{ExitCode: 2}
	}}
	opts := Options{
		Dir: sub, Base: base, Config: filepath.Join(sub, ".golangci.yml"),
		AllowParallelRunners: true, Format: "text", Exec: fe,
	}
	out, code, err := Diff(opts)
	if err != nil || code != 0 {
		t.Fatalf("external change code=%d err=%v\n%s", code, err, out)
	}
	if !strings.Contains(out, "nothing to check") {
		t.Fatalf("expected nothing-to-check note for external change:\n%s", out)
	}

	// Mixed external + internal change must still run the module and omit the note.
	write(t, filepath.Join(sub, "main.go"), "package main\n\nfunc main() { _ = 1 }\n")
	ran := false
	fe.run = func(c call) Result {
		if c.name == "golangci-lint" {
			ran = true
			return Result{ExitCode: 0, Stdout: []byte(`{"Issues":[]}`)}
		}
		return Result{ExitCode: 1, Err: os.ErrNotExist}
	}
	out, code, err = Diff(opts)
	if err != nil || code != 0 {
		t.Fatalf("mixed change code=%d err=%v\n%s", code, err, out)
	}
	if !ran {
		t.Fatal("expected golangci-lint to run for internal change alongside external change")
	}
	if strings.Contains(out, "nothing to check") {
		t.Fatalf("unexpected nothing-to-check note for mixed change:\n%s", out)
	}
}

func TestCheckChangesAndAuditOrphanGoFileExits2(t *testing.T) {
	repo := t.TempDir()
	write(t, filepath.Join(repo, "sub", "go.mod"), "module example.com/sub\n\ngo 1.26.0\n")
	write(t, filepath.Join(repo, "sub", "main.go"), "package main\n\nfunc main() {}\n")
	write(t, filepath.Join(repo, ".golangci.yml"), "version: \"2\"\n")
	gitCmd(t, repo, "init", "-q", ".")
	gitCmd(t, repo, "add", "-A")
	gitCmd(t, repo, "commit", "-qm", "no root go.mod")
	base := gitCmd(t, repo, "rev-parse", "HEAD")

	// Add an orphan Go file at repo root outside sub/go.mod.
	write(t, filepath.Join(repo, "orphan.go"), "package root\n\nfunc Orphan() {}\n")
	fe := &fakeExec{run: func(c call) Result {
		t.Fatalf("unexpected tool run %s %v", c.name, c.args)
		return Result{ExitCode: 2}
	}}
	_, code, err := Diff(Options{
		Dir: repo, Base: base, Config: filepath.Join(repo, ".golangci.yml"),
		AllowParallelRunners: true, Format: "json", Exec: fe,
	})
	if code != 2 || err == nil || !strings.Contains(err.Error(), "orphan.go") {
		t.Fatalf("check-changes orphan expected exit 2 naming orphan.go, got code=%d err=%v", code, err)
	}
	_, code, err = Audit(Options{
		Dir: repo, Config: filepath.Join(repo, ".golangci.yml"),
		AllowParallelRunners: true, Format: "json", Exec: fe,
	})
	if code != 2 || err == nil || !strings.Contains(err.Error(), "orphan.go") {
		t.Fatalf("audit orphan expected exit 2 naming orphan.go, got code=%d err=%v", code, err)
	}
}

func TestGoWorkPartialFailsClosedAndFullRunsAll(t *testing.T) {
	repo := t.TempDir()
	write(t, filepath.Join(repo, "go.mod"), "module example.com/root\n\ngo 1.26.0\n")
	write(t, filepath.Join(repo, ".golangci.yml"), "version: \"2\"\n")
	write(t, filepath.Join(repo, "app.go"), "package root\n")
	write(t, filepath.Join(repo, "cmd", "sub", "go.mod"), "module example.com/sub\n\ngo 1.26.0\n")
	write(t, filepath.Join(repo, "cmd", "sub", "main.go"), "package main\n\nfunc main() {}\n")
	// Partial go.work omits cmd/sub.
	write(t, filepath.Join(repo, "go.work"), "go 1.26.0\n\nuse .\n")
	gitCmd(t, repo, "init", "-q", ".")
	gitCmd(t, repo, "add", "-A")
	gitCmd(t, repo, "commit", "-qm", "partial gowork")
	base := gitCmd(t, repo, "rev-parse", "HEAD")

	fe := &fakeExec{run: func(c call) Result {
		if c.name == "golangci-lint" {
			return Result{ExitCode: 0, Stdout: []byte(`{"Issues":[]}`)}
		}
		return Result{ExitCode: 1, Err: os.ErrNotExist}
	}}
	_, code, err := Diff(Options{
		Dir: repo, Base: base, Config: filepath.Join(repo, ".golangci.yml"),
		AllowParallelRunners: true, Format: "json", Exec: fe,
	})
	if code != 2 || err == nil || !strings.Contains(err.Error(), "cmd/sub") || !strings.Contains(err.Error(), "go.work") {
		t.Fatalf("partial go.work expected exit 2 naming cmd/sub, got code=%d err=%v", code, err)
	}
	_, code, err = Audit(Options{
		Dir: repo, Config: filepath.Join(repo, ".golangci.yml"),
		AllowParallelRunners: true, Format: "json", Exec: fe,
	})
	if code != 2 || err == nil || !strings.Contains(err.Error(), "cmd/sub") {
		t.Fatalf("audit partial go.work expected exit 2, got code=%d err=%v", code, err)
	}

	// Explicit --multi-module off skips nested module cleanly instead of failing.
	out, code, err := Audit(Options{
		Dir: repo, Config: filepath.Join(repo, ".golangci.yml"),
		MultiModule: "off", AllowParallelRunners: true, Format: "json", Exec: fe,
	})
	if err != nil || code != 0 {
		t.Fatalf("multi-module off should succeed: code=%d err=%v\n%s", code, err, out)
	}
	var offRep struct {
		Modules    []string
		ModulePlan struct {
			Discovered []string
			Checked    []string
			Skipped    []struct{ Module, Reason string }
		} `json:"module_plan"`
	}
	if err := json.Unmarshal([]byte(out), &offRep); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(offRep.Modules, []string{"."}) || !reflect.DeepEqual(offRep.ModulePlan.Checked, []string{"."}) {
		t.Fatalf("multi-module off checked wrong: %+v", offRep)
	}
	if len(offRep.ModulePlan.Skipped) != 1 || offRep.ModulePlan.Skipped[0].Module != "cmd/sub" {
		t.Fatalf("multi-module off skipped missing cmd/sub: %+v", offRep.ModulePlan)
	}

	// Full go.work succeeds and records go_work context.
	write(t, filepath.Join(repo, "go.work"), "go 1.26.0\n\nuse (\n\t.\n\t./cmd/sub\n)\n")
	out, code, err = Audit(Options{
		Dir: repo, Config: filepath.Join(repo, ".golangci.yml"),
		AllowParallelRunners: true, Format: "json", Exec: fe,
	})
	if err != nil || code != 0 {
		t.Fatalf("full go.work audit failed: code=%d err=%v\n%s", code, err, out)
	}
	var fullRep struct {
		Context struct {
			GoWork string `json:"go_work"`
		} `json:"context"`
		ModulePlan struct {
			Checked []string `json:"checked"`
		} `json:"module_plan"`
	}
	if err := json.Unmarshal([]byte(out), &fullRep); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(fullRep.ModulePlan.Checked, []string{".", "cmd/sub"}) || fullRep.Context.GoWork == "" {
		t.Fatalf("full go.work report wrong: %+v", fullRep)
	}
}

func TestCheckChangesModulePlanSeparatesCheckedAndSkipped(t *testing.T) {
	repo := t.TempDir()
	write(t, filepath.Join(repo, "go.mod"), "module example.com/root\n\ngo 1.26.0\n")
	write(t, filepath.Join(repo, ".golangci.yml"), "version: \"2\"\n")
	write(t, filepath.Join(repo, "app.go"), "package root\n")
	write(t, filepath.Join(repo, "cmd", "sub", "go.mod"), "module example.com/sub\n\ngo 1.26.0\n")
	write(t, filepath.Join(repo, "cmd", "sub", "main.go"), "package main\n\nfunc main() {}\n")
	gitCmd(t, repo, "init", "-q", ".")
	gitCmd(t, repo, "add", "-A")
	gitCmd(t, repo, "commit", "-qm", "base")
	base := gitCmd(t, repo, "rev-parse", "HEAD")

	write(t, filepath.Join(repo, "cmd", "sub", "main.go"), "package main\n\nfunc main() { _ = 1 }\n")
	fe := &fakeExec{run: func(c call) Result {
		if c.name == "golangci-lint" {
			return Result{ExitCode: 0, Stdout: []byte(`{"Issues":[]}`)}
		}
		return Result{ExitCode: 1, Err: os.ErrNotExist}
	}}
	out, code, err := Diff(Options{
		Dir: repo, Base: base, Config: filepath.Join(repo, ".golangci.yml"),
		AllowParallelRunners: true, Format: "json", Exec: fe,
	})
	if err != nil || code != 0 {
		t.Fatalf("code=%d err=%v\n%s", code, err, out)
	}
	var rep struct {
		Modules    []string `json:"modules"`
		Baseline   string   `json:"baseline"`
		ModulePlan struct {
			Discovered []string                          `json:"discovered"`
			Selected   []string                          `json:"selected"`
			Checked    []string                          `json:"checked"`
			Skipped    []struct{ Module, Reason string } `json:"skipped"`
		} `json:"module_plan"`
		Versions  map[string]string `json:"versions"`
		ToolStats map[string]struct {
			Ran bool `json:"ran"`
		} `json:"tool_stats"`
	}
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	if !reflect.DeepEqual(rep.Modules, []string{"cmd/sub"}) {
		t.Fatalf("modules should list only checked modules: %v", rep.Modules)
	}
	if !reflect.DeepEqual(rep.ModulePlan.Discovered, []string{".", "cmd/sub"}) {
		t.Fatalf("discovered = %v", rep.ModulePlan.Discovered)
	}
	if !reflect.DeepEqual(rep.ModulePlan.Selected, []string{".", "cmd/sub"}) || !reflect.DeepEqual(rep.ModulePlan.Checked, []string{"cmd/sub"}) {
		t.Fatalf("selected/checked = %+v", rep.ModulePlan)
	}
	if len(rep.ModulePlan.Skipped) != 1 || rep.ModulePlan.Skipped[0].Module != "." || rep.ModulePlan.Skipped[0].Reason == "" {
		t.Fatalf("skipped = %+v", rep.ModulePlan.Skipped)
	}
	if rep.Baseline == "" || rep.Versions["gek"] == "" || rep.Versions["go"] == "" || !rep.ToolStats["golangci-lint"].Ran {
		t.Fatalf("missing json metadata: baseline=%q versions=%v tool_stats=%v", rep.Baseline, rep.Versions, rep.ToolStats)
	}
}

func TestCheckArchitectureSeparatesTagsFromIntegrationTests(t *testing.T) {
	// 1. Module with only a tagged integration TestMain + init() + missing dep and NO arch tests:
	//    check-architecture --tags integration must NOT invoke go test or create marker.
	dir := t.TempDir()
	write(t, filepath.Join(dir, "go.mod"), "module example.com/m\n\ngo 1.26.0\n")
	write(t, filepath.Join(dir, "archcheck.yaml"), "version: 1\n")
	write(t, filepath.Join(dir, "x.go"), "package m\n")
	write(t, filepath.Join(dir, "integration_test.go"), `//go:build integration

package m

import (
	"os"
	"testing"
)

func init() { _ = os.WriteFile("ran-init", nil, 0o600) }
func TestMain(m *testing.M) {
	_ = os.WriteFile("ran-integration", nil, 0o600)
	os.Exit(m.Run())
}
func TestDummy(t *testing.T) {}
`)
	bin := dummyBin(t)
	fe := &fakeExec{run: func(c call) Result {
		if c.name == "archcheck" {
			return Result{ExitCode: 0, Stdout: []byte(`{}`)}
		}
		if c.name == "go" {
			t.Fatalf("go test must NOT run when no arch tests exist: %v", c.args)
		}
		return Result{ExitCode: 1, Err: os.ErrNotExist}
	}}
	out, code, err := CheckArchitecture(Options{
		Dir: dir, ArchcheckConfig: filepath.Join(dir, "archcheck.yaml"), ArchcheckBin: bin,
		Tags: "integration", Format: "text", Exec: fe,
		Env: []string{"GOFLAGS=-mod=readonly"},
	})
	if err != nil || code != 0 {
		t.Fatalf("code=%d err=%v\n%s", code, err, out)
	}
	ac := fe.last("archcheck")
	if ac == nil || !strings.Contains(envValue(ac.env, "GOFLAGS"), "-tags=integration") || !strings.Contains(envValue(ac.env, "GOFLAGS"), "-mod=readonly") {
		t.Fatalf("archcheck GOFLAGS should carry integration and preserve -mod=readonly: %+v", ac)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "ran-integration")); statErr == nil {
		t.Fatal("integration TestMain ran unexpectedly")
	}
	if _, statErr := os.Stat(filepath.Join(dir, "ran-init")); statErr == nil {
		t.Fatal("integration init ran unexpectedly")
	}

	// 2. Module with arch test in internal/arch AND sibling intg/ with TestMain + missing dep:
	//    go test must run ONLY on ./internal/arch, stripping -tags while keeping -mod=readonly.
	write(t, filepath.Join(dir, "internal", "arch", "arch_dep_test.go"), `package arch

import "testing"

func TestPackageDependencies(t *testing.T) {}
`)
	write(t, filepath.Join(dir, "intg", "intg_test.go"), `//go:build integration

package intg

import (
	"example.com/missing"
	"testing"
)

func TestMain(m *testing.M) { _ = missing.X; m.Run() }
func TestOnlyIntg(t *testing.T) {}
`)
	var goCalls []call
	fe.run = func(c call) Result {
		if c.name == "archcheck" {
			return Result{ExitCode: 0, Stdout: []byte(`{}`)}
		}
		if c.name == "go" {
			goCalls = append(goCalls, c)
			return Result{ExitCode: 0}
		}
		return Result{ExitCode: 1, Err: os.ErrNotExist}
	}
	_, code, err = CheckArchitecture(Options{
		Dir: dir, ArchcheckConfig: filepath.Join(dir, "archcheck.yaml"), ArchcheckBin: bin,
		Tags: "integration", Format: "text", Exec: fe,
		Env: []string{"GOFLAGS=-mod=readonly -tags=integration"},
	})
	if err != nil || code != 0 {
		t.Fatalf("scoped arch test code=%d err=%v", code, err)
	}
	if len(goCalls) != 1 {
		t.Fatalf("expected 1 go test call, got %d: %+v", len(goCalls), goCalls)
	}
	argsStr := strings.Join(goCalls[0].args, " ")
	if !strings.Contains(argsStr, "./internal/arch") || strings.Contains(argsStr, "./...") || strings.Contains(argsStr, "intg") {
		t.Fatalf("go test should target only ./internal/arch, got %v", goCalls[0].args)
	}
	if strings.Contains(argsStr, "-tags=") {
		t.Fatalf("go test must not receive analysis tags without RunTaggedTests: %v", goCalls[0].args)
	}
	gf := envValue(goCalls[0].env, "GOFLAGS")
	if strings.Contains(gf, "-tags") || !strings.Contains(gf, "-mod=readonly") {
		t.Fatalf("go test GOFLAGS must strip -tags and keep -mod=readonly: %q", gf)
	}

	// 3. Explicit RunTaggedTests discovers tagged arch tests and passes -tags=integration.
	write(t, filepath.Join(dir, "intg", "tagged_arch_test.go"), `//go:build integration

package intg

import "testing"

func TestTaggedArch(t *testing.T) {}
`)
	goCalls = nil
	_, code, err = CheckArchitecture(Options{
		Dir: dir, ArchcheckConfig: filepath.Join(dir, "archcheck.yaml"), ArchcheckBin: bin,
		Tags: "integration", RunTaggedTests: true, Format: "text", Exec: fe,
		Env: []string{"GOFLAGS=-mod=readonly"},
	})
	if err != nil || code != 0 {
		t.Fatalf("run-tagged-tests code=%d err=%v", code, err)
	}
	if len(goCalls) != 1 {
		t.Fatalf("expected 1 go test call, got %d: %+v", len(goCalls), goCalls)
	}
	argsStr = strings.Join(goCalls[0].args, " ")
	if !strings.Contains(argsStr, "-tags=integration") || !strings.Contains(argsStr, "./internal/arch") || !strings.Contains(argsStr, "./intg") {
		t.Fatalf("run-tagged-tests args wrong: %v", goCalls[0].args)
	}

	// 4. Release tags (go1.21) must match via copied build.Default (I3).
	relDir := t.TempDir()
	write(t, filepath.Join(relDir, "go.mod"), "module example.com/rel\n\ngo 1.26.0\n")
	write(t, filepath.Join(relDir, "rel_arch_test.go"), `//go:build go1.21

package rel

import "testing"

func TestArchReleaseTag(t *testing.T) {}
`)
	pkgs, err := FindArchTestPackages(relDir, nil)
	if err != nil || !reflect.DeepEqual(pkgs, []string{"."}) {
		t.Fatalf("FindArchTestPackages must honor go1.21 release tag: pkgs=%v err=%v", pkgs, err)
	}
	// Wrong signature (return value) must NOT match (M7).
	sigDir := t.TempDir()
	write(t, filepath.Join(sigDir, "go.mod"), "module example.com/sig\n\ngo 1.26.0\n")
	write(t, filepath.Join(sigDir, "sig_test.go"), `package sig

import "testing"

func TestArchWrongSig(t *testing.T) int { return 0 }
`)
	pkgs, err = FindArchTestPackages(sigDir, nil)
	if err != nil || len(pkgs) != 0 {
		t.Fatalf("wrong-signature TestArch must not match: pkgs=%v err=%v", pkgs, err)
	}
}

func TestCheckChangesExternalGoWorkIgnored(t *testing.T) {
	repo := t.TempDir()
	sub := filepath.Join(repo, "sub")
	write(t, filepath.Join(sub, "go.mod"), "module example.com/sub\n\ngo 1.26.0\n")
	write(t, filepath.Join(sub, ".golangci.yml"), "version: \"2\"\n")
	write(t, filepath.Join(sub, "main.go"), "package main\n\nfunc main() {}\n")
	write(t, filepath.Join(repo, "go.work"), "go 1.26.0\n\nuse ./sub\n")
	gitCmd(t, repo, "init", "-q", ".")
	gitCmd(t, repo, "add", "-A")
	gitCmd(t, repo, "commit", "-qm", "base")
	base := gitCmd(t, repo, "rev-parse", "HEAD")

	// Modify only go.work outside --dir sub.
	write(t, filepath.Join(repo, "go.work"), "go 1.26.0\n\nuse ./sub\n// external comment\n")
	fe := &fakeExec{run: func(c call) Result {
		t.Fatalf("unexpected tool run for external go.work: %s %v", c.name, c.args)
		return Result{ExitCode: 2}
	}}
	out, code, err := Diff(Options{
		Dir: sub, Base: base, Config: filepath.Join(sub, ".golangci.yml"),
		AllowParallelRunners: true, Format: "text", Exec: fe,
	})
	if err != nil || code != 0 {
		t.Fatalf("external go.work code=%d err=%v\n%s", code, err, out)
	}
	if !strings.Contains(out, "nothing to check") {
		t.Fatalf("expected nothing-to-check note for external go.work:\n%s", out)
	}
}

func TestStrictProfileNestedCLIAllowedAndPkgForbidden(t *testing.T) {
	if _, err := exec.LookPath("golangci-lint"); err != nil {
		t.Skip("golangci-lint not installed")
	}
	kitRoot, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	strictCfg := filepath.Join(kitRoot, "profiles", "strict", ".golangci.yml")

	// Place repo under a parent directory containing "cmd" to prove external
	// profile handling does not falsely exempt pkg/bad.go via parent paths.
	outer := t.TempDir()
	repo := filepath.Join(outer, "cmd", "repo")
	write(t, filepath.Join(repo, "go.mod"), "module example.com/root\n\ngo 1.26.0\n")
	write(t, filepath.Join(repo, "pkg", "bad.go"), "package pkg\n\nimport \"os\"\n\nfunc Bad() { os.Exit(1) }\n")
	write(t, filepath.Join(repo, "cmd", "sub", "go.mod"), "module example.com/sub\n\ngo 1.26.0\n")
	write(t, filepath.Join(repo, "cmd", "sub", "main.go"), "package main\n\nimport \"os\"\n\nfunc main() { os.Exit(1) }\n")
	gitCmd(t, repo, "init", "-q", ".")
	gitCmd(t, repo, "add", "-A")
	gitCmd(t, repo, "commit", "-qm", "base")
	base := gitCmd(t, repo, "rev-parse", "HEAD")

	// Nested CLI calling os.Exit(1) must PASS under strict profile.
	write(t, filepath.Join(repo, "cmd", "sub", "main.go"), "package main\n\nimport \"os\"\n\nfunc main() {\n\tos.Exit(1)\n}\n")
	out, code, err := Diff(Options{
		Dir: repo, Base: base, Config: strictCfg, KitRoot: kitRoot,
		AllowParallelRunners: true, Format: "text",
	})
	if err != nil || code != 0 {
		t.Fatalf("nested cmd/sub/main.go os.Exit should be allowed under strict profile: code=%d err=%v\n%s", code, err, out)
	}

	// Ordinary package calling os.Exit(1) must FAIL with forbidigo.
	write(t, filepath.Join(repo, "pkg", "bad.go"), "package pkg\n\nimport \"os\"\n\nfunc Bad() {\n\tos.Exit(1)\n}\n")
	out, code, err = Diff(Options{
		Dir: repo, Base: base, Config: strictCfg, KitRoot: kitRoot,
		AllowParallelRunners: true, Format: "text",
	})
	if err != nil || code != 1 || !strings.Contains(out, "forbidigo") || !strings.Contains(out, "pkg/bad.go") {
		t.Fatalf("pkg/bad.go os.Exit must fail with forbidigo: code=%d err=%v\n%s", code, err, out)
	}
}

func TestStrictProfileNonGitUnderCmdDirForbidsOsExit(t *testing.T) {
	if _, err := exec.LookPath("golangci-lint"); err != nil {
		t.Skip("golangci-lint not installed")
	}
	kitRoot, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	// Non-git directory whose parent path contains "cmd".
	outer := t.TempDir()
	dir := filepath.Join(outer, "cmd", "nongit")
	write(t, filepath.Join(dir, "go.mod"), "module example.com/nongit\n\ngo 1.26.0\n")
	write(t, filepath.Join(dir, "pkg", "bad.go"), "package pkg\n\nimport \"os\"\n\nfunc Bad() {\n\tos.Exit(1)\n}\n")
	out, code, err := Audit(Options{
		Dir: dir, Profile: "strict", KitRoot: kitRoot,
		AllowParallelRunners: true, Format: "text",
	})
	if err != nil || code != 1 || !strings.Contains(out, "forbidigo") {
		t.Fatalf("non-git strict audit under /cmd/ must catch forbidigo: code=%d err=%v\n%s", code, err, out)
	}
}

func TestCheckChangesMultiModuleOffDoesNotAttributeNestedEdit(t *testing.T) {
	repo := t.TempDir()
	write(t, filepath.Join(repo, "go.mod"), "module example.com/root\n\ngo 1.26.0\n")
	write(t, filepath.Join(repo, ".golangci.yml"), "version: \"2\"\n")
	write(t, filepath.Join(repo, "root.go"), "package root\n")
	write(t, filepath.Join(repo, "sub", "go.mod"), "module example.com/sub\n\ngo 1.26.0\n")
	write(t, filepath.Join(repo, "sub", "s.go"), "package sub\n\nfunc S() int { return 1 }\n")
	gitCmd(t, repo, "init", "-q", ".")
	gitCmd(t, repo, "add", "-A")
	gitCmd(t, repo, "commit", "-qm", "base")
	base := gitCmd(t, repo, "rev-parse", "HEAD")

	// Modify ONLY sub/s.go.
	write(t, filepath.Join(repo, "sub", "s.go"), "package sub\n\nfunc S() int { return 2 }\n")
	fe := &fakeExec{run: func(c call) Result {
		t.Fatalf("unexpected tool run %s %v (only nested sub/s.go changed under --multi-module off)", c.name, c.args)
		return Result{ExitCode: 2}
	}}
	out, code, err := Diff(Options{
		Dir: repo, Base: base, Config: filepath.Join(repo, ".golangci.yml"),
		MultiModule: "off", AllowParallelRunners: true, Format: "json", Exec: fe,
	})
	if err != nil || code != 0 {
		t.Fatalf("code=%d err=%v\n%s", code, err, out)
	}
	var rep struct {
		Modules    []string `json:"modules"`
		Notes      []string `json:"notes"`
		ModulePlan struct {
			Discovered []string                          `json:"discovered"`
			Selected   []string                          `json:"selected"`
			Checked    []string                          `json:"checked"`
			Skipped    []struct{ Module, Reason string } `json:"skipped"`
		} `json:"module_plan"`
	}
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	if len(rep.Modules) != 0 || len(rep.ModulePlan.Checked) != 0 {
		t.Fatalf("root must not be checked when only sub/s.go changed: %+v", rep)
	}
	if !reflect.DeepEqual(rep.ModulePlan.Discovered, []string{".", "sub"}) || !reflect.DeepEqual(rep.ModulePlan.Selected, []string{"."}) {
		t.Fatalf("discovered/selected wrong: %+v", rep.ModulePlan)
	}
	if !strings.Contains(strings.Join(rep.Notes, "\n"), "nothing to check") {
		t.Fatalf("expected nothing-to-check note: %+v", rep.Notes)
	}
}

func TestCheckArchitectureBuildFailureExits2(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "go.mod"), "module example.com/buildfail\n\ngo 1.26.0\n")
	write(t, filepath.Join(dir, "arch_dep_test.go"), `//go:build integration

package buildfail

import (
	"testing"

	_ "nonexistent.invalid/does/not/exist"
)

func TestPackageDependencies(t *testing.T) {}
`)
	_, code, err := CheckArchitecture(Options{
		Dir: dir, Tags: "integration", RunTaggedTests: true, Format: "text",
	})
	if code != 2 || err == nil {
		t.Fatalf("missing dep / setup failure in go test must exit 2 (fail-closed), got code=%d err=%v", code, err)
	}
}

func TestParseGoTestOutputReadableAndClassified(t *testing.T) {
	// Real go test -json build-fail output -> BuildFail=true, readable summary.
	buildOut := []byte(`{"ImportPath":"nonexistent.invalid/x","Action":"build-output","Output":"bad_test.go:3:8: no required module provides package nonexistent.invalid/x\n"}
{"ImportPath":"nonexistent.invalid/x","Action":"build-fail"}
{"Time":"2026-12-25T10:35:07Z","Action":"fail","Package":"example.com/t","Elapsed":0,"FailedBuild":"nonexistent.invalid/x"}
`)
	res := parseGoTestOutput(buildOut, nil)
	if !res.BuildFail || res.TestFail {
		t.Fatalf("expected BuildFail=true TestFail=false, got %+v", res)
	}
	if !strings.Contains(res.Summary, "no required module provides package") || strings.Contains(res.Summary, `"Action"`) {
		t.Fatalf("summary must be readable text without raw JSON: %q", res.Summary)
	}

	// Real go test -json test failure -> TestFail=true, BuildFail=false, readable summary.
	failOut := []byte(`{"Time":"2026-12-25T10:35:07Z","Action":"output","Package":"example.com/t","Test":"TestArch","Output":"    arch_test.go:8: forbidden import\n"}
{"Time":"2026-12-25T10:35:07Z","Action":"output","Package":"example.com/t","Test":"TestArch","Output":"--- FAIL: TestArch (0.00s)\n"}
{"Time":"2026-12-25T10:35:07Z","Action":"fail","Package":"example.com/t","Test":"TestArch","Elapsed":0}
`)
	res = parseGoTestOutput(failOut, nil)
	if res.BuildFail || !res.TestFail {
		t.Fatalf("expected BuildFail=false TestFail=true, got %+v", res)
	}
	if !strings.Contains(res.Summary, "forbidden import") || strings.Contains(res.Summary, `"Action"`) {
		t.Fatalf("summary must be readable text without raw JSON: %q", res.Summary)
	}

	// Non-JSON stderr error (e.g. invalid GOFLAGS) -> BuildFail=true.
	res = parseGoTestOutput(nil, []byte("go: invalid flag in GOFLAGS: -nope\n"))
	if !res.BuildFail || !strings.Contains(res.Summary, "invalid flag") {
		t.Fatalf("non-JSON stderr must classify as BuildFail: %+v", res)
	}

	// Legacy go test -json (GODEBUG=gotestjsonbuildtext=1): [build failed]/[setup failed] -> BuildFail=true.
	legacyOut := []byte(`{"Time":"2026-12-25T10:35:07Z","Action":"output","Package":"example.com/t","Output":"FAIL\texample.com/t [build failed]\n"}
{"Time":"2026-12-25T10:35:07Z","Action":"fail","Package":"example.com/t","Elapsed":0}
`)
	res = parseGoTestOutput(legacyOut, nil)
	if !res.BuildFail {
		t.Fatalf("legacy [build failed] must classify as BuildFail: %+v", res)
	}

	// RunTaggedTests with empty Tags must NOT pass a stray "-tags=" flag.
	dir := t.TempDir()
	write(t, filepath.Join(dir, "go.mod"), "module example.com/notags\n\ngo 1.26.0\n")
	write(t, filepath.Join(dir, "arch_dep_test.go"), "package notags\n\nimport \"testing\"\n\nfunc TestPackageDependencies(t *testing.T) {}\n")
	var goCall *call
	fe := &fakeExec{run: func(c call) Result {
		if c.name == "go" {
			cc := c
			goCall = &cc
			return Result{ExitCode: 0}
		}
		return Result{ExitCode: 1, Err: os.ErrNotExist}
	}}
	_, code, err := CheckArchitecture(Options{
		Dir: dir, RunTaggedTests: true, Format: "text", Exec: fe,
	})
	if err != nil || code != 0 {
		t.Fatalf("code=%d err=%v", code, err)
	}
	if goCall == nil {
		t.Fatal("expected go test call")
	}
	for _, a := range goCall.args {
		if a == "-tags=" {
			t.Fatalf("must not pass empty -tags= flag: %v", goCall.args)
		}
	}
}

func TestAuditCancellationKillsProcessGroup(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "go.mod"), "module example.com/m\n\ngo 1.26.0\n")
	write(t, filepath.Join(dir, ".golangci.yml"), "version: \"2\"\n")
	write(t, filepath.Join(dir, "x.go"), "package m\n")
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	pidBase := filepath.Join(dir, "pids")
	script := "#!/bin/sh\n" +
		fmt.Sprintf("echo $$ > %q\n", pidBase+".pgid") +
		fmt.Sprintf("sh -c 'sleep 60 & echo $! > %q; wait' &\n", pidBase+".grand") +
		fmt.Sprintf("echo $! > %q\n", pidBase+".mid") +
		"sleep 60 &\n" +
		fmt.Sprintf("echo $! > %q\n", pidBase+".child") +
		"wait\n"
	stub := filepath.Join(binDir, "golangci-lint")
	write(t, stub, script)
	if err := os.Chmod(stub, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	opts := Options{
		Dir: dir, Config: filepath.Join(dir, ".golangci.yml"), Format: "text",
		ReportOnly: true, Context: ctx,
	}
	type res struct {
		out  string
		code int
		err  error
	}
	done := make(chan res, 1)
	go func() {
		out, code, err := Audit(opts)
		done <- res{out, code, err}
	}()
	waitFor := func(paths ...string) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for {
			ok := true
			for _, p := range paths {
				if _, err := os.Stat(p); err != nil {
					ok = false
					break
				}
			}
			if ok {
				return
			}
			if time.Now().After(deadline) {
				cancel()
				t.Fatalf("timed out waiting for %v", paths)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	waitFor(pidBase+".pgid", pidBase+".mid", pidBase+".child", pidBase+".grand")
	var pids []int
	for _, suffix := range []string{".pgid", ".mid", ".child", ".grand"} {
		data, err := os.ReadFile(pidBase + suffix)
		if err != nil {
			t.Fatalf("read pid %s: %v", suffix, err)
		}
		pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
		if err != nil {
			t.Fatalf("parse pid %s %q: %v", suffix, data, err)
		}
		pids = append(pids, pid)
	}
	start := time.Now()
	cancel()
	var got res
	select {
	case got = <-done:
	case <-time.After(6 * time.Second):
		t.Fatal("audit did not return promptly after cancel")
	}
	if got.code != 2 || got.err == nil {
		t.Fatalf("canceled audit code=%d err=%v\n%s", got.code, got.err, got.out)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("cancel took too long: %v", elapsed)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		alive := false
		for _, pid := range pids {
			if err := syscall.Kill(pid, 0); err == nil || errors.Is(err, syscall.EPERM) {
				alive = true
				break
			}
		}
		// Also verify the whole process group is gone.
		if !alive {
			if err := syscall.Kill(-pids[0], 0); errors.Is(err, syscall.ESRCH) {
				break
			}
			alive = true
		}
		if time.Now().After(deadline) {
			t.Fatalf("child process group still alive after cancel: pids=%v", pids)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func TestPolicyExitCode(t *testing.T) {
	cases := []struct {
		name     string
		findings []report.Finding
		gates    []report.GateFinding
		opts     PolicyOptions
		want     int
	}{
		{"clean", nil, nil, PolicyOptions{}, 0},
		{"audit only", []report.Finding{{Severity: "audit"}}, nil, PolicyOptions{}, 0},
		{"audit with fail-on-advisory", []report.Finding{{Severity: "audit"}}, nil, PolicyOptions{FailOnAdvisory: true}, 0},
		{"audit with fail-on-gate", []report.Finding{{Severity: "audit"}}, nil, PolicyOptions{FailOnGate: true}, 0},
		{"advisory default", []report.Finding{{Severity: "advisory"}}, nil, PolicyOptions{}, 0},
		{"advisory fail-on-advisory", []report.Finding{{Severity: "advisory"}}, nil, PolicyOptions{FailOnAdvisory: true}, 1},
		{"advisory report-only beats fail-on-advisory", []report.Finding{{Severity: "advisory"}}, nil, PolicyOptions{ReportOnly: true, FailOnAdvisory: true}, 0},
		{"blocking default", []report.Finding{{Severity: "blocking"}}, nil, PolicyOptions{}, 1},
		{"blocking report-only", []report.Finding{{Severity: "blocking"}}, nil, PolicyOptions{ReportOnly: true}, 0},
		{"blocking beats advisory", []report.Finding{{Severity: "advisory"}, {Severity: "blocking"}}, nil, PolicyOptions{}, 1},
		{"gate default", nil, []report.GateFinding{{Tag: "GATE-FILE", File: "AGENTS.md", High: true}}, PolicyOptions{}, 0},
		{"gate fail-on-gate", nil, []report.GateFinding{{Tag: "GATE-FILE", File: "AGENTS.md", High: true}}, PolicyOptions{FailOnGate: true}, 1},
		{"gate report-only beats fail-on-gate", nil, []report.GateFinding{{Tag: "GATE-FILE", File: "AGENTS.md", High: true}}, PolicyOptions{ReportOnly: true, FailOnGate: true}, 0},
		{"fatal clean", nil, nil, PolicyOptions{HasFatal: true}, 2},
		{"fatal beats report-only", []report.Finding{{Severity: "blocking"}}, []report.GateFinding{{Tag: "GATE-FILE", File: "AGENTS.md"}}, PolicyOptions{ReportOnly: true, FailOnAdvisory: true, FailOnGate: true, HasFatal: true}, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rep := report.NewReport("audit", []string{"."}, nil, tc.findings)
			rep.GateFindings = tc.gates
			if got := DecideExit(rep, tc.opts); got != tc.want {
				t.Fatalf("DecideExit() = %d, want %d (summary=%+v gates=%d opts=%+v)", got, tc.want, rep.Summary, len(rep.GateFindings), tc.opts)
			}
		})
	}
}

func assertAgentHeader(t *testing.T, out, wantStatus, wantCmd string, blocking, advisory, audit, gate int) {
	t.Helper()
	firstLine := strings.SplitN(out, "\n", 2)[0]
	want := fmt.Sprintf("STATUS: %s | cmd=%s | blocking=%d advisory=%d audit=%d gate=%d",
		wantStatus, wantCmd, blocking, advisory, audit, gate)
	if firstLine != want {
		t.Fatalf("agent header = %q, want %q\nfull output:\n%s", firstLine, want, out)
	}
}

func TestAgentStatusMatchesEffectiveVerdict(t *testing.T) {
	t.Run("diff gate-only with and without fail-on-gate and format parity", func(t *testing.T) {
		repo := t.TempDir()
		gitCmd(t, repo, "init", "-q", ".")
		write(t, filepath.Join(repo, "go.mod"), "module example.com/m\n\ngo 1.26.0\n")
		write(t, filepath.Join(repo, "add.go"), "package m\n\nfunc Add(a, b int) int { return a + b }\n")
		write(t, filepath.Join(repo, "AGENTS.md"), "# Project rules\n")
		gitCmd(t, repo, "add", "-A")
		gitCmd(t, repo, "commit", "-qm", "baseline")
		base := gitCmd(t, repo, "rev-parse", "HEAD")
		write(t, filepath.Join(repo, "AGENTS.md"), "# Project rules\n\nReview gates.\n")

		noExec := &fakeExec{run: func(c call) Result {
			t.Fatalf("no Go files changed, tool must not run: %s %v", c.name, c.args)
			return Result{ExitCode: 2}
		}}
		opts := Options{Dir: repo, Base: base, Format: "agent", Exec: noExec}

		out, code, err := Diff(opts)
		if err != nil || code != 0 {
			t.Fatalf("diff gate-only default code=%d err=%v\n%s", code, err, out)
		}
		assertAgentHeader(t, out, "PASS", "diff", 0, 0, 0, 1)
		if !strings.Contains(out, "AGENTS.md") || !strings.Contains(out, "GATE-FILE") {
			t.Fatalf("gate-only PASS report must keep gate finding details:\n%s", out)
		}

		opts.FailOnGate = true
		out, code, err = Diff(opts)
		if err != nil || code != 1 {
			t.Fatalf("diff gate-only --fail-on-gate code=%d err=%v\n%s", code, err, out)
		}
		assertAgentHeader(t, out, "FAIL", "diff", 0, 0, 0, 1)
		if !strings.Contains(out, "AGENTS.md") || !strings.Contains(out, "GATE-FILE") {
			t.Fatalf("gate-only FAIL report must keep gate finding details:\n%s", out)
		}

		// Format parity on --fail-on-gate across every format.
		for _, format := range []string{"text", "json", "markdown", "gitlab", "sarif", "summary", "agent"} {
			fopts := opts
			fopts.Format = format
			fout, fcode, ferr := Diff(fopts)
			if ferr != nil || fcode != 1 {
				t.Fatalf("diff --fail-on-gate format=%s code=%d err=%v\n%s", format, fcode, ferr, fout)
			}
			if format == "json" || format == "gitlab" || format == "sarif" {
				if !json.Valid([]byte(fout)) {
					t.Fatalf("format=%s produced invalid JSON:\n%s", format, fout)
				}
			}
		}

		opts.ReportOnly = true
		out, code, err = Diff(opts)
		if err != nil || code != 0 {
			t.Fatalf("diff gate-only --fail-on-gate --report-only code=%d err=%v\n%s", code, err, out)
		}
		assertAgentHeader(t, out, "PASS", "diff", 0, 0, 0, 1)
	})

	t.Run("diff audit check-architecture finding policies", func(t *testing.T) {
		repo := t.TempDir()
		gitCmd(t, repo, "init", "-q", ".")
		write(t, filepath.Join(repo, "go.mod"), "module example.com/m\n\ngo 1.26.0\n")
		write(t, filepath.Join(repo, ".golangci.yml"), "version: \"2\"\n")
		write(t, filepath.Join(repo, "archcheck.yaml"), "version: 1\nboundaries:\n  - name: general\n    from: [\"**/domain\"]\n    deny_imports: [\"net/http\"]\n    severity: advisory\n    reason: test\n")
		write(t, filepath.Join(repo, "domain", "x.go"), "package domain\n")
		gitCmd(t, repo, "add", "-A")
		gitCmd(t, repo, "commit", "-qm", "base")
		base := gitCmd(t, repo, "rev-parse", "HEAD")
		write(t, filepath.Join(repo, "domain", "x.go"), "package domain\n\nimport _ \"net/http\"\n")

		bin := dummyBin(t)
		makeExec := func(sev string) *fakeExec {
			return &fakeExec{run: func(c call) Result {
				switch c.name {
				case "golangci-lint":
					return Result{ExitCode: 0, Stdout: []byte(`{"Issues":[]}`)}
				case "archcheck":
					archJSON := fmt.Sprintf(`{"example.com/m/domain":{"domainboundary":[{"posn":%q,"message":"[ARCH004] [%s] domainboundary (general): bad"}]}}`,
						filepath.Join(repo, "domain", "x.go")+":3:8", sev)
					return Result{ExitCode: 0, Stdout: []byte(archJSON)}
				}
				return Result{ExitCode: 1, Err: os.ErrNotExist}
			}}
		}

		baseOpts := Options{
			Dir: repo, Base: base, Config: filepath.Join(repo, ".golangci.yml"),
			ArchcheckConfig: filepath.Join(repo, "archcheck.yaml"), ArchcheckBin: bin,
			Format: "agent", Env: []string{"PATH=/bin", "HOME=/tmp"},
		}

		// Matrix covering advisory/audit/blocking across diff, audit, check-architecture.
		cases := []struct {
			name       string
			cmdName    string
			run        func(Options) (string, int, error)
			sev        string
			failAdv    bool
			reportOnly bool
			wantCode   int
			wantStatus string
			wantCounts [4]int // blocking, advisory, audit, gate
		}{
			{"diff advisory default", "diff", Diff, "advisory", false, false, 0, "PASS", [4]int{0, 1, 0, 0}},
			{"diff advisory fail-on-advisory", "diff", Diff, "advisory", true, false, 1, "FAIL", [4]int{0, 1, 0, 0}},
			{"diff audit only", "diff", Diff, "audit", true, false, 0, "PASS", [4]int{0, 0, 1, 0}},
			{"diff blocking default", "diff", Diff, "blocking", false, false, 1, "FAIL", [4]int{1, 0, 0, 0}},
			{"audit advisory default", "audit", Audit, "advisory", false, false, 0, "PASS", [4]int{0, 1, 0, 0}},
			{"audit advisory fail-on-advisory", "audit", Audit, "advisory", true, false, 1, "FAIL", [4]int{0, 1, 0, 0}},
			{"audit audit only", "audit", Audit, "audit", true, false, 0, "PASS", [4]int{0, 0, 1, 0}},
			{"audit blocking default", "audit", Audit, "blocking", false, false, 1, "FAIL", [4]int{1, 0, 0, 0}},
			{"audit blocking report-only", "audit", Audit, "blocking", false, true, 0, "PASS", [4]int{1, 0, 0, 0}},
			{"audit advisory report-only beats fail-on-advisory", "audit", Audit, "advisory", true, true, 0, "PASS", [4]int{0, 1, 0, 0}},
			{"audit blocking report-only beats fail-on-advisory", "audit", Audit, "blocking", true, true, 0, "PASS", [4]int{1, 0, 0, 0}},
			{"check-architecture advisory default", "check-architecture", CheckArchitecture, "advisory", false, false, 0, "PASS", [4]int{0, 1, 0, 0}},
			{"check-architecture advisory fail-on-advisory", "check-architecture", CheckArchitecture, "advisory", true, false, 1, "FAIL", [4]int{0, 1, 0, 0}},
			{"check-architecture audit only", "check-architecture", CheckArchitecture, "audit", true, false, 0, "PASS", [4]int{0, 0, 1, 0}},
			{"check-architecture blocking default", "check-architecture", CheckArchitecture, "blocking", false, false, 1, "FAIL", [4]int{1, 0, 0, 0}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				opts := baseOpts
				opts.Exec = makeExec(tc.sev)
				opts.FailOnAdvisory = tc.failAdv
				opts.ReportOnly = tc.reportOnly
				opts.RuleSeverity = []string{"ARCH004:general=" + tc.sev}
				out, code, err := tc.run(opts)
				if err != nil || code != tc.wantCode {
					t.Fatalf("%s code=%d err=%v (want %d)\n%s", tc.name, code, err, tc.wantCode, out)
				}
				assertAgentHeader(t, out, tc.wantStatus, tc.cmdName, tc.wantCounts[0], tc.wantCounts[1], tc.wantCounts[2], tc.wantCounts[3])
				if !strings.Contains(out, "domainboundary") {
					t.Fatalf("%s report must retain finding details:\n%s", tc.name, out)
				}
			})
		}
	})
}

func TestAuditAdvisoryPolicyAndParity(t *testing.T) {
	repo := t.TempDir()
	gitCmd(t, repo, "init", "-q", ".")
	write(t, filepath.Join(repo, "go.mod"), "module example.com/m\n\ngo 1.26.0\n")
	write(t, filepath.Join(repo, ".golangci.yml"), "version: \"2\"\n")
	write(t, filepath.Join(repo, "archcheck.yaml"), "version: 1\nboundaries:\n  - name: general\n    from: [\"**/domain\"]\n    deny_imports: [\"net/http\"]\n    severity: advisory\n    reason: test\n")
	write(t, filepath.Join(repo, "domain", "x.go"), "package domain\n")
	gitCmd(t, repo, "add", "-A")
	gitCmd(t, repo, "commit", "-qm", "base")
	base := gitCmd(t, repo, "rev-parse", "HEAD")
	write(t, filepath.Join(repo, "domain", "x.go"), "package domain\n\nimport _ \"net/http\"\n")

	bin := dummyBin(t)
	var archCalls []call
	fe := &fakeExec{run: func(c call) Result {
		switch c.name {
		case "golangci-lint":
			return Result{ExitCode: 0, Stdout: []byte(`{"Issues":[]}`)}
		case "archcheck":
			archCalls = append(archCalls, c)
			archJSON := fmt.Sprintf(`{"example.com/m/domain":{"domainboundary":[{"posn":%q,"message":"[ARCH004] [advisory] domainboundary (general): bad"}]}}`,
				filepath.Join(repo, "domain", "x.go")+":3:8")
			return Result{ExitCode: 0, Stdout: []byte(archJSON)}
		}
		return Result{ExitCode: 1, Err: os.ErrNotExist}
	}}

	baseOpts := Options{
		Dir: repo, Base: base, Config: filepath.Join(repo, ".golangci.yml"),
		ArchcheckConfig: filepath.Join(repo, "archcheck.yaml"), ArchcheckBin: bin,
		Format: "text", Exec: fe,
		Env: []string{"PATH=/bin", "HOME=/tmp", "ARCHCHECK_MIN_SEVERITY=blocking"},
	}

	// Default advisory exits 0 across all three commands.
	if out, code, err := Diff(baseOpts); err != nil || code != 0 || !strings.Contains(out, "ADVISORY") {
		t.Fatalf("check-changes advisory code=%d err=%v\n%s", code, err, out)
	}
	if out, code, err := Audit(baseOpts); err != nil || code != 0 || !strings.Contains(out, "ADVISORY") {
		t.Fatalf("audit advisory code=%d err=%v\n%s", code, err, out)
	}
	if out, code, err := CheckArchitecture(baseOpts); err != nil || code != 0 || !strings.Contains(out, "ADVISORY") {
		t.Fatalf("check-architecture advisory code=%d err=%v\n%s", code, err, out)
	}

	// Every archcheck invocation must force -min-severity=audit so
	// ARCHCHECK_MIN_SEVERITY=blocking cannot hide advisory before policy.
	if len(archCalls) != 3 {
		t.Fatalf("want 3 archcheck calls, got %d", len(archCalls))
	}
	for i, c := range archCalls {
		joined := strings.Join(c.args, " ")
		if !strings.Contains(joined, "-min-severity=audit") && !strings.Contains(joined, "-min-severity audit") {
			t.Errorf("archcheck call %d missing -min-severity=audit: %v", i, c.args)
		}
	}

	// --fail-on-advisory exits 1 across all three commands.
	failOpts := baseOpts
	failOpts.FailOnAdvisory = true
	if out, code, err := Diff(failOpts); err != nil || code != 1 {
		t.Fatalf("check-changes fail-on-advisory code=%d err=%v\n%s", code, err, out)
	}
	if out, code, err := Audit(failOpts); err != nil || code != 1 {
		t.Fatalf("audit fail-on-advisory code=%d err=%v\n%s", code, err, out)
	}
	if out, code, err := CheckArchitecture(failOpts); err != nil || code != 1 {
		t.Fatalf("check-architecture fail-on-advisory code=%d err=%v\n%s", code, err, out)
	}

	// audit --report-only --fail-on-advisory exits 0.
	roOpts := failOpts
	roOpts.ReportOnly = true
	if out, code, err := Audit(roOpts); err != nil || code != 0 {
		t.Fatalf("audit report-only+fail-on-advisory code=%d err=%v\n%s", code, err, out)
	}

	// Promoting advisory -> blocking via --rule-severity exits 1 even when
	// ARCHCHECK_MIN_SEVERITY=blocking was in caller env.
	promoOpts := baseOpts
	promoOpts.RuleSeverity = []string{"ARCH004:general=blocking"}
	if out, code, err := Diff(promoOpts); err != nil || code != 1 || !strings.Contains(out, "BLOCKING") {
		t.Fatalf("check-changes promoted advisory code=%d err=%v\n%s", code, err, out)
	}
}

func TestCheckArchitectureCleanModuleListedAsChecked(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "go.mod"), "module example.com/clean\n\ngo 1.26.0\n")
	write(t, filepath.Join(dir, "archcheck.yaml"), "version: 1\n")
	bin := dummyBin(t)
	fe := &fakeExec{run: func(c call) Result {
		if c.name == "archcheck" {
			return Result{ExitCode: 0, Stdout: []byte(`{}`)}
		}
		return Result{ExitCode: 0}
	}}
	out, code, err := CheckArchitecture(Options{
		Dir:             dir,
		ArchcheckConfig: filepath.Join(dir, "archcheck.yaml"),
		ArchcheckBin:    bin,
		Format:          "json",
		Exec:            fe,
	})
	if err != nil || code != 0 {
		t.Fatalf("check-architecture clean code=%d err=%v\n%s", code, err, out)
	}
	var rep struct {
		Modules    []string `json:"modules"`
		ModulePlan struct {
			Checked []string `json:"checked"`
			Skipped []struct {
				Module string `json:"module"`
				Reason string `json:"reason"`
			} `json:"skipped"`
		} `json:"module_plan"`
	}
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	if len(rep.Modules) != 1 || rep.Modules[0] != "." {
		t.Fatalf("clean module missing from modules: %+v", rep)
	}
	if len(rep.ModulePlan.Checked) != 1 || rep.ModulePlan.Checked[0] != "." || len(rep.ModulePlan.Skipped) != 0 {
		t.Fatalf("clean module misclassified in module_plan: %+v", rep.ModulePlan)
	}
}
