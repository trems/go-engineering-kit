package modules

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDiscoverRejectsSymlinkGoMod(t *testing.T) {
	for _, kind := range []string{"file", "directory", "dangling"} {
		t.Run(kind, func(t *testing.T) {
			root, outside := t.TempDir(), t.TempDir()
			target := filepath.Join(outside, "mod")
			switch kind {
			case "file":
				if err := os.WriteFile(target, []byte("module outside.invalid/module\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			case "directory":
				if err := os.Mkdir(target, 0o755); err != nil {
					t.Fatal(err)
				}
			case "dangling":
			}
			if err := os.Symlink(target, filepath.Join(root, "go.mod")); err != nil {
				t.Fatal(err)
			}
			if mods, err := Discover(root); err == nil {
				t.Fatalf("symlinked go.mod accepted: %+v", mods)
			}
		})
	}
}
