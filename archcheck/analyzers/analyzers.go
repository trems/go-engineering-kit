package analyzers

import "golang.org/x/tools/go/analysis"

// All is the analyzer set consumed by multichecker.Main.
var All = []*analysis.Analyzer{ //nolint:gochecknoglobals // exported analyzer set is the package's public API
	CtorBypass,
	CrossConv,
	DomainFields,
	DomainBoundary,
	PassThrough,
}

func init() {
	for _, a := range All {
		addConfigFlag(a)
	}
}
