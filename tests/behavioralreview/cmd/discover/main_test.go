package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func makeModule(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "go.mod"), "module example.com/discovertest\n\ngo 1.24\n")
	writeFile(t, filepath.Join(dir, "internal", "appopts", "appopts.go"), `package appopts

import "fmt"

const secret = "DO_NOT_LEAK_LITERAL"

type Options struct {
	Status string
	Count  int
	Items  []Item
}

type Item struct {
	Status string
}

type Service struct{}

func (s *Service) Run(o *Options) {
	o.Status = "changed"
	o.Count++
	o.Items[0].Status = fmt.Sprint(secret)
}
`)
	writeFile(t, filepath.Join(dir, "internal", "appopts", "appopts_test.go"), `package appopts_test

import "testing"

func TestOptions(t *testing.T) {
	t.Helper()
	if false {
		t.Fatal("hidden literal")
	}
}
`)
	writeFile(t, filepath.Join(dir, "internal", "billing", "service.go"), `package billing

import (
	"fmt"

	"example.com/discovertest/internal/appopts"
)

func Settle(o *appopts.Options) error {
	fmt.Println("billing literal")
	return nil
}
`)
	writeFile(t, filepath.Join(dir, "internal", "units", "units.go"), "package units\n\nfunc Convert(v int) int { return v }\n")
	writeFile(t, filepath.Join(dir, "internal", "quiet", "quiet_test.go"), "package quiet_test\n\nimport \"testing\"\n\nfunc TestQuiet(t *testing.T) {}\n")
	writeFile(t, filepath.Join(dir, "vendor", "example.com", "v", "v.go"), "package v\n\nfunc Vendored() {}\n")
	writeFile(t, filepath.Join(dir, "nested", "go.mod"), "module example.com/nested\n\ngo 1.24\n")
	writeFile(t, filepath.Join(dir, "nested", "nested.go"), "package nested\n\nfunc Nested() {}\n")
	return dir
}

func packageByPath(t *testing.T, inv *inventory, path string) packageRecord {
	t.Helper()
	for _, pkg := range inv.Packages {
		if pkg.Path == path {
			return pkg
		}
	}
	t.Fatalf("package %q not found in inventory", path)
	return packageRecord{}
}

func declByName(t *testing.T, decls []declarationRecord, name string) declarationRecord {
	t.Helper()
	for _, decl := range decls {
		if decl.Name == name {
			return decl
		}
	}
	t.Fatalf("declaration %q not found in %v", name, decls)
	return declarationRecord{}
}

func countDecls(decls []declarationRecord, name string) int {
	n := 0
	for _, decl := range decls {
		if decl.Name == name {
			n++
		}
	}
	return n
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func TestInventoryDeterministicAndComplete(t *testing.T) {
	t.Parallel()
	dir := makeModule(t)

	first, err := collectInventory(dir, inventoryOptions{})
	if err != nil {
		t.Fatalf("collectInventory: %v", err)
	}
	second, err := collectInventory(dir, inventoryOptions{})
	if err != nil {
		t.Fatalf("collectInventory second run: %v", err)
	}
	outline := first.outline()
	if outline != second.outline() {
		t.Fatal("inventory outline is not deterministic")
	}
	if !strings.Contains(outline, "coverage:") || !strings.Contains(outline, "limits:") || !strings.Contains(outline, "Selector prompt") {
		t.Fatalf("outline is missing coverage limits or prompt:\n%s", outline)
	}
	if !strings.Contains(outline, "strongest specific discrepancy between what other packages expect of them and the responsibilities they implement") {
		t.Fatalf("prompt does not state the selection condition:\n%s", outline)
	}
	wantPrefix := first.Digest[:digestPrefixLen] + ":"
	if !strings.Contains(outline, wantPrefix) ||
		!strings.Contains(outline, `first token after "## "`) ||
		!strings.Contains(outline, "omitting the package path") ||
		!strings.Contains(outline, "SHORTLIST: a4b0d53e8c19:p901, a4b0d53e8c19:p902") {
		t.Fatalf("prompt missing explicit ID format guidance:\n%s", outline)
	}
	for _, pkg := range first.Packages {
		if strings.HasPrefix(pkg.ID, "a4b0d53e8c19:") {
			t.Fatalf("example prefix collided with inventory package ID %q", pkg.ID)
		}
	}
	if strings.Contains(outline, "module=") || strings.Contains(outline, "example.com/discovertest") ||
		strings.Contains(outline, dir) || strings.Contains(outline, "DO_NOT_LEAK_LITERAL") || strings.Contains(outline, "hidden literal") {
		t.Fatalf("outline leaked a module, absolute path or literal:\n%s", outline)
	}

	appopts := packageByPath(t, first, "internal/appopts")
	if !strings.HasPrefix(appopts.ID, first.Digest[:digestPrefixLen]+":") {
		t.Fatalf("package ID %q lacks inventory digest prefix", appopts.ID)
	}
	if len(appopts.Functions) != 1 {
		t.Fatalf("unexpected appopts functions: %+v", appopts.Functions)
	}
	run := declByName(t, appopts.Methods, "(*Service).Run")
	if run.File != "internal/appopts/appopts.go" || !contains(run.Calls, "fmt.Sprint") {
		t.Fatalf("unexpected Run declaration: %+v", run)
	}
	for _, want := range []string{"o.Status", "o.Count", "o.Items[].Status"} {
		if !contains(run.Writes, want) {
			t.Fatalf("missing field write %q in %v", want, run.Writes)
		}
	}
	testFunc := declByName(t, appopts.Functions, "TestOptions")
	if testFunc.File != "internal/appopts/appopts_test.go" || !contains(testFunc.Calls, "t.Fatal") || len(testFunc.Writes) != 0 {
		t.Fatalf("test declaration not separated with file/calls/writes: %+v", testFunc)
	}
	if !strings.Contains(outline, "  TestOptions [internal/appopts/appopts_test.go]") {
		t.Fatalf("outline does not show test declaration with relative file:\n%s", outline)
	}

	billing := packageByPath(t, first, "internal/billing")
	if !contains(billing.Imports, "internal/appopts") || contains(billing.Imports, "fmt") {
		t.Fatalf("billing imports should contain only local imports: %v", billing.Imports)
	}
	settle := declByName(t, billing.Functions, "Settle")
	if !contains(settle.Calls, "fmt.Println") {
		t.Fatalf("billing calls incomplete: %+v", settle)
	}
	quiet := packageByPath(t, first, "internal/quiet")
	if len(quiet.Functions) != 1 || quiet.Functions[0].Name != "TestQuiet" ||
		quiet.Functions[0].File != "internal/quiet/quiet_test.go" {
		t.Fatalf("test-only package not included: %+v", quiet)
	}
	for _, pkg := range first.Packages {
		if strings.Contains(pkg.Path, "vendor") || strings.Contains(pkg.Path, "nested") {
			t.Fatalf("expected vendor/nested module to be skipped, got %s", pkg.Path)
		}
	}
}

func TestInventorySkipsSymlinksAndParseErrors(t *testing.T) {
	t.Parallel()
	dir := makeModule(t)
	if err := os.Symlink(filepath.Join(dir, "internal", "appopts"), filepath.Join(dir, "internal", "link")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	inv, err := collectInventory(dir, inventoryOptions{})
	if err != nil {
		t.Fatalf("collectInventory: %v", err)
	}
	for _, pkg := range inv.Packages {
		if strings.Contains(pkg.Path, "link") {
			t.Fatalf("symlink was included: %s", pkg.Path)
		}
	}

	writeFile(t, filepath.Join(dir, "internal", "bad", "bad.go"), "//line /tmp/not-real.go:1\npackage bad\n\nfunc {\n")
	_, err = collectInventory(dir, inventoryOptions{})
	if err == nil || !strings.Contains(err.Error(), "internal/bad/bad.go") {
		t.Fatalf("parse failure not surfaced with relative path: %v", err)
	}
	if strings.Contains(err.Error(), dir) || strings.Contains(err.Error(), "not-real.go") {
		t.Fatalf("parse failure leaked an absolute or line-directive path: %v", err)
	}
}

func TestInventorySkipsSpecialFiles(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("mkfifo"); err != nil {
		t.Skipf("mkfifo unavailable: %v", err)
	}
	dir := makeModule(t)
	fifo := filepath.Join(dir, "internal", "appopts", "fifo.go")
	if out, err := exec.CommandContext(t.Context(), "mkfifo", fifo).CombinedOutput(); err != nil {
		t.Skipf("mkfifo failed: %v: %s", err, out)
	}
	inv, err := collectInventory(dir, inventoryOptions{})
	if err != nil {
		t.Fatalf("collectInventory: %v", err)
	}
	for _, pkg := range inv.Packages {
		if strings.Contains(pkg.Path, "fifo.go") {
			t.Fatalf("special file was included: %s", pkg.Path)
		}
	}
}

func TestReadFailureDoesNotLeakAbsolutePath(t *testing.T) {
	t.Parallel()
	dir := makeModule(t)
	locked := filepath.Join(dir, "internal", "appopts", "locked.go")
	writeFile(t, locked, "package appopts\n\nfunc Locked() {}\n")
	if err := os.Chmod(locked, 0); err != nil {
		t.Skipf("chmod unavailable: %v", err)
	}
	_, err := collectInventory(dir, inventoryOptions{})
	if err == nil {
		t.Skip("permission bits not enforced")
	}
	if !strings.Contains(err.Error(), "internal/appopts/locked.go") || strings.Contains(err.Error(), dir) {
		t.Fatalf("read failure leaked absolute path or omitted relative path: %v", err)
	}
}

func TestCLIErrorPathsDoNotLeakAbsolutePaths(t *testing.T) {
	t.Parallel()
	missingDir := filepath.Join(t.TempDir(), "nonexistent-gek-68-000")
	var out, errBuf bytes.Buffer
	if rc := run([]string{"-dir", missingDir}, &out, &errBuf); rc != 2 || out.Len() != 0 {
		t.Fatalf("missing dir rc=%d out=%q stderr=%s", rc, out.String(), errBuf.String())
	}
	msg := errBuf.String()
	if !strings.Contains(msg, "stat target directory") || !strings.Contains(msg, "nonexistent-gek-68-000") ||
		strings.Contains(msg, filepath.Dir(missingDir)) || strings.Contains(msg, missingDir) {
		t.Fatalf("missing dir error leaked absolute path or lost meaning: %s", msg)
	}

	dir := makeModule(t)
	missingSelection := filepath.Join(t.TempDir(), "missing-response.txt")
	out.Reset()
	errBuf.Reset()
	if rc := run([]string{"-dir", dir, "-selection", missingSelection}, &out, &errBuf); rc != 2 || out.Len() != 0 {
		t.Fatalf("missing selection rc=%d out=%q stderr=%s", rc, out.String(), errBuf.String())
	}
	msg = errBuf.String()
	if !strings.Contains(msg, "read selection") || !strings.Contains(msg, "missing-response.txt") ||
		strings.Contains(msg, filepath.Dir(missingSelection)) || strings.Contains(msg, missingSelection) {
		t.Fatalf("missing selection error leaked absolute path or lost meaning: %s", msg)
	}
}

func TestUnsafeControlCharactersRejected(t *testing.T) {
	t.Parallel()
	pathDir := makeModule(t)
	writeFile(t, filepath.Join(pathDir, "internal", "ctl\npkg", "ctl.go"), "package ctl\n\nfunc Run() {}\n")
	_, err := collectInventory(pathDir, inventoryOptions{})
	if err == nil || !strings.Contains(err.Error(), "unsafe path") || strings.Contains(err.Error(), "\n") {
		t.Fatalf("control path error = %v", err)
	}

	importDir := makeModule(t)
	writeFile(t, filepath.Join(importDir, "internal", "imp", "imp.go"), "package imp\n\nimport \"example.com/discovertest/internal/x\\a\"\n\nfunc Run() {}\n")
	_, err = collectInventory(importDir, inventoryOptions{})
	if err == nil || !strings.Contains(err.Error(), "unsafe import path") {
		t.Fatalf("control import error = %v", err)
	}
}

func TestUnicodeLineSeparatorsRejected(t *testing.T) {
	t.Parallel()
	for _, r := range []rune{'\u2028', '\u2029'} {
		pathDir := makeModule(t)
		writeFile(t, filepath.Join(pathDir, "internal", "appopts", "bad"+string(r)+".go"), "package appopts\n\nfunc Bad() {}\n")
		_, err := collectInventory(pathDir, inventoryOptions{})
		if err == nil || !strings.Contains(err.Error(), "unsafe path") {
			t.Fatalf("path U+%04X error = %v", r, err)
		}

		importDir := makeModule(t)
		src := fmt.Sprintf("package imp\n\nimport _ \"example.com/discovertest/internal/x\\u%04x\"\n\nfunc Run() {}\n", r)
		writeFile(t, filepath.Join(importDir, "internal", "imp", "imp.go"), src)
		_, err = collectInventory(importDir, inventoryOptions{})
		if err == nil || !strings.Contains(err.Error(), "unsafe import path") {
			t.Fatalf("import U+%04X error = %v", r, err)
		}
	}
}

func TestRootWalkErrorDoesNotLeakAbsolutePath(t *testing.T) {
	t.Parallel()
	root := filepath.Join(t.TempDir(), "rootdir")
	walkErr := &os.PathError{Op: "readdirent", Path: root, Err: os.ErrPermission}
	err := walkEntry(root, root, nil, walkErr, "example.com/discovertest", map[string]*pkgBuilder{}, inventoryOptions{})
	if err == nil || !strings.Contains(err.Error(), "permission denied") ||
		!strings.Contains(err.Error(), "rootdir") || strings.Contains(err.Error(), root) ||
		strings.Contains(err.Error(), filepath.Dir(root)) {
		t.Fatalf("root walk error = %v", err)
	}
}

func TestInvalidLocalImportSuffixesRejected(t *testing.T) {
	t.Parallel()
	cases := []string{
		"example.com/discovertest//absolute/path",
		"example.com/discovertest/../escape",
		"example.com/discovertest/a\\b",
		"example.com/discovertest/C:/drive",
		"example.com/discovertest/",
	}
	for _, importPath := range cases {
		dir := makeModule(t)
		src := fmt.Sprintf("package imp\n\nimport _ %q\n\nfunc Run() {}\n", importPath)
		writeFile(t, filepath.Join(dir, "internal", "imp", "imp.go"), src)
		_, err := collectInventory(dir, inventoryOptions{})
		if err == nil || !strings.Contains(err.Error(), "invalid local import path") {
			t.Fatalf("import %q error = %v", importPath, err)
		}
		if strings.Contains(err.Error(), importPath) {
			t.Fatalf("error leaked raw import path %q: %v", importPath, err)
		}
	}
}

func TestRootGoModSymlinkRejected(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	realMod := filepath.Join(t.TempDir(), "go.mod")
	writeFile(t, realMod, "module example.com/symlinkmod\n\ngo 1.24\n")
	if err := os.Symlink(realMod, filepath.Join(dir, "go.mod")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	writeFile(t, filepath.Join(dir, "main.go"), "package main\n\nfunc main() {}\n")
	if _, err := collectInventory(dir, inventoryOptions{}); err == nil || !strings.Contains(err.Error(), "go.mod must not be a symlink") {
		t.Fatalf("symlink go.mod error = %v", err)
	}
}

func TestLineDirectivesAndDuplicateDeclarationNames(t *testing.T) {
	t.Parallel()
	dir := makeModule(t)
	writeFile(t, filepath.Join(dir, "internal", "appopts", "line.go"), "//line /tmp/not-real.go:100\npackage appopts\n\nfunc init() {}\n\nfunc init() {}\n")
	writeFile(t, filepath.Join(dir, "internal", "appopts", "dup.go"), "package appopts\n\nfunc Same() {}\n")
	writeFile(t, filepath.Join(dir, "internal", "appopts", "dup_test.go"), "package appopts_test\n\nfunc Same() {}\n")
	inv, err := collectInventory(dir, inventoryOptions{})
	if err != nil {
		t.Fatalf("collectInventory: %v", err)
	}
	appopts := packageByPath(t, inv, "internal/appopts")
	if got := countDecls(appopts.Functions, "init"); got != 2 {
		t.Fatalf("init count = %d, want 2: %+v", got, appopts.Functions)
	}
	if got := countDecls(appopts.Functions, "Same"); got != 2 {
		t.Fatalf("Same count = %d, want 2: %+v", got, appopts.Functions)
	}
	for _, decl := range appopts.Functions {
		if strings.Contains(decl.File, "not-real.go") || strings.HasPrefix(decl.File, "/") {
			t.Fatalf("line directive altered declaration file: %+v", decl)
		}
	}
	outline := inv.outline()
	if !strings.Contains(outline, "[internal/appopts/line.go]") || strings.Contains(outline, "not-real.go") {
		t.Fatalf("line directive leaked into outline:\n%s", outline)
	}
}

func TestSelectionValidationAndStaleProtection(t *testing.T) {
	dir := makeModule(t)
	inv, err := collectInventory(dir, inventoryOptions{})
	if err != nil {
		t.Fatalf("collectInventory: %v", err)
	}
	appopts := packageByPath(t, inv, "internal/appopts")
	billing := packageByPath(t, inv, "internal/billing")
	quiet := packageByPath(t, inv, "internal/quiet")

	cases := []struct {
		name     string
		response string
		want     []string
		wantErr  string
	}{
		{name: "none", response: "prose\nSHORTLIST: none\n\n", want: []string{}},
		{name: "one", response: "SHORTLIST: " + appopts.ID, want: []string{"internal/appopts"}},
		{name: "two", response: "SHORTLIST: " + quiet.ID + ", " + appopts.ID, want: []string{"internal/quiet", "internal/appopts"}},
		{name: "last line wins", response: "final\nSHORTLIST: " + appopts.ID, want: []string{"internal/appopts"}},
		{name: "missing", response: "", wantErr: "missing"},
		{name: "no marker", response: "choose " + appopts.ID, wantErr: "final line"},
		{name: "early shortlist then prose", response: "SHORTLIST: " + appopts.ID + "\nfinal", wantErr: "final line"},
		{name: "two shortlists", response: "SHORTLIST: " + appopts.ID + "\nSHORTLIST: none", wantErr: "multiple SHORTLIST"},
		{name: "two shortlists last none", response: "SHORTLIST: none\nSHORTLIST: none", wantErr: "multiple SHORTLIST"},
		{name: "empty", response: "SHORTLIST:", wantErr: "empty package ID"},
		{name: "none mixed", response: "SHORTLIST: none, " + appopts.ID, wantErr: "none"},
		{name: "duplicate", response: "SHORTLIST: " + appopts.ID + ", " + appopts.ID, wantErr: "duplicate"},
		{name: "three", response: "SHORTLIST: " + appopts.ID + ", " + billing.ID + ", " + quiet.ID, wantErr: "one to two"},
		{name: "path instead of id", response: "SHORTLIST: internal/appopts", wantErr: "unknown or stale"},
		{name: "id with path", response: "SHORTLIST: " + appopts.ID + " internal/appopts", wantErr: "unknown or stale"},
		{name: "two ids with paths", response: "SHORTLIST: " + quiet.ID + " internal/quiet, " + appopts.ID + " internal/appopts", wantErr: "unknown or stale"},
		{name: "bare number without prefix", response: "SHORTLIST: p001", wantErr: "unknown or stale"},
		{name: "two bare numbers without prefix", response: "SHORTLIST: p001, p002", wantErr: "unknown or stale"},
		{name: "prompt example ids", response: "SHORTLIST: a4b0d53e8c19:p901, a4b0d53e8c19:p902", wantErr: "unknown or stale"},
		{name: "unknown", response: "SHORTLIST: " + inv.Digest[:digestPrefixLen] + ":p999", wantErr: "unknown or stale"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := inv.validateSelection(tc.response)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error = %v, want substring %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("paths = %v, want %v", got, tc.want)
			}
		})
	}

	oldID := appopts.ID
	writeFile(t, filepath.Join(dir, "internal", "appopts", "extra.go"), "package appopts\n\nfunc Extra() {}\n")
	changed, err := collectInventory(dir, inventoryOptions{})
	if err != nil {
		t.Fatalf("collectInventory changed: %v", err)
	}
	if changed.Digest == inv.Digest {
		t.Fatal("inventory digest did not change after source change")
	}
	if _, err := changed.validateSelection("SHORTLIST: " + oldID); err == nil || !strings.Contains(err.Error(), "stale") {
		t.Fatalf("stale ID error = %v, want stale", err)
	}
	newAppopts := packageByPath(t, changed, "internal/appopts")
	if _, err := changed.validateSelection("SHORTLIST: " + newAppopts.ID + ", " + oldID); err == nil || !strings.Contains(err.Error(), "stale") {
		t.Fatalf("mixed inventory IDs error = %v, want stale", err)
	}

	tasks := reviewTasks([]string{"internal/appopts", "internal/billing"})
	if len(tasks) != 2 {
		t.Fatalf("tasks len = %d, want 2", len(tasks))
	}
	if !strings.Contains(tasks[0], "internal/appopts") || strings.Contains(tasks[0], "internal/billing") ||
		!strings.Contains(tasks[1], "internal/billing") || strings.Contains(tasks[1], "internal/appopts") {
		t.Fatalf("review tasks leaked another candidate:\n%v", tasks)
	}
}

func TestCLIOutlineSelectionAndRefusal(t *testing.T) {
	t.Parallel()
	dir := makeModule(t)
	var out, errBuf bytes.Buffer
	if rc := run([]string{"-dir", dir}, &out, &errBuf); rc != 0 {
		t.Fatalf("outline rc=%d stderr=%s", rc, errBuf.String())
	}
	if !strings.Contains(out.String(), "SHORTLIST:") || !strings.Contains(out.String(), "internal/appopts") {
		t.Fatalf("unexpected outline:\n%s", out.String())
	}
	inv, err := collectInventory(dir, inventoryOptions{})
	if err != nil {
		t.Fatalf("collectInventory: %v", err)
	}
	appopts := packageByPath(t, inv, "internal/appopts")

	selectionFile := filepath.Join(t.TempDir(), "response.txt")
	writeFile(t, selectionFile, "analysis\nSHORTLIST: "+appopts.ID+"\n")
	out.Reset()
	errBuf.Reset()
	if rc := run([]string{"-dir", dir, "-selection", selectionFile}, &out, &errBuf); rc != 0 {
		t.Fatalf("selection rc=%d stderr=%s", rc, errBuf.String())
	}
	var tasks []string
	if err := json.Unmarshal(out.Bytes(), &tasks); err != nil {
		t.Fatalf("decode tasks: %v\n%s", err, out.String())
	}
	if len(tasks) != 1 || !strings.Contains(tasks[0], "internal/appopts") {
		t.Fatalf("unexpected tasks: %v", tasks)
	}

	writeFile(t, selectionFile, "SHORTLIST: none\n")
	out.Reset()
	if rc := run([]string{"-dir", dir, "-selection", selectionFile}, &out, &errBuf); rc != 0 || strings.TrimSpace(out.String()) != "[]" {
		t.Fatalf("none rc=%d out=%q stderr=%s", rc, out.String(), errBuf.String())
	}

	writeFile(t, selectionFile, "SHORTLIST: "+inv.Digest[:digestPrefixLen]+":p999\n")
	out.Reset()
	errBuf.Reset()
	if rc := run([]string{"-dir", dir, "-selection", selectionFile}, &out, &errBuf); rc != 2 || out.Len() != 0 {
		t.Fatalf("invalid selection rc=%d out=%q stderr=%s", rc, out.String(), errBuf.String())
	}
	if rc := run([]string{}, &out, &errBuf); rc != 2 {
		t.Fatalf("missing dir rc=%d, want 2", rc)
	}
	if rc := run([]string{"-h"}, &out, &errBuf); rc != 0 {
		t.Fatalf("help rc=%d, want 0", rc)
	}
}
