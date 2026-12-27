// Package gate implements the gate-integrity detector: it flags edits to
// enforcement files, newly added suppressions/weakening, and gate files hidden
// by .gitignore.
package gate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/trems/go-engineering-kit/kit/internal/diff"
	"github.com/trems/go-engineering-kit/kit/internal/report"
)

// Options configures the gate-integrity check.
type Options struct {
	Repo                  string
	Base                  string
	StagedOnly            bool
	IncludeWorkingTree    bool
	IncludeWorkingTreeSet bool
	FailOnFindings        bool
	Format                string
}

// Finding is one gate-integrity signal.
type Finding struct {
	Tag  string
	File string
	Line int
	Text string
	High bool
}

// Result is the rendered gate report.
type Result struct {
	Repo     string
	Findings []Finding
	Format   string
}

// validate resolves the repo and applies the same input validation for Run
// and Collect.
func validate(ctx context.Context, opts Options) (string, error) {
	switch opts.Format {
	case "", "text", "json", "markdown":
	default:
		return "", fmt.Errorf("invalid --format %q (want text, json or markdown)", opts.Format)
	}
	if opts.Base != "" && opts.StagedOnly {
		return "", errors.New("--base and --staged-only cannot be combined")
	}
	if strings.HasPrefix(opts.Base, "-") {
		return "", fmt.Errorf("invalid --base %q: revision must not start with '-'", opts.Base)
	}
	repoOpt := opts.Repo
	if repoOpt == "" {
		repoOpt = "."
	}
	abs, err := filepath.Abs(repoOpt)
	if err != nil {
		return "", err
	}
	repo := diff.EvalSymlinks(abs)
	if fi, err := os.Stat(repo); err != nil || !fi.IsDir() {
		return "", fmt.Errorf("repository directory not found: %s", opts.Repo)
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if _, err := git(ctx, repo, "rev-parse", "--is-inside-work-tree"); err != nil {
		return "", fmt.Errorf("not a git repository: %s", opts.Repo)
	}
	return repo, nil
}

// Collect performs the gate-integrity check bound to ctx and returns the
// typed findings without rendering, so callers (e.g. gek diff) can embed them
// in their own report.
func Collect(ctx context.Context, opts Options) ([]Finding, error) {
	repo, err := validate(ctx, opts)
	if err != nil {
		return nil, err
	}
	return collectFindings(ctx, repo, opts)
}

// Run performs the gate-integrity check bound to ctx and returns rendered
// output and exit code.
func Run(ctx context.Context, opts Options) (string, int, error) {
	if opts.Repo == "" {
		opts.Repo = "."
	}
	if opts.Format == "" {
		opts.Format = "text"
	}
	repo, err := validate(ctx, opts)
	if err != nil {
		return "", 2, err
	}
	findings, err := collectFindings(ctx, repo, opts)
	if err != nil {
		return "", 2, err
	}
	res := Result{Repo: repo, Findings: findings, Format: opts.Format}
	out, err := render(res)
	if err != nil {
		return "", 2, err
	}
	if opts.FailOnFindings && len(findings) > 0 {
		return out, 1, nil
	}
	return out, 0, nil
}

// collectFindings gathers every gate-integrity signal: touched gate files,
// newly added weakening lines, and gate files hidden by .gitignore.
func collectFindings(ctx context.Context, repo string, opts Options) ([]Finding, error) {
	diffTexts, untracked, err := collectChanges(ctx, repo, opts)
	if err != nil {
		return nil, err
	}

	touched := map[string]bool{}
	var added []addedLine
	for _, text := range diffTexts {
		t, a := parseDiff(text)
		for _, p := range t {
			touched[p] = true
		}
		added = append(added, a...)
	}
	for _, p := range untracked {
		touched[p] = true
		added = append(added, readFileLines(repo, p)...)
	}

	var findings []Finding
	seenHigh := map[string]bool{}
	var touchedList []string
	for p := range touched {
		touchedList = append(touchedList, p)
	}
	sort.Strings(touchedList)
	for _, p := range touchedList {
		if isGateConfig(p) {
			key := "GATE-CONFIG|" + p
			if !seenHigh[key] {
				seenHigh[key] = true
				findings = append(findings, Finding{Tag: "GATE-CONFIG", File: p, High: true})
			}
		} else if isRisky(p) {
			key := "GATE-FILE|" + p
			if !seenHigh[key] {
				seenHigh[key] = true
				findings = append(findings, Finding{Tag: "GATE-FILE", File: p, High: true})
			}
		}
	}

	seenReview := map[string]bool{}
	findings, err = appendReviewFindings(ctx, repo, findings, added, seenReview)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(findings, func(i, j int) bool {
		if findings[i].High != findings[j].High {
			return findings[i].High
		}
		if findings[i].File != findings[j].File {
			return findings[i].File < findings[j].File
		}
		if findings[i].Line != findings[j].Line {
			return findings[i].Line < findings[j].Line
		}
		if findings[i].Tag != findings[j].Tag {
			return findings[i].Tag < findings[j].Tag
		}
		return findings[i].Text < findings[j].Text
	})
	return findings, nil
}

// appendReviewFindings adds per-line weakening findings and gitignore-hidden
// gate files, deduplicating through seenReview.
func appendReviewFindings(ctx context.Context, repo string, findings []Finding, added []addedLine, seenReview map[string]bool) ([]Finding, error) {
	for _, a := range added {
		for _, tag := range reviewTags(a.File, a.Text) {
			key := fmt.Sprintf("%s|%s|%d", tag, a.File, a.Line)
			if seenReview[key] {
				continue
			}
			seenReview[key] = true
			findings = append(findings, Finding{Tag: tag, File: a.File, Line: a.Line, Text: strings.TrimSpace(a.Text)})
		}
	}

	// Paths need not exist yet so future hidden gate files are still reported.
	for _, candidate := range []string{
		".golangci.yml", ".golangci.yaml", ".archcheck.yaml", "archcheck.yaml",
		"kit-severity.yaml", "kit-severity.yml", ".go-kit-version",
		"Makefile.kit", "AGENTS.md", ".gitlab-ci.yml",
		"docs/project-specific-rules.md", ".github/workflows/", "ci/",
	} {
		ignored, err := isGitIgnored(ctx, repo, candidate)
		if err != nil {
			return nil, err
		}
		if ignored {
			tag := "GITIGNORE-HIDDEN"
			key := tag + "|" + candidate
			if seenReview[key] {
				continue
			}
			seenReview[key] = true
			findings = append(findings, Finding{Tag: tag, File: candidate, Text: "ignored by .gitignore"})
		}
	}
	return findings, nil
}

// collectChanges gathers the diff texts and untracked file list for the
// requested change scope (base range, staged, working tree).
func collectChanges(ctx context.Context, repo string, opts Options) ([]string, []string, error) {
	includeWT := opts.IncludeWorkingTree
	if !opts.IncludeWorkingTreeSet {
		includeWT = opts.Base == ""
	}
	switch {
	case opts.Base != "":
		return baseChanges(ctx, repo, opts.Base, includeWT)
	case opts.StagedOnly || !includeWT:
		texts, err := runDiffs(ctx, repo, [][]string{{"--cached"}})
		return texts, nil, err
	default:
		return worktreeChanges(ctx, repo)
	}
}

// resolveCommit pins ref to a verified commit SHA so option-like or ambiguous
// revisions never reach `git diff` as positional arguments.
func resolveCommit(ctx context.Context, repo, ref string) (string, error) {
	if strings.HasPrefix(ref, "-") {
		return "", fmt.Errorf("invalid base revision %q: must not start with '-'", ref)
	}
	out, err := git(ctx, repo, "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("base revision does not resolve: %q: %w", ref, err)
	}
	sha := strings.TrimSpace(out)
	if !commitSHARe.MatchString(sha) {
		return "", fmt.Errorf("base revision %q did not resolve to a commit SHA", ref)
	}
	return sha, nil
}

// baseChanges diffs a base range, optionally layering the working tree and
// untracked files on top.
func baseChanges(ctx context.Context, repo string, base string, includeWT bool) ([]string, []string, error) {
	baseSHA, err := resolveCommit(ctx, repo, base)
	if err != nil {
		return nil, nil, err
	}
	baseTexts, err := runDiffs(ctx, repo, [][]string{{baseSHA + "...HEAD"}})
	if err != nil {
		return nil, nil, fmt.Errorf("cannot diff base %q: %w", base, err)
	}
	if !includeWT {
		return baseTexts, nil, nil
	}
	wtTexts, err := runDiffs(ctx, repo, [][]string{{"HEAD"}})
	if err != nil {
		return nil, nil, err
	}
	untracked, err := listUntracked(ctx, repo)
	if err != nil {
		return nil, nil, fmt.Errorf("cannot list untracked files: %w", err)
	}
	return append(baseTexts, wtTexts...), untracked, nil
}

// worktreeChanges diffs the working tree against HEAD, or against the index
// plus an empty tree side when HEAD is unborn.
func worktreeChanges(ctx context.Context, repo string) ([]string, []string, error) {
	head, err := hasHead(ctx, repo)
	if err != nil {
		return nil, nil, err
	}
	scopes := [][]string{{"HEAD"}}
	if !head {
		scopes = [][]string{{"--cached"}, {}}
	}
	texts, err := runDiffs(ctx, repo, scopes)
	if err != nil {
		return nil, nil, err
	}
	untracked, err := listUntracked(ctx, repo)
	if err != nil {
		return nil, nil, fmt.Errorf("cannot list untracked files: %w", err)
	}
	return texts, untracked, nil
}

// runDiffs executes one `git diff` per scope (each scope holds the trailing
// args, possibly none) and collects the outputs.
func runDiffs(ctx context.Context, repo string, scopes [][]string) ([]string, error) {
	var texts []string
	for _, scope := range scopes {
		out, err := git(ctx, repo, append([]string{
			"diff", "-M", "--no-color", "--no-ext-diff", "--no-textconv",
			"--src-prefix=a/", "--dst-prefix=b/",
		}, scope...)...)
		if err != nil {
			return nil, err
		}
		texts = append(texts, out)
	}
	return texts, nil
}

type addedLine struct {
	File string
	Line int
	Text string
}

func parseDiff(text string) ([]string, []addedLine) {
	touchedSet := map[string]bool{}
	var touched []string
	var added []addedLine
	markTouched := func(p string) {
		p = diff.CleanGitPath(p)
		if p == "" || p == "/dev/null" {
			return
		}
		if !touchedSet[p] {
			touchedSet[p] = true
			touched = append(touched, p)
		}
	}
	lines := strings.Split(text, "\n")
	current := ""
	inHunk := false
	newLine := 0
	for _, raw := range lines {
		line := strings.TrimRight(raw, "\r")
		// File-level markers are handled before hunk-body lines so deleted
		// lines starting "--- " or added lines starting "+++ " stay content.
		if strings.HasPrefix(line, "diff --git ") {
			oldP, newP, _ := diff.ParseDiffGitPaths(line)
			markTouched(oldP)
			markTouched(newP)
			current = newP
			inHunk = false
			continue
		}
		if strings.HasPrefix(line, "@@") {
			m := hunkRe.FindStringSubmatch(line)
			if m == nil || current == "" {
				inHunk = false
				continue
			}
			newLine, _ = strconv.Atoi(m[1])
			inHunk = true
			continue
		}
		if inHunk {
			switch {
			case strings.HasPrefix(line, "+"):
				added = append(added, addedLine{File: current, Line: newLine, Text: line[1:]})
				newLine++
			case strings.HasPrefix(line, " "):
				newLine++
			case strings.HasPrefix(line, "-"):
				// deletion: new line number unchanged
			case strings.HasPrefix(line, `\`):
			default:
				inHunk = false
			}
			continue
		}
		switch {
		case strings.HasPrefix(line, "rename from "):
			markTouched(diff.DecodeGitPath(strings.TrimPrefix(line, "rename from ")))
		case strings.HasPrefix(line, "rename to "):
			p := diff.CleanGitPath(diff.DecodeGitPath(strings.TrimPrefix(line, "rename to ")))
			markTouched(p)
			current = p
		case strings.HasPrefix(line, "--- "):
			p, devNull := diff.ParseFileHeader(strings.TrimPrefix(line, "--- "))
			if !devNull {
				markTouched(p)
			}
		case strings.HasPrefix(line, "+++ "):
			p, devNull := diff.ParseFileHeader(strings.TrimPrefix(line, "+++ "))
			if devNull {
				current = ""
			} else {
				markTouched(p)
				current = p
			}
		}
	}
	return touched, added
}

var hunkRe = regexp.MustCompile(`^@@ -\d+(?:,\d+)? \+(\d+)(?:,\d+)? @@`)

func readFileLines(repo, rel string) []addedLine {
	data, err := os.ReadFile(filepath.Join(repo, filepath.FromSlash(rel)))
	if err != nil || bytes.IndexByte(data, 0) >= 0 {
		return nil
	}
	lines := strings.Split(string(data), "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	out := make([]addedLine, 0, len(lines))
	for i, line := range lines {
		out = append(out, addedLine{File: rel, Line: i + 1, Text: strings.TrimRight(line, "\r")})
	}
	return out
}

func listUntracked(ctx context.Context, repo string) ([]string, error) {
	out, err := git(ctx, repo, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return nil, err
	}
	var files []string
	for _, raw := range strings.Split(out, "\x00") {
		if raw == "" {
			continue
		}
		files = append(files, filepath.ToSlash(filepath.Clean(raw)))
	}
	return files, nil
}

var (
	riskyRe = regexp.MustCompile(`(^|/)AGENTS\.md$` +
		`|(^|/)\.gitlab-ci[^/]*\.ya?ml$` +
		`|(^|/)\.github/workflows/` +
		`|(^|/)ci/` +
		`|(^|/)docs/project-specific-rules\.md$` +
		`|(^|/)templates/` +
		`|(^|/)Makefile\.kit$` +
		`|(^|/)\.go-kit-version$` +
		`|(^|/).*_dep_test\.go$` +
		`|(^|/)archcheck/` +
		`|(^|/)kit/`)
	commitSHARe         = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)
	gateConfigRe        = regexp.MustCompile(`(^|/)(\.golangci\.ya?ml|\.archcheck\.ya?ml|archcheck\.yaml|kit-severity\.ya?ml)$`)
	bareNolintRe        = regexp.MustCompile(`//nolint($|[ \t/])`)
	exclusionRe         = regexp.MustCompile(`exclude-dirs\s*:|exclusions\s*:`)
	crossconvRe         = regexp.MustCompile(`allow_to_basic\s*:\s*['"]?true`)
	analyzerDisabledRe  = regexp.MustCompile(`enabled\s*:\s*['"]?false`)
	exemptionWidenRe    = regexp.MustCompile(`(ignore-package-globs|ignore-pkg-globs|exclude-rules)\s*:|(check-blank|check-type-assertions)\s*:\s*['"]?false|(exclude_tests|ignore_tests)\s*:\s*['"]?true|(allow_in_paths|allow_in_funcs|allow_target_packages)\s*:`)
	severityDowngradeRe = regexp.MustCompile(`severity\s*:\s*['"]?(advisory|audit|off)['"]?\s*(#.*)?$`)
)

func isGateConfig(p string) bool {
	return gateConfigRe.MatchString(p)
}

func isRisky(p string) bool {
	return isGateConfig(p) || riskyRe.MatchString(p)
}

// reviewTags classifies one added line into review tags; .go and YAML lines
// carry different weakening patterns.
func reviewTags(path, line string) []string {
	switch {
	case strings.HasSuffix(path, ".go"):
		return goReviewTags(path, line)
	case strings.HasSuffix(path, ".yml"), strings.HasSuffix(path, ".yaml"):
		return yamlReviewTags(line)
	default:
		return nil
	}
}

func goReviewTags(path, line string) []string {
	var tags []string
	if bareNolintRe.MatchString(line) {
		tags = append(tags, "BARE-NOLINT")
	}
	if strings.Contains(line, "archcheck:dto") {
		tags = append(tags, "DTO-MARKER")
	}
	if strings.Contains(line, "t.Skip(") || strings.Contains(line, "t.Skipf(") {
		tags = append(tags, "TEST-SKIP")
	}
	if (strings.Contains(path, "domain") || strings.Contains(path, "core")) &&
		(strings.Contains(line, "map[string]any") || strings.Contains(line, "map[string]interface{}")) {
		tags = append(tags, "MAP-ANY-DOMAIN")
	}
	return tags
}

func yamlReviewTags(line string) []string {
	var tags []string
	if exclusionRe.MatchString(line) {
		tags = append(tags, "EXCLUSION-RULE")
	}
	if crossconvRe.MatchString(line) {
		tags = append(tags, "CROSSCONV-WEAKEN")
	}
	if analyzerDisabledRe.MatchString(line) {
		tags = append(tags, "ANALYZER-DISABLED")
	}
	if exemptionWidenRe.MatchString(line) {
		tags = append(tags, "EXEMPTION-WIDEN")
	}
	if severityDowngradeRe.MatchString(line) {
		tags = append(tags, "SEVERITY-DOWNGRADE")
	}
	return tags
}

func isGitIgnored(ctx context.Context, repo, path string) (bool, error) {
	// --no-index checks .gitignore patterns even for already-tracked files.
	cmd := newGitCmd(ctx, repo, "check-ignore", "--no-index", "-q", "--", path)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err == nil {
		return true, nil
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if ee.ExitCode() == 1 {
			return false, nil
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return false, fmt.Errorf("git check-ignore %s: %s", path, msg)
	}
	return false, fmt.Errorf("git check-ignore %s: %w", path, err)
}

// hasHead reports whether HEAD exists; exit 1 means unborn HEAD, while any
// other failure is a git error and must fail closed.
func hasHead(ctx context.Context, repo string) (bool, error) {
	cmd := newGitCmd(ctx, repo, "rev-parse", "--verify", "--quiet", "HEAD")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err == nil {
		return true, nil
	}
	if ctx != nil && ctx.Err() != nil {
		return false, ctx.Err()
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if ee.ExitCode() == 1 {
			return false, nil
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return false, fmt.Errorf("git rev-parse --verify --quiet HEAD: %s", msg)
	}
	return false, fmt.Errorf("git rev-parse --verify --quiet HEAD: %w", err)
}

func newGitCmd(ctx context.Context, repo string, args ...string) *exec.Cmd {
	return diff.NewReadOnlyGitCmd(ctx, repo, args...)
}

func git(ctx context.Context, repo string, args ...string) (string, error) {
	cmd := newGitCmd(ctx, repo, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return stdout.String(), ctx.Err()
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return stdout.String(), fmt.Errorf("git %s: %s", strings.Join(args, " "), msg)
	}
	return stdout.String(), nil
}

func render(res Result) (string, error) {
	switch res.Format {
	case "json":
		var pf []report.Finding
		for _, f := range res.Findings {
			msg := f.Text
			if f.High && msg == "" {
				msg = "high-risk gate file modified"
			}
			pf = append(pf, report.Finding{
				Tool:     "gate-integrity",
				Rule:     f.Tag,
				Severity: "advisory",
				Module:   ".",
				Package:  ".",
				File:     f.File,
				Line:     f.Line,
				Category: report.Categorize(f.File, res.Repo),
				Message:  msg,
			})
		}
		rep := report.NewReport("gate-integrity", []string{"."}, nil, pf)
		return report.RenderJSON(rep)
	case "markdown":
		var pf []report.Finding
		for _, f := range res.Findings {
			msg := f.Text
			if f.High && msg == "" {
				msg = "high-risk gate file modified"
			}
			pf = append(pf, report.Finding{
				Tool:     "gate-integrity",
				Rule:     f.Tag,
				Severity: "advisory",
				Module:   ".",
				Package:  ".",
				File:     f.File,
				Line:     f.Line,
				Category: report.Categorize(f.File, res.Repo),
				Message:  msg,
			})
		}
		rep := report.NewReport("gate-integrity", []string{"."}, nil, pf)
		return "# Gate integrity report\n\n" + strings.TrimPrefix(report.RenderMarkdown(rep), "# gek gate-integrity report\n\n"), nil
	default:
		return renderText(res), nil
	}
}

func renderText(res Result) string {
	var b strings.Builder
	b.WriteString("Gate integrity report\n")
	b.WriteString("=====================\n")
	if len(res.Findings) == 0 {
		b.WriteString("No gate-weakening changes detected.\n")
		return b.String()
	}
	var high, review []Finding
	for _, f := range res.Findings {
		if f.High {
			high = append(high, f)
		} else {
			review = append(review, f)
		}
	}
	if len(high) > 0 {
		b.WriteString("\nHIGH-RISK GATE CHANGES (enforcement files touched):\n")
		for _, f := range high {
			fmt.Fprintf(&b, "  [%s] %s\n", f.Tag, f.File)
		}
	}
	if len(review) > 0 {
		b.WriteString("\nREVIEW-REQUIRED SUPPRESSIONS / WEAKENING (newly added lines):\n")
		for _, f := range review {
			if f.Line > 0 {
				fmt.Fprintf(&b, "  [%s] %s:%d: %s\n", f.Tag, f.File, f.Line, f.Text)
			} else {
				fmt.Fprintf(&b, "  [%s] %s: %s\n", f.Tag, f.File, f.Text)
			}
		}
	}
	b.WriteString("\nReview each item: legitimate, but every one of them weakens or bypasses a gate.\n")
	return b.String()
}
