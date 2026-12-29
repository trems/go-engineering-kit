package runner

import "github.com/trems/go-engineering-kit/kit/internal/report"

// PolicyOptions is the single exit-policy input: HasFatal always exits 2
// (beating ReportOnly); otherwise ReportOnly exits 0 (beating FailOnAdvisory
// and FailOnGate), any blocking finding exits 1, advisory findings exit 1 only
// with FailOnAdvisory, and gate findings exit 1 only with FailOnGate.
// Audit-tier findings never affect the exit code.
type PolicyOptions struct {
	ReportOnly     bool
	FailOnAdvisory bool
	FailOnGate     bool
	HasFatal       bool
}

// DecideExit maps a rendered-ready report and the invocation policy onto the
// process exit code (2 fatal, 0 pass/report-only, 1 findings per policy).
func DecideExit(rep *report.Report, opts PolicyOptions) int {
	if opts.HasFatal {
		return 2
	}
	if opts.ReportOnly {
		return 0
	}
	if rep.Summary.Blocking > 0 {
		return 1
	}
	if opts.FailOnAdvisory && rep.Summary.Advisory > 0 {
		return 1
	}
	if opts.FailOnGate && len(rep.GateFindings) > 0 {
		return 1
	}
	return 0
}
