package report

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPackageLayoutRoundTripAndFormats(t *testing.T) {
	rawJSON := `{
		"example.com/app/internal/helpers": {
			"domainboundary": [
				{"posn":"/repo/internal/helpers/a.go:1:1","message":"[ARCH004] domainboundary (unlisted-package): package example.com/app/internal/helpers is not allowed"},
				{"posn":"/repo/internal/helpers/b.go:1:1","message":"[ARCH004] [advisory] domainboundary (unlisted-package): advisory layout"},
				{"posn":"/repo/internal/helpers/c.go:1:1","message":"[ARCH004] [audit] domainboundary (unlisted-package): audit layout"}
			]
		}
	}`
	fromJSON, err := ParseArchcheckJSONStrict([]byte(rawJSON))
	if err != nil {
		t.Fatalf("ParseArchcheckJSONStrict failed: %v", err)
	}
	if len(fromJSON) != 3 {
		t.Fatalf("got %d findings, want 3", len(fromJSON))
	}
	wantTags := []string{"", "advisory", "audit"}
	for i, f := range fromJSON {
		if f.Rule != "ARCH004:unlisted-package" || f.BaseRule != "ARCH004" || f.TaggedSeverity != wantTags[i] {
			t.Errorf("json finding[%d] = %+v, want Rule=ARCH004:unlisted-package BaseRule=ARCH004 Tag=%q", i, f, wantTags[i])
		}
	}

	rawText := `/repo/internal/helpers/a.go:1:1: [ARCH004] domainboundary (unlisted-package): package example.com/app/internal/helpers is not allowed
/repo/internal/helpers/b.go:1:1: [ARCH004] [advisory] domainboundary (unlisted-package): advisory layout
/repo/internal/helpers/c.go:1:1: [ARCH004] [audit] domainboundary (unlisted-package): audit layout
`
	fromText := ParseArchcheckText([]byte(rawText))
	if len(fromText) != 3 {
		t.Fatalf("got %d text findings, want 3", len(fromText))
	}
	for i, f := range fromText {
		if f.Rule != "ARCH004:unlisted-package" || f.BaseRule != "ARCH004" || f.TaggedSeverity != wantTags[i] {
			t.Errorf("text finding[%d] = %+v, want Rule=ARCH004:unlisted-package BaseRule=ARCH004 Tag=%q", i, f, wantTags[i])
		}
	}

	finding := Finding{
		Tool:     "archcheck",
		Rule:     "ARCH004:unlisted-package",
		BaseRule: "ARCH004",
		Severity: "advisory",
		File:     "internal/helpers/a.go",
		Line:     1,
		Column:   1,
		Message:  "domainboundary (unlisted-package): package example.com/app/internal/helpers is not in package_layout.allowed_packages",
	}
	rep := NewReport("audit", []string{"."}, nil, []Finding{finding})

	t.Run("gitlab", func(t *testing.T) {
		out, err := RenderGitLabCodeQuality(rep)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(out), "archcheck/ARCH004:unlisted-package") || !strings.Contains(string(out), `"severity": "minor"`) {
			t.Fatalf("gitlab output missing qualified rule or mapped advisory severity (minor):\n%s", out)
		}
	})

	t.Run("sarif", func(t *testing.T) {
		out, err := RenderSARIF(rep)
		if err != nil {
			t.Fatal(err)
		}
		var doc map[string]any
		if err := json.Unmarshal(out, &doc); err != nil {
			t.Fatalf("invalid sarif json: %v", err)
		}
		if !strings.Contains(string(out), "archcheck/ARCH004:unlisted-package") {
			t.Fatalf("sarif output missing qualified rule:\n%s", out)
		}
	})

	t.Run("summary", func(t *testing.T) {
		out := RenderSummary(rep)
		if !strings.Contains(out, "ARCH004:unlisted-package") && !strings.Contains(out, "unlisted-package") {
			t.Fatalf("summary output missing rule info:\n%s", out)
		}
	})

	t.Run("agent", func(t *testing.T) {
		out := RenderAgent(rep)
		if !strings.Contains(out, "ARCH004:unlisted-package") || !strings.Contains(out, "advisory") {
			t.Fatalf("agent output missing qualified rule or severity:\n%s", out)
		}
		if !strings.Contains(out, "HINTS:") || !strings.Contains(out, "- ARCH004:") {
			t.Fatalf("agent output missing ARCH004 hint for qualified rule:\n%s", out)
		}
	})
}
