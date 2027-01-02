// `gek arch-query propose`: evaluate one prospective import edge with the
// same evaluator the [ARCH004] analyzer uses, layered with the severity
// policy (CLI overrides > severity-config file > archcheck.yaml).
package archquery

import (
	"context"
	"fmt"
	"strings"

	"github.com/trems/go-engineering-kit/archcheck"
	"github.com/trems/go-engineering-kit/kit/internal/severity"
)

// honestNote is appended to every allowed verdict: a query result is never
// a build or CI signal.
const honestNote = "note: this is a pre-edit policy query only — it runs no build, no tests, and no CI, and says nothing about [ARCH001]-[ARCH003]/[ARCH005] or package_layout findings"

// Propose evaluates import target for source with the resolved archcheck
// contract. Exit 0 when the evaluated edge has no effective denial (with
// no_applicable_boundary labeled explicitly), exit 1 for any effective
// non-off denial (blocking/advisory/audit), and an error (CLI exit 2) when
// the edge is excluded or indeterminate.
func Propose(ctx context.Context, opts Options, source, target string) (Result, error) {
	if err := validateImportPath(target); err != nil {
		return Result{}, err
	}
	q, err := resolve(ctx, opts, source)
	if err != nil {
		return Result{}, err
	}
	dec := q.eval.EvaluateImport(archcheck.BoundaryImportInput{
		FromPackage:  q.src.pkgPath,
		Filename:     q.src.rel,
		Generated:    q.src.generated,
		TargetImport: target,
	})
	var b strings.Builder
	fmt.Fprintln(&b, "arch-query propose — read-only pre-edit policy query (no build, no writes, no CI run)")
	fmt.Fprintf(&b, "proposal: import %q into %s (package %s)\n", target, q.src.rel, q.src.pkgPath)
	fmt.Fprintf(&b, "archcheck config: %s\n", q.cfgDisp)
	switch dec.Status {
	case archcheck.BoundaryStatusSkipped:
		return Result{}, fmt.Errorf(
			"propose is skipped: the source file is excluded from [ARCH004] evaluation (exclude_generated/exclude_tests/exclude_paths, or every applicable boundary sets ignore_tests)")
	case archcheck.BoundaryStatusNoApplicable:
		fmt.Fprintf(&b,
			"decision: ALLOWED — no_applicable_boundary: no non-off boundary's from patterns match package %s, so no [ARCH004] import rule applies to this edge\n",
			q.src.pkgPath)
		fmt.Fprintln(&b, honestNote)
		return Result{Text: b.String(), Code: 0}, nil
	case archcheck.BoundaryStatusAllowed, archcheck.BoundaryStatusDenied:
		return writeProposeDecision(&b, q, dec, target)
	default:
		// The shared evaluator only ever returns the four statuses above.
		return Result{}, fmt.Errorf("indeterminate boundary decision status %q", dec.Status)
	}
}

// resolvedViolation is one violation with its severity-policy-resolved level.
type resolvedViolation struct {
	v        archcheck.BoundaryViolation
	lvl      severity.Level
	adjusted bool // level differs from the configured severity via the policy
}

// writeProposeDecision resolves every violation's effective severity through
// the layered severity policy and renders the verdict.
func writeProposeDecision(b *strings.Builder, q *query, dec archcheck.BoundaryDecision, target string) (Result, error) {
	var (
		active   []resolvedViolation
		disabled []string
	)
	for _, v := range dec.Violations {
		lvl, explicit := q.engine.Lookup("ARCH004:" + v.Boundary)
		if !explicit {
			lvl = severity.Level(v.Severity)
		}
		if lvl == severity.Off {
			disabled = append(disabled, "ARCH004:"+v.Boundary)
			continue
		}
		active = append(active, resolvedViolation{
			v:        v,
			lvl:      lvl,
			adjusted: string(lvl) != v.Severity,
		})
	}
	for _, name := range dec.ExemptedBy {
		fmt.Fprintf(b, "exemption: import %q matches allow_imports of boundary %s\n", target, name)
	}
	if len(active) == 0 {
		if len(disabled) > 0 {
			fmt.Fprintf(b,
				"decision: ALLOWED — all matching denials are disabled by severity overrides (effective off, not configured off): %s\n",
				strings.Join(disabled, ", "))
		} else {
			fmt.Fprintf(b, "decision: ALLOWED — no applicable boundary denies import %q\n", target)
		}
		fmt.Fprintln(b, honestNote)
		return Result{Text: b.String(), Code: 0}, nil
	}
	fmt.Fprintf(b, "decision: DENIED — %d effective denial(s) (exit 1):\n", len(active))
	for _, rv := range active {
		if rv.adjusted {
			fmt.Fprintf(b, "  - ARCH004:%s severity %s (configured %s, adjusted by severity policy) reason: %s\n",
				rv.v.Boundary, rv.lvl, rv.v.Severity, rv.v.Reason)
			continue
		}
		fmt.Fprintf(b, "  - ARCH004:%s severity %s reason: %s\n", rv.v.Boundary, rv.lvl, rv.v.Reason)
	}
	fmt.Fprintln(b, "note: any effective non-off denial (blocking/advisory/audit) exits 1; a configured-off boundary can never be reactivated by --rule-severity")
	return Result{Text: b.String(), Code: 1}, nil
}

// validateImportPath rejects target spellings that cannot be a Go import
// path: empty, whitespace, backslash, quotes, drive/absolute paths, empty
// or . / .. segments, and glob metacharacters.
func validateImportPath(target string) error {
	if strings.TrimSpace(target) == "" {
		return fmt.Errorf("import path must not be empty")
	}
	if strings.ContainsFunc(target, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\x00'
	}) {
		return fmt.Errorf("import path %q must not contain whitespace or NUL", target)
	}
	if strings.ContainsAny(target, `\'"`) {
		return fmt.Errorf("import path %q must not contain quotes or backslashes", target)
	}
	if strings.ContainsAny(target, "*?[") {
		return fmt.Errorf("import path %q must not contain glob metacharacters", target)
	}
	if strings.HasPrefix(target, "/") || strings.HasSuffix(target, "/") {
		return fmt.Errorf("import path %q must not start or end with /", target)
	}
	if len(target) >= 2 && isASCIIAlpha(target[0]) && target[1] == ':' {
		return fmt.Errorf("import path %q must not be drive-qualified", target)
	}
	for _, seg := range strings.Split(target, "/") {
		switch seg {
		case "":
			return fmt.Errorf("import path %q has an empty path segment", target)
		case ".", "..":
			return fmt.Errorf("import path %q must be a full import path, not a relative one", target)
		}
	}
	if strings.ContainsRune(target, ':') {
		return fmt.Errorf("import path %q must not contain ':'", target)
	}
	return nil
}
