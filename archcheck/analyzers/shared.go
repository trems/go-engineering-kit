// Package analyzers implements the archcheck architecture rules.
package analyzers

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"path/filepath"
	"strings"

	"golang.org/x/tools/go/analysis"

	"github.com/trems/go-engineering-kit/archcheck/internal/config"
)

// Rule IDs used at the start of every diagnostic.
const (
	RuleCtorBypass     = "ARCH001"
	RuleCrossConv      = "ARCH002"
	RuleDomainFields   = "ARCH003"
	RuleDomainBoundary = "ARCH004"
	RulePassThrough    = "ARCH005"
)

func addConfigFlag(a *analysis.Analyzer) {
	a.Flags.String("config", "", "path to archcheck.yaml (overrides ARCHCHECK_CONFIG and auto-discovery)")
}

func configPathFor(pass *analysis.Pass) string {
	if pass.Analyzer == nil {
		return ""
	}
	f := pass.Analyzer.Flags.Lookup("config")
	if f == nil {
		return ""
	}
	return strings.TrimSpace(f.Value.String())
}

func loadConfig(pass *analysis.Pass) (*config.Config, error) {
	return config.Load(configPathFor(pass), packageDir(pass))
}

func loadSettings(pass *analysis.Pass) (*config.Config, config.Severity, error) {
	cfg, err := loadConfig(pass)
	if err != nil {
		return nil, "", err
	}
	minSev, err := config.LoadMinSeverity()
	if err != nil {
		return nil, "", err
	}
	return cfg, minSev, nil
}

// reportf emits a rule diagnostic at sev if it passes minSev, preserving the
// blocking format `[ARCHxxx] name: ...` and marking advisory/audit tiers.
func reportf(pass *analysis.Pass, sev, minSev config.Severity, pos token.Pos, rule, suffix string, args ...any) bool {
	if !sev.ReportAt(minSev) {
		return false
	}
	body := fmt.Sprintf(suffix, args...)
	switch sev {
	case config.SeverityAdvisory, config.SeverityAudit:
		pass.Reportf(pos, "[%s] [%s] %s", rule, sev, body)
	case config.SeverityBlocking, config.SeverityOff:
		pass.Reportf(pos, "[%s] %s", rule, body)
	}
	return true
}

// packageDir returns the directory of the analyzed package's first source
// file, used as the starting point for config auto-discovery.
func packageDir(pass *analysis.Pass) string {
	if len(pass.Files) > 0 {
		if filename := filenameOf(pass, pass.Files[0]); filename != "" {
			return filepath.Dir(filename)
		}
	}
	return ""
}

func filenameOf(pass *analysis.Pass, file *ast.File) string {
	if file == nil {
		return ""
	}
	pos := pass.Fset.Position(file.Pos())
	return pos.Filename
}

func fileSkippedFor(pass *analysis.Pass, file *ast.File, cfg *config.Config, ignoreTests bool) bool {
	return cfg.ShouldSkipFileFor(filenameOf(pass, file), pass.Pkg.Path(), file, ignoreTests)
}

func isExternalTestPackage(pass *analysis.Pass) bool {
	return pass.Pkg != nil && strings.HasSuffix(pass.Pkg.Name(), "_test")
}

// namedOf resolves aliases and generic instantiations to their underlying
// named type.
func namedOf(t types.Type) *types.Named {
	if t == nil {
		return nil
	}
	named, _ := types.Unalias(t).(*types.Named)
	return named
}

// basicUnderlying reports whether t has an underlying basic type. Untyped
// constant types count; unsafe.Pointer and invalid types do not.
func basicUnderlying(t types.Type) (*types.Basic, bool) {
	if t == nil {
		return nil, false
	}
	b, ok := types.Unalias(t).Underlying().(*types.Basic)
	if !ok || b.Kind() == types.Invalid || b.Kind() == types.UnsafePointer {
		return nil, false
	}
	return b, true
}

func sameNamed(a, b *types.Named) bool {
	if a == nil || b == nil || a.Obj() == nil || b.Obj() == nil {
		return false
	}
	return a.Origin().Obj() == b.Origin().Obj()
}

// typeIgnored reports whether the named type matches any ignore_types
// pattern. Patterns match the type name, pkg.Type, or full importpath.Type,
// with the same glob semantics as package patterns.
func typeIgnored(patterns []string, named *types.Named) bool {
	if named == nil || named.Obj() == nil || len(patterns) == 0 {
		return false
	}
	obj := named.Obj()
	candidates := []string{obj.Name()}
	if obj.Pkg() != nil {
		candidates = append(candidates,
			obj.Pkg().Name()+"."+obj.Name(),
			obj.Pkg().Path()+"."+obj.Name(),
		)
	}
	for _, cand := range candidates {
		if config.MatchAny(patterns, cand) {
			return true
		}
	}
	return false
}

// constructorFor returns the exported constructor named <prefix><Type> in
// T's package whose results include T or *T. Generic instances are matched
// via Named.Origin().Obj().
func constructorFor(named *types.Named, prefixes []string) *types.Func {
	if named == nil || named.Obj() == nil || named.Obj().Pkg() == nil {
		return nil
	}
	if _, ok := named.Underlying().(*types.Interface); ok {
		return nil
	}
	scope := named.Obj().Pkg().Scope()
	for _, prefix := range prefixes {
		fn, ok := scope.Lookup(prefix + named.Obj().Name()).(*types.Func)
		if !ok || !fn.Exported() || fn.Type() == nil {
			continue
		}
		sig, ok := fn.Type().(*types.Signature)
		if ok && returnsType(sig, named) {
			return fn
		}
	}
	return nil
}

func returnsType(sig *types.Signature, target *types.Named) bool {
	targetObj := target.Origin().Obj()
	results := sig.Results()
	for i := 0; i < results.Len(); i++ {
		t := types.Unalias(results.At(i).Type())
		if ptr, ok := t.(*types.Pointer); ok {
			t = types.Unalias(ptr.Elem())
		}
		if n, ok := t.(*types.Named); ok && n.Origin().Obj() == targetObj {
			return true
		}
	}
	return false
}

// typeLabel renders t compactly without full import paths.
func typeLabel(t types.Type) string {
	if t == nil {
		return "<nil>"
	}
	return types.TypeString(types.Unalias(t), func(p *types.Package) string {
		if p == nil {
			return ""
		}
		return p.Name()
	})
}

func funcLabel(fn *types.Func) string {
	if fn == nil {
		return ""
	}
	if fn.Pkg() != nil {
		return fn.Pkg().Name() + "." + fn.Name()
	}
	return fn.Name()
}

func isNewBuiltin(pass *analysis.Pass, call *ast.CallExpr) bool {
	if len(call.Args) != 1 {
		return false
	}
	id, ok := ast.Unparen(call.Fun).(*ast.Ident)
	if !ok {
		return false
	}
	b, ok := pass.TypesInfo.Uses[id].(*types.Builtin)
	return ok && b.Name() == "new"
}

func isErrorType(t types.Type) bool {
	if t == nil {
		return false
	}
	if b, ok := t.(*types.Basic); ok && b.Kind() == types.UntypedNil {
		return false
	}
	return types.AssignableTo(t, types.Universe.Lookup("error").Type())
}
