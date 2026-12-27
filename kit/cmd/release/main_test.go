package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseTargets(t *testing.T) {
	cases := []struct {
		name    string
		csv     string
		want    []releaseTarget
		wantErr string
	}{
		{"default", "darwin/amd64,darwin/arm64,linux/amd64,linux/arm64",
			[]releaseTarget{{"darwin", "amd64"}, {"darwin", "arm64"}, {"linux", "amd64"}, {"linux", "arm64"}}, ""},
		{"spaces trimmed", " darwin/arm64 , linux/amd64 ", []releaseTarget{{"darwin", "arm64"}, {"linux", "amd64"}}, ""},
		{"dedup", "linux/amd64,linux/amd64", []releaseTarget{{"linux", "amd64"}}, ""},
		{"missing slash", "darwin", nil, "invalid target"},
		{"empty os", "/amd64", nil, "invalid target"},
		{"empty arch", "darwin/", nil, "invalid target"},
		{"extra slash", "darwin/arm64/extra", nil, "invalid target"},
		{"only commas", ",,", nil, "no build targets"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseTargets(tc.csv)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("parseTargets(%q) error = %v, want containing %q", tc.csv, err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("got %v, want %v", got, tc.want)
				}
			}
		})
	}
}

func TestValidateSafeValue(t *testing.T) {
	for _, good := range []string{"0.4.0-dev", "abc1234", "v1.0.0+build.1", "x_y-z"} {
		if err := validateSafeValue("value", good); err != nil {
			t.Errorf("validateSafeValue(%q) = %v, want nil", good, err)
		}
	}
	for _, bad := range []string{"", "../evil", "a/b", "a b", "a;b", "a$b", `a"b`} {
		if err := validateSafeValue("value", bad); err == nil {
			t.Errorf("validateSafeValue(%q) = nil, want error", bad)
		}
	}
}

func TestWriteTarGzDeterministic(t *testing.T) {
	modTime := time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC)
	entries := []entry{
		{name: "go-engineering-kit_0.4.0-test_darwin_arm64/", mode: 0o755, isDir: true},
		{name: "go-engineering-kit_0.4.0-test_darwin_arm64/VERSION", mode: 0o644, content: []byte("version=0.4.0-test\n")},
		{name: "go-engineering-kit_0.4.0-test_darwin_arm64/archcheck", mode: 0o755, content: bytes.Repeat([]byte{0xAB}, 4096)},
		{name: "go-engineering-kit_0.4.0-test_darwin_arm64/gek", mode: 0o755, content: bytes.Repeat([]byte{0xCD}, 8192)},
	}
	// Shuffle input order: the writer must sort and still be identical.
	reversed := []entry{entries[3], entries[2], entries[1], entries[0]}

	var first, second bytes.Buffer
	if err := writeTarGz(&first, entries, modTime); err != nil {
		t.Fatalf("writeTarGz: %v", err)
	}
	if err := writeTarGz(&second, reversed, modTime); err != nil {
		t.Fatalf("writeTarGz (reversed): %v", err)
	}
	if !bytes.Equal(first.Bytes(), second.Bytes()) {
		t.Fatal("tar.gz output differs between runs")
	}

	sum := sha256.Sum256(first.Bytes())
	if hex.EncodeToString(sum[:]) == "" {
		t.Fatal("empty digest")
	}

	// Lock the container contract: sorted names, modes, zeroed ids, USTAR.
	gzr, err := gzip.NewReader(bytes.NewReader(first.Bytes()))
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	tr := tar.NewReader(gzr)
	wantModes := map[string]int64{
		"go-engineering-kit_0.4.0-test_darwin_arm64/":          0o755,
		"go-engineering-kit_0.4.0-test_darwin_arm64/VERSION":   0o644,
		"go-engineering-kit_0.4.0-test_darwin_arm64/archcheck": 0o755,
		"go-engineering-kit_0.4.0-test_darwin_arm64/gek":       0o755,
	}
	var names []string
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("read tar: %v", err)
		}
		names = append(names, hdr.Name)
		if hdr.Mode != wantModes[hdr.Name] {
			t.Errorf("%s: mode = %o, want %o", hdr.Name, hdr.Mode, wantModes[hdr.Name])
		}
		if hdr.Uid != 0 || hdr.Gid != 0 || hdr.Uname != "" || hdr.Gname != "" {
			t.Errorf("%s: ownership not zeroed: %+v", hdr.Name, hdr)
		}
		if !hdr.ModTime.Equal(modTime) {
			t.Errorf("%s: ModTime = %v, want fixed %v", hdr.Name, hdr.ModTime, modTime)
		}
	}
	for i := 1; i < len(names); i++ {
		if names[i-1] >= names[i] {
			t.Errorf("entries not sorted: %v", names)
		}
	}

	gzHeader := first.Bytes()[:10]
	if osByte := gzHeader[9]; osByte != 255 {
		t.Errorf("gzip OS byte = %d, want 255 (unknown)", osByte)
	}
}

func TestSumsFormatAndVerify(t *testing.T) {
	outDir := t.TempDir()
	sums := map[string]string{
		"go-engineering-kit_0.4.0-test_linux_amd64.tar.gz":  "aaaa",
		"go-engineering-kit_0.4.0-test_darwin_arm64.tar.gz": "bbbb",
	}
	for name, want := range sums {
		sum := sha256.Sum256([]byte(name))
		sums[name] = hex.EncodeToString(sum[:])
		_ = want
		if err := os.WriteFile(filepath.Join(outDir, name), []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := writeSums(outDir, sums); err != nil {
		t.Fatalf("writeSums: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(outDir, "SHA256SUMS"))
	if err != nil {
		t.Fatal(err)
	}
	// Exact sha256sum -c format: "<hex>  <name>\n", sorted by filename.
	darwin := "go-engineering-kit_0.4.0-test_darwin_arm64.tar.gz"
	linux := "go-engineering-kit_0.4.0-test_linux_amd64.tar.gz"
	want := hexOf(t, darwin) + "  " + darwin + "\n" + hexOf(t, linux) + "  " + linux + "\n"
	if string(data) != want {
		t.Fatalf("SHA256SUMS =\n%s\nwant:\n%s", data, want)
	}

	if err := verifySums(outDir, sums); err != nil {
		t.Fatalf("verifySums on untouched archives: %v", err)
	}

	// Tamper with one archive: verification must fail closed.
	victim := filepath.Join(outDir, "go-engineering-kit_0.4.0-test_linux_amd64.tar.gz")
	if err := os.WriteFile(victim, []byte("tampered"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := verifySums(outDir, sums); err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("verifySums on tampered archive = %v, want checksum mismatch error", err)
	}

	// Tamper with SHA256SUMS itself: re-reading the file must catch it.
	if err := writeSums(outDir, sums); err != nil {
		t.Fatal(err)
	}
	sumsPath := filepath.Join(outDir, "SHA256SUMS")
	forged := strings.Replace(string(readArchive(t, sumsPath)), hexOf(t, darwin), hexOf(t, "forged"), 1)
	if err := os.WriteFile(sumsPath, []byte(forged), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := verifySums(outDir, sums); err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("verifySums on forged SHA256SUMS = %v, want checksum mismatch error", err)
	}
	// A coherent forgery replacing both archive and SHA256SUMS must still fail
	// against the expected in-memory sums.
	if err := writeSums(outDir, sums); err != nil {
		t.Fatal(err)
	}
	coherent := []byte("coherently forged archive")
	if err := os.WriteFile(victim, coherent, 0o644); err != nil {
		t.Fatal(err)
	}
	coherentSum := sha256.Sum256(coherent)
	lines := strings.Split(strings.TrimRight(string(readArchive(t, sumsPath)), "\n"), "\n")
	for i, line := range lines {
		if strings.HasSuffix(line, "  "+filepath.Base(victim)) {
			lines[i] = hex.EncodeToString(coherentSum[:]) + "  " + filepath.Base(victim)
		}
	}
	if err := os.WriteFile(sumsPath, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := verifySums(outDir, sums); err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("verifySums on coherent forgery = %v, want checksum mismatch error", err)
	}
	// Unexpected archive names with a matching entry count must fail too.
	other := filepath.Join(outDir, "other.tar.gz")
	if err := os.WriteFile(other, []byte("other"), 0o644); err != nil {
		t.Fatal(err)
	}
	otherSum := sha256.Sum256([]byte("other"))
	wrongNames := hexOf(t, darwin) + "  " + darwin + "\n" + hex.EncodeToString(otherSum[:]) + "  other.tar.gz\n"
	if err := os.WriteFile(sumsPath, []byte(wrongNames), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := verifySums(outDir, sums); err == nil || !strings.Contains(err.Error(), "unexpected") {
		t.Fatalf("verifySums on unexpected archive name = %v, want unexpected-archive error", err)
	}
	// Restore original archives/sums, then check truncated SHA256SUMS.
	if err := os.WriteFile(victim, []byte("go-engineering-kit_0.4.0-test_linux_amd64.tar.gz"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(other); err != nil {
		t.Fatal(err)
	}
	if err := writeSums(outDir, sums); err != nil {
		t.Fatal(err)
	}
	if err := verifySums(outDir, sums); err != nil {
		t.Fatalf("verifySums after restore: %v", err)
	}
	// Unrelated files are ignored, but stale kit-named archives fail verify.
	unrelated := filepath.Join(outDir, "foo.tar.gz")
	if err := os.WriteFile(unrelated, []byte("unrelated"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := verifySums(outDir, sums); err != nil {
		t.Fatalf("verifySums with unrelated foo.tar.gz: %v", err)
	}
	if got := string(readArchive(t, unrelated)); got != "unrelated" {
		t.Fatalf("verifySums modified unrelated foo.tar.gz: %q", got)
	}
	stale := filepath.Join(outDir, "go-engineering-kit_old.tar.gz")
	if err := os.WriteFile(stale, []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := verifySums(outDir, sums); err == nil || !strings.Contains(err.Error(), "unexpected archive") {
		t.Fatalf("verifySums with stale kit archive = %v, want unexpected-archive error", err)
	}
	if got := string(readArchive(t, stale)); got != "stale" {
		t.Fatalf("verifySums modified stale archive: %q", got)
	}
	if err := os.Remove(stale); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(unrelated); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sumsPath, []byte("deadbeef  "+darwin+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := verifySums(outDir, sums); err == nil || !strings.Contains(err.Error(), "want 2") {
		t.Fatalf("verifySums on truncated SHA256SUMS = %v, want entry-count error", err)
	}
}

func hexOf(t *testing.T, s string) string {
	t.Helper()
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func TestResolveOutDir(t *testing.T) {
	t.Run("rejects empty and current dirs", func(t *testing.T) {
		for _, bad := range []string{"", ".", "./", "dist/..", "../.", ".."} {
			if _, err := resolveOutDir(bad); err == nil {
				t.Errorf("resolveOutDir(%q) = nil error, want refusal", bad)
			}
		}
	})
	t.Run("rejects root", func(t *testing.T) {
		if _, err := resolveOutDir(string(filepath.Separator)); err == nil {
			t.Error("resolveOutDir(/) = nil error, want refusal")
		}
	})
	t.Run("rejects symlink final component", func(t *testing.T) {
		base := t.TempDir()
		link := filepath.Join(base, "link")
		if err := os.Symlink(t.TempDir(), link); err != nil {
			t.Fatal(err)
		}
		if _, err := resolveOutDir(link); err == nil {
			t.Error("resolveOutDir(symlink) = nil error, want refusal")
		}
	})
	t.Run("rejects non-directory", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "file")
		if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := resolveOutDir(file); err == nil {
			t.Error("resolveOutDir(file) = nil error, want refusal")
		}
	})
	t.Run("creates and resolves fresh dir", func(t *testing.T) {
		got, err := resolveOutDir(filepath.Join(t.TempDir(), "dist", "nested"))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if info, err := os.Stat(got); err != nil || !info.IsDir() {
			t.Fatalf("resolved %q is not a directory: %v", got, err)
		}
	})
}

func TestWriteFileAtomic(t *testing.T) {
	dir := t.TempDir()
	reg := filepath.Join(dir, "regular")
	if err := os.WriteFile(reg, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomic(reg, []byte("new"), 0o644); err != nil {
		t.Fatalf("writeFileAtomic on regular file: %v", err)
	}
	if got, _ := os.ReadFile(reg); string(got) != "new" {
		t.Errorf("regular file not overwritten: %q", got)
	}

	link := filepath.Join(dir, "link")
	if err := os.Symlink(reg, link); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomic(link, []byte("evil"), 0o644); err == nil {
		t.Error("writeFileAtomic followed a symlink, want refusal")
	}
	if got, _ := os.ReadFile(reg); string(got) != "new" {
		t.Errorf("symlink clobbered the target file: %q", got)
	}

	// No staging leftovers on success.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".release-stage-") {
			t.Errorf("staging file left behind: %s", e.Name())
		}
	}
}

// TestBuildEnvDisablesGoEnvConfig pins that caller env and `go env -w`
// settings (GOFLAGS/GOEXPERIMENT in GOENV) cannot leak into release builds.
func TestBuildEnvDisablesGoEnvConfig(t *testing.T) {
	goenv := filepath.Join(t.TempDir(), "goenv")
	if err := os.WriteFile(goenv, []byte("GOFLAGS=-tags=hostile\nGOEXPERIMENT=fieldtrack\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOENV", goenv)
	t.Setenv("GOFLAGS", "-tags=hostile")
	t.Setenv("GOEXPERIMENT", "fieldtrack")
	t.Setenv("GOOS", "windows")
	t.Setenv("GOARCH", "386")
	t.Setenv("CGO_ENABLED", "1")
	t.Setenv("GOWORK", "/tmp/forbidden.work")
	t.Setenv("GOTOOLCHAIN", "go1.99.0")

	env := buildEnv("linux", "amd64")
	want := map[string]string{
		"GOENV": "off", "GOFLAGS": "", "GOEXPERIMENT": "", "GOOS": "linux", "GOARCH": "amd64",
		"CGO_ENABLED": "0", "GOWORK": "off", "GOTOOLCHAIN": "local",
	}
	seen := map[string]string{}
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		if _, dup := seen[k]; dup && (k == "GOENV" || k == "GOFLAGS" || k == "GOEXPERIMENT" || k == "GOOS" || k == "GOARCH" || k == "CGO_ENABLED" || k == "GOWORK" || k == "GOTOOLCHAIN") {
			t.Errorf("duplicate env key %s in buildEnv", k)
		}
		seen[k] = v
	}
	for k, v := range want {
		got, ok := seen[k]
		if k == "GOFLAGS" || k == "GOEXPERIMENT" {
			if ok {
				t.Errorf("buildEnv inherited %s=%q, want it absent", k, got)
			}
			continue
		}
		if !ok || got != v {
			t.Errorf("buildEnv[%s] = %q (present=%v), want %q", k, got, ok, v)
		}
	}

	// Prove the pinned env actually neutralizes the GOENV file for the go tool.
	cmd := exec.CommandContext(t.Context(), "go", "env", "GOFLAGS", "GOEXPERIMENT")
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go env with buildEnv: %v\n%s", err, out)
	}
	if strings.TrimSpace(string(out)) != "" {
		t.Fatalf("go env leaked GOENV settings through buildEnv:\n%s", out)
	}
}

// TestRunFailClosed covers usage/validation paths that need no builds.
func TestRunFailClosed(t *testing.T) {
	ctx := context.Background()
	out := t.TempDir()
	cases := []struct {
		name string
		args []string
		want int
	}{
		{"bad targets", []string{"--targets", "bogus", "--out", out}, 1},
		{"bad date", []string{"--date", "not-a-date", "--out", out}, 1},
		{"bad version chars", []string{"--version", "../evil", "--out", out}, 1},
		{"bad commit chars", []string{"--commit", "a b", "--out", out}, 1},
		{"dangerous out", []string{"--out", "."}, 1},
		{"unexpected arg", []string{"extra", "--out", out}, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := run(ctx, tc.args, &stdout, &stderr); code != tc.want {
				t.Fatalf("run exit = %d, want %d\nstdout:\n%s\nstderr:\n%s", code, tc.want, stdout.String(), stderr.String())
			}
		})
	}
}

// TestReleaseReproducibleAcrossSourceCopies builds one target from two
// different copies of the source tree at different absolute paths and asserts
// byte-identical archives and SHA256SUMS (proves -trimpath/-buildvcs=false
// path independence end to end).
func TestReleaseReproducibleAcrossSourceCopies(t *testing.T) {
	if testing.Short() {
		t.Skip("builds gek and archcheck twice (~10-20s)")
	}
	srcRoot, err := findRepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	tgt := releaseTarget{goos: "linux", goarch: "amd64"}
	ver, commit, date := "0.4.0-test", "abc1234", "2026-01-01T00:00:00Z"
	modTime := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	roots := make([]string, 2)
	sumsData := make([][]byte, 2)
	for i := range roots {
		tree := filepath.Join(t.TempDir(), "src")
		copySourceTree(t, srcRoot, tree)
		roots[i] = tree
		outDir := filepath.Join(t.TempDir(), "dist")
		// The CLI creates --out via resolveOutDir; mirror that here.
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := packageTarget(ctx, tree, outDir, tgt, ver, commit, date, modTime); err != nil {
			t.Fatalf("packageTarget copy %d: %v", i, err)
		}
		name := archiveName(ver, tgt)
		archiveSum := sha256.Sum256(readArchive(t, filepath.Join(outDir, name)))
		sum := map[string]string{name: hex.EncodeToString(archiveSum[:])}
		if err := writeSums(outDir, sum); err != nil {
			t.Fatal(err)
		}
		sumsData[i] = readArchive(t, filepath.Join(outDir, "SHA256SUMS"))
	}
	if !bytes.Equal(sumsData[0], sumsData[1]) {
		t.Fatalf("SHA256SUMS differ between source copies:\ncopy 1: %s\ncopy 2: %s", sumsData[0], sumsData[1])
	}
	t.Logf("byte-identical SHA256SUMS from two source trees:\n%s", sumsData[0])
}

// TestVersionInjectionSetsBothVersionAndSupportedArchcheck builds a probe
// binary that prints version.Current() and proves one `-ldflags -X` of
// Version updates BOTH version and supported.archcheck (a const there would
// make -ldflags -X a silent no-op).
func TestVersionInjectionSetsBothVersionAndSupportedArchcheck(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a probe binary")
	}
	root, err := findRepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	pkgDir := filepath.Join(root, "kit", "cmd", "release")
	probeDir, err := os.MkdirTemp(pkgDir, "probe-")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(probeDir) }()
	probeMain := "package main\n\nimport (\n\t\"fmt\"\n\n\t\"github.com/trems/go-engineering-kit/kit/internal/version\"\n)\n\nfunc main() {\n\tinfo := version.Current()\n\tfmt.Printf(\"%s %s\\n\", info.Version, info.Supported.Archcheck)\n}\n"
	if err := os.WriteFile(filepath.Join(probeDir, "main.go"), []byte(probeMain), 0o644); err != nil {
		t.Fatal(err)
	}

	build := func(ldflags string) string {
		t.Helper()
		bin := filepath.Join(t.TempDir(), "probe")
		args := []string{"build", "-o", bin}
		if ldflags != "" {
			args = append(args, "-ldflags", ldflags)
		}
		args = append(args, "./"+filepath.Base(probeDir))
		cmd := exec.CommandContext(t.Context(), "go", args...)
		cmd.Dir = pkgDir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("go build probe: %v\n%s", err, out)
		}
		out, err := exec.CommandContext(t.Context(), bin).CombinedOutput()
		if err != nil {
			t.Fatalf("run probe: %v\n%s", err, out)
		}
		return strings.TrimSpace(string(out))
	}

	if got := build(""); got != "0.4.0-dev 0.4.0-dev" {
		t.Errorf("default build = %q, want %q", got, "0.4.0-dev 0.4.0-dev")
	}
	got := build("-X github.com/trems/go-engineering-kit/kit/internal/version.Version=v0.4.0-test")
	if got != "v0.4.0-test v0.4.0-test" {
		t.Errorf("injected build = %q, want version AND supported.archcheck both %q", got, "v0.4.0-test")
	}
}

func readArchive(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// copySourceTree copies the minimal build inputs (root module files, kit,
// archcheck, embedded assets) into dst, skipping VCS and build output.
func copySourceTree(t *testing.T, srcRoot, dst string) {
	t.Helper()
	for _, name := range []string{"go.mod", "go.sum", "assets.go"} {
		copyFile(t, filepath.Join(srcRoot, name), filepath.Join(dst, name))
	}
	for _, dir := range []string{"kit", "archcheck", "profiles", "templates"} {
		if err := os.CopyFS(filepath.Join(dst, dir), os.DirFS(filepath.Join(srcRoot, dir))); err != nil {
			t.Fatalf("copy %s: %v", dir, err)
		}
	}
}

func copyFile(t *testing.T, src, dst string) {
	t.Helper()
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, data, 0o644); err != nil {
		t.Fatal(err)
	}
}
