package analyzers

import (
	"go/ast"
	"go/types"

	"golang.org/x/tools/go/analysis"

	"github.com/trems/go-engineering-kit/archcheck/internal/config"
)

// PassThrough reports shallow forwarding functions and methods that only
// forward their parameters verbatim to one call without adding decisions or
// hiding complexity. Experimental; disabled unless passthrough.enabled is true.
var PassThrough = &analysis.Analyzer{ //nolint:gochecknoglobals // exported *analysis.Analyzer is the package's public API
	Name: "passthrough",
	Doc:  "report shallow forwarding functions and methods that only pass their arguments through to a single call",
	Run:  runPassThrough,
}

func runPassThrough(pass *analysis.Pass) (any, error) {
	cfg, minSev, err := loadSettings(pass)
	if err != nil {
		return nil, err
	}
	sev := cfg.PassThrough.EffectiveSeverity()
	if sev == config.SeverityOff {
		return nil, nil //nolint:nilnil // go/analysis Analyzer.Run returns (nil, nil) when no result value is produced
	}
	c := passThroughChecker{pass: pass, cfg: cfg, sev: sev, minSev: minSev}
	for _, file := range pass.Files {
		if fileSkippedFor(pass, file, cfg, cfg.PassThrough.IgnoreTests) {
			continue
		}
		if config.MatchesFilePatterns(cfg.PassThrough.AllowInPaths, filenameOf(pass, file), pass.Pkg.Path()) {
			continue
		}
		c.checkFile(file)
	}
	return nil, nil //nolint:nilnil // go/analysis Analyzer.Run returns (nil, nil) when no result value is produced
}

type passThroughChecker struct {
	pass   *analysis.Pass
	cfg    *config.Config
	sev    config.Severity
	minSev config.Severity
}

func (c passThroughChecker) checkFile(file *ast.File) {
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok {
			continue
		}
		c.checkFunc(fn)
	}
}

func (c passThroughChecker) checkFunc(fn *ast.FuncDecl) {
	if funcAllowed(fn, c.cfg.PassThrough.IgnoreFuncs) || isProtocolMethod(fn) {
		return
	}
	if fn.Body == nil || len(fn.Body.List) != 1 {
		return
	}
	call := singleCall(fn.Body.List[0])
	if call == nil || rejectedCallee(c.pass, call) {
		return
	}
	params, variadic, ok := declaredParams(c.pass, fn)
	if !ok || !argsForwardParams(c.pass, call, params, variadic) {
		return
	}
	if len(params) == 0 && !zeroArgMethodForward(c.pass, fn, call) {
		return
	}
	reportf(c.pass, c.sev, c.minSev, fn.Pos(), RulePassThrough,
		"passthrough: %s only forwards arguments to %s without adding decisions or hiding complexity",
		funcLabelFor(c.pass, fn), calleeLabelFor(c.pass, call))
}

func isProtocolMethod(fn *ast.FuncDecl) bool {
	if fn.Recv == nil || len(fn.Recv.List) == 0 || fn.Name == nil {
		return false
	}
	switch fn.Name.Name {
	case "Close", "String", "Error", "Unwrap", "GoString",
		"MarshalJSON", "UnmarshalJSON", "MarshalText", "UnmarshalText":
		return true
	}
	return false
}

func singleCall(stmt ast.Stmt) *ast.CallExpr {
	switch s := stmt.(type) {
	case *ast.ReturnStmt:
		if len(s.Results) != 1 {
			return nil
		}
		call, _ := ast.Unparen(s.Results[0]).(*ast.CallExpr)
		return call
	case *ast.ExprStmt:
		call, _ := ast.Unparen(s.X).(*ast.CallExpr)
		return call
	}
	return nil
}

func rejectedCallee(pass *analysis.Pass, call *ast.CallExpr) bool {
	if _, ok := ast.Unparen(call.Fun).(*ast.FuncLit); ok {
		return true
	}
	if pass.TypesInfo.Types[call.Fun].IsType() {
		return true
	}
	if id, ok := ast.Unparen(call.Fun).(*ast.Ident); ok {
		if _, ok := pass.TypesInfo.Uses[id].(*types.Builtin); ok {
			return true
		}
	}
	return false
}

// declaredParams returns the enclosing function's parameters in order. Any
// unnamed or blank parameter makes the function ineligible.
func declaredParams(pass *analysis.Pass, fn *ast.FuncDecl) ([]*types.Var, bool, bool) {
	if fn.Type == nil || fn.Type.Params == nil {
		return nil, false, false
	}
	fields := fn.Type.Params.List
	var params []*types.Var
	variadic := false
	for i, field := range fields {
		if len(field.Names) == 0 {
			return nil, false, false
		}
		for _, name := range field.Names {
			if name == nil || name.Name == "_" {
				return nil, false, false
			}
			v, ok := pass.TypesInfo.Defs[name].(*types.Var)
			if !ok || v == nil {
				return nil, false, false
			}
			params = append(params, v)
		}
		if i == len(fields)-1 {
			_, variadic = field.Type.(*ast.Ellipsis)
		}
	}
	return params, variadic, true
}

func argsForwardParams(pass *analysis.Pass, call *ast.CallExpr, params []*types.Var, variadic bool) bool {
	if len(call.Args) != len(params) || variadic != call.Ellipsis.IsValid() {
		return false
	}
	for i, arg := range call.Args {
		id, ok := ast.Unparen(arg).(*ast.Ident)
		if !ok || pass.TypesInfo.ObjectOf(id) != params[i] {
			return false
		}
	}
	return true
}

// zeroArgMethodForward accepts a 0-arg method only when it calls the
// same-named method on a field/embedded field of its receiver, e.g.
// `func (r R) Foo() { r.dep.Foo() }`.
func zeroArgMethodForward(pass *analysis.Pass, fn *ast.FuncDecl, call *ast.CallExpr) bool {
	if fn.Recv == nil || len(fn.Recv.List) == 0 || len(call.Args) != 0 {
		return false
	}
	recv := receiverVar(pass, fn)
	if recv == nil {
		return false
	}
	funSel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok || funSel.Sel == nil || fn.Name == nil || funSel.Sel.Name != fn.Name.Name {
		return false
	}
	depSel, ok := ast.Unparen(funSel.X).(*ast.SelectorExpr)
	if !ok {
		return false
	}
	depID, ok := ast.Unparen(depSel.X).(*ast.Ident)
	if !ok || pass.TypesInfo.ObjectOf(depID) != recv {
		return false
	}
	sel := pass.TypesInfo.Selections[depSel]
	return sel != nil && sel.Kind() == types.FieldVal
}

func receiverVar(pass *analysis.Pass, fn *ast.FuncDecl) *types.Var {
	if fn.Recv == nil || len(fn.Recv.List) == 0 {
		return nil
	}
	names := fn.Recv.List[0].Names
	if len(names) == 0 || names[0] == nil || names[0].Name == "_" {
		return nil
	}
	v, _ := pass.TypesInfo.ObjectOf(names[0]).(*types.Var)
	return v
}

func funcLabelFor(pass *analysis.Pass, fn *ast.FuncDecl) string {
	if fn.Name != nil {
		if f, ok := pass.TypesInfo.Defs[fn.Name].(*types.Func); ok && f != nil {
			if label := funcLabel(f); label != "" {
				return label
			}
		}
		return fn.Name.Name
	}
	return "function"
}

func calleeLabelFor(pass *analysis.Pass, call *ast.CallExpr) string {
	fun := ast.Unparen(call.Fun)
	var obj types.Object
	switch f := fun.(type) {
	case *ast.Ident:
		obj = pass.TypesInfo.ObjectOf(f)
	case *ast.SelectorExpr:
		if sel := pass.TypesInfo.Selections[f]; sel != nil {
			obj = sel.Obj()
		} else if f.Sel != nil {
			obj = pass.TypesInfo.Uses[f.Sel]
		}
	}
	if fn, ok := obj.(*types.Func); ok && fn != nil {
		if label := funcLabel(fn); label != "" {
			return label
		}
	}
	if obj != nil && obj.Name() != "" {
		return obj.Name()
	}
	return "callee"
}
