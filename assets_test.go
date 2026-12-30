package kitassets_test

import (
	"bytes"
	"os"
	"strings"
	"testing"

	kitassets "github.com/trems/go-engineering-kit"
)

// embeddedFiles is every asset consumers depend on. Dotfiles prove the
// all: embed prefix keeps .golangci.yml; each must be byte-identical to its
// canonical on-disk source so there is exactly one copy of the truth.
var embeddedFiles = []string{
	"profiles/minimal/.golangci.yml",
	"profiles/standard/.golangci.yml",
	"profiles/strict/.golangci.yml",
	"profiles/strict/archcheck.yaml",
	"templates/AGENTS.md",
	"templates/project-specific-rules.md",
	"templates/archcheck.yaml",
	"templates/arch_dep_test.go.tmpl",
	"templates/Makefile.kit",
	"templates/skills/gek-review/SKILL.md",
	"templates/skills/gek-design/SKILL.md",
}

func TestEmbeddedAssetsNonEmptyAndMatchDisk(t *testing.T) {
	for _, name := range embeddedFiles {
		t.Run(name, func(t *testing.T) {
			embedded, err := kitassets.Assets.ReadFile(name)
			if err != nil {
				t.Fatalf("embedded asset missing: %v", err)
			}
			if len(embedded) == 0 {
				t.Fatal("embedded asset is empty")
			}
			disk, err := os.ReadFile(name)
			if err != nil {
				t.Fatalf("canonical on-disk source missing: %v", err)
			}
			if !bytes.Equal(embedded, disk) {
				t.Fatal("embedded asset drifted from on-disk source")
			}
		})
	}
}

func TestAssetHelpers(t *testing.T) {
	disk, err := os.ReadFile("profiles/strict/.golangci.yml")
	if err != nil {
		t.Fatal(err)
	}
	got, err := kitassets.ProfileConfig("strict")
	if err != nil || !bytes.Equal(got, disk) {
		t.Fatalf("ProfileConfig(strict) mismatch: err=%v len=%d", err, len(got))
	}
	if _, err := kitassets.ProfileConfig("bogus"); err == nil {
		t.Fatal("unknown profile must error")
	}
	strictArch, err := kitassets.StrictArchcheckConfig()
	if err != nil || len(strictArch) == 0 {
		t.Fatalf("StrictArchcheckConfig: err=%v len=%d", err, len(strictArch))
	}
	agents, err := kitassets.Template("AGENTS.md")
	if err != nil || len(agents) == 0 {
		t.Fatalf("Template(AGENTS.md): err=%v len=%d", err, len(agents))
	}
	if _, err := kitassets.Template("missing.md"); err == nil {
		t.Fatal("unknown template must error")
	}
}

func TestSkillTemplateHygiene(t *testing.T) {
	forbidden := []string{
		"/Users/",
		"/home/",
		"mcp.json",
		".claude/",
		".cursor/",
		".codex/",
		".opencode/",
		"kit/internal/",
		"kit/cmd/gek",
		"bin/gek",
		"fixtures/",
	}
	for _, rel := range []string{
		"templates/skills/gek-review/SKILL.md",
		"templates/skills/gek-design/SKILL.md",
		"templates/project-specific-rules.md",
	} {
		t.Run(rel, func(t *testing.T) {
			data, err := os.ReadFile(rel)
			if err != nil {
				t.Fatalf("read %s: %v", rel, err)
			}
			text := string(data)
			for _, bad := range forbidden {
				if strings.Contains(text, bad) {
					t.Errorf("%s contains forbidden reference %q", rel, bad)
				}
			}
		})
	}

	for _, rel := range []string{
		"templates/skills/gek-review/SKILL.md",
		"templates/skills/gek-design/SKILL.md",
	} {
		data, err := os.ReadFile(rel)
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		text := string(data)
		if strings.Contains(text, "templates/") {
			t.Errorf("%s contains maintainer checkout path %q", rel, "templates/")
		}
		if !strings.HasPrefix(text, "---\n") {
			t.Errorf("%s missing YAML frontmatter start", rel)
			continue
		}
		rest := text[len("---\n"):]
		fm, _, ok := strings.Cut(rest, "\n---\n")
		if !ok {
			t.Errorf("%s missing closing YAML frontmatter delimiter", rel)
			continue
		}
		var hasName, hasDesc bool
		for _, line := range strings.Split(fm, "\n") {
			if v, found := strings.CutPrefix(line, "name:"); found && strings.TrimSpace(v) != "" {
				hasName = true
			}
			if v, found := strings.CutPrefix(line, "description:"); found && strings.TrimSpace(v) != "" {
				hasDesc = true
			}
		}
		if !hasName || !hasDesc {
			t.Errorf("%s frontmatter must declare non-empty name and description (hasName=%v hasDesc=%v)", rel, hasName, hasDesc)
		}
	}

	agentsData, err := os.ReadFile("templates/AGENTS.md")
	if err != nil {
		t.Fatalf("read templates/AGENTS.md: %v", err)
	}
	lines := strings.Count(string(agentsData), "\n")
	if lines > 110 {
		t.Fatalf("templates/AGENTS.md has %d lines (must stay <= 110)", lines)
	}
}

func TestEmbeddedReviewSkillContract(t *testing.T) {
	data, err := kitassets.Template("skills/gek-review/SKILL.md")
	if err != nil {
		t.Fatalf("Template(skills/gek-review/SKILL.md): %v", err)
	}
	text := string(data)

	required := []string{
		// Deterministic pack, gate, audit, config-source, and fallback commands.
		"gek review-pack --base <rev> --format json",
		"gek gate-integrity --base <rev> --strict",
		"gek audit --design-metrics --report-only --format agent",
		"gek doctor --format json",
		"gek diff --base <rev> --design-metrics --format agent",
		// Real review-pack / doctor JSON fields and config-precedence guardrails.
		"source_exit_code",
		"gate_findings",
		"unavailable",
		"architecture_contracts",
		"golangci_source",
		"--profile",
		".golangci.yml",
		// Merge-base attribution, supplied-diff vs snapshot-only, and divergent history.
		"git merge-base",
		"git diff -M",
		"upstream-only",
		"pre-existing debt",
		"Supplied diff without live git",
		"Snapshot-only input (no diff)",
		// Responsibility tracing and inferred-ownership blocking criteria.
		"caller",
		"callee",
		"construction, lifecycle, and delegation",
		"decisions about business state",
		"desynchronization",
		"second caller",
		"hypothesis",
		// Discarded values, observations vs blockers, required fields, verdicts.
		"actual return type",
		"Optional observations",
		"unavailable evidence",
		"`id`",
		"`file_symbol`",
		"`trigger`",
		"`before_after`",
		"`violated_contract`",
		"`smallest_repair`",
		"`request_changes`",
		"`accept`",
		"`insufficient_evidence`",
	}
	for _, want := range required {
		if !strings.Contains(text, want) {
			t.Errorf("embedded skills/gek-review/SKILL.md missing required contract token %q", want)
		}
	}
}
