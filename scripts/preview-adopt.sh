#!/bin/sh
# preview-adopt.sh - non-destructive adoption preview for go-engineering-kit.
#
# Shows exactly which kit files would be created in a target repository.
# Default mode is DRY-RUN: nothing is written. With --apply, files are
# created ONLY when they do not exist; existing files are never overwritten
# (a <file>.kit-new copy is written instead, with merge instructions).
# Existing modified <file>.kit-new files are also NEVER overwritten.
#
# Usage: preview-adopt.sh --target <dir> --profile <minimal|standard|strict> [--apply]

set -eu

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
KIT_ROOT=$(CDPATH= cd -- "$SCRIPT_DIR/.." && pwd)

die() { printf 'preview-adopt: %s\n' "$1" >&2; exit "${2:-2}"; }
usage() { sed -n '2,11p' "$0" | sed 's/^# \{0,1\}//'; }

TARGET=""
PROFILE=""
APPLY=0

while [ $# -gt 0 ]; do
	case "$1" in
		--target) [ $# -ge 2 ] || die "--target needs a value"; TARGET=$2; shift ;;
		--profile) [ $# -ge 2 ] || die "--profile needs a value"; PROFILE=$2; shift ;;
		--apply) APPLY=1 ;;
		-h|--help) usage; exit 0 ;;
		--) shift; break ;;
		*) die "unknown argument: $1 (try --help)" ;;
	esac
	shift
done

[ -n "$TARGET" ] || { usage; die "--target is required"; }
case "$PROFILE" in
	minimal|standard|strict) ;;
	*) die "--profile must be minimal, standard or strict" ;;
esac
[ -d "$TARGET" ] || die "target directory not found: $TARGET"
TARGET=$(CDPATH= cd -- "$TARGET" && pwd)

SRC_GOLANGCI="$KIT_ROOT/profiles/$PROFILE/.golangci.yml"
SRC_ARCHCHECK="$KIT_ROOT/profiles/strict/archcheck.yaml"
SRC_MAKEFILE="$KIT_ROOT/templates/Makefile.kit"
SRC_AGENTS="$KIT_ROOT/templates/AGENTS.md"
SRC_KIT_CHECK="$KIT_ROOT/scripts/kit-check.sh"
SRC_CHECK_CHANGES="$KIT_ROOT/scripts/check-changes.sh"
SRC_GATE_INTEGRITY="$KIT_ROOT/scripts/check-gate-integrity.sh"

missing=""
[ -f "$SRC_GOLANGCI" ] || missing="$missing $SRC_GOLANGCI"
if [ "$PROFILE" = "strict" ] && [ ! -f "$SRC_ARCHCHECK" ]; then
	missing="$missing $SRC_ARCHCHECK"
fi
[ -f "$SRC_MAKEFILE" ] || missing="$missing $SRC_MAKEFILE"
[ -f "$SRC_AGENTS" ] || missing="$missing $SRC_AGENTS"
[ -f "$SRC_KIT_CHECK" ] || missing="$missing $SRC_KIT_CHECK"
[ -f "$SRC_CHECK_CHANGES" ] || missing="$missing $SRC_CHECK_CHANGES"
[ -f "$SRC_GATE_INTEGRITY" ] || missing="$missing $SRC_GATE_INTEGRITY"
if [ -n "$missing" ]; then
	die "kit source files missing:$missing — the kit installation is incomplete (profiles/, templates/, and scripts/ must be present)" 2
fi

# plan: <src>|<dest>|<action>
# actions: create | kit-new | kit-new-identical | kit-new-preserve | identical | skip
PLAN_FILE=$(mktemp "${TMPDIR:-/tmp}/preview-adopt-plan.XXXXXX") || die "mktemp failed"
trap 'rm -f "$PLAN_FILE"' EXIT INT TERM

add_plan() {
	# $1 = source, $2 = destination name
	_src=$1
	_dst=$2
	if [ ! -e "$TARGET/$_dst" ]; then
		printf '%s|%s|create\n' "$_src" "$_dst" >>"$PLAN_FILE"
	elif cmp -s "$_src" "$TARGET/$_dst"; then
		printf '%s|%s|identical\n' "$_src" "$_dst" >>"$PLAN_FILE"
	elif [ -f "$TARGET/$_dst" ]; then
		_staging="$TARGET/$_dst.kit-new"
		if [ ! -e "$_staging" ]; then
			printf '%s|%s|kit-new\n' "$_src" "$_dst" >>"$PLAN_FILE"
		elif [ -f "$_staging" ] && cmp -s "$_src" "$_staging"; then
			printf '%s|%s|kit-new-identical\n' "$_src" "$_dst" >>"$PLAN_FILE"
		else
			printf '%s|%s|kit-new-preserve\n' "$_src" "$_dst" >>"$PLAN_FILE"
		fi
	else
		# existing directory with the target name: never touch it
		printf '%s|%s|skip\n' "$_src" "$_dst" >>"$PLAN_FILE"
	fi
}

add_plan "$SRC_GOLANGCI" ".golangci.yml"
if [ "$PROFILE" = "strict" ]; then
	add_plan "$SRC_ARCHCHECK" "archcheck.yaml"
fi
add_plan "$SRC_MAKEFILE" "Makefile.kit"
add_plan "$SRC_AGENTS" "AGENTS.md"
add_plan "$SRC_KIT_CHECK" "scripts/kit-check.sh"
add_plan "$SRC_CHECK_CHANGES" "scripts/check-changes.sh"
add_plan "$SRC_GATE_INTEGRITY" "scripts/check-gate-integrity.sh"

copy_with_mode() {
	_csrc=$1
	_cdst=$2
	mkdir -p "$(dirname -- "$_cdst")"
	cp "$_csrc" "$_cdst"
	if [ -x "$_csrc" ]; then
		chmod +x "$_cdst"
	fi
}

CONFLICTS=0
PRESERVED=0
CREATED=0
echo "Adoption preview for $TARGET (profile: $PROFILE, mode: $( [ "$APPLY" = "1" ] && echo APPLY || echo DRY-RUN))"
echo

while IFS='|' read -r src dst action; do
	case "$action" in
		create)
			echo "  create        $dst"
			if [ "$APPLY" = "1" ]; then
				copy_with_mode "$src" "$TARGET/$dst"
				CREATED=$((CREATED + 1))
			fi
			;;
		identical)
			echo "  identical     $dst (already up to date, nothing to do)"
			;;
		kit-new)
			CONFLICTS=$((CONFLICTS + 1))
			echo "  CONFLICT      $dst exists and differs — NEVER overwritten"
			if [ "$APPLY" = "1" ]; then
				copy_with_mode "$src" "$TARGET/$dst.kit-new"
				echo "                  wrote $dst.kit-new; merge manually, then remove the .kit-new file"
			else
				echo "                  (with --apply: written as $dst.kit-new for manual merge)"
			fi
			;;
		kit-new-identical)
			CONFLICTS=$((CONFLICTS + 1))
			echo "  CONFLICT      $dst exists and differs; $dst.kit-new already matches kit (preserved)"
			;;
		kit-new-preserve)
			CONFLICTS=$((CONFLICTS + 1))
			PRESERVED=$((PRESERVED + 1))
			echo "  PRESERVED     $dst.kit-new already exists with local edits — NEVER overwritten"
			echo "                  finish merging $dst.kit-new into $dst and remove $dst.kit-new before re-running"
			;;
		skip)
			CONFLICTS=$((CONFLICTS + 1))
			echo "  skip          $dst exists as a directory; not touched"
			;;
	esac
done <"$PLAN_FILE"

echo
if [ "$APPLY" = "1" ]; then
	echo "Applied: $CREATED file(s) created, $CONFLICTS conflict(s) left for manual merge ($PRESERVED edited .kit-new preserved)."
	if [ "$PRESERVED" -gt 0 ]; then
		exit 1
	fi
else
	echo "Dry run only: nothing was written. Re-run with --apply to create the files above."
fi

exit 0
