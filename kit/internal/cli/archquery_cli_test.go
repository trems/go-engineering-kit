package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/trems/go-engineering-kit/archcheck"
)

func writeArchQueryFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func snapshotTree(t *testing.T, root string) []string {
	t.Helper()
	var entries []string
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		kind := "f"
		if d.IsDir() {
			kind = "d"
		} else if d.Type()&os.ModeSymlink != 0 {
			kind = "l"
		}
		entries = append(entries, kind+":"+filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(entries)
	return entries
}

func setupArchQueryShopRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeArchQueryFile(t, filepath.Join(dir, "go.mod"), "module example.com/shop\n\ngo 1.24\n")
	writeArchQueryFile(t, filepath.Join(dir, "archcheck.yaml"), `version: 1
exclude_generated: true
exclude_paths:
  - "**/generated/**"
architecture_summary: "transport -> service -> domain; storage implements domain ports"
protected_packages:
  - "example.com/shop/internal/domain"
  - "example.com/shop/internal/domain/**"
package_layout:
  enabled: true
  severity: blocking
  allowed_packages:
    - "example.com/shop/internal/domain"
    - "example.com/shop/internal/domain/**"
    - "example.com/shop/internal/service"
    - "example.com/shop/internal/service/**"
    - "example.com/shop/internal/storage"
    - "example.com/shop/internal/storage/**"
boundaries:
  - name: "domain-no-infra"
    from: ["example.com/shop/internal/domain", "example.com/shop/internal/domain/**"]
    deny_imports: ["database/sql", "net/http"]
    allow_imports: ["database/sql/driver"]
    severity: blocking
    reason: "domain must stay independent of sql and http"
  - name: "domain-no-sql-audit"
    from: ["example.com/shop/internal/domain", "example.com/shop/internal/domain/**"]
    deny_imports: ["database/sql"]
    allow_imports: ["database/sql/driver"]
    severity: audit
    reason: "audit sql imports in domain"
  - name: "domain-disabled-rule"
    from: ["example.com/shop/internal/domain", "example.com/shop/internal/domain/**"]
    deny_imports: ["os/exec"]
    severity: off
    reason: "configured off rule"
  - name: "service-no-sql"
    from: ["example.com/shop/internal/service", "example.com/shop/internal/service/**"]
    deny_imports: ["database/sql"]
    severity: advisory
    ignore_tests: true
    reason: "service should depend on repository ports"
`)
	writeArchQueryFile(t, filepath.Join(dir, "internal/domain/entity.go"), "package domain\n\ntype Order struct{}\n")
	writeArchQueryFile(t, filepath.Join(dir, "internal/service/svc.go"), "package service\n\nfunc Run() {}\n")
	writeArchQueryFile(t, filepath.Join(dir, "internal/storage/repo.go"), "package storage\n\nfunc Save() {}\n")
	return dir
}

func runCLI(args ...string) (string, string, int) {
	var out, errBuf bytes.Buffer
	code := Run(args, &out, &errBuf)
	return out.String(), errBuf.String(), code
}

func TestArchQueryHelpUsageAndExplainPreserved(t *testing.T) {
	for _, args := range [][]string{
		{"arch-query", "-h"},
		{"arch-query", "--help"},
		{"arch-query", "explain", "-h"},
		{"arch-query", "propose", "-h"},
	} {
		_, stderr, code := runCLI(args...)
		if code != 0 {
			t.Errorf("gek %v: code=%d want 0 (stderr=%q)", args, code, stderr)
		}
		if !strings.Contains(stderr, "Usage:") {
			t.Errorf("gek %v: expected usage synopsis on stderr, got %q", args, stderr)
		}
	}

	dir := setupArchQueryShopRepo(t)
	badCalls := [][]string{
		{"arch-query"},
		{"arch-query", "bogus"},
		{"arch-query", "explain"},
		{"arch-query", "explain", "--dir", dir, "internal/domain/a.go", "extra"},
		{"arch-query", "propose", "--dir", dir, "internal/domain/a.go"},
		{"arch-query", "propose", "--dir", dir, "internal/domain/a.go", "database/sql", "extra"},
		// Flags after positional arguments are rejected under the v1 contract.
		{"arch-query", "explain", "internal/domain/a.go", "--dir", dir},
		{"arch-query", "propose", "internal/domain/a.go", "database/sql", "--dir", dir},
	}
	for _, args := range badCalls {
		_, _, code := runCLI(args...)
		if code != 2 {
			t.Errorf("gek %v: code=%d want 2", args, code)
		}
	}

	// Existing `gek explain RULE_ID` remains untouched.
	out, stderr, code := runCLI("explain", "ARCH004")
	if code != 0 || !strings.Contains(out, "ARCH004") {
		t.Fatalf("gek explain ARCH004 regressed: code=%d stderr=%q out=%q", code, stderr, out)
	}
}

func TestArchQueryExplainProspectiveAndLayoutSeparation(t *testing.T) {
	dir := setupArchQueryShopRepo(t)
	before := snapshotTree(t, dir)

	// Prospective file in a directory that does not exist yet.
	out, stderr, code := runCLI("arch-query", "explain", "--dir", dir, "internal/domain/billing/order.go")
	if code != 0 {
		t.Fatalf("explain prospective failed: code=%d stderr=%q out=%q", code, stderr, out)
	}
	for _, want := range []string{
		"example.com/shop",
		"example.com/shop/internal/domain/billing",
		"archcheck.yaml",
		"transport -> service -> domain",
		"domain-no-infra",
		"domain-no-sql-audit",
		"database/sql/driver",
		"package_layout",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("explain output missing %q:\n%s", want, out)
		}
	}
	// Must mention protected status and that layout membership alone does not predict a finding.
	lower := strings.ToLower(out)
	if !strings.Contains(lower, "protected") {
		t.Errorf("explain output missing protected status:\n%s", out)
	}
	if !strings.Contains(lower, "build") {
		t.Errorf("explain output should mention build-selection limits:\n%s", out)
	}

	// Unlisted package: explain succeeds and shows package_layout separately;
	// propose must NOT claim an import denial solely from package_layout.
	outUnlisted, stderr, code := runCLI("arch-query", "explain", "--dir", dir, "internal/unlisted/helper.go")
	if code != 0 {
		t.Fatalf("explain unlisted failed: code=%d stderr=%q", code, stderr)
	}
	if !strings.Contains(outUnlisted, "package_layout") {
		t.Errorf("explain unlisted missing package_layout section:\n%s", outUnlisted)
	}
	outPropUnlisted, stderr, code := runCLI("arch-query", "propose", "--dir", dir, "internal/unlisted/helper.go", "fmt")
	if code != 0 {
		t.Fatalf("propose unlisted with no boundary should exit 0, got %d stderr=%q out=%q", code, stderr, outPropUnlisted)
	}
	if !strings.Contains(strings.ToLower(outPropUnlisted), "no_applicable_boundary") &&
		!strings.Contains(strings.ToLower(outPropUnlisted), "no applicable boundary") &&
		!strings.Contains(strings.ToLower(outPropUnlisted), "no matching boundary") {
		t.Errorf("propose unlisted must explicitly label no matching boundary:\n%s", outPropUnlisted)
	}

	after := snapshotTree(t, dir)
	if strings.Join(before, "\n") != strings.Join(after, "\n") {
		t.Fatalf("arch-query mutated repository tree:\nbefore=%v\nafter=%v", before, after)
	}
}

func TestArchQueryProposeDecisionsOverridesAndPrecedence(t *testing.T) {
	dir := setupArchQueryShopRepo(t)
	before := snapshotTree(t, dir)

	// Overlapping rules: both blocking and audit denials shown, exit 1.
	out, stderr, code := runCLI("arch-query", "propose", "--dir", dir, "internal/domain/future/order.go", "database/sql")
	if code != 1 {
		t.Fatalf("propose denied want exit 1, got %d stderr=%q out=%q", code, stderr, out)
	}
	for _, want := range []string{
		"ARCH004:domain-no-infra",
		"ARCH004:domain-no-sql-audit",
		"blocking",
		"audit",
		"domain must stay independent of sql and http",
		"audit sql imports in domain",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("propose overlapping output missing %q:\n%s", want, out)
		}
	}

	// Allowed exception vs segment-adjacent non-match.
	outDriver, stderr, code := runCLI("arch-query", "propose", "--dir", dir, "internal/domain/order.go", "database/sql/driver")
	if code != 0 {
		t.Fatalf("propose allowed exception database/sql/driver want exit 0, got %d stderr=%q out=%q", code, stderr, outDriver)
	}
	if !strings.Contains(outDriver, "domain-no-infra") {
		t.Errorf("propose allowed exception should name exempting boundary:\n%s", outDriver)
	}

	outSQLite, stderr, code := runCLI("arch-query", "propose", "--dir", dir, "internal/domain/order.go", "database/sqlite")
	if code != 0 {
		t.Fatalf("propose database/sqlite (non-matching) want exit 0, got %d stderr=%q out=%q", code, stderr, outSQLite)
	}

	// Advisory/audit denial alone still exits 1 when blocking rule is overridden off.
	outAuditOnly, stderr, code := runCLI("arch-query", "propose",
		"--dir", dir,
		"--rule-severity", "ARCH004:domain-no-infra=off",
		"internal/domain/order.go", "database/sql")
	if code != 1 {
		t.Fatalf("audit denial must still exit 1, got %d stderr=%q out=%q", code, stderr, outAuditOnly)
	}
	if !strings.Contains(outAuditOnly, "ARCH004:domain-no-sql-audit") {
		t.Errorf("expected remaining audit denial in output:\n%s", outAuditOnly)
	}

	// Overriding base ARCH004=off disables all active denials -> exit 0, distinguishing disabled override.
	outAllOff, stderr, code := runCLI("arch-query", "propose",
		"--dir", dir,
		"--rule-severity", "ARCH004=off",
		"internal/domain/order.go", "database/sql")
	if code != 0 {
		t.Fatalf("CLI ARCH004=off should exit 0, got %d stderr=%q out=%q", code, stderr, outAllOff)
	}
	if !strings.Contains(strings.ToLower(outAllOff), "override") && !strings.Contains(strings.ToLower(outAllOff), "off") {
		t.Errorf("override-disabled output should mention override/off:\n%s", outAllOff)
	}

	// Configured off in archcheck.yaml CANNOT be reactivated by severity overrides.
	outCfgOff, stderr, code := runCLI("arch-query", "propose",
		"--dir", dir,
		"--rule-severity", "ARCH004:domain-disabled-rule=blocking",
		"--rule-severity", "ARCH004=blocking",
		"internal/domain/order.go", "os/exec")
	if code != 0 {
		t.Fatalf("configured off boundary must never be reactivated by override: code=%d stderr=%q out=%q", code, stderr, outCfgOff)
	}

	// Precedence: severity-config base ARCH004=off overrides lower-layer archcheck qualified blocking.
	sevFile := filepath.Join(t.TempDir(), "sev.yaml")
	writeArchQueryFile(t, sevFile, "version: 1\nrules:\n  ARCH004: off\n")
	outFileBaseOff, stderr, code := runCLI("arch-query", "propose",
		"--dir", dir,
		"--severity-config", sevFile,
		"internal/domain/order.go", "database/sql")
	if code != 0 {
		t.Fatalf("severity-config base ARCH004=off must override archcheck qualified blocking: code=%d stderr=%q out=%q", code, stderr, outFileBaseOff)
	}

	// Precedence: CLI base ARCH004=advisory overrides severity-config qualified ARCH004:domain-no-infra=off.
	sevQualOff := filepath.Join(t.TempDir(), "sev-qual.yaml")
	writeArchQueryFile(t, sevQualOff, "version: 1\nrules:\n  ARCH004:domain-no-infra: off\n  ARCH004:domain-no-sql-audit: off\n")
	outCLIBaseOverFileQual, stderr, code := runCLI("arch-query", "propose",
		"--dir", dir,
		"--severity-config", sevQualOff,
		"--rule-severity", "ARCH004=advisory",
		"internal/domain/order.go", "database/sql")
	if code != 1 {
		t.Fatalf("CLI base ARCH004=advisory must override file qualified off: code=%d stderr=%q out=%q", code, stderr, outCLIBaseOverFileQual)
	}
	if !strings.Contains(outCLIBaseOverFileQual, "advisory") {
		t.Errorf("expected effective advisory severity in output:\n%s", outCLIBaseOverFileQual)
	}

	// No applicable boundary explicitly labeled.
	outNoApp, stderr, code := runCLI("arch-query", "propose", "--dir", dir, "internal/storage/repo.go", "database/sql")
	if code != 0 {
		t.Fatalf("no applicable boundary want exit 0, got %d stderr=%q out=%q", code, stderr, outNoApp)
	}
	lowerNoApp := strings.ToLower(outNoApp)
	if !strings.Contains(lowerNoApp, "no_applicable_boundary") &&
		!strings.Contains(lowerNoApp, "no applicable boundary") &&
		!strings.Contains(lowerNoApp, "no matching boundary") {
		t.Errorf("no applicable boundary not explicitly labeled:\n%s", outNoApp)
	}

	after := snapshotTree(t, dir)
	if strings.Join(before, "\n") != strings.Join(after, "\n") {
		t.Fatalf("arch-query propose mutated repository tree")
	}
}

func TestArchQueryExcludedGeneratedAndTestSources(t *testing.T) {
	dir := setupArchQueryShopRepo(t)

	// Excluded by exclude_paths -> skipped, exit 2.
	out, stderr, code := runCLI("arch-query", "propose", "--dir", dir, "internal/domain/generated/foo.go", "database/sql")
	if code != 2 {
		t.Fatalf("exclude_paths source want exit 2, got %d stderr=%q out=%q", code, stderr, out)
	}
	if !strings.Contains(strings.ToLower(out+stderr), "skip") {
		t.Errorf("exclude_paths output should mention skipped:\nout=%q\nstderr=%q", out, stderr)
	}

	// Existing generated file -> skipped, exit 2.
	writeArchQueryFile(t, filepath.Join(dir, "internal/domain/gen.go"), "// Code generated by mockgen. DO NOT EDIT.\n\npackage domain\n")
	outGen, stderr, code := runCLI("arch-query", "propose", "--dir", dir, "internal/domain/gen.go", "database/sql")
	if code != 2 {
		t.Fatalf("existing generated source want exit 2, got %d stderr=%q out=%q", code, stderr, outGen)
	}

	// Future *_test.go (does not exist, package clause unknown) -> exit 2.
	_, stderr, code = runCLI("arch-query", "propose", "--dir", dir, "internal/domain/future_test.go", "database/sql")
	if code != 2 {
		t.Fatalf("future *_test.go with unknown package clause want exit 2, got %d stderr=%q", code, stderr)
	}
	_, stderr, code = runCLI("arch-query", "explain", "--dir", dir, "internal/domain/future_test.go")
	if code != 2 {
		t.Fatalf("explain future *_test.go with unknown package clause want exit 2, got %d stderr=%q", code, stderr)
	}

	// Existing internal test file in package where all applicable boundaries have ignore_tests: true -> skipped, exit 2.
	writeArchQueryFile(t, filepath.Join(dir, "internal/service/svc_test.go"), "package service\n")
	outIgnTest, stderr, code := runCLI("arch-query", "propose", "--dir", dir, "internal/service/svc_test.go", "database/sql")
	if code != 2 {
		t.Fatalf("ignore_tests existing test want exit 2, got %d stderr=%q out=%q", code, stderr, outIgnTest)
	}

	// Existing external test file: uses actual package identity `example.com/shop/internal/domain_test`.
	writeArchQueryFile(t, filepath.Join(dir, "internal/domain/ext_test.go"), "package domain_test\n")
	// Boundary matches domain + domain/** (NOT domain_test) -> no_applicable_boundary, exit 0.
	outExtNoMatch, stderr, code := runCLI("arch-query", "propose", "--dir", dir, "internal/domain/ext_test.go", "database/sql")
	if code != 0 {
		t.Fatalf("external test outside domain boundary want exit 0, got %d stderr=%q out=%q", code, stderr, outExtNoMatch)
	}

	// Add explicit external-test boundary and verify it fires for package domain_test.
	extCfg := filepath.Join(t.TempDir(), "ext-archcheck.yaml")
	writeArchQueryFile(t, extCfg, `version: 1
boundaries:
  - name: "ext-test-no-sql"
    from: ["example.com/shop/internal/domain_test"]
    deny_imports: ["database/sql"]
    severity: blocking
    reason: "external domain tests avoid sql"
`)
	outExtHit, stderr, code := runCLI("arch-query", "propose",
		"--dir", dir, "--archcheck-config", extCfg,
		"internal/domain/ext_test.go", "database/sql")
	if code != 1 || !strings.Contains(outExtHit, "ARCH004:ext-test-no-sql") {
		t.Fatalf("external test boundary want exit 1 with ARCH004:ext-test-no-sql, got %d stderr=%q out=%q", code, stderr, outExtHit)
	}

	// Ambiguous _test.go (build-tag split non-test packages including foo_test + foo, with a_test.go declaring package foo_test) -> exit 2.
	writeArchQueryFile(t, filepath.Join(dir, "internal/ambig/a.go"), "//go:build unix\n\npackage ambig\n")
	writeArchQueryFile(t, filepath.Join(dir, "internal/ambig/b.go"), "//go:build windows\n\npackage ambig_test\n")
	writeArchQueryFile(t, filepath.Join(dir, "internal/ambig/c_test.go"), "package ambig_test\n")
	_, stderr, code = runCLI("arch-query", "propose", "--dir", dir, "internal/ambig/c_test.go", "database/sql")
	if code != 2 {
		t.Fatalf("ambiguous _test.go want exit 2, got %d stderr=%q", code, stderr)
	}
}

func TestArchQueryNestedModulesConfigsAndSecurityBoundaries(t *testing.T) {
	dir := setupArchQueryShopRepo(t)
	// Nested module with its own archcheck.yaml.
	writeArchQueryFile(t, filepath.Join(dir, "sub/go.mod"), "module example.com/sub\n\ngo 1.24\n")
	writeArchQueryFile(t, filepath.Join(dir, "sub/archcheck.yaml"), `version: 1
boundaries:
  - name: "sub-no-net"
    from: ["example.com/sub/pkg/**"]
    deny_imports: ["net/http"]
    severity: blocking
    reason: "sub pkg avoids net/http"
`)

	// Auto multi-module selects nested module & its archcheck.yaml for prospective file.
	outSub, stderr, code := runCLI("arch-query", "propose", "--dir", dir, "sub/pkg/client.go", "net/http")
	if code != 1 || !strings.Contains(outSub, "ARCH004:sub-no-net") {
		t.Fatalf("nested module propose want exit 1 with ARCH004:sub-no-net, got %d stderr=%q out=%q", code, stderr, outSub)
	}

	// --multi-module off rejects nested module file (not owned by active root module).
	_, stderr, code = runCLI("arch-query", "propose", "--dir", dir, "--multi-module", "off", "sub/pkg/client.go", "net/http")
	if code != 2 {
		t.Fatalf("--multi-module off on nested module path want exit 2, got %d stderr=%q", code, stderr)
	}

	// Explicit --gek-config missing -> exit 2.
	_, _, code = runCLI("arch-query", "propose", "--dir", dir, "--gek-config", filepath.Join(dir, "missing-gek.yaml"), "internal/domain/order.go", "database/sql")
	if code != 2 {
		t.Fatalf("missing explicit --gek-config want exit 2, got %d", code)
	}

	// gek.yaml severity_config and multi_module applied via ApplyArch.
	sevOff := filepath.Join(dir, "proj-sev.yaml")
	writeArchQueryFile(t, sevOff, "version: 1\nrules:\n  ARCH004: off\n")
	gekCfg := filepath.Join(dir, "custom-gek.yaml")
	writeArchQueryFile(t, gekCfg, "version: 1\nmulti_module: off\nseverity_config: proj-sev.yaml\n")
	_, stderr, code = runCLI("arch-query", "propose", "--dir", dir, "--gek-config", gekCfg, "internal/domain/order.go", "database/sql")
	if code != 0 {
		t.Fatalf("gek.yaml severity_config ARCH004=off want exit 0, got %d stderr=%q", code, stderr)
	}
	_, _, code = runCLI("arch-query", "propose", "--dir", dir, "--gek-config", gekCfg, "sub/pkg/client.go", "net/http")
	if code != 2 {
		t.Fatalf("gek.yaml multi_module=off on nested path want exit 2, got %d", code)
	}

	// Absent archcheck policy -> exit 2.
	noPolicyDir := t.TempDir()
	writeArchQueryFile(t, filepath.Join(noPolicyDir, "go.mod"), "module example.com/nopolicy\n\ngo 1.24\n")
	_, _, code = runCLI("arch-query", "explain", "--dir", noPolicyDir, "a.go")
	if code != 2 {
		t.Fatalf("absent archcheck.yaml want exit 2, got %d", code)
	}

	// Symlink escape (existing symlink file AND missing descendant under symlinked dir).
	outside := t.TempDir()
	writeArchQueryFile(t, filepath.Join(outside, "escape.go"), "package domain\n")
	if err := os.Symlink(filepath.Join(outside, "escape.go"), filepath.Join(dir, "internal/domain/link.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "internal/domain/linkdir")); err != nil {
		t.Fatal(err)
	}

	errorPaths := []string{
		"../outside.go",
		"internal/../../outside.go",
		filepath.Join(dir, "internal/domain/entity.go"),
		"internal/domain/readme.md",
		"vendor/pkg/a.go",
		"testdata/a.go",
		".git/a.go",
		"node_modules/a.go",
		"internal/domain/link.go",
		"internal/domain/linkdir/missing/future.go",
	}
	for _, p := range errorPaths {
		_, _, code := runCLI("arch-query", "explain", "--dir", dir, p)
		if code != 2 {
			t.Errorf("explain %q: code=%d want 2", p, code)
		}
		_, _, code = runCLI("arch-query", "propose", "--dir", dir, p, "database/sql")
		if code != 2 {
			t.Errorf("propose %q: code=%d want 2", p, code)
		}
	}

	// Invalid target import paths.
	for _, badTarget := range []string{"", " ", "./rel", "../rel", "/abs", "bad path", "a//b", `database\sql`, `"database/sql"`} {
		_, _, code := runCLI("arch-query", "propose", "--dir", dir, "internal/domain/order.go", badTarget)
		if code != 2 {
			t.Errorf("propose bad target %q: code=%d want 2", badTarget, code)
		}
	}

	// Cancelled context exits 2.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var out, errBuf bytes.Buffer
	if c := RunContext(ctx, []string{"arch-query", "explain", "--dir", dir, "internal/domain/order.go"}, &out, &errBuf); c != 2 {
		t.Fatalf("cancelled context want exit 2, got %d", c)
	}
}

func TestArchQueryProposeParityWithMaterializedArchcheck(t *testing.T) {
	cases := []struct {
		name       string
		relFile    string
		pkgName    string
		target     string
		wantDenied bool
	}{
		{
			name:       "denied sql import",
			relFile:    "internal/domain/parity_denied.go",
			pkgName:    "domain",
			target:     "database/sql",
			wantDenied: true,
		},
		{
			name:       "allowed driver exemption",
			relFile:    "internal/domain/parity_allowed.go",
			pkgName:    "domain",
			target:     "database/sql/driver",
			wantDenied: false,
		},
		{
			name:       "storage no applicable boundary",
			relFile:    "internal/storage/parity_storage.go",
			pkgName:    "storage",
			target:     "database/sql",
			wantDenied: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := setupArchQueryShopRepo(t)

			// 1. Query prospectively before creating the file.
			_, stderr, propCode := runCLI("arch-query", "propose", "--dir", dir, tc.relFile, tc.target)
			if tc.wantDenied && propCode != 1 {
				t.Fatalf("prospective propose code=%d want 1 (stderr=%q)", propCode, stderr)
			}
			if !tc.wantDenied && propCode != 0 {
				t.Fatalf("prospective propose code=%d want 0 (stderr=%q)", propCode, stderr)
			}

			// 2. Materialize the proposed file and run real `archcheck`.
			src := "package " + tc.pkgName + "\n\nimport _ \"" + tc.target + "\"\n"
			writeArchQueryFile(t, filepath.Join(dir, tc.relFile), src)

			wd, err := os.Getwd()
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Chdir(dir); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = os.Chdir(wd) }()

			var acOut, acErr bytes.Buffer
			acCode := archcheck.Run([]string{"-config", filepath.Join(dir, "archcheck.yaml"), "-json", "./" + filepath.ToSlash(filepath.Dir(tc.relFile))}, "test", &acOut, &acErr)
			if acCode != 0 {
				t.Fatalf("archcheck -json failed: code=%d stderr=%q", acCode, acErr.String())
			}
			var raw map[string]map[string][]struct {
				Message string `json:"message"`
			}
			if err := json.Unmarshal(acOut.Bytes(), &raw); err != nil {
				t.Fatalf("parse archcheck json: %v\nraw=%s", err, acOut.String())
			}
			foundARCH004 := false
			for _, analyzers := range raw {
				for _, diags := range analyzers {
					for _, d := range diags {
						if strings.Contains(d.Message, "[ARCH004]") && strings.Contains(d.Message, tc.target) {
							foundARCH004 = true
						}
					}
				}
			}
			if foundARCH004 != tc.wantDenied {
				t.Fatalf("parity mismatch: propose denied=%v but real archcheck foundARCH004=%v\njson=%s",
					tc.wantDenied, foundARCH004, acOut.String())
			}
		})
	}
}
