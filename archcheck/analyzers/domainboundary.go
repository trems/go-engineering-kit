package analyzers

import (
	"fmt"
	"go/ast"
	"strconv"
	"strings"

	"golang.org/x/tools/go/analysis"

	"github.com/trems/go-engineering-kit/archcheck/internal/config"
)

// DomainBoundary enforces fully config-driven package import boundaries.
// Each boundaries entry declares from package patterns, deny_imports patterns,
// optional allow_imports overrides, and a human reason. It works for any
// directory layout (domain, pkg/core, adapters/pg, api/http, ...).
var DomainBoundary = &analysis.Analyzer{ //nolint:gochecknoglobals // exported *analysis.Analyzer is the package's public API
	Name: "domainboundary",
	Doc:  "report imports denied by configured package boundary rules",
	Run:  runDomainBoundary,
}

func runDomainBoundary(pass *analysis.Pass) (any, error) {
	cfg, minSev, err := loadSettings(pass)
	if err != nil {
		return nil, err
	}
	pkgPath := pass.Pkg.Path()
	archSummary := strings.Join(strings.Fields(cfg.ArchitectureSummary), " ")
	applicable := applicableBoundaries(cfg.Boundaries, pkgPath)
	if len(applicable) == 0 {
		return nil, nil //nolint:nilnil // go/analysis Analyzer.Run returns (nil, nil) when no result value is produced
	}
	for _, file := range pass.Files {
		filename := filenameOf(pass, file)
		if cfg.ShouldSkipFile(filename, pkgPath, file) {
			continue
		}
		isTest := config.IsTestFile(filename)
		for _, spec := range file.Imports {
			checkBoundaryImport(pass, minSev, pkgPath, applicable, spec, isTest, archSummary)
		}
	}
	return nil, nil //nolint:nilnil // go/analysis Analyzer.Run returns (nil, nil) when no result value is produced
}

func applicableBoundaries(all []config.Boundary, pkgPath string) []config.Boundary {
	var applicable []config.Boundary
	for _, b := range all {
		if b.EffectiveSeverity() != config.SeverityOff && config.MatchAny(b.From, pkgPath) {
			applicable = append(applicable, b)
		}
	}
	return applicable
}

func checkBoundaryImport(pass *analysis.Pass, minSev config.Severity, pkgPath string, boundaries []config.Boundary, spec *ast.ImportSpec, isTest bool, archSummary string) {
	imp, err := strconv.Unquote(spec.Path.Value)
	if err != nil {
		return
	}
	for _, b := range boundaries {
		if b.IgnoreTests && isTest {
			continue
		}
		if !config.MatchAny(b.DenyImports, imp) || config.MatchAny(b.AllowImports, imp) {
			continue
		}
		reason := strings.TrimSpace(b.Reason)
		if reason == "" {
			reason = "denied by configured import boundary"
		}
		// Every matching boundary reports: overlap must not depend on
		// YAML order or hide lower-severity rules behind the first hit.
		reportf(pass, b.EffectiveSeverity(), minSev, spec.Path.Pos(), RuleDomainBoundary,
			"domainboundary (%s): package %s must not import %q: %s; move the dependency to an outer layer, define a port interface in an allowed package, or update boundaries in archcheck.yaml if intentional%s",
			b.Name, pkgPath, imp, reason, architectureSuffix(archSummary))
	}
}

// architectureSuffix returns the configured architecture summary as a
// diagnostic suffix, or "" when unset so the message stays byte-for-byte
// identical to the pre-summary behavior.
func architectureSuffix(archSummary string) string {
	if archSummary == "" {
		return ""
	}
	return fmt.Sprintf(" [Architecture: %s]", archSummary)
}
