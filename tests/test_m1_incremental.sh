#!/bin/sh
# test_m1_incremental.sh - M1 shell-fallback incremental regression tests:
#   1. filenames with spaces (a b.go) are detected and matched cleanly
#   2. user git config (color.ui=always) cannot corrupt diff parsing
#   3. pure cross-directory rename (plain/x.go -> domain/x.go) flags ARCH004
#      in the destination (normal and --whole-files modes)
#   4. rename with an added lint issue is flagged
#   5. deletions: clean deletion exits 0; broken deletion (undefined: F)
#      exits 2 via the typecheck guard; never "nothing to check"
#   6. go.mod-only change runs the checks instead of short-circuiting
#   7. staged error undone in the working tree exits 0 (worktree snapshot)
#   8. positive control: clean edit to "a b.go" exits 0
#   9. C-quoted paths (tab/quote filenames) fail closed with exit 2
#  10. leading-dash (-dash.go) fails closed; colon (a:b.go) is matched
#  11. rename to non-.go / go.mod -> *.bak fails closed (never silent pass)
#  12. committed diffs (--base HEAD~1): rename flags ARCH004, deletion exits 2
#  13. non-root --dir ignores changes outside the module directory
#  14. same-dir pure rename / deletion-only edit: normal mode never matches,
#      --whole-files matches (line-mode semantics)
# Every scenario runs the POSIX shell fallback: a temp kit copy WITHOUT
# bin/kit-engine plus PATH isolation (same as test_m0_reliability.sh), so the
# suite stays valid and deterministic once bin/kit-engine is built.
set -u

TESTS_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
KIT_ROOT=$(CDPATH= cd -- "$TESTS_DIR/.." && pwd)
# shellcheck source=tests/lib.sh
. "$TESTS_DIR/lib.sh"

command -v go >/dev/null 2>&1 || { echo "go not found" >&2; exit 1; }
command -v golangci-lint >/dev/null 2>&1 || { echo "golangci-lint not found" >&2; exit 1; }

WORK=$(tmpdir)
trap 'rm -rf "$WORK"' EXIT INT TERM

# Force the shell fallback: PATH shim without kit-engine (m0 pattern).
if command -v kit-engine >/dev/null 2>&1; then
	SHIMBIN="$WORK/pathshim"
	mkdir -p "$SHIMBIN"
	for _b in go golangci-lint git make; do
		ln -s "$(command -v "$_b")" "$SHIMBIN/$_b" || { echo "shim: cannot link $_b" >&2; exit 1; }
	done
	PATH="$SHIMBIN:/usr/bin:/bin"
	export PATH
	if command -v kit-engine >/dev/null 2>&1; then
		echo "kit-engine still reachable after PATH isolation; fallback untestable" >&2
		exit 1
	fi
fi

# Temp kit root without bin/: scripts derive their kit root from their own
# location, so delegation is impossible here regardless of later builds.
TMKKIT="$WORK/kit"
mkdir -p "$TMKKIT"
cp -R "$KIT_ROOT/scripts" "$TMKKIT/scripts"
cp -R "$KIT_ROOT/profiles" "$TMKKIT/profiles"
CHECK_CHANGES="$TMKKIT/scripts/check-changes.sh"

# PLAINCFG: errcheck only (silent on blank imports, so archcheck scenarios
# are decided by archcheck alone).
PLAINCFG="$WORK/plain.golangci.yml"
cat >"$PLAINCFG" <<'EOF'
version: "2"
linters:
  default: none
  enable:
    - errcheck
EOF

# archcheck binary built into $WORK so the repo's bin/ is never touched.
ARCHCHECK="$WORK/archcheck-bin"
if [ ! -x "$ARCHCHECK" ]; then
	( cd "$KIT_ROOT/archcheck" && go build -o "$ARCHCHECK" ./cmd/archcheck ) \
		|| { echo "archcheck build failed" >&2; exit 1; }
fi

# BOUNDARY_YAML: ARCH004 domainboundary rule; packages under domain/ must not
# import net/http (shape copied from archcheck analyzer testdata configs).
BOUNDARY_YAML="$WORK/archcheck-domain.yaml"
cat >"$BOUNDARY_YAML" <<'EOF'
version: 1
exclude_generated: true
protected_packages:
  - "**/domain"
  - "**/domain/**"
ctorbypass:
  enabled: false
crossconv:
  enabled: false
domainfields:
  enabled: false
boundaries:
  - name: "domain-no-infra"
    from:
      - "**/domain"
      - "**/domain/**"
    deny_imports: ["net/http"]
    reason: "domain must not import transport"
  - name: "plain-no-infra"
    from:
      - "**/plain"
      - "**/plain/**"
    deny_imports: ["net/http"]
    reason: "plain must not import transport"
EOF

commit_all() {
	( cd "$1" && git add -A && git -c user.email=t@t -c user.name=t commit -qm "$2" )
}

# new_mod <name>: minimal git-tracked module with one clean committed file.
# Prints the module dir.
new_mod() {
	_m="$WORK/$1"
	mkdir -p "$_m"
	cat >"$_m/go.mod" <<EOF
module example.com/$1

go 1.26.0
EOF
	printf 'package main\n\nfunc main() {}\n' >"$_m/main.go"
	( cd "$_m" && git init -q . ) && commit_all "$_m" init || {
		echo "git setup failed for $_m" >&2
		exit 1
	}
	printf '%s\n' "$_m"
}

# --- 1/2. spaces in filenames + user git color config -------------------------

t "check-changes detects errcheck issue in new file named 'a b.go' (spaces)"
MOD=$(new_mod m1spaces)
printf 'package main\n\nimport "os"\n\nfunc extra() {\n\tos.Remove("a")\n}\n' >"$MOD/a b.go"
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG"
assert_rc "spaced filename with new issue exits 1" 1 "$rc"
assert_contains "the reported issue names 'a b.go'" "a b.go.*errcheck" "$out"

t "check-changes ignores repo git config color.ui=always when parsing diffs"
MOD=$(new_mod m1color)
( cd "$MOD" && git config color.ui always )
printf 'package main\n\nimport "os"\n\nfunc extra() {\n\tos.Remove("a")\n}\n' >"$MOD/new.go"
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG"
assert_rc "color.ui=always does not hide or corrupt the finding" 1 "$rc"
assert_contains "finding reported despite color config" "new.go.*errcheck" "$out"

# --- 3. pure cross-directory rename => ARCH004 in destination ------------------

# rename_mod <name>: module with a committed plain/x.go that imports net/http
# (clean at plain/, ARCH004 once inside domain/). Prints the module dir.
rename_mod() {
	_m=$(new_mod "$1")
	mkdir -p "$_m/plain"
	printf 'package x\n\nimport _ "net/http"\n' >"$_m/plain/x.go"
	commit_all "$_m" "violating file in plain/"
	( cd "$_m" && mkdir -p domain && git mv plain/x.go domain/x.go ) || {
		echo "git mv failed for $_m" >&2
		exit 1
	}
	printf '%s\n' "$_m"
}

t "pure rename plain/x.go -> domain/x.go flags ARCH004 in destination (normal mode)"
MOD=$(rename_mod m1renamewf)
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG" \
	--archcheck-bin "$ARCHCHECK" --archcheck-config "$BOUNDARY_YAML"
assert_rc "cross-dir pure rename is flagged with 0 added lines" 1 "$rc"
assert_contains "finding is ARCH004 in the renamed destination" "domain/x.go.*ARCH004" "$out"

t "pure rename plain/x.go -> domain/x.go flags ARCH004 (--whole-files)"
MOD=$(rename_mod m1rename)
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG" \
	--archcheck-bin "$ARCHCHECK" --archcheck-config "$BOUNDARY_YAML" --whole-files
assert_rc "cross-dir pure rename is flagged in whole-files mode" 1 "$rc"
assert_contains "finding is ARCH004 in the renamed destination" "domain/x.go.*ARCH004" "$out"

# --- 4. rename with edit -------------------------------------------------------

t "rename plain/x.go -> domain/x.go with an added errcheck issue exits 1"
MOD=$(new_mod m1renameedit)
mkdir -p "$MOD/plain"
printf 'package x\n\nfunc Do() {}\n' >"$MOD/plain/x.go"
commit_all "$MOD" "clean x"
( cd "$MOD" && mkdir -p domain && git mv plain/x.go domain/x.go )
printf 'package x\n\nimport "os"\n\nfunc Do() {\n\tos.Remove("e")\n}\n' >"$MOD/domain/x.go"
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG"
assert_rc "rename plus edit with new issue exits 1" 1 "$rc"
assert_contains "issue attributed to renamed file" "domain/x.go.*errcheck" "$out"

# --- 5. deletions ---------------------------------------------------------------

# del_mod <name>: committed module where main.go calls F() defined in y.go,
# plus an unused.go. Prints the module dir.
del_mod() {
	_m=$(new_mod "$1")
	printf 'package main\n\nfunc main() { F() }\n' >"$_m/main.go"
	printf 'package main\n\nfunc F() {}\n' >"$_m/y.go"
	printf 'package main\n\nfunc Unused() {}\n' >"$_m/unused.go"
	commit_all "$_m" "add y/unused"
	printf '%s\n' "$_m"
}

t "clean deletion (git rm unused.go) still runs the checks and exits 0"
MOD=$(del_mod m1delfine)
( cd "$MOD" && git rm -q unused.go )
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG"
assert_rc "clean deletion exits 0" 0 "$rc"
assert_not_contains "clean deletion is not short-circuited" "nothing to check" "$out"

t "broken deletion (git rm y.go where x.go calls F) exits 2 via typecheck"
MOD=$(del_mod m1delbreak)
( cd "$MOD" && git rm -q y.go )
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG"
assert_rc "broken deletion fails closed with exit 2" 2 "$rc"
assert_contains "typecheck reports undefined: F" "undefined: F" "$out"

t "go.mod deleted (module manifest removed) is never 'nothing to check'"
MOD=$(del_mod m1delmanifest)
( cd "$MOD" && git rm -q go.mod )
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG"
assert_rc "deleting go.mod fails closed with exit 2" 2 "$rc"
assert_not_contains "go.mod deletion is not short-circuited" "nothing to check" "$out"

# --- 6. go.mod-only change ------------------------------------------------------

t "go.mod-only change runs the checks and exits 0 (not 'nothing to check')"
MOD=$(new_mod m1gomod)
printf '\n// m1 comment\n' >>"$MOD/go.mod"
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG"
assert_rc "go.mod-only change passes" 0 "$rc"
assert_not_contains "go.mod-only change is not skipped" "nothing to check" "$out"
assert_contains "checks actually ran" "PASSED" "$out"

# --- 7. staged error undone in the working tree ---------------------------------

t "staged errcheck error undone in working tree exits 0"
MOD=$(new_mod m1staged)
printf 'package main\n\nimport "os"\n\nfunc main() {\n\tos.Remove("a")\n}\n' >"$MOD/main.go"
( cd "$MOD" && git add main.go )
# Working tree restored to the committed content: the snapshot checked is
# the working tree, so the staged-only error must not fail the run.
printf 'package main\n\nfunc main() {}\n' >"$MOD/main.go"
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG"
assert_rc "staged-only error invisible in working tree exits 0" 0 "$rc"

# --- 8. positive control: clean edit to a spaced filename -----------------------

t "positive control: clean edit to 'a b.go' exits 0"
MOD=$(new_mod m1spacesok)
( cd "$MOD" && git mv main.go "a b.go" ) && commit_all "$MOD" "rename to spaced name"
printf '\n// an ordinary comment\n' >>"$MOD/a b.go"
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG"
assert_rc "clean edit to spaced filename passes" 0 "$rc"

# --- 9. C-quoted paths (tab/quote) fail closed (P0-1) ---------------------------

t "C-quoted path (tab in filename) fails closed with exit 2"
MOD=$(new_mod m1tab)
_TAB=$(printf '\t')
printf 'package main\n\nimport "os"\n\nfunc extra() {\n\tos.Remove("a")\n}\n' >"$MOD/a${_TAB}b.go"
( cd "$MOD" && git add -A )
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG"
assert_rc "tab filename is never silently dropped (exit 2)" 2 "$rc"

t "C-quoted path (quote in filename) fails closed with exit 2"
MOD=$(new_mod m1quote)
printf 'package main\n\nimport "os"\n\nfunc extra() {\n\tos.Remove("a")\n}\n' >"$MOD/a\"b.go"
( cd "$MOD" && git add -A )
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG"
assert_rc "quote filename is never silently dropped (exit 2)" 2 "$rc"

# --- 10. leading-dash and colon filenames (P1-1/P1-2) ---------------------------

t "leading-dash file -dash.go fails closed (Go rejects the filename)"
MOD=$(new_mod m1dash)
printf 'package main\n\nimport "os"\n\nfunc extra() {\n\tos.Remove("a")\n}\n' >"$MOD/-dash.go"
# The go toolchain refuses "-dash.go" as an input file name, so the run can
# only fail closed (typecheck exit 2) — never a silent pass over it.
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG"
assert_rc "-dash.go can never pass silently" 2 "$rc"
assert_contains "toolchain rejection is surfaced" "invalid input file name" "$out"

t "colon filename a:b.go with new errcheck issue exits 1"
MOD=$(new_mod m1colon)
printf 'package main\n\nimport "os"\n\nfunc extra() {\n\tos.Remove("a")\n}\n' >"$MOD/a:b.go"
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG"
assert_rc "colon filename is not truncated at the first ':'" 1 "$rc"
assert_contains "finding names a:b.go" "a:b.go.*errcheck" "$out"

# --- 11. rename to non-.go / manifest renamed (P0-2) ----------------------------

t "rename y.go -> y.txt (Go source leaves module) exits 2, never silent pass"
MOD=$(del_mod m1renametxt)
( cd "$MOD" && git mv y.go y.txt )
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG"
assert_rc ".go renamed to non-.go is treated as a broken deletion" 2 "$rc"
assert_not_contains "rename-out is not short-circuited" "nothing to check" "$out"

t "rename go.mod -> go.mod.bak exits 2, never silent pass"
MOD=$(new_mod m1modbak)
( cd "$MOD" && git mv go.mod go.mod.bak )
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG"
assert_rc "manifest renamed away fails closed" 2 "$rc"
assert_not_contains "manifest rename is not short-circuited" "nothing to check" "$out"

# --- 12. committed diff (--base HEAD~1) exercises mergeBase...HEAD parse --------

t "committed cross-directory rename flags ARCH004 with --base HEAD~1"
MOD=$(rename_mod m1commitrename)
commit_all "$MOD" "move x into domain"
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD~1 --config "$PLAINCFG" \
	--archcheck-bin "$ARCHCHECK" --archcheck-config "$BOUNDARY_YAML"
assert_rc "committed cross-dir rename is flagged" 1 "$rc"
assert_contains "ARCH004 in committed rename destination" "domain/x.go.*ARCH004" "$out"

t "committed deletion (git rm y.go, committed) exits 2 with --base HEAD~1"
MOD=$(del_mod m1commitdel)
( cd "$MOD" && git rm -q y.go )
commit_all "$MOD" "drop y"
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD~1 --config "$PLAINCFG"
assert_rc "committed broken deletion exits 2" 2 "$rc"
assert_contains "typecheck reports undefined: F" "undefined: F" "$out"

# --- 13. non-root --dir ignores external changes (P1-4) --------------------------

t "non-root --dir: external deletion takes the nothing-to-check fast path"
REPO="$WORK/m1subrepo"
mkdir -p "$REPO/sub" "$REPO/other"
printf 'module example.com/submod\n\ngo 1.26.0\n' >"$REPO/sub/go.mod"
printf 'package main\n\nfunc main() {}\n' >"$REPO/sub/main.go"
printf 'package other\n' >"$REPO/other/x.go"
( cd "$REPO" && git init -q . && git add -A && git -c user.email=t@t -c user.name=t commit -qm init )
( cd "$REPO" && git rm -q other/x.go )
run_capture out rc sh "$CHECK_CHANGES" --dir "$REPO/sub" --base HEAD --config "$PLAINCFG"
assert_rc "deletion outside --dir module does not trigger module checks" 0 "$rc"
assert_contains "external deletion fast-paths to nothing to check" "nothing to check" "$out"

# --- 14. same-dir pure rename / deletion-only: line-mode vs --whole-files (P1-3) --

# same_dir_mod <name>: committed plain/x.go violating the plain boundary.
same_dir_mod() {
	_m=$(new_mod "$1")
	mkdir -p "$_m/plain"
	cat >"$_m/plain/x.go" <<'EOF'
package plain

import _ "net/http"

// removable filler comment
func Do() {}
EOF
	commit_all "$_m" "violating x"
	printf '%s\n' "$_m"
}

t "same-dir pure rename: normal mode exits 0, --whole-files exits 1"
MOD=$(same_dir_mod m1samedir)
( cd "$MOD" && git mv plain/x.go plain/y.go )
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG" \
	--archcheck-bin "$ARCHCHECK" --archcheck-config "$BOUNDARY_YAML"
assert_rc "same-dir pure rename does not match in normal line mode" 0 "$rc"
MOD=$(same_dir_mod m1samedirwf)
( cd "$MOD" && git mv plain/x.go plain/y.go )
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG" \
	--archcheck-bin "$ARCHCHECK" --archcheck-config "$BOUNDARY_YAML" --whole-files
assert_rc "same-dir pure rename matches with --whole-files" 1 "$rc"

t "deletion-only edit: normal mode exits 0, --whole-files exits 1"
MOD=$(same_dir_mod m1deledit)
( cd "$MOD" && grep -v 'removable filler' plain/x.go >plain/x.tmp && mv plain/x.tmp plain/x.go )
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG" \
	--archcheck-bin "$ARCHCHECK" --archcheck-config "$BOUNDARY_YAML"
assert_rc "deletion-only edit does not match in normal line mode" 0 "$rc"
MOD=$(same_dir_mod m1deleditwf)
( cd "$MOD" && grep -v 'removable filler' plain/x.go >plain/x.tmp && mv plain/x.tmp plain/x.go )
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG" \
	--archcheck-bin "$ARCHCHECK" --archcheck-config "$BOUNDARY_YAML" --whole-files
assert_rc "deletion-only edit matches with --whole-files" 1 "$rc"

t "untracked C-quoted path (tab in filename) fails closed with exit 2"
MOD=$(new_mod m1tabunt)
_TAB=$(printf '\t')
printf 'package main\n\nimport "os"\n\nfunc extra() {\n\tos.Remove("a")\n}\n' >"$MOD/a${_TAB}b.go"
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG"
assert_rc "untracked tab filename is never silently skipped" 2 "$rc"

t "untracked C-quoted path (quote in filename) fails closed with exit 2"
MOD=$(new_mod m1quoteunt)
printf 'package main\n\nimport "os"\n\nfunc extra() {\n\tos.Remove("a")\n}\n' >"$MOD/a\"b.go"
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG"
assert_rc "untracked quote filename is never silently skipped" 2 "$rc"

t "edited cross-dir rename into an EXISTING domain/ flags ARCH004 (normal mode)"
# domain/keep.go exists at the merge-base, so domain/ is NOT a new package:
# only the cross-dir rename classification can flag the destination.
# x.go declares `package domain` while living in plain/ (legal: dir name
# need not match the package name) so the move keeps one package.
MOD=$(new_mod m1editxfdir)
mkdir -p "$MOD/plain" "$MOD/domain"
printf 'package domain\n\nimport _ "net/http"\n' >"$MOD/plain/x.go"
printf 'package domain\n\nfunc Keep() {}\n' >"$MOD/domain/keep.go"
commit_all "$MOD" "existing domain + violating x"
( cd "$MOD" && git mv plain/x.go domain/x.go )
printf '\n// edited after move\n' >>"$MOD/domain/x.go"
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG" \
	--archcheck-bin "$ARCHCHECK" --archcheck-config "$BOUNDARY_YAML"
assert_rc "edited cross-dir rename into existing package is flagged" 1 "$rc"
assert_contains "ARCH004 in edited rename destination" "domain/x.go.*ARCH004" "$out"

t "tracked 'a b.go' edited to trigger ARCH004 is flagged in normal mode"
# plain/ exists at the merge-base and the file is tracked, so only the
# added-line filter (tab-separated ADDED_TMP) can match the finding.
MOD=$(new_mod m1spacesarch)
mkdir -p "$MOD/plain"
printf 'package plain\n\nfunc Do() {}\n' >"$MOD/plain/a b.go"
commit_all "$MOD" "clean spaced file"
printf 'package plain\n\nimport _ "net/http"\n\nfunc Do() {}\n' >"$MOD/plain/a b.go"
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG" \
	--archcheck-bin "$ARCHCHECK" --archcheck-config "$BOUNDARY_YAML"
assert_rc "spaced tracked file finding is not lost by the added-line filter" 1 "$rc"
assert_contains "ARCH004 in plain/a b.go" "plain/a b.go.*ARCH004" "$out"

# --- 15. tracked golangci-lint regressions (no --new-from-rev) ----------------

t "tracked 'a b.go' edited with new errcheck exits 1 (external --config)"
MOD=$(new_mod m1trackedsp)
printf 'package main\n\nfunc extra() {}\n' >"$MOD/a b.go"
commit_all "$MOD" "add tracked spaced file"
printf 'package main\n\nimport "os"\n\nfunc extra() {\n\tos.Remove("a")\n}\n' >"$MOD/a b.go"
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG"
assert_rc "tracked spaced file with new errcheck exits 1" 1 "$rc"
assert_contains "errcheck finding names 'a b.go'" "a b.go.*errcheck" "$out"

t "tracked 'a b.go' edited cleanly does not flag pre-existing errcheck (normal mode)"
MOD=$(new_mod m1trackedspclean)
printf 'package main\n\nimport "os"\n\nfunc extra() {\n\tos.Remove("a")\n}\n' >"$MOD/a b.go"
commit_all "$MOD" "add spaced file with legacy errcheck"
printf '\n// harmless comment\n' >>"$MOD/a b.go"
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG"
assert_rc "clean edit to tracked spaced file with legacy errcheck exits 0" 0 "$rc"
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG" --whole-files
assert_rc "--whole-files flags legacy errcheck in edited tracked spaced file" 1 "$rc"
assert_contains "whole-files errcheck names 'a b.go'" "a b.go.*errcheck" "$out"

t "tracked Unicode 'café.go' edited with new errcheck exits 1 (core.quotePath=true)"
MOD=$(new_mod m1unicode)
( cd "$MOD" && git config core.quotePath true )
printf 'package main\n\nfunc cafe() {}\n' >"$MOD/café.go"
commit_all "$MOD" "add tracked unicode file"
printf 'package main\n\nimport "os"\n\nfunc cafe() {\n\tos.Remove("c")\n}\n' >"$MOD/café.go"
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG"
assert_rc "tracked unicode file with new errcheck exits 1" 1 "$rc"
assert_contains "errcheck finding names café.go" "café.go.*errcheck" "$out"

t "cross-dir pure rename with errcheck exits 1 in normal and --whole-files modes"
MOD=$(new_mod m1xrenameerr)
mkdir -p "$MOD/plain"
printf 'package x\n\nimport "os"\n\nfunc Do() {\n\tos.Remove("x")\n}\n' >"$MOD/plain/x.go"
commit_all "$MOD" "add x with errcheck"
( cd "$MOD" && mkdir -p domain && git mv plain/x.go domain/x.go )
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG"
assert_rc "cross-dir pure rename with errcheck exits 1 (normal)" 1 "$rc"
assert_contains "normal errcheck names domain/x.go" "domain/x.go.*errcheck" "$out"
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG" --whole-files
assert_rc "cross-dir pure rename with errcheck exits 1 (--whole-files)" 1 "$rc"
assert_contains "whole-files errcheck names domain/x.go" "domain/x.go.*errcheck" "$out"

t "same-dir pure rename with errcheck: normal exits 0, --whole-files exits 1"
MOD=$(new_mod m1srenameerr)
mkdir -p "$MOD/plain"
printf 'package plain\n\nimport "os"\n\nfunc Do() {\n\tos.Remove("x")\n}\n' >"$MOD/plain/x.go"
commit_all "$MOD" "add x with errcheck"
( cd "$MOD" && git mv plain/x.go plain/y.go )
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG"
assert_rc "same-dir pure rename with errcheck exits 0 (normal)" 0 "$rc"
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG" --whole-files
assert_rc "same-dir pure rename with errcheck exits 1 (--whole-files)" 1 "$rc"
assert_contains "whole-files errcheck names plain/y.go" "plain/y.go.*errcheck" "$out"

# --- 16. single-snapshot diff & rename+edit hunks -----------------------------

t "cross-dir rename committed in HEAD then reverted in worktree exits 0"
MOD=$(rename_mod m1revertrename)
commit_all "$MOD" "commit cross-dir rename"
# Revert back to the merge-base (HEAD~1) in the working tree.
( cd "$MOD" && mkdir -p plain && git mv domain/x.go plain/x.go && rmdir domain )
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD~1 --config "$PLAINCFG" \
	--archcheck-bin "$ARCHCHECK" --archcheck-config "$BOUNDARY_YAML"
assert_rc "worktree matching merge-base exits 0 (no false ARCH004)" 0 "$rc"

t "same-dir rename+edit (R0xx) with untouched ARCH004: normal exits 0, --whole-files exits 1"
MOD=$(new_mod m1renameeditarch)
mkdir -p "$MOD/plain"
cat >"$MOD/plain/x.go" <<'EOF'
package plain

import _ "net/http"

func F() {
	_ = 1
	_ = 2
	_ = 3
	_ = 4
	_ = 5
	_ = 6
	_ = 7
	_ = 8
}
EOF
commit_all "$MOD" "add violating x"
( cd "$MOD" && git mv plain/x.go plain/y.go )
cat >"$MOD/plain/y.go" <<'EOF'
package plain

import _ "net/http"

func F() {
	_ = 1
	_ = 2
	_ = 3
	_ = 4
	_ = 5
	_ = 6
	_ = 7
	_ = 88
}
EOF
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG" \
	--archcheck-bin "$ARCHCHECK" --archcheck-config "$BOUNDARY_YAML"
assert_rc "same-dir rename+edit does not flag untouched ARCH004 in normal mode" 0 "$rc"
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG" \
	--archcheck-bin "$ARCHCHECK" --archcheck-config "$BOUNDARY_YAML" --whole-files
assert_rc "same-dir rename+edit flags ARCH004 in --whole-files mode" 1 "$rc"
assert_contains "whole-files ARCH004 names plain/y.go" "plain/y.go.*ARCH004" "$out"

# --- 17. review follow-ups: single lint run, leading space, glob, ": " --------

t "shell fallback runs golangci-lint exactly once per invocation"
MOD=$(new_mod m1singlelint)
printf 'package main\n\nimport "os"\n\nfunc extra() {\n\tos.Remove("a")\n}\n' >"$MOD/new.go"
COUNT_FILE="$WORK/lint.count"
: >"$COUNT_FILE"
REAL_GOLINT=$(command -v golangci-lint)
WRAPBIN="$WORK/wrapbin"
mkdir -p "$WRAPBIN"
cat >"$WRAPBIN/golangci-lint" <<EOF
#!/bin/sh
if [ "\${1:-}" = "run" ]; then
	case "\${2:-}" in
		--help) ;;
		*) echo x >>"$COUNT_FILE" ;;
	esac
fi
exec "$REAL_GOLINT" "\$@"
EOF
chmod +x "$WRAPBIN/golangci-lint"
run_capture out rc env PATH="$WRAPBIN:$PATH" sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG"
assert_rc "single lint run finds the new errcheck" 1 "$rc"
LINT_CALLS=$(wc -l <"$COUNT_FILE" | tr -d ' ')
assert_eq "golangci-lint run invoked once" "1" "$LINT_CALLS"

t "tracked leading-space filename ' lead.go' fails closed (Go rejects the filename)"
MOD=$(new_mod m1leadsp)
printf 'package main\n\nfunc lead() {}\n' >"$MOD/ lead.go"
commit_all "$MOD" "add leading-space file"
printf 'package main\n\nimport "os"\n\nfunc lead() {\n\tos.Remove("l")\n}\n' >"$MOD/ lead.go"
# Go rejects leading-space file names just like "-dash.go", so the run must
# fail closed (typecheck exit 2) — never silently drop the diagnostic.
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG"
assert_rc "leading-space tracked file fails closed with exit 2" 2 "$rc"
assert_contains "toolchain rejection is surfaced" "invalid input file name" "$out"

t "tracked glob-metachar filename 'a[1].go' with new errcheck exits 1"
MOD=$(new_mod m1glob)
printf 'package main\n\nfunc g() {}\n' >"$MOD/a[1].go"
printf 'package main\n\nfunc g1() {}\n' >"$MOD/a1.go"
commit_all "$MOD" "add glob and plain file"
printf 'package main\n\nimport "os"\n\nfunc g() {\n\tos.Remove("g")\n}\n' >"$MOD/a[1].go"
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG"
assert_rc "glob-metachar tracked file with errcheck exits 1" 1 "$rc"
assert_contains "finding names a[1].go" 'a\[1\]\.go.*errcheck' "$out"

t "tracked 'a: b.go' (colon-space) and tracked 'a:b.go' with new errcheck exit 1"
MOD=$(new_mod m1colonsp)
printf 'package main\n\nfunc cs() {}\n' >"$MOD/a: b.go"
printf 'package main\n\nfunc c() {}\n' >"$MOD/a:b.go"
commit_all "$MOD" "add tracked colon files"
printf 'package main\n\nimport "os"\n\nfunc cs() {\n\tos.Remove("cs")\n}\n' >"$MOD/a: b.go"
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG"
assert_rc "tracked 'a: b.go' with errcheck exits 1" 1 "$rc"
assert_contains "finding names a: b.go" "a: b.go.*errcheck" "$out"
MOD2=$(new_mod m1colontracked)
printf 'package main\n\nfunc c() {}\n' >"$MOD2/a:b.go"
commit_all "$MOD2" "add tracked a:b.go"
printf 'package main\n\nimport "os"\n\nfunc c() {\n\tos.Remove("c")\n}\n' >"$MOD2/a:b.go"
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD2" --base HEAD --config "$PLAINCFG"
assert_rc "tracked 'a:b.go' with errcheck exits 1" 1 "$rc"
assert_contains "finding names a:b.go" "a:b.go.*errcheck" "$out"

t "shell fallback handles non-go typechange (file -> symlink) alongside Go errcheck"
MOD=$(new_mod m1typechange)
printf 'hello\n' >"$MOD/note.txt"
commit_all "$MOD" "add note.txt"
rm "$MOD/note.txt" && ln -s target.txt "$MOD/note.txt"
printf 'package main\n\nimport "os"\n\nfunc main() {\n\tos.Remove("t")\n}\n' >"$MOD/main.go"
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG"
assert_rc "typechange alongside Go errcheck exits 1" 1 "$rc"
assert_contains "finding names main.go" "main.go.*errcheck" "$out"

summary "m1-incremental"
