package runner

import (
	"path/filepath"
	"testing"

	"github.com/trems/go-engineering-kit/kit/internal/diff"
	"github.com/trems/go-engineering-kit/kit/internal/metrics"
	"github.com/trems/go-engineering-kit/kit/internal/modules"
)

func TestFilterActiveChangesCrossBoundaryRenames(t *testing.T) {
	root := t.TempDir()
	gitCmd(t, root, "init", "-q", ".")
	nested := filepath.Join(root, "nested")
	write(t, filepath.Join(root, "go.mod"), "module example.com/root\n\ngo 1.26.0\n")
	write(t, filepath.Join(nested, "go.mod"), "module example.com/nested\n\ngo 1.26.0\n")
	write(t, filepath.Join(nested, "a.go"), "package nested\n")
	write(t, filepath.Join(root, "internal", "b.go"), "package internal\n")
	gitCmd(t, root, "add", "-A")
	gitCmd(t, root, "commit", "-qm", "base")
	base := gitCmd(t, root, "rev-parse", "HEAD")

	rootMod := modules.Module{AbsDir: root, RelDir: ".", ModulePath: "example.com/root"}
	nestedMod := modules.Module{AbsDir: nested, RelDir: "nested", ModulePath: "example.com/nested"}
	p := &prepared{
		gitRoot:        root,
		root:           root,
		opts:           Options{MultiModule: "off"},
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

	baselineMods, err := metrics.BaselineModules(t.Context(), root, base, root)
	if err != nil {
		t.Fatalf("BaselineModules: %v", err)
	}
	got := p.filterActiveChanges(baselineMods, changes)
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
