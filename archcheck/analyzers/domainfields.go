package analyzers

import (
	"go/ast"
	"go/token"
	"go/types"
	"strings"

	"golang.org/x/tools/go/analysis"

	"github.com/trems/go-engineering-kit/archcheck/internal/config"
)

// DomainFields reports exported struct fields on constructor-backed types in
// protected packages. Exported fields let callers mutate or construct a
// supposedly validated value without going through the constructor.
//
// A struct doc comment containing the configured dto_marker (default
// "archcheck:dto") opts the type out as a plain data transfer object / read
// model. When require_dto_reason is true, a bare marker with no trailing
// explanation is still flagged with a message asking for a brief reason.
// Handles generic structs and type aliases (skipping duplicate alias reports).
var DomainFields = &analysis.Analyzer{ //nolint:gochecknoglobals // exported *analysis.Analyzer is the package's public API
	Name: "domainfields",
	Doc:  "report exported fields on constructor-backed structs in protected packages (opt out with // archcheck:dto <reason>)",
	Run:  runDomainFields,
}

func runDomainFields(pass *analysis.Pass) (any, error) {
	cfg, minSev, err := loadSettings(pass)
	if err != nil {
		return nil, err
	}
	sev := cfg.DomainFields.EffectiveSeverity()
	if sev == config.SeverityOff || !cfg.Protected(pass.Pkg.Path()) {
		return nil, nil //nolint:nilnil // go/analysis Analyzer.Run returns (nil, nil) when no result value is produced
	}
	marker := cfg.DomainFields.DTOMarker
	if marker == "" {
		marker = "archcheck:dto"
	}
	c := domainFieldsChecker{
		pass:     pass,
		cfg:      cfg,
		sev:      sev,
		minSev:   minSev,
		marker:   marker,
		prefixes: cfg.ConstructorPrefixes(),
	}
	for _, file := range pass.Files {
		if fileSkippedFor(pass, file, cfg, cfg.DomainFields.IgnoreTests) {
			continue
		}
		c.checkFile(file)
	}
	return nil, nil //nolint:nilnil // go/analysis Analyzer.Run returns (nil, nil) when no result value is produced
}

type domainFieldsChecker struct {
	pass     *analysis.Pass
	cfg      *config.Config
	sev      config.Severity
	minSev   config.Severity
	marker   string
	prefixes []string
}

func (c domainFieldsChecker) checkFile(file *ast.File) {
	for _, decl := range file.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.TYPE {
			continue
		}
		for _, spec := range gd.Specs {
			ts, ok := spec.(*ast.TypeSpec)
			if !ok || ts.Assign.IsValid() {
				continue
			}
			c.checkTypeSpec(gd, ts)
		}
	}
}

func (c domainFieldsChecker) checkTypeSpec(gd *ast.GenDecl, ts *ast.TypeSpec) {
	doc := ts.Doc
	if doc == nil && len(gd.Specs) == 1 {
		doc = gd.Doc
	}
	if found, reason := dtoMarkerReason(doc, c.marker); found {
		if reason == "" && c.cfg.DomainFields.RequireDTOReason {
			c.reportBareMarker(ts)
		}
		return
	}
	named, st, ctor, ok := constructorBackedStruct(c.pass, c.cfg, c.prefixes, ts)
	if !ok {
		return
	}
	c.reportExportedFields(named, st, ctor)
}

func (c domainFieldsChecker) reportBareMarker(ts *ast.TypeSpec) {
	reportf(c.pass, c.sev, c.minSev, ts.Name.Pos(), RuleDomainFields,
		"domainfields: type %s is marked with %q but has no reason; add a brief reason after the marker (// %s <reason>) so reviewers can judge the DTO exception",
		ts.Name.Name, c.marker, c.marker)
}

func constructorBackedStruct(pass *analysis.Pass, cfg *config.Config, prefixes []string, ts *ast.TypeSpec) (*types.Named, *types.Struct, *types.Func, bool) {
	obj, ok := pass.TypesInfo.Defs[ts.Name].(*types.TypeName)
	if !ok || obj == nil {
		return nil, nil, nil, false
	}
	named, ok := types.Unalias(obj.Type()).(*types.Named)
	if !ok || named == nil {
		return nil, nil, nil, false
	}
	st, ok := named.Underlying().(*types.Struct)
	if !ok {
		return nil, nil, nil, false
	}
	if typeIgnored(cfg.DomainFields.IgnoreTypes, named) {
		return nil, nil, nil, false
	}
	ctor := constructorFor(named, prefixes)
	if ctor == nil {
		return nil, nil, nil, false
	}
	return named, st, ctor, true
}

func (c domainFieldsChecker) reportExportedFields(named *types.Named, st *types.Struct, ctor *types.Func) {
	typeLabelName := typeLabel(named)
	ctorLabel := funcLabel(ctor)
	for i := 0; i < st.NumFields(); i++ {
		field := st.Field(i)
		if !field.Exported() {
			continue
		}
		reportf(c.pass, c.sev, c.minSev, field.Pos(), RuleDomainFields,
			"domainfields: exported field %s.%s on constructor-backed type %s lets callers bypass validation in %s; make the field unexported and expose an accessor, or mark the type // %s <reason>",
			typeLabelName, field.Name(), typeLabelName, ctorLabel, c.marker)
	}
}

// dtoMarkerReason matches marker only at the start of a comment line (after
// optional whitespace and block-comment decoration). Prose mentioning the
// marker does not opt a type out. It returns any trailing reason text on the
// marker's line.
func dtoMarkerReason(doc *ast.CommentGroup, marker string) (bool, string) {
	if doc == nil || marker == "" {
		return false, ""
	}
	for _, comment := range doc.List {
		var lines []string
		switch {
		case strings.HasPrefix(comment.Text, "//"):
			lines = []string{strings.TrimPrefix(comment.Text, "//")}
		case strings.HasPrefix(comment.Text, "/*"):
			text := strings.TrimSuffix(strings.TrimPrefix(comment.Text, "/*"), "*/")
			lines = strings.Split(text, "\n")
		default:
			continue
		}
		for _, line := range lines {
			line = strings.TrimLeft(line, " \t")
			line = strings.TrimPrefix(line, "*")
			line = strings.TrimLeft(line, " \t")
			if !strings.HasPrefix(line, marker) {
				continue
			}
			rest := line[len(marker):]
			if rest != "" && rest[0] != ' ' && rest[0] != '\t' {
				continue
			}
			return true, strings.TrimSpace(rest)
		}
	}
	return false, ""
}
