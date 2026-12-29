package metrics

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/trems/go-engineering-kit/kit/internal/diff"
	"github.com/trems/go-engineering-kit/kit/internal/modules"
	"github.com/trems/go-engineering-kit/kit/internal/report"
)

type goModDeps struct {
	direct   map[string]string
	indirect map[string]string
	replaces int
}

// parseGoMod parses direct and indirect require directives and replace counts
// from a go.mod file using only the standard library.
func parseGoMod(src []byte) goModDeps {
	deps := goModDeps{
		direct:   map[string]string{},
		indirect: map[string]string{},
	}
	mode := "" // "", "require", "replace", or "other"
	for _, raw := range strings.Split(string(src), "\n") {
		code, comment := splitGoModComment(raw)
		code = strings.TrimSpace(code)
		if code == "" {
			continue
		}
		if mode != "" {
			if code == ")" {
				mode = ""
				continue
			}
			switch mode {
			case "require":
				recordRequire(&deps, code, isIndirectComment(comment))
			case "replace":
				deps.replaces++
			}
			continue
		}
		fields := strings.Fields(code)
		if len(fields) == 0 {
			continue
		}
		switch fields[0] {
		case "require":
			if len(fields) >= 2 && fields[1] == "(" {
				mode = "require"
			} else if len(fields) >= 3 {
				recordRequire(&deps, strings.TrimSpace(strings.TrimPrefix(code, "require")), isIndirectComment(comment))
			}
		case "replace":
			if len(fields) >= 2 && fields[1] == "(" {
				mode = "replace"
			} else if len(fields) >= 2 {
				deps.replaces++
			}
		case "exclude", "retract", "tool", "godebug":
			if len(fields) >= 2 && fields[1] == "(" {
				mode = "other"
			}
		}
	}
	return deps
}

// splitGoModComment separates a go.mod line into code and trailing // comment,
// ignoring // inside double-quoted or backtick-quoted strings.
func splitGoModComment(line string) (code, comment string) {
	var quote byte
	for i := 0; i < len(line); i++ {
		c := line[i]
		if quote != 0 {
			if c == '\\' && quote == '"' && i+1 < len(line) {
				i++
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '`' {
			quote = c
			continue
		}
		if c == '/' && i+1 < len(line) && line[i+1] == '/' {
			return line[:i], line[i+2:]
		}
	}
	return line, ""
}

func isIndirectComment(comment string) bool {
	fields := strings.Fields(comment)
	return len(fields) > 0 && fields[0] == "indirect"
}

func recordRequire(deps *goModDeps, line string, indirect bool) {
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return
	}
	modPath := unquoteGoModToken(fields[0])
	ver := unquoteGoModToken(fields[1])
	if modPath == "" || ver == "" {
		return
	}
	if indirect {
		if _, isDirect := deps.direct[modPath]; !isDirect {
			deps.indirect[modPath] = ver
		}
		return
	}
	delete(deps.indirect, modPath)
	deps.direct[modPath] = ver
}

func unquoteGoModToken(s string) string {
	if len(s) >= 2 && (s[0] == '"' || s[0] == '`') && s[len(s)-1] == s[0] {
		return s[1 : len(s)-1]
	}
	return s
}

// collectModuleDeps summarizes direct/indirect external dependencies from
// each active module's go.mod file.
func collectModuleDeps(mods []modules.Module) ([]report.ModuleDepsSummary, error) {
	if len(mods) == 0 {
		return []report.ModuleDepsSummary{}, nil
	}
	out := make([]report.ModuleDepsSummary, 0, len(mods))
	for _, m := range mods {
		if m.GoModPath == "" {
			continue
		}
		src, err := os.ReadFile(m.GoModPath)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, err
		}
		d := parseGoMod(src)
		out = append(out, report.ModuleDepsSummary{
			Module:   m.RelDir,
			Direct:   len(d.direct),
			Indirect: len(d.indirect),
			Replace:  d.replaces,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Module < out[j].Module
	})
	return out, nil
}

// collectDependencyDrift compares direct module requirements in go.mod between
// mergeBase (read-only git show) and the working tree for every active module
// whose go.mod changed.
func collectDependencyDrift(ctx context.Context, gitRoot, mergeBase string, r moduleResolver, changes *diff.Set) ([]report.DependencyChange, []report.DesignSignal, error) {
	candidates := changedGoModModules(gitRoot, r, changes)
	if len(candidates) == 0 {
		return []report.DependencyChange{}, []report.DesignSignal{}, nil
	}
	var drift []report.DependencyChange
	for _, m := range candidates {
		modGitRel, err := moduleGitRel(gitRoot, m)
		if err != nil {
			return nil, nil, err
		}
		before := goModDeps{direct: map[string]string{}, indirect: map[string]string{}}
		if r.inBaseline[m.AbsDir] {
			src, showErr := gitShowFile(ctx, gitRoot, mergeBase, modGitRel, "go.mod")
			if showErr != nil {
				return nil, nil, showErr
			}
			before = parseGoMod(src)
		}
		after := goModDeps{direct: map[string]string{}, indirect: map[string]string{}}
		if hasGoMod(m.AbsDir) {
			src, readErr := os.ReadFile(m.GoModPath)
			if readErr != nil {
				return nil, nil, readErr
			}
			after = parseGoMod(src)
		}
		drift = append(drift, diffDirectDeps(m.RelDir, before.direct, after.direct)...)
	}
	sort.Slice(drift, func(i, j int) bool {
		if drift[i].Module != drift[j].Module {
			return drift[i].Module < drift[j].Module
		}
		return drift[i].Dependency < drift[j].Dependency
	})
	return drift, dependencyDriftSignals(drift), nil
}

func changedGoModModules(gitRoot string, r moduleResolver, changes *diff.Set) []modules.Module {
	if changes == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []modules.Module
	consider := func(m modules.Module) {
		if seen[m.AbsDir] {
			return
		}
		modGitRel, err := moduleGitRel(gitRoot, m)
		if err != nil {
			return
		}
		gomodGitPath := "go.mod"
		if modGitRel != "." {
			gomodGitPath = modGitRel + "/go.mod"
		}
		if _, ok := changes.Files[gomodGitPath]; !ok {
			return
		}
		seen[m.AbsDir] = true
		out = append(out, m)
	}
	for _, m := range r.working {
		consider(m)
	}
	for _, bm := range r.baseline {
		if r.isBaselineActive(&bm) {
			consider(bm)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].RelDir < out[j].RelDir
	})
	return out
}

func diffDirectDeps(modRel string, before, after map[string]string) []report.DependencyChange {
	keys := make([]string, 0, len(before)+len(after))
	seen := map[string]bool{}
	for k := range before {
		seen[k] = true
		keys = append(keys, k)
	}
	for k := range after {
		if !seen[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var out []report.DependencyChange
	for _, dep := range keys {
		bv, bok := before[dep]
		av, aok := after[dep]
		switch {
		case !bok && aok:
			out = append(out, report.DependencyChange{
				Module: modRel, Dependency: dep, Status: "added", After: av,
			})
		case bok && !aok:
			out = append(out, report.DependencyChange{
				Module: modRel, Dependency: dep, Status: "removed", Before: bv,
			})
		case bv != av:
			out = append(out, report.DependencyChange{
				Module: modRel, Dependency: dep, Status: "changed", Before: bv, After: av,
			})
		}
	}
	return out
}

func dependencyDriftSignals(drift []report.DependencyChange) []report.DesignSignal {
	if len(drift) == 0 {
		return nil
	}
	out := make([]report.DesignSignal, 0, len(drift))
	for _, dc := range drift {
		var msg string
		switch dc.Status {
		case "added":
			msg = fmt.Sprintf("inspect dependency drift: added direct dependency %s %s (verify necessity, license, and maintenance)", dc.Dependency, dc.After)
		case "removed":
			msg = fmt.Sprintf("inspect dependency drift: removed direct dependency %s %s", dc.Dependency, dc.Before)
		default:
			msg = fmt.Sprintf("inspect dependency drift: direct dependency %s changed %s -> %s", dc.Dependency, dc.Before, dc.After)
		}
		out = append(out, report.DesignSignal{
			ID:      "dependency-drift",
			Module:  dc.Module,
			Package: "go.mod",
			Symbol:  dc.Dependency,
			Message: msg,
		})
	}
	return out
}
