#!/bin/sh
# check-gate-integrity.sh - anti-gaming detector for quality-gate changes.
#
# Inspects a git diff (staged + unstaged by default, or <base>...HEAD with
# --base) and reports:
#   - High-Risk Gate Changes: modifications to enforcement files themselves
#   - Review-Required Suppressions/Weakening: newly added escape hatches
#   - Gate files hidden by .gitignore (GITIGNORE-HIDDEN)
#   - Exemption widening: wider exclusion lists (EXEMPTION-WIDEN)
#   - Severity downgrades: blocking rules softened (SEVERITY-DOWNGRADE)
#
# Advisory by default (exit 0). Pass --fail-on-findings (or --strict) to
# exit 1 when anything is reported.
#
# When the kit's Go core is available (--kit-engine-bin, $KIT_ROOT/bin/
# kit-engine, or `kit-engine` in PATH), the report is produced by
# `kit-engine gate-integrity`; otherwise this POSIX-shell fallback runs.
#
# Usage: check-gate-integrity.sh [--repo <dir>] [--base <git-ref>] [--staged-only]
#                                [--include-working-tree]
#                                [--format <text|json|markdown>]
#                                [--kit-root <path>] [--kit-engine-bin <path>]
#                                [--fail-on-findings|--strict]
#
# --kit-root is accepted for interface parity with the other wrappers and
# validated, but not forwarded: the kit-engine gate-integrity subcommand has
# no such flag (it reads no kit profiles).

set -eu

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
KIT_ROOT=$(CDPATH= cd -- "$SCRIPT_DIR/.." && pwd)

die() { printf 'check-gate-integrity: %s\n' "$1" >&2; exit "${2:-2}"; }
usage() { sed -n '2,27p' "$0" | sed 's/^# \{0,1\}//'; }

# Read-only git: no index refresh or lock, and machine-readable output pinned
# so user config (color, prefixes, path quoting) can never corrupt parsing.
GIT_OPTIONAL_LOCKS=0
export GIT_OPTIONAL_LOCKS
git_ro() {
	git -c color.ui=false -c core.quotePath=false -c diff.autoRefreshIndex=false \
		-c diff.noprefix=false -c diff.mnemonicPrefix=false -c diff.relative=false "$@"
}

REPO="."
BASE=""
STAGED_ONLY=0
INCLUDE_WORKING_TREE=0
FAIL_ON_FINDINGS=0
FORMAT=""
KIT_ROOT_ARG=""
KIT_ENGINE_BIN=""

while [ $# -gt 0 ]; do
	case "$1" in
		--repo) [ $# -ge 2 ] || die "--repo needs a value"; REPO=$2; shift ;;
		--base) [ $# -ge 2 ] || die "--base needs a value"; BASE=$2; shift ;;
		--staged-only) STAGED_ONLY=1 ;;
		--include-working-tree) INCLUDE_WORKING_TREE=1 ;;
		--format) [ $# -ge 2 ] || die "--format needs a value"; FORMAT=$2; shift ;;
		--kit-root) [ $# -ge 2 ] || die "--kit-root needs a value"; KIT_ROOT_ARG=$2; shift ;;
		--kit-engine-bin) [ $# -ge 2 ] || die "--kit-engine-bin needs a value"; KIT_ENGINE_BIN=$2; shift ;;
		--fail-on-findings|--strict) FAIL_ON_FINDINGS=1 ;;
		-h|--help) usage; exit 0 ;;
		--) shift; break ;;
		*) die "unknown argument: $1 (try --help)" ;;
	esac
	shift
done

case "$FORMAT" in ""|text|json|markdown) ;; *) die "--format wants text|json|markdown" ;; esac
[ -z "$KIT_ROOT_ARG" ] || [ -d "$KIT_ROOT_ARG" ] || die "kit root not found: $KIT_ROOT_ARG"

git_ro -C "$REPO" rev-parse --is-inside-work-tree >/dev/null 2>&1 \
	|| die "not a git repository: $REPO"

# --- kit-engine delegation ----------------------------------------------------

ENGINE=""
if [ -n "$KIT_ENGINE_BIN" ]; then
	[ -x "$KIT_ENGINE_BIN" ] || die "kit-engine binary not executable: $KIT_ENGINE_BIN"
	ENGINE=$KIT_ENGINE_BIN
elif [ -x "$KIT_ROOT/bin/kit-engine" ]; then
	ENGINE="$KIT_ROOT/bin/kit-engine"
elif command -v kit-engine >/dev/null 2>&1; then
	ENGINE=$(command -v kit-engine)
fi

if [ -n "$ENGINE" ]; then
	set -- gate-integrity --repo "$REPO"
	[ -n "$BASE" ] && set -- "$@" --base "$BASE"
	[ "$STAGED_ONLY" = "1" ] && set -- "$@" --staged-only
	[ "$INCLUDE_WORKING_TREE" = "1" ] && set -- "$@" --include-working-tree
	[ -n "$FORMAT" ] && set -- "$@" --format "$FORMAT"
	[ "$FAIL_ON_FINDINGS" = "1" ] && set -- "$@" --fail-on-findings
	exec "$ENGINE" "$@"
fi

[ -z "$FORMAT" ] || printf 'check-gate-integrity: shell fallback prints text output only (requested: --format %s)\n' "$FORMAT" >&2

RISKY_FILES='(^|/)(\.golangci\.ya?ml|\.archcheck\.ya?ml|archcheck\.yaml|kit-severity\.ya?ml|AGENTS\.md|Makefile\.kit|\.gitlab-ci[^/]*\.ya?ml)$|(^|/)\.github/workflows/|(^|/)ci/|(^|/)docs/project-specific-rules\.md$|(^|/)templates/|(^|/)scripts/(kit-check|check-changes|check-gate-integrity)\.sh$|(^|/).*_dep_test\.go$|(^|/)archcheck/|(^|/)kit/'
GATE_CONFIG_FILES='(^|/)(\.golangci\.ya?ml|\.archcheck\.ya?ml|archcheck\.yaml|kit-severity\.ya?ml)$'

# Gate files that must never be hidden from version control. Both the
# kit-engine core and this fallback check the same set.
GATE_TRACKED_FILES='.golangci.yml
.golangci.yaml
archcheck.yaml
.archcheck.yaml
kit-severity.yml
kit-severity.yaml
Makefile.kit
AGENTS.md
scripts/kit-check.sh
scripts/check-changes.sh
scripts/check-gate-integrity.sh
.go-kit-version'

TMPDIR=${TMPDIR:-/tmp}
HIGH=$(mktemp "$TMPDIR/gate-integrity-high.XXXXXX") || die "mktemp failed"
REVIEW=$(mktemp "$TMPDIR/gate-integrity-review.XXXXXX") || die "mktemp failed"
CI_ERR=$(mktemp "$TMPDIR/gate-integrity-ci-err.XXXXXX") || die "mktemp failed"
trap 'rm -f "$HIGH" "$REVIEW" "$CI_ERR"' EXIT INT TERM
: >"$HIGH"; : >"$REVIEW"

emit_diffs() {
	if [ -n "$BASE" ] && [ "$INCLUDE_WORKING_TREE" != "1" ]; then
		git_ro -C "$REPO" diff -M --no-color --no-ext-diff --no-textconv --src-prefix=a/ --dst-prefix=b/ "${BASE}...HEAD" || die "git diff ${BASE}...HEAD failed (exit $?)" 2
		return
	fi
	if [ -n "$BASE" ]; then
		# --include-working-tree with --base: committed AND working-tree changes.
		git_ro -C "$REPO" diff -M --no-color --no-ext-diff --no-textconv --src-prefix=a/ --dst-prefix=b/ "${BASE}...HEAD" || die "git diff ${BASE}...HEAD failed (exit $?)" 2
		git_ro -C "$REPO" diff -M --no-color --no-ext-diff --no-textconv --src-prefix=a/ --dst-prefix=b/ HEAD || die "git diff HEAD failed (exit $?)" 2
		return
	fi
	if [ "$STAGED_ONLY" = "1" ]; then
		git_ro -C "$REPO" diff -M --no-color --no-ext-diff --no-textconv --src-prefix=a/ --dst-prefix=b/ --cached || die "git diff --cached failed (exit $?)" 2
		return
	fi
	# git diff HEAD covers both staged and unstaged changes.
	git_ro -C "$REPO" diff -M --no-color --no-ext-diff --no-textconv --src-prefix=a/ --dst-prefix=b/ HEAD || die "git diff HEAD failed (exit $?)" 2
}

report_line() { printf '%s\n' "$1"; }

# 0. Gate files hidden by .gitignore: a silent-pass path worse than a
# weakened rule — the file exists locally but never reaches review.
# check-ignore exit codes: 0 = ignored, 1 = not ignored, >= 2 = git error
# (fail closed with the captured stderr; never swallowed).
printf '%s\n' "$GATE_TRACKED_FILES" | while IFS= read -r path; do
	[ -n "$path" ] || continue
	# --no-index: a tracked gate file matching .gitignore is a latent hazard
	# (re-adding it after a move/rename would silently drop it from git).
	set +e
	git_ro -C "$REPO" check-ignore --no-index -q "$path" 2>"$CI_ERR"
	_ci_rc=$?
	set -e
	if [ "$_ci_rc" = "0" ]; then
		report_line "GITIGNORE-HIDDEN|$path"
	elif [ "$_ci_rc" -ge 2 ]; then
		sed 's/^/  /' "$CI_ERR" >&2
		die "git check-ignore failed for $path (exit $_ci_rc)" 2
	fi
done >>"$HIGH"

# 1. Sensitive gate files modified at all. For renames, both the old and
# the new path are inspected (a rename INTO a gate filename counts).
DIFF=$(emit_diffs) || die "git diff failed (exit $?)" 2
printf '%s\n' "$DIFF" | awk '
	/^diff --git / {
		line=$0
		sub(/^diff --git a\//, "", line)
		old=line; sub(/ b\/.*$/, "", old)
		newp=line; sub(/^[^ ]* b\//, "", newp)
		print old
		print newp
	}' | sort -u | while IFS= read -r path; do
	if printf '%s' "$path" | grep -Eq "$RISKY_FILES"; then
		if printf '%s' "$path" | grep -Eq "$GATE_CONFIG_FILES"; then
			report_line "GATE-CONFIG|$path"
		else
			report_line "GATE-FILE|$path"
		fi
	fi
done >>"$HIGH"

# 2. Suspicious added lines anywhere in the diff.
# Added lines start with '+' but not '+++'.
ADDED=$(printf '%s\n' "$DIFF" | awk '/^\+\+\+ b\//{file=substr($0,7)} /^diff --git /{file=""} /^\+[^+]/||/^\+$/{if(file!="")print file"|"$0}')

# Untracked (brand-new) files are invisible to git diff; every line of a
# new file counts as added, and new gate files are high-risk by themselves.
# Skipped in --staged-only mode (untracked files are never staged by
# definition); collected for --base too when --include-working-tree is
# given (working-tree changes are part of the requested scope).
if [ "$STAGED_ONLY" != "1" ] && { [ -z "$BASE" ] || [ "$INCLUDE_WORKING_TREE" = "1" ]; }; then
	UNTRACKED=$(git_ro -C "$REPO" ls-files --others --exclude-standard) \
		|| die "git ls-files --others failed (exit $?)" 2
	printf '%s\n' "$UNTRACKED" | while IFS= read -r path; do
		[ -n "$path" ] || continue
		if printf '%s' "$path" | grep -Eq "$RISKY_FILES"; then
			if printf '%s' "$path" | grep -Eq "$GATE_CONFIG_FILES"; then
				report_line "GATE-CONFIG|$path"
			else
				report_line "GATE-FILE|$path"
			fi
		fi
	done >>"$HIGH"
	UNTRACKED_ADDED=$(mktemp "${TMPDIR:-/tmp}/gate-untracked.XXXXXX") || die "mktemp failed"
	trap 'rm -f "$HIGH" "$REVIEW" "$CI_ERR" "$UNTRACKED_ADDED"' EXIT INT TERM
	: >"$UNTRACKED_ADDED"
	printf '%s\n' "$UNTRACKED" | while IFS= read -r path; do
		[ -n "$path" ] || continue
		[ -f "$REPO/$path" ] || continue
		while IFS= read -r line; do
			printf '%s|%s\n' "$path" "+$line" >>"$UNTRACKED_ADDED"
		done <"$REPO/$path"
	done
	ADDED="$ADDED
$(cat "$UNTRACKED_ADDED")"
fi

printf '%s\n' "$ADDED" | while IFS='|' read -r path text; do
	rest=${text#+}
	case "$path" in
		*.go)
			# Bare //nolint without a linter name or reason.
			case "$rest" in
				*//nolint:*) : ;;
				*//nolint)
					report_line "BARE-NOLINT|$path|$rest" ;;
				*//nolint\ *|*//nolint$"	"*)
					report_line "BARE-NOLINT|$path|$rest" ;;
			esac
			case "$rest" in
				*archcheck:dto*) report_line "DTO-MARKER|$path|$rest" ;;
			esac
			case "$rest" in
				*t.Skip\(*|*t.Skipf\(*) report_line "TEST-SKIP|$path|$rest" ;;
			esac
			case "$path" in
				*domain*|*core*)
					case "$rest" in
						*map\[string\]any*|*map\[string\]interface\{\}*) report_line "MAP-ANY-DOMAIN|$path|$rest" ;;
					esac ;;
			esac
			;;
	esac
	case "$path" in
		*.yml|*.yaml)
			case "$rest" in
				*exclude-dirs*|*exclusions:*|*exclude-rules*) report_line "EXCLUSION-RULE|$path|$rest" ;;
			esac
			case "$rest" in
				*allow_to_basic:*true*) report_line "CROSSCONV-WEAKEN|$path|$rest" ;;
			esac
			case "$rest" in
				*enabled:*false*) report_line "ANALYZER-DISABLED|$path|$rest" ;;
			esac
			# Wider exemption surfaces added by the diff (not the value of an
			# existing key, which is a modification, still review-worthy).
			# Best-effort whitespace/quote approximations; the kit-engine
			# core parses YAML precisely.
			case "$rest" in
				*ignore-package-globs*|*"check-blank: false"*|*"exclude_tests: true"*|*"ignore_tests: true"*|*allow_in_paths*|*allow_in_funcs*|*allow_target_packages*)
					report_line "EXEMPTION-WIDEN|$path|$rest" ;;
			esac
			case "$rest" in
				*"severity: advisory"*|*"severity: audit"*|*"severity: off"*|*"severity: \"advisory\""*|*"severity: \"audit\""*|*"severity: \"off\""*|*severity:advisory*|*severity:audit*|*severity:off*)
					report_line "SEVERITY-DOWNGRADE|$path|$rest" ;;
			esac
			;;
	esac
done >>"$REVIEW"

HIGH_COUNT=$(grep -c . "$HIGH" || true)
REVIEW_COUNT=$(grep -c . "$REVIEW" || true)

echo "Gate integrity report"
echo "====================="
if [ "$HIGH_COUNT" = "0" ] && [ "$REVIEW_COUNT" = "0" ]; then
	echo "No gate-weakening changes detected."
	exit 0
fi

if [ "$HIGH_COUNT" != "0" ]; then
	echo
	echo "HIGH-RISK GATE CHANGES (enforcement files touched):"
	awk -F'|' '{printf "  [%s] %s\n", $1, $2}' "$HIGH" | sort -u
fi
if [ "$REVIEW_COUNT" != "0" ]; then
	echo
	echo "REVIEW-REQUIRED SUPPRESSIONS / WEAKENING (newly added lines):"
	awk -F'|' '{printf "  [%s] %s: %s\n", $1, $2, $3}' "$REVIEW" | sort -u
fi
echo
echo "Review each item: legitimate, but every one of them weakens or bypasses a gate."

if [ "$FAIL_ON_FINDINGS" = "1" ]; then
	exit 1
fi
exit 0
