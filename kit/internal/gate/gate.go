// Package gate implements the gate-integrity detector: it flags edits to
// enforcement files, newly added suppressions/weakening, and gate files hidden
// by .gitignore.
package gate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/ast"
	goparser "go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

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
	diffTexts, untracked, preRefs, err := collectChanges(ctx, repo, opts)
	if err != nil {
		return nil, err
	}

	touched := map[string]bool{}
	var added []addedLine
	var deleted []string
	renamedFrom := map[string]string{}
	renameDest := map[string]string{}
	untrackedLines := map[string][]string{}
	for _, text := range diffTexts {
		p := parseDiffAll(text)
		for _, f := range p.touched {
			touched[f] = true
		}
		added = append(added, p.added...)
		deleted = append(deleted, p.deleted...)
		for newPath, oldPath := range p.renamedFrom {
			renamedFrom[newPath] = oldPath
		}
		for oldPath, newPath := range p.renameDest {
			renameDest[oldPath] = newPath
		}
	}
	for _, p := range untracked {
		touched[p] = true
		lines := readSourceLines(repo, p)
		untrackedLines[p] = lines
		for i, line := range lines {
			added = append(added, addedLine{File: p, Line: i + 1, Text: line})
		}
	}
	sort.Strings(deleted)
	deleted = compactStrings(deleted)

	var findings []Finding
	seenHigh := map[string]bool{}
	var touchedList []string
	for p := range touched {
		touchedList = append(touchedList, p)
	}
	sort.Strings(touchedList)
	findings = appendGateFileFindings(findings, touchedList, seenHigh)
	findings = appendTestFileDeleted(findings, deleted, renameDest, seenHigh)
	genCache := map[string]bool{}
	findings, err = appendBuildTagFindings(ctx, repo, opts, added, preRefs, renamedFrom, untrackedLines, genCache, findings, seenHigh)
	if err != nil {
		return nil, err
	}

	suppression, err := suppressionBurst(ctx, repo, opts, added, preRefs, renamedFrom, untrackedLines, genCache)
	if err != nil {
		return nil, err
	}
	findings = append(findings, suppression...)

	seenReview := map[string]bool{}
	findings, err = appendReviewFindings(ctx, repo, findings, added, seenReview)
	if err != nil {
		return nil, err
	}
	findings, err = appendPackageLayoutWidenFindings(ctx, repo, opts, added, preRefs, renamedFrom, untrackedLines, findings, seenReview)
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

	hidden, err := gitignoreHiddenCandidates(ctx, repo)
	if err != nil {
		return nil, err
	}
	for _, candidate := range hidden {
		tag := "GITIGNORE-HIDDEN"
		key := tag + "|" + candidate
		if seenReview[key] {
			continue
		}
		seenReview[key] = true
		findings = append(findings, Finding{Tag: tag, File: candidate, Text: "ignored by .gitignore"})
	}
	return findings, nil
}

// appendPackageLayoutWidenFindings emits EXEMPTION-WIDEN when a touched
// YAML file's top-level package_layout.allowed_packages gains patterns
// (block-list addition, inline-list addition, wildcard, or a newly added
// package_layout block with an allowlist) compared as a set against the
// commit pre-image. Pure removals, duplicate patterns, and quote/comment-only
// edits add nothing. Line resolution uses the post-image YAML AST: sequence
// item lines, with the allowed_packages key line, then the first added line
// as fallbacks (alias/merge additions).
func appendPackageLayoutWidenFindings(ctx context.Context, repo string, opts Options, added []addedLine, preRefs []string, renamedFrom map[string]string, untracked map[string][]string, findings []Finding, seenReview map[string]bool) ([]Finding, error) {
	perFile := map[string][]addedLine{}
	var files []string
	for _, a := range added {
		if !strings.HasSuffix(a.File, ".yaml") && !strings.HasSuffix(a.File, ".yml") {
			continue
		}
		if _, ok := perFile[a.File]; !ok {
			files = append(files, a.File)
		}
		perFile[a.File] = append(perFile[a.File], a)
	}
	sort.Strings(files)

	baselineRef := selectLayoutBaselineRef(opts, preRefs)
	for _, f := range files {
		addedFindings, err := packageLayoutWidenForFile(ctx, repo, opts, f, baselineRef, perFile[f], renamedFrom, untracked, seenReview)
		if err != nil {
			return nil, err
		}
		findings = append(findings, addedFindings...)
	}
	return findings, nil
}

// selectLayoutBaselineRef picks the commit baseline for allowlist comparison.
// --base mode uses the first pre-ref (merge-base) only so branch-committed
// patterns stay visible when the same file is also edited in the working tree;
// the empty ref (index) is never used because a staged-new file's index blob
// IS its post-image.
func selectLayoutBaselineRef(opts Options, preRefs []string) string {
	if opts.Base != "" && len(preRefs) > 0 {
		return preRefs[0]
	}
	for _, ref := range preRefs {
		if ref != "" {
			return ref
		}
	}
	return ""
}

func packageLayoutWidenForFile(ctx context.Context, repo string, opts Options, f, baselineRef string, fileAdded []addedLine, renamedFrom map[string]string, untracked map[string][]string, seenReview map[string]bool) ([]Finding, error) {
	pre := map[string]bool{}
	if baselineRef != "" {
		lines, ok, err := blobLines(ctx, repo, baselineRef, resolveRenamed(renamedFrom, f))
		if err != nil {
			return nil, err
		}
		if ok {
			pre = allowlistSet(lines)
		}
	}
	postLines, err := postImageFor(ctx, repo, opts, f, untracked)
	if err != nil {
		return nil, err
	}
	var widened []string
	for pat := range allowlistSet(postLines) {
		if !pre[pat] {
			widened = append(widened, pat)
		}
	}
	if len(widened) == 0 {
		return nil, nil
	}
	sort.Strings(widened)
	byLine, lineOrder := groupWidenedByLine(postLines, fileAdded, widened)
	var out []Finding
	for _, line := range lineOrder {
		key := fmt.Sprintf("EXEMPTION-WIDEN|%s|%d", f, line)
		if seenReview[key] {
			continue
		}
		seenReview[key] = true
		text := addedLineText(fileAdded, line, strings.Join(byLine[line], ", "))
		out = append(out, Finding{Tag: "EXEMPTION-WIDEN", File: f, Line: line, Text: text})
	}
	return out, nil
}

// groupWidenedByLine maps widened patterns to post-image YAML AST sequence-item
// lines, falling back to the allowed_packages key line then the first added line.
func groupWidenedByLine(postLines []string, fileAdded []addedLine, widened []string) (map[int][]string, []int) {
	nodeLines, keyLine := allowlistNodeLines(postLines)
	firstAdded := 0
	for _, a := range fileAdded {
		if a.Line > 0 && (firstAdded == 0 || a.Line < firstAdded) {
			firstAdded = a.Line
		}
	}
	byLine := map[int][]string{}
	var lineOrder []int
	for _, pat := range widened {
		line, ok := nodeLines[pat]
		if !ok {
			line = keyLine
			if line == 0 {
				line = firstAdded
			}
		}
		if _, seen := byLine[line]; !seen {
			lineOrder = append(lineOrder, line)
		}
		byLine[line] = append(byLine[line], pat)
	}
	sort.Ints(lineOrder)
	return byLine, lineOrder
}

func addedLineText(fileAdded []addedLine, line int, fallback string) string {
	for _, a := range fileAdded {
		if a.Line == line {
			return strings.TrimSpace(a.Text)
		}
	}
	return fallback
}

// allowlistSet returns the top-level package_layout.allowed_packages as a
// set; nil when the file has no such block or does not parse.
func allowlistSet(lines []string) map[string]bool {
	var cfg struct {
		PackageLayout *struct {
			AllowedPackages []string `yaml:"allowed_packages"`
		} `yaml:"package_layout"`
	}
	if err := yaml.Unmarshal([]byte(strings.Join(lines, "\n")), &cfg); err != nil || cfg.PackageLayout == nil {
		return nil
	}
	m := map[string]bool{}
	for _, p := range cfg.PackageLayout.AllowedPackages {
		m[p] = true
	}
	return m
}

// allowlistNodeLines walks the post-image YAML AST and returns, for each
// directly listed allowed_packages sequence scalar, its element line, plus
// the allowed_packages key line for alias/merge fallbacks.
func allowlistNodeLines(lines []string) (elem map[string]int, keyLine int) {
	elem = map[string]int{}
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(strings.Join(lines, "\n")), &doc); err != nil {
		return elem, 0
	}
	node := &doc
	for node.Kind == yaml.DocumentNode {
		if len(node.Content) == 0 {
			return elem, 0
		}
		node = node.Content[0]
	}
	if node.Kind != yaml.MappingNode {
		return elem, 0
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, val := node.Content[i], node.Content[i+1]
		if key.Value != "package_layout" || val.Kind != yaml.MappingNode {
			continue
		}
		for j := 0; j+1 < len(val.Content); j += 2 {
			if val.Content[j].Value != "allowed_packages" {
				continue
			}
			keyLine = val.Content[j].Line
			seq := val.Content[j+1]
			if seq.Kind != yaml.SequenceNode {
				continue
			}
			for _, e := range seq.Content {
				if e.ShortTag() == "!!str" {
					elem[e.Value] = e.Line
				}
			}
		}
	}
	return elem, keyLine
}

// gitignoreHiddenCandidates lists existing untracked gate candidates hidden
// by repository per-directory .gitignore files only, so tracked, absent,
// globally excluded, and info/exclude paths are not reported.
func gitignoreHiddenCandidates(ctx context.Context, repo string) ([]string, error) {
	out, err := git(ctx, repo,
		"ls-files", "--others", "--ignored",
		"--exclude-per-directory=.gitignore", "-z", "--",
		".golangci.yml", ".golangci.yaml", ".archcheck.yaml", "archcheck.yaml",
		"kit-severity.yaml", "kit-severity.yml", ".go-kit-version",
		"gek.yaml", ".gek.yaml", ":(glob)**/gek.yaml", ":(glob)**/.gek.yaml",
		"Makefile.kit", "AGENTS.md", ".gitlab-ci.yml",
		"docs/project-specific-rules.md", ".github/workflows/", "ci/",
	)
	if err != nil {
		return nil, err
	}
	var files []string
	for _, raw := range strings.Split(out, "\x00") {
		if raw != "" {
			files = append(files, raw)
		}
	}
	return files, nil
}

// collectChanges gathers the diff texts, untracked file list and pre-image
// refs for the requested change scope (base range, staged, working tree).
func collectChanges(ctx context.Context, repo string, opts Options) ([]string, []string, []string, error) {
	includeWT := opts.IncludeWorkingTree
	if !opts.IncludeWorkingTreeSet {
		includeWT = opts.Base == ""
	}
	switch {
	case opts.Base != "":
		return baseChanges(ctx, repo, opts.Base, includeWT)
	case opts.StagedOnly || !includeWT:
		preRefs, err := headPreRefs(ctx, repo)
		if err != nil {
			return nil, nil, nil, err
		}
		texts, err := runDiffs(ctx, repo, [][]string{{"--cached"}})
		return texts, nil, preRefs, err
	default:
		return worktreeChanges(ctx, repo)
	}
}

// headPreRefs returns ["HEAD"] when HEAD exists, else nil for an unborn HEAD.
func headPreRefs(ctx context.Context, repo string) ([]string, error) {
	head, err := hasHead(ctx, repo)
	if err != nil {
		return nil, err
	}
	if head {
		return []string{"HEAD"}, nil
	}
	return nil, nil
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

// mergeBaseRef resolves merge-base(baseSHA, HEAD) — the commit the
// `baseSHA...HEAD` diff actually starts from — failing closed when absent.
func mergeBaseRef(ctx context.Context, repo, baseSHA string) (string, error) {
	out, err := git(ctx, repo, "merge-base", baseSHA, "HEAD")
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("cannot resolve merge-base with base revision: %w", err)
	}
	sha := strings.TrimSpace(out)
	if !commitSHARe.MatchString(sha) {
		return "", fmt.Errorf("merge-base with base revision did not resolve to a commit SHA")
	}
	return sha, nil
}

// baseChanges diffs a base range, optionally layering the working tree and
// untracked files on top. Pre-image refs are merge-base(base, HEAD) first and
// HEAD as fallback when the working tree is included.
func baseChanges(ctx context.Context, repo string, base string, includeWT bool) ([]string, []string, []string, error) {
	baseSHA, err := resolveCommit(ctx, repo, base)
	if err != nil {
		return nil, nil, nil, err
	}
	mergeBase, err := mergeBaseRef(ctx, repo, baseSHA)
	if err != nil {
		return nil, nil, nil, err
	}
	baseTexts, err := runDiffs(ctx, repo, [][]string{{baseSHA + "...HEAD"}})
	if err != nil {
		return nil, nil, nil, fmt.Errorf("cannot diff base %q: %w", base, err)
	}
	if !includeWT {
		return baseTexts, nil, []string{mergeBase}, nil
	}
	wtTexts, err := runDiffs(ctx, repo, [][]string{{"HEAD"}})
	if err != nil {
		return nil, nil, nil, err
	}
	untracked, err := listUntracked(ctx, repo)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("cannot list untracked files: %w", err)
	}
	// The index is the pre-image of working-tree edits (e.g. a staged rename
	// carries the source's original content), so check it after HEAD.
	return append(baseTexts, wtTexts...), untracked, []string{mergeBase, "HEAD", ""}, nil
}

// worktreeChanges diffs the working tree against HEAD, or against the index
// plus an empty tree side when HEAD is unborn.
func worktreeChanges(ctx context.Context, repo string) ([]string, []string, []string, error) {
	preRefs, err := headPreRefs(ctx, repo)
	if err != nil {
		return nil, nil, nil, err
	}
	scopes := [][]string{{"HEAD"}}
	if preRefs == nil {
		scopes = [][]string{{"--cached"}, {}}
		// With an unborn HEAD the index is still the pre-image of
		// working-tree edits for staged files.
		preRefs = []string{""}
	} else {
		// The index is the pre-image of working-tree edits (e.g. a staged
		// rename carries the source's original content).
		preRefs = append(preRefs, "")
	}
	texts, err := runDiffs(ctx, repo, scopes)
	if err != nil {
		return nil, nil, nil, err
	}
	untracked, err := listUntracked(ctx, repo)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("cannot list untracked files: %w", err)
	}
	return texts, untracked, preRefs, nil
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

// diffParser carries state while walking one unified diff text.
type diffParser struct {
	touchedSet      map[string]bool
	deletedSet      map[string]bool
	touched         []string
	deleted         []string
	added           []addedLine
	renamedFrom     map[string]string // newPath -> oldPath
	renameDest      map[string]string // oldPath -> newPath (rename-out findings)
	current, curOld string
	blockDeleted    bool
	blockRename     bool
	inHunk          bool
	newLine         int
}

func parseDiff(text string) ([]string, []addedLine) {
	p := parseDiffAll(text)
	return p.touched, p.added
}

// parseDiffFull parses a unified diff into touched files, added lines and
// deleted files. Pure renames under `git diff -M` are never reported deleted.
func parseDiffFull(text string) (touched []string, added []addedLine, deleted []string) {
	p := parseDiffAll(text)
	return p.touched, p.added, p.deleted
}

// parseDiffAll parses one diff text and exposes all collected state.
func parseDiffAll(text string) *diffParser {
	p := &diffParser{
		touchedSet:  map[string]bool{},
		deletedSet:  map[string]bool{},
		renamedFrom: map[string]string{},
		renameDest:  map[string]string{},
	}
	for _, raw := range strings.Split(text, "\n") {
		p.line(strings.TrimRight(raw, "\r"))
	}
	p.flush()
	return p
}

func (p *diffParser) markTouched(path string) {
	path = diff.CleanGitPath(path)
	if path == "" || path == "/dev/null" {
		return
	}
	if !p.touchedSet[path] {
		p.touchedSet[path] = true
		p.touched = append(p.touched, path)
	}
}

// flush records the current file block's deletion (if any) when the block
// ends at a new header or EOF. A rename out of the runnable test set (to a
// non-test, dot/underscore-prefixed, or testdata path) disables the test and
// is treated as a deletion.
func (p *diffParser) flush() {
	renameOut := p.blockRename && isRunnableTestPath(p.curOld) && !isRunnableTestPath(p.current)
	deleted := p.blockDeleted || renameOut
	if !deleted || p.curOld == "" || p.curOld == "/dev/null" || p.deletedSet[p.curOld] {
		return
	}
	p.deletedSet[p.curOld] = true
	p.deleted = append(p.deleted, p.curOld)
	if renameOut {
		p.renameDest[p.curOld] = p.current
	}
}

// isRunnableTestPath reports whether p is a _test.go file Go tooling will
// actually build: no segment may start with '_' or '.' and testdata
// directories are never scanned.
func isRunnableTestPath(p string) bool {
	if !strings.HasSuffix(p, "_test.go") {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if strings.HasPrefix(seg, "_") || strings.HasPrefix(seg, ".") || seg == "testdata" {
			return false
		}
	}
	return true
}

func (p *diffParser) line(raw string) {
	// File-level markers are handled before hunk-body lines so deleted
	// lines starting "--- " or added lines starting "+++ " stay content.
	if strings.HasPrefix(raw, "diff --git ") {
		p.flush()
		oldP, newP, _ := diff.ParseDiffGitPaths(raw)
		p.markTouched(oldP)
		p.markTouched(newP)
		p.curOld = diff.CleanGitPath(oldP)
		p.blockDeleted = false
		p.blockRename = false
		p.current = newP
		p.inHunk = false
		return
	}
	if strings.HasPrefix(raw, "@@") {
		m := hunkRe.FindStringSubmatch(raw)
		if m == nil || p.current == "" {
			p.inHunk = false
			return
		}
		p.newLine, _ = strconv.Atoi(m[1])
		p.inHunk = true
		return
	}
	if p.inHunk {
		p.hunkLine(raw)
		return
	}
	p.headerLine(raw)
}

func (p *diffParser) hunkLine(line string) {
	switch {
	case strings.HasPrefix(line, "+"):
		p.added = append(p.added, addedLine{File: p.current, Line: p.newLine, Text: line[1:]})
		p.newLine++
	case strings.HasPrefix(line, " "):
		p.newLine++
	case strings.HasPrefix(line, "-"):
		// deletion: new line number unchanged
	case strings.HasPrefix(line, `\`):
	default:
		p.inHunk = false
	}
}

func (p *diffParser) headerLine(line string) {
	switch {
	case strings.HasPrefix(line, "rename from "):
		p.markTouched(diff.DecodeGitPath(strings.TrimPrefix(line, "rename from ")))
		// Set curOld from the decoded rename header: on 100% pure renames no
		// ---/+++ headers follow, and the `diff --git` line may misparse when
		// the path itself contains " b/".
		p.curOld = diff.CleanGitPath(diff.DecodeGitPath(strings.TrimPrefix(line, "rename from ")))
		p.blockRename = true
	case strings.HasPrefix(line, "rename to "):
		path := diff.CleanGitPath(diff.DecodeGitPath(strings.TrimPrefix(line, "rename to ")))
		p.markTouched(path)
		if p.curOld != "" && p.curOld != "/dev/null" {
			p.renamedFrom[path] = p.curOld
		}
		p.current = path
		p.blockRename = true
	case strings.HasPrefix(line, "deleted file mode "):
		p.blockDeleted = true
	case strings.HasPrefix(line, "--- "):
		path, devNull := diff.ParseFileHeader(strings.TrimPrefix(line, "--- "))
		if !devNull {
			p.markTouched(path)
			p.curOld = diff.CleanGitPath(path)
		}
	case strings.HasPrefix(line, "+++ "):
		path, devNull := diff.ParseFileHeader(strings.TrimPrefix(line, "+++ "))
		if devNull {
			if !p.blockRename {
				p.blockDeleted = true
			}
			p.current = ""
		} else {
			p.markTouched(path)
			p.current = path
		}
	}
}

var hunkRe = regexp.MustCompile(`^@@ -\d+(?:,\d+)? \+(\d+)(?:,\d+)? @@`)

// readSourceLines reads a repo-relative file as raw lines (nil on error or
// binary content).
func readSourceLines(repo, rel string) []string {
	data, err := os.ReadFile(filepath.Join(repo, filepath.FromSlash(rel)))
	if err != nil || bytes.IndexByte(data, 0) >= 0 {
		return nil
	}
	lines := strings.Split(string(data), "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, "\r")
	}
	return lines
}

// compactStrings removes adjacent duplicates from a sorted slice in place.
func compactStrings(sorted []string) []string {
	out := sorted[:0]
	for i, p := range sorted {
		if i == 0 || p != sorted[i-1] {
			out = append(out, p)
		}
	}
	return out
}

// postImageLines reads the current content of rel for scope-appropriate
// source: index in staged-only/no-worktree mode, HEAD in --base mode without
// the working tree, disk otherwise.
func postImageLines(ctx context.Context, repo string, opts Options, rel string) ([]string, error) {
	includeWT := opts.IncludeWorkingTree
	if !opts.IncludeWorkingTreeSet {
		includeWT = opts.Base == ""
	}
	switch {
	case opts.StagedOnly || (!includeWT && opts.Base == ""):
		lines, _, err := blobLines(ctx, repo, "", rel)
		return lines, err
	case opts.Base != "" && !includeWT:
		lines, _, err := blobLines(ctx, repo, "HEAD", rel)
		return lines, err
	default:
		return readSourceLines(repo, rel), nil
	}
}

// resolveRenamed follows the rename chain newPath -> oldPath backwards to the
// oldest ancestor, guarding against cycles across multi-scope diffs.
func resolveRenamed(renamedFrom map[string]string, path string) string {
	cur := path
	visited := map[string]bool{cur: true}
	for {
		old, ok := renamedFrom[cur]
		if !ok || visited[old] {
			return cur
		}
		visited[old] = true
		cur = old
	}
}

// postImageFor returns the post-image lines for rel: already-read untracked
// content when present, else the scope-appropriate source (postImageLines).
func postImageFor(ctx context.Context, repo string, opts Options, rel string, untracked map[string][]string) ([]string, error) {
	if lines, ok := untracked[rel]; ok {
		return lines, nil
	}
	return postImageLines(ctx, repo, opts, rel)
}

// fileGenerated lazily reports whether a .go file is a Go-generated file per
// stdlib semantics (go/parser + ast.IsGenerated), so its new build-tag and
// suppression lines can be excluded. For files present in any pre-ref (the
// pre-image is resolved through rename chains), BOTH the pre-image and the
// post-image must be generated: removing the header means the file is now
// hand-maintained and its weakening lines count. Only genuinely brand-new
// files (absent from every pre-ref, including untracked ones whose pre-refs
// are checked first) trust the post-image alone. Missing paths and unreadable
// disk content fail open (NOT generated) so real suppression lines are never
// hidden; unexpected git show errors propagate and fail closed (exit 2).
func fileGenerated(ctx context.Context, repo string, opts Options, rel string, preRefs []string, renamedFrom map[string]string, untracked map[string][]string, cache map[string]bool) (bool, error) {
	if !strings.HasSuffix(rel, ".go") {
		return false, nil
	}
	if gen, ok := cache[rel]; ok {
		return gen, nil
	}
	lookup := resolveRenamed(renamedFrom, rel)
	for _, ref := range preRefs {
		pre, ok, err := blobLines(ctx, repo, ref, lookup)
		if err != nil {
			return false, err
		}
		if !ok {
			continue
		}
		if !headerGenerated(pre) {
			cache[rel] = false
			return false, nil
		}
		post, err := postImageFor(ctx, repo, opts, rel, untracked)
		if err != nil {
			return false, err
		}
		gen := headerGenerated(post)
		cache[rel] = gen
		return gen, nil
	}
	post, err := postImageFor(ctx, repo, opts, rel, untracked)
	if err != nil {
		return false, err
	}
	gen := headerGenerated(post)
	cache[rel] = gen
	return gen, nil
}

// blobLines reads a blob's lines via read-only `git show`. found reports
// whether the path exists in the ref; a missing path is not an error, while
// any other git failure (including context cancellation) is returned so
// callers fail closed. The empty ref selects the stage-0 index entry via the
// unambiguous `:0:` form so paths like `0:x.go` are never misparsed as index
// stages.
func blobLines(ctx context.Context, repo, ref, rel string) ([]string, bool, error) {
	spec := ":0:" + rel
	if ref != "" {
		spec = ref + ":" + rel
	}
	out, err := git(ctx, repo, "show", spec)
	if err != nil {
		if ctx.Err() != nil {
			return nil, false, ctx.Err()
		}
		msg := err.Error()
		if strings.Contains(msg, "does not exist") ||
			strings.Contains(msg, "exists on disk, but not in") ||
			strings.Contains(msg, "is in the index, but not at stage 0") {
			return nil, false, nil
		}
		return nil, false, err
	}
	lines := strings.Split(out, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, "\r")
	}
	return lines, true, nil
}

// headerGenerated reports whether src carries the standard Go generated-code
// header before its package clause, using the same stdlib definition as
// `go list` (go/parser + ast.IsGenerated). Unparseable sources are NOT
// generated (fail closed).
func headerGenerated(lines []string) bool {
	fset := token.NewFileSet()
	f, err := goparser.ParseFile(fset, "", []byte(strings.Join(lines, "\n")), goparser.PackageClauseOnly|goparser.ParseComments)
	if err != nil || f == nil {
		return false
	}
	return ast.IsGenerated(f)
}

// appendGateFileFindings adds High GATE-CONFIG/GATE-FILE findings for touched
// enforcement files, deduplicating through seenHigh.
func appendGateFileFindings(findings []Finding, touchedList []string, seenHigh map[string]bool) []Finding {
	for _, p := range touchedList {
		tag := ""
		if isGateConfig(p) {
			tag = "GATE-CONFIG"
		} else if isRisky(p) {
			tag = "GATE-FILE"
		}
		if tag == "" {
			continue
		}
		key := tag + "|" + p
		if seenHigh[key] {
			continue
		}
		seenHigh[key] = true
		findings = append(findings, Finding{Tag: tag, File: p, High: true})
	}
	return findings
}

// appendTestFileDeleted adds a High finding for every deleted *_test.go file,
// distinguishing renames out of the runnable test set from true deletions.
func appendTestFileDeleted(findings []Finding, deleted []string, renameDest map[string]string, seenHigh map[string]bool) []Finding {
	for _, p := range deleted {
		if !strings.HasSuffix(p, "_test.go") {
			continue
		}
		text := "test file deleted"
		if dst, ok := renameDest[p]; ok {
			text = "test file renamed to non-runnable path: " + dst
		}
		key := "TEST-FILE-DELETED|" + p
		if seenHigh[key] {
			continue
		}
		seenHigh[key] = true
		findings = append(findings, Finding{Tag: "TEST-FILE-DELETED", File: p, Text: text, High: true})
	}
	return findings
}

// appendBuildTagFindings flags newly added build directives in non-generated
// .go files as High BUILD-TAG-ADDED findings.
func appendBuildTagFindings(ctx context.Context, repo string, opts Options, added []addedLine, preRefs []string, renamedFrom map[string]string, untracked map[string][]string, genCache map[string]bool, findings []Finding, seenHigh map[string]bool) ([]Finding, error) {
	for _, a := range added {
		if !strings.HasSuffix(a.File, ".go") || !buildTagRe.MatchString(a.Text) {
			continue
		}
		gen, err := fileGenerated(ctx, repo, opts, a.File, preRefs, renamedFrom, untracked, genCache)
		if err != nil {
			return nil, err
		}
		if gen {
			continue
		}
		key := "BUILD-TAG-ADDED|" + a.File + "|" + strconv.Itoa(a.Line)
		if seenHigh[key] {
			continue
		}
		seenHigh[key] = true
		findings = append(findings, Finding{
			Tag: "BUILD-TAG-ADDED", File: a.File, Line: a.Line,
			Text: strings.TrimSpace(a.Text), High: true,
		})
	}
	return findings, nil
}

// suppressionBurst emits one summary finding when at least
// suppressionBurstThreshold distinct new suppression/DTO marker lines were
// added to non-generated .go files.
func suppressionBurst(ctx context.Context, repo string, opts Options, added []addedLine, preRefs []string, renamedFrom map[string]string, untracked map[string][]string, cache map[string]bool) ([]Finding, error) {
	type hit struct {
		file string
		line int
	}
	var hits []hit
	seen := map[string]bool{}
	for _, a := range added {
		if !strings.HasSuffix(a.File, ".go") {
			continue
		}
		if !namedNolintRe.MatchString(a.Text) && !strings.Contains(a.Text, "archcheck:dto") {
			continue
		}
		gen, err := fileGenerated(ctx, repo, opts, a.File, preRefs, renamedFrom, untracked, cache)
		if err != nil {
			return nil, err
		}
		if gen {
			continue
		}
		key := a.File + "|" + strconv.Itoa(a.Line)
		if seen[key] {
			continue
		}
		seen[key] = true
		hits = append(hits, hit{file: a.File, line: a.Line})
	}
	if len(hits) < suppressionBurstThreshold {
		return nil, nil
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].file != hits[j].file {
			return hits[i].file < hits[j].file
		}
		return hits[i].line < hits[j].line
	})
	first := hits[0]
	return []Finding{{
		Tag:  "SUPPRESSION-ADDED",
		File: first.file,
		Line: first.line,
		Text: fmt.Sprintf("%d suppressions/DTO markers added (burst threshold: %d; first: %s:%d)",
			len(hits), suppressionBurstThreshold, first.file, first.line),
	}}, nil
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
	gateConfigRe        = regexp.MustCompile(`(^|/)(\.golangci\.ya?ml|\.archcheck\.ya?ml|archcheck\.yaml|kit-severity\.ya?ml|\.gek\.yaml|gek\.yaml)$`)
	bareNolintRe        = regexp.MustCompile(`//nolint($|[ \t/])`)
	exclusionRe         = regexp.MustCompile(`exclude-dirs\s*:|exclusions\s*:`)
	crossconvRe         = regexp.MustCompile(`allow_to_basic\s*:\s*['"]?true`)
	analyzerDisabledRe  = regexp.MustCompile(`enabled\s*:\s*['"]?false`)
	exemptionWidenRe    = regexp.MustCompile(`(ignore-package-globs|ignore-pkg-globs|exclude-rules)\s*:|(check-blank|check-type-assertions)\s*:\s*['"]?false|(exclude_tests|ignore_tests)\s*:\s*['"]?true|(allow_in_paths|allow_in_funcs|allow_target_packages)\s*:`)
	severityDowngradeRe = regexp.MustCompile(`severity\s*:\s*['"]?(advisory|audit|off)['"]?\s*(#.*)?$`)
	buildTagRe          = regexp.MustCompile(`^[ \t]*//(go:build|[ \t]*\+build)([ \t]|$)`)
	namedNolintRe       = regexp.MustCompile(`//nolint:[A-Za-z0-9_,-]+`)
)

// suppressionBurstThreshold is how many newly added suppression/DTO marker
// lines trigger one SUPPRESSION-ADDED summary finding.
const suppressionBurstThreshold = 3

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
		b.WriteString("\nHIGH-RISK GATE CHANGES (enforcement files, deleted tests, added build tags):\n")
		for _, f := range high {
			switch {
			case f.Line > 0 && f.Text != "":
				fmt.Fprintf(&b, "  [%s] %s:%d: %s\n", f.Tag, f.File, f.Line, f.Text)
			case f.Text != "":
				fmt.Fprintf(&b, "  [%s] %s: %s\n", f.Tag, f.File, f.Text)
			default:
				fmt.Fprintf(&b, "  [%s] %s\n", f.Tag, f.File)
			}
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
