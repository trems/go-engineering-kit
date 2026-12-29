package config

import (
	"strings"
	"testing"
)

func TestArchitectureSummaryParsingAndValidation(t *testing.T) {
	t.Run("valid string", func(t *testing.T) {
		raw := []byte("version: 1\narchitecture_summary: \"transport -> service -> domain; storage implements domain ports\"\n")
		cfg, err := Parse(raw)
		if err != nil {
			t.Fatalf("Parse valid architecture_summary failed: %v", err)
		}
		want := "transport -> service -> domain; storage implements domain ports"
		if cfg.ArchitectureSummary != want {
			t.Fatalf("ArchitectureSummary = %q, want %q", cfg.ArchitectureSummary, want)
		}
	})

	t.Run("omitted stays empty", func(t *testing.T) {
		cfg, err := Parse([]byte("version: 1\n"))
		if err != nil {
			t.Fatalf("Parse without architecture_summary failed: %v", err)
		}
		if cfg.ArchitectureSummary != "" {
			t.Fatalf("ArchitectureSummary = %q, want empty", cfg.ArchitectureSummary)
		}
	})

	t.Run("explicit empty string and null allowed", func(t *testing.T) {
		for _, y := range []string{
			"version: 1\narchitecture_summary: \"\"\n",
			"version: 1\narchitecture_summary: null\n",
			"version: 1\narchitecture_summary:\n",
		} {
			cfg, err := Parse([]byte(y))
			if err != nil {
				t.Fatalf("Parse %q failed: %v", y, err)
			}
			if cfg.ArchitectureSummary != "" {
				t.Fatalf("Parse %q: ArchitectureSummary = %q, want empty", y, cfg.ArchitectureSummary)
			}
		}
	})

	t.Run("invalid types fail closed", func(t *testing.T) {
		cases := []struct {
			name string
			yaml string
		}{
			{"sequence", "version: 1\narchitecture_summary: [a, b]\n"},
			{"mapping", "version: 1\narchitecture_summary: {a: b}\n"},
			{"integer", "version: 1\narchitecture_summary: 123\n"},
			{"float", "version: 1\narchitecture_summary: 1.5\n"},
			{"boolean", "version: 1\narchitecture_summary: true\n"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if _, err := Parse([]byte(tc.yaml)); err == nil {
					t.Fatalf("expected error for invalid architecture_summary (%s), got nil", tc.name)
				}
			})
		}
	})

	t.Run("quoted numeric string allowed", func(t *testing.T) {
		cfg, err := Parse([]byte("version: 1\narchitecture_summary: \"123\"\n"))
		if err != nil {
			t.Fatalf("Parse quoted numeric string failed: %v", err)
		}
		if cfg.ArchitectureSummary != "123" {
			t.Fatalf("ArchitectureSummary = %q, want %q", cfg.ArchitectureSummary, "123")
		}
	})

	t.Run("aliases and anchors", func(t *testing.T) {
		valid := "version: 1\narchitecture_summary: &s \"api -> svc -> domain\"\n"
		if cfg, err := Parse([]byte(valid)); err != nil || cfg.ArchitectureSummary != "api -> svc -> domain" {
			t.Fatalf("anchor string failed: cfg=%+v err=%v", cfg, err)
		}
		// Alias to a string value defined in a boundary reason must succeed.
		validAlias := "version: 1\nboundaries:\n  - name: b1\n    from: [\"**/domain\"]\n    deny_imports: [\"database/sql\"]\n    reason: &r \"layered\"\narchitecture_summary: *r\n"
		if cfg, err := Parse([]byte(validAlias)); err != nil || cfg.ArchitectureSummary != "layered" {
			t.Fatalf("valid string alias failed: cfg=%+v err=%v", cfg, err)
		}
		// Alias to a non-string value must fail closed.
		invalidAlias := "version: &v 1\narchitecture_summary: *v\n"
		if _, err := Parse([]byte(invalidAlias)); err == nil {
			t.Fatal("expected error for non-string alias")
		}
	})

	t.Run("merge keys preserve strict typing", func(t *testing.T) {
		invalidMerge := "version: 1\n<<: {architecture_summary: 123}\n"
		if _, err := Parse([]byte(invalidMerge)); err == nil {
			t.Fatal("expected error for non-string architecture_summary via merge key")
		}
		// Valid string via merge key is allowed.
		validMerge := "version: 1\n<<: {architecture_summary: \"a -> b\"}\n"
		if cfg, err := Parse([]byte(validMerge)); err != nil || cfg.ArchitectureSummary != "a -> b" {
			t.Fatalf("valid merge failed: cfg=%+v err=%v", cfg, err)
		}
		// Direct invalid overrides valid merge -> fail closed.
		overrideBad := "version: 1\n<<: {architecture_summary: \"a -> b\"}\narchitecture_summary: 123\n"
		if _, err := Parse([]byte(overrideBad)); err == nil {
			t.Fatal("expected error when direct invalid value overrides valid merge")
		}
		// Direct valid overrides invalid merge -> allowed.
		overrideGood := "version: 1\n<<: {architecture_summary: 123}\narchitecture_summary: \"a -> b\"\n"
		if cfg, err := Parse([]byte(overrideGood)); err != nil || cfg.ArchitectureSummary != "a -> b" {
			t.Fatalf("direct valid overriding invalid merge failed: cfg=%+v err=%v", cfg, err)
		}
		// Sequence of alias mappings merge (<<: [*d]) with invalid type -> fail closed.
		seqAliasBad := "version: 1\n<<: [&d {architecture_summary: 123}]\n"
		if _, err := Parse([]byte(seqAliasBad)); err == nil || !strings.Contains(err.Error(), "architecture_summary") {
			t.Fatalf("expected architecture_summary type error via <<:[*d], got: %v", err)
		}
		// Nested/chained merge keys with invalid type -> fail closed.
		chainedBad := "version: 1\n<<: {<<: &base {architecture_summary: 123}}\n"
		if _, err := Parse([]byte(chainedBad)); err == nil || !strings.Contains(err.Error(), "architecture_summary") {
			t.Fatalf("expected architecture_summary type error via nested merge keys, got: %v", err)
		}
		// Explicit alias in sequence of merges -> fail closed with type error (not unknown field).
		seqRefBad := "version: 1\n<<: [&first {architecture_summary: 123}, *first]\n"
		if _, err := Parse([]byte(seqRefBad)); err == nil || !strings.Contains(err.Error(), "architecture_summary") {
			t.Fatalf("expected architecture_summary type error via aliased sequence merge, got: %v", err)
		}
		// Aliased mapping key (*k: 123) using a valid field anchor -> fail closed with type error.
		aliasedKeyBad := "version: 1\nboundaries:\n  - name: &k architecture_summary\n    from: [\"**/domain\"]\n    deny_imports: [\"database/sql\"]\n*k: 123\n"
		if _, err := Parse([]byte(aliasedKeyBad)); err == nil || !strings.Contains(err.Error(), "architecture_summary") {
			t.Fatalf("expected architecture_summary type error via aliased key, got: %v", err)
		}
		// Valid string via aliased mapping key -> succeeds.
		aliasedKeyGood := "version: 1\nboundaries:\n  - name: &k architecture_summary\n    from: [\"**/domain\"]\n    deny_imports: [\"database/sql\"]\n*k: \"a -> b\"\n"
		if cfg, err := Parse([]byte(aliasedKeyGood)); err != nil || cfg.ArchitectureSummary != "a -> b" {
			t.Fatalf("valid string via aliased key failed: cfg=%+v err=%v", cfg, err)
		}
		// Self-referential merge cycle -> must error cleanly, never stack overflow.
		cycleBad := "version: 1\n<<: &m\n  <<: *m\n"
		if _, err := Parse([]byte(cycleBad)); err == nil {
			t.Fatal("expected error for self-referential merge cycle")
		}
	})

	t.Run("malformed yaml error not wrapped with architecture_summary", func(t *testing.T) {
		_, err := Parse([]byte("version: [broken\n"))
		if err == nil {
			t.Fatal("expected error for malformed YAML")
		}
		if errMsg := err.Error(); errMsg != "" && containsSubstr(errMsg, "architecture_summary") {
			t.Fatalf("malformed YAML without architecture_summary should not mention it: %v", err)
		}
	})

	t.Run("duplicate key and multi doc rejected", func(t *testing.T) {
		if _, err := Parse([]byte("version: 1\narchitecture_summary: a\narchitecture_summary: b\n")); err == nil {
			t.Fatal("expected error for duplicate architecture_summary key")
		}
		if _, err := Parse([]byte("version: 1\narchitecture_summary: a\n---\nversion: 1\n")); err == nil {
			t.Fatal("expected error for multiple YAML documents")
		}
	})

	t.Run("unknown key still rejected", func(t *testing.T) {
		if _, err := Parse([]byte("version: 1\narch_summary: foo\n")); err == nil {
			t.Fatal("expected unknown key error for arch_summary")
		}
	})
}

func containsSubstr(s, sub string) bool { return strings.Contains(s, sub) }
