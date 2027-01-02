package analyzers

import (
	"fmt"
	"go/ast"
	"go/token"
	"path/filepath"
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
	boundaries := config.NewBoundaryEvaluator(cfg).ForPackage(pkgPath)
	// The layout check runs independently of boundary matching so empty or
	// non-matching boundaries lists cannot bypass it.
	if cfg.PackageLayout.EffectiveSeverity() != config.SeverityOff {
		checkPackageLayout(pass, cfg, minSev, pkgPath, archSummary)
	}
	if !boundaries.HasBoundaries() {
		return nil, nil //nolint:nilnil // go/analysis Analyzer.Run returns (nil, nil) when no result value is produced
	}
	for _, file := range pass.Files {
		filename := filenameOf(pass, file)
		generated := ast.IsGenerated(file)
		for _, spec := range file.Imports {
			checkBoundaryImport(pass, minSev, pkgPath, boundaries, filename, generated, spec, archSummary)
		}
	}
	return nil, nil //nolint:nilnil // go/analysis Analyzer.Run returns (nil, nil) when no result value is produced
}

// checkPackageLayout reports the package itself as an unlisted package when
// its import path matches no package_layout.allowed_packages pattern. The
// diagnostic anchors at the package clause of the lexicographically first
// eligible file, independent of pass.Files order.
func checkPackageLayout(pass *analysis.Pass, cfg *config.Config, minSev config.Severity, pkgPath, archSummary string) {
	pl := cfg.PackageLayout
	if config.MatchAny(pl.AllowedPackages, pkgPath) {
		return
	}
	var anchor token.Pos
	firstName := ""
	for _, file := range pass.Files {
		filename := filenameOf(pass, file)
		if cfg.ShouldSkipFileFor(filename, pkgPath, file, pl.IgnoreTests) {
			continue
		}
		if firstName == "" || filepath.ToSlash(filename) < filepath.ToSlash(firstName) {
			firstName = filename
			anchor = file.Package
		}
	}
	if anchor == token.NoPos {
		return // no eligible files (generated/test-only/excluded package)
	}
	reason := strings.TrimSpace(pl.Reason)
	if reason == "" {
		reason = "package is not listed in package_layout.allowed_packages"
	}
	reportf(pass, pl.EffectiveSeverity(), minSev, anchor, RuleDomainBoundary,
		"domainboundary (unlisted-package): package %s is not in package_layout.allowed_packages: %s; move it into an allowed layer or deliberately review and update package_layout in archcheck.yaml%s",
		pkgPath, reason, architectureSuffix(archSummary))
}

func checkBoundaryImport(pass *analysis.Pass, minSev config.Severity, pkgPath string, boundaries config.PackageBoundaryEvaluator, filename string, generated bool, spec *ast.ImportSpec, archSummary string) {
	imp, err := strconv.Unquote(spec.Path.Value)
	if err != nil {
		return
	}
	decision := boundaries.EvaluateImport(config.BoundaryImportInput{
		FromPackage:  pkgPath,
		Filename:     filename,
		Generated:    generated,
		TargetImport: imp,
	})
	for _, violation := range decision.Violations {
		// Every matching boundary reports: overlap must not depend on
		// YAML order or hide lower-severity rules behind the first hit.
		reportf(pass, violation.Severity, minSev, spec.Path.Pos(), RuleDomainBoundary,
			"domainboundary (%s): package %s must not import %q: %s; move the dependency to an outer layer, define a port interface in an allowed package, or update boundaries in archcheck.yaml if intentional%s",
			violation.Boundary, pkgPath, imp, violation.Reason, architectureSuffix(archSummary))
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
