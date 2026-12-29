package report

import (
	"strings"
	"testing"

	"github.com/trems/go-engineering-kit/kit/internal/explain"
)

func TestAgentUsesSharedCatalog(t *testing.T) {
	t.Parallel()
	for _, id := range []string{"nilerr", "BUILD-TAG-ADDED", "wrapcheck", "gofmt", "interfacebloat"} {
		rule, ok := explain.Lookup(id)
		if !ok {
			t.Errorf("missing catalog entry %s", id)
			continue
		}
		hint := agentHint(id)
		if hint == "review each finding above and fix the root cause." {
			t.Errorf("known ID %s fell back", id)
		}
		words := strings.Fields(rule.Fix)
		if len(words) < 4 || !strings.Contains(hint, strings.Join(words[:4], " ")) {
			t.Errorf("%s hint %q does not derive from catalog Fix %q", id, hint, rule.Fix)
		}
		if strings.ContainsAny(hint, "\n\r") || len(hint) > 280 {
			t.Errorf("unbounded/multiline hint %s: %q", id, hint)
		}
	}
	if got := agentHint("third-party-unknown"); got != "review each finding above and fix the root cause." {
		t.Fatalf("unknown fallback changed: %q", got)
	}
	r := NewReport("diff", nil, nil, []Finding{
		{Rule: "ARCH004:custom-boundary", Tool: "archcheck", Message: "bad", Severity: "blocking"},
		{Rule: "ARCH004:other-boundary", Tool: "archcheck", Message: "bad", Severity: "blocking"},
	})
	out := RenderAgent(r)
	if !strings.Contains(out, "ARCH004:custom-boundary") || strings.Count(out, "- ARCH004:") != 1 {
		t.Fatalf("boundary identity/dedup lost: %s", out)
	}
}

func TestHintsPreserveCompleteRemediation(t *testing.T) {
	t.Parallel()
	for id, want := range map[string]string{"TEST-SKIP": "platform", "bodyclose": "resp.Body.Close()", "nilnil": "ErrNotFound"} {
		got := agentHint(id)
		if !strings.Contains(got, want) || strings.HasSuffix(got, "e.g.") || strings.Count(got, "(") != strings.Count(got, ")") {
			t.Errorf("%s incomplete hint: %q", id, got)
		}
	}
}

func TestFirstSentenceAbbreviations(t *testing.T) {
	t.Parallel()
	for input, want := range map[string]string{
		"Use e.g. Close() safely. Next step.":        "Use e.g. Close() safely.",
		"Use i.e. an explicit error. Next step.":     "Use i.e. an explicit error.",
		"Read logs etc. before retrying. Next step.": "Read logs etc. before retrying.",
		"  Fix it.\n Next step. ":                    "Fix it.",
		"  No sentence\n end ":                       "No sentence end",
		"":                                           "",
	} {
		if got := firstSentence(input); got != want {
			t.Errorf("firstSentence(%q) = %q, want %q", input, got, want)
		}
	}
}
