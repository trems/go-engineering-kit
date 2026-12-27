// Command release builds reproducible local release archives for the gek and
// archcheck binaries across darwin/linux × amd64/arm64 and writes a
// SHA256SUMS file. Everything is stdlib and local: no network, no tags, no
// push, no git metadata reads — pass --commit explicitly so builds are
// deterministic.
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	kitversion "github.com/trems/go-engineering-kit/kit/internal/version"
)

const defaultTargets = "darwin/amd64,darwin/arm64,linux/amd64,linux/arm64"

func main() {
	os.Exit(run(context.Background(), os.Args[1:], os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("release", flag.ContinueOnError)
	fs.SetOutput(stderr)
	outFlag := fs.String("out", "dist", "output directory for archives and SHA256SUMS")
	verFlag := fs.String("version", kitversion.Version, "release version stamped into binaries, archive names, and VERSION files")
	commitFlag := fs.String("commit", "unknown", "commit SHA stamped into binaries (pass explicitly; never derived from git)")
	dateFlag := fs.String("date", "1970-01-01T00:00:00Z", "fixed RFC3339 timestamp for reproducible archive headers")
	targetsFlag := fs.String("targets", defaultTargets, "comma-separated os/arch targets to build")
	verifyFlag := fs.Bool("verify", false, "re-read every archive after writing SHA256SUMS and verify checksums")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "release: unexpected argument %q\n", fs.Arg(0))
		return 1
	}
	ver := *verFlag
	if err := validateSafeValue("version", ver); err != nil {
		fmt.Fprintf(stderr, "release: %v\n", err)
		return 1
	}
	if err := validateSafeValue("commit", *commitFlag); err != nil {
		fmt.Fprintf(stderr, "release: %v\n", err)
		return 1
	}
	modTime, err := time.Parse(time.RFC3339, *dateFlag)
	if err != nil {
		fmt.Fprintf(stderr, "release: invalid --date %q: %v\n", *dateFlag, err)
		return 1
	}
	targets, err := parseTargets(*targetsFlag)
	if err != nil {
		fmt.Fprintf(stderr, "release: %v\n", err)
		return 1
	}
	outDir, err := resolveOutDir(*outFlag)
	if err != nil {
		fmt.Fprintf(stderr, "release: %v\n", err)
		return 1
	}
	root, err := findRepoRoot()
	if err != nil {
		fmt.Fprintf(stderr, "release: %v\n", err)
		return 2
	}
	sums := make(map[string]string, len(targets))
	for _, tgt := range targets {
		sum, err := packageTarget(ctx, root, outDir, tgt, ver, *commitFlag, *dateFlag, modTime)
		if err != nil {
			fmt.Fprintf(stderr, "release: %v\n", err)
			return 2
		}
		name := archiveName(ver, tgt)
		sums[name] = sum
		fmt.Fprintf(stdout, "built %s\n", name)
	}
	if err := writeSums(outDir, sums); err != nil {
		fmt.Fprintf(stderr, "release: %v\n", err)
		return 2
	}
	if *verifyFlag {
		if err := verifySums(outDir, sums); err != nil {
			fmt.Fprintf(stderr, "release: %v\n", err)
			return 2
		}
		fmt.Fprintf(stdout, "verified %d archive(s) in %s\n", len(sums), outDir)
	}
	return 0
}

type releaseTarget struct {
	goos, goarch string
}

func archiveName(ver string, tgt releaseTarget) string {
	return fmt.Sprintf("go-engineering-kit_%s_%s_%s.tar.gz", ver, tgt.goos, tgt.goarch)
}

func parseTargets(csv string) ([]releaseTarget, error) {
	seen := make(map[string]bool)
	targets := make([]releaseTarget, 0, len(csv))
	for _, field := range strings.Split(csv, ",") {
		field = strings.TrimSpace(field)
		if field == "" {
			continue
		}
		goos, goarch, ok := strings.Cut(field, "/")
		if !ok || goos == "" || goarch == "" ||
			strings.ContainsAny(goos, "/ \t") || strings.ContainsAny(goarch, "/ \t") {
			return nil, fmt.Errorf("invalid target %q: want <os>/<arch> (e.g. darwin/arm64)", field)
		}
		if seen[field] {
			continue
		}
		seen[field] = true
		targets = append(targets, releaseTarget{goos: goos, goarch: goarch})
	}
	if len(targets) == 0 {
		return nil, errors.New("no build targets given")
	}
	return targets, nil
}

// validateSafeValue restricts version/commit to characters safe for file
// names (no traversal) and -ldflags -X values (no quoting games).
func validateSafeValue(kind, value string) error {
	if value == "" {
		return fmt.Errorf("%s must not be empty", kind)
	}
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
			r == '.', r == '_', r == '-', r == '+':
		default:
			return fmt.Errorf("%s %q contains unsupported character %q (allowed: [A-Za-z0-9._+-])", kind, value, r)
		}
	}
	return nil
}

// resolveOutDir validates and resolves the output directory. It normalizes
// first, then refuses empty paths, any raw ".." element, the filesystem
// root, the current directory, and its parent, plus symlinked or
// non-directory final components. Note: OS-level ancestor symlinks (e.g.
// macOS /var -> /private/var, /tmp -> /private/tmp) are NOT rejected — they
// are resolved via EvalSymlinks so all writes land in one real directory.
// The directory is never deleted or emptied: only the exact release archive
// names and SHA256SUMS are written.
func resolveOutDir(out string) (string, error) {
	if out == "" {
		return "", errors.New("invalid --out \"\": need a dedicated directory")
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("get working directory: %w", err)
	}
	for _, el := range strings.Split(filepath.ToSlash(out), "/") {
		if el == ".." {
			return "", fmt.Errorf("invalid --out %q: '..' traversal is not allowed", out)
		}
	}
	abs, err := filepath.Abs(out) // Abs also cleans
	if err != nil {
		return "", fmt.Errorf("resolve --out: %w", err)
	}
	if abs == string(filepath.Separator) {
		return "", fmt.Errorf("invalid --out %q: refusing to write to the filesystem root", out)
	}
	if abs == cwd || abs == filepath.Dir(cwd) {
		return "", fmt.Errorf("invalid --out %q: need a dedicated directory (refusing to write into %s)", out, abs)
	}
	if info, err := os.Lstat(abs); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("--out %q is a symlink: refusing to follow it", out)
		}
		if !info.IsDir() {
			return "", fmt.Errorf("--out %q exists and is not a directory", out)
		}
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return "", fmt.Errorf("create --out %q: %w", out, err)
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("resolve --out: %w", err)
	}
	return resolved, nil
}

// writeFileAtomic refuses to replace anything that is not a regular file, so
// a pre-existing symlink or directory at an output name fails loudly instead
// of being clobbered or followed outside the output directory. The content is
// staged to a fresh temp file in the destination directory and atomically
// renamed, so a crashed run never leaves a truncated archive or SHA256SUMS.
func writeFileAtomic(dest string, data []byte, perm os.FileMode) error {
	if info, err := os.Lstat(dest); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return fmt.Errorf("refusing to write %s: not a regular file", filepath.Base(dest))
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("stat %s: %w", filepath.Base(dest), err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".release-stage-*")
	if err != nil {
		return fmt.Errorf("stage %s: %w", filepath.Base(dest), err)
	}
	tmpName := tmp.Name()
	cleanup := func(cause error) error {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return cause
	}
	if _, err := tmp.Write(data); err != nil {
		return cleanup(fmt.Errorf("write %s: %w", filepath.Base(dest), err))
	}
	if err := tmp.Chmod(perm); err != nil {
		return cleanup(fmt.Errorf("chmod %s: %w", filepath.Base(dest), err))
	}
	if err := tmp.Close(); err != nil {
		return cleanup(fmt.Errorf("close %s: %w", filepath.Base(dest), err))
	}
	if err := os.Rename(tmpName, dest); err != nil {
		return cleanup(fmt.Errorf("rename %s: %w", filepath.Base(dest), err))
	}
	return nil
}

func findRepoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("get working directory: %w", err)
	}
	for {
		if isRepoRoot(dir) {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("go-engineering-kit repository root not found (expected kit/cmd/gek and archcheck/go.mod); run from a checkout")
		}
		dir = parent
	}
}

func isRepoRoot(dir string) bool {
	for _, marker := range []string{"kit/cmd/gek/main.go", "archcheck/go.mod"} {
		if _, err := os.Stat(filepath.Join(dir, marker)); err != nil {
			return false
		}
	}
	return true
}

func buildEnv(goos, goarch string) []string {
	env := make([]string, 0, len(os.Environ())+5)
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		switch key {
		case "GOOS", "GOARCH", "CGO_ENABLED", "GOWORK", "GOFLAGS",
			// Architecture/experiment and toolchain selectors change codegen
			// or trigger network downloads; strip them and pin local.
			"GOAMD64", "GOARM64", "GOARM", "GOEXPERIMENT", "GOTOOLCHAIN",
			// GOENV points at a user config file whose GOFLAGS/GOEXPERIMENT
			// would leak into builds; disable it instead.
			"GOENV":
			continue
		}
		env = append(env, kv)
	}
	return append(env, "CGO_ENABLED=0", "GOOS="+goos, "GOARCH="+goarch, "GOWORK=off", "GOTOOLCHAIN=local", "GOENV=off")
}

func ldflagsKit(ver, commit, date string) string {
	return fmt.Sprintf("-s -w -buildid= "+
		"-X github.com/trems/go-engineering-kit/kit/internal/version.Version=%s "+
		"-X github.com/trems/go-engineering-kit/kit/internal/version.Commit=%s "+
		"-X github.com/trems/go-engineering-kit/kit/internal/version.Date=%s",
		ver, commit, date)
}

func ldflagsArchcheck(ver, commit, date string) string {
	return fmt.Sprintf("-s -w -buildid= -X main.version=%s -X main.commit=%s -X main.date=%s", ver, commit, date)
}

func buildBinary(ctx context.Context, dir string, env []string, output, ldflags, pkg string) error {
	cmd := exec.CommandContext(ctx, "go", "build", "-trimpath", "-buildvcs=false", "-ldflags", ldflags, "-o", output, pkg)
	cmd.Dir = dir
	cmd.Env = env
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("go build %s in %s: %w\n%s", pkg, dir, err, out)
	}
	return nil
}

type entry struct {
	name    string
	mode    int64
	content []byte
	isDir   bool
}

// packageTarget cross-builds gek and archcheck for one target and writes the
// archive into outDir; it returns the archive's SHA-256 hex digest.
func packageTarget(ctx context.Context, root, outDir string, tgt releaseTarget, ver, commit, date string, modTime time.Time) (string, error) {
	tmp, err := os.MkdirTemp("", "gek-release-")
	if err != nil {
		return "", fmt.Errorf("create temp build dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()

	env := buildEnv(tgt.goos, tgt.goarch)
	gekBin := filepath.Join(tmp, "gek")
	if err := buildBinary(ctx, root, env, gekBin, ldflagsKit(ver, commit, date), "./kit/cmd/gek"); err != nil {
		return "", err
	}
	archBin := filepath.Join(tmp, "archcheck")
	archcheckRoot := filepath.Join(root, "archcheck")
	if err := buildBinary(ctx, archcheckRoot, env, archBin, ldflagsArchcheck(ver, commit, date), "./cmd/archcheck"); err != nil {
		return "", err
	}
	gekData, err := os.ReadFile(gekBin)
	if err != nil {
		return "", fmt.Errorf("read built gek: %w", err)
	}
	archData, err := os.ReadFile(archBin)
	if err != nil {
		return "", fmt.Errorf("read built archcheck: %w", err)
	}

	prefix := strings.TrimSuffix(archiveName(ver, tgt), ".tar.gz")
	versionFile := fmt.Sprintf("version=%s\ncommit=%s\ntarget=%s/%s\nsupported_go=%s\nsupported_golangci_lint=%s\nsupported_archcheck=%s\n",
		ver, commit, tgt.goos, tgt.goarch,
		kitversion.SupportedGo, kitversion.SupportedGolangciLint, ver)
	entries := []entry{
		{name: prefix + "/", mode: 0o755, isDir: true},
		{name: prefix + "/VERSION", mode: 0o644, content: []byte(versionFile)},
		{name: prefix + "/archcheck", mode: 0o755, content: archData},
		{name: prefix + "/gek", mode: 0o755, content: gekData},
	}
	var buf bytes.Buffer
	if err := writeTarGz(&buf, entries, modTime); err != nil {
		return "", err
	}
	sum := sha256.Sum256(buf.Bytes())
	name := archiveName(ver, tgt)
	if err := writeFileAtomic(filepath.Join(outDir, name), buf.Bytes(), 0o644); err != nil {
		return "", err
	}
	return hex.EncodeToString(sum[:]), nil
}

// writeTarGz produces a byte-identical container for identical inputs: sorted
// entry names, fixed timestamps, zeroed ownership, USTAR format, and a
// stripped gzip header with unknown OS byte.
func writeTarGz(w io.Writer, entries []entry, modTime time.Time) error {
	sorted := make([]entry, len(entries))
	copy(sorted, entries)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].name < sorted[j].name })

	gz, err := gzip.NewWriterLevel(w, gzip.BestCompression)
	if err != nil {
		return fmt.Errorf("gzip writer: %w", err)
	}
	gz.Name = ""
	gz.ModTime = time.Time{}
	gz.OS = 255
	tw := tar.NewWriter(gz)
	for _, e := range sorted {
		hdr := &tar.Header{
			Typeflag:   tar.TypeReg,
			Name:       e.name,
			Mode:       e.mode,
			Size:       int64(len(e.content)),
			ModTime:    modTime,
			AccessTime: time.Time{},
			ChangeTime: time.Time{},
			Uid:        0,
			Gid:        0,
			Uname:      "",
			Gname:      "",
			Format:     tar.FormatUSTAR,
		}
		if e.isDir {
			hdr.Typeflag = tar.TypeDir
			hdr.Size = 0
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return fmt.Errorf("tar header %s: %w", e.name, err)
		}
		if !e.isDir {
			if _, err := tw.Write(e.content); err != nil {
				return fmt.Errorf("tar content %s: %w", e.name, err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		return fmt.Errorf("close tar: %w", err)
	}
	if err := gz.Close(); err != nil {
		return fmt.Errorf("close gzip: %w", err)
	}
	return nil
}

func writeSums(outDir string, sums map[string]string) error {
	var b strings.Builder
	for _, name := range sortedKeys(sums) {
		fmt.Fprintf(&b, "%s  %s\n", sums[name], name)
	}
	return writeFileAtomic(filepath.Join(outDir, "SHA256SUMS"), []byte(b.String()), 0o644)
}

// verifySums re-reads the on-disk SHA256SUMS (not the in-memory map) and
// verifies every listed archive against both the file and the expected sums,
// so tampering with the archives or SHA256SUMS is detected even if both are
// replaced coherently. Stale go-engineering-kit_*.tar.gz cohabitants in outDir
// also fail verify; unrelated files are ignored.
func verifySums(outDir string, expected map[string]string) error {
	data, err := os.ReadFile(filepath.Join(outDir, "SHA256SUMS"))
	if err != nil {
		return fmt.Errorf("read SHA256SUMS: %w", err)
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(lines) != len(expected) {
		return fmt.Errorf("SHA256SUMS has %d entries, want %d (file truncated or modified?)", len(lines), len(expected))
	}
	seen := make(map[string]bool, len(expected))
	for _, line := range lines {
		want, name, ok := strings.Cut(line, "  ")
		if !ok || want == "" || name == "" || strings.Contains(name, "/") {
			return fmt.Errorf("malformed SHA256SUMS line %q", line)
		}
		exp, known := expected[name]
		if !known || seen[name] {
			return fmt.Errorf("SHA256SUMS lists unexpected or duplicate archive %q", name)
		}
		seen[name] = true
		archive, err := os.ReadFile(filepath.Join(outDir, name))
		if err != nil {
			return fmt.Errorf("verify %s: %w", name, err)
		}
		got := sha256.Sum256(archive)
		if hex.EncodeToString(got[:]) != want || want != exp {
			return fmt.Errorf("checksum mismatch for %s (archive or SHA256SUMS modified after writing?)", name)
		}
	}
	entries, err := os.ReadDir(outDir)
	if err != nil {
		return fmt.Errorf("read output directory: %w", err)
	}
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, "go-engineering-kit_") && strings.HasSuffix(name, ".tar.gz") {
			if _, ok := expected[name]; !ok {
				return fmt.Errorf("unexpected archive %q in output directory (stale file from another run?)", name)
			}
		}
	}
	return nil
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
