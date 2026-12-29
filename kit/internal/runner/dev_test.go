package runner

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func devModuleDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	write(t, filepath.Join(dir, "go.mod"), "module example.com/m\n\ngo 1.26.0\n")
	write(t, filepath.Join(dir, ".golangci.yml"), "version: \"2\"\n")
	write(t, filepath.Join(dir, "x.go"), "package m\n\nfunc Add(a, b int) int { return a + b }\n")
	return dir
}

func cleanDevExec() *fakeExec {
	return &fakeExec{run: func(c call) Result {
		switch c.name {
		case "gofmt":
			return Result{ExitCode: 0}
		case "golangci-lint":
			return Result{ExitCode: 0, Stdout: []byte(`{"Issues":[]}`)}
		case "go":
			return Result{ExitCode: 0}
		case "archcheck":
			return Result{ExitCode: 0, Stdout: []byte(`{}`)}
		}
		return Result{ExitCode: 1, Err: os.ErrNotExist}
	}}
}

func hasArg(args []string, want string) bool {
	for _, a := range args {
		if a == want {
			return true
		}
	}
	return false
}

func TestCheckCleanAndToolFailures(t *testing.T) {
	dir := devModuleDir(t)
	base := Options{
		Dir: dir, Config: filepath.Join(dir, ".golangci.yml"),
		Env: []string{"PATH=/bin"}, Format: "json",
	}

	t.Run("clean runs gofmt vet lint test", func(t *testing.T) {
		fe := cleanDevExec()
		opts := base
		opts.Exec = fe
		out, code, err := Check(opts)
		if err != nil || code != 0 {
			t.Fatalf("check code=%d err=%v\n%s", code, err, out)
		}
		var ran = map[string]bool{}
		for _, c := range fe.calls {
			if c.name == "go" && len(c.args) > 0 {
				switch c.args[0] {
				case "vet":
					ran["vet"] = true
				case "test":
					ran["test"] = true
				}
			} else {
				ran[c.name] = true
			}
		}
		for _, tool := range []string{"gofmt", "vet", "golangci-lint", "test"} {
			if !ran[tool] {
				t.Errorf("%s did not run: %v", tool, ran)
			}
		}
	})

	t.Run("gofmt failure exit 1", func(t *testing.T) {
		fe := cleanDevExec()
		fe.run = func(c call) Result {
			if c.name == "gofmt" {
				return Result{ExitCode: 0, Stdout: []byte("x.go\n")}
			}
			return cleanDevExec().run(c)
		}
		opts := base
		opts.Exec = fe
		out, code, err := Check(opts)
		if err != nil || code != 1 {
			t.Fatalf("gofmt failure code=%d err=%v\n%s", code, err, out)
		}
		if !strings.Contains(out, "gofmt") || !strings.Contains(out, "x.go") {
			t.Fatalf("gofmt finding missing:\n%s", out)
		}
	})

	t.Run("go vet diagnostic exit 1", func(t *testing.T) {
		fe := cleanDevExec()
		fe.run = func(c call) Result {
			if c.name == "go" && len(c.args) > 0 && c.args[0] == "vet" {
				return Result{ExitCode: 1, Stderr: []byte("# example.com/m\n./x.go:3:1: bad call\n")}
			}
			return cleanDevExec().run(c)
		}
		opts := base
		opts.Exec = fe
		out, code, err := Check(opts)
		if err != nil || code != 1 {
			t.Fatalf("vet diagnostic code=%d err=%v\n%s", code, err, out)
		}
		if !strings.Contains(out, "go-vet") || !strings.Contains(out, "bad call") {
			t.Fatalf("vet finding missing:\n%s", out)
		}
	})

	t.Run("golangci-lint finding exit 1", func(t *testing.T) {
		fe := cleanDevExec()
		fe.run = func(c call) Result {
			if c.name == "golangci-lint" {
				return Result{ExitCode: 1, Stdout: []byte(`{"Issues":[{"FromLinter":"errcheck","Text":"unchecked","Pos":{"Filename":"x.go","Line":3,"Column":2}}]}`)}
			}
			return cleanDevExec().run(c)
		}
		opts := base
		opts.Exec = fe
		out, code, err := Check(opts)
		if err != nil || code != 1 {
			t.Fatalf("lint finding code=%d err=%v\n%s", code, err, out)
		}
		if !strings.Contains(out, "errcheck") {
			t.Fatalf("lint finding missing:\n%s", out)
		}
	})

	t.Run("go test failure exit 1", func(t *testing.T) {
		fe := cleanDevExec()
		fe.run = func(c call) Result {
			if c.name == "go" && len(c.args) > 0 && c.args[0] == "test" {
				return Result{ExitCode: 1, Stdout: []byte(
					`{"Action":"output","Output":"--- FAIL: TestAdd (0.00s)\n"}` + "\n" +
						`{"Action":"fail","Package":"example.com/m"}` + "\n")}
			}
			return cleanDevExec().run(c)
		}
		opts := base
		opts.Exec = fe
		out, code, err := Check(opts)
		if err != nil || code != 1 {
			t.Fatalf("test failure code=%d err=%v\n%s", code, err, out)
		}
		if !strings.Contains(out, "go test failed") {
			t.Fatalf("test finding missing:\n%s", out)
		}
	})

	t.Run("fast skips go test", func(t *testing.T) {
		fe := cleanDevExec()
		opts := base
		opts.Exec = fe
		opts.Fast = true
		_, code, err := Check(opts)
		if err != nil || code != 0 {
			t.Fatalf("check --fast code=%d err=%v", code, err)
		}
		for _, c := range fe.calls {
			if c.name == "go" && len(c.args) > 0 && c.args[0] == "test" {
				t.Fatalf("--fast must skip go test: %+v", c.args)
			}
		}
	})
}

func TestCheckTestFailureVsBuildErrorClassification(t *testing.T) {
	dir := devModuleDir(t)
	base := Options{
		Dir: dir, Config: filepath.Join(dir, ".golangci.yml"),
		Env: []string{"PATH=/bin"}, Format: "json",
	}
	for _, tc := range []struct {
		name string
		cmd  func(Options) (string, int, error)
	}{
		{"check", Check},
		{"verify", Verify},
		{"test", Test},
		{"test-race", TestRace},
	} {
		t.Run(tc.name+"/real test failure exit 1", func(t *testing.T) {
			fe := cleanDevExec()
			fe.run = func(c call) Result {
				if c.name == "go" && len(c.args) > 0 && c.args[0] == "test" {
					return Result{ExitCode: 1, Stdout: []byte(
						`{"Action":"output","Output":"--- FAIL: TestAdd (0.00s)\n"}` + "\n" +
							`{"Action":"fail","Package":"example.com/m"}` + "\n")}
				}
				return cleanDevExec().run(c)
			}
			opts := base
			opts.Exec = fe
			out, code, err := tc.cmd(opts)
			if err != nil || code != 1 {
				t.Fatalf("%s real test failure code=%d err=%v\n%s", tc.name, code, err, out)
			}
		})
		t.Run(tc.name+"/build error exit 2", func(t *testing.T) {
			fe := cleanDevExec()
			fe.run = func(c call) Result {
				if c.name == "go" && len(c.args) > 0 && c.args[0] == "test" {
					return Result{ExitCode: 1, Stdout: []byte(
						`{"Action":"build-output","Output":"# example.com/m\n"}` + "\n" +
							`{"Action":"build-output","Output":"./x.go:3:1: undefined: nope\n"}` + "\n" +
							`{"Action":"build-fail"}` + "\n" +
							`{"Action":"fail","Package":"example.com/m","FailedBuild":"example.com/m"}` + "\n")}
				}
				return cleanDevExec().run(c)
			}
			opts := base
			opts.Exec = fe
			out, code, err := tc.cmd(opts)
			if code != 2 || err == nil {
				t.Fatalf("%s build error code=%d err=%v want exit 2\n%s", tc.name, code, err, out)
			}
		})
	}
	t.Run("exit greater than one fails closed", func(t *testing.T) {
		fe := cleanDevExec()
		fe.run = func(c call) Result {
			if c.name == "go" && len(c.args) > 0 && c.args[0] == "test" {
				return Result{ExitCode: 3, Stderr: []byte("tool crashed")}
			}
			return cleanDevExec().run(c)
		}
		opts := base
		opts.Exec = fe
		_, code, err := Test(opts)
		if code != 2 || err == nil {
			t.Fatalf("exit 3 code=%d err=%v want 2", code, err)
		}
	})
}

func TestGofmtSkipsNestedModulesAndIgnoredDirs(t *testing.T) {
	dir := devModuleDir(t)
	evalDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	subDir := filepath.Join(evalDir, "sub")
	// Unformatted owned file in the parent module, plus unformatted files in
	// a nested module, vendor/, and testdata/.
	write(t, filepath.Join(dir, "owned.go"), "package m\nfunc  Owned() {}\n")
	write(t, filepath.Join(dir, "sub", "go.mod"), "module example.com/sub\n\ngo 1.26.0\n")
	write(t, filepath.Join(dir, "sub", "sub.go"), "package sub\nfunc  Sub() {}\n")
	write(t, filepath.Join(dir, "vendor", "v", "v.go"), "package v\nfunc  V() {}\n")
	write(t, filepath.Join(dir, "testdata", "t.go"), "package t\nfunc  T() {}\n")
	fe := cleanDevExec()
	fe.run = func(c call) Result {
		if c.name == "gofmt" {
			var out []string
			for _, a := range c.args {
				if a == "-l" {
					continue
				}
				if c.dir == evalDir && a == "owned.go" {
					out = append(out, a)
				}
				if c.dir == subDir && a == "sub.go" {
					out = append(out, a)
				}
			}
			if len(out) > 0 {
				return Result{ExitCode: 0, Stdout: []byte(strings.Join(out, "\n") + "\n")}
			}
			return Result{ExitCode: 0}
		}
		return cleanDevExec().run(c)
	}
	opts := Options{
		Dir: dir, Config: filepath.Join(dir, ".golangci.yml"),
		Env: []string{"PATH=/bin"}, Format: "json", Exec: fe, Fast: true,
	}
	out, code, err := Check(opts)
	if err != nil || code != 1 {
		t.Fatalf("check code=%d err=%v\n%s", code, err, out)
	}
	var rootGofmt *call
	for i := range fe.calls {
		if fe.calls[i].name == "gofmt" && fe.calls[i].dir == evalDir {
			rootGofmt = &fe.calls[i]
		}
	}
	if rootGofmt == nil {
		t.Fatal("root module gofmt did not run")
	}
	joined := strings.Join(rootGofmt.args, " ")
	for _, bad := range []string{"sub", "vendor", "testdata"} {
		if strings.Contains(joined, bad) {
			t.Fatalf("root gofmt must not receive %q: %v", bad, rootGofmt.args)
		}
	}
	if !strings.Contains(joined, "owned.go") {
		t.Fatalf("gofmt args missing owned.go: %v", rootGofmt.args)
	}

	// --multi-module off on parent must not report/fail on nested module's
	// unformatted file: format the owned file so the parent is clean.
	write(t, filepath.Join(dir, "owned.go"), "package m\n\nfunc Owned() {}\n")
	fe2 := cleanDevExec()
	fe2.run = func(c call) Result {
		if c.name == "gofmt" {
			var out []string
			for _, a := range c.args {
				// Only the nested module's unformatted file would be listed.
				if c.dir == subDir && a == "sub.go" {
					out = append(out, a)
				}
			}
			if len(out) > 0 {
				return Result{ExitCode: 0, Stdout: []byte(strings.Join(out, "\n") + "\n")}
			}
			return Result{ExitCode: 0}
		}
		return cleanDevExec().run(c)
	}
	opts.Exec = fe2
	opts.MultiModule = "off"
	out, code, err = Check(opts)
	if err != nil || code != 0 {
		t.Fatalf("multi-module off must ignore nested module gofmt: code=%d err=%v\n%s", code, err, out)
	}
	if strings.Contains(out, "sub/sub.go") || strings.Contains(out, "sub.go") {
		t.Fatalf("nested module unformatted file leaked:\n%s", out)
	}
	for _, c := range fe2.calls {
		if c.name == "gofmt" && c.dir != evalDir {
			t.Fatalf("multi-module off must only run gofmt in parent module: dir=%s args=%v", c.dir, c.args)
		}
	}
}

func TestVerifyRunsArchCheckOnceAndRaceTests(t *testing.T) {
	dir := devModuleDir(t)
	write(t, filepath.Join(dir, "archcheck.yaml"), "version: 1\n")
	bin := dummyBin(t)
	var archCalls, vetCalls, unitTests, raceTests int
	fe := &fakeExec{run: func(c call) Result {
		switch c.name {
		case "archcheck":
			archCalls++
			return Result{ExitCode: 0, Stdout: []byte(`{}`)}
		case "go":
			if len(c.args) > 0 {
				switch c.args[0] {
				case "vet":
					vetCalls++
				case "test":
					if hasArg(c.args, "-race") {
						raceTests++
					} else {
						unitTests++
					}
					if hasArg(c.args, "-json") != true {
						t.Errorf("go test must use -json: %v", c.args)
					}
				}
			}
			return Result{ExitCode: 0}
		default:
			return cleanDevExec().run(c)
		}
	}}
	opts := Options{
		Dir: dir, Config: filepath.Join(dir, ".golangci.yml"),
		ArchcheckConfig: filepath.Join(dir, "archcheck.yaml"), ArchcheckBin: bin,
		Env: []string{"PATH=/bin"}, Format: "json", Exec: fe,
	}
	out, code, err := Verify(opts)
	if err != nil || code != 0 {
		t.Fatalf("verify code=%d err=%v\n%s", code, err, out)
	}
	if archCalls != 1 || vetCalls != 1 || unitTests != 1 || raceTests != 1 {
		t.Fatalf("unexpected call counts: arch=%d vet=%d unit=%d race=%d", archCalls, vetCalls, unitTests, raceTests)
	}

	// Blocking arch finding fails verify with exit 1.
	fe.run = func(c call) Result {
		switch c.name {
		case "archcheck":
			archCalls++
			archJSON := fmt.Sprintf(`{"example.com/m/domain":{"ctorbypass":[{"posn":%q,"message":"[ARCH001] ctorbypass: bypass"}]}}`,
				filepath.Join(dir, "domain", "x.go")+":2:1")
			return Result{ExitCode: 0, Stdout: []byte(archJSON)}
		default:
			return cleanDevExec().run(c)
		}
	}
	out, code, err = Verify(opts)
	if err != nil || code != 1 {
		t.Fatalf("verify blocking arch code=%d err=%v\n%s", code, err, out)
	}
	if !strings.Contains(out, "ctorbypass") || !strings.Contains(out, `"severity": "blocking"`) {
		t.Fatalf("verify missing blocking arch finding:\n%s", out)
	}
}

func TestTestAndTestRacePropagateTagsAndQuotedGOFLAGS(t *testing.T) {
	dir := devModuleDir(t)
	for _, tc := range []struct {
		name string
		race bool
		cmd  func(Options) (string, int, error)
	}{
		{"test", false, Test},
		{"test-race", true, TestRace},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fe := cleanDevExec()
			opts := Options{
				Dir: dir, Tags: "integration", Format: "json", Exec: fe,
				Env: []string{"PATH=/bin", "GOFLAGS=-mod=readonly -gcflags='all=-N -l'"},
			}
			out, code, err := tc.cmd(opts)
			if err != nil || code != 0 {
				t.Fatalf("%s code=%d err=%v\n%s", tc.name, code, err, out)
			}
			goCall := fe.last("go")
			if goCall == nil {
				t.Fatal("go did not run")
			}
			if !hasArg(goCall.args, "-tags=integration") {
				t.Fatalf("args missing -tags: %v", goCall.args)
			}
			if hasArg(goCall.args, "-race") != tc.race {
				t.Fatalf("race flag mismatch: %v", goCall.args)
			}
			if got, want := envValue(goCall.env, "GOFLAGS"), "-mod=readonly -gcflags='all=-N -l' -tags=integration"; got != want {
				t.Fatalf("GOFLAGS = %q, want %q", got, want)
			}
		})
	}
}

func TestDevCommandsFailClosedOnCoverageProblems(t *testing.T) {
	// Partial go.work (omits nested module).
	repo := t.TempDir()
	write(t, filepath.Join(repo, "go.mod"), "module example.com/root\n\ngo 1.26.0\n")
	write(t, filepath.Join(repo, "app.go"), "package root\n")
	write(t, filepath.Join(repo, "sub", "go.mod"), "module example.com/sub\n\ngo 1.26.0\n")
	write(t, filepath.Join(repo, "sub", "main.go"), "package main\n")
	write(t, filepath.Join(repo, "go.work"), "go 1.26.0\n\nuse .\n")
	for _, tc := range []struct {
		name string
		cmd  func(Options) (string, int, error)
	}{
		{"check", Check},
		{"verify", Verify},
		{"test", Test},
		{"test-race", TestRace},
	} {
		fe := cleanDevExec()
		_, code, err := tc.cmd(Options{Dir: repo, Env: []string{"PATH=/bin"}, Exec: fe, Format: "json"})
		if code != 2 || err == nil || !strings.Contains(err.Error(), "go.work") {
			t.Errorf("%s partial go.work code=%d err=%v", tc.name, code, err)
		}
	}

	// Orphan .go file under a repo without root go.mod.
	orphanRepo := t.TempDir()
	write(t, filepath.Join(orphanRepo, "sub", "go.mod"), "module example.com/sub\n\ngo 1.26.0\n")
	write(t, filepath.Join(orphanRepo, "sub", "main.go"), "package main\n")
	write(t, filepath.Join(orphanRepo, "orphan.go"), "package root\n")
	for _, tc := range []struct {
		name string
		cmd  func(Options) (string, int, error)
	}{
		{"check", Check},
		{"test", Test},
	} {
		fe := cleanDevExec()
		_, code, err := tc.cmd(Options{Dir: orphanRepo, Env: []string{"PATH=/bin"}, Exec: fe, Format: "json"})
		if code != 2 || err == nil || !strings.Contains(err.Error(), "orphan.go") {
			t.Errorf("%s orphan code=%d err=%v", tc.name, code, err)
		}
	}
}

func TestDiffGateOnlyChangeSingleJSON(t *testing.T) {
	repo := t.TempDir()
	gitCmd(t, repo, "init", "-q", ".")
	write(t, filepath.Join(repo, "go.mod"), "module example.com/m\n\ngo 1.26.0\n")
	write(t, filepath.Join(repo, ".golangci.yml"), "version: \"2\"\n")
	write(t, filepath.Join(repo, "app.go"), "package m\n\nfunc Add(a, b int) int { return a + b }\n")
	gitCmd(t, repo, "add", "-A")
	gitCmd(t, repo, "commit", "-qm", "base")
	base := gitCmd(t, repo, "rev-parse", "HEAD")

	// Gate-only edit: no .go changes at all.
	write(t, filepath.Join(repo, ".golangci.yml"), "version: \"2\"\n# edited\n")
	fe := &fakeExec{run: func(c call) Result {
		t.Fatalf("no Go files changed, tool must not run: %s %v", c.name, c.args)
		return Result{ExitCode: 2}
	}}
	opts := Options{
		Dir: repo, Base: base, Config: filepath.Join(repo, ".golangci.yml"),
		AllowParallelRunners: true, Format: "json", Exec: fe,
	}
	out, code, err := Diff(opts)
	if err != nil || code != 0 {
		t.Fatalf("gate-only diff code=%d err=%v\n%s", code, err, out)
	}
	var rep struct {
		Command      string              `json:"command"`
		Findings     []json.RawMessage   `json:"findings"`
		GateChecked  bool                `json:"gate_checked"`
		GateFindings []reportGateFinding `json:"gate_findings"`
	}
	rep.GateFindings = nil
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("gate-only diff is not one valid JSON document: %v\n%s", err, out)
	}
	if rep.Command != "diff" || !rep.GateChecked {
		t.Fatalf("unexpected report: %+v", rep)
	}
	if len(rep.Findings) != 0 {
		t.Fatalf("gate-only diff must have no lint findings: %+v", rep.Findings)
	}
	foundConfig := false
	for _, g := range rep.GateFindings {
		if g.Tag == "GATE-CONFIG" && g.File == ".golangci.yml" && g.High {
			foundConfig = true
		}
	}
	if !foundConfig {
		t.Fatalf("missing GATE-CONFIG gate finding: %+v\n%s", rep.GateFindings, out)
	}

	// --fail-on-gate exits 1 on the same gate-only change.
	opts.FailOnGate = true
	out, code, err = Diff(opts)
	if err != nil || code != 1 {
		t.Fatalf("fail-on-gate code=%d err=%v\n%s", code, err, out)
	}
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("fail-on-gate JSON invalid: %v\n%s", err, out)
	}

	// --no-gate-integrity skips gate collection.
	opts.FailOnGate = false
	opts.NoGateIntegrity = true
	out, code, err = Diff(opts)
	if err != nil || code != 0 {
		t.Fatalf("no-gate-integrity code=%d err=%v\n%s", code, err, out)
	}
	var skipped struct {
		GateChecked  bool                `json:"gate_checked"`
		GateFindings []reportGateFinding `json:"gate_findings"`
	}
	if err := json.Unmarshal([]byte(out), &skipped); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	if skipped.GateChecked || len(skipped.GateFindings) != 0 {
		t.Fatalf("no-gate-integrity should skip gate: %+v", skipped)
	}
}

type reportGateFinding struct {
	Tag  string `json:"tag"`
	File string `json:"file"`
	Line int    `json:"line"`
	Text string `json:"text"`
	High bool   `json:"high"`
}

func TestDiffGoViolationPlusGateEditSingleJSON(t *testing.T) {
	repo := t.TempDir()
	gitCmd(t, repo, "init", "-q", ".")
	write(t, filepath.Join(repo, "go.mod"), "module example.com/m\n\ngo 1.26.0\n")
	write(t, filepath.Join(repo, ".golangci.yml"), "version: \"2\"\n")
	write(t, filepath.Join(repo, "app.go"), "package m\n\nfunc Add(a, b int) int { return a + b }\n")
	gitCmd(t, repo, "add", "-A")
	gitCmd(t, repo, "commit", "-qm", "base")
	base := gitCmd(t, repo, "rev-parse", "HEAD")

	write(t, filepath.Join(repo, ".golangci.yml"), "version: \"2\"\n# edited\n")
	write(t, filepath.Join(repo, "app.go"), "package m\n\nfunc Add(a, b int) int { return a + b }\n\nfunc Bad() {\n\tunchecked()\n}\n")
	fe := &fakeExec{run: func(c call) Result {
		if c.name == "golangci-lint" {
			return Result{ExitCode: 1, Stdout: []byte(`{"Issues":[{"FromLinter":"errcheck","Text":"unchecked","Pos":{"Filename":"app.go","Line":6,"Column":2}}]}`)}
		}
		return Result{ExitCode: 1, Err: os.ErrNotExist}
	}}
	out, code, err := Diff(Options{
		Dir: repo, Base: base, Config: filepath.Join(repo, ".golangci.yml"),
		AllowParallelRunners: true, Format: "json", Exec: fe,
	})
	if err != nil || code != 1 {
		t.Fatalf("diff code=%d err=%v\n%s", code, err, out)
	}
	var rep struct {
		Findings     []struct{ Rule, Tool string } `json:"findings"`
		GateFindings []reportGateFinding           `json:"gate_findings"`
	}
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("diff must be one valid JSON document: %v\n%s", err, out)
	}
	if len(rep.Findings) != 1 || rep.Findings[0].Rule != "errcheck" {
		t.Fatalf("findings = %+v", rep.Findings)
	}
	if len(rep.GateFindings) == 0 {
		t.Fatalf("missing gate findings: %s", out)
	}
}

func TestDiffCleanGoChangeNoGateFindings(t *testing.T) {
	repo := t.TempDir()
	gitCmd(t, repo, "init", "-q", ".")
	write(t, filepath.Join(repo, "go.mod"), "module example.com/m\n\ngo 1.26.0\n")
	write(t, filepath.Join(repo, ".golangci.yml"), "version: \"2\"\n")
	write(t, filepath.Join(repo, "app.go"), "package m\n\nfunc Add(a, b int) int { return a + b }\n")
	gitCmd(t, repo, "add", "-A")
	gitCmd(t, repo, "commit", "-qm", "base")
	base := gitCmd(t, repo, "rev-parse", "HEAD")

	write(t, filepath.Join(repo, "app.go"), "package m\n\nfunc Add(a, b int) int { return a + b }\n\nfunc Sub(a, b int) int { return a - b }\n")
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
		t.Fatalf("clean diff code=%d err=%v\n%s", code, err, out)
	}
	var rep struct {
		Findings     []json.RawMessage   `json:"findings"`
		GateChecked  bool                `json:"gate_checked"`
		GateFindings []reportGateFinding `json:"gate_findings"`
	}
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	if !rep.GateChecked || len(rep.GateFindings) != 0 || len(rep.Findings) != 0 {
		t.Fatalf("clean diff must have empty findings and gate_findings: %+v\n%s", rep, out)
	}
	if !strings.Contains(out, `"gate_findings": []`) {
		t.Fatalf("clean diff JSON must serialize empty gate_findings array:\n%s", out)
	}
}

func TestTestRaceCGOUnavailableFailsClosed(t *testing.T) {
	dir := devModuleDir(t)
	for _, tc := range []struct {
		name string
		cmd  func(Options) (string, int, error)
	}{
		{"test-race", TestRace},
		{"verify", Verify},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fe := cleanDevExec()
			fe.run = func(c call) Result {
				if c.name == "go" && len(c.args) > 0 && c.args[0] == "test" && hasArg(c.args, "-race") {
					return Result{ExitCode: 1, Stderr: []byte("go: -race requires cgo; enable cgo by setting CGO_ENABLED=1\n")}
				}
				return cleanDevExec().run(c)
			}
			opts := Options{
				Dir: dir, Config: filepath.Join(dir, ".golangci.yml"),
				Env: []string{"PATH=/bin"}, Format: "json", Exec: fe,
			}
			_, code, err := tc.cmd(opts)
			if code != 2 || err == nil {
				t.Fatalf("CGO_ENABLED=0 race failure code=%d err=%v, want exit 2", code, err)
			}
			for _, want := range []string{"CGO_ENABLED=1", "C compiler"} {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("error missing %q: %v", want, err)
				}
			}
		})
	}
}

func TestDevCommandsAgentStatusMatchesExit(t *testing.T) {
	dir := devModuleDir(t)
	write(t, filepath.Join(dir, "archcheck.yaml"), "version: 1\nboundaries:\n  - name: general\n    from: [\"**/m\"]\n    deny_imports: [\"net/http\"]\n    severity: advisory\n    reason: test\n")
	bin := dummyBin(t)

	cmds := []struct {
		name string
		run  func(Options) (string, int, error)
	}{
		{"check", Check},
		{"verify", Verify},
		{"test", Test},
		{"test-race", TestRace},
	}

	for _, tc := range cmds {
		t.Run(tc.name+"/clean PASS 0", func(t *testing.T) {
			opts := Options{
				Dir: dir, Config: filepath.Join(dir, ".golangci.yml"),
				ArchcheckConfig: filepath.Join(dir, "archcheck.yaml"), ArchcheckBin: bin,
				Env: []string{"PATH=/bin"}, Format: "agent", Exec: cleanDevExec(),
			}
			out, code, err := tc.run(opts)
			if err != nil || code != 0 {
				t.Fatalf("%s clean code=%d err=%v\n%s", tc.name, code, err, out)
			}
			assertAgentHeader(t, out, "PASS", tc.name, 0, 0, 0, 0)
		})

		t.Run(tc.name+"/test failure FAIL 1", func(t *testing.T) {
			fe := cleanDevExec()
			fe.run = func(c call) Result {
				if c.name == "go" && len(c.args) > 0 && c.args[0] == "test" {
					return Result{ExitCode: 1, Stdout: []byte(
						`{"Action":"output","Output":"--- FAIL: TestAdd (0.00s)\n"}` + "\n" +
							`{"Action":"fail","Package":"example.com/m"}` + "\n")}
				}
				return cleanDevExec().run(c)
			}
			opts := Options{
				Dir: dir, Config: filepath.Join(dir, ".golangci.yml"),
				ArchcheckConfig: filepath.Join(dir, "archcheck.yaml"), ArchcheckBin: bin,
				Env: []string{"PATH=/bin"}, Format: "agent", Exec: fe,
			}
			out, code, err := tc.run(opts)
			if err != nil || code != 1 {
				t.Fatalf("%s test failure code=%d err=%v\n%s", tc.name, code, err, out)
			}
			wantBlocking := 1
			if tc.name == "verify" {
				// verify runs both unit tests and -race tests.
				wantBlocking = 2
			}
			assertAgentHeader(t, out, "FAIL", tc.name, wantBlocking, 0, 0, 0)
		})

		for _, reportOnly := range []bool{false, true} {
			name := fmt.Sprintf("%s/fatal build error FAIL 2 reportOnly=%t", tc.name, reportOnly)
			t.Run(name, func(t *testing.T) {
				fe := cleanDevExec()
				fe.run = func(c call) Result {
					if c.name == "go" && len(c.args) > 0 && c.args[0] == "test" {
						return Result{ExitCode: 1, Stdout: []byte(
							`{"Action":"build-fail"}` + "\n" +
								`{"Action":"fail","Package":"example.com/m","FailedBuild":"example.com/m"}` + "\n")}
					}
					return cleanDevExec().run(c)
				}
				opts := Options{
					Dir: dir, Config: filepath.Join(dir, ".golangci.yml"),
					ArchcheckConfig: filepath.Join(dir, "archcheck.yaml"), ArchcheckBin: bin,
					Env: []string{"PATH=/bin"}, Format: "agent", ReportOnly: reportOnly, Exec: fe,
				}
				out, code, err := tc.run(opts)
				if code != 2 || err == nil {
					t.Fatalf("%s fatal code=%d err=%v want exit 2\n%s", name, code, err, out)
				}
				assertAgentHeader(t, out, "FAIL", tc.name, 0, 0, 0, 0)
			})
		}
	}

	t.Run("verify advisory policy and race unavailable with report-only", func(t *testing.T) {
		advExec := func() *fakeExec {
			return &fakeExec{run: func(c call) Result {
				if c.name == "archcheck" {
					archJSON := fmt.Sprintf(`{"example.com/m":{"domainboundary":[{"posn":%q,"message":"[ARCH004] [advisory] domainboundary (general): bad"}]}}`,
						filepath.Join(dir, "x.go")+":1:1")
					return Result{ExitCode: 0, Stdout: []byte(archJSON)}
				}
				return cleanDevExec().run(c)
			}}
		}
		opts := Options{
			Dir: dir, Config: filepath.Join(dir, ".golangci.yml"),
			ArchcheckConfig: filepath.Join(dir, "archcheck.yaml"), ArchcheckBin: bin,
			Env: []string{"PATH=/bin"}, Format: "agent", Exec: advExec(),
		}
		out, code, err := Verify(opts)
		if err != nil || code != 0 {
			t.Fatalf("verify advisory default code=%d err=%v\n%s", code, err, out)
		}
		assertAgentHeader(t, out, "PASS", "verify", 0, 1, 0, 0)

		opts.FailOnAdvisory = true
		opts.Exec = advExec()
		out, code, err = Verify(opts)
		if err != nil || code != 1 {
			t.Fatalf("verify advisory fail-on-advisory code=%d err=%v\n%s", code, err, out)
		}
		assertAgentHeader(t, out, "FAIL", "verify", 0, 1, 0, 0)

		feRace := cleanDevExec()
		feRace.run = func(c call) Result {
			if c.name == "go" && len(c.args) > 0 && c.args[0] == "test" && hasArg(c.args, "-race") {
				return Result{ExitCode: 1, Stderr: []byte("go: -race requires cgo; enable cgo by setting CGO_ENABLED=1\n")}
			}
			return cleanDevExec().run(c)
		}
		for _, tc := range []struct {
			name string
			run  func(Options) (string, int, error)
		}{
			{"test-race", TestRace},
			{"verify", Verify},
		} {
			roOpts := Options{
				Dir: dir, Config: filepath.Join(dir, ".golangci.yml"),
				ArchcheckConfig: filepath.Join(dir, "archcheck.yaml"), ArchcheckBin: bin,
				Env: []string{"PATH=/bin"}, Format: "agent", ReportOnly: true, Exec: feRace,
			}
			out, code, err = tc.run(roOpts)
			if code != 2 || err == nil {
				t.Fatalf("%s race unavailable report-only code=%d err=%v want 2\n%s", tc.name, code, err, out)
			}
			assertAgentHeader(t, out, "FAIL", tc.name, 0, 0, 0, 0)
		}
	})
}
