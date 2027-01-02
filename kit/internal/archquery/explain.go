package archquery

import (
	"context"
	"fmt"
	"strings"

	"github.com/trems/go-engineering-kit/archcheck"
)

// Explain renders the resolved module, package identity, config provenance,
// protected status, architecture summary, package_layout membership,
// applicable boundaries, and the build-selection limits for one source file.
// Exit 0; every failure is a fail-closed error (CLI exit 2).
func Explain(ctx context.Context, opts Options, source string) (Result, error) {
	q, err := resolve(ctx, opts, source)
	if err != nil {
		return Result{}, err
	}
	var b strings.Builder
	fmt.Fprintln(&b, "arch-query explain — read-only pre-edit policy query (no build, no writes, no CI run)")
	fmt.Fprintf(&b, "source: %s (%s)\n", q.src.rel, sourceState(q.src))
	fmt.Fprintf(&b, "module: %s (dir %s, active)\n", q.mod.ModulePath, q.mod.RelDir)
	testNote := ""
	if q.src.external {
		testNote = " (external test file; boundary from-patterns must match this _test import path explicitly)"
	} else if q.src.isTest {
		testNote = " (internal test file)"
	}
	fmt.Fprintf(&b, "package: %s%s\n", q.src.pkgPath, testNote)
	fmt.Fprintf(&b, "archcheck config: %s\n", q.cfgDisp)
	fmt.Fprintf(&b, "project config: %s\n", q.gekDisp)
	writeSummary(&b, q.contract.ArchitectureSummary)
	writeProtected(&b, q)
	writePackageLayout(&b, q)
	writeBoundaries(&b, q)
	writeBuildLimits(&b)
	return Result{Text: b.String(), Code: 0}, nil
}

// sourceState describes where the queried file stands on disk.
func sourceState(s sourceInfo) string {
	if s.exists {
		return "existing"
	}
	return "prospective — not yet on disk; ordinary non-generated source assumed"
}

func writeSummary(b *strings.Builder, summary string) {
	if s := strings.TrimSpace(summary); s != "" {
		fmt.Fprintf(b, "architecture_summary: %s\n", s)
		return
	}
	fmt.Fprintln(b, "architecture_summary: (not set)")
}

// writeProtected reports protected_packages membership: it gates
// [ARCH001]-[ARCH003], not [ARCH004] boundaries.
func writeProtected(b *strings.Builder, q *query) {
	var matched []string
	for _, p := range q.contract.ProtectedPackages {
		if archcheck.MatchPattern(p, q.src.pkgPath) {
			matched = append(matched, p)
		}
	}
	if len(matched) > 0 {
		fmt.Fprintf(b, "protected: yes — package matches protected_packages: %s\n", strings.Join(matched, ", "))
		return
	}
	fmt.Fprintln(b, "protected: no — this package is not itself protected (ARCH003 does not apply to its structs; ARCH001/ARCH002 still apply to types declared in protected packages)")
}

// writePackageLayout reports the opt-in allowlist block and this package's
// membership. The effective severity (after the severity policy) decides
// whether the rule can fire at all; even when it can, membership alone
// cannot predict a finding — exclusions, ignore_tests, and the eligible
// file anchor decide.
func writePackageLayout(b *strings.Builder, q *query) {
	pl := q.contract.PackageLayout
	switch {
	case pl == nil:
		fmt.Fprintln(b, "package_layout: not configured (opt-in allowlist block absent; no unlisted-package findings)")
	case !pl.Enabled:
		fmt.Fprintln(b, "package_layout: present but disabled (severity off; no unlisted-package findings)")
	default:
		// Configured off on package_layout itself can never be reactivated
		// by --rule-severity (matches the analyzer's EffectiveSeverity gate).
		if pl.Severity == "off" {
			fmt.Fprintln(b, "package_layout: enabled but configured off — never enforced; --rule-severity cannot reactivate a configured-off rule (no unlisted-package findings)")
			return
		}
		effective := pl.Severity
		if lvl, ok := q.engine.Lookup("ARCH004:unlisted-package"); ok && string(lvl) != pl.Severity {
			effective = string(lvl)
		}
		if effective == "off" {
			fmt.Fprintf(b, "package_layout: enabled but effectively off (configured severity %s, disabled by severity policy; no unlisted-package findings)\n", pl.Severity)
			return
		}
		sevNote := fmt.Sprintf("enabled (severity %s)", pl.Severity)
		if effective != pl.Severity {
			sevNote = fmt.Sprintf("enabled (severity %s, configured %s, adjusted by severity policy)", effective, pl.Severity)
		}
		listed := false
		for _, p := range pl.AllowedPackages {
			if archcheck.MatchPattern(p, q.src.pkgPath) {
				listed = true
				break
			}
		}
		if listed {
			fmt.Fprintf(b, "package_layout: %s — package IS listed in allowed_packages\n", sevNote)
		} else {
			fmt.Fprintf(b,
				"package_layout: %s — package is NOT listed in allowed_packages: an unlisted-package [ARCH004] finding would be reported for this package only when the rule is active for it and an eligible non-excluded, non-ignored file anchors the package — exclusions, ignore_tests, and the file anchor may still remove the finding\n",
				sevNote)
		}
		if pl.IgnoreTests {
			fmt.Fprintln(b, "  ignore_tests: true — *_test.go files cannot anchor an unlisted-package finding")
		}
		if r := strings.TrimSpace(pl.Reason); r != "" {
			fmt.Fprintf(b, "  reason: %s\n", r)
		}
	}
	fmt.Fprintln(b,
		"  note: package_layout membership alone cannot predict a package finding — the analyzer also applies exclude_generated/exclude_tests/exclude_paths and needs an eligible file anchor; run `gek archcheck` for the actual verdict")
}

// writeBoundaries lists every boundary whose from patterns match the package
// (configured-off ones included, explicitly marked unenforceable).
func writeBoundaries(b *strings.Builder, q *query) {
	fmt.Fprintln(b, "boundaries whose from patterns match this package:")
	matched := false
	for _, bd := range q.contract.Boundaries {
		if !matchAnyPattern(bd.From, q.src.pkgPath) {
			continue
		}
		matched = true
		if bd.Severity == "off" {
			fmt.Fprintf(b, "  - ARCH004:%s [configured off — never enforced; --rule-severity cannot reactivate a configured-off boundary]\n", bd.Name)
			writeBoundaryDetail(b, bd)
			continue
		}
		effective := bd.Severity
		if lvl, ok := q.engine.Lookup("ARCH004:" + bd.Name); ok {
			effective = string(lvl)
		}
		if effective != bd.Severity {
			fmt.Fprintf(b, "  - ARCH004:%s severity %s (configured %s, adjusted by severity policy)\n", bd.Name, effective, bd.Severity)
		} else {
			fmt.Fprintf(b, "  - ARCH004:%s severity %s (configured)\n", bd.Name, effective)
		}
		writeBoundaryDetail(b, bd)
	}
	if !matched {
		fmt.Fprintln(b, "  (none — no boundary's from patterns match this package; [ARCH004] import denials cannot fire here)")
	}
}

func writeBoundaryDetail(b *strings.Builder, bd archcheck.ContractBoundary) {
	if r := strings.TrimSpace(bd.Reason); r != "" {
		fmt.Fprintf(b, "      reason: %s\n", r)
	}
	fmt.Fprintf(b, "      deny_imports: %s\n", strings.Join(bd.DenyImports, ", "))
	if len(bd.AllowImports) > 0 {
		fmt.Fprintf(b, "      allow_imports (exemptions): %s\n", strings.Join(bd.AllowImports, ", "))
	}
	if bd.IgnoreTests {
		fmt.Fprintln(b, "      ignore_tests: true — *_test.go files in this package are skipped by this boundary")
	}
}

// writeBuildLimits states what a configuration-only query cannot know.
func writeBuildLimits(b *strings.Builder) {
	fmt.Fprintln(b, "build-selection limits: this is a configuration-only query. Build tags (--tags/GOFLAGS), GOOS/GOARCH/CGO_ENABLED file selection, and per-file //go:build constraints are NOT evaluated, so a file the real build would exclude is still queried here (`gek doctor` reports build-selection warnings separately). The verdict never runs `gek archcheck`, tests, or CI, and a clean result is not a build or CI success signal.")
}

// matchAnyPattern reports whether target matches any pattern.
func matchAnyPattern(patterns []string, target string) bool {
	for _, p := range patterns {
		if archcheck.MatchPattern(p, target) {
			return true
		}
	}
	return false
}
