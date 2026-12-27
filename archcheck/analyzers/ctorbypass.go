package analyzers

import (
	"go/ast"
	"go/token"
	"go/types"
	"strings"

	"golang.org/x/tools/go/analysis"

	"github.com/trems/go-engineering-kit/archcheck/internal/config"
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
var CtorBypass = &analysis.Analyzer{ //nolint:gochecknoglobals // exported *analysis.Analyzer is the package's public API
	Name: "ctorbypass",
	Doc:  "report composite literals and new(T) that bypass exported constructors on protected domain types",
	Run:  runCtorBypass,
}

func runCtorBypass(pass *analysis.Pass) (any, error) {
	cfg, minSev, err := loadSettings(pass)
	if err != nil {
		return nil, err
	}
	sev := cfg.CtorBypass.EffectiveSeverity()
	if sev == config.SeverityOff {
		return nil, nil //nolint:nilnil // go/analysis Analyzer.Run returns (nil, nil) when no result value is produced
	}
	if cfg.CtorBypass.AllowInExternalTests && isExternalTestPackage(pass) {
		return nil, nil //nolint:nilnil // go/analysis Analyzer.Run returns (nil, nil) when no result value is produced
	}
	c := ctorBypassChecker{
		pass:     pass,
		cfg:      cfg,
		sev:      sev,
		minSev:   minSev,
		prefixes: cfg.ConstructorPrefixes(),
	}
	for _, file := range pass.Files {
		c.checkFile(file)
	}
	return nil, nil //nolint:nilnil // go/analysis Analyzer.Run returns (nil, nil) when no result value is produced
}

type ctorBypassChecker struct {
	pass     *analysis.Pass
	cfg      *config.Config
	sev      config.Severity
	minSev   config.Severity
	prefixes []string
}

func (c ctorBypassChecker) checkFile(file *ast.File) {
	filename := filenameOf(c.pass, file)
	if c.cfg.ShouldSkipFileFor(filename, c.pass.Pkg.Path(), file, c.cfg.CtorBypass.IgnoreTests) {
		return
	}
	if config.MatchesFilePatterns(c.cfg.CtorBypass.AllowInPaths, filename, c.pass.Pkg.Path()) {
		return
	}
	allowed := errorReturnZeroLiterals(c.pass, file)
	stack := make([]bool, 0, 8)
	ast.Inspect(file, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return true
		}
		allowedCtx := len(stack) > 0 && stack[len(stack)-1]
		if fn, ok := n.(*ast.FuncDecl); ok {
			allowedCtx = funcAllowed(fn, c.cfg.CtorBypass.AllowInFuncs)
		}
		stack = append(stack, allowedCtx)
		if !allowedCtx {
			c.checkBypassNode(n, allowed)
		}
		return true
	})
}

func (c ctorBypassChecker) checkBypassNode(n ast.Node, allowed map[*ast.CompositeLit]bool) {
	switch n := n.(type) {
	case *ast.CompositeLit:
		if len(n.Elts) == 0 && allowed[n] {
			return
		}
		c.reportBypass(n, c.pass.TypesInfo.TypeOf(n), false)
	case *ast.CallExpr:
		if isNewBuiltin(c.pass, n) {
			c.reportBypass(n, c.pass.TypesInfo.TypeOf(n.Args[0]), true)
		}
	}
}

func (c ctorBypassChecker) reportBypass(node ast.Node, t types.Type, isNew bool) {
	named := namedOf(t)
	if named == nil || named.Obj() == nil || named.Obj().Pkg() == nil {
		return
	}
	obj := named.Obj()
	if obj.Pkg() == c.pass.Pkg || !c.cfg.Protected(obj.Pkg().Path()) {
		return
	}
	if typeIgnored(c.cfg.CtorBypass.IgnoreTypes, named) {
		return
	}
	ctor := constructorFor(named, c.prefixes)
	if ctor == nil {
		return
	}
	label := typeLabel(t)
	ctorLabel := funcLabel(ctor)
	if isNew {
		reportf(c.pass, c.sev, c.minSev, node.Pos(), RuleCtorBypass,
			"ctorbypass: new(%s) bypasses constructor %s; call %s(...) instead to preserve validation",
			label, ctorLabel, ctorLabel)
		return
	}
	reportf(c.pass, c.sev, c.minSev, node.Pos(), RuleCtorBypass,
		"ctorbypass: composite literal of %s bypasses constructor %s; call %s(...) instead to preserve validation",
		label, ctorLabel, ctorLabel)
}

// funcAllowed reports whether fn's name or receiver-qualified name matches
// allow_in_funcs. Closures inherit their enclosing function's decision.
func funcAllowed(fn *ast.FuncDecl, patterns []string) bool {
	if fn == nil || len(patterns) == 0 || fn.Name == nil {
		return false
	}
	recv, ptr := "", false
	if fn.Recv != nil && len(fn.Recv.List) > 0 {
		recv, ptr = receiverName(fn.Recv.List[0].Type)
	}
	for _, pattern := range patterns {
		if matchFuncPattern(pattern, fn.Name.Name, recv, ptr) {
			return true
		}
	}
	return false
}

func matchFuncPattern(pattern, name, recv string, ptr bool) bool {
	pattern = strings.TrimSpace(pattern)
	// Receiver-qualified patterns compare the receiver name separately so a
	// glob `*` in `(*Repo).Method` cannot match `(*ValueRepo).Method`.
	if strings.HasPrefix(pattern, "(*") {
		rest := strings.TrimPrefix(pattern, "(*")
		if idx := strings.Index(rest, ")."); idx >= 0 {
			return ptr && recv != "" &&
				config.Match(rest[:idx], recv) &&
				config.Match(rest[idx+2:], name)
		}
	}
	if strings.HasPrefix(pattern, "(") {
		rest := strings.TrimPrefix(pattern, "(")
		if idx := strings.Index(rest, ")."); idx >= 0 {
			return !ptr && recv != "" &&
				config.Match(rest[:idx], recv) &&
				config.Match(rest[idx+2:], name)
		}
	}
	if config.Match(pattern, name) {
		return true
	}
	if recv == "" {
		return false
	}
	if ptr && config.Match(pattern, "*"+recv+"."+name) {
		return true
	}
	return !ptr && config.Match(pattern, recv+"."+name)
}

func receiverName(expr ast.Expr) (string, bool) {
	ptr := false
	if star, ok := expr.(*ast.StarExpr); ok {
		ptr = true
		expr = star.X
	}
	switch x := expr.(type) {
	case *ast.IndexExpr:
		expr = x.X
	case *ast.IndexListExpr:
		expr = x.X
	}
	switch x := expr.(type) {
	case *ast.Ident:
		return x.Name, ptr
	case *ast.SelectorExpr:
		return x.Sel.Name, ptr
	}
	return "", ptr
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
