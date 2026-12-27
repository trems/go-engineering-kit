package upgrade

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/trems/go-engineering-kit/kit/internal/diff"
)

// maxDiffBytes keeps output bounded if a local file is pathologically large.
const maxDiffBytes = 64 << 10

// unifiedDiff returns a unified diff (3 lines of context) between oldContent
// and newContent, labeled "--- oldLabel" and "+++ newLabel". It delegates the
// line matching to read-only `git diff --no-index`; equal inputs yield "".
func unifiedDiff(ctx context.Context, oldLabel, newLabel string, oldContent, newContent []byte) (string, error) {
	if string(oldContent) == string(newContent) {
		return "", nil
	}
	dir, err := os.MkdirTemp("", "gek-upgrade-diff-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(dir) }()

	oldPath := filepath.Join(dir, "old")
	newPath := filepath.Join(dir, "new")
	if err := os.WriteFile(oldPath, oldContent, 0o600); err != nil {
		return "", err
	}
	if err := os.WriteFile(newPath, newContent, 0o600); err != nil {
		return "", err
	}

	stdout, exitCode, started, err := runGitDiff(ctx, dir, oldPath, newPath)
	if err != nil {
		return "", err
	}
	if !started {
		// No git binary: fall back to a plain whole-file replacement diff.
		return fullReplaceDiff(oldLabel, newLabel, oldContent, newContent), nil
	}
	if exitCode != 1 {
		return "", nil
	}
	return rewriteDiffHeaders(stdout, oldLabel, newLabel), nil
}

// runGitDiff runs read-only git diff --no-index. started is false only when
// git could not be exec'd at all; exitCode 0 means identical, 1 differs.
func runGitDiff(ctx context.Context, dir, oldPath, newPath string) (stdout string, exitCode int, started bool, err error) {
	// Pin EOL conversion off: core.autocrlf and global attributes
	// (* text=auto) otherwise strip CR from CRLF local lines in the diff output.
	cmd := diff.NewReadOnlyGitCmd(ctx, dir,
		"-c", "core.autocrlf=false", "-c", "core.safecrlf=false",
		"-c", "core.attributesFile="+os.DevNull,
		"--no-pager", "diff", "--no-index", "-u",
		"--no-color", "--no-ext-diff", "--no-textconv", "--", oldPath, newPath)
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	runErr := cmd.Run()
	if runErr == nil {
		return out.String(), 0, true, nil
	}
	var exitErr *exec.ExitError
	if !errors.As(runErr, &exitErr) {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", 0, true, ctxErr
		}
		return "", 0, false, nil
	}
	if exitErr.ExitCode() == 1 {
		return out.String(), 1, true, nil
	}
	msg := strings.TrimSpace(errBuf.String())
	if msg == "" {
		msg = strings.TrimSpace(out.String())
	}
	if msg == "" {
		msg = runErr.Error()
	}
	return "", exitErr.ExitCode(), true, fmt.Errorf("git diff --no-index failed: %w: %s", runErr, msg)
}

// rewriteDiffHeaders strips git's temp-path headers and keeps the hunks under
// clean a/<label> and b/<label> lines.
func rewriteDiffHeaders(raw, oldLabel, newLabel string) string {
	lines := strings.SplitAfter(raw, "\n")
	start := -1
	binary := false
	for i, l := range lines {
		if strings.HasPrefix(l, "Binary files ") && strings.HasSuffix(strings.TrimSpace(l), " differ") {
			binary = true
		}
		if start < 0 && i < len(lines)-1 && strings.HasPrefix(l, "--- ") && strings.HasPrefix(lines[i+1], "+++ ") {
			start = i + 2
		}
	}
	var b strings.Builder
	b.WriteString("--- " + oldLabel + "\n")
	b.WriteString("+++ " + newLabel + "\n")
	if start < 0 {
		if binary {
			b.WriteString("Binary files " + oldLabel + " and " + newLabel + " differ\n")
		}
		return b.String()
	}
	b.WriteString(strings.Join(lines[start:], ""))
	return truncateDiff(b.String())
}

// truncateDiff bounds a diff body at maxDiffBytes and appends an explicit
// truncation notice (24 bytes over the limit), backtracking to a UTF-8 rune
// boundary if no newline fits.
func truncateDiff(out string) string {
	if len(out) <= maxDiffBytes {
		return out
	}
	cut := strings.LastIndexByte(out[:maxDiffBytes], '\n')
	if cut < 0 {
		cut = maxDiffBytes
		for cut > 0 && !utf8.RuneStart(out[cut]) {
			cut--
		}
		return out[:cut] + "\n... diff truncated ...\n"
	}
	return out[:cut+1] + "... diff truncated ...\n"
}

// fullReplaceDiff is the no-git fallback: every old line removed, every new
// line added. It is intentionally not a minimal diff.
func fullReplaceDiff(oldLabel, newLabel string, oldContent, newContent []byte) string {
	var b strings.Builder
	b.WriteString("--- " + oldLabel + "\n")
	b.WriteString("+++ " + newLabel + "\n")
	if bytes.IndexByte(oldContent, 0) >= 0 || bytes.IndexByte(newContent, 0) >= 0 {
		b.WriteString("Binary files " + oldLabel + " and " + newLabel + " differ\n")
		return b.String()
	}
	oldLines := splitKeepNewline(oldContent)
	newLines := splitKeepNewline(newContent)
	fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", startLine(oldLines), len(oldLines), startLine(newLines), len(newLines))
	for _, l := range oldLines {
		b.WriteString("-" + l)
		if !strings.HasSuffix(l, "\n") {
			b.WriteString("\n\\ No newline at end of file\n")
		}
	}
	for _, l := range newLines {
		b.WriteString("+" + l)
		if !strings.HasSuffix(l, "\n") {
			b.WriteString("\n\\ No newline at end of file\n")
		}
	}
	return truncateDiff(b.String())
}

func splitKeepNewline(data []byte) []string {
	if len(data) == 0 {
		return nil
	}
	s := string(data)
	var out []string
	for len(s) > 0 {
		i := strings.IndexByte(s, '\n')
		if i < 0 {
			out = append(out, s)
			break
		}
		out = append(out, s[:i+1])
		s = s[i+1:]
	}
	return out
}

func startLine(lines []string) int {
	if len(lines) == 0 {
		return 0
	}
	return 1
}
