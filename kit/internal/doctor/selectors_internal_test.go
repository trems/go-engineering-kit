package doctor

// Unit tests for the structural-inventory branches that the end-to-end
// regression tests cover only indirectly: the PackageClauseOnly test-package
// identity (including the unparseable-clause incomplete-scope reason) and the
// same-file ancestor fallback in withinDir/displayRel.

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/trems/go-engineering-kit/kit/internal/modules"
)

func TestScanGoFilesTestPackageIdentity(t *testing.T) {
	dir := t.TempDir()
	writeT(t, filepath.Join(dir, "go.mod"), "module example.com/m\n\ngo 1.26\n")
	writeT(t, filepath.Join(dir, "a.go"), "package m\n")
	writeT(t, filepath.Join(dir, "ext_test.go"), "package m_test\n")
	writeT(t, filepath.Join(dir, "internal", "only", "i.go"), "package only\n")
	writeT(t, filepath.Join(dir, "internal", "only", "i_test.go"), "package only\n")
	// No package clause: the PackageClauseOnly parse fails, so neither
	// identity is provable and the module inventory goes incomplete.
	writeT(t, filepath.Join(dir, "broken_test.go"), "func notAPackageClause() {}\n")

	inv := scanGoFiles(context.Background(), modules.EvalSymlinks(dir), []modules.Module{{
		AbsDir: dir, RelDir: ".", ModulePath: "example.com/m", GoModPath: filepath.Join(dir, "go.mod"),
	}})

	if got := len(inv.filesByMod["."]); got != 5 {
		t.Fatalf("every regular file counted exactly once, want 5, got %d: %v", got, inv.filesByMod["."])
	}
	for _, ip := range []string{"example.com/m", "example.com/m_test", "example.com/m/internal/only"} {
		if _, ok := inv.byMod["."][ip]; !ok {
			t.Errorf("byMod missing %q: %v", ip, inv.byMod["."])
		}
	}
	for _, absent := range []string{"example.com/m/internal/only_test", "example.com/m_test_test"} {
		if _, ok := inv.byMod["."][absent]; ok {
			t.Errorf("byMod must not synthesize %q: %v", absent, inv.byMod["."])
		}
	}
	found := false
	for _, reason := range inv.reasonsByMod["."] {
		if strings.Contains(reason, "broken_test.go") && strings.Contains(reason, "package clause unreadable") {
			found = true
		}
	}
	if !found {
		t.Errorf("unparseable package clause must mark the inventory incomplete: %v", inv.reasonsByMod["."])
	}
}

func TestScanGoFilesTestPackageClassificationEdges(t *testing.T) {
	t.Run("same-name package m_test is an internal test", func(t *testing.T) {
		dir := t.TempDir()
		writeT(t, filepath.Join(dir, "go.mod"), "module example.com/m\n\ngo 1.26\n")
		writeT(t, filepath.Join(dir, "a.go"), "package m_test\n")
		writeT(t, filepath.Join(dir, "external_test.go"), "package m_test\n")

		inv := scanGoFiles(context.Background(), modules.EvalSymlinks(dir), []modules.Module{{
			AbsDir: dir, RelDir: ".", ModulePath: "example.com/m", GoModPath: filepath.Join(dir, "go.mod"),
		}})

		if got := len(inv.filesByMod["."]); got != 2 {
			t.Fatalf("want 2 files counted once, got %d: %v", got, inv.filesByMod["."])
		}
		if _, ok := inv.byMod["."]["example.com/m"]; !ok {
			t.Errorf("same-name package m_test must record base import path: %v", inv.byMod["."])
		}
		if _, ok := inv.byMod["."]["example.com/m_test"]; ok {
			t.Errorf("same-name package m_test must not invent external m_test path: %v", inv.byMod["."])
		}
		if len(inv.reasonsByMod["."]) != 0 {
			t.Errorf("unexpected incomplete-scope reasons: %v", inv.reasonsByMod["."])
		}
	})

	t.Run("package _test is an internal test", func(t *testing.T) {
		dir := t.TempDir()
		writeT(t, filepath.Join(dir, "go.mod"), "module example.com/m\n\ngo 1.26\n")
		writeT(t, filepath.Join(dir, "m.go"), "package m\n")
		writeT(t, filepath.Join(dir, "underscore_test.go"), "package _test\n")

		inv := scanGoFiles(context.Background(), modules.EvalSymlinks(dir), []modules.Module{{
			AbsDir: dir, RelDir: ".", ModulePath: "example.com/m", GoModPath: filepath.Join(dir, "go.mod"),
		}})

		if _, ok := inv.byMod["."]["example.com/m"]; !ok {
			t.Errorf("package _test must count toward base import path: %v", inv.byMod["."])
		}
		if _, ok := inv.byMod["."]["example.com/m_test"]; ok {
			t.Errorf("package _test must not invent external m_test path: %v", inv.byMod["."])
		}
	})

	t.Run("build-tag split multiple non-test packages with matching test name is ambiguous", func(t *testing.T) {
		dir := t.TempDir()
		writeT(t, filepath.Join(dir, "go.mod"), "module example.com/m\n\ngo 1.26\n")
		writeT(t, filepath.Join(dir, "a.go"), "//go:build tagA\n\npackage m\n")
		writeT(t, filepath.Join(dir, "b.go"), "//go:build tagB\n\npackage m_test\n")
		writeT(t, filepath.Join(dir, "b_test.go"), "package m_test\n")

		inv := scanGoFiles(context.Background(), modules.EvalSymlinks(dir), []modules.Module{{
			AbsDir: dir, RelDir: ".", ModulePath: "example.com/m", GoModPath: filepath.Join(dir, "go.mod"),
		}})

		if got := len(inv.filesByMod["."]); got != 3 {
			t.Fatalf("want 3 files counted once, got %d: %v", got, inv.filesByMod["."])
		}
		if _, ok := inv.byMod["."]["example.com/m"]; !ok {
			t.Errorf("directory with non-test files must record base path: %v", inv.byMod["."])
		}
		if _, ok := inv.byMod["."]["example.com/m_test"]; ok {
			t.Errorf("ambiguous test classification must not invent external m_test path: %v", inv.byMod["."])
		}
		found := false
		for _, reason := range inv.reasonsByMod["."] {
			if strings.Contains(reason, "ambiguous") && strings.Contains(reason, "m_test") {
				found = true
			}
		}
		if !found {
			t.Errorf("expected ambiguous test classification reason, got: %v", inv.reasonsByMod["."])
		}
	})
}

func TestCleanConfigPathSpellingMismatch(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name      string
		configDir string
		scanRoot  string
		want      bool
	}{
		{"same directory", root, root, false},
		{"exact nested spelling", filepath.Join(root, "sub"), root, false},
		{"nested segment case mismatch", filepath.Join(root, "SUB"), root, true},
		{"nested segment missing on disk", filepath.Join(root, "missing"), root, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := cleanConfigPathSpellingMismatch(tc.configDir, tc.scanRoot); got != tc.want {
				t.Errorf("cleanConfigPathSpellingMismatch(%q, %q) = %v, want %v", tc.configDir, tc.scanRoot, got, tc.want)
			}
		})
	}

	if runtime.GOOS != "windows" {
		t.Run("root spelling differs through symlink alias", func(t *testing.T) {
			alias := filepath.Join(base, "alias")
			if err := os.Symlink(root, alias); err != nil {
				t.Fatal(err)
			}
			if !withinDir(alias, root) {
				t.Fatalf("alias must be within root via same-file fallback")
			}
			if !cleanConfigPathSpellingMismatch(alias, root) {
				t.Errorf("config dir through symlink alias must report path-spelling mismatch")
			}
			if !cleanConfigPathSpellingMismatch(filepath.Join(alias, "sub"), root) {
				t.Errorf("nested config dir through symlink alias must report path-spelling mismatch")
			}
		})
	}
}

func TestWithinDirDisplayRelSameFileSpellings(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks require elevated privileges on Windows")
	}
	base := t.TempDir()
	real := filepath.Join(base, "real")
	if err := os.MkdirAll(filepath.Join(real, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(base, "alias")
	if err := os.Symlink(real, alias); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(alias, "pkg", "f.go")

	// filepath.Rel cannot relate these spellings; the same-file fallback must.
	if !withinDir(file, real) {
		t.Errorf("file under a symlinked alias of dir must be within dir")
	}
	if !withinDir(real, alias) {
		t.Errorf("dir must be within its own symlink alias")
	}
	if got := displayRel(real, file); got != "pkg/f.go" {
		t.Errorf("displayRel through the alias = %q, want pkg/f.go", got)
	}

	outside := t.TempDir()
	if withinDir(outside, real) {
		t.Errorf("an unrelated directory must not be within dir")
	}
	if got := displayRel(real, outside); got != outside {
		t.Errorf("displayRel of an unrelated directory = %q, want the absolute path %q", got, outside)
	}
}
