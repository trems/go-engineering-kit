#!/bin/sh
# test_m0_reliability.sh - M0 shell-wrapper reliability regression tests:
#   1. P0: --fix=false everywhere (kit-check audit, check-changes, Makefile
#      fallback) so a local issues.fix: true can never mutate sources.
#   2. golangci-lint diagnostic limits disabled in the shell fallback
#      (--max-same-issues=0 --max-issues-per-linter=0 --uniq-by-line=false).
#   3. Fail-closed git error propagation in check-changes.sh (diff/ls-files/
#      ls-tree exit 128 => script exit 2, not 0).
#   4. Fail-closed tool errors in kit-check.sh audit --report-only
#      (golangci-lint exit >1, archcheck exit not in {0,3} => exit 2).
# Every scenario runs the POSIX shell fallback: a temp kit copy WITHOUT
# bin/kit-engine, so the suite stays valid once bin/kit-engine is built.
set -u

TESTS_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
KIT_ROOT=$(CDPATH= cd -- "$TESTS_DIR/.." && pwd)
# shellcheck source=tests/lib.sh
. "$TESTS_DIR/lib.sh"

command -v go >/dev/null 2>&1 || { echo "go not found" >&2; exit 1; }
command -v golangci-lint >/dev/null 2>&1 || { echo "golangci-lint not found" >&2; exit 1; }

WORK=$(tmpdir)
trap 'rm -rf "$WORK"' EXIT INT TERM

# Force the shell fallback: build a shim dir whose symlinks cover exactly
# the tools this suite needs, so a co-located kit-engine binary (common in
# ~/go/bin or /usr/local/bin) cannot be reached, while go/golangci-lint/
# git/make in that same directory still resolve.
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
KIT_CHECK="$TMKKIT/scripts/kit-check.sh"
CHECK_CHANGES="$TMKKIT/scripts/check-changes.sh"

# FIXCFG: a local config that WOULD rewrite sources (issues.fix + gofmt).
FIXCFG="$WORK/fix.golangci.yml"
cat >"$FIXCFG" <<'EOF'
version: "2"
linters:
  default: none
  enable:
    - errcheck
formatters:
  default: none
  enable:
    - gofmt
issues:
  fix: true
EOF

# PLAINCFG: errcheck only, no fixing.
PLAINCFG="$WORK/plain.golangci.yml"
cat >"$PLAINCFG" <<'EOF'
version: "2"
linters:
  default: none
  enable:
    - errcheck
EOF

# new_mod <name> <cfg>: minimal git-tracked module whose committed main.go
# is gofmt-dirty (2-space indent) and carries one errcheck issue. Prints
# the module dir.
new_mod() {
	_m="$WORK/$1"
	mkdir -p "$_m"
	cat >"$_m/go.mod" <<EOF
module example.com/$1

go 1.26.0
EOF
	cat >"$_m/main.go" <<'EOF'
package main

import "os"

func main() {
  os.Remove("historical")
}
EOF
	( cd "$_m" && git init -q . && git add -A \
		&& git -c user.email=t@t -c user.name=t commit -qm init ) || {
		echo "git setup failed for $_m" >&2
		exit 1
	}
	printf '%s\n' "$_m"
}

# snap <dir> <file>...: cksums of the named files + full git state, hashed.
snap() {
	_d=$1; shift
	( cd "$_d" && for f in "$@"; do cksum "$f"; done && git status --porcelain ) | cksum
}

# --- 1. audit --report-only must never apply fixes (P0) -----------------------

t "audit --report-only with issues.fix:true does not mutate tracked files"
MOD=$(new_mod audit-fix "$FIXCFG")
_before=$(snap "$MOD" main.go)
run_capture out rc sh "$KIT_CHECK" audit --dir "$MOD" --report-only --config "$FIXCFG"
assert_rc "audit --report-only exits 0 with findings" 0 "$rc"
_after=$(snap "$MOD" main.go)
assert_eq "audit --report-only left main.go and git state untouched" "$_before" "$_after"

# --- 2. check-changes must never apply fixes (P0) ------------------------------

t "check-changes with issues.fix:true does not mutate tracked or untracked files"
MOD=$(new_mod cc-fix "$FIXCFG")
# Uncommitted rewrite of the tracked file + a brand-new untracked file,
# both gofmt-dirty: without --fix=false both passes would rewrite them.
printf 'package main\n\nimport "os"\n\nfunc main() {\n  os.Remove("changed")\n}\n' >"$MOD/main.go"
printf 'package main\n\nimport "os"\n\nfunc helper() {\n  os.Remove("new-file")\n}\n' >"$MOD/new.go"
_before=$(snap "$MOD" main.go new.go)
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$FIXCFG"
assert_rc "check-changes reports the new violations (exit 1)" 1 "$rc"
_after=$(snap "$MOD" main.go new.go)
assert_eq "check-changes left tracked and untracked files untouched" "$_before" "$_after"

# --- 3. Makefile.kit fallback must never apply fixes (P0) ----------------------

t "Makefile.kit: exactly 3 fallback runs, each with no-fix + unlimited-diagnostic + output-neutralization flags"
MK_TEMPLATE="$KIT_ROOT/templates/Makefile.kit"
_mk_total=$(grep -c 'GOLANGCI_LINT)" run' "$MK_TEMPLATE" || true)
assert_eq "Makefile.kit has exactly 3 fallback golangci-lint runs" 3 "$_mk_total"
for _f in --fix=false --issues-exit-code=1 --new=false --new-from-rev= --new-from-patch= --new-from-merge-base= \
	--max-same-issues=0 --max-issues-per-linter=0 --uniq-by-line=false \
	--show-stats=false --output.text.path=stdout --output.json.path=/dev/null \
	--output.sarif.path=/dev/null GIT_OPTIONAL_LOCKS=0; do
	_n=$(grep 'GOLANGCI_LINT)" run' "$MK_TEMPLATE" | grep -c -- "$_f" || true)
	assert_eq "all 3 Makefile.kit fallback runs pass $_f" 3 "$_n"
done

t "Makefile.kit fallback audit with issues.fix:true does not mutate files"
MK="$WORK/mk"
mkdir -p "$MK"
cp "$KIT_ROOT/templates/Makefile.kit" "$MK/Makefile.kit"
cp "$FIXCFG" "$MK/.golangci.yml"
printf 'module example.com/mkfix\n\ngo 1.26.0\n' >"$MK/go.mod"
printf 'package main\n\nimport "os"\n\nfunc main() {\n  os.Remove("x")\n}\n' >"$MK/main.go"
_before=$(cksum "$MK/main.go")
run_capture out rc make -C "$MK" -f Makefile.kit audit
assert_nonzero "make audit fallback fails on lint findings" "$rc"
_after=$(cksum "$MK/main.go")
assert_eq "make audit fallback left main.go untouched" "$_before" "$_after"

# --- 4/5. git failures in check-changes fail closed (exit 2, not 0) ------------

FAKEBIN="$WORK/fakebin"
mkdir -p "$FAKEBIN"
REAL_GIT=$(command -v git)
cat >"$FAKEBIN/git" <<EOF
#!/bin/sh
for a in "\$@"; do
	if [ "\$a" = "\$FAKE_GIT_FAIL" ]; then
		echo "fake git: simulated \$FAKE_GIT_FAIL failure (exit 128)" >&2
		exit 128
	fi
done
exec "$REAL_GIT" "\$@"
EOF
chmod +x "$FAKEBIN/git"

MOD=$(new_mod gitfail "$PLAINCFG")

t "check-changes with simulated git diff exit 128 exits 2"
run_capture out rc env PATH="$FAKEBIN:$PATH" FAKE_GIT_FAIL=diff \
	sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG"
assert_rc "git diff failure propagates as exit 2" 2 "$rc"

t "check-changes with simulated git ls-files exit 128 exits 2"
run_capture out rc env PATH="$FAKEBIN:$PATH" FAKE_GIT_FAIL=ls-files \
	sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG"
assert_rc "git ls-files failure propagates as exit 2" 2 "$rc"

# --- 6/7. audit --report-only fails closed on tool/config errors ---------------

t "audit --report-only with unknown linter (golangci-lint exit 3) exits 2"
MOD=$(new_mod badlint "$PLAINCFG")
printf 'version: "2"\nlinters:\n  default: none\n  enable:\n    - nosuchlinter\n' >"$WORK/badlinter.yml"
run_capture out rc sh "$KIT_CHECK" audit --dir "$MOD" --report-only --config "$WORK/badlinter.yml"
assert_rc "unknown-linter config error is fail-closed in report-only" 2 "$rc"

t "audit --report-only with invalid archcheck.yaml (archcheck exit 1) exits 2"
ARCHCHECK="$WORK/archcheck-bin"
if [ ! -x "$ARCHCHECK" ]; then
	( cd "$KIT_ROOT/archcheck" && go build -o "$ARCHCHECK" ./cmd/archcheck ) \
		|| { echo "archcheck build failed" >&2; exit 1; }
fi
MOD=$(new_mod badarch "$PLAINCFG")
printf 'bogus-key: true\n' >"$MOD/archcheck.yaml"
run_capture out rc sh "$KIT_CHECK" audit --dir "$MOD" --report-only \
	--config "$PLAINCFG" --archcheck-bin "$ARCHCHECK"
assert_rc "invalid archcheck config is fail-closed in report-only" 2 "$rc"

# --- 8. diagnostic limits must not hide new issues -----------------------------

t "check-changes: 4 historical + 1 new identical errcheck issue still exits 1"
# Default --max-same-issues=3 keeps the 3 historical duplicates and drops
# the identical issue in the NEW untracked file before it can be counted.
# new.go must compile (import "os"): a typecheck failure would exit 1
# regardless of the limits and make this test vacuous.
MOD=$(new_mod limits "$PLAINCFG")
cat >"$MOD/main.go" <<'EOF'
package main

import "os"

func one()  { os.Remove("a") }
func two()  { os.Remove("b") }
func three() { os.Remove("c") }
func four() { os.Remove("d") }

func main() { one(); two(); three(); four() }
EOF
( cd "$MOD" && git add -A && git -c user.email=t@t -c user.name=t commit -qm "4 identical issues" )
printf 'package main\n\nimport "os"\n\nfunc newIssue() { os.Remove("e") }\n' >"$MOD/new.go"
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG"
assert_rc "5th identical issue in new file is not swallowed by default limits" 1 "$rc"
assert_contains "the reported issue is new.go's errcheck, not a compile error" "new.go.*errcheck" "$out"
assert_not_contains "no typecheck failure masks the scenario" "typecheck" "$out"

# --- 8b. local output.formats.*.path must not write into the repo (P0-1) -------

t "audit --report-only with output.formats text+json file paths writes nothing to the repo"
# golangci-lint honors these config paths even when --fix=false; only the
# explicit per-format overrides keep the repo clean.
MOD=$(new_mod outfmt "$PLAINCFG")
cat >"$MOD/.golangci.yml" <<'EOF'
version: "2"
output:
  formats:
    text:
      path: findings.txt
    json:
      path: report.json
linters:
  default: none
  enable:
    - errcheck
EOF
_before=$(snap "$MOD" main.go)
run_capture out rc sh "$KIT_CHECK" audit --dir "$MOD" --report-only
assert_rc "audit --report-only passes with findings" 0 "$rc"
_after=$(snap "$MOD" main.go)
assert_eq "no findings.txt/report.json in git state after audit" "$_before" "$_after"
[ -e "$MOD/findings.txt" ] && fail "audit: findings.txt was created" || ok
[ -e "$MOD/report.json" ] && fail "audit: report.json was created" || ok

t "check-changes: config text.path cannot drain untracked-file findings (silent pass)"
# With the configured text path left in place, stdout carries only stats,
# the untracked-file filter finds no file:line lines, and the script would
# exit 0 while new.go has a real errcheck issue.
MOD=$(new_mod outfmt2 "$PLAINCFG")
cat >"$MOD/.golangci.yml" <<'EOF'
version: "2"
output:
  formats:
    text:
      path: findings.txt
linters:
  default: none
  enable:
    - errcheck
EOF
printf 'package main\n\nimport "os"\n\nfunc newIssue() { os.Remove("e") }\n' >"$MOD/new.go"
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD
assert_rc "untracked errcheck issue is still reported" 1 "$rc"
[ -e "$MOD/findings.txt" ] && fail "check-changes: findings.txt was created" || ok

# --- 9/10. positive controls ----------------------------------------------------

# --- 8c. M0 round-2 regressions (Codex acceptance findings) -------------------

t "check-changes & audit override local issues.new-from-rev: HEAD"
MOD=$(new_mod newrev "$PLAINCFG")
cat >"$MOD/.golangci.yml" <<'EOF'
version: "2"
linters:
  default: none
  enable:
    - errcheck
issues:
  new-from-rev: HEAD
EOF
printf 'package main\n\nimport "os"\n\nfunc main() {\n\tos.Remove("committed-new")\n}\n' >"$MOD/main.go"
( cd "$MOD" && git add -A && git -c user.email=t@t -c user.name=t commit -qm "new issue" )
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD~1
assert_rc "check-changes catches committed issue despite issues.new-from-rev: HEAD" 1 "$rc"
run_capture out rc sh "$KIT_CHECK" audit --dir "$MOD"
assert_rc "audit catches committed issue despite issues.new-from-rev: HEAD" 1 "$rc"

t "shell & Makefile override local run.issues-exit-code: 0"
MOD=$(new_mod exitzero "$PLAINCFG")
cat >"$MOD/.golangci.yml" <<'EOF'
version: "2"
run:
  issues-exit-code: 0
linters:
  default: none
  enable:
    - errcheck
EOF
printf 'package main\n\nimport "os"\n\nfunc main() {\n\tos.Remove("exit-zero")\n}\n' >"$MOD/main.go"
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD
assert_rc "check-changes fails despite run.issues-exit-code: 0" 1 "$rc"
run_capture out rc sh "$KIT_CHECK" audit --dir "$MOD"
assert_rc "kit-check audit fails despite run.issues-exit-code: 0" 1 "$rc"
MK2="$WORK/mk-exitzero"
mkdir -p "$MK2"
cp "$KIT_ROOT/templates/Makefile.kit" "$MK2/Makefile.kit"
cp "$MOD/.golangci.yml" "$MK2/.golangci.yml"
cp "$MOD/go.mod" "$MK2/go.mod"
cp "$MOD/main.go" "$MK2/main.go"
run_capture out rc make -C "$MK2" -f Makefile.kit audit
assert_nonzero "Makefile fallback fails despite run.issues-exit-code: 0" "$rc"

t "shell audit --report-only and check-changes exit 2 on typecheck error"
MOD=$(new_mod typecheck "$PLAINCFG")
printf 'package main\n\nfunc main() { Missing() }\n' >"$MOD/main.go"
run_capture out rc sh "$KIT_CHECK" audit --dir "$MOD" --report-only --config "$PLAINCFG"
assert_rc "audit --report-only exits 2 on typecheck error" 2 "$rc"
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG"
assert_rc "check-changes exits 2 on typecheck error" 2 "$rc"

t "shell check-changes and audit exit 2 on unparseable archcheck output (exit 3)"
BADARCHBIN="$WORK/badarch-oops"
cat >"$BADARCHBIN" <<'EOF'
#!/bin/sh
echo oops
exit 3
EOF
chmod +x "$BADARCHBIN"
MOD=$(new_mod archunparse "$PLAINCFG")
printf 'version: 1\n' >"$MOD/archcheck.yaml"
printf '\n// benign change\n' >>"$MOD/main.go"
# Clean lint so only archcheck decides the outcome.
cat >"$WORK/cleanlint.yml" <<'EOF'
version: "2"
linters:
  default: none
EOF
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$WORK/cleanlint.yml" --archcheck-bin "$BADARCHBIN"
assert_rc "check-changes exits 2 on unparseable archcheck exit 3" 2 "$rc"
run_capture out rc sh "$KIT_CHECK" audit --dir "$MOD" --report-only --config "$WORK/cleanlint.yml" --archcheck-bin "$BADARCHBIN"
assert_rc "audit --report-only exits 2 on unparseable archcheck exit 3" 2 "$rc"

t "shell check-fast exits 2 when gofmt fails (exit 128)"
BADFMT="$WORK/badfmt"
mkdir -p "$BADFMT"
cat >"$BADFMT/gofmt" <<'EOF'
#!/bin/sh
echo "gofmt boom" >&2
exit 128
EOF
chmod +x "$BADFMT/gofmt"
MOD=$(new_mod gofmtfail "$PLAINCFG")
run_capture out rc env PATH="$BADFMT:$PATH" sh "$KIT_CHECK" check-fast --dir "$MOD" --config "$PLAINCFG"
assert_rc "check-fast exits 2 on gofmt failure" 2 "$rc"
assert_contains "check-fast prints real gofmt exit code 128" "exit 128" "$out"

t "shell detects typecheck even with print-linter-name: false and avoids source-line false positive"
NOLINTERNAME="$WORK/nolintname.yml"
cat >"$NOLINTERNAME" <<'EOF'
version: "2"
output:
  formats:
    text:
      print-linter-name: false
linters:
  default: none
  enable:
    - errcheck
EOF
MOD=$(new_mod tcnoname "$PLAINCFG")
printf 'package main\n\nfunc main() { Missing() }\n' >"$MOD/main.go"
run_capture out rc sh "$KIT_CHECK" audit --dir "$MOD" --report-only --config "$NOLINTERNAME"
assert_rc "audit --report-only exits 2 on typecheck with print-linter-name: false" 2 "$rc"
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$NOLINTERNAME"
assert_rc "check-changes exits 2 on typecheck with print-linter-name: false" 2 "$rc"
MOD=$(new_mod tcfp "$PLAINCFG")
printf 'package main\n\nimport "os"\n\nfunc main() {\n\tos.Remove("a") // (typecheck)\n}\n' >"$MOD/main.go"
run_capture out rc sh "$KIT_CHECK" audit --dir "$MOD" --report-only --config "$PLAINCFG"
assert_rc "audit --report-only does not confuse // (typecheck) comment with typecheck error" 0 "$rc"
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG"
assert_rc "check-changes returns 1 (not 2) on // (typecheck) comment" 1 "$rc"

t "shell rejects malformed archcheck exit-3 lines ([ARCH00, [ARCH001] broken, 0:0, 0:1, -1:1, 1:0, empty msg)"
for _kind in trunc nolocation zeropos zeroline negline zerocol emptymsg emptytagmsg; do
	_b="$WORK/badarch-$_kind"
	case "$_kind" in
		trunc) printf '#!/bin/sh\necho "[ARCH00"\nexit 3\n' >"$_b" ;;
		nolocation) printf '#!/bin/sh\necho "[ARCH001] broken"\nexit 3\n' >"$_b" ;;
		zeropos) printf '#!/bin/sh\necho "old.go:0:0: [ARCH001] broken"\nexit 3\n' >"$_b" ;;
		zeroline) printf '#!/bin/sh\necho "old.go:0:1: [ARCH001] broken"\nexit 3\n' >"$_b" ;;
		negline) printf '#!/bin/sh\necho "old.go:-1:1: [ARCH001] broken"\nexit 3\n' >"$_b" ;;
		zerocol) printf '#!/bin/sh\necho "old.go:1:0: [ARCH001] broken"\nexit 3\n' >"$_b" ;;
		emptymsg) printf '#!/bin/sh\necho "old.go:1:1: [ARCH001]"\nexit 3\n' >"$_b" ;;
		emptytagmsg) printf '#!/bin/sh\necho "old.go:1:1: [ARCH001] [advisory]"\nexit 3\n' >"$_b" ;;
	esac
	chmod +x "$_b"
	MOD=$(new_mod "archbad-$_kind" "$PLAINCFG")
	printf 'version: 1\n' >"$MOD/archcheck.yaml"
	printf '\n// benign change\n' >>"$MOD/main.go"
	run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$WORK/cleanlint.yml" --archcheck-bin "$_b"
	assert_rc "check-changes exits 2 on $_kind archcheck output" 2 "$rc"
	run_capture out rc sh "$KIT_CHECK" audit --dir "$MOD" --report-only --config "$WORK/cleanlint.yml" --archcheck-bin "$_b"
	assert_rc "audit --report-only exits 2 on $_kind archcheck output" 2 "$rc"
done

t "shell rejects incompatible golangci-lint exit 0 with typecheck or diagnostic output"
EXIT0BIN="$WORK/exit0lint"
mkdir -p "$EXIT0BIN"
cat >"$EXIT0BIN/golangci-lint" <<'EOF'
#!/bin/sh
out=""
for a in "$@"; do
	case "$a" in
		--output.text.path=*) out=${a#--output.text.path=} ;;
	esac
done
if [ -n "$out" ] && [ "$out" != "stdout" ] && [ "$out" != "/dev/null" ]; then
	printf 'x.go:6:1: undefined: Missing (typecheck)\n' >"$out"
else
	printf 'x.go:6:1: undefined: Missing (typecheck)\n'
fi
exit 0
EOF
chmod +x "$EXIT0BIN/golangci-lint"
MOD=$(new_mod exit0tc "$PLAINCFG")
printf '\n// benign change\n' >>"$MOD/main.go"
run_capture out rc env PATH="$EXIT0BIN:$PATH" sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG"
assert_rc "check-changes exits 2 on golangci-lint exit 0 with typecheck" 2 "$rc"
run_capture out rc env PATH="$EXIT0BIN:$PATH" sh "$KIT_CHECK" audit --dir "$MOD" --report-only --config "$PLAINCFG"
assert_rc "audit --report-only exits 2 on golangci-lint exit 0 with typecheck" 2 "$rc"

t "shell detects multi-line typecheck error (cross-file signature mismatch)"
MOD=$(new_mod multitc "$PLAINCFG")
printf 'package main\n\nfunc helper() {}\n' >"$MOD/def.go"
printf 'package main\n\nfunc main() { helper() }\n' >"$MOD/main.go"
( cd "$MOD" && git add -A && git -c user.email=t@t -c user.name=t commit -qm cross )
printf 'package main\n\nfunc helper(x int) {}\n' >"$MOD/def.go"
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG"
assert_rc "check-changes exits 2 on multi-line typecheck error" 2 "$rc"
run_capture out rc sh "$KIT_CHECK" audit --dir "$MOD" --report-only --config "$PLAINCFG"
assert_rc "audit --report-only exits 2 on multi-line typecheck error" 2 "$rc"

t "shell audit --report-only exits 2 when golangci-lint is missing from PATH"
NOGOLINT="$WORK/nogolint"
mkdir -p "$NOGOLINT"
for _b in go git; do
	ln -s "$(command -v "$_b")" "$NOGOLINT/$_b" || { echo "link $_b failed" >&2; exit 1; }
done
MOD=$(new_mod nolintbin "$PLAINCFG")
run_capture out rc env PATH="$NOGOLINT:/usr/bin:/bin" sh "$KIT_CHECK" audit --dir "$MOD" --report-only --config "$PLAINCFG"
assert_rc "audit --report-only exits 2 when golangci-lint missing" 2 "$rc"

t "check-changes leaves .git/index byte-identical with partially staged file + untracked file"
MOD=$(new_mod idxbytes "$PLAINCFG")
printf 'package main\n\nimport "os"\n\nfunc main() {\n\t_ = os.Remove("a")\n}\n' >"$MOD/main.go"
( cd "$MOD" && git add main.go && git -c user.email=t@t -c user.name=t commit -qm clean )
printf 'package main\n\nimport "os"\n\nfunc main() {\n\t_ = os.Remove("b")\n}\n' >"$MOD/main.go"
( cd "$MOD" && git add main.go )
printf 'package main\n\nimport "os"\n\nfunc main() {\n\t_ = os.Remove("c")\n}\n' >"$MOD/main.go"
printf 'package main\n\nimport "os"\n\nfunc extra() {\n\t_ = os.Remove("d")\n}\n' >"$MOD/extra.go"
_idx_before=$(cksum "$MOD/.git/index")
# Bump mtime of go.mod without changing content; diff.autoRefreshIndex=false must keep index untouched
# even when caller already passes an unrelated GIT_CONFIG_COUNT=1 entry.
sleep 1
touch "$MOD/go.mod"
run_capture out rc env GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=color.ui GIT_CONFIG_VALUE_0=never \
	sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG"
assert_rc "clean partially-staged check-changes passes" 0 "$rc"
_idx_after=$(cksum "$MOD/.git/index")
assert_eq ".git/index bytes unchanged after check-changes (incl. mtime bump + GIT_CONFIG_COUNT=1)" "$_idx_before" "$_idx_after"

t "positive control: audit --report-only with normal errcheck findings exits 0"
MOD=$(new_mod audit-ok "$PLAINCFG")
run_capture out rc sh "$KIT_CHECK" audit --dir "$MOD" --report-only --config "$PLAINCFG"
assert_rc "audit --report-only passes with findings" 0 "$rc"

t "positive control: check-changes with a clean change exits 0"
MOD=$(new_mod cc-ok "$PLAINCFG")
# A new comment line is a real change but produces no diagnostics.
printf '\n// an ordinary comment\n' >>"$MOD/main.go"
run_capture out rc sh "$CHECK_CHANGES" --dir "$MOD" --base HEAD --config "$PLAINCFG"
assert_rc "clean change passes" 0 "$rc"

summary "m0-reliability"
