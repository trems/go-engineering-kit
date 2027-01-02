package archcheck

import "github.com/trems/go-engineering-kit/archcheck/internal/config"

// BoundaryDecisionStatus classifies the result of evaluating one import.
type BoundaryDecisionStatus string

// Boundary evaluation statuses.
const (
	BoundaryStatusSkipped      BoundaryDecisionStatus = BoundaryDecisionStatus(config.BoundaryStatusSkipped)
	BoundaryStatusNoApplicable BoundaryDecisionStatus = BoundaryDecisionStatus(config.BoundaryStatusNoApplicable)
	BoundaryStatusAllowed      BoundaryDecisionStatus = BoundaryDecisionStatus(config.BoundaryStatusAllowed)
	BoundaryStatusDenied       BoundaryDecisionStatus = BoundaryDecisionStatus(config.BoundaryStatusDenied)
)

// BoundaryImportInput describes one import edge to evaluate.
type BoundaryImportInput struct {
	FromPackage  string
	Filename     string
	Generated    bool
	TargetImport string
}

// BoundaryViolation is one boundary rule that denies an import.
type BoundaryViolation struct {
	Boundary string
	Severity string
	Reason   string
}

// BoundaryDecision is the deterministic result of evaluating one import.
type BoundaryDecision struct {
	Status               BoundaryDecisionStatus
	ApplicableBoundaries []string
	ExemptedBy           []string
	Violations           []BoundaryViolation
}

// BoundaryEvaluator answers [ARCH004] direct-import decisions from a parsed
// archcheck configuration without filesystem access.
type BoundaryEvaluator struct {
	inner *config.BoundaryEvaluator
}

// ParseBoundaryEvaluator parses and validates archcheck YAML bytes.
func ParseBoundaryEvaluator(data []byte) (*BoundaryEvaluator, error) {
	cfg, err := config.Parse(data)
	if err != nil {
		return nil, err
	}
	return &BoundaryEvaluator{inner: config.NewBoundaryEvaluator(cfg)}, nil
}

// LoadBoundaryEvaluator reads and validates an archcheck.yaml file.
func LoadBoundaryEvaluator(path string) (*BoundaryEvaluator, error) {
	cfg, err := config.LoadFile(path)
	if err != nil {
		return nil, err
	}
	return &BoundaryEvaluator{inner: config.NewBoundaryEvaluator(cfg)}, nil
}

// EvaluateImport returns the deterministic boundary decision for in. The
// evaluator is read-only; every call returns fresh slices so caller mutations
// cannot affect later decisions.
func (e *BoundaryEvaluator) EvaluateImport(in BoundaryImportInput) BoundaryDecision {
	dec := e.inner.EvaluateImport(config.BoundaryImportInput{
		FromPackage:  in.FromPackage,
		Filename:     in.Filename,
		Generated:    in.Generated,
		TargetImport: in.TargetImport,
	})
	out := BoundaryDecision{Status: BoundaryDecisionStatus(dec.Status)}
	if len(dec.ApplicableBoundaries) > 0 {
		out.ApplicableBoundaries = append([]string(nil), dec.ApplicableBoundaries...)
	}
	if len(dec.ExemptedBy) > 0 {
		out.ExemptedBy = append([]string(nil), dec.ExemptedBy...)
	}
	if len(dec.Violations) > 0 {
		out.Violations = make([]BoundaryViolation, len(dec.Violations))
		for i, v := range dec.Violations {
			out.Violations[i] = BoundaryViolation{
				Boundary: v.Boundary,
				Severity: string(v.Severity),
				Reason:   v.Reason,
			}
		}
	}
	return out
}
