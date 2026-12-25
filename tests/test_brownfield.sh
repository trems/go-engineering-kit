#!/bin/sh
# test_brownfield.sh - proves incremental enforcement on historical debt:
# old violations never block, new violations always fail, fail-closed on
# unusable baselines, and adoption never overwrites existing files.
set -u

TESTS_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
KIT_ROOT=$(CDPATH= cd -- "$TESTS_DIR/.." && pwd)
. "$TESTS_DIR/lib.sh"

command -v golangci-lint >/dev/null 2>&1 || { echo "golangci-lint not found" >&2; exit 1; }
command -v git >/dev/null 2>&1 || { echo "git not found" >&2; exit 1; }

# archcheck binary (fail closed: cannot skip silently).
ARCHCHECK="$KIT_ROOT/bin/archcheck"
if [ ! -x "$ARCHCHECK" ]; then
	if [ -f "$KIT_ROOT/archcheck/cmd/archcheck/main.go" ]; then
		(cd "$KIT_ROOT/archcheck" && go build -o "$ARCHCHECK" ./cmd/archcheck) || { echo "archcheck build failed" >&2; exit 1; }
	else
		echo "archcheck module not found; run 'make build-archcheck' once archcheck/ exists" >&2
		exit 1
	fi
fi

BROWNFIELD="$KIT_ROOT/fixtures/brownfield-legacy"
LAYERED="$KIT_ROOT/fixtures/layered-service"
MODULE="example.com/fixtures/layered-service"
KIT_CHECK="$KIT_ROOT/scripts/kit-check.sh"
CHECK_CHANGES="$KIT_ROOT/scripts/check-changes.sh"
PREVIEW="$KIT_ROOT/scripts/preview-adopt.sh"

WORK=$(tmpdir)
trap 'rm -rf "$WORK"' EXIT INT TERM

export GIT_AUTHOR_NAME=test GIT_AUTHOR_EMAIL=t@t GIT_COMMITTER_NAME=test GIT_COMMITTER_EMAIL=t@t

make_repo() {
	cp -R "$BROWNFIELD" "$WORK/repo"
	rm -rf "$WORK/repo/.git"
	cd "$WORK/repo"
	git init -q .
	git add -A
	git commit -qm "initial legacy state"
}

check_changes() {
	# $1 = base ref; runs from the repo; module == repo root
	run_capture out rc sh "$CHECK_CHANGES" --dir "$WORK/repo" --base "$1"
}

# --- scenario 1: full audit reports the historical violations ---------------

make_repo
t "audit: reports historical violations"
run_capture out rc sh "$KIT_CHECK" audit --dir "$WORK/repo" --report-only
assert_rc "audit exits 0 with --report-only" 0 "$rc"
assert_contains "audit counts golangci findings" "golangci-lint:" "$out"
if printf '%s' "$out" | grep -E 'golangci-lint: [1-9]' >/dev/null; then ok; else fail "audit found no historical violations: $out"; fi

# --- scenario 2: clean diff passes -------------------------------------------

t "check-changes: benign change passes (historical debt does not block)"
printf '\n// a benign comment\n' >>internal/legacy/legacy.go
git commit -qam "benign change"
check_changes "HEAD~1"
assert_rc "clean diff passes" 0 "$rc"
[ "$rc" != "0" ] && printf '%s\n' "$out" >&2
true

# --- scenario 3: new violation fails -----------------------------------------

t "check-changes: NEW violation in new line fails"
cat >internal/legacy/new_violation.go <<'EOF'
package legacy

import "os"

// NewCode introduces a fresh unchecked Close.
func NewCode() {
	f, _ := os.Create("x.txt")
	f.Close()
}
EOF
git add -A
git commit -qm "introduce new violation"
check_changes "HEAD~1"
assert_rc "new violation fails" 1 "$rc"
assert_contains "failure is the intended errcheck finding" "(errcheck)" "$out"

# --- scenario 4: fixing one historical violation passes ----------------------

cd "$WORK/repo"
t "check-changes: fixing one historical violation passes"
git reset -q --hard HEAD~1
perl -pi -e 's/^\tf\.Close\(\) \/\/ historical violation: unchecked Close$/\t_ = f.Close()/' internal/legacy/legacy.go
if grep -q '_ = f.Close()' internal/legacy/legacy.go; then ok; else fail "mutation did not apply"; fi
git commit -qam "fix close error in WriteReport"
check_changes "HEAD~1"
assert_rc "fix passes" 0 "$rc"
[ "$rc" != "0" ] && printf '%s\n' "$out" >&2
true

# --- scenario 5: renames behave predictably ----------------------------------

cd "$WORK/repo"
t "check-changes: rename without new violations passes"
git mv internal/legacy/legacy.go internal/legacy/legacy_core.go
git commit -qm "rename legacy file"
check_changes "HEAD~1"
assert_rc "pure rename passes" 0 "$rc"
[ "$rc" != "0" ] && printf '%s\n' "$out" >&2
true

cd "$WORK/repo"
t "check-changes: violation added in renamed file fails"
printf '\nfunc AnotherLegacy() {\n\tf, _ := os.Create("y.txt")\n\tf.Close()\n}\n' >>internal/legacy/legacy_core.go
git commit -qam "violation in renamed file"
check_changes "HEAD~2"
assert_rc "violation in renamed file fails" 1 "$rc"

# --- scenario 6: fail-closed baselines ----------------------------------------

cd "$WORK/repo"
t "check-changes: missing base revision fails closed"
check_changes "no-such-ref-exists"
assert_rc "missing base -> exit 2" 2 "$rc"
assert_contains "missing base explains itself" "base revision" "$out"

# --- scenario 6b: merge-base genuinely fails (orphan base commit) -------------

cd "$WORK/repo"
BRANCH=$(git rev-parse --abbrev-ref HEAD)
t "check-changes: base on an unrelated (orphan) history fails closed"
git checkout -q --orphan stray-branch
git commit -q --allow-empty -m "orphan tip with no shared history"
git checkout -q "$BRANCH"
check_changes "stray-branch"
assert_rc "orphan base -> exit 2" 2 "$rc"
assert_contains "orphan base explains merge-base failure" "merge-base" "$out"

# --- scenario 6c: shallow clone without merge-base fails closed ----------------

cd "$WORK/repo"
git commit -q --allow-empty -m "tip"
git checkout -qb feature
git commit -q --allow-empty -m "feature work"
git checkout -q "$BRANCH"
# depth-1 single-branch clone of feature: origin/master is never fetched,
# so the baseline cannot exist locally and the script must fail closed.
git clone -q --depth 1 --branch feature "file://$WORK/repo" "$WORK/shallow"
cd "$WORK/shallow"
printf '\nfunc ShallowViolation() {\n\tf, _ := os.Create("s.txt")\n\tf.Close()\n}\n' >>internal/legacy/legacy_core.go
git commit -qam "new work in shallow clone"
run_capture out rc sh "$CHECK_CHANGES" --dir "$WORK/shallow" --base "origin/master"
assert_rc "shallow clone -> exit 2" 2 "$rc"
assert_contains "shallow clone prints fix instructions" "GIT_DEPTH" "$out"

t "check-changes: no baseline available at all fails closed"
run_capture out rc sh "$CHECK_CHANGES" --dir "$WORK/shallow"
assert_rc "no base resolution -> exit 2" 2 "$rc"
assert_contains "no base explains itself" "base revision" "$out"

# --- scenario 6d: ARCH-only violation must fail check-changes (C1) -------------
# A file that is golangci-clean but trips ONLY archcheck [ARCH001]; legacy
# ARCH findings from the initial commit must NOT block.

ARCHGATE="$WORK/archgate"
cp -R "$LAYERED" "$ARCHGATE"
rm -rf "$ARCHGATE/.git"
cd "$ARCHGATE"
run_capture out rc git init -q .
run_capture out rc git add -A
run_capture out rc git -c user.email=t@t -c user.name=t commit -qm "legacy state (arch-clean)"
# historical ARCH debt committed: must be ignored by the incremental gate
cat >internal/service/legacy_bypass.go <<EOF
package service

import "$MODULE/internal/domain"

// LegacyBypass is historical debt: a raw composite literal.
func LegacyBypass() *domain.Order {
	o := &domain.Order{}
	return o
}
EOF
run_capture out rc git add -A
run_capture out rc git -c user.email=t@t -c user.name=t commit -qm "legacy arch violation"
run_capture out rc "$ARCHCHECK" -config archcheck.yaml ./...
assert_rc "sanity: committed ARCH violation present" 3 "$rc"

t "check-changes: legacy ARCH findings do not block a benign change"
printf '\n// benign comment\n' >>internal/service/orders.go
run_capture out rc git commit -qam "benign change"
run_capture out rc sh "$CHECK_CHANGES" --dir "$ARCHGATE" --base HEAD~1 --archcheck-bin "$ARCHCHECK"
assert_rc "legacy ARCH violation passes" 0 "$rc"
[ "$rc" != "0" ] && printf '%s\n' "$out" >&2
true

t "check-changes: NEW ARCH-only violation fails (archcheck path normalization)"
cat >internal/service/new_bypass.go <<EOF
package service

import "$MODULE/internal/domain"

// NewBypass is a fresh raw composite literal: golangci-clean, archcheck-dirty.
func NewBypass() *domain.Order {
	o := &domain.Order{}
	return o
}
EOF
run_capture out rc git add -A
run_capture out rc git -c user.email=t@t -c user.name=t commit -qm "new arch violation"
run_capture out rc sh "$CHECK_CHANGES" --dir "$ARCHGATE" --base HEAD~1 --archcheck-bin "$ARCHCHECK"
assert_rc "new ARCH-only violation fails" 1 "$rc"
assert_contains "failure names the ARCH001 rule" "[ARCH001]" "$out"

# --- scenario 6e: nested multi-module --dir ------------------------------------

NEST="$WORK/nest"
mkdir -p "$NEST/app"
cp -R "$BROWNFIELD/internal" "$BROWNFIELD/cmd" "$BROWNFIELD/go.mod" "$NEST/app/"
cd "$NEST"
run_capture out rc git init -q .
run_capture out rc git add -A
run_capture out rc git -c user.email=t@t -c user.name=t commit -qm "nested module baseline"

t "check-changes: nested multi-module --dir catches new violations"
printf 'package legacy\n\nimport "os"\n\nfunc ProbeCloseNested() {\n\tf, _ := os.Create("n.txt")\n\tf.Close()\n}\n' >"$NEST/app/internal/legacy/nested_violation.go"
run_capture out rc git add -A
run_capture out rc git -c user.email=t@t -c user.name=t commit -qm "nested violation"
run_capture out rc sh "$CHECK_CHANGES" --dir "$NEST/app" --base HEAD~1
assert_rc "nested module violation fails" 1 "$rc"
assert_contains "nested failure is errcheck" "(errcheck)" "$out"

t "check-changes: relative --dir via kit-check.sh delegation"
# from an unrelated cwd, a relative --dir must resolve against that cwd
OTHER="$WORK/other-cwd"
mkdir -p "$OTHER"
printf '\nfunc AnotherNested() {\n\tf, _ := os.Create("m.txt")\n\tf.Close()\n}\n' >>"$NEST/app/internal/legacy/nested_violation.go"
run_capture out rc git -C "$NEST/app" commit -qam "more nested violations"
cd "$NEST"
run_capture out rc sh "$KIT_CHECK" check-changes --dir app --base HEAD~1
assert_rc "relative --dir via kit-check fails on violations" 1 "$rc"
assert_contains "relative --dir output shows findings" "(errcheck)" "$out"
cd "$KIT_ROOT"

t "check-changes: untracked new Go file with violation fails"
# Brand-new file not yet git-added must still be linted by check-changes.sh.
UNTRACKED_REPO="$WORK/untracked"
mkdir -p "$UNTRACKED_REPO"
cp -R "$BROWNFIELD/internal" "$BROWNFIELD/cmd" "$BROWNFIELD/go.mod" "$UNTRACKED_REPO/"
cd "$UNTRACKED_REPO"
run_capture out rc git init -q .
run_capture out rc git add -A
run_capture out rc git -c user.email=t@t -c user.name=t commit -qm "untracked baseline"
printf 'package legacy\n\nimport "os"\n\nfunc UntrackedViolation() {\n\tf, _ := os.Create("u.txt")\n\tf.Close()\n}\n' >"$UNTRACKED_REPO/internal/legacy/untracked_bad.go"
run_capture out rc sh "$CHECK_CHANGES" --dir "$UNTRACKED_REPO" --base HEAD
assert_rc "untracked Go file with violation fails" 1 "$rc"
assert_contains "untracked violation names errcheck" "(errcheck)" "$out"
rm -f "$UNTRACKED_REPO/internal/legacy/untracked_bad.go"
printf 'package legacy\n\nfunc UntrackedClean() int { return 42 }\n' >"$UNTRACKED_REPO/internal/legacy/untracked_ok.go"
run_capture out rc sh "$CHECK_CHANGES" --dir "$UNTRACKED_REPO" --base HEAD
assert_rc "clean untracked Go file passes" 0 "$rc"
cd "$KIT_ROOT"

# --- scenario 7: preview-adopt is non-destructive and idempotent --------------

t "preview-adopt: existing AGENTS.md / .golangci.yml never overwritten"
ADOPT="$WORK/adopt"
mkdir -p "$ADOPT"
printf 'my own agents file\n' >"$ADOPT/AGENTS.md"
printf 'version: "2"\n# mine\n' >"$ADOPT/.golangci.yml"
cp "$ADOPT/AGENTS.md" "$WORK/agents.orig"
cp "$ADOPT/.golangci.yml" "$WORK/golangci.orig"

run_capture out rc sh "$PREVIEW" --target "$ADOPT" --profile standard
assert_rc "dry-run preview exits 0" 0 "$rc"
assert_contains "dry-run writes nothing" "nothing was written" "$out"
[ -f "$ADOPT/Makefile.kit" ] && fail "dry-run created Makefile.kit" || ok

run_capture out rc sh "$PREVIEW" --target "$ADOPT" --profile standard --apply
assert_rc "apply exits 0" 0 "$rc"
assert_eq "AGENTS.md untouched" "$(cat "$WORK/agents.orig")" "$(cat "$ADOPT/AGENTS.md")"
assert_eq ".golangci.yml untouched" "$(cat "$WORK/golangci.orig")" "$(cat "$ADOPT/.golangci.yml")"
[ -f "$ADOPT/AGENTS.md.kit-new" ] && ok || fail "expected AGENTS.md.kit-new for manual merge"
[ -f "$ADOPT/.golangci.yml.kit-new" ] && ok || fail "expected .golangci.yml.kit-new for manual merge"

t "preview-adopt: repeated runs are idempotent"
run_capture out2 rc2 sh "$PREVIEW" --target "$ADOPT" --profile standard --apply
assert_rc "second apply exits 0" 0 "$rc2"
assert_eq "AGENTS.md still untouched" "$(cat "$WORK/agents.orig")" "$(cat "$ADOPT/AGENTS.md")"
assert_contains "second run detects identical files" "identical" "$out2"

t "preview-adopt: user edits inside .kit-new are never overwritten"
printf '\n# my in-progress manual merge notes\n' >>"$ADOPT/AGENTS.md.kit-new"
cp "$ADOPT/AGENTS.md.kit-new" "$WORK/agents.kit-new.edited"
run_capture out3 rc3 sh "$PREVIEW" --target "$ADOPT" --profile standard --apply
assert_rc "re-running apply with edited .kit-new exits non-zero" 1 "$rc3"
assert_eq "edited AGENTS.md.kit-new preserved intact" "$(cat "$WORK/agents.kit-new.edited")" "$(cat "$ADOPT/AGENTS.md.kit-new")"
assert_contains "output reports preserved .kit-new" "PRESERVED" "$out3"

t "preview-adopt: distributes executable scripts and make check-fast / check-changes work end-to-end"
E2E="$WORK/adopt-e2e"
mkdir -p "$E2E"
cp -R "$BROWNFIELD/internal" "$BROWNFIELD/cmd" "$BROWNFIELD/go.mod" "$E2E/"
cd "$E2E"
run_capture out rc git init -q .
run_capture out rc git add -A
run_capture out rc git -c user.email=t@t -c user.name=t commit -qm "initial legacy repo"

run_capture out rc sh "$PREVIEW" --target "$E2E" --profile standard --apply
assert_rc "e2e adopt apply exits 0" 0 "$rc"
[ -x "$E2E/scripts/kit-check.sh" ] && ok || fail "scripts/kit-check.sh missing or not executable"
[ -x "$E2E/scripts/check-changes.sh" ] && ok || fail "scripts/check-changes.sh missing or not executable"
[ -x "$E2E/scripts/check-gate-integrity.sh" ] && ok || fail "scripts/check-gate-integrity.sh missing or not executable"
run_capture out rc git add -A
run_capture out rc git -c user.email=t@t -c user.name=t commit -qm "adopt go-engineering-kit"

# Clean change on adopted repo: make check-changes passes despite legacy debt
printf '\n// clean e2e comment\n' >>"$E2E/internal/legacy/legacy.go"
run_capture out rc git -c user.email=t@t -c user.name=t commit -qam "benign change after adoption"
run_capture out rc make -C "$E2E" -f Makefile.kit KIT_BASE=HEAD~1 check-changes
assert_rc "adopted make check-changes passes on benign diff" 0 "$rc"

# New violation on adopted repo: make check-changes fails
printf 'package legacy\n\nimport "os"\n\nfunc AdoptedViolation() {\n\tf, _ := os.Create("z.txt")\n\tf.Close()\n}\n' >"$E2E/internal/legacy/adopted_bad.go"
run_capture out rc make -C "$E2E" -f Makefile.kit KIT_BASE=HEAD check-changes
assert_nonzero "adopted make check-changes fails on new violation" "$rc"
assert_contains "adopted check-changes reports errcheck" "(errcheck)" "$out"
rm -f "$E2E/internal/legacy/adopted_bad.go"

# make check-fast runs golangci-lint (catches legacy debt in brownfield repo)
run_capture out rc make -C "$E2E" -f Makefile.kit check-fast
assert_nonzero "adopted make check-fast runs golangci-lint and catches legacy violations" "$rc"
cd "$KIT_ROOT"

# --- scenario 6f: kit-engine Go core (gated on bin/kit-engine) ---------------
# kit/ is built in a sibling worktree and may be absent here. When kit/
# exists, bin/kit-engine is rebuilt from source on every suite run (fast,
# cached) so a stale binary can never mask engine changes; when neither
# exists the block is SKIPPED and the suite reports INCOMPLETE instead of
# PASS — skipped core tests never turn the gate green.

KIT_ENGINE="$KIT_ROOT/bin/kit-engine"
KIT_ENGINE_SKIPPED=0
if [ -f "$KIT_ROOT/kit/cmd/kit-engine/main.go" ]; then
	(cd "$KIT_ROOT/kit" && go build -o "$KIT_ENGINE" ./cmd/kit-engine) \
		|| { echo "kit-engine build failed" >&2; exit 1; }
elif [ ! -x "$KIT_ENGINE" ]; then
	KIT_ENGINE_SKIPPED=1
fi

# Quoted wrappers instead of a flat ENGINE_ARGS string: paths with spaces
# survive, and every call site passes the same kit-root/archcheck-bin pair.
kit_check_changes() {
	run_capture out rc sh "$KIT_CHECK" check-changes --kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK" "$@"
}

engine_check_changes() {
	run_capture out rc sh "$KIT_ENGINE" check-changes --kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK" "$@"
}

if [ "$KIT_ENGINE_SKIPPED" = "0" ]; then
	# Hunk-level archcheck filtering: legacy ARCH001 on an untouched line must
	# not block a benign edit to the same file; a NEW ARCH001 line must fail.

	HUNK="$WORK/hunk"
	cp -R "$LAYERED" "$HUNK"
	rm -rf "$HUNK/.git"
	cd "$HUNK"
	run_capture out rc git init -q .
	run_capture out rc git add -A
	run_capture out rc git -c user.email=t@t -c user.name=t commit -qm "legacy state"
	cat >internal/service/legacy_bypass.go <<EOF
package service

import "$MODULE/internal/domain"

// LegacyBypass is historical debt: a raw composite literal on a line this
// repo will not touch again.
func LegacyBypass() *domain.Order {
	o := &domain.Order{}
	return o
}
EOF
	run_capture out rc git add -A
	run_capture out rc git -c user.email=t@t -c user.name=t commit -qm "legacy arch violation"
	run_capture out rc "$ARCHCHECK" -config archcheck.yaml ./...
	assert_rc "kit-engine: sanity legacy ARCH violation present" 3 "$rc"

	t "kit-engine: benign edit to a legacy-ARCH file passes (hunk-level filter)"
	printf '\n// benign comment\n' >>internal/service/legacy_bypass.go
	run_capture out rc git commit -qam "benign edit to legacy file"
	kit_check_changes --dir "$HUNK" --base HEAD~1
	assert_rc "hunk filter: untouched ARCH001 line does not block" 0 "$rc"
	[ "$rc" != "0" ] && printf '%s\n' "$out" >&2
	true

	t "kit-engine: ARCH001 on a changed line fails"
	cat >internal/service/new_bypass.go <<EOF
package service

import "$MODULE/internal/domain"

// NewBypass adds a fresh raw composite literal in changed code.
func NewBypass() *domain.Order {
	o := &domain.Order{}
	return o
}
EOF
	run_capture out rc git add -A
	run_capture out rc git -c user.email=t@t -c user.name=t commit -qm "new arch violation"
	kit_check_changes --dir "$HUNK" --base HEAD~1
	assert_rc "hunk filter: new ARCH001 line fails" 1 "$rc"
	assert_contains "hunk filter failure names ARCH001" "[ARCH001]" "$out"

	# Multi-module: root go.mod + nested cmd/tool/go.mod; a change inside the
	# nested module is caught automatically when checking from the repo root.

	MULTI="$WORK/multimod"
	mkdir -p "$MULTI/cmd/tool"
	cp -R "$BROWNFIELD/internal" "$BROWNFIELD/cmd" "$BROWNFIELD/go.mod" "$MULTI/"
	cat >"$MULTI/cmd/tool/go.mod" <<'EOF'
module example.com/tool

go 1.26.0
EOF
	printf 'package main\n\nfunc main() {}\n' >"$MULTI/cmd/tool/main.go"
	cd "$MULTI"
	run_capture out rc git init -q .
	run_capture out rc git add -A
	run_capture out rc git -c user.email=t@t -c user.name=t commit -qm "multi-module baseline"

	t "kit-engine: change in nested module caught from repo root"
	printf 'package main\n\nimport "os"\n\nfunc ToolBad() {\n\tf, _ := os.Create("t.txt")\n\tf.Close()\n}\n' >"$MULTI/cmd/tool/bad.go"
	run_capture out rc git add -A
	run_capture out rc git -c user.email=t@t -c user.name=t commit -qm "nested module violation"
	kit_check_changes --dir "$MULTI" --base HEAD~1
	assert_rc "nested module violation fails from root" 1 "$rc"
	assert_contains "nested failure is errcheck" "(errcheck)" "$out"

	t "kit-engine: benign multi-module diff passes"
	printf '\n// benign tool comment\n' >>"$MULTI/cmd/tool/main.go"
	run_capture out rc git commit -qam "benign nested change"
	kit_check_changes --dir "$MULTI" --base HEAD~1
	assert_rc "benign nested change passes" 0 "$rc"
	[ "$rc" != "0" ] && printf '%s\n' "$out" >&2
	true

	# Build tags: a violation inside //go:build integration is invisible until
	# --tags integration is passed.

	TAGREPO="$WORK/tagrepo"
	mkdir -p "$TAGREPO"
	cp -R "$BROWNFIELD/internal" "$BROWNFIELD/cmd" "$BROWNFIELD/go.mod" "$TAGREPO/"
	cd "$TAGREPO"
	run_capture out rc git init -q .
	run_capture out rc git add -A
	run_capture out rc git -c user.email=t@t -c user.name=t commit -qm "tag baseline"
	cat >tagged_violation.go <<'EOF'
//go:build integration

package main

import "os"

// TaggedBad only compiles under -tags integration.
func TaggedBad() {
	f, _ := os.Create("tag.txt")
	f.Close()
}
EOF
	run_capture out rc git add -A
	run_capture out rc git -c user.email=t@t -c user.name=t commit -qm "tagged violation"

	t "kit-engine: tagged violation invisible without --tags"
	kit_check_changes --dir "$TAGREPO" --base HEAD~1
	assert_rc "no tags: violation not compiled, passes" 0 "$rc"
	[ "$rc" != "0" ] && printf '%s\n' "$out" >&2
	true

	t "kit-engine: --tags integration catches the tagged violation"
	kit_check_changes --dir "$TAGREPO" --base HEAD~1 --tags integration
	assert_rc "--tags integration fails on tagged violation" 1 "$rc"
	assert_contains "--tags output mentions active tags" "integration" "$out"

	t "kit-engine: space-separated --tags normalized and honored"
	kit_check_changes --dir "$TAGREPO" --base HEAD~1 --tags "integration os"
	assert_rc "space-separated tags still catch the tagged violation" 1 "$rc"

	# 3-tier severity: per-rule overrides change only the exit contract.

	SEV="$WORK/sev"
	mkdir -p "$SEV"
	cp -R "$BROWNFIELD/internal" "$BROWNFIELD/cmd" "$BROWNFIELD/go.mod" "$SEV/"
	cd "$SEV"
	run_capture out rc git init -q .
	run_capture out rc git add -A
	run_capture out rc git -c user.email=t@t -c user.name=t commit -qm "severity baseline"
	printf 'package legacy\n\nimport "os"\n\nfunc SevViolation() {\n\tf, _ := os.Create("s.txt")\n\tf.Close()\n}\n' >internal/legacy/sev_bad.go
	run_capture out rc git add -A
	run_capture out rc git -c user.email=t@t -c user.name=t commit -qm "severity violation"

	sev_check_changes() {
		run_capture out rc "$KIT_ENGINE" check-changes --dir "$SEV" --base HEAD~1 \
			--profile minimal --kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK" "$@"
	}

	t "kit-engine: default severity (blocking) fails"
	sev_check_changes
	assert_rc "blocking violation exits 1" 1 "$rc"

	t "kit-engine: --rule-severity errcheck=advisory exits 0 with warning"
	sev_check_changes --rule-severity errcheck=advisory
	assert_rc "advisory exits 0" 0 "$rc"
	assert_contains "advisory section printed" "ADVISORY" "$out"

	t "kit-engine: --fail-on-advisory fails on advisory finding"
	sev_check_changes --rule-severity errcheck=advisory --fail-on-advisory
	assert_rc "fail-on-advisory exits 1" 1 "$rc"

	t "kit-engine: --rule-severity errcheck=audit exits 0 summarized"
	sev_check_changes --rule-severity errcheck=audit
	assert_rc "audit exits 0" 0 "$rc"
	assert_contains "audit section printed" "AUDIT" "$out"

	# Structured JSON output.

	engine_audit_json() {
		run_capture out rc "$KIT_ENGINE" audit --dir "$SEV" --format json \
			--report-only --profile minimal --kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK"
	}

	t "kit-engine: --format json audit output is valid JSON"
	if command -v python3 >/dev/null 2>&1; then
		engine_audit_json
		assert_rc "json audit exits 0 with --report-only" 0 "$rc"
		json_check=$(printf '%s\n' "$out" | python3 -c '
import json, sys
data = json.loads(sys.stdin.read())
assert data.get("tool") == "kit-engine", "wrong tool"
assert data.get("command") == "audit", "wrong command"
assert isinstance(data.get("findings"), list), "findings missing"
assert "summary" in data, "summary missing"
print("JSON_OK")
' ) || json_check="JSON_PARSE_FAILED"
		assert_contains "json payload validates" "JSON_OK" "$json_check"
	elif command -v ruby >/dev/null 2>&1; then
		engine_audit_json
		assert_rc "json audit exits 0 with --report-only" 0 "$rc"
		json_check=$(printf '%s\n' "$out" | ruby -rjson -e 'd = JSON.parse(STDIN.read); raise "wrong tool" unless d["tool"] == "kit-engine"; raise "wrong command" unless d["command"] == "audit"; puts "JSON_OK"' ) || json_check="JSON_PARSE_FAILED"
		assert_contains "json payload validates" "JSON_OK" "$json_check"
	else
		fail "json audit test requires python3 or ruby"
	fi

	t "wrapper: check-architecture delegation forwards only engine flags (C1)"
	run_capture out rc sh "$KIT_CHECK" check-architecture --dir "$SEV" \
		--archcheck-bin "$ARCHCHECK" --kit-root "$KIT_ROOT"
	assert_not_contains "no flag-parse error via wrapper check-architecture" "flag provided but not defined" "$out"
	if [ "$rc" = "2" ]; then fail "check-architecture via wrapper exited 2 (engine flag mismatch)"; else ok; fi

	t "wrapper: audit delegation forwards --fail-on-advisory; --report-only keeps exit 0"
	run_capture out rc sh "$KIT_CHECK" audit --dir "$SEV" --profile minimal \
		--kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK" --report-only --fail-on-advisory
	assert_rc "audit via wrapper exits 0 with --report-only" 0 "$rc"
	assert_not_contains "no flag-parse error on audit via wrapper" "flag provided but not defined" "$out"

	cd "$KIT_ROOT"
else
	printf '  SKIP kit-engine core tests (kit/ and bin/kit-engine absent in this worktree)\n'
fi

# --- scenario 8: audit parses columnless file:line: diagnostics ---------------
# ALWAYS runs (both with and without kit/): the shell fallback counts
# file.go:12: diagnostics from --output.text.path; kit-engine audit parses
# golangci JSON emitted to --output.json.path=<file>. The fake on PATH is
# consumed by whichever backend kit-check.sh delegates to.

t "audit: columnless file:line: diagnostics are counted"
FAKEBIN="$WORK/fakebin-colless"
mkdir -p "$FAKEBIN"
cat >"$FAKEBIN/golangci-lint" <<'EOF'
#!/bin/sh
emitted=0
for a in "$@"; do
	case "$a" in
		--output.text.path=*)
			out=${a#--output.text.path=}
			if [ "$out" != "/dev/null" ] && [ "$out" != "stdout" ]; then
				printf 'internal/legacy/legacy.go:10: columnless diagnostic (fake)\n' >"$out"
				emitted=1
			fi
			;;
		--output.json.path=*)
			out=${a#--output.json.path=}
			if [ "$out" != "/dev/null" ] && [ "$out" != "stdout" ]; then
				# golangci-lint JSON schema as consumed by kit-engine (exit 1 with issues).
				printf '{"Issues":[{"FromLinter":"errcheck","Text":"columnless diagnostic (fake)","Pos":{"Filename":"internal/legacy/legacy.go","Line":10,"Column":0}}]}\n' >"$out"
				emitted=1
			fi
			;;
	esac
done
[ "$emitted" = "1" ] && exit 1
exit 0
EOF
chmod +x "$FAKEBIN/golangci-lint"
run_capture out rc env PATH="$FAKEBIN:$PATH" sh "$KIT_CHECK" audit --dir "$WORK/repo" --report-only
assert_rc "audit with fake golangci-lint exits 0" 0 "$rc"
assert_contains "columnless diagnostic counted" "golangci-lint: 1 findings" "$out"

# --- preview-adopt: .gitignore preflight --------------------------------------
# ALWAYS runs: this behavior ships in the shell script itself.

t "preview-adopt: warns when .gitignore ignores .golangci.yml"
IGNORE_REPO="$WORK/ignored-adopt"
mkdir -p "$IGNORE_REPO"
cd "$IGNORE_REPO"
run_capture out rc git init -q .
printf '.golangci.yml\n' >.gitignore
run_capture out rc sh "$PREVIEW" --target "$IGNORE_REPO" --profile standard
assert_rc "dry-run preview still exits 0" 0 "$rc"
assert_contains "gitignore warning printed" "WARNING: .gitignore ignores .golangci.yml" "$out"
cd "$KIT_ROOT"

# Skipped core tests must be visible, never folded into a green SUITE PASS:
# report INCOMPLETE only after every fallback-only test above has run.
if [ "$KIT_ENGINE_SKIPPED" = "1" ]; then
	printf 'SUITE INCOMPLETE brownfield: kit-engine tests skipped (kit/ absent)\n' >&2
	exit 2
fi

summary "brownfield"
