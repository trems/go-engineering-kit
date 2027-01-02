package config

import (
	"strings"

	"github.com/trems/go-engineering-kit/internal/pathmatch"
)

// BoundaryDecisionStatus classifies the outcome of one direct-import check.
type BoundaryDecisionStatus string

// Boundary decision statuses.
const (
	BoundaryStatusSkipped      BoundaryDecisionStatus = "skipped"
	BoundaryStatusNoApplicable BoundaryDecisionStatus = "no_applicable"
	BoundaryStatusAllowed      BoundaryDecisionStatus = "allowed"
	BoundaryStatusDenied       BoundaryDecisionStatus = "denied"
)

const defaultBoundaryReason = "denied by configured import boundary"

// BoundaryViolation is one boundary rule that denies an import.
type BoundaryViolation struct {
	Boundary string
	Severity Severity
	Reason   string
}

// BoundaryDecision is the deterministic result of evaluating one import.
type BoundaryDecision struct {
	Status               BoundaryDecisionStatus
	ApplicableBoundaries []string
	ExemptedBy           []string
	Violations           []BoundaryViolation
}

// BoundaryImportInput describes one import edge to evaluate.
type BoundaryImportInput struct {
	FromPackage  string
	Filename     string
	Generated    bool
	TargetImport string
}

// BoundaryEvaluator holds a read-only snapshot of boundary configuration.
type BoundaryEvaluator struct {
	excludeGenerated bool
	excludeTests     bool
	excludePaths     []string
	boundaries       []Boundary
}

// NewBoundaryEvaluator snapshots cfg's boundary settings so later config
// mutation cannot affect decisions.
func NewBoundaryEvaluator(cfg *Config) *BoundaryEvaluator {
	ev := &BoundaryEvaluator{
		excludeGenerated: cfg.ExcludeGenerated,
		excludeTests:     cfg.ExcludeTests,
		excludePaths:     append([]string(nil), cfg.ExcludePaths...),
		boundaries:       make([]Boundary, len(cfg.Boundaries)),
	}
	for i, b := range cfg.Boundaries {
		b.From = append([]string(nil), b.From...)
		b.DenyImports = append([]string(nil), b.DenyImports...)
		b.AllowImports = append([]string(nil), b.AllowImports...)
		ev.boundaries[i] = b
	}
	return ev
}

// PackageBoundaryEvaluator is a per-package pre-filtered view of an evaluator.
type PackageBoundaryEvaluator struct {
	ev      *BoundaryEvaluator
	pkgPath string
	matched []Boundary
}

// ForPackage pre-filters non-off boundaries whose from patterns match pkgPath.
func (e *BoundaryEvaluator) ForPackage(pkgPath string) PackageBoundaryEvaluator {
	matched := make([]Boundary, 0, len(e.boundaries))
	for _, b := range e.boundaries {
		if b.EffectiveSeverity() != SeverityOff && matchFrom(b.From, pkgPath) {
			matched = append(matched, b)
		}
	}
	return PackageBoundaryEvaluator{ev: e, pkgPath: pkgPath, matched: matched}
}

// matchFrom matches boundaries[].from: glob patterns use the shared matcher,
// literal package paths match only that exact package.
func matchFrom(patterns []string, pkgPath string) bool {
	target := pathmatch.NormalizePath(pkgPath)
	for _, pattern := range patterns {
		if pathmatch.HasGlob(pattern) {
			if Match(pattern, pkgPath) {
				return true
			}
			continue
		}
		if pathmatch.NormalizePattern(pattern) == target {
			return true
		}
	}
	return false
}

// HasBoundaries reports whether any non-off boundary matched the package.
func (p PackageBoundaryEvaluator) HasBoundaries() bool {
	return len(p.matched) > 0
}

// EvaluateImport evaluates one import against the pre-filtered package view.
func (p PackageBoundaryEvaluator) EvaluateImport(in BoundaryImportInput) BoundaryDecision {
	if p.ev.excludeGenerated && in.Generated {
		return BoundaryDecision{Status: BoundaryStatusSkipped}
	}
	if p.ev.excludeTests && IsTestFile(in.Filename) {
		return BoundaryDecision{Status: BoundaryStatusSkipped}
	}
	if MatchesFilePatterns(p.ev.excludePaths, in.Filename, p.pkgPath) {
		return BoundaryDecision{Status: BoundaryStatusSkipped}
	}
	if len(p.matched) == 0 {
		return BoundaryDecision{Status: BoundaryStatusNoApplicable}
	}
	isTest := IsTestFile(in.Filename)
	applicable := make([]Boundary, 0, len(p.matched))
	names := make([]string, 0, len(p.matched))
	for _, b := range p.matched {
		if b.IgnoreTests && isTest {
			continue
		}
		applicable = append(applicable, b)
		names = append(names, b.Name)
	}
	if len(applicable) == 0 {
		return BoundaryDecision{Status: BoundaryStatusSkipped}
	}
	decision := BoundaryDecision{
		Status:               BoundaryStatusAllowed,
		ApplicableBoundaries: names,
	}
	for _, b := range applicable {
		if !MatchAny(b.DenyImports, in.TargetImport) {
			continue
		}
		if MatchAny(b.AllowImports, in.TargetImport) {
			decision.ExemptedBy = append(decision.ExemptedBy, b.Name)
			continue
		}
		reason := strings.TrimSpace(b.Reason)
		if reason == "" {
			reason = defaultBoundaryReason
		}
		decision.Violations = append(decision.Violations, BoundaryViolation{
			Boundary: b.Name,
			Severity: b.EffectiveSeverity(),
			Reason:   reason,
		})
	}
	if len(decision.Violations) > 0 {
		decision.Status = BoundaryStatusDenied
	}
	return decision
}

// EvaluateImport evaluates one import, filtering boundaries for its package.
func (e *BoundaryEvaluator) EvaluateImport(in BoundaryImportInput) BoundaryDecision {
	return e.ForPackage(in.FromPackage).EvaluateImport(in)
}
