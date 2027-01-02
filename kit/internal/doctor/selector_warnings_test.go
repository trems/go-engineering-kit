package doctor

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
)

func hasWarningContaining(warnings []string, substrs ...string) bool {
	for _, w := range warnings {
		ok := true
		for _, sub := range substrs {
			if !strings.Contains(w, sub) {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

func assertNoDeleteRecommendation(t *testing.T, warnings []string) {
	t.Helper()
	for _, w := range warnings {
		low := strings.ToLower(w)
		if strings.Contains(low, "delete ") || strings.Contains(low, "remove this rule") || strings.Contains(low, "safe to delete") {
			t.Errorf("warning must not recommend automatic deletion: %q", w)
		}
	}
}

func TestDoctorSelectorWarningsRenameAndRepair(t *testing.T) {
	requireLinters(t)
	dir := t.TempDir()
	writeT(t, filepath.Join(dir, "go.mod"), "module example.com/app\n\ngo 1.26\n")
	writeT(t, filepath.Join(dir, "internal", "core", "model.go"), "package core\n\ntype Item struct{}\n")
	writeT(t, filepath.Join(dir, "archcheck.yaml"), `version: 1
protected_packages:
  - "**/domain"
boundaries:
  - name: "domain-no-sql"
    from: ["**/domain"]
    deny_imports: ["database/sql"]
  - name: "disabled-rule"
    from: ["**/legacy"]
    deny_imports: ["database/sql"]
    severity: off
`)
	writeT(t, filepath.Join(dir, "gek.yaml"), `version: 1
clean_packages:
  - internal/domain
  - internal/core
`)

	// Before repair: old internal/domain warns across protected_packages,
	// enabled boundaries[].from, and clean_packages; disabled boundary does not;
	// warnings alone exit 0 and appear in json/text/markdown.
	outJSON, code, rep := run(t, Options{Dir: dir, Format: "json", Env: baseEnv(t)})
	if code != 0 {
		t.Fatalf("warnings alone must exit 0, got code=%d problems=%v\n%s", code, rep.Problems, outJSON)
	}
	if !hasWarningContaining(rep.Warnings, "archcheck.yaml", "protected_packages", "**/domain", "no match in scanned files") {
		t.Fatalf("missing protected_packages dead-selector warning: %v", rep.Warnings)
	}
	if !hasWarningContaining(rep.Warnings, "archcheck.yaml", "domain-no-sql", "**/domain", "no match in scanned files") {
		t.Fatalf("missing enabled boundary dead-selector warning: %v", rep.Warnings)
	}
	if !hasWarningContaining(rep.Warnings, "gek.yaml", "clean_packages", "internal/domain", "no match in scanned files") {
		t.Fatalf("missing clean_packages dead-selector warning: %v", rep.Warnings)
	}
	if hasWarningContaining(rep.Warnings, "disabled-rule") || hasWarningContaining(rep.Warnings, "**/legacy") {
		t.Fatalf("disabled boundary (severity: off) must not warn: %v", rep.Warnings)
	}
	if hasWarningContaining(rep.Warnings, "internal/core") {
		t.Fatalf("matched clean_packages pattern internal/core must not warn: %v", rep.Warnings)
	}
	assertNoDeleteRecommendation(t, rep.Warnings)

	// Sorted and deduplicated.
	if !sort.StringsAreSorted(rep.Warnings) {
		t.Fatalf("warnings must be sorted: %v", rep.Warnings)
	}
	seen := map[string]bool{}
	for _, w := range rep.Warnings {
		if seen[w] {
			t.Fatalf("duplicate warning: %q", w)
		}
		seen[w] = true
	}

	// Visible in text and markdown formats too.
	outText, code, _ := run(t, Options{Dir: dir, Format: "text", Env: baseEnv(t)})
	if code != 0 || !strings.Contains(outText, "Warnings:") || !strings.Contains(outText, "no match in scanned files") {
		t.Fatalf("text output missing selector warnings (code=%d):\n%s", code, outText)
	}
	outMD, code, _ := run(t, Options{Dir: dir, Format: "markdown", Env: baseEnv(t)})
	if code != 0 || !strings.Contains(outMD, "## Warnings") || !strings.Contains(outMD, "no match in scanned files") {
		t.Fatalf("markdown output missing selector warnings (code=%d):\n%s", code, outMD)
	}

	// Repair configs to internal/core -> selector warnings clear.
	writeT(t, filepath.Join(dir, "archcheck.yaml"), `version: 1
protected_packages:
  - "**/core"
boundaries:
  - name: "core-no-sql"
    from: ["**/core"]
    deny_imports: ["database/sql"]
`)
	writeT(t, filepath.Join(dir, "gek.yaml"), `version: 1
clean_packages:
  - internal/core
`)
	_, code, rep = run(t, Options{Dir: dir, Format: "json", Env: baseEnv(t)})
	if code != 0 {
		t.Fatalf("repaired config code=%d problems=%v", code, rep.Problems)
	}
	if hasWarningContaining(rep.Warnings, "no match in scanned files") {
		t.Fatalf("repaired configs should clear selector warnings, got: %v", rep.Warnings)
	}
}

func TestDoctorSelectorWarningsWildcardsSiblingNestedSkippedBuildTagFuture(t *testing.T) {
	requireLinters(t)
	dir := t.TempDir()

	// Root module + sibling module + nested module sharing root archcheck.yaml.
	writeT(t, filepath.Join(dir, "go.mod"), "module example.com/root\n\ngo 1.26\n")
	writeT(t, filepath.Join(dir, "internal", "svc", "svc.go"), "package svc\n")
	// Build-tag-only package satisfies structural inventory without go list/tags.
	writeT(t, filepath.Join(dir, "internal", "tagged", "only_linux.go"), "//go:build integration\n\npackage tagged\n")
	// Test-file-only package satisfies structural inventory.
	writeT(t, filepath.Join(dir, "internal", "testonly", "a_test.go"), "package testonly\n")
	// Skipped directories must NOT satisfy selectors.
	writeT(t, filepath.Join(dir, "vendor", "domain", "v.go"), "package domain\n")
	writeT(t, filepath.Join(dir, "testdata", "domain", "t.go"), "package domain\n")
	writeT(t, filepath.Join(dir, "node_modules", "domain", "n.go"), "package domain\n")

	// Sibling nested module owns its own module path (example.com/sub/domain).
	writeT(t, filepath.Join(dir, "sub", "go.mod"), "module example.com/sub\n\ngo 1.26\n")
	writeT(t, filepath.Join(dir, "sub", "domain", "d.go"), "package domain\n")

	writeT(t, filepath.Join(dir, "archcheck.yaml"), `version: 1
protected_packages:
  - "**/domain"
  - "example.com/root/internal/tagged"
  - "example.com/root/internal/testonly"
  - "example.com/root/sub/domain"
  - "example.com/root/vendor/domain"
boundaries:
  - name: "wild-ok"
    from: ["example.com/root/internal/*"]
    deny_imports: ["database/sql"]
  - name: "future-dir"
    from: ["**/future/**"]
    deny_imports: ["database/sql"]
`)
	writeT(t, filepath.Join(dir, "gek.yaml"), `version: 1
clean_packages:
  - internal/tagged
  - sub/domain
  - vendor/domain
  - internal/future
`)

	_, code, rep := run(t, Options{Dir: dir, Format: "json", Env: baseEnv(t)})
	if code != 0 {
		t.Fatalf("code=%d problems=%v", code, rep.Problems)
	}

	// Matched across sibling module, build-tag-only, test-only, wildcard -> NO warning.
	for _, matched := range []string{"**/domain", "example.com/root/internal/tagged", "example.com/root/internal/testonly", "wild-ok", "internal/tagged"} {
		if hasWarningContaining(rep.Warnings, matched, "no match in scanned files") {
			t.Errorf("selector %q matched scanned files and must not warn: %v", matched, rep.Warnings)
		}
	}
	if hasWarningContaining(rep.Warnings, "clean_packages", "sub/domain", "no match in scanned files") {
		t.Errorf("clean_packages selector %q matched scanned files and must not warn: %v", "sub/domain", rep.Warnings)
	}
	// Nested module owns sub/domain under example.com/sub/domain, NOT example.com/root/sub/domain!
	if !hasWarningContaining(rep.Warnings, "example.com/root/sub/domain", "no match in scanned files") {
		t.Errorf("nested module ownership should prevent example.com/root/sub/domain match: %v", rep.Warnings)
	}
	// Skipped directories must not satisfy selectors.
	if !hasWarningContaining(rep.Warnings, "example.com/root/vendor/domain", "no match in scanned files") {
		t.Errorf("vendor/ must be skipped and not satisfy archcheck selector: %v", rep.Warnings)
	}
	if !hasWarningContaining(rep.Warnings, "vendor/domain", "no match in scanned files") {
		t.Errorf("vendor/ must be skipped and not satisfy clean_packages selector: %v", rep.Warnings)
	}
	// Future directory warns cleanly.
	if !hasWarningContaining(rep.Warnings, "future-dir", "**/future/**", "no match in scanned files") {
		t.Errorf("future boundary should warn: %v", rep.Warnings)
	}
	if !hasWarningContaining(rep.Warnings, "internal/future", "no match in scanned files") {
		t.Errorf("future clean_packages should warn: %v", rep.Warnings)
	}
}

func TestDoctorSelectorWarningsDoNotFollowSymlinkEscape(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks require elevated privileges on Windows")
	}
	requireLinters(t)

	outside := t.TempDir()
	writeT(t, filepath.Join(outside, "domain", "secret.go"), "package domain\n")

	dir := t.TempDir()
	writeT(t, filepath.Join(dir, "go.mod"), "module example.com/app\n\ngo 1.26\n")
	writeT(t, filepath.Join(dir, "main.go"), "package main\nfunc main() {}\n")
	if err := os.MkdirAll(filepath.Join(dir, "internal"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "domain"), filepath.Join(dir, "internal", "domain")); err != nil {
		t.Fatal(err)
	}
	writeT(t, filepath.Join(dir, "archcheck.yaml"), `version: 1
protected_packages:
  - "**/domain"
`)
	writeT(t, filepath.Join(dir, "gek.yaml"), `version: 1
clean_packages:
  - internal/domain
`)

	_, code, rep := run(t, Options{Dir: dir, Format: "json", Env: baseEnv(t)})
	if code != 0 {
		t.Fatalf("code=%d problems=%v", code, rep.Problems)
	}
	// Symlinked directory pointing outside must NOT be followed to satisfy selectors.
	if !hasWarningContaining(rep.Warnings, "**/domain", "no match in scanned files") {
		t.Fatalf("symlink escape must not satisfy protected_packages: %v", rep.Warnings)
	}
	if !hasWarningContaining(rep.Warnings, "internal/domain", "no match in scanned files") {
		t.Fatalf("symlink escape must not satisfy clean_packages: %v", rep.Warnings)
	}
}

func TestDoctorSelectorWarningsPartialScopeSuppressesDeadRuleClaims(t *testing.T) {
	requireLinters(t)

	// Parent repo has root gek.yaml + root archcheck.yaml covering svcA and svcB.
	// Running doctor with --dir svcA sees parent configs from a subdirectory:
	// partial scope cannot prove svcB's selectors dead!
	root := t.TempDir()
	writeT(t, filepath.Join(root, "go.mod"), "module example.com/root\n\ngo 1.26\n")
	writeT(t, filepath.Join(root, "svcA", "go.mod"), "module example.com/svca\n\ngo 1.26\n")
	writeT(t, filepath.Join(root, "svcA", "a.go"), "package svca\n")
	writeT(t, filepath.Join(root, "svcB", "go.mod"), "module example.com/svcb\n\ngo 1.26\n")
	writeT(t, filepath.Join(root, "svcB", "domain", "b.go"), "package domain\n")

	writeT(t, filepath.Join(root, "gek.yaml"), `version: 1
clean_packages:
  - svcB/domain
`)
	writeT(t, filepath.Join(root, "archcheck.yaml"), `version: 1
protected_packages:
  - "**/domain"
`)

	// Subdirectory run with parent gek.yaml (via ancestor discovery) and parent archcheck via explicit flag.
	_, code, rep := run(t, Options{
		Dir:             filepath.Join(root, "svcA"),
		ArchcheckConfig: filepath.Join(root, "archcheck.yaml"),
		Format:          "json",
		Env:             baseEnv(t),
	})
	if code != 0 {
		t.Fatalf("code=%d problems=%v", code, rep.Problems)
	}
	if hasWarningContaining(rep.Warnings, "svcB/domain", "no match in scanned files") {
		t.Fatalf("parent gek.yaml viewed from --dir svcA must suppress dead-selector claim for svcB/domain: %v", rep.Warnings)
	}
	if hasWarningContaining(rep.Warnings, "**/domain", "no match in scanned files") {
		t.Fatalf("parent archcheck.yaml viewed from --dir svcA must suppress dead-selector claim for **/domain: %v", rep.Warnings)
	}
	if !hasWarningContaining(rep.Warnings, "incomplete") && !hasWarningContaining(rep.Warnings, "partial") {
		t.Fatalf("expected warning identifying incomplete/partial scope when parent config is outside --dir: %v", rep.Warnings)
	}

	// Local config inside --dir svcA IS complete for svcA -> warns on dead local selector.
	writeT(t, filepath.Join(root, "svcA", "gek.yaml"), `version: 1
clean_packages:
  - nonexistent
`)
	writeT(t, filepath.Join(root, "svcA", "archcheck.yaml"), `version: 1
protected_packages:
  - "**/nonexistent"
`)
	_, code, rep = run(t, Options{
		Dir:    filepath.Join(root, "svcA"),
		Format: "json",
		Env:    baseEnv(t),
	})
	if code != 0 {
		t.Fatalf("local config code=%d problems=%v", code, rep.Problems)
	}
	if !hasWarningContaining(rep.Warnings, "nonexistent", "no match in scanned files") {
		t.Fatalf("local clean_packages dead selector should warn: %v", rep.Warnings)
	}
	if !hasWarningContaining(rep.Warnings, "**/nonexistent", "no match in scanned files") {
		t.Fatalf("local archcheck dead selector should warn: %v", rep.Warnings)
	}

	// --multi-module off with nested modules present is a partial selection for root configs.
	_, code, rep = run(t, Options{
		Dir:         root,
		MultiModule: "off",
		Format:      "json",
		Env:         baseEnv(t),
	})
	if code != 0 {
		t.Fatalf("multi-module off code=%d problems=%v", code, rep.Problems)
	}
	if hasWarningContaining(rep.Warnings, "svcB/domain", "no match in scanned files") ||
		hasWarningContaining(rep.Warnings, "**/domain", "no match in scanned files") {
		t.Fatalf("--multi-module off with excluded nested modules must suppress dead-selector claims: %v", rep.Warnings)
	}
}

func TestDoctorSelectorWarningsRespectCancellationAndExistingProblems(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	dir := t.TempDir()
	writeCleanModule(t, dir)
	if _, code, err := Run(ctx, Options{Dir: dir, Format: "json", Env: baseEnv(t)}); code != 2 || err == nil {
		t.Fatalf("cancelled ctx want exit 2, got code=%d err=%v", code, err)
	}

	// Existing problem (missing required tools via empty PATH) still exits 1 even when selector warnings exist.
	writeT(t, filepath.Join(dir, "gek.yaml"), "version: 1\nclean_packages:\n  - internal/missing\n")
	_, code, rep := run(t, Options{Dir: dir, Format: "json", Env: []string{"PATH=/nonexistent-doctor-test"}})
	if code != 1 {
		t.Fatalf("missing required tools must still exit 1, got %d", code)
	}
	if !hasWarningContaining(rep.Warnings, "internal/missing", "no match in scanned files") {
		t.Fatalf("selector warning should still be reported alongside problems: %v", rep.Warnings)
	}
}

func TestDoctorSelectorWarningsRegressionsRev80R1(t *testing.T) {
	requireLinters(t)

	t.Run("nested module files are not double-counted and per-config scope counts only its modules", func(t *testing.T) {
		dir := t.TempDir()
		writeT(t, filepath.Join(dir, "go.mod"), "module example.com/root\n\ngo 1.26\n")
		writeT(t, filepath.Join(dir, "main.go"), "package main\nfunc main() {}\n")
		writeT(t, filepath.Join(dir, "sub", "go.mod"), "module example.com/sub\n\ngo 1.26\n")
		writeT(t, filepath.Join(dir, "sub", "a.go"), "package sub\n")
		writeT(t, filepath.Join(dir, "archcheck.yaml"), "version: 1\nprotected_packages:\n  - \"**/missing-root\"\n")
		writeT(t, filepath.Join(dir, "sub", "archcheck.yaml"), "version: 1\nprotected_packages:\n  - \"**/missing-sub\"\n")

		_, code, rep := run(t, Options{Dir: dir, Format: "json", Env: baseEnv(t)})
		if code != 0 {
			t.Fatalf("code=%d problems=%v", code, rep.Problems)
		}
		// Root archcheck.yaml applies only to root module (1 Go file), sub/archcheck.yaml applies only to sub (1 Go file).
		if !hasWarningContaining(rep.Warnings, "archcheck.yaml", "**/missing-root", "scanned 1 Go") {
			t.Fatalf("root archcheck.yaml should count only its own 1 Go file, got: %v", rep.Warnings)
		}
		if !hasWarningContaining(rep.Warnings, "sub/archcheck.yaml", "**/missing-sub", "scanned 1 Go") {
			t.Fatalf("sub/archcheck.yaml should count only its own 1 Go file, got: %v", rep.Warnings)
		}

		// When root archcheck.yaml is shared by both modules (remove sub/archcheck.yaml),
		// total scanned files must be 2, NOT 3 (no nested double walk).
		if err := os.Remove(filepath.Join(dir, "sub", "archcheck.yaml")); err != nil {
			t.Fatal(err)
		}
		_, code, rep = run(t, Options{Dir: dir, Format: "json", Env: baseEnv(t)})
		if code != 0 {
			t.Fatalf("shared config code=%d problems=%v", code, rep.Problems)
		}
		if !hasWarningContaining(rep.Warnings, "archcheck.yaml", "**/missing-root", "scanned 2 Go") {
			t.Fatalf("shared archcheck.yaml across root+sub must count exactly 2 Go files (no double walk), got: %v", rep.Warnings)
		}
	})

	t.Run("clean_packages suppresses dead-selector claim when there is no active module", func(t *testing.T) {
		dir := t.TempDir()
		writeT(t, filepath.Join(dir, "gek.yaml"), "version: 1\nclean_packages:\n  - internal/missing\n")

		_, code, rep := run(t, Options{Dir: dir, Format: "json", Env: baseEnv(t)})
		if code != 1 {
			t.Fatalf("no Go modules should exit 1 (problem), got %d", code)
		}
		if hasWarningContaining(rep.Warnings, "internal/missing", "no match in scanned files") {
			t.Fatalf("clean_packages must not claim dead selector when zero modules are active: %v", rep.Warnings)
		}
		if !hasWarningContaining(rep.Warnings, "incomplete") {
			t.Fatalf("expected incomplete-scope suppression warning for clean_packages with no active modules: %v", rep.Warnings)
		}
	})

	t.Run("symlinked go file does not satisfy selector", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("symlinks require elevated privileges on Windows")
		}
		outside := t.TempDir()
		writeT(t, filepath.Join(outside, "ext.go"), "package domain\n")

		dir := t.TempDir()
		writeT(t, filepath.Join(dir, "go.mod"), "module example.com/app\n\ngo 1.26\n")
		writeT(t, filepath.Join(dir, "main.go"), "package main\nfunc main() {}\n")
		if err := os.MkdirAll(filepath.Join(dir, "internal", "domain"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(outside, "ext.go"), filepath.Join(dir, "internal", "domain", "ext.go")); err != nil {
			t.Fatal(err)
		}
		writeT(t, filepath.Join(dir, "archcheck.yaml"), "version: 1\nprotected_packages:\n  - \"**/domain\"\n")
		writeT(t, filepath.Join(dir, "gek.yaml"), "version: 1\nclean_packages:\n  - internal/domain\n")

		_, code, rep := run(t, Options{Dir: dir, Format: "json", Env: baseEnv(t)})
		if code != 1 {
			t.Fatalf("symlinked .go file pointing outside must preserve existing orphan problem (exit 1), got code=%d problems=%v", code, rep.Problems)
		}
		if len(rep.Orphans) != 1 || rep.Orphans[0] != "internal/domain/ext.go" {
			t.Fatalf("expected existing orphan internal/domain/ext.go, got %v", rep.Orphans)
		}
		if !hasWarningContaining(rep.Warnings, "**/domain", "no match in scanned files") {
			t.Fatalf("symlinked .go file must not satisfy archcheck selector: %v", rep.Warnings)
		}
		if !hasWarningContaining(rep.Warnings, "internal/domain", "no match in scanned files") {
			t.Fatalf("symlinked .go file must not satisfy clean_packages selector: %v", rep.Warnings)
		}
	})

	t.Run("selector-less archcheck config emits no noisy incomplete-scope warning", func(t *testing.T) {
		root := t.TempDir()
		writeT(t, filepath.Join(root, "go.mod"), "module example.com/root\n\ngo 1.26\n")
		writeT(t, filepath.Join(root, "main.go"), "package main\nfunc main() {}\n")
		writeT(t, filepath.Join(root, "sub", "go.mod"), "module example.com/sub\n\ngo 1.26\n")
		writeT(t, filepath.Join(root, "sub", "a.go"), "package sub\n")
		writeT(t, filepath.Join(root, "archcheck.yaml"), "version: 1\n")

		_, code, rep := run(t, Options{Dir: root, MultiModule: "off", Format: "json", Env: baseEnv(t)})
		if code != 0 {
			t.Fatalf("code=%d problems=%v", code, rep.Problems)
		}
		if hasWarningContaining(rep.Warnings, "selector warnings suppressed", "archcheck.yaml") {
			t.Fatalf("selector-less archcheck.yaml should not emit suppression noise: %v", rep.Warnings)
		}
	})
}

func TestDoctorCodexReviewRegressions(t *testing.T) {
	requireLinters(t)

	t.Run("symlinked go file without selectors preserves orphan problem exit 1", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("symlinks require elevated privileges on Windows")
		}
		outside := t.TempDir()
		writeT(t, filepath.Join(outside, "ext.go"), "package ext\n")

		dir := t.TempDir()
		writeT(t, filepath.Join(dir, "go.mod"), "module example.com/app\n\ngo 1.26\n")
		writeT(t, filepath.Join(dir, "main.go"), "package main\nfunc main() {}\n")
		if err := os.Symlink(filepath.Join(outside, "ext.go"), filepath.Join(dir, "link.go")); err != nil {
			t.Fatal(err)
		}

		_, code, rep := run(t, Options{Dir: dir, Format: "json", Env: baseEnv(t)})
		if code != 1 {
			t.Fatalf("symlinked .go file without selectors must exit 1 (orphan problem), got code=%d problems=%v", code, rep.Problems)
		}
		if len(rep.Orphans) != 1 || rep.Orphans[0] != "link.go" {
			t.Fatalf("expected orphan [link.go], got %v", rep.Orphans)
		}
	})

	t.Run("external _test package identity matches _test selector and internal _test control does not", func(t *testing.T) {
		dir := t.TempDir()
		writeT(t, filepath.Join(dir, "go.mod"), "module example.com/m\n\ngo 1.26\n")
		writeT(t, filepath.Join(dir, "m.go"), "package m\n")
		writeT(t, filepath.Join(dir, "external_test.go"), "package m_test\n\nimport _ \"fmt\"\n")
		writeT(t, filepath.Join(dir, "internal", "onlyint", "a.go"), "package onlyint\n")
		writeT(t, filepath.Join(dir, "internal", "onlyint", "a_test.go"), "package onlyint\n")
		writeT(t, filepath.Join(dir, "internal", "extonly", "b_test.go"), "package extonly_test\n")

		writeT(t, filepath.Join(dir, "archcheck.yaml"), `version: 1
protected_packages:
  - "example.com/m_test"
  - "example.com/m/internal/onlyint_test"
  - "example.com/m/internal/extonly_test"
  - "example.com/m/internal/extonly"
boundaries:
  - name: "ext-test-no-fmt"
    from: ["example.com/m_test"]
    deny_imports: ["fmt"]
  - name: "int-test-no-match"
    from: ["example.com/m/internal/onlyint_test"]
    deny_imports: ["fmt"]
`)

		_, code, rep := run(t, Options{Dir: dir, Format: "json", Env: baseEnv(t)})
		if code != 0 {
			t.Fatalf("code=%d problems=%v", code, rep.Problems)
		}
		// External _test packages MUST match and NOT warn.
		if hasWarningContaining(rep.Warnings, "example.com/m_test", "no match in scanned files") {
			t.Fatalf("external test package example.com/m_test must match selector: %v", rep.Warnings)
		}
		if hasWarningContaining(rep.Warnings, "ext-test-no-fmt", "no match in scanned files") {
			t.Fatalf("external test boundary ext-test-no-fmt must match selector: %v", rep.Warnings)
		}
		if hasWarningContaining(rep.Warnings, "example.com/m/internal/extonly_test", "no match in scanned files") {
			t.Fatalf("external-test-only package extonly_test must match selector: %v", rep.Warnings)
		}
		// Internal _test control MUST NOT synthesize _test package identity.
		if !hasWarningContaining(rep.Warnings, "protected_packages", "example.com/m/internal/onlyint_test", "no match in scanned files", "scanned 5 Go") {
			t.Fatalf("internal test control must not match onlyint_test (and must count 5 Go files, no double count): %v", rep.Warnings)
		}
		if !hasWarningContaining(rep.Warnings, "int-test-no-match", "example.com/m/internal/onlyint_test", "no match in scanned files") {
			t.Fatalf("internal test boundary must warn on onlyint_test: %v", rep.Warnings)
		}
		// External-test-only directory does NOT contain non-test package extonly.
		if !hasWarningContaining(rep.Warnings, "protected_packages", "\"example.com/m/internal/extonly\"", "no match in scanned files") {
			t.Fatalf("external-test-only directory must not satisfy non-test selector extonly: %v", rep.Warnings)
		}
	})

	t.Run("case-insensitive dir and explicit config same directory not suppressed", func(t *testing.T) {
		base := t.TempDir()
		lower := filepath.Join(base, "external")
		upper := filepath.Join(base, "EXTERNAL")
		writeT(t, filepath.Join(lower, "go.mod"), "module example.com/ext\n\ngo 1.26\n")
		writeT(t, filepath.Join(lower, "main.go"), "package main\nfunc main() {}\n")
		writeT(t, filepath.Join(lower, "internal", "domain", "d.go"), "package domain\n")
		writeT(t, filepath.Join(lower, "archcheck.yaml"), "version: 1\nprotected_packages:\n  - \"**/missing\"\n")
		writeT(t, filepath.Join(lower, "gek.yaml"), "version: 1\nclean_packages:\n  - internal/domain\n  - internal/missing\n")

		fiLower, err1 := os.Stat(lower)
		fiUpper, err2 := os.Stat(upper)
		if err1 != nil || err2 != nil || !os.SameFile(fiLower, fiUpper) {
			t.Skip("filesystem is case-sensitive")
		}

		_, code, rep := run(t, Options{
			Dir:             upper,
			ArchcheckConfig: filepath.Join(lower, "archcheck.yaml"),
			GekConfig:       filepath.Join(lower, "gek.yaml"),
			GekConfigSet:    true,
			Format:          "json",
			Env:             baseEnv(t),
		})
		if code != 0 {
			t.Fatalf("code=%d problems=%v", code, rep.Problems)
		}
		// archcheck.yaml matches Go import paths (independent of path spelling), so
		// it must NOT be suppressed and must still report **/missing.
		if hasWarningContaining(rep.Warnings, "selector warnings suppressed", "archcheck.yaml") {
			t.Fatalf("archcheck.yaml on same dir with different case must not be suppressed: %v", rep.Warnings)
		}
		if !hasWarningContaining(rep.Warnings, "**/missing", "no match in scanned files") {
			t.Fatalf("expected dead-selector warning for **/missing on same dir with different case: %v", rep.Warnings)
		}
		// clean_packages uses lexical config-dir matching in gek diff, so a case-different
		// explicit --gek-config must NOT claim dead selectors or hide the diff mismatch:
		// it must suppress clean_packages dead-selector conclusions and warn about path spelling.
		if hasWarningContaining(rep.Warnings, "clean_packages", "no match in scanned files") {
			t.Fatalf("case-different explicit --gek-config must suppress clean_packages dead-selector claims: %v", rep.Warnings)
		}
		if !hasWarningContaining(rep.Warnings, "gek.yaml", "spelling") {
			t.Fatalf("expected path-spelling suppression warning for case-different explicit --gek-config: %v", rep.Warnings)
		}
	})

	t.Run("nested explicit --gek-config with different subdir case suppresses clean_packages while exact case matches", func(t *testing.T) {
		root := t.TempDir()
		writeT(t, filepath.Join(root, "go.mod"), "module example.com/root\n\ngo 1.26\n")
		writeT(t, filepath.Join(root, "main.go"), "package main\nfunc main() {}\n")
		writeT(t, filepath.Join(root, "sub", "sub.go"), "package sub\n")
		writeT(t, filepath.Join(root, "sub", "gek.yaml"), "version: 1\nclean_packages:\n  - sub.go\n")

		lowerSub := filepath.Join(root, "sub")
		upperSub := filepath.Join(root, "SUB")
		fiLower, err1 := os.Stat(lowerSub)
		fiUpper, err2 := os.Stat(upperSub)
		if err1 != nil || err2 != nil || !os.SameFile(fiLower, fiUpper) {
			t.Skip("filesystem is case-sensitive")
		}

		// Uppercase nested --gek-config root/SUB/gek.yaml must NOT false-warn "no match in scanned files";
		// it must warn about path spelling and suppress clean_packages dead-selector conclusions.
		_, code, rep := run(t, Options{
			Dir:          root,
			GekConfig:    filepath.Join(upperSub, "gek.yaml"),
			GekConfigSet: true,
			Format:       "json",
			Env:          baseEnv(t),
		})
		if code != 0 {
			t.Fatalf("upper sub code=%d problems=%v", code, rep.Problems)
		}
		if hasWarningContaining(rep.Warnings, "clean_packages", "no match in scanned files") {
			t.Fatalf("nested case-different --gek-config must not false-warn clean_packages: %v", rep.Warnings)
		}
		if !hasWarningContaining(rep.Warnings, "gek.yaml", "spelling") {
			t.Fatalf("expected path-spelling suppression warning for root/SUB/gek.yaml: %v", rep.Warnings)
		}

		// Exact lowercase --gek-config root/sub/gek.yaml passes with no selector warning and no suppression.
		_, code, rep = run(t, Options{
			Dir:          root,
			GekConfig:    filepath.Join(lowerSub, "gek.yaml"),
			GekConfigSet: true,
			Format:       "json",
			Env:          baseEnv(t),
		})
		if code != 0 {
			t.Fatalf("lower sub code=%d problems=%v", code, rep.Problems)
		}
		if hasWarningContaining(rep.Warnings, "no match in scanned files") || hasWarningContaining(rep.Warnings, "selector warnings suppressed") {
			t.Fatalf("exact-case root/sub/gek.yaml should match sub.go cleanly, got: %v", rep.Warnings)
		}
	})

	t.Run("same-name package m_test in non-test and test file is internal test not external m_test", func(t *testing.T) {
		dir := t.TempDir()
		writeT(t, filepath.Join(dir, "go.mod"), "module example.com/m\n\ngo 1.26\n")
		writeT(t, filepath.Join(dir, "a.go"), "package m_test\n")
		writeT(t, filepath.Join(dir, "external_test.go"), "package m_test\n\nimport _ \"fmt\"\n")
		writeT(t, filepath.Join(dir, "archcheck.yaml"), `version: 1
protected_packages:
  - "example.com/m"
boundaries:
  - name: "ext-m-test"
    from: ["example.com/m_test"]
    deny_imports: ["fmt"]
`)

		_, code, rep := run(t, Options{Dir: dir, Format: "json", Env: baseEnv(t)})
		if code != 0 {
			t.Fatalf("code=%d problems=%v", code, rep.Problems)
		}
		// Base import path example.com/m MUST match (no warning).
		if hasWarningContaining(rep.Warnings, "protected_packages", "\"example.com/m\"", "no match in scanned files") {
			t.Fatalf("base package example.com/m must match: %v", rep.Warnings)
		}
		// Same-name package m_test in a.go + external_test.go is an internal test (XTestGoFiles empty),
		// so doctor must NOT invent example.com/m_test: boundary ext-m-test MUST warn (2 Go files).
		if !hasWarningContaining(rep.Warnings, "ext-m-test", "example.com/m_test", "no match in scanned files", "scanned 2 Go") {
			t.Fatalf("same-name package m_test must not invent external example.com/m_test import path: %v", rep.Warnings)
		}
	})
}
