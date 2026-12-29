package runner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/trems/go-engineering-kit/kit/internal/projectcfg"
)

func sha256Text(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func initGitWithCommit(t *testing.T, dir string) string {
	t.Helper()
	run := func(args ...string) string {
		cmd := exec.CommandContext(context.Background(), "git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-q")
	run("add", ".")
	run("commit", "-q", "-m", "init")
	return run("rev-parse", "HEAD")
}

func TestProjectCfgTagsClearingAcrossTools(t *testing.T) {
	dir, glCfg, acCfg, acBin := setupEvidenceRepo(t, true)
	write(t, filepath.Join(dir, "main.go"), "package main\nfunc main() {}\n")
	write(t, filepath.Join(dir, "gek.yaml"), "version: 1\ntags: []\n")

	env := []string{
		"PATH=/bin",
		"HOME=/tmp",
		"KIT_GO_TAGS=fromkit",
		"GOFLAGS=-mod=readonly -gcflags='all=-N -l' -ldflags=-tags=keep -tags=old --tags foo",
	}

	fe := &fakeExec{run: func(c call) Result {
		if c.name == "golangci-lint" {
			if len(c.args) > 0 && c.args[0] == "--version" {
				return Result{Stdout: []byte("gl 2.16\n")}
			}
			return Result{Stdout: []byte(`{"Issues":[]}`)}
		}
		if c.name == "gofmt" {
			return Result{}
		}
		if c.name == "go" {
			return Result{}
		}
		return Result{Stdout: []byte("{}")}
	}}

	_, code, err := Verify(Options{
		Dir:             dir,
		Config:          glCfg,
		ArchcheckConfig: acCfg,
		ArchcheckBin:    acBin,
		Env:             env,
		Exec:            fe,
	})
	if err != nil || code != 0 {
		t.Fatalf("verify code=%d err=%v", code, err)
	}

	seenTools := map[string]bool{}
	for _, c := range fe.calls {
		switch c.name {
		case "golangci-lint", "go", filepath.Base(acBin):
		default:
			continue
		}
		if len(c.args) > 0 && (c.args[0] == "--version" || c.args[0] == "-version") {
			continue
		}
		seenTools[c.name] = true
		gf := envValue(c.env, "GOFLAGS")
		if strings.Contains(gf, "-tags=old") || strings.Contains(gf, "--tags foo") || strings.Contains(gf, "-tags=fromkit") {
			t.Fatalf("tool %s (%v) leaked inherited tags in GOFLAGS=%q", c.name, c.args, gf)
		}
		if !strings.Contains(gf, "-mod=readonly") || !strings.Contains(gf, "-gcflags='all=-N -l'") || !strings.Contains(gf, "-ldflags=-tags=keep") {
			t.Fatalf("tool %s lost unrelated quoted GOFLAGS tokens: %q", c.name, gf)
		}
		for _, a := range c.args {
			if strings.HasPrefix(a, "--build-tags=") || strings.HasPrefix(a, "-tags=") {
				t.Fatalf("tool %s received unexpected tag flag %q", c.name, a)
			}
		}
	}
	for _, want := range []string{"golangci-lint", "go", filepath.Base(acBin)} {
		if !seenTools[want] {
			t.Fatalf("expected tool %s to be invoked; saw %v", want, seenTools)
		}
	}

	// Invalid bare "[]" archcheck output must fail closed (not treated as clean).
	feBad := &fakeExec{run: func(c call) Result {
		if c.name == "golangci-lint" {
			return Result{Stdout: []byte(`{"Issues":[]}`)}
		}
		if c.name == filepath.Base(acBin) {
			return Result{Stdout: []byte("[]")}
		}
		return Result{}
	}}
	if _, code, err := CheckArchitecture(Options{
		Dir:             dir,
		ArchcheckConfig: acCfg,
		ArchcheckBin:    acBin,
		Env:             []string{"PATH=/bin", "HOME=/tmp"},
		Exec:            feBad,
	}); err == nil || code != 2 {
		t.Fatalf("bare [] archcheck stdout must fail closed (exit 2), got code=%d err=%v", code, err)
	}

	// Non-empty project tags replace conflicting KIT_GO_TAGS / GOFLAGS tags.
	write(t, filepath.Join(dir, "gek.yaml"), "version: 1\ntags: [projtag]\n")
	fe.calls = nil
	_, code, err = Check(Options{
		Dir:    dir,
		Config: glCfg,
		Env:    env,
		Exec:   fe,
	})
	if err != nil || code != 0 {
		t.Fatalf("check with non-empty project tags code=%d err=%v", code, err)
	}
	for _, c := range fe.calls {
		if c.name == "golangci-lint" {
			if gf := envValue(c.env, "GOFLAGS"); strings.Contains(gf, "-tags=old") || strings.Contains(gf, "--tags foo") {
				t.Fatalf("golangci-lint leaked conflicting GOFLAGS tags: %q", gf)
			}
		}
		if c.name == "go" && len(c.args) > 0 && (c.args[0] == "vet" || c.args[0] == "test") {
			if gf := envValue(c.env, "GOFLAGS"); !strings.Contains(gf, "-tags=projtag") || strings.Contains(gf, "-tags=old") {
				t.Fatalf("go %v got unexpected GOFLAGS=%q", c.args, gf)
			}
		}
	}

	// Quoted GOFLAGS -tags tokens (which Go itself activates) must also be stripped
	// while unrelated quoted tokens survive.
	quotedEnv := []string{
		"PATH=/bin",
		"HOME=/tmp",
		`GOFLAGS="-tags=myprobe" "-tags" "otherprobe" -gcflags='all=-N -l' -ldflags=-tags=keep`,
	}
	write(t, filepath.Join(dir, "gek.yaml"), "version: 1\ntags: []\n")
	fe.calls = nil
	if _, code, err := Check(Options{Dir: dir, Config: glCfg, Env: quotedEnv, Exec: fe}); err != nil || code != 0 {
		t.Fatalf("check quoted GOFLAGS tags=[] code=%d err=%v", code, err)
	}
	for _, c := range fe.calls {
		if c.name != "golangci-lint" && c.name != "go" {
			continue
		}
		gf := envValue(c.env, "GOFLAGS")
		if strings.Contains(gf, "myprobe") || strings.Contains(gf, "otherprobe") {
			t.Fatalf("tool %s leaked quoted GOFLAGS tags: %q", c.name, gf)
		}
		if !strings.Contains(gf, "-gcflags='all=-N -l'") || !strings.Contains(gf, "-ldflags=-tags=keep") {
			t.Fatalf("tool %s lost unrelated quoted GOFLAGS tokens: %q", c.name, gf)
		}
	}
	write(t, filepath.Join(dir, "gek.yaml"), "version: 1\ntags: [projtag]\n")
	fe.calls = nil
	if _, code, err := Check(Options{Dir: dir, Config: glCfg, Env: quotedEnv, Exec: fe}); err != nil || code != 0 {
		t.Fatalf("check quoted GOFLAGS tags=[projtag] code=%d err=%v", code, err)
	}
	for _, c := range fe.calls {
		if c.name == "go" && len(c.args) > 0 && (c.args[0] == "vet" || c.args[0] == "test") {
			gf := envValue(c.env, "GOFLAGS")
			if strings.Contains(gf, "myprobe") || strings.Contains(gf, "otherprobe") || !strings.Contains(gf, "-tags=projtag") {
				t.Fatalf("go %v leaked/dropped quoted GOFLAGS tags: %q", c.args, gf)
			}
		}
	}

	// Explicit CLI --tags="" also clears project non-empty tags + env fallbacks.
	write(t, filepath.Join(dir, "gek.yaml"), "version: 1\ntags: [projtag]\n")
	fe.calls = nil
	_, code, err = Check(Options{
		Dir:    dir,
		Config: glCfg,
		Env:    env,
		Exec:   fe,
		Tags:   "",
		Set:    projectcfg.Presence{Tags: true},
	})
	if err != nil || code != 0 {
		t.Fatalf("check with explicit empty --tags code=%d err=%v", code, err)
	}
	for _, c := range fe.calls {
		if c.name != "golangci-lint" && c.name != "go" {
			continue
		}
		gf := envValue(c.env, "GOFLAGS")
		if strings.Contains(gf, "-tags=old") || strings.Contains(gf, "projtag") || strings.Contains(gf, "fromkit") {
			t.Fatalf("explicit --tags=\"\" leaked tags to %s: GOFLAGS=%q", c.name, gf)
		}
	}
}

func TestProjectCfgAuditDigestsAndComparability(t *testing.T) {
	dir, glCfg, _, _ := setupEvidenceRepo(t, false)
	fe, _, _ := evidenceFakeExec(Result{Stdout: []byte("gl 2.16\n")}, Result{}, "")
	baseOpts := Options{
		Dir:    dir,
		Config: glCfg,
		Env:    []string{"PATH=/bin", "HOME=/tmp"},
		Exec:   fe,
	}

	// Absent project config must NOT invent project:gek digest.
	repAbsent, code := runAuditJSON(t, baseOpts)
	if code != 0 {
		t.Fatalf("absent code=%d", code)
	}
	if _, exists := repAbsent.ConfigDigests["project:gek"]; exists {
		t.Fatalf("absent config must not emit project:gek digest: %+v", repAbsent.ConfigDigests)
	}

	// Present project config records SHA-256 of raw bytes under project:gek.
	cfg1 := "version: 1\nprofile: standard\nfail_on_gate: false\n"
	write(t, filepath.Join(dir, "gek.yaml"), cfg1)
	rep1, code := runAuditJSON(t, baseOpts)
	if code != 0 {
		t.Fatalf("present code=%d", code)
	}
	if got := rep1.ConfigDigests["project:gek"]; got != sha256Text(cfg1) {
		t.Fatalf("project:gek=%q want %q", got, sha256Text(cfg1))
	}
	for k := range rep1.ConfigDigests {
		if strings.Contains(k, string(filepath.Separator)) {
			t.Fatalf("config_digests key must not contain absolute/machine path: %q", k)
		}
	}
	if rep1.PolicyDigest == repAbsent.PolicyDigest {
		t.Fatalf("policy_digest must reflect project config presence")
	}

	// Comment-only edit changes both project:gek raw-byte digest and policy_digest.
	cfgComment := "version: 1\n# comment\nprofile: standard\nfail_on_gate: false\n"
	write(t, filepath.Join(dir, "gek.yaml"), cfgComment)
	repComment, code := runAuditJSON(t, baseOpts)
	if code != 0 {
		t.Fatalf("comment code=%d", code)
	}
	if repComment.ConfigDigests["project:gek"] == rep1.ConfigDigests["project:gek"] {
		t.Fatalf("comment-only edit must change project:gek digest")
	}
	if repComment.PolicyDigest == rep1.PolicyDigest {
		t.Fatalf("comment-only edit must change policy_digest")
	}

	// Changing fail_on_gate in gek.yaml changes policy_digest in audit.
	cfgGate := "version: 1\nprofile: standard\nfail_on_gate: true\n"
	write(t, filepath.Join(dir, "gek.yaml"), cfgGate)
	repGate, code := runAuditJSON(t, baseOpts)
	if code != 0 {
		t.Fatalf("gate code=%d", code)
	}
	if repGate.PolicyDigest == rep1.PolicyDigest {
		t.Fatalf("fail_on_gate change must change audit policy_digest")
	}

	// CLI override changes policy_digest while keeping raw project:gek digest.
	overrideOpts := baseOpts
	overrideOpts.Profile = "strict"
	overrideOpts.Set = projectcfg.Presence{Profile: true}
	repOverride, code := runAuditJSON(t, overrideOpts)
	if code != 0 {
		t.Fatalf("override code=%d", code)
	}
	if repOverride.ConfigDigests["project:gek"] != repGate.ConfigDigests["project:gek"] {
		t.Fatalf("CLI override must not alter raw project:gek digest")
	}
	if repOverride.PolicyDigest == repGate.PolicyDigest {
		t.Fatalf("CLI override must change policy_digest")
	}
	if repOverride.Context == nil || repOverride.Context.Profile != "strict" {
		t.Fatalf("audit context must reflect resolved profile, got %+v", repOverride.Context)
	}

	// Relocated checkout with identical raw bytes & policy yields identical digests.
	dir2, glCfg2, _, _ := setupEvidenceRepo(t, false)
	if data, err := os.ReadFile(glCfg); err == nil {
		write(t, glCfg2, string(data))
	}
	write(t, filepath.Join(dir2, "gek.yaml"), cfgGate)
	repReloc, code := runAuditJSON(t, Options{
		Dir:    dir2,
		Config: glCfg2,
		Env:    []string{"PATH=/bin", "HOME=/tmp"},
		Exec:   fe,
	})
	if code != 0 {
		t.Fatalf("reloc code=%d", code)
	}
	if repReloc.ConfigDigests["project:gek"] != repGate.ConfigDigests["project:gek"] ||
		repReloc.PolicyDigest != repGate.PolicyDigest {
		t.Fatalf("relocated checkout digests drifted: %+v vs %+v", repReloc.PolicyDigest, repGate.PolicyDigest)
	}
}

func TestProjectCfgFailOnGateAndOverrideInDiff(t *testing.T) {
	dir, glCfg, _, _ := setupEvidenceRepo(t, false)
	write(t, filepath.Join(dir, "main.go"), "package main\nfunc main() {}\n")
	write(t, filepath.Join(dir, "gek.yaml"), "version: 1\nfail_on_gate: true\n")
	base := initGitWithCommit(t, dir)

	// Edit a protected gate file (gek.yaml comment) -> High GATE-CONFIG finding.
	write(t, filepath.Join(dir, "gek.yaml"), "version: 1\nfail_on_gate: true\n# touched\n")
	fe, _, _ := evidenceFakeExec(Result{}, Result{}, "")

	// Project fail_on_gate: true -> exit 1.
	_, code, err := Diff(Options{
		Dir:    dir,
		Base:   base,
		Config: glCfg,
		Env:    []string{"PATH=/bin", "HOME=/tmp"},
		Exec:   fe,
		Format: "json",
	})
	if err != nil {
		t.Fatalf("diff err: %v", err)
	}
	if code != 1 {
		t.Fatalf("project fail_on_gate: true want exit 1, got %d", code)
	}

	// Explicit --fail-on-gate=false overrides project true -> exit 0.
	_, code, err = Diff(Options{
		Dir:        dir,
		Base:       base,
		Config:     glCfg,
		Env:        []string{"PATH=/bin", "HOME=/tmp"},
		Exec:       fe,
		Format:     "json",
		FailOnGate: false,
		Set:        projectcfg.Presence{FailOnGate: true},
	})
	if err != nil {
		t.Fatalf("diff override err: %v", err)
	}
	if code != 0 {
		t.Fatalf("explicit --fail-on-gate=false want exit 0, got %d", code)
	}
}

func TestProjectCfgFailOnAdvisoryAndSeverityOverride(t *testing.T) {
	dir, glCfg, _, _ := setupEvidenceRepo(t, false)
	write(t, filepath.Join(dir, "main.go"), "package main\nfunc main() {}\n")
	sevPath := filepath.Join(dir, "sev.yaml")
	write(t, sevPath, "version: 1\nrules:\n  revive: advisory\n")
	write(t, filepath.Join(dir, "gek.yaml"), "version: 1\nseverity_config: sev.yaml\nfail_on_advisory: true\n")

	fe := &fakeExec{run: func(c call) Result {
		if c.name == "golangci-lint" {
			if len(c.args) > 0 && c.args[0] == "--version" {
				return Result{Stdout: []byte("gl 2.16\n")}
			}
			return Result{
				ExitCode: 1,
				Stdout:   []byte(`{"Issues":[{"FromLinter":"revive","Text":"doc","Pos":{"Filename":"main.go","Line":1,"Column":1}}]}`),
			}
		}
		return Result{}
	}}

	// Project fail_on_advisory: true + sev.yaml -> revive is advisory, exits 1.
	rep, code := runAuditJSON(t, Options{
		Dir:    dir,
		Config: glCfg,
		Env:    []string{"PATH=/bin", "HOME=/tmp"},
		Exec:   fe,
	})
	if code != 1 || rep.Summary.Advisory != 1 {
		t.Fatalf("project fail_on_advisory: true want exit 1 advisory=1, got code=%d summary=%+v", code, rep.Summary)
	}

	// Explicit --fail-on-advisory=false overrides project true -> exits 0 (advisory still 1).
	rep, code = runAuditJSON(t, Options{
		Dir:            dir,
		Config:         glCfg,
		Env:            []string{"PATH=/bin", "HOME=/tmp"},
		Exec:           fe,
		FailOnAdvisory: false,
		Set:            projectcfg.Presence{FailOnAdvisory: true},
	})
	if code != 0 || rep.Summary.Advisory != 1 {
		t.Fatalf("explicit --fail-on-advisory=false want exit 0 advisory=1, got code=%d summary=%+v", code, rep.Summary)
	}

	// Explicit --severity-config="" clears project severity file -> revive reverts to blocking.
	rep, code = runAuditJSON(t, Options{
		Dir:            dir,
		Config:         glCfg,
		Env:            []string{"PATH=/bin", "HOME=/tmp"},
		Exec:           fe,
		SeverityConfig: "",
		FailOnAdvisory: false,
		Set:            projectcfg.Presence{SeverityConfig: true, FailOnAdvisory: true},
	})
	if code != 1 || rep.Summary.Blocking != 1 || rep.Summary.Advisory != 0 {
		t.Fatalf("explicit --severity-config=\"\" want exit 1 blocking=1 advisory=0, got code=%d summary=%+v", code, rep.Summary)
	}
}

func TestProjectCfgMultiModuleScopeIsolation(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "go.mod"), "module example.com/root\n\ngo 1.24\n")
	write(t, filepath.Join(root, "main.go"), "package main\nfunc main() {}\n")
	write(t, filepath.Join(root, "sub", "go.mod"), "module example.com/sub\n\ngo 1.24\n")
	write(t, filepath.Join(root, "sub", "s.go"), "package sub\n")
	// Child has invalid gek.yaml; root multi-module run must NOT load it.
	write(t, filepath.Join(root, "sub", "gek.yaml"), "version: 99\n")

	fe := &fakeExec{run: func(c call) Result {
		if c.name == "golangci-lint" {
			return Result{Stdout: []byte(`{"Issues":[]}`)}
		}
		return Result{}
	}}

	_, code, err := Check(Options{
		Dir:    root,
		Env:    []string{"PATH=/bin", "HOME=/tmp"},
		Exec:   fe,
		Format: "json",
	})
	if err != nil || code != 0 {
		t.Fatalf("root run must not load child gek.yaml: code=%d err=%v", code, err)
	}

	// Running directly on child DOES load child gek.yaml and fails closed (exit 2).
	_, code, err = Check(Options{
		Dir:    filepath.Join(root, "sub"),
		Env:    []string{"PATH=/bin", "HOME=/tmp"},
		Exec:   fe,
		Format: "json",
	})
	if err == nil || code != 2 {
		t.Fatalf("child run must fail closed on invalid child gek.yaml: code=%d err=%v", code, err)
	}
}

func TestProjectCfgCheckDoesNotEnableAdvisoryOrSeverity(t *testing.T) {
	dir, glCfg, _, _ := setupEvidenceRepo(t, false)
	write(t, filepath.Join(dir, "main.go"), "package main\nfunc main() {}\n")
	sev := filepath.Join(dir, "sev.yaml")
	write(t, sev, "version: 1\nrules:\n  revive: advisory\n")
	write(t, filepath.Join(dir, "gek.yaml"), "version: 1\nseverity_config: sev.yaml\nfail_on_advisory: true\n")

	fe := &fakeExec{run: func(c call) Result {
		if c.name == "golangci-lint" {
			return Result{
				ExitCode: 1,
				Stdout:   []byte(`{"Issues":[{"FromLinter":"revive","Text":"doc","Pos":{"Filename":"main.go","Line":1,"Column":1}}]}`),
			}
		}
		return Result{}
	}}
	// Check ignores severity_config and fail_on_advisory: revive stays blocking (default).
	rep, code := runCheckJSON(t, Options{
		Dir:    dir,
		Config: glCfg,
		Env:    []string{"PATH=/bin", "HOME=/tmp"},
		Exec:   fe,
	})
	if code != 1 {
		t.Fatalf("check code=%d, want 1", code)
	}
	if rep.Summary.Blocking != 1 || rep.Summary.Advisory != 0 {
		t.Fatalf("check must not apply project severity_config; got summary %+v", rep.Summary)
	}
	if !reflect.DeepEqual(rep.Context.FailOnAdvisory, false) {
		t.Fatalf("check must not enable fail_on_advisory; got %+v", rep.Context)
	}
}

func runCheckJSON(t *testing.T, opts Options) (*struct {
	Summary struct {
		Blocking int `json:"blocking"`
		Advisory int `json:"advisory"`
	} `json:"summary"`
	Context struct {
		FailOnAdvisory bool `json:"fail_on_advisory"`
	} `json:"context"`
}, int) {
	t.Helper()
	opts.Format = "json"
	out, code, err := Check(opts)
	if err != nil {
		t.Fatalf("check err: %v\n%s", err, out)
	}
	var doc struct {
		Summary struct {
			Blocking int `json:"blocking"`
			Advisory int `json:"advisory"`
		} `json:"summary"`
		Context struct {
			FailOnAdvisory bool `json:"fail_on_advisory"`
		} `json:"context"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("bad json: %v\n%s", err, out)
	}
	return &doc, code
}
