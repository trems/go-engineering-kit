#!/bin/sh
# check-changes.sh - brownfield incremental enforcement.
#
# Lints and architecture-checks ONLY new/changed lines since a base
# revision. Fail-closed: if the baseline cannot be established (missing
# revision, shallow clone), the script exits 2 instead of passing.
#
# Usage: check-changes.sh [--dir <module-dir>] [--base <git-ref>]
#                         [--config <golangci.yml>] [--archcheck-bin <path>]
#                         [--archcheck-config <archcheck.yaml>]
#                         [--profile <minimal|standard|strict>]
#                         [--whole-files]
#
# Exit codes: 0 clean, 1 findings, 2 fail-closed baseline/environment error.
#
# Base revision resolution order:
#   1. --base <ref>
#   2. $CI_MERGE_REQUEST_DIFF_BASE_SHA (GitLab)
#   3. git merge-base HEAD origin/$CI_MERGE_REQUEST_TARGET_BRANCH_NAME
#   4. git merge-base HEAD <default branch> (origin/HEAD, origin/main, origin/master)

set -eu

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
KIT_ROOT=$(CDPATH= cd -- "$SCRIPT_DIR/.." && pwd)

die() { printf 'check-changes: %s\n' "$1" >&2; exit "${2:-2}"; }
log() { printf 'check-changes: %s\n' "$1" >&2; }
usage() { sed -n '2,20p' "$0" | sed 's/^# \{0,1\}//'; }

DIR="."
BASE=""
CONFIG=""
ARCHCHECK_BIN=""
ARCHCHECK_CONFIG=""
PROFILE=standard
WHOLE_FILES=0
SUB=""

while [ $# -gt 0 ]; do
	case "$1" in
		--dir) [ $# -ge 2 ] || die "--dir needs a value"; DIR=$2; shift ;;
		--base) [ $# -ge 2 ] || die "--base needs a value"; BASE=$2; shift ;;
		--config) [ $# -ge 2 ] || die "--config needs a value"; CONFIG=$2; shift ;;
		--archcheck-bin) [ $# -ge 2 ] || die "--archcheck-bin needs a value"; ARCHCHECK_BIN=$2; shift ;;
		--archcheck-config) [ $# -ge 2 ] || die "--archcheck-config needs a value"; ARCHCHECK_CONFIG=$2; shift ;;
		--profile) [ $# -ge 2 ] || die "--profile needs a value"; PROFILE=$2; shift ;;
		--whole-files) WHOLE_FILES=1 ;;
		-h|--help) usage; exit 0 ;;
		check-changes) ;; # subcommand token forwarded from kit-check.sh
		--) shift; break ;;
		*) die "unknown argument: $1 (try --help)" ;;
	esac
	shift
done

[ -d "$DIR" ] || die "directory not found: $DIR"

# Canonicalize explicit paths while the caller's cwd is still current.
abs_path() {
	_p=$1
	_dir=$(dirname -- "$_p")
	_base=$(basename -- "$_p")
	_phys=$(CDPATH= cd -P -- "$_dir" 2>/dev/null && pwd) || return 1
	printf '%s/%s\n' "$_phys" "$_base"
}

if [ -n "$CONFIG" ]; then
	[ -f "$CONFIG" ] || die "golangci-lint config not found: $CONFIG"
	CONFIG=$(abs_path "$CONFIG") || die "cannot resolve --config"
fi
if [ -n "$ARCHCHECK_CONFIG" ]; then
	[ -f "$ARCHCHECK_CONFIG" ] || die "archcheck config not found: $ARCHCHECK_CONFIG"
	ARCHCHECK_CONFIG=$(abs_path "$ARCHCHECK_CONFIG") || die "cannot resolve --archcheck-config"
fi
if [ -n "$ARCHCHECK_BIN" ]; then
	[ -x "$ARCHCHECK_BIN" ] || die "archcheck binary not executable: $ARCHCHECK_BIN"
	ARCHCHECK_BIN=$(abs_path "$ARCHCHECK_BIN") || die "cannot resolve --archcheck-bin"
fi

# -P resolves symlinks so module paths match what git reports (macOS /var
# vs /private/var); otherwise --new-from-rev path matching silently breaks.
MODULE_DIR=$(cd -P -- "$DIR" && pwd)

# --- fail-closed environment checks ---------------------------------------

git -C "$MODULE_DIR" rev-parse --is-inside-work-tree >/dev/null 2>&1 \
	|| die "target is not inside a git repository: $MODULE_DIR"

GIT_ROOT=$(git -C "$MODULE_DIR" rev-parse --show-toplevel)
MODULE_PREFIX=${MODULE_DIR#"$GIT_ROOT"/}
[ "$MODULE_PREFIX" = "$MODULE_DIR" ] && MODULE_PREFIX=""
[ -z "$MODULE_PREFIX" ] && MODULE_DIR_IS_ROOT=1 || MODULE_DIR_IS_ROOT=0

# to_module_rel <git-root-relative-path>: strip the module prefix.
to_module_rel() {
	_p=$1
	if [ "$MODULE_DIR_IS_ROOT" = "1" ]; then
		printf '%s\n' "$_p"
		return
	fi
	case "$_p" in
		"$MODULE_PREFIX"/*) printf '%s\n' "${_p#"$MODULE_PREFIX"/}" ;;
		*) printf '%s\n' "$_p" ;;
	esac
}

# list_changed_pkg_dirs: unique package dirs (or "." for module root) of
# every changed Go file.
list_changed_pkg_dirs() {
	printf '%s\n' "$ALL_CHANGED" | while IFS= read -r f; do
		case "$f" in
			*/*) printf '%s\n' "${f%/*}" ;;
			*) printf '%s\n' "." ;;
		esac
	done | sort -u
}

# filter_unchanged_at_base: keep only dirs with no tracked content at the
# merge-base (i.e. genuinely new packages).
filter_unchanged_at_base() {
	while IFS= read -r d; do
		if [ "$d" = "." ]; then
			# module root: "new" only if the module directory itself had
			# no tracked content at the merge-base
			_prefix="$MODULE_PREFIX"
			[ -n "$_prefix" ] || _prefix="."
			git -C "$GIT_ROOT" ls-tree --name-only "$MERGE_BASE" -- "$_prefix" 2>/dev/null | grep -q . || printf '%s\n' "$d"
		else
			git -C "$GIT_ROOT" ls-tree --name-only "$MERGE_BASE" -- "${MODULE_PREFIX}${MODULE_PREFIX:+/}$d" 2>/dev/null | grep -q . || printf '%s\n' "$d"
		fi
	done
}

# normalize_finding_path <path-from-diagnostic>: archcheck may emit
# absolute or relative paths; map any of them onto a module-relative path
# so they can be matched against ALL_CHANGED / NEW_PKGS.
normalize_finding_path() {
	_p=$1
	case "$_p" in
		"$MODULE_DIR"/*)
			_p=${_p#"$MODULE_DIR"/} ;;
		"$GIT_ROOT"/*)
			_p=$(to_module_rel "${_p#"$GIT_ROOT"/}") ;;
		/*)
			# absolute path possibly via a symlink (macOS /var vs /private/var):
			# physically resolve, then re-match against module/git prefixes
			_dir=$(dirname -- "$_p")
			_canon=$(CDPATH= cd -P -- "$_dir" 2>/dev/null && pwd) || _canon=""
			if [ -n "$_canon" ]; then
				_p="$_canon/$(basename -- "$_p")"
			fi
			case "$_p" in
				"$MODULE_DIR"/*) _p=${_p#"$MODULE_DIR"/} ;;
				"$GIT_ROOT"/*) _p=$(to_module_rel "${_p#"$GIT_ROOT"/}") ;;
			esac
			;;
		./*)
			_p=${_p#./} ;;
	esac
	printf '%s\n' "$_p"
}

resolve_base() {
	if [ -n "$BASE" ]; then
		printf '%s\n' "$BASE"
		return
	fi
	if [ -n "${CI_MERGE_REQUEST_DIFF_BASE_SHA:-}" ]; then
		printf '%s\n' "$CI_MERGE_REQUEST_DIFF_BASE_SHA"
		return
	fi
	if [ -n "${CI_MERGE_REQUEST_TARGET_BRANCH_NAME:-}" ]; then
		printf '%s\n' "origin/$CI_MERGE_REQUEST_TARGET_BRANCH_NAME"
		return
	fi
	for candidate in origin/HEAD origin/main origin/master main master; do
		if git -C "$GIT_ROOT" rev-parse --verify --quiet "$candidate" >/dev/null 2>&1; then
			printf '%s\n' "$candidate"
			return
		fi
	done
	printf '%s\n' ""
}

BASE_REF=$(resolve_base)
if [ -z "$BASE_REF" ]; then
	die "could not determine a base revision (pass --base <ref>, set CI_MERGE_REQUEST_DIFF_BASE_SHA, or fetch origin). NEVER treat a missing baseline as passing. If this is a shallow clone, fix with 'git fetch --unshallow' or GIT_DEPTH: 0." 2
fi

if ! git -C "$GIT_ROOT" rev-parse --verify --quiet "${BASE_REF}^{commit}" >/dev/null 2>&1; then
	die "base revision does not resolve: '$BASE_REF'. Fetch the branch/history first (e.g. git fetch origin). Refusing to pass without a baseline. If this is a shallow clone, fix with 'git fetch --unshallow' or GIT_DEPTH: 0." 2
fi

IS_SHALLOW=$(git -C "$GIT_ROOT" rev-parse --is-shallow-repository 2>/dev/null || echo false)
MERGE_BASE=$(git -C "$GIT_ROOT" merge-base HEAD "$BASE_REF" 2>/dev/null || echo "")
if [ -z "$MERGE_BASE" ]; then
	if [ "$IS_SHALLOW" = "true" ]; then
		die "shallow clone: no merge-base between HEAD and '$BASE_REF'. Fix with 'git fetch --unshallow' or set GIT_DEPTH: 0 in CI. Refusing to pass without a baseline." 2
	fi
	die "no merge-base between HEAD and '$BASE_REF' (histories unrelated?). Pass --base with a common ancestor. Refusing to pass without a baseline." 2
fi

if ! git -C "$GIT_ROOT" cat-file -e "${MERGE_BASE}^{commit}" 2>/dev/null; then
	if [ "$IS_SHALLOW" = "true" ]; then
		die "shallow clone: merge-base commit $MERGE_BASE is not present locally. Fix with 'git fetch --unshallow' or GIT_DEPTH: 0." 2
	fi
	die "merge-base commit $MERGE_BASE is not present locally. Fetch deeper history (git fetch --deepen=200)." 2
fi

log "baseline: merge-base $(printf '%.12s' "$MERGE_BASE") (from '$BASE_REF', shallow=$IS_SHALLOW)"

# --- changed file sets -----------------------------------------------------

# All added/copied/modified/renamed files since merge-base, relative to the
# module directory, -M handles renames cleanly.
CHANGED_FILES=$(git -C "$GIT_ROOT" diff --name-only -M --diff-filter=ACMR "${MERGE_BASE}...HEAD" 2>/dev/null \
	| while IFS= read -r f; do to_module_rel "$f"; done \
	| grep -E '\.go$' || true)

# Untracked new Go files (local dev before `git add`) are invisible to
# `golangci-lint --new-from-rev`, so track them separately and lint them below.
UNTRACKED_GO=$(git -C "$GIT_ROOT" ls-files --others --exclude-standard 2>/dev/null \
	| while IFS= read -r f; do
		_rel=$(to_module_rel "$f")
		[ -f "$MODULE_DIR/$_rel" ] && printf '%s\n' "$_rel"
	done \
	| grep -E '\.go$' || true)

# Uncommitted changes count as "new" too (local developer run).
UNCOMMITTED=$( { git -C "$GIT_ROOT" diff --name-only -M --diff-filter=ACMR HEAD 2>/dev/null \
	| while IFS= read -r f; do to_module_rel "$f"; done \
	| grep -E '\.go$' || true; printf '%s\n' "$UNTRACKED_GO"; } \
	| sort -u | grep -v '^$' || true)

ALL_CHANGED=$(printf '%s\n%s\n' "$CHANGED_FILES" "$UNCOMMITTED" | sort -u | grep -v '^$' || true)
if [ -z "$ALL_CHANGED" ]; then
	log "no changed Go files since baseline: nothing to check"
	exit 0
fi

# --- golangci-lint on new lines --------------------------------------------

if ! command -v golangci-lint >/dev/null 2>&1; then
	die "golangci-lint not found in PATH" 2
fi

gargs=""
_cfg="$CONFIG"
if [ -z "$_cfg" ] && [ -f "$MODULE_DIR/.golangci.yml" ]; then
	_cfg=""
elif [ -z "$_cfg" ] && [ -f "$MODULE_DIR/.golangci.yaml" ]; then
	_cfg=""
elif [ -z "$_cfg" ] && [ -f "$KIT_ROOT/profiles/$PROFILE/.golangci.yml" ]; then
	_cfg="$KIT_ROOT/profiles/$PROFILE/.golangci.yml"
fi

LINT_TMP=$(mktemp "${TMPDIR:-/tmp}/check-changes-lint.XXXXXX") || die "mktemp failed"
UNTRACKED_TMP=$(mktemp "${TMPDIR:-/tmp}/check-changes-untracked.XXXXXX") || die "mktemp failed"
ARCH_TMP=$(mktemp "${TMPDIR:-/tmp}/check-changes-arch.XXXXXX") || die "mktemp failed"
trap 'rm -f "$LINT_TMP" "$UNTRACKED_TMP" "$ARCH_TMP"' EXIT INT TERM

cd "$MODULE_DIR"
FINDINGS=0

# Build the golangci-lint argv with set -- so paths with spaces survive.
set -- run
[ -n "$_cfg" ] && set -- "$@" -c "$_cfg"
set -- "$@" --new-from-rev="$MERGE_BASE"
[ "$WHOLE_FILES" = "1" ] && set -- "$@" --whole-files
set -- "$@" ./...

# golangci-lint needs the diff relative to its working directory; running
# inside the module directory makes --new-from-rev line up with it.
set +e
golangci-lint "$@" >"$LINT_TMP" 2>&1
LINT_RC=$?
set -e
if [ "$LINT_RC" -gt 1 ]; then
	sed 's/^/  /' "$LINT_TMP" >&2
	die "golangci-lint failed to run (exit $LINT_RC)" 2
fi
if [ "$LINT_RC" = "1" ]; then
	FINDINGS=1
	echo "golangci-lint found NEW issues since baseline:"
	sed 's/^/  /' "$LINT_TMP"
fi

# `golangci-lint --new-from-rev` diffs against git and skips untracked files.
# When new untracked Go files exist locally, lint the module and filter
# diagnostics strictly to those untracked files so full package types resolve.
if [ -n "$UNTRACKED_GO" ]; then
	set -- run
	[ -n "$_cfg" ] && set -- "$@" -c "$_cfg"
	set -- "$@" --output.text.print-issued-lines=false ./...

	set +e
	golangci-lint "$@" >"$UNTRACKED_TMP" 2>&1
	UNTRACKED_RC=$?
	set -e
	if [ "$UNTRACKED_RC" -gt 1 ]; then
		sed 's/^/  /' "$UNTRACKED_TMP" >&2
		die "golangci-lint failed while checking untracked files (exit $UNTRACKED_RC)" 2
	fi
	if [ "$UNTRACKED_RC" = "1" ]; then
		UNTRACKED_HITS=$(grep -E '^[^ ].*:[0-9]+:[0-9]+:' "$UNTRACKED_TMP" | while IFS= read -r line; do
			_f=$(normalize_finding_path "${line%%:*}")
			if printf '%s\n' "$UNTRACKED_GO" | grep -qxF "$_f"; then
				printf '%s\n' "$line"
			fi
		done || true)
		if [ -n "$UNTRACKED_HITS" ]; then
			FINDINGS=1
			echo "golangci-lint found issues in NEW untracked files:"
			printf '%s\n' "$UNTRACKED_HITS" | sed 's/^/  /'
		fi
	fi
fi

# --- archcheck filtered to changed files and new packages ------------------

_aconfig="$ARCHCHECK_CONFIG"
if [ -z "$_aconfig" ]; then
	if [ -f "$MODULE_DIR/archcheck.yaml" ]; then
		_aconfig="$MODULE_DIR/archcheck.yaml"
	elif [ -f "$MODULE_DIR/.archcheck.yaml" ]; then
		_aconfig="$MODULE_DIR/.archcheck.yaml"
	fi
fi

if [ -n "$_aconfig" ]; then
	[ -n "$ARCHCHECK_BIN" ] && _abin="$ARCHCHECK_BIN" || {
		if [ -x "$KIT_ROOT/bin/archcheck" ]; then
			_abin="$KIT_ROOT/bin/archcheck"
		elif command -v archcheck >/dev/null 2>&1; then
			_abin=$(command -v archcheck)
		else
			die "archcheck configured ($_aconfig) but no archcheck binary found; run 'make build-archcheck' or pass --archcheck-bin" 2
		fi
	}

	set +e
	"$_abin" -config "$_aconfig" ./... >"$ARCH_TMP" 2>&1
	ARCH_RC=$?
	set -e
	if [ "$ARCH_RC" = "1" ]; then
		sed 's/^/  /' "$ARCH_TMP" >&2
		die "archcheck failed to run (config or load error)" 2
	fi

	# New packages: directories containing changed files that did not exist
	# at the merge-base. Root-level files (package ".") are handled too.
	# (The case statement lives in a function: bash-in-posix-mode misparses
	# multi-line case inside $( ) command substitution.)
	NEW_PKGS=$(list_changed_pkg_dirs | filter_unchanged_at_base)

	ARCH_FINDINGS=$(grep '\[ARCH00' "$ARCH_TMP" || true)
	if [ -n "$ARCH_FINDINGS" ]; then
		RELEVANT=$(printf '%s\n' "$ARCH_FINDINGS" | while IFS= read -r line; do
			_f=$(normalize_finding_path "${line%%:*}")
			_d=$(printf '%s\n' "$_f" | sed 's|/[^/]*$||')
			if printf '%s\n' "$ALL_CHANGED" | grep -qxF "$_f"; then
				printf '%s\n' "$line"
			elif printf '%s\n' "$NEW_PKGS" | grep -qxF "$_d"; then
				printf '%s\n' "$line"
			fi
		done || true)
		if [ -n "$RELEVANT" ]; then
			FINDINGS=1
			echo "archcheck found issues in changed files/new packages since baseline:"
			printf '%s\n' "$RELEVANT" | sed 's/^/  /'
		fi
	fi
	if [ "$ARCH_RC" != "0" ] && [ "$ARCH_RC" != "3" ]; then
		sed 's/^/  /' "$ARCH_TMP" >&2
		die "archcheck exited with unexpected code $ARCH_RC" 2
	fi
fi

if [ "$FINDINGS" = "1" ]; then
	log "FAILED: new violations since baseline (fix them or, for legacy code, see docs/brownfield.md)"
	exit 1
fi
log "PASSED: no new violations since baseline"
exit 0
