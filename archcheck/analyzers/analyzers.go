package analyzers

import "golang.org/x/tools/go/analysis"

// All is the analyzer set consumed by multichecker.Main.
var All = []*analysis.Analyzer{
	CtorBypass,
	CrossConv,
	DomainFields,
	DomainBoundary,
}

func init() {
	for _, a := range All {
		addConfigFlag(a)
	}
}
