package metrics

import (
	"bytes"
	"context"
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/trems/go-engineering-kit/kit/internal/modules"
	"github.com/trems/go-engineering-kit/kit/internal/report"
)

type suppCounts struct {
	nolint int
	dto    int
	skip   int
}

func (s suppCounts) total() int {
	return s.nolint + s.dto + s.skip
}

func (s *suppCounts) add(other suppCounts) {
	s.nolint += other.nolint
	s.dto += other.dto
	s.skip += other.skip
}

// countFileSuppressions counts non-generated Go suppressions in one parsed
// AST: //nolint directives (including named directives with reasons),
// // archcheck:dto markers at line starts, and testing Skip/Skipf/SkipNow
// calls in files that import "testing".
func countFileSuppressions(f *ast.File) suppCounts {
	var out suppCounts
	for _, cg := range f.Comments {
		for _, c := range cg.List {
			if hasNolintDirective(c.Text) {
				out.nolint++
			}
			if hasDTOMarkerLine(c.Text) {
				out.dto++
			}
		}
	}
	if importsTesting(f) {
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			switch sel.Sel.Name {
			case "Skip", "Skipf", "SkipNow":
				out.skip++
			}
			return true
		})
	}
	return out
}

func hasNolintDirective(text string) bool {
	if strings.HasPrefix(text, "//nolint") {
		rest := text[len("//nolint"):]
		return rest == "" || rest[0] == ':' || rest[0] == ' ' || rest[0] == '\t' || rest[0] == '/'
	}
	if strings.HasPrefix(text, "/*nolint") {
		rest := text[len("/*nolint"):]
		return rest == "" || rest[0] == ':' || rest[0] == ' ' || rest[0] == '\t' || rest[0] == '*' || rest[0] == '/'
	}
	return false
}

// hasDTOMarkerLine matches archcheck's domainfields marker rule: the marker
// must appear at the start of a comment line (after stripping //, /*, */, *
// and whitespace), followed by end-of-line or whitespace, not inside prose.
func hasDTOMarkerLine(text string) bool {
	const marker = "archcheck:dto"
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		line = strings.TrimPrefix(line, "//")
		line = strings.TrimPrefix(line, "/*")
		line = strings.TrimSuffix(line, "*/")
		line = strings.TrimSpace(line)
		line = strings.TrimLeft(line, "*")
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, marker) {
			continue
		}
		rest := line[len(marker):]
		if rest == "" || rest[0] == ' ' || rest[0] == '\t' {
			return true
		}
	}
	return false
}

func importsTesting(f *ast.File) bool {
	for _, imp := range f.Imports {
		if imp.Path != nil && imp.Path.Value == `"testing"` {
			return true
		}
	}
	return false
}

func parseSuppressions(fset *token.FileSet, filename string, src []byte) (suppCounts, error) {
	f, err := parser.ParseFile(fset, filename, src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return suppCounts{}, err
	}
	if ast.IsGenerated(f) {
		return suppCounts{}, nil
	}
	return countFileSuppressions(f), nil
}

// collectModuleSuppressions walks all non-generated .go files (including
// *_test.go) in m and returns per-package suppression counts for packages
// with at least one suppression.
func collectModuleSuppressions(m modules.Module, tags []string) ([]report.SuppressionCount, error) {
	bctx := build.Default
	bctx.BuildTags = tags
	bctx.Dir = m.AbsDir
	fset := token.NewFileSet()
	byPkg := map[string]*suppCounts{}

	err := filepath.WalkDir(m.AbsDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !d.IsDir() {
			return nil
		}
		if p != m.AbsDir {
			if modules.IsSkipDir(d.Name()) {
				return filepath.SkipDir
			}
			if _, statErr := os.Stat(filepath.Join(p, "go.mod")); statErr == nil {
				return filepath.SkipDir
			}
		}
		rel, relErr := filepath.Rel(m.AbsDir, p)
		if relErr != nil {
			return relErr
		}
		return collectDirSuppressions(&bctx, fset, p, filepath.ToSlash(rel), byPkg)
	})
	if err != nil {
		return nil, err
	}
	var out []report.SuppressionCount
	for pkg, c := range byPkg {
		if c.total() == 0 {
			continue
		}
		out = append(out, report.SuppressionCount{
			Module:       m.RelDir,
			Package:      pkg,
			Nolint:       c.nolint,
			ArchcheckDTO: c.dto,
			TestSkip:     c.skip,
			Total:        c.total(),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Module != out[j].Module {
			return out[i].Module < out[j].Module
		}
		return out[i].Package < out[j].Package
	})
	return out, nil
}

func collectDirSuppressions(bctx *build.Context, fset *token.FileSet, dir, relDir string, byPkg map[string]*suppCounts) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") {
			continue
		}
		match, matchErr := bctx.MatchFile(dir, name)
		if matchErr != nil {
			return matchErr
		}
		if !match {
			continue
		}
		full := filepath.Join(dir, name)
		src, readErr := os.ReadFile(full)
		if readErr != nil {
			return readErr
		}
		c, parseErr := parseSuppressions(fset, full, src)
		if parseErr != nil {
			return parseErr
		}
		if c.total() == 0 {
			continue
		}
		acc := byPkg[relDir]
		if acc == nil {
			acc = &suppCounts{}
			byPkg[relDir] = acc
		}
		acc.add(c)
	}
	return nil
}

func suppressionInventorySignals(counts []report.SuppressionCount) []report.DesignSignal {
	var out []report.DesignSignal
	for _, s := range counts {
		if s.Total < SuppressionInventoryMinCount {
			continue
		}
		out = append(out, report.DesignSignal{
			ID:      "suppression-inventory",
			Module:  s.Module,
			Package: s.Package,
			Message: fmt.Sprintf("inspect suppression inventory: %d suppressions (>= %d; nolint=%d, archcheck:dto=%d, test_skip=%d)",
				s.Total, SuppressionInventoryMinCount, s.Nolint, s.ArchcheckDTO, s.TestSkip),
		})
	}
	return out
}

// collectModuleSuppressionDeltas compares baseline (in-memory via read-only
// git) vs working-tree suppression counts for touched packages (including
// *_test.go files) and emits deltas and signals whenever suppressions increase.
func collectModuleSuppressionDeltas(ctx context.Context, gitRoot, mergeBase string, m modules.Module, touchedDirs []string, tags []string) ([]report.SuppressionDelta, []report.DesignSignal, error) {
	if len(touchedDirs) == 0 {
		return []report.SuppressionDelta{}, []report.DesignSignal{}, nil
	}
	fset := token.NewFileSet()
	beforeByPkg, err := baselineSuppressionsByPkg(ctx, fset, gitRoot, mergeBase, m, touchedDirs, tags)
	if err != nil {
		return nil, nil, err
	}
	afterByPkg, err := workingSuppressionsByPkg(fset, m, touchedDirs, tags)
	if err != nil {
		return nil, nil, err
	}
	deltas, sigs := diffSuppressionCounts(m.RelDir, touchedDirs, beforeByPkg, afterByPkg)
	return deltas, sigs, nil
}

func baselineSuppressionsByPkg(ctx context.Context, fset *token.FileSet, gitRoot, mergeBase string, m modules.Module, touchedDirs, tags []string) (map[string]*suppCounts, error) {
	modGitRel, err := moduleGitRel(gitRoot, m)
	if err != nil {
		return nil, err
	}
	wantDirs := make(map[string]bool, len(touchedDirs))
	for _, d := range touchedDirs {
		wantDirs[d] = true
	}
	baseFiles, err := baselineGoFilesAll(ctx, gitRoot, mergeBase, modGitRel, wantDirs)
	if err != nil {
		return nil, err
	}
	byPkg := map[string]*suppCounts{}
	for _, rel := range baseFiles {
		src, showErr := gitShowFile(ctx, gitRoot, mergeBase, modGitRel, rel)
		if showErr != nil {
			return nil, showErr
		}
		c, foldErr := parseInMemorySuppressions(fset, tags, "/before", rel, src)
		if foldErr != nil {
			return nil, foldErr
		}
		if c.total() == 0 {
			continue
		}
		pkg := path.Dir(rel)
		if byPkg[pkg] == nil {
			byPkg[pkg] = &suppCounts{}
		}
		byPkg[pkg].add(c)
	}
	return byPkg, nil
}

func workingSuppressionsByPkg(fset *token.FileSet, m modules.Module, touchedDirs, tags []string) (map[string]*suppCounts, error) {
	byPkg := map[string]*suppCounts{}
	if !hasGoMod(m.AbsDir) {
		return byPkg, nil
	}
	bctx := build.Default
	bctx.BuildTags = tags
	bctx.Dir = m.AbsDir
	for _, pkgDir := range touchedDirs {
		absPkg := m.AbsDir
		if pkgDir != "." {
			absPkg = filepath.Join(m.AbsDir, filepath.FromSlash(pkgDir))
		}
		fi, statErr := os.Stat(absPkg)
		if statErr != nil || !fi.IsDir() {
			continue
		}
		if dirErr := collectDirSuppressions(&bctx, fset, absPkg, pkgDir, byPkg); dirErr != nil {
			return nil, dirErr
		}
	}
	return byPkg, nil
}

func diffSuppressionCounts(modRel string, touchedDirs []string, beforeByPkg, afterByPkg map[string]*suppCounts) ([]report.SuppressionDelta, []report.DesignSignal) {
	var deltas []report.SuppressionDelta
	var sigs []report.DesignSignal
	for _, pkgDir := range touchedDirs {
		var b, a suppCounts
		if bc := beforeByPkg[pkgDir]; bc != nil {
			b = *bc
		}
		if ac := afterByPkg[pkgDir]; ac != nil {
			a = *ac
		}
		dn := a.nolint - b.nolint
		dd := a.dto - b.dto
		ds := a.skip - b.skip
		dt := a.total() - b.total()
		if dt <= 0 && dn <= 0 && dd <= 0 && ds <= 0 {
			continue
		}
		deltas = append(deltas, report.SuppressionDelta{
			Module:      modRel,
			Package:     pkgDir,
			Before:      b.total(),
			After:       a.total(),
			Delta:       dt,
			NolintDelta: dn,
			DTODelta:    dd,
			SkipDelta:   ds,
		})
		sigs = append(sigs, report.DesignSignal{
			ID:      "new-suppressions",
			Module:  modRel,
			Package: pkgDir,
			Message: fmt.Sprintf("inspect new suppressions: %d -> %d (%+d; %s) — verify each suppression is justified",
				b.total(), a.total(), dt, formatSuppDeltaParts(dn, dd, ds)),
		})
	}
	return deltas, sigs
}

func formatSuppDeltaParts(dn, dd, ds int) string {
	var parts []string
	if dn != 0 {
		parts = append(parts, fmt.Sprintf("nolint=%+d", dn))
	}
	if dd != 0 {
		parts = append(parts, fmt.Sprintf("archcheck:dto=%+d", dd))
	}
	if ds != 0 {
		parts = append(parts, fmt.Sprintf("test_skip=%+d", ds))
	}
	if len(parts) == 0 {
		return "changed"
	}
	return strings.Join(parts, ", ")
}

func parseInMemorySuppressions(fset *token.FileSet, tags []string, vdir, rel string, src []byte) (suppCounts, error) {
	name := path.Base(rel)
	virtual := filepath.Join(vdir, rel)
	bctx := build.Default
	bctx.BuildTags = tags
	bctx.OpenFile = func(p string) (io.ReadCloser, error) {
		if p == virtual {
			return io.NopCloser(bytes.NewReader(src)), nil
		}
		return nil, fmt.Errorf("no in-memory source for %q", p)
	}
	match, err := bctx.MatchFile(filepath.Dir(virtual), name)
	if err != nil {
		return suppCounts{}, err
	}
	if !match {
		return suppCounts{}, nil
	}
	return parseSuppressions(fset, virtual, src)
}

// baselineGoFilesAll lists all .go files (including *_test.go) at mergeBase
// under modGitRel whose package directory is in wantDirs, honoring nested
// modules and skipped dirs.
func baselineGoFilesAll(ctx context.Context, gitRoot, mergeBase, modGitRel string, wantDirs map[string]bool) ([]string, error) {
	out, err := runGitRO(ctx, gitRoot, "ls-tree", "-r", "-z", "--name-only", mergeBase, "--", modGitRel)
	if err != nil {
		return nil, err
	}
	ownGomod := "go.mod"
	if modGitRel != "." {
		ownGomod = modGitRel + "/go.mod"
	}
	hasOwn := false
	nested := map[string]bool{}
	var allGo []string
	for _, raw := range strings.Split(out, "\x00") {
		if raw == "" {
			continue
		}
		p := filepath.ToSlash(raw)
		switch {
		case p == ownGomod:
			hasOwn = true
		case strings.HasSuffix(p, "/go.mod"):
			dir := path.Dir(p)
			if modGitRel != "." {
				dir = strings.TrimPrefix(dir, modGitRel+"/")
			}
			nested[dir] = true
		case strings.HasSuffix(p, ".go"):
			allGo = append(allGo, p)
		}
	}
	if !hasOwn {
		return []string{}, nil
	}
	var res []string
	for _, p := range allGo {
		rel := p
		if modGitRel != "." {
			rel = strings.TrimPrefix(p, modGitRel+"/")
		}
		if skippedRel(rel, nested) {
			continue
		}
		if wantDirs[path.Dir(rel)] {
			res = append(res, rel)
		}
	}
	sort.Strings(res)
	return res, nil
}
