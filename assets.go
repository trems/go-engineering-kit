// Package kitassets is the single source of truth for the kit's canonical
// profiles and templates, embedded into the gek binary so a consumer repo
// needs no kit checkout. It imports only stdlib to stay import-cycle-free
// for every internal package.
package kitassets

import (
	"embed"
	"fmt"
	"io/fs"
)

// Assets embeds the full profiles/ and templates/ trees. The all: prefix is
// required so dotfiles such as .golangci.yml are not silently dropped.
//
//go:embed all:profiles all:templates
var Assets embed.FS

// ProfileConfig returns the embedded golangci-lint config for a profile
// (minimal, standard or strict).
func ProfileConfig(profile string) ([]byte, error) {
	return read("profiles/" + profile + "/.golangci.yml")
}

// StrictArchcheckConfig returns the embedded strict archcheck.yaml.
func StrictArchcheckConfig() ([]byte, error) {
	return read("profiles/strict/archcheck.yaml")
}

// Template returns an embedded template file by its base name
// (e.g. "AGENTS.md", "Makefile.kit").
func Template(name string) ([]byte, error) {
	return read("templates/" + name)
}

func read(name string) ([]byte, error) {
	data, err := fs.ReadFile(Assets, name)
	if err != nil {
		return nil, fmt.Errorf("embedded asset %s: %w", name, err)
	}
	return data, nil
}
