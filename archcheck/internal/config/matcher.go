package config

import (
	"fmt"
	"path"
	"strings"
)

// Match reports whether target matches pattern.
//
// Patterns are slash-separated glob patterns:
//   - "**" matches zero or more whole path segments;
//   - "*", "?" and "[...]" match within a single segment (path.Match syntax);
//   - a pattern with no glob metacharacters matches itself exactly, or acts as
//     a segment-aligned prefix (database/sql matches database/sql/driver, but
//     not database/sqlite).
//
// Both package import paths (example.com/app/internal/domain) and slash-
// normalized file paths are supported.
func Match(pattern, target string) bool {
	pattern = normalizePattern(pattern)
	target = normalizePath(target)
	if pattern == "" || target == "" {
		return false
	}

	if !hasGlob(pattern) {
		return target == pattern || strings.HasPrefix(target, pattern+"/")
	}

	return matchSegments(split(pattern), split(target))
}

// ValidatePattern reports a malformed glob pattern.
func ValidatePattern(pattern string) error {
	pattern = normalizePattern(pattern)
	if pattern == "" {
		return fmt.Errorf("empty pattern")
	}
	for _, seg := range split(pattern) {
		if seg == "**" {
			continue
		}
		if _, err := path.Match(seg, seg); err != nil {
			return fmt.Errorf("invalid pattern %q: %w", pattern, err)
		}
	}
	return nil
}

func hasGlob(s string) bool {
	return strings.ContainsAny(s, "*?[")
}

func normalizePath(s string) string {
	s = strings.ReplaceAll(s, "\\", "/")
	s = strings.TrimPrefix(s, "./")
	return s
}

func normalizePattern(s string) string {
	s = normalizePath(strings.TrimSpace(s))
	return strings.TrimSuffix(s, "/")
}

func split(s string) []string {
	parts := strings.Split(s, "/")
	out := parts[:0]
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// matchSegments matches pattern segments against target segments, treating
// "**" as zero or more segments. Dynamic programming avoids exponential
// backtracking on patterns such as "**/a/**/b/**".
func matchSegments(p, t []string) bool {
	n, m := len(p), len(t)
	dp := make([][]bool, n+1)
	for i := range dp {
		dp[i] = make([]bool, m+1)
	}
	dp[n][m] = true
	for i := n - 1; i >= 0; i-- {
		if p[i] == "**" {
			for j := m; j >= 0; j-- {
				dp[i][j] = dp[i+1][j] || (j < m && dp[i][j+1])
			}
			continue
		}
		for j := m - 1; j >= 0; j-- {
			dp[i][j] = segmentMatch(p[i], t[j]) && dp[i+1][j+1]
		}
	}
	return dp[0][0]
}

func segmentMatch(pattern, segment string) bool {
	ok, err := path.Match(pattern, segment)
	if err != nil {
		return pattern == segment
	}
	return ok
}
