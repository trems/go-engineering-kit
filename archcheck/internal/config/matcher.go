package config

import (
	"fmt"
	"strings"

	"github.com/trems/go-engineering-kit/internal/pathmatch"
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
	return pathmatch.Match(pattern, target)
}

// ValidatePattern reports a malformed glob pattern.
func ValidatePattern(pattern string) error {
	pattern = pathmatch.NormalizePattern(pattern)
	if pattern == "" {
		return fmt.Errorf("empty pattern")
	}
	for _, seg := range split(pattern) {
		if seg == "**" {
			continue
		}
		if err := pathmatch.ValidateSegment(seg); err != nil {
			return fmt.Errorf("invalid pattern %q: %w", pattern, err)
		}
	}
	return nil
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
