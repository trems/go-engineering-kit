package analyzers

import (
	"go/ast"
	"go/types"

	"golang.org/x/tools/go/analysis"

	"github.com/trems/go-engineering-kit/archcheck/internal/config"
)

// CrossConv reports direct conversions that launder protected domain identifier
// types: a named basic type declared in a protected_packages match converted to
// or from a basic type, an untyped constant, or another named basic type
// outside the declaring package.
//
// Conversions inside the package that declares the domain type are allowed:
// that is where Parse/New helpers live. Conversions with no protected named
// basic type involved (string(bytes), time.Duration(n)) are left alone.
// Setting crossconv.allow_to_basic: true permits converting a domain type to a
// plain basic type during brownfield migration while still blocking
// TaskID(raw), SessionID(taskID), Quantity(3), and conversions to named types.
var CrossConv = &analysis.Analyzer{ //nolint:gochecknoglobals // exported *analysis.Analyzer is the package's public API
	Name: "crossconv",
	Doc:  "report basic-type conversions to, from, or between protected domain types outside the declaring package",
	Run:  runCrossConv,
}

func runCrossConv(pass *analysis.Pass) (any, error) {
	cfg, minSev, err := loadSettings(pass)
	if err != nil {
		return nil, err
	}
	sev := cfg.CrossConv.EffectiveSeverity()
	if sev == config.SeverityOff {
		return nil, nil //nolint:nilnil // go/analysis Analyzer.Run returns (nil, nil) when no result value is produced
	}
	c := crossConvChecker{
		pass:     pass,
		cfg:      cfg,
		sev:      sev,
		minSev:   minSev,
		prefixes: cfg.ConstructorPrefixes(),
	}
	for _, file := range pass.Files {
		if fileSkippedFor(pass, file, cfg, cfg.CrossConv.IgnoreTests) {
			continue
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				c.checkCall(call)
			}
			return true
		})
	}
	return nil, nil //nolint:nilnil // go/analysis Analyzer.Run returns (nil, nil) when no result value is produced
}

type crossConvChecker struct {
	pass     *analysis.Pass
	cfg      *config.Config
	sev      config.Severity
	minSev   config.Severity
	prefixes []string
}

func (c crossConvChecker) checkCall(call *ast.CallExpr) {
	if len(call.Args) != 1 {
		return
	}
	target, ok := conversionTarget(c.pass, call.Fun)
	if !ok {
		return
	}
	arg := call.Args[0]
	src, isConst, ok := conversionOperand(c.pass, arg)
	if !ok {
		return
	}
	if _, ok := basicUnderlying(target); !ok {
		return
	}
	if _, ok := basicUnderlying(src); !ok {
		return
	}
	targetDomain := protectedBasicNamed(target, c.cfg)
	srcDomain := protectedBasicNamed(src, c.cfg)
	if targetDomain == nil && srcDomain == nil {
		return
	}
	if c.allowedConversion(target, targetDomain, srcDomain) {
		return
	}
	c.reportConversion(call, target, src, targetDomain, srcDomain, isConst)
}

func conversionTarget(pass *analysis.Pass, fun ast.Expr) (types.Type, bool) {
	funTV, ok := pass.TypesInfo.Types[fun]
	if !ok || !funTV.IsType() {
		return nil, false
	}
	return types.Unalias(funTV.Type), true
}

func conversionOperand(pass *analysis.Pass, arg ast.Expr) (types.Type, bool, bool) {
	argTV := pass.TypesInfo.Types[arg]
	src := argTV.Type
	if src == nil {
		src = pass.TypesInfo.TypeOf(arg)
	}
	if src == nil {
		return nil, false, false
	}
	return types.Unalias(src), isConstantOperand(pass, arg, argTV), true
}

// allowedConversion reports exemptions: ignored types, conversions owned by
// the declaring package, and the configured brownfield/DTO escape hatches.
func (c crossConvChecker) allowedConversion(target types.Type, targetDomain, srcDomain *types.Named) bool {
	if typeIgnored(c.cfg.CrossConv.IgnoreTypes, targetDomain) ||
		typeIgnored(c.cfg.CrossConv.IgnoreTypes, srcDomain) {
		return true
	}
	// Approved conversion code lives next to the domain type: exempt only when
	// every involved protected type is declared by this package.
	if declaredInPackage(targetDomain, c.pass.Pkg) && declaredInPackage(srcDomain, c.pass.Pkg) {
		return true
	}
	// Brownfield escape hatch: domain -> plain basic (string(id)) only.
	if c.cfg.CrossConv.AllowToBasic && srcDomain != nil && targetDomain == nil {
		if _, ok := target.(*types.Basic); ok {
			return true
		}
	}
	// Domain -> named basic in an explicitly allowed target package
	// (DTO/generated/proto layers); raw->domain and domain->domain stay blocked.
	return srcDomain != nil && targetDomain == nil &&
		targetNamedInAllowedPackages(c.cfg.CrossConv.AllowTargetPackages, target)
}

func declaredInPackage(named *types.Named, pkg *types.Package) bool {
	return named == nil || named.Obj().Pkg() == pkg
}

func (c crossConvChecker) reportConversion(call *ast.CallExpr, target, src types.Type, targetDomain, srcDomain *types.Named, isConst bool) {
	if targetDomain != nil && srcDomain != nil && sameNamed(targetDomain, srcDomain) {
		if !isConst {
			// Redundant conversion of the same named type is not a construction
			// path; leave it to unconvert.
			return
		}
		reportf(c.pass, c.sev, c.minSev, call.Pos(), RuleCrossConv,
			"crossconv: constant conversion to %s manufactures a domain value without validation; %s",
			typeLabel(target), remediationFor(targetDomain, c.prefixes))
		return
	}
	switch {
	case isConst && targetDomain != nil:
		reportf(c.pass, c.sev, c.minSev, call.Pos(), RuleCrossConv,
			"crossconv: constant conversion to %s manufactures a domain value without validation; %s",
			typeLabel(target), remediationFor(targetDomain, c.prefixes))
	case targetDomain != nil && srcDomain != nil:
		reportf(c.pass, c.sev, c.minSev, call.Pos(), RuleCrossConv,
			"crossconv: conversion from %s to %s bypasses validation on %s; %s",
			typeLabel(src), typeLabel(target), typeLabel(target),
			remediationFor(targetDomain, c.prefixes))
	case targetDomain != nil:
		reportf(c.pass, c.sev, c.minSev, call.Pos(), RuleCrossConv,
			"crossconv: conversion from %s to protected type %s bypasses its constructor; %s",
			typeLabel(src), typeLabel(target),
			remediationFor(targetDomain, c.prefixes))
	default: // srcDomain != nil, targetDomain == nil
		reportf(c.pass, c.sev, c.minSev, call.Pos(), RuleCrossConv,
			"crossconv: conversion from protected type %s to %s strips the domain type; keep the domain type and use its accessor/formatting method instead",
			typeLabel(src), typeLabel(target))
	}
}

func targetNamedInAllowedPackages(patterns []string, target types.Type) bool {
	if len(patterns) == 0 {
		return false
	}
	named := namedOf(target)
	if named == nil || named.Obj() == nil || named.Obj().Pkg() == nil {
		return false
	}
	return config.MatchAny(patterns, named.Obj().Pkg().Path())
}

func protectedBasicNamed(t types.Type, cfg *config.Config) *types.Named {
	named := namedOf(t)
	if named == nil || named.Obj() == nil || named.Obj().Pkg() == nil {
		return nil
	}
	if _, ok := basicUnderlying(named); !ok {
		return nil
	}
	if !cfg.Protected(named.Obj().Pkg().Path()) {
		return nil
	}
	return named
}

func isConstantOperand(pass *analysis.Pass, arg ast.Expr, tv types.TypeAndValue) bool {
	if tv.Value != nil {
		return true
	}
	if id, ok := ast.Unparen(arg).(*ast.Ident); ok {
		_, ok := pass.TypesInfo.Uses[id].(*types.Const)
		return ok
	}
	return false
}

func remediationFor(named *types.Named, prefixes []string) string {
	if ctor := constructorFor(named, prefixes); ctor != nil {
		return "call " + funcLabel(ctor) + "(...) instead"
	}
	return "call the " + typeLabel(named) + " constructor or Parse helper instead"
}
