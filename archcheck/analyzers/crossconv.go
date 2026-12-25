package analyzers

import (
	"go/ast"
	"go/types"

	"golang.org/x/tools/go/analysis"

	"go-engineering-kit/archcheck/internal/config"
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
var CrossConv = &analysis.Analyzer{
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
		return nil, nil
	}
	prefixes := cfg.ConstructorPrefixes()

	for _, file := range pass.Files {
		if fileSkippedFor(pass, file, cfg, cfg.CrossConv.IgnoreTests) {
			continue
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) != 1 {
				return true
			}
			funTV, ok := pass.TypesInfo.Types[call.Fun]
			if !ok || !funTV.IsType() {
				return true
			}
			target := types.Unalias(funTV.Type)

			arg := call.Args[0]
			argTV := pass.TypesInfo.Types[arg]
			src := argTV.Type
			if src == nil {
				src = pass.TypesInfo.TypeOf(arg)
			}
			if src == nil {
				return true
			}
			src = types.Unalias(src)
			if _, ok := basicUnderlying(target); !ok {
				return true
			}
			if _, ok := basicUnderlying(src); !ok {
				return true
			}

			targetDomain := protectedBasicNamed(target, cfg)
			srcDomain := protectedBasicNamed(src, cfg)
			if targetDomain == nil && srcDomain == nil {
				return true
			}
			if typeIgnored(cfg.CrossConv.IgnoreTypes, targetDomain) ||
				typeIgnored(cfg.CrossConv.IgnoreTypes, srcDomain) {
				return true
			}
			// Approved conversion code lives next to the domain type: exempt
			// only when every involved protected type is declared by this package.
			if (targetDomain == nil || targetDomain.Obj().Pkg() == pass.Pkg) &&
				(srcDomain == nil || srcDomain.Obj().Pkg() == pass.Pkg) {
				return true
			}
			// Brownfield escape hatch: domain -> plain basic (string(id)) only.
			if cfg.CrossConv.AllowToBasic && srcDomain != nil && targetDomain == nil {
				if _, ok := target.(*types.Basic); ok {
					return true
				}
			}
			// Domain -> named basic in an explicitly allowed target package
			// (DTO/generated/proto layers); raw->domain and domain->domain
			// stay blocked.
			if srcDomain != nil && targetDomain == nil &&
				targetNamedInAllowedPackages(cfg.CrossConv.AllowTargetPackages, target) {
				return true
			}

			isConst := isConstantOperand(pass, arg, argTV)
			if targetDomain != nil && srcDomain != nil && sameNamed(targetDomain, srcDomain) {
				if !isConst {
					// Redundant conversion of the same named type is not a
					// construction path; leave it to unconvert.
					return true
				}
				reportf(pass, sev, minSev, call.Pos(), RuleCrossConv,
					"crossconv: constant conversion to %s manufactures a domain value without validation; %s",
					typeLabel(target), remediationFor(targetDomain, prefixes))
				return true
			}

			switch {
			case isConst && targetDomain != nil:
				reportf(pass, sev, minSev, call.Pos(), RuleCrossConv,
					"crossconv: constant conversion to %s manufactures a domain value without validation; %s",
					typeLabel(target), remediationFor(targetDomain, prefixes))
			case targetDomain != nil && srcDomain != nil:
				reportf(pass, sev, minSev, call.Pos(), RuleCrossConv,
					"crossconv: conversion from %s to %s bypasses validation on %s; %s",
					typeLabel(src), typeLabel(target), typeLabel(target),
					remediationFor(targetDomain, prefixes))
			case targetDomain != nil:
				reportf(pass, sev, minSev, call.Pos(), RuleCrossConv,
					"crossconv: conversion from %s to protected type %s bypasses its constructor; %s",
					typeLabel(src), typeLabel(target),
					remediationFor(targetDomain, prefixes))
			default: // srcDomain != nil, targetDomain == nil
				reportf(pass, sev, minSev, call.Pos(), RuleCrossConv,
					"crossconv: conversion from protected type %s to %s strips the domain type; keep the domain type and use its accessor/formatting method instead",
					typeLabel(src), typeLabel(target))
			}
			return true
		})
	}
	return nil, nil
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
