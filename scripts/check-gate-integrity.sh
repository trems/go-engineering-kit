#!/bin/sh
# check-gate-integrity.sh - anti-gaming detector for quality-gate changes.
#
# Inspects a git diff (staged + unstaged by default, or <base>...HEAD with
# --base) and reports:
#   - High-Risk Gate Changes: modifications to enforcement files themselves
#   - Review-Required Suppressions/Weakening: newly added escape hatches
#
# Advisory by default (exit 0). Pass --fail-on-findings (or --strict) to
# exit 1 when anything is reported.
#
# Usage: check-gate-integrity.sh [--repo <dir>] [--base <git-ref>] [--staged-only]
#                                [--fail-on-findings|--strict]

set -eu

die() { printf 'check-gate-integrity: %s\n' "$1" >&2; exit "${2:-2}"; }
usage() { sed -n '2,15p' "$0" | sed 's/^# \{0,1\}//'; }

REPO="."
BASE=""
STAGED_ONLY=0
FAIL_ON_FINDINGS=0

while [ $# -gt 0 ]; do
	case "$1" in
		--repo) [ $# -ge 2 ] || die "--repo needs a value"; REPO=$2; shift ;;
		--base) [ $# -ge 2 ] || die "--base needs a value"; BASE=$2; shift ;;
		--staged-only) STAGED_ONLY=1 ;;
		--fail-on-findings|--strict) FAIL_ON_FINDINGS=1 ;;
		-h|--help) usage; exit 0 ;;
		--) shift; break ;;
		*) die "unknown argument: $1 (try --help)" ;;
	esac
	shift
done

git -C "$REPO" rev-parse --is-inside-work-tree >/dev/null 2>&1 \
	|| die "not a git repository: $REPO"

RISKY_FILES='(^|/)(\.golangci\.ya?ml|\.archcheck\.ya?ml|archcheck\.yaml|AGENTS\.md|\.gitlab-ci\.yml)$|(^|/)\.github/workflows/|(^|/)ci/|(^|/)docs/project-specific-rules\.md$|(^|/)templates/|(^|/)scripts/(kit-check|check-changes|check-gate-integrity)\.sh$|(^|/).*_dep_test\.go$|(^|/)archcheck/'
GATE_CONFIG_FILES='(^|/)(\.golangci\.ya?ml|\.archcheck\.ya?ml|archcheck\.yaml)$'

TMPDIR=${TMPDIR:-/tmp}
HIGH=$(mktemp "$TMPDIR/gate-integrity-high.XXXXXX") || die "mktemp failed"
REVIEW=$(mktemp "$TMPDIR/gate-integrity-review.XXXXXX") || die "mktemp failed"
trap 'rm -f "$HIGH" "$REVIEW"' EXIT INT TERM
: >"$HIGH"; : >"$REVIEW"

emit_diffs() {
	if [ -n "$BASE" ]; then
		git -C "$REPO" diff -M "${BASE}...HEAD"
		return
	fi
	if [ "$STAGED_ONLY" = "1" ]; then
		git -C "$REPO" diff --cached
		return
	fi
	# git diff HEAD covers both staged and unstaged changes.
	git -C "$REPO" diff HEAD
}

report_line() { printf '%s\n' "$1"; }

# 1. Sensitive gate files modified at all. For renames, both the old and
# the new path are inspected (a rename INTO a gate filename counts).
DIFF=$(emit_diffs)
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
# definition).
if [ -z "$BASE" ] && [ "$STAGED_ONLY" != "1" ]; then
	UNTRACKED=$(git -C "$REPO" ls-files --others --exclude-standard)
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
	trap 'rm -f "$HIGH" "$REVIEW" "$UNTRACKED_ADDED"' EXIT INT TERM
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
				*exclude-dirs*|*exclusions:*) report_line "EXCLUSION-RULE|$path|$rest" ;;
			esac
			case "$rest" in
				*allow_to_basic:*true*) report_line "CROSSCONV-WEAKEN|$path|$rest" ;;
			esac
			case "$rest" in
				*enabled:*false*) report_line "ANALYZER-DISABLED|$path|$rest" ;;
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
