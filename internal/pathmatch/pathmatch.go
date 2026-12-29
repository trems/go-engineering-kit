// Package pathmatch implements the shared slash-separated glob matcher used
// by archcheck patterns and the project config's clean_packages ratchet.
// Stdlib only.
package pathmatch

import (
	"path"
	"strings"
)

// HasGlob reports whether s contains any glob metacharacter (*, ? or [).
func HasGlob(s string) bool {
	return strings.ContainsAny(s, "*?[")
}

// ValidateSegment validates one path segment as a glob pattern via
// path.Match and returns the underlying syntax error directly.
func ValidateSegment(seg string) error {
	_, err := path.Match(seg, "")
	return err
}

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
	pattern = NormalizePattern(pattern)
	target = NormalizePath(target)
	if pattern == "" || target == "" {
		return false
	}
	if !HasGlob(pattern) {
		return target == pattern || strings.HasPrefix(target, pattern+"/")
	}
	return matchSegments(split(pattern), split(target))
}

// MatchRelative matches a normalized slash-separated pattern against a
// normalized slash-separated relative path: no trimming, no backslash
// replacement, and no empty path segments (leading/trailing/double slashes
// return false). "**" matches zero or more whole segments; "*", "?" and
// "[...]" match within one segment; a literal pattern matches itself or
// segment-aligned descendants (internal/domain matches internal/domain and
// internal/domain/id.go, never internal/domainish/id.go).
func MatchRelative(pattern, target string) bool {
	if pattern == "" || target == "" {
		return false
	}
	pSegs, ok := splitStrict(pattern)
	if !ok {
		return false
	}
	tSegs, ok := splitStrict(target)
	if !ok {
		return false
	}
	if !HasGlob(pattern) {
		return target == pattern || strings.HasPrefix(target, pattern+"/")
	}
	return matchSegments(pSegs, tSegs)
}

func splitStrict(s string) ([]string, bool) {
	parts := strings.Split(s, "/")
	for _, p := range parts {
		if p == "" {
			return nil, false
		}
	}
	return parts, true
}

// NormalizePath slash-normalizes a target path: backslashes become slashes
// and one leading "./" is stripped.
func NormalizePath(s string) string {
	s = strings.ReplaceAll(s, "\\", "/")
	return strings.TrimPrefix(s, "./")
}

// NormalizePattern normalizes a pattern: TrimSpace, backslash replacement,
// one leading "./" and one trailing "/" stripped.
func NormalizePattern(s string) string {
	return strings.TrimSuffix(NormalizePath(strings.TrimSpace(s)), "/")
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
