package metrics

import (
	"context"
	"fmt"
	"math"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/trems/go-engineering-kit/kit/internal/modules"
	"github.com/trems/go-engineering-kit/kit/internal/report"
)

type pkgPair struct {
	a string
	b string
}

// collectTemporalCoupling inspects bounded read-only git history to identify
// pairs of active Go packages that frequently change in the same non-merge
// commits. Outside a git repository, in shallow clones, or in repos without
// sufficient history it returns empty slices and no error.
func collectTemporalCoupling(ctx context.Context, gitRoot string, mods []modules.Module, activePkgs map[string]bool) ([]report.TemporalCouplingPair, []report.DesignSignal, error) {
	if gitRoot == "" || len(mods) == 0 || len(activePkgs) == 0 {
		return []report.TemporalCouplingPair{}, []report.DesignSignal{}, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	gitRoot = modules.EvalSymlinks(gitRoot)
	normMods := make([]modules.Module, len(mods))
	for i, m := range mods {
		m.AbsDir = modules.EvalSymlinks(m.AbsDir)
		normMods[i] = m
	}
	if isShallowRepo(ctx, gitRoot) {
		return []report.TemporalCouplingPair{}, []report.DesignSignal{}, nil
	}
	out, err := runGitRO(ctx, gitRoot, "log", "--no-merges",
		fmt.Sprintf("-n%d", TemporalCouplingMaxCommits),
		"--name-only", "--pretty=format:%x1e%H")
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		// Unborn HEAD, non-git dir, or unreadable history: degrade cleanly.
		return []report.TemporalCouplingPair{}, []report.DesignSignal{}, nil
	}
	commits := parseGitLogCommits(out)
	pairs := scoreTemporalCoupling(gitRoot, normMods, activePkgs, commits)
	return pairs, temporalCouplingSignals(pairs), nil
}

func isShallowRepo(ctx context.Context, gitRoot string) bool {
	out, err := runGitRO(ctx, gitRoot, "rev-parse", "--is-shallow-repository")
	if err != nil {
		return false
	}
	return strings.TrimSpace(out) == "true"
}

// parseGitLogCommits splits git log output framed with \x1e<hash> into
// per-commit slices of changed repo-relative paths.
func parseGitLogCommits(out string) [][]string {
	var commits [][]string
	for _, block := range strings.Split(out, "\x1e") {
		block = strings.TrimSpace(block)
		if block == "" {
			continue
		}
		lines := strings.Split(block, "\n")
		if len(lines) <= 1 {
			continue
		}
		var files []string
		for _, line := range lines[1:] {
			p := strings.TrimSpace(line)
			if p != "" {
				files = append(files, filepath.ToSlash(p))
			}
		}
		if len(files) > 0 {
			commits = append(commits, files)
		}
	}
	return commits
}

func scoreTemporalCoupling(gitRoot string, mods []modules.Module, activePkgs map[string]bool, commits [][]string) []report.TemporalCouplingPair {
	commitsByPkg := map[string]int{}
	coChanges := map[pkgPair]int{}

	for _, files := range commits {
		pkgs := commitPackages(gitRoot, mods, activePkgs, files)
		if len(pkgs) == 0 || len(pkgs) > TemporalCouplingMaxPkgsPerCommit {
			continue
		}
		for _, p := range pkgs {
			commitsByPkg[p]++
		}
		for i := 0; i < len(pkgs); i++ {
			for j := i + 1; j < len(pkgs); j++ {
				coChanges[pkgPair{a: pkgs[i], b: pkgs[j]}]++
			}
		}
	}

	var pairs []report.TemporalCouplingPair
	for pair, co := range coChanges {
		if co < TemporalCouplingMinCoChanges {
			continue
		}
		ca := commitsByPkg[pair.a]
		cb := commitsByPkg[pair.b]
		union := ca + cb - co
		if union <= 0 {
			continue
		}
		rawRatio := float64(co) / float64(union)
		if rawRatio < TemporalCouplingMinRatio {
			continue
		}
		pairs = append(pairs, report.TemporalCouplingPair{
			PackageA:      pair.a,
			PackageB:      pair.b,
			CoChanges:     co,
			CommitsA:      ca,
			CommitsB:      cb,
			CouplingRatio: math.Round(rawRatio*100) / 100,
		})
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].CoChanges != pairs[j].CoChanges {
			return pairs[i].CoChanges > pairs[j].CoChanges
		}
		if pairs[i].CouplingRatio != pairs[j].CouplingRatio {
			return pairs[i].CouplingRatio > pairs[j].CouplingRatio
		}
		if pairs[i].PackageA != pairs[j].PackageA {
			return pairs[i].PackageA < pairs[j].PackageA
		}
		return pairs[i].PackageB < pairs[j].PackageB
	})
	if len(pairs) > TemporalCouplingMaxReported {
		pairs = pairs[:TemporalCouplingMaxReported]
	}
	return pairs
}

func commitPackages(gitRoot string, mods []modules.Module, activePkgs map[string]bool, files []string) []string {
	seen := map[string]bool{}
	var pkgs []string
	for _, f := range files {
		if !strings.HasSuffix(f, ".go") || strings.HasSuffix(f, "_test.go") {
			continue
		}
		abs := filepath.Join(gitRoot, filepath.FromSlash(f))
		mod := modules.ForFile(mods, gitRoot, abs)
		if mod == nil {
			continue
		}
		rel, err := filepath.Rel(mod.AbsDir, abs)
		if err != nil {
			continue
		}
		slashRel := filepath.ToSlash(rel)
		if hasSkipSegment(slashRel) {
			continue
		}
		key := qualifyPkg(mod.RelDir, path.Dir(slashRel))
		if !activePkgs[key] || seen[key] {
			continue
		}
		seen[key] = true
		pkgs = append(pkgs, key)
	}
	sort.Strings(pkgs)
	return pkgs
}

// qualifyPkg builds a stable display key for a (module, package) pair.
func qualifyPkg(modRel, pkgDir string) string {
	if modRel == "." || modRel == "" {
		return pkgDir
	}
	if pkgDir == "." || pkgDir == "" {
		return modRel
	}
	return modRel + "/" + pkgDir
}

func temporalCouplingSignals(pairs []report.TemporalCouplingPair) []report.DesignSignal {
	if len(pairs) == 0 {
		return nil
	}
	out := make([]report.DesignSignal, 0, len(pairs))
	for _, p := range pairs {
		out = append(out, report.DesignSignal{
			ID:      "temporal-coupling",
			Module:  ".",
			Package: p.PackageA + " <-> " + p.PackageB,
			Message: fmt.Sprintf("inspect temporal coupling: %s and %s changed together in %d commits (ratio %.2f >= %.2f; legitimate for paired feature/adapter packages)",
				p.PackageA, p.PackageB, p.CoChanges, p.CouplingRatio, TemporalCouplingMinRatio),
		})
	}
	return out
}
