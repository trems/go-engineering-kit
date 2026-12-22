package analyzers

import (
	"go/ast"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/analysis"
)

// CtorBypass reports composite literals (T{...}, &T{...}) and new(T) outside
// the declaring package when T belongs to a protected_packages match and its
// package exports a configured constructor (New<T>/Parse<T> by default)
// returning T or *T.
//
// Handles generics (via Named.Origin()), type aliases (types.Unalias) and both
// value and pointer constructors. Two idiomatic zero-value forms are allowed:
//   - variable declarations such as `var id domain.TaskID`
//   - an empty `T{}` or `&T{}` returned as one result of a multi-result return
//     that also returns a non-nil error value, e.g. `return domain.Order{}, err`.
var CtorBypass = &analysis.Analyzer{
	Name: "ctorbypass",
	Doc:  "report composite literals and new(T) that bypass exported constructors on protected domain types",
	Run:  runCtorBypass,
}

func runCtorBypass(pass *analysis.Pass) (any, error) {
	cfg, err := loadConfig(pass)
	if err != nil {
		return nil, err
	}
	if !cfg.CtorBypass.Enabled {
		return nil, nil
	}
	if cfg.CtorBypass.AllowInExternalTests && isExternalTestPackage(pass) {
		return nil, nil
	}
	prefixes := cfg.ConstructorPrefixes()

	check := func(node ast.Node, t types.Type, isNew bool) {
		named := namedOf(t)
		if named == nil || named.Obj() == nil || named.Obj().Pkg() == nil {
			return
		}
		obj := named.Obj()
		if obj.Pkg() == pass.Pkg {
			return
		}
		if !cfg.Protected(obj.Pkg().Path()) {
			return
		}
		if typeIgnored(cfg.CtorBypass.IgnoreTypes, named) {
			return
		}
		ctor := constructorFor(named, prefixes)
		if ctor == nil {
			return
		}
		label := typeLabel(t)
		ctorLabel := funcLabel(ctor)
		if isNew {
			pass.Reportf(node.Pos(),
				"[%s] ctorbypass: new(%s) bypasses constructor %s; call %s(...) instead to preserve validation",
				RuleCtorBypass, label, ctorLabel, ctorLabel)
			return
		}
		pass.Reportf(node.Pos(),
			"[%s] ctorbypass: composite literal of %s bypasses constructor %s; call %s(...) instead to preserve validation",
			RuleCtorBypass, label, ctorLabel, ctorLabel)
	}

	for _, file := range pass.Files {
		if fileSkipped(pass, file, cfg) {
			continue
		}
		allowed := errorReturnZeroLiterals(pass, file)
		ast.Inspect(file, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CompositeLit:
				if len(n.Elts) == 0 && allowed[n] {
					return true
				}
				check(n, pass.TypesInfo.TypeOf(n), false)
			case *ast.CallExpr:
				if isNewBuiltin(pass, n) {
					check(n, pass.TypesInfo.TypeOf(n.Args[0]), true)
				}
			}
			return true
		})
	}
	return nil, nil
}

// errorReturnZeroLiterals returns the empty composite literals (including
// &T{} forms) that appear as direct results of a multi-result return whose
// other results include a non-nil error value.
func errorReturnZeroLiterals(pass *analysis.Pass, file *ast.File) map[*ast.CompositeLit]bool {
	allowed := make(map[*ast.CompositeLit]bool)
	ast.Inspect(file, func(n ast.Node) bool {
		ret, ok := n.(*ast.ReturnStmt)
		if !ok || len(ret.Results) < 2 {
			return true
		}
		hasErr := false
		for _, r := range ret.Results {
			if isErrorType(pass.TypesInfo.TypeOf(r)) {
				hasErr = true
				break
			}
		}
		if !hasErr {
			return true
		}
		for _, r := range ret.Results {
			expr := ast.Unparen(r)
			if unary, ok := expr.(*ast.UnaryExpr); ok && unary.Op == token.AND {
				expr = ast.Unparen(unary.X)
			}
			if lit, ok := expr.(*ast.CompositeLit); ok && len(lit.Elts) == 0 {
				allowed[lit] = true
			}
		}
		return true
	})
	return allowed
}
