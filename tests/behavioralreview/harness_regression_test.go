package behavioralreview_test

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runHelperShell(t *testing.T, script string, extraEnv ...string) (string, int) {
	t.Helper()
	testsDir := filepath.Join(repoRoot(t), "tests")
	full := fmt.Sprintf("set -u\n. %q\n. %q\n%s\n",
		filepath.Join(testsDir, "lib.sh"),
		filepath.Join(testsDir, "behavioral_review_lib.sh"),
		script,
	)
	cmd := exec.CommandContext(t.Context(), "sh", "-c", full)
	cmd.Env = append(os.Environ(), extraEnv...)
	out, err := cmd.CombinedOutput()
	if err == nil {
		return string(out), 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return string(out), ee.ExitCode()
	}
	t.Fatalf("run helper shell: %v\n%s", err, out)
	return "", -1
}

func TestBehavioralReviewBuildFreshGek(t *testing.T) {
	setupKit := func(t *testing.T, mainSrc string) (kitDir, decoyPath, sentinel, decoySHA string) {
		t.Helper()
		kitDir = t.TempDir()
		writeFile(t, filepath.Join(kitDir, "go.mod"), "module example.com/fakekit\n\ngo 1.24\n")
		writeFile(t, filepath.Join(kitDir, "kit", "cmd", "gek", "main.go"), mainSrc)
		sentinel = filepath.Join(t.TempDir(), "decoy-hit")
		decoyPath = filepath.Join(kitDir, "bin", "gek")
		decoy := fmt.Sprintf("#!/bin/sh\necho HIT > %q\necho 'gek 0.4.0-stale'\nexit 99\n", sentinel)
		writeFile(t, decoyPath, decoy)
		if err := os.Chmod(decoyPath, 0o755); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256([]byte(decoy))
		return kitDir, decoyPath, sentinel, hex.EncodeToString(sum[:])
	}
	assertDecoyUntouched := func(t *testing.T, decoyPath, sentinel, wantSHA string) {
		t.Helper()
		if _, err := os.Lstat(sentinel); !os.IsNotExist(err) {
			t.Fatalf("stale bin/gek decoy was executed (sentinel exists)")
		}
		got, err := os.ReadFile(decoyPath)
		if err != nil {
			t.Fatalf("decoy missing: %v", err)
		}
		sum := sha256.Sum256(got)
		if hex.EncodeToString(sum[:]) != wantSHA {
			t.Fatalf("stale bin/gek decoy was overwritten")
		}
	}

	t.Run("fresh_offline_build_ignores_stale_decoy", func(t *testing.T) {
		kitDir, decoyPath, sentinel, decoySHA := setupKit(t,
			"package main\nimport \"fmt\"\nfunc main(){ fmt.Println(\"gek fresh-source-build\") }\n")
		scratch := t.TempDir()
		out, rc := runHelperShell(t, fmt.Sprintf(
			"br_build_fresh_gek %q %q || exit $?\nprintf 'GEK=%%s\\nVER=%%s\\n' \"$GEK\" \"$FRESH_GEK_VERSION\"",
			kitDir, scratch), "GOPROXY=off")
		if rc != 0 {
			t.Fatalf("rc=%d, want 0:\n%s", rc, out)
		}
		if !strings.Contains(out, "GEK="+filepath.Join(scratch, "gek")) || !strings.Contains(out, "VER=gek fresh-source-build") {
			t.Fatalf("unexpected fresh build output:\n%s", out)
		}
		assertDecoyUntouched(t, decoyPath, sentinel, decoySHA)
	})

	t.Run("build_failure_returns_setup_error_and_preserves_decoy", func(t *testing.T) {
		kitDir, decoyPath, sentinel, decoySHA := setupKit(t, "package main\nfunc main(){ broken }\n")
		out, rc := runHelperShell(t, fmt.Sprintf("br_build_fresh_gek %q %q", kitDir, t.TempDir()), "GOPROXY=off")
		if rc != 2 || !strings.Contains(out, "SETUP ERROR: failed to build gek") {
			t.Fatalf("want exit 2 + SETUP ERROR, got rc=%d:\n%s", rc, out)
		}
		assertDecoyUntouched(t, decoyPath, sentinel, decoySHA)
	})
}

func TestBehavioralReviewCheckoutStatus(t *testing.T) {
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatalf("git not found: %v", err)
	}
	initGitRepo := func(t *testing.T, dir string) {
		t.Helper()
		writeFile(t, filepath.Join(dir, "README.md"), "ok\n")
		for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"commit", "-q", "-m", "init"}} {
			cmd := exec.CommandContext(t.Context(), realGit, args...)
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@invalid",
				"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@invalid")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}
	}
	wrapGit := func(t *testing.T, target, mode string) string {
		t.Helper()
		binDir := t.TempDir()
		cnt := filepath.Join(t.TempDir(), "cnt")
		script := fmt.Sprintf(`#!/bin/sh
if [ "${1:-}" = "-C" ] && [ "${2:-}" = %q ]; then
	if [ %q = "broken" ]; then echo "broken git" >&2; exit 1; fi
	if [ "${3:-}" = "status" ]; then
		n=0; [ -f %q ] && n=$(cat %q); n=$((n + 1)); printf '%%s' "$n" >%q
		case "%s:$n" in first:1|second:2|both:1|both:2) echo "git status err #$n" >&2; exit 1 ;; esac
	fi
fi
exec %q "$@"
`, target, mode, cnt, cnt, cnt, mode, realGit)
		p := filepath.Join(binDir, "git")
		writeFile(t, p, script)
		if err := os.Chmod(p, 0o755); err != nil {
			t.Fatal(err)
		}
		return "PATH=" + binDir + string(os.PathListSeparator) + os.Getenv("PATH")
	}

	setupTarget := func(t *testing.T, kind string) string {
		t.Helper()
		switch kind {
		case "git":
			d := t.TempDir()
			initGitRepo(t, d)
			return d
		case "worktree":
			base := t.TempDir()
			initGitRepo(t, base)
			wt := filepath.Join(t.TempDir(), "wt")
			cmd := exec.CommandContext(t.Context(), realGit, "-C", base, "worktree", "add", "-q", "-b", "wt-probe", wt)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git worktree add: %v\n%s", err, out)
			}
			return wt
		case "symlink_git":
			realDir := t.TempDir()
			initGitRepo(t, realDir)
			link := filepath.Join(t.TempDir(), "repo-link")
			if err := os.Symlink(realDir, link); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
			return link
		case "nested_archive", "symlink_nested_archive":
			parent := t.TempDir()
			initGitRepo(t, parent)
			arch := filepath.Join(parent, "unpacked-archive")
			writeFile(t, filepath.Join(arch, "README.md"), "archive\n")
			if kind == "nested_archive" {
				return arch
			}
			link := filepath.Join(t.TempDir(), "arch-link")
			if err := os.Symlink(arch, link); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
			return link
		default:
			return t.TempDir()
		}
	}

	cases := []struct {
		name      string
		kind      string
		gitMode   string
		midCmd    string
		wantRC    int
		wantHas   []string
		wantNoHas []string
	}{
		{"normal_checkout", "git", "", "", 0,
			[]string{"PASS replay does not mutate kit checkout", "SUITE PASS check (1 checks)"}, nil},
		{"git_worktree_dotgit_file", "worktree", "", "", 0,
			[]string{"PASS replay does not mutate kit checkout", "SUITE PASS check (1 checks)"},
			[]string{"UNAVAILABLE"}},
		{"symlinked_git_checkout", "symlink_git", "", "", 0,
			[]string{"PASS replay does not mutate kit checkout", "SUITE PASS check (1 checks)"},
			[]string{"UNAVAILABLE"}},
		{"checkout_mutated", "git", "", "echo dirty >\"$KIT/dirty.txt\"", 1,
			[]string{"FAIL replay does not mutate kit checkout", "kit checkout git status changed"},
			[]string{"PASS replay does not mutate kit checkout"}},
		{"first_git_status_failure", "git", "first", "", 1,
			[]string{"FAIL replay does not mutate kit checkout", "pre-replay git status failed (exit 1)"},
			[]string{"PASS replay does not mutate kit checkout", "SUITE PASS"}},
		{"second_git_status_failure", "git", "second", "", 1,
			[]string{"FAIL replay does not mutate kit checkout", "post-replay git status failed (exit 1)"},
			[]string{"PASS replay does not mutate kit checkout", "SUITE PASS"}},
		{"both_git_status_failures", "git", "both", "", 1,
			[]string{"FAIL replay does not mutate kit checkout", "both pre-replay (exit 1) and post-replay (exit 1)"},
			[]string{"PASS replay does not mutate kit checkout", "SUITE PASS"}},
		{"source_archive_no_git", "archive", "", "", 0,
			[]string{"UNAVAILABLE replay does not mutate kit checkout", "SUITE PASS check (0 checks)"},
			[]string{"PASS replay does not mutate kit checkout"}},
		{"nested_archive_inside_parent_repo", "nested_archive", "", "", 0,
			[]string{"UNAVAILABLE replay does not mutate kit checkout", "SUITE PASS check (0 checks)"},
			[]string{"PASS replay does not mutate kit checkout"}},
		{"symlinked_nested_archive", "symlink_nested_archive", "", "", 0,
			[]string{"UNAVAILABLE replay does not mutate kit checkout", "SUITE PASS check (0 checks)"},
			[]string{"PASS replay does not mutate kit checkout"}},
		{"broken_git_without_dotgit", "archive", "broken", "", 1,
			[]string{"FAIL replay does not mutate kit checkout"},
			[]string{"UNAVAILABLE", "PASS replay does not mutate kit checkout"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			kitDir := setupTarget(t, tc.kind)
			var env []string
			if tc.gitMode != "" {
				env = append(env, wrapGit(t, kitDir, tc.gitMode))
			}
			work := t.TempDir()
			script := fmt.Sprintf("KIT=%q\nbr_checkout_status_begin \"$KIT\" %q\n%s\nbr_checkout_status_verify \"$KIT\" %q\nsummary check",
				kitDir, work, tc.midCmd, work)
			out, rc := runHelperShell(t, script, env...)
			if rc != tc.wantRC {
				t.Fatalf("rc=%d, want %d:\n%s", rc, tc.wantRC, out)
			}
			for _, s := range tc.wantHas {
				if !strings.Contains(out, s) {
					t.Errorf("output missing %q:\n%s", s, out)
				}
			}
			for _, s := range tc.wantNoHas {
				if strings.Contains(out, s) {
					t.Errorf("output must not contain %q:\n%s", s, out)
				}
			}
		})
	}
}
