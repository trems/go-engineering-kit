package modules

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestDiscoverAndForFile(t *testing.T) {
	root := t.TempDir()
	write := func(rel, content string) {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/root\n\ngo 1.26.0\n")
	write("cmd/tool/go.mod", "module example.com/tool\n\ngo 1.26.0\n")
	write("cmd/tool/main.go", "package main\n")
	write("vendor/x/go.mod", "module example.com/vendor\n")
	write("testdata/m/go.mod", "module example.com/testdata\n")
	write(".git/m/go.mod", "module example.com/git\n")
	write("node_modules/m/go.mod", "module example.com/nm\n")

	mods, err := Discover(root)
	if err != nil {
		t.Fatal(err)
	}
	var rels []string
	for _, m := range mods {
		rels = append(rels, m.RelDir)
	}
	want := []string{".", "cmd/tool"}
	if !reflect.DeepEqual(rels, want) {
		t.Fatalf("discovered %v want %v", rels, want)
	}
	if mods[0].ModulePath != "example.com/root" || mods[1].ModulePath != "example.com/tool" {
		t.Fatalf("module paths wrong: %+v", mods)
	}
	got := ForFile(mods, root, filepath.Join(root, "cmd/tool/main.go"))
	if got == nil || got.RelDir != "cmd/tool" {
		t.Fatalf("ForFile nested = %+v", got)
	}
	got = ForFile(mods, root, filepath.Join(root, "main.go"))
	if got == nil || got.RelDir != "." {
		t.Fatalf("ForFile root = %+v", got)
	}
	if ForFile(mods, root, filepath.Join(root, "vendor/x/x.go")) != nil {
		t.Fatal("vendor file must not map to a module")
	}
}

func TestResolveConfigs(t *testing.T) {
	root := t.TempDir()
	write := func(rel, content string) string {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	rootCfg := write(".golangci.yml", "version: \"2\"\n")
	rootArch := write("archcheck.yaml", "version: 1\n")
	nested := filepath.Join(root, "cmd", "tool")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	nestedCfg := write("cmd/tool/.golangci.yaml", "version: \"2\"\n")
	if got := ResolveGolangciConfig(nested, root); got != EvalSymlinks(nestedCfg) {
		t.Fatalf("nearest golangci = %q", got)
	}
	if got := ResolveArchcheckConfig(nested, root); got != EvalSymlinks(rootArch) {
		t.Fatalf("root archcheck = %q want %q", got, rootArch)
	}
	other := filepath.Join(root, "other")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := ResolveGolangciConfig(other, root); got != EvalSymlinks(rootCfg) {
		t.Fatalf("root golangci = %q", got)
	}
	emptyRoot := t.TempDir()
	if got := ResolveArchcheckConfig(emptyRoot, emptyRoot); got != "" {
		t.Fatalf("expected empty, got %q", got)
	}
}

func TestEvalSymlinks(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	resolved := EvalSymlinks(link)
	realResolved, _ := filepath.EvalSymlinks(real)
	if resolved != realResolved {
		t.Fatalf("EvalSymlinks(%q)=%q want %q", link, resolved, realResolved)
	}
	// Non-existent child under existing symlink still resolves the parent.
	if got := EvalSymlinks(filepath.Join(link, "sub", "file.go")); got != filepath.Join(realResolved, "sub", "file.go") {
		t.Fatalf("child resolution = %q", got)
	}
}

func TestParseGoWorkAndCoverage(t *testing.T) {
	root := t.TempDir()
	write := func(rel, content string) string {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	write("go.mod", "module example.com/root\n\ngo 1.26.0\n")
	write("cmd/sub/go.mod", "module example.com/sub\n\ngo 1.26.0\n")
	mods, err := Discover(root)
	if err != nil {
		t.Fatal(err)
	}

	// Absent go.work returns empty.
	gw, missing, invalid, err := CheckGoWorkCoverage(root, mods)
	if err != nil || gw != "" || len(missing) != 0 || len(invalid) != 0 {
		t.Fatalf("absent go.work = (%q, %v, %v, %v)", gw, missing, invalid, err)
	}

	// Partial go.work reports missing module.
	gwPath := write("go.work", "go 1.26.0\n\nuse . // root only\n")
	uses, err := ParseGoWork(gwPath)
	if err != nil || !reflect.DeepEqual(uses, []string{"."}) {
		t.Fatalf("ParseGoWork single = (%v, %v)", uses, err)
	}
	gw, missing, invalid, err = CheckGoWorkCoverage(root, mods)
	if err != nil || gw == "" || !reflect.DeepEqual(missing, []string{"cmd/sub"}) || len(invalid) != 0 {
		t.Fatalf("partial go.work = (%q, %v, %v, %v)", gw, missing, invalid, err)
	}

	// Full go.work with block + quoted entry + invalid entry.
	write("go.work", "go 1.26.0\n\nuse (\n\t.\n\t\"./cmd/sub\" // nested\n)\n")
	gw, missing, invalid, err = CheckGoWorkCoverage(root, mods)
	if err != nil || gw == "" || len(missing) != 0 || len(invalid) != 0 {
		t.Fatalf("full go.work = (%q, %v, %v, %v)", gw, missing, invalid, err)
	}

	write("go.work", "go 1.26.0\n\nuse (\n\t.\n\t./cmd/sub\n\t./nonexistent\n)\n")
	_, missing, invalid, err = CheckGoWorkCoverage(root, mods)
	if err != nil || len(missing) != 0 || !reflect.DeepEqual(invalid, []string{"nonexistent"}) {
		t.Fatalf("invalid go.work entry = (%v, %v, %v)", missing, invalid, err)
	}
}

func TestCheckGoWorkCoverageFailsClosedOnStatError(t *testing.T) {
	root := t.TempDir()
	loop := filepath.Join(root, "go.work")
	// Self-referencing symlink produces ELOOP (non-ErrNotExist) reliably even under root.
	if err := os.Symlink(loop, loop); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := CheckGoWorkCoverage(root, nil); err == nil {
		t.Fatal("expected error for unreadable go.work symlink loop, got nil")
	}
}

func TestFindOrphanGoFiles(t *testing.T) {
	root := t.TempDir()
	write := func(rel, content string) {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("sub/go.mod", "module example.com/sub\n\ngo 1.26.0\n")
	write("sub/main.go", "package main\n")
	write("vendor/v/v.go", "package v\n")
	write("testdata/t/t.go", "package t\n")
	write("orphan.go", "package root\n")
	write("loose/helper.go", "package loose\n")

	mods, err := Discover(root)
	if err != nil {
		t.Fatal(err)
	}
	orphans, err := FindOrphanGoFiles(root, mods)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"loose/helper.go", "orphan.go"}
	if !reflect.DeepEqual(orphans, want) {
		t.Fatalf("orphans = %v want %v", orphans, want)
	}
}
