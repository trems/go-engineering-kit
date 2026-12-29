package pathmatch

import "testing"

func TestMatchRelativeStrict(t *testing.T) {
	cases := []struct {
		pattern string
		target  string
		want    bool
	}{
		{"internal/domain", "internal/domain", true},
		{"internal/domain", "internal/domain/id.go", true},
		{"internal/domain", "internal/domainish/id.go", false},
		{"internal/domain/**", "internal/domain", true},
		{"internal/domain/**", "internal/domain/a/b.go", true},
		{"internal/**/domain", "internal/domain", true},
		{"internal/**/domain", "internal/x/domain", true},
		{"internal/**/domain", "internal/domain/id.go", false},
		{"internal/*/id.go", "internal/domain/id.go", true},
		{"internal/*/id.go", "internal/a/b/id.go", false},
		{"pkg/file[12].go", "pkg/file2.go", true},
		{"pkg/file[12].go", "pkg/file3.go", false},
		// Strictness: no empty segments, no leading/trailing slashes, no trimming, no backslash rewrite.
		{"internal/domain/*", "/internal/domain/x", false},
		{"internal/domain/*", "internal/domain//x", false},
		{"internal/domain/*", "internal/domain/x/", false},
		{"internal/domain/", "internal/domain/x", false},
		{"internal/domain", "internal\\domain\\x", false},
		{"internal/domain", " internal/domain", false},
		{"", "internal/domain", false},
		{"internal/domain", "", false},
	}
	for _, tc := range cases {
		if got := MatchRelative(tc.pattern, tc.target); got != tc.want {
			t.Errorf("MatchRelative(%q, %q) = %v, want %v", tc.pattern, tc.target, got, tc.want)
		}
	}
}

func TestValidateSegment(t *testing.T) {
	for _, ok := range []string{"domain", "*_gen.go", "file?.go", "file[12].go", "привет мир"} {
		if err := ValidateSegment(ok); err != nil {
			t.Errorf("ValidateSegment(%q) unexpected err: %v", ok, err)
		}
	}
	for _, bad := range []string{"[", "[abc", "[]", "[a-]", `foo\`} {
		if err := ValidateSegment(bad); err == nil {
			t.Errorf("ValidateSegment(%q) expected error", bad)
		}
	}
}
