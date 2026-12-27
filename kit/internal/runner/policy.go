package runner

import "github.com/trems/go-engineering-kit/kit/internal/report"

// PolicyOptions is the single severity-policy input: ReportOnly always exits
// 0 (it beats FailOnAdvisory), otherwise any blocking finding exits 1, and
// advisory findings exit 1 only when FailOnAdvisory is set. Audit-tier
// findings never affect the exit code.
type PolicyOptions struct {
	ReportOnly     bool
	FailOnAdvisory bool
}

// DecideExit maps a rendered-ready report and the invocation policy onto the
// process exit code (0 pass, 1 findings per policy).
func DecideExit(rep *report.Report, opts PolicyOptions) int {
	if opts.ReportOnly {
		return 0
	}
	if rep.Summary.Blocking > 0 {
		return 1
	}
	if opts.FailOnAdvisory && rep.Summary.Advisory > 0 {
		return 1
	}
	return 0
}
