package kitassets_test

import (
	"bytes"
	"os"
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
