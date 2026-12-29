package runner

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	kitassets "github.com/trems/go-engineering-kit"
	"github.com/trems/go-engineering-kit/kit/internal/report"
	"github.com/trems/go-engineering-kit/kit/internal/version"
)

func evidenceFakeExec(glVersion, acVersion Result, glIssues string) (*fakeExec, *int, *int) {
	var glProbes, acProbes int
	fe := &fakeExec{run: func(c call) Result {
		switch c.name {
		case "golangci-lint":
			if len(c.args) == 1 && (c.args[0] == "--version" || c.args[0] == "version") {
				glProbes++
				return glVersion
			}
			if glIssues == "" {
				glIssues = `{"Issues":[]}`
			}
			return Result{ExitCode: 0, Stdout: []byte(glIssues)}
		case "archcheck":
			if len(c.args) == 1 && c.args[0] == "-version" {
				acProbes++
				return acVersion
			}
			return Result{ExitCode: 0, Stdout: []byte(`{}`)}
		default:
			return Result{ExitCode: 1, Err: os.ErrNotExist}
		}
	}}
	return fe, &glProbes, &acProbes
}

func runAuditJSON(t *testing.T, opts Options) (*report.Report, int) {
	t.Helper()
	opts.Format = "json"
	out, code, err := Audit(opts)
	if err != nil {
		t.Fatalf("audit err=%v\n%s", err, out)
	}
	var rep report.Report
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("invalid audit json: %v\n%s", err, out)
	}
	return &rep, code
}

func assertSHA256Hex(t *testing.T, got, label string) {
	t.Helper()
	if len(got) != 64 {
		t.Fatalf("%s len=%d, want 64 (%q)", label, len(got), got)
	}
	for i := 0; i < len(got); i++ {
		c := got[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			t.Fatalf("%s not lowercase hex: %q", label, got)
		}
	}
}

func setupEvidenceRepo(t *testing.T, withArchcheck bool) (dir, glCfg, acCfg, acBin string) {
	t.Helper()
	dir = t.TempDir()
	write(t, filepath.Join(dir, "go.mod"), "module example.com/m\n\ngo 1.26.0\n")
	write(t, filepath.Join(dir, "x.go"), "package m\n")
	glCfg = filepath.Join(dir, ".golangci.yml")
	write(t, glCfg, "version: \"2\"\n")
	if withArchcheck {
		acCfg = filepath.Join(dir, "archcheck.yaml")
		write(t, acCfg, "version: 1\n")
		acBin = dummyBin(t)
	}
	return dir, glCfg, acCfg, acBin
}

func TestAuditEvidenceFieldsAndEmbeddedProfile(t *testing.T) {
	t.Run("disk configs and archcheck", func(t *testing.T) {
		dir, glCfg, acCfg, acBin := setupEvidenceRepo(t, true)
		glVer := Result{Stdout: []byte("\n  golangci-lint has version 2.16.0 built with go1.27.4  \nsecond line\n")}
		acVer := Result{Stdout: []byte("archcheck 0.4.0-dev (commit abc, built now, go1.27.4)\n")}
		fe, glProbes, acProbes := evidenceFakeExec(glVer, acVer, "")
		toolEnv := []string{"PATH=/bin", "HOME=/tmp"}

		rep, code := runAuditJSON(t, Options{
			Dir:             dir,
			Config:          glCfg,
			ArchcheckConfig: acCfg,
			ArchcheckBin:    acBin,
			Env:             toolEnv,
			Exec:            fe,
		})
		if code != 0 {
			t.Fatalf("code=%d, want 0", code)
		}
		if !rep.Complete {
			t.Fatalf("complete=false, want true")
		}
		if *glProbes != 1 || *acProbes != 1 {
			t.Fatalf("probe counts gl=%d ac=%d, want 1/1", *glProbes, *acProbes)
		}
		glWant, err := os.ReadFile(glCfg)
		if err != nil {
			t.Fatal(err)
		}
		acWant, err := os.ReadFile(acCfg)
		if err != nil {
			t.Fatal(err)
		}
		if got := rep.ConfigDigests[".:golangci-lint"]; got != sha256Hex(glWant) {
			t.Fatalf("golangci-lint digest=%q want=%q", got, sha256Hex(glWant))
		}
		if got := rep.ConfigDigests[".:archcheck"]; got != sha256Hex(acWant) {
			t.Fatalf("archcheck digest=%q want=%q", got, sha256Hex(acWant))
		}
		assertSHA256Hex(t, rep.PolicyDigest, "policy_digest")
		cur := version.Current()
		if rep.Versions["gek"] != cur.Version {
			t.Fatalf("versions[gek]=%q want=%q", rep.Versions["gek"], cur.Version)
		}
		if rep.Versions["gek_commit"] != cur.Commit {
			t.Fatalf("versions[gek_commit]=%q want=%q", rep.Versions["gek_commit"], cur.Commit)
		}
		if rep.Versions["go"] != runtime.Version() {
			t.Fatalf("versions[go]=%q want=%q", rep.Versions["go"], runtime.Version())
		}
		effGOOS, effGOARCH, effCGO := effectiveGoEnv(t, toolEnv)
		if want := effGOOS + "/" + effGOARCH; rep.Versions["go_platform"] != want {
			t.Fatalf("versions[go_platform]=%q want=%q (effective go env)", rep.Versions["go_platform"], want)
		}
		if got := rep.Versions["cgo_enabled"]; got != effCGO {
			t.Fatalf("versions[cgo_enabled]=%q want=%q (effective go env)", got, effCGO)
		}
		if got := rep.Versions["golangci-lint"]; got != "golangci-lint has version 2.16.0 built with go1.27.4" {
			t.Fatalf("versions[golangci-lint]=%q", got)
		}
		if got := rep.Versions["archcheck"]; got != "archcheck 0.4.0-dev (commit abc, built now, go1.27.4)" {
			t.Fatalf("versions[archcheck]=%q", got)
		}
	})

	t.Run("built-in archcheck populates version banner without extra probe", func(t *testing.T) {
		dir, glCfg, acCfg, _ := setupEvidenceRepo(t, true)
		var archCalls int
		var versionProbes int
		fe := &fakeExec{run: func(c call) Result {
			if c.name == "golangci-lint" {
				if len(c.args) == 1 && (c.args[0] == "--version" || c.args[0] == "version") {
					return Result{Stdout: []byte("golangci-lint 2.16.0\n")}
				}
				return Result{ExitCode: 0, Stdout: []byte(`{"Issues":[]}`)}
			}
			if len(c.args) > 0 && c.args[0] == "archcheck" {
				if len(c.args) == 2 && c.args[1] == "-version" {
					versionProbes++
					return Result{Stdout: []byte("unexpected-probe\n")}
				}
				archCalls++
				return Result{ExitCode: 0, Stdout: []byte(`{}`)}
			}
			return Result{ExitCode: 1, Err: os.ErrNotExist}
		}}
		rep, code := runAuditJSON(t, Options{
			Dir:             dir,
			Config:          glCfg,
			ArchcheckConfig: acCfg,
			Env:             []string{"PATH=/bin", "HOME=/tmp"},
			Exec:            fe,
		})
		if code != 0 {
			t.Fatalf("code=%d, want 0", code)
		}
		if archCalls != 1 {
			t.Fatalf("built-in archcheck calls=%d, want 1", archCalls)
		}
		if versionProbes != 0 {
			t.Fatalf("built-in archcheck should not spawn -version probe, got %d", versionProbes)
		}
		if got, want := rep.Versions["archcheck"], version.ArchcheckBanner(); got != want {
			t.Fatalf("versions[archcheck]=%q want=%q", got, want)
		}
	})

	t.Run("embedded profile without archcheck", func(t *testing.T) {
		dir := t.TempDir()
		write(t, filepath.Join(dir, "go.mod"), "module example.com/m\n\ngo 1.26.0\n")
		write(t, filepath.Join(dir, "x.go"), "package m\n")
		fe, glProbes, acProbes := evidenceFakeExec(
			Result{Stdout: []byte("golangci-lint 2.16.0\n")},
			Result{Stdout: []byte("archcheck 0.4.0\n")},
			"",
		)
		rep, code := runAuditJSON(t, Options{
			Dir:     dir,
			Profile: "strict",
			Env:     []string{"PATH=/bin", "HOME=/tmp"},
			Exec:    fe,
		})
		if code != 0 {
			t.Fatalf("code=%d, want 0", code)
		}
		if !rep.Complete {
			t.Fatalf("complete=false, want true")
		}
		if *glProbes != 1 || *acProbes != 0 {
			t.Fatalf("probe counts gl=%d ac=%d, want 1/0", *glProbes, *acProbes)
		}
		embedded, err := kitassets.ProfileConfig("strict")
		if err != nil {
			t.Fatal(err)
		}
		if got := rep.ConfigDigests[".:golangci-lint"]; got != sha256Hex(embedded) {
			t.Fatalf("embedded digest=%q want=%q", got, sha256Hex(embedded))
		}
		if _, ok := rep.ConfigDigests[".:archcheck"]; ok {
			t.Fatalf("unexpected archcheck digest: %v", rep.ConfigDigests)
		}
		if _, ok := rep.Versions["archcheck"]; ok {
			t.Fatalf("unexpected archcheck version: %v", rep.Versions)
		}
		if rep.Versions["golangci-lint"] != "golangci-lint 2.16.0" {
			t.Fatalf("versions[golangci-lint]=%q", rep.Versions["golangci-lint"])
		}
	})
}

func TestAuditTextFormatSkipsVersionProbes(t *testing.T) {
	dir, glCfg, acCfg, acBin := setupEvidenceRepo(t, true)
	fe, glProbes, acProbes := evidenceFakeExec(
		Result{Stdout: []byte("golangci-lint 2.16.0\n")},
		Result{Stdout: []byte("archcheck 0.4.0\n")},
		"",
	)
	out, code, err := Audit(Options{
		Dir:             dir,
		Config:          glCfg,
		ArchcheckConfig: acCfg,
		ArchcheckBin:    acBin,
		Format:          "text",
		Env:             []string{"PATH=/bin", "HOME=/tmp"},
		Exec:            fe,
	})
	if err != nil || code != 0 {
		t.Fatalf("audit text code=%d err=%v\n%s", code, err, out)
	}
	if *glProbes != 0 || *acProbes != 0 {
		t.Fatalf("text format should skip probes, got gl=%d ac=%d", *glProbes, *acProbes)
	}
	if len(fe.calls) != 2 {
		t.Fatalf("text format calls=%d, want 2: %+v", len(fe.calls), fe.calls)
	}
}

func TestAuditEvidenceDigestsSensitivityAndDeterminism(t *testing.T) {
	dir, glCfg, acCfg, acBin := setupEvidenceRepo(t, true)
	sevCfg := filepath.Join(dir, "severity.yaml")
	write(t, sevCfg, "version: 1\nrules:\n  revive: advisory\n")

	baseOpts := Options{
		Dir:             dir,
		Config:          glCfg,
		ArchcheckConfig: acCfg,
		ArchcheckBin:    acBin,
		Profile:         "standard",
		MultiModule:     "auto",
		Tags:            "integration,e2e",
		SeverityConfig:  sevCfg,
		RuleSeverity:    []string{"revive=audit", "ARCH002=off"},
		Env:             []string{"PATH=/bin", "HOME=/tmp"},
	}

	run := func(o Options) *report.Report {
		t.Helper()
		fe, _, _ := evidenceFakeExec(
			Result{Stdout: []byte("golangci-lint 2.16.0\n")},
			Result{Stdout: []byte("archcheck 0.4.0\n")},
			"",
		)
		o.Exec = fe
		rep, code := runAuditJSON(t, o)
		if code != 0 {
			t.Fatalf("code=%d, want 0", code)
		}
		return rep
	}

	base := run(baseOpts)

	// Reordering rules/tags and duplicating tags yields identical digests.
	reordered := baseOpts
	reordered.RuleSeverity = []string{"ARCH002=off", "revive=audit"}
	reordered.Tags = "e2e,integration,e2e"
	repReordered := run(reordered)
	if repReordered.PolicyDigest != base.PolicyDigest {
		t.Fatalf("reordered policy_digest=%q want=%q", repReordered.PolicyDigest, base.PolicyDigest)
	}
	if repReordered.ConfigDigests[".:golangci-lint"] != base.ConfigDigests[".:golangci-lint"] {
		t.Fatalf("golangci digest drifted on identical config")
	}

	// Single-byte change in .golangci.yml changes its digest.
	write(t, glCfg, "version: \"2\" \n")
	if got := run(baseOpts).ConfigDigests[".:golangci-lint"]; got == base.ConfigDigests[".:golangci-lint"] {
		t.Fatalf("golangci digest unchanged after single-byte edit")
	}

	// Single-byte change in archcheck.yaml changes its digest.
	write(t, acCfg, "version: 1 \n")
	if got := run(baseOpts).ConfigDigests[".:archcheck"]; got == base.ConfigDigests[".:archcheck"] {
		t.Fatalf("archcheck digest unchanged after single-byte edit")
	}

	// Single-byte change in severity config changes policy_digest.
	write(t, sevCfg, "version: 1\nrules:\n  revive: advisory \n")
	if got := run(baseOpts).PolicyDigest; got == base.PolicyDigest {
		t.Fatalf("policy_digest unchanged after severity-config byte edit")
	}
	// Restore severity config for remaining policy comparisons.
	write(t, sevCfg, "version: 1\nrules:\n  revive: advisory\n")

	for _, tc := range []struct {
		name   string
		mutate func(*Options)
	}{
		{"rule_severity", func(o *Options) { o.RuleSeverity = []string{"revive=blocking", "ARCH002=off"} }},
		{"tags", func(o *Options) { o.Tags = "integration" }},
		{"profile", func(o *Options) { o.Profile = "strict" }},
		{"multi_module", func(o *Options) { o.MultiModule = "off" }},
		{"fail_on_advisory", func(o *Options) { o.FailOnAdvisory = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := baseOpts
			tc.mutate(&o)
			if got := run(o).PolicyDigest; got == base.PolicyDigest {
				t.Fatalf("policy_digest unchanged after changing %s", tc.name)
			}
		})
	}
}

func TestAuditEvidenceDefaultProfileMatchesExplicitStandard(t *testing.T) {
	dir, glCfg, _, _ := setupEvidenceRepo(t, false)
	fe, _, _ := evidenceFakeExec(Result{Stdout: []byte("gl 2.16\n")}, Result{}, "")
	repDefault, code := runAuditJSON(t, Options{
		Dir:    dir,
		Config: glCfg,
		Env:    []string{"PATH=/bin", "HOME=/tmp"},
		Exec:   fe,
	})
	if code != 0 {
		t.Fatalf("code=%d, want 0", code)
	}
	repExplicit, code := runAuditJSON(t, Options{
		Dir:         dir,
		Config:      glCfg,
		Profile:     "standard",
		MultiModule: "auto",
		Env:         []string{"PATH=/bin", "HOME=/tmp"},
		Exec:        fe,
	})
	if code != 0 {
		t.Fatalf("code=%d, want 0", code)
	}
	if repDefault.PolicyDigest != repExplicit.PolicyDigest {
		t.Fatalf("default policy_digest=%q != explicit=%q", repDefault.PolicyDigest, repExplicit.PolicyDigest)
	}
}

func TestAuditProbeFailureDoesNotAlterExitCode(t *testing.T) {
	dir, glCfg, acCfg, acBin := setupEvidenceRepo(t, true)
	fe, _, _ := evidenceFakeExec(
		Result{ExitCode: 2, Err: os.ErrNotExist},
		Result{ExitCode: 1, Stderr: []byte("boom")},
		`{"Issues":[]}`,
	)
	toolEnv := []string{"PATH=/bin", "HOME=/tmp"}
	rep, code := runAuditJSON(t, Options{
		Dir:             dir,
		Config:          glCfg,
		ArchcheckConfig: acCfg,
		ArchcheckBin:    acBin,
		Env:             toolEnv,
		Exec:            fe,
	})
	if code != 0 {
		t.Fatalf("probe failure changed exit code: got %d, want 0", code)
	}
	if !rep.Complete {
		t.Fatalf("complete=false, want true")
	}
	if _, ok := rep.Versions["golangci-lint"]; ok {
		t.Fatalf("expected golangci-lint version omitted on probe failure, got %q", rep.Versions["golangci-lint"])
	}
	if _, ok := rep.Versions["archcheck"]; ok {
		t.Fatalf("expected archcheck version omitted on probe failure, got %q", rep.Versions["archcheck"])
	}
	cur := version.Current()
	if rep.Versions["gek"] != cur.Version || rep.Versions["go"] != runtime.Version() {
		t.Fatalf("unexpected static versions: %v", rep.Versions)
	}
	if rep.Versions["gek_commit"] != cur.Commit {
		t.Fatalf("versions[gek_commit]=%q want=%q", rep.Versions["gek_commit"], cur.Commit)
	}
	effGOOS, effGOARCH, effCGO := effectiveGoEnv(t, toolEnv)
	if want := effGOOS + "/" + effGOARCH; rep.Versions["go_platform"] != want {
		t.Fatalf("versions[go_platform]=%q want=%q (effective go env)", rep.Versions["go_platform"], want)
	}
	if got := rep.Versions["cgo_enabled"]; got != effCGO {
		t.Fatalf("versions[cgo_enabled]=%q want=%q (effective go env)", got, effCGO)
	}

	// Blocking finding still exits 1 when probes fail.
	feBlock := &fakeExec{run: func(c call) Result {
		if c.name == "golangci-lint" {
			if len(c.args) == 1 && c.args[0] == "--version" {
				return Result{ExitCode: 1, Err: os.ErrNotExist}
			}
			return Result{ExitCode: 1, Stdout: []byte(`{"Issues":[{"FromLinter":"errcheck","Text":"unchecked","Pos":{"Filename":"x.go","Line":1,"Column":1}}]}`)}
		}
		return Result{ExitCode: 0, Stdout: []byte(`{}`)}
	}}
	repBlock, code := runAuditJSON(t, Options{
		Dir:          dir,
		Config:       glCfg,
		ArchcheckBin: acBin,
		Env:          []string{"PATH=/bin", "HOME=/tmp"},
		Exec:         feBlock,
	})
	if code != 1 {
		t.Fatalf("code=%d, want 1", code)
	}
	if !repBlock.Complete {
		t.Fatalf("complete=false, want true")
	}
	if _, ok := repBlock.Versions["golangci-lint"]; ok {
		t.Fatalf("expected golangci-lint version omitted, got %q", repBlock.Versions["golangci-lint"])
	}
}

func TestAuditEvidenceMultiModuleProbesOnce(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "go.mod"), "module example.com/root\n\ngo 1.26.0\n")
	write(t, filepath.Join(root, "a.go"), "package root\n")
	write(t, filepath.Join(root, "archcheck.yaml"), "version: 1\n")
	write(t, filepath.Join(root, "sub", "go.mod"), "module example.com/sub\n\ngo 1.26.0\n")
	write(t, filepath.Join(root, "sub", "b.go"), "package sub\n")
	write(t, filepath.Join(root, "sub", ".golangci.yml"), "version: \"2\"\n# sub\n")
	write(t, filepath.Join(root, "sub", "archcheck.yaml"), "version: 1\n# sub\n")
	acBin := dummyBin(t)

	fe, glProbes, acProbes := evidenceFakeExec(
		Result{Stdout: []byte("golangci-lint 2.16.0\n")},
		Result{Stdout: []byte("archcheck 0.4.0\n")},
		"",
	)
	rep, code := runAuditJSON(t, Options{
		Dir:          root,
		Profile:      "standard",
		ArchcheckBin: acBin,
		Env:          []string{"PATH=/bin", "HOME=/tmp"},
		Exec:         fe,
	})
	if code != 0 {
		t.Fatalf("code=%d, want 0", code)
	}
	if *glProbes != 1 || *acProbes != 1 {
		t.Fatalf("probe counts gl=%d ac=%d, want 1/1", *glProbes, *acProbes)
	}
	if len(rep.ConfigDigests) != 4 {
		t.Fatalf("config_digests=%v, want 4 entries", rep.ConfigDigests)
	}
	if rep.ConfigDigests[".:golangci-lint"] == rep.ConfigDigests["sub:golangci-lint"] {
		t.Fatalf("expected distinct golangci digests across modules")
	}
	if rep.ConfigDigests[".:archcheck"] == rep.ConfigDigests["sub:archcheck"] {
		t.Fatalf("expected distinct archcheck digests across modules")
	}
}

func TestEvidenceHelpers(t *testing.T) {
	if _, err := configDigest(filepath.Join(t.TempDir(), "missing.yml")); err == nil {
		t.Fatal("expected error for missing config file")
	}
	if _, err := configDigest(embeddedConfigPrefix + "nonexistent"); err == nil {
		t.Fatal("expected error for missing embedded profile")
	}
	if _, err := policyDigest(Options{SeverityConfig: filepath.Join(t.TempDir(), "missing.yml")}, nil); err == nil {
		t.Fatal("expected error for missing severity config file")
	}
	long := strings.Repeat("v", maxVersionLen+40)
	if got := firstTrimmedLine("\n  \n  "+long+"\nignored", maxVersionLen); len(got) != maxVersionLen {
		t.Fatalf("firstTrimmedLine len=%d, want %d", len(got), maxVersionLen)
	}
	if got := firstTrimmedLine("  \n\t\n", maxVersionLen); got != "" {
		t.Fatalf("expected empty line, got %q", got)
	}
	for _, f := range []string{"json", "gitlab", "sarif", "summary"} {
		if !shouldProbeVersions(f) {
			t.Fatalf("shouldProbeVersions(%q)=false, want true", f)
		}
	}
	for _, f := range []string{"text", "markdown", ""} {
		if shouldProbeVersions(f) {
			t.Fatalf("shouldProbeVersions(%q)=true, want false", f)
		}
	}
}

// Cross-target and cgo-toggled audits must record the effective build
// environment (`go env`), not the gek binary's own darwin/arm64 target
// (Codex P1 #1). The overrides ride Options.Env: the probe now runs under the
// same env as the analyzed tools (p.baseEnv()).
func TestAuditVersionsReflectEffectiveGoEnv(t *testing.T) {
	dir, glCfg, _, _ := setupEvidenceRepo(t, false)
	fe, _, _ := evidenceFakeExec(Result{Stdout: []byte("golangci-lint 2.16.0\n")}, Result{}, "")
	rep, code := runAuditJSON(t, Options{
		Dir:     dir,
		Config:  glCfg,
		Profile: "strict",
		Env:     []string{"PATH=/bin", "HOME=/tmp", "GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=0"},
		Exec:    fe,
	})
	if code != 0 {
		t.Fatalf("code=%d, want 0", code)
	}
	if got := rep.Versions["go_platform"]; got != "linux/amd64" {
		t.Fatalf("versions[go_platform]=%q, want the effective target linux/amd64", got)
	}
	if got := rep.Versions["cgo_enabled"]; got != "0" {
		t.Fatalf("versions[cgo_enabled]=%q, want the effective CGO_ENABLED 0", got)
	}
}

// effectiveGoEnv returns the effective GOOS/GOARCH/CGO_ENABLED the way the
// runner's probe sees them: straight from the go tool under env (the same
// slice the test passes as Options.Env), never runtime.GOOS.
func effectiveGoEnv(t *testing.T, env []string) (goos, goarch, cgo string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "env", "-json", "GOOS", "GOARCH", "CGO_ENABLED")
	cmd.Env = env
	raw, err := cmd.Output()
	if err != nil {
		t.Fatalf("go env: %v", err)
	}
	var envOut struct {
		GOOS       string `json:"GOOS"`
		GOARCH     string `json:"GOARCH"`
		CGOEnabled string `json:"CGO_ENABLED"`
	}
	if err := json.Unmarshal(raw, &envOut); err != nil {
		t.Fatalf("parse go env output: %v", err)
	}
	return envOut.GOOS, envOut.GOARCH, envOut.CGOEnabled
}

// A failing go env probe must fail closed (exit 2), never fall back to
// runtime.GOOS/runtime.GOARCH.
func TestAuditGoEnvProbeFailureFailsClosed(t *testing.T) {
	dir, glCfg, _, _ := setupEvidenceRepo(t, false)
	stubBin := filepath.Join(t.TempDir(), "bin")
	if err := os.MkdirAll(stubBin, 0o755); err != nil {
		t.Fatal(err)
	}
	// A go stub that fails so the probe cannot produce a platform stamp.
	write(t, filepath.Join(stubBin, "go"), "#!/bin/sh\nexit 3\n")
	if err := os.Chmod(filepath.Join(stubBin, "go"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", stubBin)
	fe, _, _ := evidenceFakeExec(Result{Stdout: []byte("golangci-lint 2.16.0\n")}, Result{}, "")
	out, code, err := Audit(Options{
		Dir:     dir,
		Config:  glCfg,
		Profile: "strict",
		Format:  "json",
		Env:     []string{"PATH=" + stubBin, "HOME=/tmp"},
		Exec:    fe,
	})
	if code != 2 || err == nil {
		t.Fatalf("go env probe failure must fail closed: code=%d err=%v\n%s", code, err, out)
	}
	if !strings.Contains(err.Error(), "go env probe") {
		t.Fatalf("expected go env probe error, got: %v", err)
	}

	// The probe helper fails closed on unparseable go env output too — it
	// must never guess a platform from runtime.GOOS/runtime.GOARCH.
	badBin := t.TempDir()
	write(t, filepath.Join(badBin, "go"), "#!/bin/sh\necho not-json\n")
	if err := os.Chmod(filepath.Join(badBin, "go"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", badBin)
	if _, _, _, probeErr := probeGoEnv(context.Background(), dir, nil); probeErr == nil {
		t.Fatal("probeGoEnv must fail on unparseable go env output")
	}
}
