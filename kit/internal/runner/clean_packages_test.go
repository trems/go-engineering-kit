package runner

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/trems/go-engineering-kit/kit/internal/diff"
	"github.com/trems/go-engineering-kit/kit/internal/projectcfg"
	"github.com/trems/go-engineering-kit/kit/internal/report"
)

func gitRunIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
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

func runDiffJSON(t *testing.T, opts Options) (*report.Report, int) {
	t.Helper()
	opts.Format = "json"
	out, code, err := Diff(opts)
	if err != nil {
		t.Fatalf("diff err: %v\n%s", err, out)
	}
	var rep report.Report
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("invalid diff json: %v\n%s", err, out)
	}
	return &rep, code
}

func hasFinding(rep *report.Report, tool, fileSub string, line int) bool {
	for _, f := range rep.Findings {
		if f.Tool == tool && strings.Contains(f.File, fileSub) && f.Line == line {
			return true
		}
	}
	return false
}

func makeDualToolFake(acBinName, glIssuesJSON, acJSON string) *fakeExec {
	return &fakeExec{run: func(c call) Result {
		if c.name == "golangci-lint" {
			if len(c.args) > 0 && c.args[0] == "--version" {
				return Result{Stdout: []byte("gl 2.16\n")}
			}
			return Result{ExitCode: 1, Stdout: []byte(glIssuesJSON)}
		}
		if c.name == acBinName {
			return Result{Stdout: []byte(acJSON)}
		}
		return Result{}
	}}
}

func setupCleanPackagesRepo(t *testing.T) (dir, glCfg, acCfg, acBin string) {
	t.Helper()
	dir, glCfg, acCfg, acBin = setupEvidenceRepo(t, true)
	write(t, filepath.Join(dir, "internal", "clean", "touched.go"), "package clean\n\nfunc T() {\n\t// line 4\n\t// line 5 old\n}\n")
	write(t, filepath.Join(dir, "internal", "clean", "sibling.go"), "package clean\n\nfunc S() {\n\t// line 4 sibling old\n}\n")
	write(t, filepath.Join(dir, "internal", "untouched", "file.go"), "package untouched\n\nfunc U() {\n\t// line 4 untouched old\n}\n")
	write(t, filepath.Join(dir, "internal", "legacy", "touched.go"), "package legacy\n\nfunc L() {\n\t// line 4\n\t// line 5 old\n}\n")
	return dir, glCfg, acCfg, acBin
}

func TestCleanPackagesMatchedVsUnmatchedAndSiblingExclusion(t *testing.T) {
	dir, glCfg, acCfg, acBin := setupCleanPackagesRepo(t)
	write(t, filepath.Join(dir, "gek.yaml"), "version: 1\nclean_packages:\n  - internal/clean/**\n  - internal/untouched/**\n")
	base := initGitWithCommit(t, dir)

	// Touch line 7 in both internal/clean/touched.go and internal/legacy/touched.go.
	// Leave internal/clean/sibling.go and internal/untouched/file.go untouched.
	write(t, filepath.Join(dir, "internal", "clean", "touched.go"), "package clean\n\nfunc T() {\n\t// line 4\n\t// line 5 old\n\t// line 6\n\t// line 7 new\n}\n")
	write(t, filepath.Join(dir, "internal", "legacy", "touched.go"), "package legacy\n\nfunc L() {\n\t// line 4\n\t// line 5 old\n\t// line 6\n\t// line 7 new\n}\n")

	glJSON := `{"Issues":[
		{"FromLinter":"errcheck","Text":"old clean","Pos":{"Filename":"internal/clean/touched.go","Line":5,"Column":1}},
		{"FromLinter":"errcheck","Text":"new clean","Pos":{"Filename":"internal/clean/touched.go","Line":7,"Column":1}},
		{"FromLinter":"errcheck","Text":"sibling clean","Pos":{"Filename":"internal/clean/sibling.go","Line":4,"Column":1}},
		{"FromLinter":"errcheck","Text":"untouched pkg","Pos":{"Filename":"internal/untouched/file.go","Line":4,"Column":1}},
		{"FromLinter":"errcheck","Text":"old legacy","Pos":{"Filename":"internal/legacy/touched.go","Line":5,"Column":1}},
		{"FromLinter":"errcheck","Text":"new legacy","Pos":{"Filename":"internal/legacy/touched.go","Line":7,"Column":1}}
	]}`
	acJSON := `{"example.com/ev/internal/clean":{"ctorbypass":[
		{"posn":"internal/clean/touched.go:5:1","message":"[ARCH001] old clean"},
		{"posn":"internal/clean/touched.go:7:1","message":"[ARCH001] new clean"},
		{"posn":"internal/clean/sibling.go:4:1","message":"[ARCH001] sibling clean"}
	]},"example.com/ev/internal/untouched":{"ctorbypass":[
		{"posn":"internal/untouched/file.go:4:1","message":"[ARCH001] untouched pkg"}
	]},"example.com/ev/internal/legacy":{"ctorbypass":[
		{"posn":"internal/legacy/touched.go:5:1","message":"[ARCH001] old legacy"},
		{"posn":"internal/legacy/touched.go:7:1","message":"[ARCH001] new legacy"}
	]}}`

	rep, code := runDiffJSON(t, Options{
		Dir:             dir,
		Base:            base,
		Config:          glCfg,
		ArchcheckConfig: acCfg,
		ArchcheckBin:    acBin,
		Env:             []string{"PATH=/bin", "HOME=/tmp"},
		Exec:            makeDualToolFake(filepath.Base(acBin), glJSON, acJSON),
	})
	if code != 1 {
		t.Fatalf("code=%d, want 1", code)
	}

	// Both tools must agree on every single case:
	for _, tool := range []string{"golangci-lint", "archcheck"} {
		if !hasFinding(rep, tool, "internal/clean/touched.go", 5) {
			t.Errorf("%s: expected OLD finding in matched touched file", tool)
		}
		if !hasFinding(rep, tool, "internal/clean/touched.go", 7) {
			t.Errorf("%s: expected NEW finding in matched touched file", tool)
		}
		if hasFinding(rep, tool, "internal/clean/sibling.go", 4) {
			t.Errorf("%s: unchanged sibling file in matched package MUST stay excluded", tool)
		}
		if hasFinding(rep, tool, "internal/untouched/file.go", 4) {
			t.Errorf("%s: untouched matching package MUST stay excluded", tool)
		}
		if hasFinding(rep, tool, "internal/legacy/touched.go", 5) {
			t.Errorf("%s: old finding in unmatched touched legacy file MUST stay filtered", tool)
		}
		if !hasFinding(rep, tool, "internal/legacy/touched.go", 7) {
			t.Errorf("%s: NEW finding in unmatched touched legacy file MUST appear", tool)
		}
	}

	// Empty clean_packages preserves hunk-only behavior.
	write(t, filepath.Join(dir, "gek.yaml"), "version: 1\nclean_packages: []\n")
	repEmpty, _ := runDiffJSON(t, Options{
		Dir:             dir,
		Base:            base,
		Config:          glCfg,
		ArchcheckConfig: acCfg,
		ArchcheckBin:    acBin,
		Env:             []string{"PATH=/bin", "HOME=/tmp"},
		Exec:            makeDualToolFake(filepath.Base(acBin), glJSON, acJSON),
	})
	for _, tool := range []string{"golangci-lint", "archcheck"} {
		if hasFinding(repEmpty, tool, "internal/clean/touched.go", 5) {
			t.Errorf("%s: empty clean_packages must NOT report old finding", tool)
		}
		if !hasFinding(repEmpty, tool, "internal/clean/touched.go", 7) {
			t.Errorf("%s: empty clean_packages must report new finding", tool)
		}
	}

	// Global --whole-files still reports old findings in ALL touched files (even unmatched legacy).
	repWhole, _ := runDiffJSON(t, Options{
		Dir:             dir,
		Base:            base,
		Config:          glCfg,
		ArchcheckConfig: acCfg,
		ArchcheckBin:    acBin,
		WholeFiles:      true,
		Env:             []string{"PATH=/bin", "HOME=/tmp"},
		Exec:            makeDualToolFake(filepath.Base(acBin), glJSON, acJSON),
	})
	for _, tool := range []string{"golangci-lint", "archcheck"} {
		if !hasFinding(repWhole, tool, "internal/legacy/touched.go", 5) {
			t.Errorf("%s: --whole-files must report old finding in legacy file", tool)
		}
		if !hasFinding(repWhole, tool, "internal/clean/touched.go", 5) {
			t.Errorf("%s: --whole-files must report old finding in clean file", tool)
		}
		if hasFinding(repWhole, tool, "internal/clean/sibling.go", 4) {
			t.Errorf("%s: --whole-files must still exclude untouched sibling", tool)
		}
	}
}

func TestCleanPackagesMultiModuleConfigAboveDir(t *testing.T) {
	root := t.TempDir()
	glCfg := filepath.Join(root, ".golangci.yml")
	acCfg := filepath.Join(root, "archcheck.yaml")
	acBin := dummyBin(t)
	write(t, glCfg, "version: \"2\"\n")
	write(t, acCfg, "version: 1\n")

	// Root gek.yaml above --dir services/payments uses module-prefixed paths.
	write(t, filepath.Join(root, "gek.yaml"), "version: 1\nclean_packages:\n  - services/payments/internal/core/**\n  - services/other/internal/core/**\n")
	write(t, filepath.Join(root, "services", "payments", "go.mod"), "module example.com/payments\n\ngo 1.24\n")
	write(t, filepath.Join(root, "services", "payments", "internal", "core", "order.go"), "package core\n// line 2\n// line 3 old\n")
	write(t, filepath.Join(root, "services", "other", "go.mod"), "module example.com/other\n\ngo 1.24\n")
	write(t, filepath.Join(root, "services", "other", "internal", "core", "other.go"), "package core\n// line 2\n// line 3 old\n")
	base := initGitWithCommit(t, root)

	// Edit both modules; run diff scoped to --dir services/payments.
	write(t, filepath.Join(root, "services", "payments", "internal", "core", "order.go"), "package core\n// line 2\n// line 3 old\n// line 4 new\n")
	write(t, filepath.Join(root, "services", "other", "internal", "core", "other.go"), "package core\n// line 2\n// line 3 old\n// line 4 new\n")

	glJSON := `{"Issues":[
		{"FromLinter":"errcheck","Text":"old pay","Pos":{"Filename":"internal/core/order.go","Line":3,"Column":1}},
		{"FromLinter":"errcheck","Text":"old other","Pos":{"Filename":"services/other/internal/core/other.go","Line":3,"Column":1}}
	]}`
	acJSON := `{"example.com/payments/internal/core":{"ctorbypass":[
		{"posn":"internal/core/order.go:3:1","message":"[ARCH001] old pay"}
	]}}`

	rep, code := runDiffJSON(t, Options{
		Dir:             filepath.Join(root, "services", "payments"),
		Base:            base,
		Config:          glCfg,
		ArchcheckConfig: acCfg,
		ArchcheckBin:    acBin,
		Env:             []string{"PATH=/bin", "HOME=/tmp"},
		Exec:            makeDualToolFake(filepath.Base(acBin), glJSON, acJSON),
	})
	if code != 1 {
		t.Fatalf("code=%d, want 1", code)
	}
	for _, tool := range []string{"golangci-lint", "archcheck"} {
		if !hasFinding(rep, tool, "internal/core/order.go", 3) {
			t.Errorf("%s: config above --dir with module prefix must catch old finding in payments (got %+v)", tool, rep.Findings)
		}
	}
	if hasFinding(rep, "golangci-lint", "services/other", 3) {
		t.Errorf("clean_packages must never widen --dir scope into services/other")
	}
}

func TestCleanPackagesGitEdgeCases(t *testing.T) {
	dir, glCfg, acCfg, acBin := setupEvidenceRepo(t, true)
	write(t, filepath.Join(dir, "gek.yaml"), "version: 1\nclean_packages:\n  - internal/clean/**\n")
	// Give each file distinct content so git diff -M pairs renames unambiguously.
	write(t, filepath.Join(dir, "internal", "clean", "del.go"), "package clean\n// unique del marker 1\n")
	write(t, filepath.Join(dir, "internal", "clean", "delonly.go"), "package clean\n// unique delonly marker 2\n// line 3 remove\n")
	write(t, filepath.Join(dir, "internal", "clean", "same_a.go"), "package clean\n// unique same_a marker 3\n")
	write(t, filepath.Join(dir, "internal", "legacy", "same_leg.go"), "package legacy\n// unique same_leg marker 4\n")
	write(t, filepath.Join(dir, "internal", "legacy", "cross_in.go"), "package legacy\n// unique cross_in marker 5\n")
	write(t, filepath.Join(dir, "internal", "clean", "cross_out.go"), "package clean\n// unique cross_out marker 6\n")
	write(t, filepath.Join(dir, "internal", "clean", "copy_src.go"), "package clean\n// unique copy_src marker 7\n")
	base := initGitWithCommit(t, dir)

	// 1. Deleted file in matched package.
	if err := os.Remove(filepath.Join(dir, "internal", "clean", "del.go")); err != nil {
		t.Fatal(err)
	}
	// 2. Deletion-only edit in surviving matched file.
	write(t, filepath.Join(dir, "internal", "clean", "delonly.go"), "package clean\n// unique delonly marker 2\n")
	// 3. Pure same-dir rename inside matched package.
	gitRunIn(t, dir, "mv", "internal/clean/same_a.go", "internal/clean/same_b.go")
	// 4. Pure same-dir rename inside unmatched legacy package.
	gitRunIn(t, dir, "mv", "internal/legacy/same_leg.go", "internal/legacy/same_leg2.go")
	// 5. Cross-dir rename INTO matched package.
	gitRunIn(t, dir, "mv", "internal/legacy/cross_in.go", "internal/clean/cross_in.go")
	// 6. Cross-dir rename OUT OF matched package (still whole-file per existing contract).
	gitRunIn(t, dir, "mv", "internal/clean/cross_out.go", "internal/legacy/cross_out.go")
	// 7. Untracked new Go file outside clean_packages (still whole-file).
	write(t, filepath.Join(dir, "internal", "legacy", "untracked.go"), "package legacy\n// unique untracked marker 8\n")
	// 8. Added copy-like file into legacy dir (treated as new -> whole-file).
	write(t, filepath.Join(dir, "internal", "legacy", "copy_dst.go"), "package legacy\n// unique copy_src marker 7\n")
	gitRunIn(t, dir, "add", "internal/legacy/copy_dst.go")

	glJSON := `{"Issues":[
		{"FromLinter":"errcheck","Text":"deleted","Pos":{"Filename":"internal/clean/del.go","Line":2,"Column":1}},
		{"FromLinter":"errcheck","Text":"delonly","Pos":{"Filename":"internal/clean/delonly.go","Line":2,"Column":1}},
		{"FromLinter":"errcheck","Text":"same matched","Pos":{"Filename":"internal/clean/same_b.go","Line":2,"Column":1}},
		{"FromLinter":"errcheck","Text":"same unmatched","Pos":{"Filename":"internal/legacy/same_leg2.go","Line":2,"Column":1}},
		{"FromLinter":"errcheck","Text":"cross in","Pos":{"Filename":"internal/clean/cross_in.go","Line":2,"Column":1}},
		{"FromLinter":"errcheck","Text":"cross out","Pos":{"Filename":"internal/legacy/cross_out.go","Line":2,"Column":1}},
		{"FromLinter":"errcheck","Text":"untracked","Pos":{"Filename":"internal/legacy/untracked.go","Line":2,"Column":1}},
		{"FromLinter":"errcheck","Text":"copy dst","Pos":{"Filename":"internal/legacy/copy_dst.go","Line":2,"Column":1}}
	]}`
	acJSON := `{"example.com/ev/internal/clean":{"ctorbypass":[
		{"posn":"internal/clean/del.go:2:1","message":"[ARCH001] deleted"},
		{"posn":"internal/clean/delonly.go:2:1","message":"[ARCH001] delonly"},
		{"posn":"internal/clean/same_b.go:2:1","message":"[ARCH001] same matched"},
		{"posn":"internal/clean/cross_in.go:2:1","message":"[ARCH001] cross in"}
	]},"example.com/ev/internal/legacy":{"ctorbypass":[
		{"posn":"internal/legacy/same_leg2.go:2:1","message":"[ARCH001] same unmatched"},
		{"posn":"internal/legacy/cross_out.go:2:1","message":"[ARCH001] cross out"},
		{"posn":"internal/legacy/untracked.go:2:1","message":"[ARCH001] untracked"},
		{"posn":"internal/legacy/copy_dst.go:2:1","message":"[ARCH001] copy dst"}
	]}}`

	rep, code := runDiffJSON(t, Options{
		Dir:             dir,
		Base:            base,
		Config:          glCfg,
		ArchcheckConfig: acCfg,
		ArchcheckBin:    acBin,
		Env:             []string{"PATH=/bin", "HOME=/tmp"},
		Exec:            makeDualToolFake(filepath.Base(acBin), glJSON, acJSON),
	})
	if code != 1 {
		t.Fatalf("code=%d, want 1", code)
	}

	for _, tool := range []string{"golangci-lint", "archcheck"} {
		if hasFinding(rep, tool, "internal/clean/del.go", 2) {
			t.Errorf("%s: deleted file must NOT produce finding", tool)
		}
		if !hasFinding(rep, tool, "internal/clean/delonly.go", 2) {
			t.Errorf("%s: deletion-only surviving matched file MUST be promoted", tool)
		}
		if !hasFinding(rep, tool, "internal/clean/same_b.go", 2) {
			t.Errorf("%s: pure same-dir rename in matched package MUST report whole-file", tool)
		}
		if hasFinding(rep, tool, "internal/legacy/same_leg2.go", 2) {
			t.Errorf("%s: pure same-dir rename in unmatched package MUST stay filtered", tool)
		}
		if !hasFinding(rep, tool, "internal/clean/cross_in.go", 2) {
			t.Errorf("%s: cross-dir rename into matched package MUST report whole-file", tool)
		}
		if !hasFinding(rep, tool, "internal/legacy/cross_out.go", 2) {
			t.Errorf("%s: cross-dir rename out of matched package MUST preserve whole-file contract", tool)
		}
		if !hasFinding(rep, tool, "internal/legacy/untracked.go", 2) {
			t.Errorf("%s: untracked Go file outside clean_packages MUST stay whole-file", tool)
		}
		if !hasFinding(rep, tool, "internal/legacy/copy_dst.go", 2) {
			t.Errorf("%s: copy destination MUST stay whole-file", tool)
		}
	}

	// Verify explicit copy status (IsCopied + IsNewFile) matches destination path.
	copySet := &diff.Set{Files: map[string]*diff.FileChange{
		"internal/clean/copied.go": {
			Path:      "internal/clean/copied.go",
			OldPath:   "internal/legacy/src.go",
			IsCopied:  true,
			IsNewFile: true,
		},
		"internal/legacy/copied.go": {
			Path:      "internal/legacy/copied.go",
			OldPath:   "internal/clean/src.go",
			IsCopied:  true,
			IsNewFile: true,
		},
	}}
	if !copySet.Matches("internal/clean/copied.go", 99, true) {
		t.Errorf("copy into matched path must match whole-file")
	}
	if !copySet.Matches("internal/legacy/copied.go", 99, false) {
		t.Errorf("copy into unmatched path must preserve whole-file contract")
	}
}

func TestCleanPackagesInvalidFailsClosedOnEmptyDiff(t *testing.T) {
	dir, glCfg, _, _ := setupEvidenceRepo(t, false)
	write(t, filepath.Join(dir, "main.go"), "package main\nfunc main() {}\n")
	write(t, filepath.Join(dir, "gek.yaml"), "version: 1\nclean_packages:\n  - ../escape\n")
	base := initGitWithCommit(t, dir)

	toolCalled := false
	fe := &fakeExec{run: func(c call) Result {
		toolCalled = true
		return Result{}
	}}

	_, code, err := Diff(Options{
		Dir:    dir,
		Base:   base,
		Config: glCfg,
		Env:    []string{"PATH=/bin", "HOME=/tmp"},
		Exec:   fe,
		Format: "json",
	})
	if err == nil || code != 2 {
		t.Fatalf("invalid clean_packages on empty diff want exit 2, got code=%d err=%v", code, err)
	}
	if toolCalled {
		t.Fatalf("tools must not run when clean_packages is invalid")
	}

	// Missing base still fails closed (exit 2) with valid clean_packages.
	write(t, filepath.Join(dir, "gek.yaml"), "version: 1\nclean_packages:\n  - internal/clean/**\n")
	if _, code, err := Diff(Options{
		Dir:    dir,
		Base:   "no-such-ref",
		Config: glCfg,
		Env:    []string{"PATH=/bin", "HOME=/tmp"},
		Exec:   fe,
		Format: "json",
	}); err == nil || code != 2 {
		t.Fatalf("missing base want exit 2, got code=%d err=%v", code, err)
	}
}

func TestCleanPackagesAuditFullScopeAndPolicyDigest(t *testing.T) {
	dir, glCfg, _, _ := setupEvidenceRepo(t, false)
	write(t, filepath.Join(dir, "internal", "legacy", "a.go"), "package legacy\nfunc A() {}\n")
	write(t, filepath.Join(dir, "gek.yaml"), "version: 1\nclean_packages:\n  - internal/clean/**\n")

	glJSON := `{"Issues":[{"FromLinter":"errcheck","Text":"legacy issue","Pos":{"Filename":"internal/legacy/a.go","Line":2,"Column":1}}]}`
	fe := makeDualToolFake("", glJSON, "{}")
	opts := Options{
		Dir:    dir,
		Config: glCfg,
		Env:    []string{"PATH=/bin", "HOME=/tmp"},
		Exec:   fe,
	}

	// Audit MUST check all files even when clean_packages only names internal/clean/**.
	rep1, code := runAuditJSON(t, opts)
	if code != 1 || !hasFinding(rep1, "golangci-lint", "internal/legacy/a.go", 2) {
		t.Fatalf("audit must remain full-repo (not diff-scoped): code=%d findings=%+v", code, rep1.Findings)
	}
	if _, ok := rep1.ConfigDigests["project:gek"]; !ok {
		t.Fatalf("audit missing project:gek raw digest: %+v", rep1.ConfigDigests)
	}

	// Changing clean_packages changes policy_digest and makes reports non-comparable.
	write(t, filepath.Join(dir, "gek.yaml"), "version: 1\nclean_packages:\n  - internal/other/**\n")
	rep2, code := runAuditJSON(t, opts)
	if code != 1 {
		t.Fatalf("audit2 code=%d, want 1", code)
	}
	if rep2.PolicyDigest == rep1.PolicyDigest {
		t.Fatalf("changing clean_packages must change policy_digest")
	}
	cmp := report.Compare(rep1, rep2, nil)
	if cmp.Comparable || len(cmp.Reasons) == 0 || !strings.Contains(strings.Join(cmp.Reasons, " "), "policy_digest") {
		t.Fatalf("expected non-comparable citing policy_digest, got %+v", cmp)
	}
	if len(cmp.New) != 0 || len(cmp.Fixed) != 0 || len(cmp.Existing) != 0 {
		t.Fatalf("must not fabricate counts on non-comparable comparison: %+v", cmp)
	}

	// Direct unit check: policyDigestWithProject reacts to CleanPackages even without raw SHA change.
	dA, err := policyDigestWithProject(opts, nil, projectcfg.Result{CleanPackages: []string{"internal/a"}})
	if err != nil {
		t.Fatal(err)
	}
	dB, err := policyDigestWithProject(opts, nil, projectcfg.Result{CleanPackages: []string{"internal/b"}})
	if err != nil {
		t.Fatal(err)
	}
	dEmpty, err := policyDigestWithProject(opts, nil, projectcfg.Result{})
	if err != nil {
		t.Fatal(err)
	}
	if dA == dB || dA == dEmpty {
		t.Fatalf("policyDigestWithProject must include CleanPackages: empty=%s a=%s b=%s", dEmpty, dA, dB)
	}

	// Order-independent for CleanPackages alone.
	d1, err := policyDigestWithProject(opts, nil, projectcfg.Result{CleanPackages: []string{"internal/b", "internal/a"}})
	if err != nil {
		t.Fatal(err)
	}
	d2, err := policyDigestWithProject(opts, nil, projectcfg.Result{CleanPackages: []string{"internal/a", "internal/b"}})
	if err != nil {
		t.Fatal(err)
	}
	if d1 != d2 {
		t.Fatalf("policyDigestWithProject CleanPackages must be sorted deterministically: %s != %s", d1, d2)
	}
}
