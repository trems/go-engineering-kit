package upgrade

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

	cmd := exec.CommandContext(ctx, "git", "--no-pager", "diff", "--no-index", "-u",
		"--no-color", "--no-ext-diff", "--no-textconv", "--", oldPath, newPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			// No git binary: fall back to a plain whole-file replacement diff.
			return fullReplaceDiff(oldLabel, newLabel, oldContent, newContent), nil
		}
		// git diff --no-index exits 1 when the files differ.
		if exitErr.ExitCode() != 1 {
			return "", fmt.Errorf("git diff --no-index failed: %w: %s", err, strings.TrimSpace(string(out)))
		}
	}
	return rewriteDiffHeaders(string(out), oldLabel, newLabel), nil
}

// rewriteDiffHeaders strips git's temp-path headers and keeps the hunks under
// clean a/<label> and b/<label> lines.
func rewriteDiffHeaders(raw, oldLabel, newLabel string) string {
	lines := strings.SplitAfter(raw, "\n")
	start := -1
	for i := 0; i < len(lines)-1; i++ {
		if strings.HasPrefix(lines[i], "--- ") && strings.HasPrefix(lines[i+1], "+++ ") {
			start = i + 2
			break
		}
	}
	var b strings.Builder
	b.WriteString("--- " + oldLabel + "\n")
	b.WriteString("+++ " + newLabel + "\n")
	if start < 0 {
		return b.String()
	}
	b.WriteString(strings.Join(lines[start:], ""))
	out := b.String()
	if len(out) > maxDiffBytes {
		cut := strings.LastIndexByte(out[:maxDiffBytes], '\n')
		if cut < 0 {
			cut = maxDiffBytes
		}
		out = out[:cut+1] + "... diff truncated ...\n"
	}
	return out
}

// fullReplaceDiff is the no-git fallback: every old line removed, every new
// line added. It is intentionally not a minimal diff.
func fullReplaceDiff(oldLabel, newLabel string, oldContent, newContent []byte) string {
	var b strings.Builder
	b.WriteString("--- " + oldLabel + "\n")
	b.WriteString("+++ " + newLabel + "\n")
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
	return b.String()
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
