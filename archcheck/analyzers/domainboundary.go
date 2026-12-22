package analyzers

import (
	"strconv"
	"strings"

	"golang.org/x/tools/go/analysis"

	"go-engineering-kit/archcheck/internal/config"
)

// DomainBoundary enforces fully config-driven package import boundaries.
// Each boundaries entry declares from package patterns, deny_imports patterns,
// optional allow_imports overrides, and a human reason. It works for any
// directory layout (domain, pkg/core, adapters/pg, api/http, ...).
var DomainBoundary = &analysis.Analyzer{
	Name: "domainboundary",
	Doc:  "report imports denied by configured package boundary rules",
	Run:  runDomainBoundary,
}

func runDomainBoundary(pass *analysis.Pass) (any, error) {
	cfg, err := loadConfig(pass)
	if err != nil {
		return nil, err
	}
	if len(cfg.Boundaries) == 0 {
		return nil, nil
	}
	pkgPath := pass.Pkg.Path()
	var applicable []config.Boundary
	for _, b := range cfg.Boundaries {
		if config.MatchAny(b.From, pkgPath) {
			applicable = append(applicable, b)
		}
	}
	if len(applicable) == 0 {
		return nil, nil
	}

	for _, file := range pass.Files {
		if fileSkipped(pass, file, cfg) {
			continue
		}
		for _, spec := range file.Imports {
			imp, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				continue
			}
			for _, b := range applicable {
				if !config.MatchAny(b.DenyImports, imp) {
					continue
				}
				if config.MatchAny(b.AllowImports, imp) {
					continue
				}
				reason := strings.TrimSpace(b.Reason)
				if reason == "" {
					reason = "denied by configured import boundary"
				}
				pass.Reportf(spec.Path.Pos(),
					"[%s] domainboundary (%s): package %s must not import %q: %s; move the dependency to an outer layer, define a port interface in an allowed package, or update boundaries in archcheck.yaml if intentional",
					RuleDomainBoundary, b.Name, pkgPath, imp, reason)
				break
			}
		}
	}
	return nil, nil
}
