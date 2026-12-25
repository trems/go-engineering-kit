package analyzers

import (
	"go/ast"
	"go/token"
	"go/types"
	"strings"

	"golang.org/x/tools/go/analysis"

	"go-engineering-kit/archcheck/internal/config"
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
var DomainFields = &analysis.Analyzer{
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
	if sev == config.SeverityOff {
		return nil, nil
	}
	if !cfg.Protected(pass.Pkg.Path()) {
		return nil, nil
	}
	prefixes := cfg.ConstructorPrefixes()
	marker := cfg.DomainFields.DTOMarker
	if marker == "" {
		marker = "archcheck:dto"
	}

	for _, file := range pass.Files {
		if fileSkippedFor(pass, file, cfg, cfg.DomainFields.IgnoreTests) {
			continue
		}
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
				doc := ts.Doc
				if doc == nil && len(gd.Specs) == 1 {
					doc = gd.Doc
				}
				if found, reason := dtoMarkerReason(doc, marker); found {
					if reason != "" || !cfg.DomainFields.RequireDTOReason {
						continue
					}
					reportf(pass, sev, minSev, ts.Name.Pos(), RuleDomainFields,
						"domainfields: type %s is marked with %q but has no reason; add a brief reason after the marker (// %s <reason>) so reviewers can judge the DTO exception",
						ts.Name.Name, marker, marker)
					continue
				}
				obj, ok := pass.TypesInfo.Defs[ts.Name].(*types.TypeName)
				if !ok || obj == nil {
					continue
				}
				named, ok := types.Unalias(obj.Type()).(*types.Named)
				if !ok || named == nil {
					continue
				}
				st, ok := named.Underlying().(*types.Struct)
				if !ok {
					continue
				}
				if typeIgnored(cfg.DomainFields.IgnoreTypes, named) {
					continue
				}
				ctor := constructorFor(named, prefixes)
				if ctor == nil {
					continue
				}
				typeLabelName := typeLabel(named)
				ctorLabel := funcLabel(ctor)
				for i := 0; i < st.NumFields(); i++ {
					field := st.Field(i)
					if !field.Exported() {
						continue
					}
					reportf(pass, sev, minSev, field.Pos(), RuleDomainFields,
						"domainfields: exported field %s.%s on constructor-backed type %s lets callers bypass validation in %s; make the field unexported and expose an accessor, or mark the type // %s <reason>",
						typeLabelName, field.Name(), typeLabelName, ctorLabel, marker)
				}
			}
		}
	}
	return nil, nil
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
