// Package slug normalizes identifiers for URLs.
package slug

import "strings"

// Normalize lowercases and underscores a display name.
func Normalize(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	return strings.ReplaceAll(s, " ", "-")
}
