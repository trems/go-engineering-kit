package runner

import (
	"path/filepath"
	"testing"

	"go-engineering-kit/kit/internal/diff"
	"go-engineering-kit/kit/internal/modules"
)

func TestFilterActiveChangesCrossBoundaryRenames(t *testing.T) {
	root := t.TempDir()
	nested := filepath.Join(root, "nested")
	rootMod := modules.Module{AbsDir: root, RelDir: "."}
	nestedMod := modules.Module{AbsDir: nested, RelDir: "nested"}
	p := &prepared{
		gitRoot:        root,
		discoveredMods: []modules.Module{rootMod, nestedMod},
		mods:           []modules.Module{rootMod}, // --multi-module off
	}
	changes := &diff.Set{Files: map[string]*diff.FileChange{
		// inactive nested -> active root rename
		"internal/moved_in.go": {
			Path:      "internal/moved_in.go",
			OldPath:   "nested/a.go",
			IsRenamed: true,
		},
		// active root -> inactive nested rename
		"nested/moved_out.go": {
			Path:      "nested/moved_out.go",
			OldPath:   "internal/b.go",
			IsRenamed: true,
		},
		// plain edit in inactive nested module
		"nested/stay.go": {
			Path: "nested/stay.go",
		},
	}}

	got := p.filterActiveChanges(changes)
	inFC, ok := got.Files["internal/moved_in.go"]
	if !ok {
		t.Fatalf("missing internal/moved_in.go: %+v", got.Files)
	}
	if inFC.IsRenamed || inFC.OldPath != "" {
		t.Errorf("expected cross-boundary rename-in stripped of OldPath, got %+v", inFC)
	}
	outFC, ok := got.Files["internal/b.go"]
	if !ok {
		t.Fatalf("missing synthetic deletion internal/b.go for rename-out: %+v", got.Files)
	}
	if !outFC.IsDeleted {
		t.Errorf("expected internal/b.go marked IsDeleted, got %+v", outFC)
	}
	if _, leaked := got.Files["nested/stay.go"]; leaked {
		t.Errorf("inactive nested/stay.go must be dropped")
	}
	if _, leaked := got.Files["nested/moved_out.go"]; leaked {
		t.Errorf("inactive nested/moved_out.go must be dropped")
	}
}
