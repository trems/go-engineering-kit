// Package diff resolves a git baseline and maps working-tree changes to
// exact added-line intervals per file.
package diff

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	pathpkg "path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Baseline is a resolved, verified git merge-base.
type Baseline struct {
	GitRoot   string
	BaseRef   string
	MergeBase string
	Shallow   bool
}

// LineRange is an inclusive 1-based range of added/modified lines.
type LineRange struct {
	Start int
	End   int
}

// FileChange describes changed lines in one repo-relative file.
type FileChange struct {
	Path        string
	Hunks       []LineRange
	IsNewFile   bool
	IsUntracked bool
	OldPath     string
	IsRenamed   bool
	IsCopied    bool
	IsDeleted   bool
	IsBinary    bool
}

// DirChanged reports whether the file was renamed into a different directory.
func (fc *FileChange) DirChanged() bool {
	if fc == nil || !fc.IsRenamed || fc.OldPath == "" {
		return false
	}
	return pathpkg.Dir(filepath.ToSlash(fc.OldPath)) != pathpkg.Dir(filepath.ToSlash(fc.Path))
}

// Set is the collection of changed files relative to a merge-base.
type Set struct {
	Files map[string]*FileChange
}

type statusEntry struct {
	Code    byte
	Score   string
	OldPath string
	Path    string
}

type diffSection struct {
	rawHeaders      []string
	diffLine        string
	diffOld         string
	diffNew         string
	diffPathsOK     bool
	renameFrom      string
	renameTo        string
	copyFrom        string
	copyTo          string
	hasRename       bool
	hasCopy         bool
	minusSet        bool
	minusDevNull    bool
	minusPath       string
	plusSet         bool
	plusDevNull     bool
	plusPath        string
	newFileMode     bool
	deletedFileMode bool
	hunks           []LineRange
	isBinary        bool
}

// FindGitRoot returns the canonical top-level directory of the git work tree
// containing dir.
func FindGitRoot(ctx context.Context, dir string) (string, error) {
	abs := EvalSymlinks(dir)
	out, err := runGit(ctx, abs, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fmt.Errorf("target is not inside a git repository: %s", dir)
	}
	root := strings.TrimSpace(out)
	if root == "" {
		return "", fmt.Errorf("target is not inside a git repository: %s", dir)
	}
	return EvalSymlinks(root), nil
}

// ResolveBaseline resolves the baseline revision in the documented order and
// fails closed when no usable merge-base exists.
func ResolveBaseline(ctx context.Context, gitRoot, explicitBase string, getenv func(string) string) (*Baseline, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	baseRef := strings.TrimSpace(explicitBase)
	if baseRef == "" {
		if v := strings.TrimSpace(getenv("CI_MERGE_REQUEST_DIFF_BASE_SHA")); v != "" {
			baseRef = v
		} else if v := strings.TrimSpace(getenv("CI_MERGE_REQUEST_TARGET_BRANCH_NAME")); v != "" {
			baseRef = "origin/" + v
		} else {
			for _, candidate := range []string{"origin/HEAD", "origin/main", "origin/master", "main", "master"} {
				if _, err := runGit(ctx, gitRoot, "rev-parse", "--verify", "--quiet", candidate+"^{commit}"); err == nil {
					baseRef = candidate
					break
				}
			}
		}
	}
	if baseRef == "" {
		return nil, errors.New("could not determine a base revision (pass --base <ref>, set CI_MERGE_REQUEST_DIFF_BASE_SHA, or fetch origin). NEVER treat a missing baseline as passing. If this is a shallow clone, fix with 'git fetch --unshallow' or GIT_DEPTH: 0")
	}
	if _, err := runGit(ctx, gitRoot, "rev-parse", "--verify", "--quiet", baseRef+"^{commit}"); err != nil {
		return nil, fmt.Errorf("base revision does not resolve: '%s'. Fetch the branch/history first (e.g. git fetch origin). Refusing to pass without a baseline. If this is a shallow clone, fix with 'git fetch --unshallow' or GIT_DEPTH: 0", baseRef)
	}
	shallowOut, shallowErr := runGit(ctx, gitRoot, "rev-parse", "--is-shallow-repository")
	if shallowErr != nil {
		return nil, fmt.Errorf("failed to inspect repository shallowness: %w", shallowErr)
	}
	shallow := strings.TrimSpace(shallowOut) == "true"
	mbOut, mbErr := runGit(ctx, gitRoot, "merge-base", "HEAD", baseRef)
	mergeBase := strings.TrimSpace(mbOut)
	if mbErr != nil || mergeBase == "" {
		if shallow {
			return nil, fmt.Errorf("shallow clone: no merge-base between HEAD and '%s'. Fix with 'git fetch --unshallow' or set GIT_DEPTH: 0 in CI. Refusing to pass without a baseline", baseRef)
		}
		return nil, fmt.Errorf("no merge-base between HEAD and '%s' (histories unrelated?). Pass --base with a common ancestor. Refusing to pass without a baseline", baseRef)
	}
	if _, err := runGit(ctx, gitRoot, "cat-file", "-e", mergeBase+"^{commit}"); err != nil {
		if shallow {
			return nil, fmt.Errorf("shallow clone: merge-base commit %s is not present locally. Fix with 'git fetch --unshallow' or GIT_DEPTH: 0", mergeBase)
		}
		return nil, fmt.Errorf("merge-base commit %s is not present locally. Fetch deeper history (git fetch --deepen=200)", mergeBase)
	}
	return &Baseline{GitRoot: gitRoot, BaseRef: baseRef, MergeBase: mergeBase, Shallow: shallow}, nil
}

// Compute builds the authoritative changed-file set from NUL-delimited
// --name-status and exact hunks from a strict machine-readable unified diff
// (working tree vs merge-base), then marks untracked Go files as new.
func Compute(ctx context.Context, gitRoot, mergeBase string) (*Set, error) {
	nsOut, err := runGit(ctx, gitRoot, "diff", "-z", "--name-status", "-M", "--no-color", "--no-ext-diff", "--no-textconv", mergeBase)
	if err != nil {
		return nil, fmt.Errorf("git diff --name-status against merge-base failed: %w", err)
	}
	entries, err := parseNameStatus(nsOut)
	if err != nil {
		return nil, fmt.Errorf("parse git diff --name-status: %w", err)
	}
	set, byPath, err := setFromStatusEntries(entries)
	if err != nil {
		return nil, err
	}

	diffOut, err := runGit(ctx, gitRoot, "diff", "-U0", "-M", "--no-color", "--no-ext-diff", "--no-textconv",
		"--src-prefix=a/", "--dst-prefix=b/", mergeBase)
	if err != nil {
		return nil, fmt.Errorf("git diff against merge-base failed: %w", err)
	}
	sections, err := parseUnifiedDiff(diffOut)
	if err != nil {
		return nil, fmt.Errorf("parse git diff: %w", err)
	}
	matched, err := applyBulkSections(set, entries, byPath, sections)
	if err != nil {
		return nil, err
	}

	for i := range entries {
		e := &entries[i]
		if e.Code == 'D' {
			continue
		}
		if !isTrickyEntry(e) && matched[e.Path] {
			continue
		}
		hunks, isBinary, found, err := fetchFileHunks(ctx, gitRoot, mergeBase, *e)
		if err != nil {
			return nil, err
		}
		if !found && (e.Code == 'M' || e.Code == 'T') {
			// diff.autoRefreshIndex=false can mark a stat-dirty file as modified
			// even when its content still matches the baseline; drop it.
			delete(set.Files, e.Path)
			continue
		}
		fc := set.Files[e.Path]
		fc.Hunks = append(fc.Hunks, hunks...)
		if isBinary {
			fc.IsBinary = true
		}
	}

	untracked, err := runGit(ctx, gitRoot, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return nil, fmt.Errorf("git ls-files untracked failed: %w", err)
	}
	for _, raw := range strings.Split(untracked, "\x00") {
		if raw == "" || !strings.HasSuffix(raw, ".go") {
			continue
		}
		p := normalizeRel(raw)
		fc := set.Files[p]
		if fc == nil {
			fc = &FileChange{Path: p}
			set.Files[p] = fc
		}
		fc.IsNewFile = true
		fc.IsUntracked = true
	}
	return set, nil
}

func setFromStatusEntries(entries []statusEntry) (*Set, map[string]*statusEntry, error) {
	set := &Set{Files: map[string]*FileChange{}}
	byPath := make(map[string]*statusEntry, len(entries))
	for i := range entries {
		e := &entries[i]
		if _, dup := byPath[e.Path]; dup {
			return nil, nil, fmt.Errorf("duplicate path in git diff --name-status: %q", e.Path)
		}
		byPath[e.Path] = e
		fc := &FileChange{
			Path:      e.Path,
			OldPath:   e.OldPath,
			IsNewFile: e.Code == 'A' || e.Code == 'C',
			IsRenamed: e.Code == 'R',
			IsCopied:  e.Code == 'C',
			IsDeleted: e.Code == 'D',
		}
		set.Files[e.Path] = fc
	}
	return set, byPath, nil
}

func parseNameStatus(data string) ([]statusEntry, error) {
	if data == "" {
		return nil, nil
	}
	if !strings.HasSuffix(data, "\x00") {
		return nil, errors.New("truncated NUL-delimited output")
	}
	tokens := strings.Split(strings.TrimSuffix(data, "\x00"), "\x00")
	var out []statusEntry
	for i := 0; i < len(tokens); {
		st := tokens[i]
		i++
		if st == "" {
			return nil, errors.New("empty status record")
		}
		var e statusEntry
		var err error
		switch st[0] {
		case 'A', 'M', 'D', 'T':
			e, i, err = parseSinglePathStatus(st, tokens, i)
		case 'R', 'C':
			e, i, err = parseRenameCopyStatus(st, tokens, i)
		default:
			return nil, fmt.Errorf("unknown status record %q", st)
		}
		if err != nil {
			return nil, err
		}
		e.Code = st[0]
		out = append(out, e)
	}
	return out, nil
}

// parseSinglePathStatus parses an A/M/D/T record: the status token is followed
// by exactly one path.
func parseSinglePathStatus(st string, tokens []string, i int) (statusEntry, int, error) {
	if len(st) != 1 {
		return statusEntry{}, i, fmt.Errorf("malformed status record %q", st)
	}
	if i >= len(tokens) {
		return statusEntry{}, i, fmt.Errorf("truncated path for status %q", st)
	}
	raw := tokens[i]
	i++
	p, err := validateStatusPath(raw, st)
	return statusEntry{Path: p}, i, err
}

// parseRenameCopyStatus parses an R/C record: status token with optional
// score, followed by old and new paths.
func parseRenameCopyStatus(st string, tokens []string, i int) (statusEntry, int, error) {
	if len(st) < 2 {
		return statusEntry{}, i, fmt.Errorf("malformed status record %q", st)
	}
	score := st[1:]
	for _, r := range score {
		if r < '0' || r > '9' {
			return statusEntry{}, i, fmt.Errorf("malformed status record %q", st)
		}
	}
	if i+1 >= len(tokens) {
		return statusEntry{}, i, fmt.Errorf("truncated paths for status %q", st)
	}
	oldRaw, newRaw := tokens[i], tokens[i+1]
	i += 2
	oldP, err := validateStatusPath(oldRaw, st)
	if err != nil {
		return statusEntry{}, i, err
	}
	newP, err := validateStatusPath(newRaw, st)
	if err != nil {
		return statusEntry{}, i, err
	}
	return statusEntry{Score: score, OldPath: oldP, Path: newP}, i, nil
}

func validateStatusPath(raw, st string) (string, error) {
	if raw == "" {
		return "", fmt.Errorf("empty path for status %q", st)
	}
	p := normalizeRel(raw)
	if p == "" || p == "." {
		return "", fmt.Errorf("invalid path %q", raw)
	}
	return p, nil
}

func (e *statusEntry) isTricky() bool {
	return isTrickyPath(e.Path) || (e.OldPath != "" && isTrickyPath(e.OldPath))
}

func isTrickyPath(p string) bool {
	if p == "" {
		return false
	}
	if strings.HasPrefix(p, "-") || strings.Contains(p, " b/") {
		return true
	}
	return strings.ContainsAny(p, "\t\n\r\"")
}

func isTrickyEntry(e *statusEntry) bool {
	return e.isTricky()
}

func sectionReferencesTricky(sec diffSection, entries []statusEntry) bool {
	fields := []string{
		sec.diffOld, sec.diffNew, sec.renameFrom, sec.renameTo,
		sec.copyFrom, sec.copyTo, sec.minusPath, sec.plusPath,
	}
	for i := range entries {
		e := &entries[i]
		if !isTrickyEntry(e) {
			continue
		}
		for _, p := range []string{e.Path, e.OldPath} {
			if p == "" {
				continue
			}
			for _, f := range fields {
				if f == p {
					return true
				}
			}
			for _, h := range sec.rawHeaders {
				if strings.Contains(h, p) {
					return true
				}
			}
		}
	}
	return false
}

func applyBulkSections(set *Set, entries []statusEntry, byPath map[string]*statusEntry, sections []diffSection) (map[string]bool, error) {
	matched := map[string]bool{}
	states := map[string]*sectionState{}
	for _, sec := range sections {
		e, skip, err := resolveSectionEntry(sec, entries, byPath)
		if err != nil {
			return nil, err
		}
		if skip {
			continue
		}
		if isTrickyEntry(e) {
			// Tricky entries carry no bulk hunks: fetchFileHunks resolves
			// them per file. Whatever route resolved the entry, corrupt
			// headers under a tricky diff --git line must fail closed.
			if err := verifyTrickySectionHeaders(sec, e); err != nil {
				return nil, fmt.Errorf("git diff cross-check for %q: %w", e.Path, err)
			}
			if _, err := trackSectionState(states, e, sec); err != nil {
				return nil, err
			}
			continue
		}
		if err := verifySection(sec, e); err != nil {
			return nil, fmt.Errorf("git diff cross-check for %q: %w", e.Path, err)
		}
		fc := set.Files[e.Path]
		if fc == nil {
			return nil, fmt.Errorf("internal error: missing file change for %q", e.Path)
		}
		kind, err := trackSectionState(states, e, sec)
		if err != nil {
			return nil, err
		}
		applySectionContent(fc, sec, e, kind)
		matched[e.Path] = true
	}
	return matched, nil
}

// resolveSectionEntry matches a diff section to its --name-status entry. skip
// reports a section that must be ignored (it only references tricky paths
// that fetchFileHunks handles per file).
func resolveSectionEntry(sec diffSection, entries []statusEntry, byPath map[string]*statusEntry) (e *statusEntry, skip bool, err error) {
	// Tricky paths make the whitespace-split parse of the diff --git
	// line ambiguous, so candidatePath can collide with an ordinary
	// entry (e.g. "dir b/README.md" vs "README.md"): match the exact
	// line git emits for a tricky entry first.
	if te := matchTrickySection(sec, entries); te != nil {
		return te, false, nil
	}
	cand := sec.candidatePath()
	if cand == "" {
		if sectionReferencesTricky(sec, entries) {
			return nil, true, nil
		}
		return nil, false, fmt.Errorf("git diff section has no recognizable path: %q", sec.diffLine)
	}
	e = byPath[cand]
	if e == nil {
		if sectionReferencesTricky(sec, entries) {
			return nil, true, nil
		}
		return nil, false, fmt.Errorf("git diff section path %q is not in --name-status output", cand)
	}
	return e, false, nil
}

// applySectionContent appends a section's hunks to the file change. For a
// typechange only the new half (or a plain single section) contributes
// content; the delete half describes removed content only. Deleted paths
// never gain hunks.
func applySectionContent(fc *FileChange, sec diffSection, e *statusEntry, kind byte) {
	if e.Code == 'T' && kind == 'd' {
		return
	}
	if sec.isBinary {
		fc.IsBinary = true
	}
	if e.Code != 'D' {
		fc.Hunks = append(fc.Hunks, sec.hunks...)
	}
}

// sectionState tracks how many diff sections a path already contributed.
type sectionState struct {
	deleteHalf bool
	newHalf    bool
	plain      bool
}

// sectionKind classifies a section: 'd' delete half, 'n' new half, 'p' plain.
func sectionKind(sec diffSection) byte {
	switch {
	case sec.deletedFileMode && !sec.newFileMode:
		return 'd'
	case sec.newFileMode && !sec.deletedFileMode:
		return 'n'
	default:
		return 'p'
	}
}

// trackSectionState rejects duplicate and mixed sections per path: a
// typechange may carry at most one delete-half and one new-half (git emits
// both for a file <-> symlink change), any other path at most one section.
func trackSectionState(states map[string]*sectionState, e *statusEntry, sec diffSection) (byte, error) {
	st := states[e.Path]
	if st == nil {
		st = &sectionState{}
		states[e.Path] = st
	}
	kind := sectionKind(sec)
	if e.Code == 'T' && kind != 'p' {
		return trackTypechangeHalf(st, e, kind)
	}
	if st.deleteHalf || st.newHalf || st.plain {
		return 0, fmt.Errorf("duplicate git diff section for %q", e.Path)
	}
	st.plain = true
	return kind, nil
}

// trackTypechangeHalf records one half (delete or new) of a split typechange
// section and rejects duplicates and mixes with plain sections.
func trackTypechangeHalf(st *sectionState, e *statusEntry, kind byte) (byte, error) {
	if kind == 'd' {
		if st.deleteHalf {
			return 0, fmt.Errorf("duplicate delete half of typechange section for %q", e.Path)
		}
		st.deleteHalf = true
	} else {
		if st.newHalf {
			return 0, fmt.Errorf("duplicate new half of typechange section for %q", e.Path)
		}
		st.newHalf = true
	}
	if st.plain {
		return 0, fmt.Errorf("mixed half and plain sections for typechange %q", e.Path)
	}
	return kind, nil
}

// matchTrickySection returns the tricky entry whose diff --git line the
// section carries, or nil. The raw form is matched exactly: whitespace-split
// parsing of a tricky line is ambiguous. C-quoted lines are unambiguous, so
// they match via the exact ParseDiffGitPaths result.
func matchTrickySection(sec diffSection, entries []statusEntry) *statusEntry {
	for i := range entries {
		e := &entries[i]
		if !isTrickyEntry(e) {
			continue
		}
		wantOld, wantNew := e.Path, e.Path
		if e.Code == 'R' || e.Code == 'C' {
			wantOld, wantNew = e.OldPath, e.Path
		}
		if sec.diffLine == "diff --git a/"+wantOld+" b/"+wantNew {
			return e
		}
		if sec.diffPathsOK && quotedDiffGitLine(sec.diffLine) &&
			sec.diffOld == wantOld && sec.diffNew == wantNew {
			return e
		}
	}
	return nil
}

// quotedDiffGitLine reports whether a diff --git line carries C-quoted
// paths (only those parse unambiguously without knowing the paths).
func quotedDiffGitLine(line string) bool {
	rest := strings.TrimPrefix(line, "diff --git ")
	if rest == line {
		return false
	}
	if strings.HasPrefix(rest, `"`) {
		return true
	}
	idx := strings.LastIndex(rest, ` "`)
	return idx >= 0 && strings.HasSuffix(rest, `"`)
}

// verifyTrickySectionHeaders cross-checks the ---/+++/rename/copy headers of
// a section that exact-matched a tricky diff --git line. Typechange halves
// leave the /dev/null side unchecked.
func verifyTrickySectionHeaders(sec diffSection, e *statusEntry) error {
	wantOld, wantNew := e.Path, e.Path
	if e.Code == 'R' || e.Code == 'C' {
		wantOld, wantNew = e.OldPath, e.Path
	}
	if sec.deletedFileMode && sec.newFileMode {
		return errors.New("combined deleted and new file mode headers")
	}
	if sec.hasRename && (sec.renameFrom != wantOld || sec.renameTo != wantNew) {
		return fmt.Errorf("rename headers do not match %q -> %q", wantOld, wantNew)
	}
	if sec.hasCopy && (sec.copyFrom != wantOld || sec.copyTo != wantNew) {
		return fmt.Errorf("copy headers do not match %q -> %q", wantOld, wantNew)
	}
	if sec.minusSet && !sec.minusDevNull && sec.minusPath != wantOld {
		return fmt.Errorf("old header %q does not match %q", sec.minusPath, wantOld)
	}
	if sec.plusSet && !sec.plusDevNull && sec.plusPath != wantNew {
		return fmt.Errorf("new header %q does not match %q", sec.plusPath, wantNew)
	}
	return nil
}

func (sec diffSection) candidatePath() string {
	if sec.copyTo != "" {
		return sec.copyTo
	}
	if sec.renameTo != "" {
		return sec.renameTo
	}
	if sec.plusSet {
		if sec.plusDevNull {
			if sec.minusSet && !sec.minusDevNull {
				return sec.minusPath
			}
			if sec.diffPathsOK {
				return sec.diffNew
			}
			return ""
		}
		return sec.plusPath
	}
	if sec.minusSet && !sec.minusDevNull {
		return sec.minusPath
	}
	if sec.diffPathsOK {
		return sec.diffNew
	}
	return ""
}

func verifySection(sec diffSection, e *statusEntry) error {
	code := effectiveStatusCode(sec, e)
	if err := verifySectionPaths(sec, e); err != nil {
		return err
	}
	if sec.deletedFileMode && sec.newFileMode {
		return errors.New("combined deleted and new file mode headers")
	}
	if err := verifyStatusHeaders(sec, code, e); err != nil {
		return err
	}
	if err := verifyMinusHeader(sec, code, e); err != nil {
		return err
	}
	if err := verifyPlusHeader(sec, code, e); err != nil {
		return err
	}
	return verifySectionConsistency(sec, code, e)
}

// effectiveStatusCode maps each half of a split typechange to the plain
// status code it represents (a delete half acts as 'D', a new half as 'A').
func effectiveStatusCode(sec diffSection, e *statusEntry) byte {
	switch {
	case e.Code == 'T' && sec.deletedFileMode:
		return 'D'
	case e.Code == 'T' && sec.newFileMode:
		return 'A'
	default:
		return e.Code
	}
}

func statusPaths(e *statusEntry) (wantOld, wantNew string) {
	if e.Code == 'R' || e.Code == 'C' {
		return e.OldPath, e.Path
	}
	return e.Path, e.Path
}

// verifySectionPaths cross-checks the parsed diff --git paths against the
// name-status entry; tricky lines are exempt because they cannot be split
// unambiguously (the per-line headers below are checked instead).
func verifySectionPaths(sec diffSection, e *statusEntry) error {
	if !sec.diffPathsOK && !isTrickyEntry(e) {
		return fmt.Errorf("unparseable diff --git line %q", sec.diffLine)
	}
	wantOld, wantNew := statusPaths(e)
	if !isTrickyEntry(e) && (sec.diffOld != wantOld || sec.diffNew != wantNew) {
		return fmt.Errorf("diff --git paths %q -> %q do not match name-status (%q -> %q)", sec.diffOld, sec.diffNew, wantOld, wantNew)
	}
	return nil
}

// verifyStatusHeaders checks the rename/copy/add/delete header rules that
// follow from the status code.
func verifyStatusHeaders(sec diffSection, code byte, e *statusEntry) error {
	switch code {
	case 'R':
		if !sec.hasRename || sec.hasCopy || sec.renameFrom != e.OldPath || sec.renameTo != e.Path {
			return fmt.Errorf("rename headers do not match %q -> %q", e.OldPath, e.Path)
		}
	case 'C':
		if !sec.hasCopy || sec.hasRename || sec.copyFrom != e.OldPath || sec.copyTo != e.Path {
			return fmt.Errorf("copy headers do not match %q -> %q", e.OldPath, e.Path)
		}
	case 'A':
		if sec.hasRename || sec.hasCopy || (!sec.newFileMode && !sec.minusDevNull) {
			return errors.New("added file header mismatch")
		}
	case 'D':
		if sec.hasRename || sec.hasCopy || (!sec.deletedFileMode && !sec.plusDevNull) {
			return errors.New("deleted file header mismatch")
		}
	case 'M', 'T':
		if sec.hasRename || sec.hasCopy {
			return errors.New("unexpected rename/copy header on modified file")
		}
	}
	return nil
}

func verifyMinusHeader(sec diffSection, code byte, e *statusEntry) error {
	if !sec.minusSet {
		return nil
	}
	switch code {
	case 'A':
		if !sec.minusDevNull {
			return errors.New("added file must have /dev/null old header")
		}
	case 'D', 'M', 'T':
		if sec.minusDevNull || sec.minusPath != e.Path {
			return fmt.Errorf("old header %q does not match %q", sec.minusPath, e.Path)
		}
	case 'R', 'C':
		if sec.minusDevNull || sec.minusPath != e.OldPath {
			return fmt.Errorf("old header %q does not match %q", sec.minusPath, e.OldPath)
		}
	}
	return nil
}

func verifyPlusHeader(sec diffSection, code byte, e *statusEntry) error {
	if !sec.plusSet {
		return nil
	}
	switch code {
	case 'D':
		if !sec.plusDevNull {
			return errors.New("deleted file must have /dev/null new header")
		}
	case 'A', 'M', 'T':
		if sec.plusDevNull || sec.plusPath != e.Path {
			return fmt.Errorf("new header %q does not match %q", sec.plusPath, e.Path)
		}
	case 'R', 'C':
		if sec.plusDevNull || sec.plusPath != e.Path {
			return fmt.Errorf("new header %q does not match %q", sec.plusPath, e.Path)
		}
	}
	return nil
}

// verifySectionConsistency rejects hunks without headers, hunks in binary
// diffs, and added lines in a typechange's delete half.
func verifySectionConsistency(sec diffSection, code byte, e *statusEntry) error {
	if len(sec.hunks) > 0 && (!sec.minusSet || !sec.plusSet) {
		return errors.New("hunks without ---/+++ headers")
	}
	if sec.isBinary && len(sec.hunks) > 0 {
		return errors.New("binary diff contains hunks")
	}
	if code == 'D' && e.Code == 'T' && len(sec.hunks) > 0 {
		// The delete half of a typechange must not carry added lines.
		return errors.New("typechange delete half contains added lines")
	}
	return nil
}

func fetchFileHunks(ctx context.Context, gitRoot, mergeBase string, e statusEntry) ([]LineRange, bool, bool, error) {
	paths := []string{e.Path}
	if (e.Code == 'R' || e.Code == 'C') && e.OldPath != "" && e.OldPath != e.Path {
		paths = []string{e.OldPath, e.Path}
	}
	args := []string{"--literal-pathspecs", "diff", "-U0", "-M", "--no-color", "--no-ext-diff", "--no-textconv",
		"--src-prefix=a/", "--dst-prefix=b/", mergeBase, "--"}
	args = append(args, paths...)
	out, err := runGit(ctx, gitRoot, args...)
	if err != nil {
		return nil, false, false, fmt.Errorf("git diff for %q failed: %w", e.Path, err)
	}
	sections, err := parseUnifiedDiff(out)
	if err != nil {
		return nil, false, false, fmt.Errorf("parse git diff for %q: %w", e.Path, err)
	}
	if len(sections) == 0 {
		return nil, false, false, nil
	}
	if e.Code == 'T' {
		// A typechange splits into a delete-half and a new-half section;
		// only the new (non-deleted) half carries the current content.
		hunks, isBinary, err := typechangeFileHunks(e, sections)
		return hunks, isBinary, true, err
	}
	if len(sections) > 1 {
		return nil, false, false, fmt.Errorf("git diff for %q produced %d file sections", e.Path, len(sections))
	}
	return sections[0].hunks, sections[0].isBinary, true, nil
}

// typechangeFileHunks verifies the delete/new halves of a typechange section
// pair and collects only the new half's hunks.
func typechangeFileHunks(e statusEntry, sections []diffSection) ([]LineRange, bool, error) {
	if len(sections) > 2 {
		return nil, false, fmt.Errorf("git diff for %q produced %d file sections", e.Path, len(sections))
	}
	states := map[string]*sectionState{}
	var hunks []LineRange
	isBinary := false
	for _, sec := range sections {
		if err := verifySection(sec, &e); err != nil {
			return nil, false, fmt.Errorf("git diff for %q: %w", e.Path, err)
		}
		kind, err := trackSectionState(states, &e, sec)
		if err != nil {
			return nil, false, fmt.Errorf("git diff for %q: %w", e.Path, err)
		}
		if kind == 'd' {
			if len(sec.hunks) > 0 {
				return nil, false, fmt.Errorf("git diff for %q: typechange delete half contains added lines", e.Path)
			}
			continue
		}
		hunks = append(hunks, sec.hunks...)
		if sec.isBinary {
			isBinary = true
		}
	}
	return hunks, isBinary, nil
}

// Matches reports whether a finding at line in file should be reported.
// Deleted files never match. New/untracked files and cross-directory renames
// match every line. wholeFiles broadens matching to every line of any
// non-deleted changed file (including pure same-directory renames and
// deletion-only edits).
func (s *Set) Matches(file string, line int, wholeFiles bool) bool {
	if s == nil {
		return false
	}
	p := normalizeRel(file)
	fc := s.Files[p]
	if fc == nil || fc.IsDeleted {
		return false
	}
	if fc.IsNewFile {
		return true
	}
	if fc.DirChanged() {
		return true
	}
	for _, h := range fc.Hunks {
		if line >= h.Start && line <= h.End {
			return true
		}
	}
	return wholeFiles
}

// GoFiles returns repo-relative paths of non-deleted changed .go files.
func (s *Set) GoFiles() []string {
	var out []string
	for p, fc := range s.Files {
		if fc != nil && fc.IsDeleted {
			continue
		}
		if strings.HasSuffix(p, ".go") {
			out = append(out, p)
		}
	}
	return out
}

// EvalSymlinks resolves symlinks in the longest existing prefix of path and
// returns an absolute clean path.
func EvalSymlinks(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return filepath.Clean(path)
	}
	var tail []string
	cur := abs
	for {
		if _, statErr := os.Lstat(cur); statErr == nil {
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		tail = append([]string{filepath.Base(cur)}, tail...)
		cur = parent
	}
	if resolved, err := filepath.EvalSymlinks(cur); err == nil {
		cur = resolved
	}
	for _, part := range tail {
		cur = filepath.Join(cur, part)
	}
	return filepath.Clean(cur)
}

// NormalizeToRepo converts a path (absolute, repo-relative, or relative to
// cwd) into a slash-separated repo-relative path whenever it lies under root.
func NormalizeToRepo(repoRoot, cwd, p string) string {
	if p == "" {
		return ""
	}
	root := EvalSymlinks(repoRoot)
	p = strings.TrimPrefix(p, "./")
	slash := func(s string) string { return filepath.ToSlash(filepath.Clean(s)) }
	if filepath.IsAbs(p) {
		canon := EvalSymlinks(p)
		if rel, err := filepath.Rel(root, canon); err == nil && inside(rel) {
			return slash(rel)
		}
		return slash(canon)
	}
	cwdCanon := EvalSymlinks(cwd)
	// 1. Existing file relative to cwd (golangci-lint inside module dir).
	candidate := filepath.Join(cwdCanon, p)
	if _, err := os.Stat(candidate); err == nil {
		if rel, err := filepath.Rel(root, EvalSymlinks(candidate)); err == nil && inside(rel) {
			return slash(rel)
		}
	}
	// 2. Existing file relative to repo root.
	rootCandidate := filepath.Join(root, p)
	if _, err := os.Stat(rootCandidate); err == nil {
		if rel, err := filepath.Rel(root, EvalSymlinks(rootCandidate)); err == nil && inside(rel) {
			return slash(rel)
		}
	}
	// 3. Non-existent path: prefer explicit repo-relative forms.
	clean := slash(p)
	if relCwd, err := filepath.Rel(root, cwdCanon); err == nil && inside(relCwd) && relCwd != "." {
		prefix := slash(relCwd) + "/"
		if strings.HasPrefix(clean, prefix) {
			return clean
		}
		return slash(filepath.Join(relCwd, clean))
	}
	return clean
}

func inside(rel string) bool {
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// NormalizeFindingPath maps a tool-reported path to a repo-relative path,
// also resolving paths reported relative to the directory of a config file
// outside the repository.
func NormalizeFindingPath(repoRoot, cwd, configDir, raw string) string {
	repo := NormalizeToRepo(repoRoot, cwd, raw)
	if configDir == "" || raw == "" || filepath.IsAbs(raw) {
		return repo
	}
	root := EvalSymlinks(repoRoot)
	if fi, err := os.Stat(filepath.Join(root, filepath.FromSlash(repo))); err == nil && !fi.IsDir() {
		return repo
	}
	joined := filepath.Join(configDir, filepath.FromSlash(raw))
	if fi, err := os.Stat(joined); err != nil || fi.IsDir() {
		return repo
	}
	rel, err := filepath.Rel(root, EvalSymlinks(joined))
	if err != nil || !inside(rel) {
		return repo
	}
	return filepath.ToSlash(filepath.Clean(rel))
}

func normalizeRel(p string) string {
	p = filepath.ToSlash(p)
	p = strings.TrimPrefix(p, "./")
	return strings.TrimPrefix(filepath.Clean(p), "./")
}

var (
	hunkRe    = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)
	modeRe    = regexp.MustCompile(`^[0-7]{6}$`)
	percentRe = regexp.MustCompile(`^[0-9]+%$`)
	indexRe   = regexp.MustCompile(`^[0-9a-f]+\.\.[0-9a-f]+(?: [0-7]{6})?$`)
)

// parseUnifiedDiff strictly parses machine-readable `git diff -U0 -M
// --src-prefix=a/ --dst-prefix=b/` output into file sections.
func parseUnifiedDiff(data string) ([]diffSection, error) {
	if data == "" {
		return nil, nil
	}
	lines := strings.Split(strings.TrimSuffix(data, "\n"), "\n")
	var sections []diffSection
	var cur *diffSection
	inBinaryPatch := false
	for i := 0; i < len(lines); {
		line := lines[i]
		if inBinaryPatch && !strings.HasPrefix(line, "diff --git ") {
			i++
			continue
		}
		inBinaryPatch = false
		if strings.Contains(line, "\x1b[") {
			return nil, fmt.Errorf("ANSI escape in diff header: %q", line)
		}
		if strings.HasPrefix(line, "diff --git ") {
			if cur != nil {
				sections = append(sections, *cur)
			}
			cur = newDiffSection(line)
			i++
			continue
		}
		if cur == nil {
			return nil, fmt.Errorf("diff header line before any file section: %q", line)
		}
		if strings.HasPrefix(line, "@@") {
			next, err := parseHunk(lines, i, cur)
			if err != nil {
				return nil, err
			}
			i = next
			continue
		}
		binaryPatch, err := parseHeaderLine(line, cur)
		if err != nil {
			return nil, err
		}
		inBinaryPatch = binaryPatch
		i++
	}
	if cur != nil {
		sections = append(sections, *cur)
	}
	return sections, nil
}

func newDiffSection(diffLine string) *diffSection {
	cur := &diffSection{diffLine: diffLine, rawHeaders: []string{diffLine}}
	if oldP, newP, ok := ParseDiffGitPaths(diffLine); ok {
		cur.diffOld, cur.diffNew, cur.diffPathsOK = oldP, newP, true
	}
	return cur
}

// parseHunk scans one @@ hunk: header range, counted body lines, and trailing
// "\ No newline" markers, appending the added-line range to cur. It returns
// the index of the first line after the hunk.
func parseHunk(lines []string, i int, cur *diffSection) (int, error) {
	m := hunkRe.FindStringSubmatch(lines[i])
	if m == nil {
		return i, fmt.Errorf("malformed hunk header: %q", lines[i])
	}
	oldRem := 1
	if m[2] != "" {
		oldRem, _ = strconv.Atoi(m[2])
	}
	newStart, _ := strconv.Atoi(m[3])
	newRem := 1
	if m[4] != "" {
		newRem, _ = strconv.Atoi(m[4])
	}
	newTotal := newRem
	j, err := scanHunkBody(lines, i+1, oldRem, newRem, cur.diffLine)
	if err != nil {
		return i, err
	}
	for j < len(lines) && strings.HasPrefix(lines[j], `\`) {
		j++
	}
	if newTotal > 0 {
		cur.hunks = append(cur.hunks, LineRange{Start: newStart, End: newStart + newTotal - 1})
	}
	return j, nil
}

// scanHunkBody walks the counted body lines of a hunk (context, deletions,
// additions) and returns the index just past the counted body. "\ No newline"
// markers carry no count.
func scanHunkBody(lines []string, j, oldRem, newRem int, diffLine string) (int, error) {
	for oldRem > 0 || newRem > 0 {
		if j >= len(lines) {
			return j, fmt.Errorf("truncated hunk in %q", diffLine)
		}
		body := lines[j]
		if strings.HasPrefix(body, `\`) {
			j++
			continue
		}
		if body == "" {
			return j, fmt.Errorf("invalid empty hunk body line in %q", diffLine)
		}
		var err error
		switch body[0] {
		case ' ':
			err = hunkCountError(oldRem > 0 && newRem > 0, "context", diffLine)
			oldRem--
			newRem--
		case '-':
			err = hunkCountError(oldRem > 0, "deletion", diffLine)
			oldRem--
		case '+':
			err = hunkCountError(newRem > 0, "addition", diffLine)
			newRem--
		default:
			return j, fmt.Errorf("unexpected hunk body line %q in %q", body, diffLine)
		}
		if err != nil {
			return j, err
		}
		j++
	}
	return j, nil
}

func hunkCountError(ok bool, what, diffLine string) error {
	if ok {
		return nil
	}
	return fmt.Errorf("unexpected %s line in hunk for %q", what, diffLine)
}

// parseHeaderLine parses one non-hunk diff header line into cur and reports
// whether it opens a GIT binary patch body.
func parseHeaderLine(line string, cur *diffSection) (binaryPatch bool, err error) {
	cur.rawHeaders = append(cur.rawHeaders, line)
	switch {
	case strings.HasPrefix(line, "old mode "), strings.HasPrefix(line, "new mode "),
		strings.HasPrefix(line, "deleted file mode "), strings.HasPrefix(line, "new file mode "),
		strings.HasPrefix(line, "similarity index "), strings.HasPrefix(line, "dissimilarity index "),
		strings.HasPrefix(line, "index "):
		return false, parseMetaHeader(line, cur)
	case strings.HasPrefix(line, "rename from "), strings.HasPrefix(line, "rename to "),
		strings.HasPrefix(line, "copy from "), strings.HasPrefix(line, "copy to "),
		strings.HasPrefix(line, "--- "), strings.HasPrefix(line, "+++ "),
		strings.HasPrefix(line, "Binary files "), line == "GIT binary patch":
		return parsePathHeader(line, cur)
	default:
		return false, fmt.Errorf("unrecognized diff header line: %q", line)
	}
}

// parseMetaHeader validates the path-less metadata headers: file modes,
// similarity percentages, and index lines. New/deleted file modes are
// recorded on the section.
func parseMetaHeader(line string, cur *diffSection) error {
	switch {
	case strings.HasPrefix(line, "old mode "):
		return validateModeHeader(line, "old mode ")
	case strings.HasPrefix(line, "new mode "):
		return validateModeHeader(line, "new mode ")
	case strings.HasPrefix(line, "deleted file mode "):
		if err := validateModeHeader(line, "deleted file mode "); err != nil {
			return err
		}
		cur.deletedFileMode = true
		return nil
	case strings.HasPrefix(line, "new file mode "):
		if err := validateModeHeader(line, "new file mode "); err != nil {
			return err
		}
		cur.newFileMode = true
		return nil
	case strings.HasPrefix(line, "similarity index "):
		if !percentRe.MatchString(strings.TrimPrefix(line, "similarity index ")) {
			return fmt.Errorf("malformed similarity header: %q", line)
		}
		return nil
	case strings.HasPrefix(line, "dissimilarity index "):
		if !percentRe.MatchString(strings.TrimPrefix(line, "dissimilarity index ")) {
			return fmt.Errorf("malformed dissimilarity header: %q", line)
		}
		return nil
	default:
		if !indexRe.MatchString(strings.TrimPrefix(line, "index ")) {
			return fmt.Errorf("malformed index header: %q", line)
		}
		return nil
	}
}

func validateModeHeader(line, prefix string) error {
	if !modeRe.MatchString(strings.TrimPrefix(line, prefix)) {
		return fmt.Errorf("malformed mode header: %q", line)
	}
	return nil
}

// parsePathHeader parses path-carrying headers (rename/copy, ---/+++,
// binary) into cur. It returns true for a "GIT binary patch" line, whose
// body lines are skipped until the next file section.
func parsePathHeader(line string, cur *diffSection) (binaryPatch bool, err error) {
	switch {
	case strings.HasPrefix(line, "rename from "):
		p, err := parsePathValue(strings.TrimPrefix(line, "rename from "))
		if err != nil {
			return false, fmt.Errorf("malformed rename header: %w", err)
		}
		cur.renameFrom, cur.hasRename = p, true
	case strings.HasPrefix(line, "rename to "):
		p, err := parsePathValue(strings.TrimPrefix(line, "rename to "))
		if err != nil {
			return false, fmt.Errorf("malformed rename header: %w", err)
		}
		cur.renameTo, cur.hasRename = p, true
	case strings.HasPrefix(line, "copy from "):
		p, err := parsePathValue(strings.TrimPrefix(line, "copy from "))
		if err != nil {
			return false, fmt.Errorf("malformed copy header: %w", err)
		}
		cur.copyFrom, cur.hasCopy = p, true
	case strings.HasPrefix(line, "copy to "):
		p, err := parsePathValue(strings.TrimPrefix(line, "copy to "))
		if err != nil {
			return false, fmt.Errorf("malformed copy header: %w", err)
		}
		cur.copyTo, cur.hasCopy = p, true
	case strings.HasPrefix(line, "--- "):
		p, devNull, err := parseFileHeaderStrict(strings.TrimPrefix(line, "--- "), "a/")
		if err != nil {
			return false, fmt.Errorf("malformed old file header: %w", err)
		}
		cur.minusSet, cur.minusDevNull, cur.minusPath = true, devNull, p
	case strings.HasPrefix(line, "+++ "):
		p, devNull, err := parseFileHeaderStrict(strings.TrimPrefix(line, "+++ "), "b/")
		if err != nil {
			return false, fmt.Errorf("malformed new file header: %w", err)
		}
		cur.plusSet, cur.plusDevNull, cur.plusPath = true, devNull, p
	case strings.HasPrefix(line, "Binary files ") && strings.HasSuffix(line, " differ") && strings.Contains(line, " and "):
		cur.isBinary = true
	case line == "GIT binary patch":
		cur.isBinary = true
		return true, nil
	default:
		// Includes malformed "Binary files ..." headers: the strict parser
		// must fail closed, never treat them as a binary patch body.
		return false, fmt.Errorf("unrecognized diff header line: %q", line)
	}
	return false, nil
}

func parseFileHeaderStrict(value, wantPrefix string) (string, bool, error) {
	if value == "" {
		return "", false, errors.New("empty file header")
	}
	var raw string
	if strings.HasPrefix(value, `"`) {
		first, rest, ok := cutQuoted(value)
		if !ok {
			return "", false, fmt.Errorf("unterminated quoted path %q", value)
		}
		if rest != "" && rest != "\t" {
			return "", false, fmt.Errorf("trailing data after quoted path %q", value)
		}
		u, err := strconv.Unquote(first)
		if err != nil {
			return "", false, fmt.Errorf("invalid quoted path %q: %w", value, err)
		}
		raw = u
	} else {
		// Git appends a tab after unquoted names containing spaces.
		raw = strings.TrimSuffix(value, "\t")
		if strings.Contains(raw, "\t") {
			return "", false, fmt.Errorf("unexpected tab in unquoted path %q", value)
		}
	}
	if raw == "/dev/null" {
		return "", true, nil
	}
	if !strings.HasPrefix(raw, wantPrefix) {
		return "", false, fmt.Errorf("unexpected path prefix in %q (want %q)", value, wantPrefix)
	}
	p := normalizeRel(strings.TrimPrefix(raw, wantPrefix))
	if p == "" || p == "." {
		return "", false, fmt.Errorf("empty path in %q", value)
	}
	return p, false, nil
}

func parsePathValue(value string) (string, error) {
	if value == "" {
		return "", errors.New("empty path")
	}
	if strings.HasPrefix(value, `"`) {
		first, rest, ok := cutQuoted(value)
		if !ok {
			return "", fmt.Errorf("unterminated quoted path %q", value)
		}
		if rest != "" && rest != "\t" {
			return "", fmt.Errorf("trailing data after quoted path %q", value)
		}
		u, err := strconv.Unquote(first)
		if err != nil {
			return "", fmt.Errorf("invalid quoted path %q: %w", value, err)
		}
		p := normalizeRel(u)
		if p == "" || p == "." {
			return "", fmt.Errorf("invalid path %q", value)
		}
		return p, nil
	}
	p := normalizeRel(value)
	if p == "" || p == "." {
		return "", fmt.Errorf("invalid path %q", value)
	}
	return p, nil
}

// DecodeGitPath unquotes a git C-quoted path (including octal escapes).
func DecodeGitPath(s string) string {
	if strings.HasPrefix(s, `"`) {
		if first, rest, ok := cutQuoted(s); ok && (rest == "" || rest == "\t") {
			if u, err := strconv.Unquote(first); err == nil {
				return u
			}
		}
		if u, err := strconv.Unquote(s); err == nil {
			return u
		}
	}
	return s
}

// CleanGitPath strips a/ or b/ diff prefixes and "./" bookkeeping.
func CleanGitPath(p string) string {
	if p == "/dev/null" {
		return p
	}
	if strings.HasPrefix(p, "a/") || strings.HasPrefix(p, "b/") {
		if len(p) > 2 {
			p = p[2:]
		}
	}
	return strings.TrimPrefix(filepath.ToSlash(p), "./")
}

// ParseFileHeader extracts the path from a "--- "/"+++ " diff header value.
// devNull is true for /dev/null.
func ParseFileHeader(value string) (path string, devNull bool) {
	if u, devNull, quoted := unquoteFileHeader(value); quoted {
		return u, devNull
	}
	p := DecodeGitPath(strings.TrimSuffix(value, "\t"))
	if p == "/dev/null" {
		return "", true
	}
	return CleanGitPath(p), false
}

// unquoteFileHeader resolves a C-quoted header value; quoted is false when
// the value is not a well-formed quoted path.
func unquoteFileHeader(value string) (path string, devNull, quoted bool) {
	if !strings.HasPrefix(value, `"`) {
		return "", false, false
	}
	first, rest, ok := cutQuoted(value)
	if !ok || (rest != "" && rest != "\t") {
		return "", false, false
	}
	u, err := strconv.Unquote(first)
	if err != nil {
		return "", false, false
	}
	if u == "/dev/null" {
		return "", true, true
	}
	return CleanGitPath(u), false, true
}

// ParseDiffGitPaths extracts the old and new paths from a "diff --git" line,
// handling both unquoted and C-quoted path forms.
func ParseDiffGitPaths(line string) (oldPath, newPath string, ok bool) {
	rest := strings.TrimPrefix(line, "diff --git ")
	if strings.HasPrefix(rest, `"`) {
		first, rem, found := cutQuoted(rest)
		if !found {
			return "", "", false
		}
		rem = strings.TrimLeft(rem, " ")
		var second string
		if strings.HasPrefix(rem, `"`) {
			var rem2 string
			second, rem2, found = cutQuoted(rem)
			if !found || rem2 != "" {
				return "", "", false
			}
		} else {
			second = rem
		}
		oldPath = CleanGitPath(DecodeGitPath(first))
		newPath = CleanGitPath(DecodeGitPath(second))
		return oldPath, newPath, newPath != ""
	}
	if idx := strings.LastIndex(rest, ` "`); idx >= 0 && strings.HasSuffix(rest, `"`) {
		oldRaw := rest[:idx]
		newRaw := rest[idx+1:]
		if _, _, ok := cutQuoted(newRaw); ok {
			return CleanGitPath(DecodeGitPath(oldRaw)), CleanGitPath(DecodeGitPath(newRaw)), true
		}
	}
	idx := strings.LastIndex(rest, " b/")
	if idx < 0 {
		return "", "", false
	}
	oldRaw := rest[:idx]
	newRaw := rest[idx+1:]
	oldPath = CleanGitPath(DecodeGitPath(oldRaw))
	newPath = CleanGitPath(DecodeGitPath(newRaw))
	return oldPath, newPath, newPath != ""
}

func cutQuoted(s string) (first, rest string, ok bool) {
	for i := 1; i < len(s); i++ {
		if s[i] == '\\' {
			i++
			continue
		}
		if s[i] == '"' {
			return s[:i+1], strings.TrimLeft(s[i+1:], " "), true
		}
	}
	return s, "", false
}

// NewReadOnlyGitCmd builds the single source of truth for read-only git
// execution: machine-readable output pinned by the six -c overrides, no
// index refresh or lock (GIT_OPTIONAL_LOCKS=0), and a process group that is
// killed as a whole on cancellation.
func NewReadOnlyGitCmd(ctx context.Context, dir string, args ...string) *exec.Cmd {
	full := append([]string{
		"-c", "color.ui=false",
		"-c", "core.quotePath=false",
		"-c", "diff.autoRefreshIndex=false",
		"-c", "diff.noprefix=false",
		"-c", "diff.mnemonicPrefix=false",
		"-c", "diff.relative=false",
		"-C", dir,
	}, args...)
	cmd := exec.CommandContext(ctx, "git", full...)
	env := os.Environ()
	filtered := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if strings.HasPrefix(kv, "GIT_OPTIONAL_LOCKS=") {
			continue
		}
		filtered = append(filtered, kv)
	}
	cmd.Env = append(filtered, "GIT_OPTIONAL_LOCKS=0")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		return err
	}
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := NewReadOnlyGitCmd(ctx, dir, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return stdout.String(), fmt.Errorf("git %s: %s", strings.Join(args, " "), msg)
	}
	return stdout.String(), nil
}
