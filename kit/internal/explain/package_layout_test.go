package explain

import (
	"strings"
	"testing"
)

func TestExplainARCH004PackageLayout(t *testing.T) {
	t.Parallel()

	want := []string{
		"ARCH004:unlisted-package",
		"[ARCH004]",
		"unlisted-package",
		"package_layout",
		"package_layout.enabled",
		"package_layout.severity",
		"package_layout.ignore_tests",
		"package_layout.allowed_packages",
		"package_layout.reason",
		"exclude_generated",
		"exclude_tests",
		"exclude_paths",
		"MatchAny",
		"diff",
		"move into an unlisted",
		"pre-existing unlisted",
	}

	for _, format := range []string{"text", "json", "markdown"} {
		out, err := Explain("ARCH004", format)
		if err != nil {
			t.Fatalf("Explain(ARCH004, %q) failed: %v", format, err)
		}
		for _, sub := range want {
			if !strings.Contains(out, sub) {
				t.Errorf("Explain(ARCH004, %q) missing %q", format, sub)
			}
		}
	}
}
