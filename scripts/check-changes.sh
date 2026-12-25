#!/bin/sh
# check-changes.sh - brownfield incremental enforcement.
#
# Lints and architecture-checks ONLY new/changed lines since a base
# revision. Fail-closed: if the baseline cannot be established (missing
# revision, shallow clone), the script exits 2 instead of passing.
#
# When the kit's Go core is available (--kit-engine-bin, $KIT_ROOT/bin/
# kit-engine, or `kit-engine` in PATH), all work is delegated to
# `kit-engine check-changes` (hunk-level archcheck diff filtering,
# multi-module discovery, tags, severity tiers, JSON/Markdown output).
# Without it, this script runs a clean POSIX-shell fallback for
# single-module repos.
#
# Usage: check-changes.sh [--dir <module-dir>] [--base <git-ref>]
#                         [--config <golangci.yml>] [--archcheck-bin <path>]
#                         [--archcheck-config <archcheck.yaml>]
#                         [--profile <minimal|standard|strict>]
#                         [--whole-files]
#                         [--tags <list>] [--multi-module <auto|on|off>]
#                         [--severity-config <file>]
#                         [--rule-severity <rule>=<level>]... (repeatable)
#                         [--fail-on-advisory] [--design-metrics] [--explain-metrics]
#                         [--format <text|json|markdown>]
#                         [--kit-root <path>] [--kit-engine-bin <path>]
#
# Exit codes: 0 clean (advisory/audit allowed), 1 blocking findings
# (2 with fail-closed baseline/environment error; 1 also when advisory
# findings exist and --fail-on-advisory is passed).
#
# Base revision resolution order:
#   1. --base <ref>
#   2. $CI_MERGE_REQUEST_DIFF_BASE_SHA (GitLab)
#   3. git merge-base HEAD origin/$CI_MERGE_REQUEST_TARGET_BRANCH_NAME
#   4. git merge-base HEAD <default branch> (origin/HEAD, origin/main, origin/master)
#
# Build tags: --tags <list> wins, then $KIT_GO_TAGS, then `-tags=...` in
# $GOFLAGS. KIT_ALLOW_PARALLEL_RUNNERS=0 disables parallel golangci-lint
# runners in both the engine and the shell fallback.

set -eu

# Never let read-only git calls inside tools rewrite .git/index stat-cache bytes.
GIT_OPTIONAL_LOCKS=0
export GIT_OPTIONAL_LOCKS
_git_cfg_n=${GIT_CONFIG_COUNT:-0}
case "$_git_cfg_n" in ''|*[!0-9]*) _git_cfg_n=0 ;; esac
if [ "$_git_cfg_n" = "0" ]; then
	GIT_CONFIG_COUNT=1
	GIT_CONFIG_KEY_0=diff.autoRefreshIndex
	GIT_CONFIG_VALUE_0=false
	export GIT_CONFIG_COUNT GIT_CONFIG_KEY_0 GIT_CONFIG_VALUE_0
fi

# -P resolves symlinks: a kit checkout reached through a symlink must still
# resolve profiles against the physical root (macOS /var vs /private/var,
# adopted-repo symlinks).
SCRIPT_DIR=$(CDPATH= cd -P -- "$(dirname -- "$0")" && pwd)
KIT_ROOT=$(CDPATH= cd -P -- "$SCRIPT_DIR/.." && pwd)

die() { printf 'check-changes: %s\n' "$1" >&2; exit "${2:-2}"; }
log() { printf 'check-changes: %s\n' "$1" >&2; }
usage() { sed -n '2,40p' "$0" | sed 's/^# \{0,1\}//'; }

# git_ro: read-only git with machine-readable output pinned: no color, no
# path quoting (spaces stay literal), no prefix/textconv surprises, no index
# refresh. Every `git diff` / `git ls-files` call below goes through it so
# user config (e.g. color.ui=always) can never corrupt path parsing.
git_ro() {
	git -c color.ui=false -c core.quotePath=false -c diff.autoRefreshIndex=false \
		-c diff.noprefix=false -c diff.mnemonicPrefix=false -c diff.relative=false "$@"
}

DIR="."
BASE=""
CONFIG=""
ARCHCHECK_BIN=""
ARCHCHECK_CONFIG=""
PROFILE=standard
WHOLE_FILES=0
TAGS=""
MULTI_MODULE=""
SEVERITY_CONFIG=""
RULE_SEVERITY=""
FAIL_ON_ADVISORY=0
DESIGN_METRICS=0
EXPLAIN_METRICS=0
FORMAT=""
KIT_ROOT_ARG=""
KIT_ENGINE_BIN=""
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
		--tags) [ $# -ge 2 ] || die "--tags needs a value"; TAGS=$2; shift ;;
		--multi-module) [ $# -ge 2 ] || die "--multi-module needs a value"; MULTI_MODULE=$2; shift ;;
		--severity-config) [ $# -ge 2 ] || die "--severity-config needs a value"; SEVERITY_CONFIG=$2; shift ;;
		--rule-severity)
			[ $# -ge 2 ] || die "--rule-severity needs a <rule>=<level> value"
			case "$2" in *=blocking|*=advisory|*=audit|*=off) ;; *) die "--rule-severity wants <rule>=<level> with level blocking|advisory|audit|off" ;; esac
			RULE_SEVERITY="$RULE_SEVERITY $2"; shift ;;
		--fail-on-advisory) FAIL_ON_ADVISORY=1 ;;
		--design-metrics) DESIGN_METRICS=1 ;;
		--explain-metrics) EXPLAIN_METRICS=1 ;;
		--format) [ $# -ge 2 ] || die "--format needs a value"; FORMAT=$2; shift ;;
		--kit-root) [ $# -ge 2 ] || die "--kit-root needs a value"; KIT_ROOT_ARG=$2; shift ;;
		--kit-engine-bin) [ $# -ge 2 ] || die "--kit-engine-bin needs a value"; KIT_ENGINE_BIN=$2; shift ;;
		-h|--help) usage; exit 0 ;;
		check-changes) ;; # subcommand token forwarded from kit-check.sh
		--) shift; break ;;
		*) die "unknown argument: $1 (try --help)" ;;
	esac
	shift
done

case "$MULTI_MODULE" in ""|auto|on|off) ;; *) die "--multi-module wants auto|on|off" ;; esac
case "$FORMAT" in ""|text|json|markdown) ;; *) die "--format wants text|json|markdown" ;; esac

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
if [ -n "$SEVERITY_CONFIG" ]; then
	[ -f "$SEVERITY_CONFIG" ] || die "severity config not found: $SEVERITY_CONFIG"
	SEVERITY_CONFIG=$(abs_path "$SEVERITY_CONFIG") || die "cannot resolve --severity-config"
fi

if [ -n "$KIT_ROOT_ARG" ]; then
	[ -d "$KIT_ROOT_ARG" ] || die "kit root not found: $KIT_ROOT_ARG"
	# Physical resolution: prepare_profile_config compares against the
	# physical kit dir of the --config, so a symlinked --kit-root must
	# canonicalize the same way (abs_path would keep the symlink).
	KIT_ROOT_ARG=$(CDPATH= cd -P -- "$KIT_ROOT_ARG" && pwd) || die "cannot resolve --kit-root" 2
fi

# --- kit-engine delegation --------------------------------------------------

# Resolve the kit's Go core; empty means "use the shell fallback".
resolve_kit_engine() {
	_e=""
	if [ -n "$KIT_ENGINE_BIN" ]; then
		[ -x "$KIT_ENGINE_BIN" ] || die "kit-engine binary not executable: $KIT_ENGINE_BIN"
		_e=$KIT_ENGINE_BIN
	elif [ -x "$KIT_ROOT/bin/kit-engine" ]; then
		_e="$KIT_ROOT/bin/kit-engine"
	elif command -v kit-engine >/dev/null 2>&1; then
		_e=$(command -v kit-engine)
	fi
	printf '%s\n' "$_e"
}

ENGINE=$(resolve_kit_engine)
if [ -n "$ENGINE" ]; then
	# Engine kit root: explicit --kit-root wins; otherwise this kit checkout
	# helps PATH-installed binaries locate profiles/binaries.
	ENGINE_KIT_ROOT=$KIT_ROOT
	[ -n "$KIT_ROOT_ARG" ] && ENGINE_KIT_ROOT=$KIT_ROOT_ARG
	# KIT_ALLOW_PARALLEL_RUNNERS=0 must reach the engine (default is true).
	ENGINE_PARALLEL=""
	[ "${KIT_ALLOW_PARALLEL_RUNNERS:-1}" = "0" ] && ENGINE_PARALLEL="--allow-parallel-runners=false"
	# The Go core implements every check-changes flag natively; forward.
	set -- check-changes --dir "$DIR" --profile "$PROFILE" --kit-root "$ENGINE_KIT_ROOT"
	[ -n "$BASE" ] && set -- "$@" --base "$BASE"
	[ -n "$CONFIG" ] && set -- "$@" --config "$CONFIG"
	[ -n "$ARCHCHECK_BIN" ] && set -- "$@" --archcheck-bin "$ARCHCHECK_BIN"
	[ -n "$ARCHCHECK_CONFIG" ] && set -- "$@" --archcheck-config "$ARCHCHECK_CONFIG"
	[ -n "$TAGS" ] && set -- "$@" --tags "$TAGS"
	[ -n "$MULTI_MODULE" ] && set -- "$@" --multi-module "$MULTI_MODULE"
	[ -n "$SEVERITY_CONFIG" ] && set -- "$@" --severity-config "$SEVERITY_CONFIG"
	for _rs in $RULE_SEVERITY; do set -- "$@" --rule-severity "$_rs"; done
	[ "$FAIL_ON_ADVISORY" = "1" ] && set -- "$@" --fail-on-advisory
	[ "$DESIGN_METRICS" = "1" ] && set -- "$@" --design-metrics
	[ "$EXPLAIN_METRICS" = "1" ] && set -- "$@" --explain-metrics
	[ "$WHOLE_FILES" = "1" ] && set -- "$@" --whole-files
	[ -n "$FORMAT" ] && set -- "$@" --format "$FORMAT"
	[ -n "$ENGINE_PARALLEL" ] && set -- "$@" "$ENGINE_PARALLEL"
	exec "$ENGINE" "$@"
fi

# Shell fallback: severity tiers and formats are kit-engine features; make the
# limitation explicit instead of silent. The fallback DOES apply
# --fail-on-advisory to archcheck advisory findings, but --rule-severity and
# --severity-config (arbitrary per-rule tiers) require kit-engine: fail closed
# instead of silently ignoring the requested policy.
if [ -n "$RULE_SEVERITY" ] || [ -n "$SEVERITY_CONFIG" ]; then
	die "--rule-severity/--severity-config require kit-engine (build bin/kit-engine or pass --kit-engine-bin); the shell fallback cannot honor policy overrides" 2
fi
if [ "$DESIGN_METRICS" = "1" ] || [ "$EXPLAIN_METRICS" = "1" ]; then
	die "--design-metrics/--explain-metrics require kit-engine (build bin/kit-engine or pass --kit-engine-bin); the shell fallback cannot collect or explain design telemetry" 2
fi
[ "$FAIL_ON_ADVISORY" = "0" ] || log "--fail-on-advisory applies to archcheck advisory findings in the shell fallback; --rule-severity/--severity-config tiers require kit-engine"
case "$FORMAT" in ""|text) ;; *) log "shell fallback prints text output only (requested: --format $FORMAT)" ;; esac
# --multi-module on is a kit-engine feature: without it the fallback would
# silently check only one module, so fail closed instead.
if [ "$MULTI_MODULE" = "on" ]; then
	die "--multi-module on requires kit-engine (build bin/kit-engine or pass --kit-engine-bin); single-module fallback cannot check every module" 2
fi

# Build tags: explicit flag > KIT_GO_TAGS > `-tags=` in GOFLAGS.
if [ -z "$TAGS" ]; then
	TAGS=${KIT_GO_TAGS:-}
fi
if [ -z "$TAGS" ] && [ -n "${GOFLAGS:-}" ]; then
	TAGS=$(printf '%s\n' $GOFLAGS | sed -n 's/^--\{0,1\}tags=//p' | head -n 1)
fi
if [ -n "$TAGS" ]; then
	# Normalize commas, spaces, and tabs to a single comma list: GOFLAGS is
	# whitespace-split, so `-tags=a, b` would leak `b` as a stray argument.
	TAGS=$( { printf '%s' "$TAGS" | tr ', \t' '\n\n\n' | grep . || true; } | paste -sd, - )
	# go vet / go test / go list (and go/packages for archcheck) read GOFLAGS.
	GOFLAGS="${GOFLAGS:+$GOFLAGS }-tags=$TAGS"
	export GOFLAGS
	log "build tags: $TAGS"
fi

# -P resolves symlinks so module paths match what git reports (macOS /var
# vs /private/var); otherwise --new-from-rev path matching silently breaks.
MODULE_DIR=$(CDPATH= cd -P -- "$DIR" && pwd) || die "cannot resolve --dir" 2

# --- fail-closed environment checks ---------------------------------------

git -C "$MODULE_DIR" rev-parse --is-inside-work-tree >/dev/null 2>&1 \
	|| die "target is not inside a git repository: $MODULE_DIR"

GIT_ROOT=$(git -C "$MODULE_DIR" rev-parse --show-toplevel) \
	|| die "git rev-parse --show-toplevel failed (exit $?)" 2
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

# module_path <git-root-relative-path>: module-relative path for paths inside
# the module directory; empty for paths outside it (a non-root --dir must
# never let external changes trigger or skip its checks).
module_path() {
	_p=$1
	if [ "$MODULE_DIR_IS_ROOT" = "1" ]; then
		printf '%s\n' "$_p"
		return
	fi
	case "$_p" in
		"$MODULE_PREFIX"/*) printf '%s\n' "${_p#"$MODULE_PREFIX"/}" ;;
	esac
}

# dirname_sh / basename_sh: POSIX field splits without a fork; dirname_sh
# yields "." for slash-less paths (so root renames compare equal).
dirname_sh() {
	case "$1" in
		*/*) printf '%s\n' "${1%/*}" ;;
		*) printf '%s\n' "." ;;
	esac
}

basename_sh() {
	printf '%s\n' "${1##*/}"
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
		else
			_prefix="${MODULE_PREFIX}${MODULE_PREFIX:+/}$d"
		fi
		# --literal-pathspecs: glob-metachar filenames (a[1].go) must match
		# literally; a failed match must never mark an existing package "new".
		_tree=$(git --literal-pathspecs -C "$GIT_ROOT" ls-tree --name-only "$MERGE_BASE" -- "$_prefix") \
			|| die "git ls-tree failed for '$_prefix' (exit $?)" 2
		# grep exit 1 = no tracked content at the merge-base: keep the dir.
		printf '%s\n' "$_tree" | grep -q . || printf '%s\n' "$d"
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
	# With an external --config, findings may be reported relative to the
	# config's directory (mirrors diff.NormalizeFindingPath): resolve only
	# when the file is not already present inside the module/repo.
	if [ -n "$CFG_DIR_HINT" ] && ! [ -f "$MODULE_DIR/$_p" ]; then
		case "$_p" in
			/*) ;;
			*)
				_j="$CFG_DIR_HINT/$_p"
				if [ -f "$_j" ]; then
					_c=$(CDPATH= cd -P -- "$(dirname_sh "$_j")" 2>/dev/null && pwd) || _c=""
					if [ -n "$_c" ]; then
						_j="$_c/$(basename_sh "$_j")"
						case "$_j" in
							"$MODULE_DIR"/*) _p=${_j#"$MODULE_DIR"/} ;;
							"$GIT_ROOT"/*) _p=$(to_module_rel "${_j#"$GIT_ROOT"/}") ;;
						esac
					fi
				fi
				;;
		esac
	fi
	# gitroot path mode reports git-root-relative paths; remap them onto the
	# module when they resolve inside the repo but not inside the module.
	if ! [ -f "$MODULE_DIR/$_p" ] && [ -n "$MODULE_PREFIX" ] && [ -f "$GIT_ROOT/$_p" ]; then
		_p=$(to_module_rel "$_p")
	fi
	printf '%s\n' "$_p"
}

# diag_path_golangci <diagnostic-line>: file path of a golangci-lint
# diagnostic (`path:line[:col]: message`), stripped from the right so
# filenames containing ':' survive (unlike ${line%%:*}).
diag_path_golangci() {
	printf '%s\n' "$1" | sed -E -e 's/:[0-9]+:[0-9]+:[[:space:]].*$//' -e 's/:[0-9]+:[[:space:]].*$//'
}

# diag_line_golangci <diagnostic-line>: the line number of a golangci-lint
# diagnostic, keeping ':' inside filenames intact (a:b.go:42:10: msg -> 42,
# a: b.go:42:10: errcheck: msg -> 42): strip the exact parsed path prefix,
# then read the leading numeric field.
diag_line_golangci() {
	_line=$1
	_rawp=$(diag_path_golangci "$_line")
	printf '%s\n' "$_line" | awk -F: -v p="$_rawp" '
		{
			if (index($0, p ":") != 1) { exit }
			rest = substr($0, length(p) + 2)
			n = split(rest, a, ":")
			if (n >= 1 && a[1] ~ /^[0-9]+$/) print a[1]
		}'
}

# diag_path_arch <finding-line>: file path of an archcheck finding
# (`path:line[:col]: [ARCHnnn] ...`), keeping ':' inside filenames intact.
diag_path_arch() {
	printf '%s\n' "$1" | sed -E -e 's/: \[ARCH.*//' -e 's/:[0-9]+(:[0-9]+)?$//'
}

# diag_line_arch <finding-line>: the line number of an archcheck finding
# location (second-to-last numeric when a column is present).
diag_line_arch() {
	printf '%s\n' "$1" | sed -E 's/: \[ARCH.*//' \
		| awk -F: '{ n = NF; if ($n ~ /^[0-9]+$/ && $(n-1) ~ /^[0-9]+$/) print $(n-1); else if ($n ~ /^[0-9]+$/) print $n }'
}

# has_added_line <module-rel path> <line>: is <line> an added line of <path>
# vs the merge-base (working tree, incl. staged/unstaged)? Reads ADDED_TMP
# ("<path>\t<start>\t<count>" per hunk, tab-separated so spaced filenames
# match); exit 0 = yes.
has_added_line() {
	awk -F'\t' -v f="$1" -v ln="$2" '
		$1 == f && $2 ~ /^[0-9]+$/ && $3 ~ /^[0-9]+$/ {
			if (ln >= $2 && ln < $2 + $3) found = 1
		}
		END { if (found) exit 0; exit 1 }
	' "$ADDED_TMP"
}

# build_added_lines: populate ADDED_TMP from `git diff -U0` per changed file.
# Deletion-only edits add nothing; untracked files are handled separately.
# Renamed destinations diff BOTH paths with -M so a same-dir rename+edit
# (R0xx) records only the truly added/edited lines, not the whole file.
build_added_lines() {
	: >"$ADDED_TMP"
	while IFS= read -r f; do
		[ -n "$f" ] || continue
		_gr=$f
		[ -z "$MODULE_PREFIX" ] || _gr="$MODULE_PREFIX/$f"
		_old_gr=""
		if [ -n "$RENAMED_MAP" ]; then
			_old_gr=$(printf '%s\n' "$RENAMED_MAP" | awk -F'\t' -v d="$f" '$1 == d { print $2; exit }')
		fi
		if [ -n "$_old_gr" ]; then
			_hunks=$(git_ro --literal-pathspecs -C "$GIT_ROOT" diff -U0 -M --no-color --no-ext-diff --no-textconv "$MERGE_BASE" -- "$_old_gr" "$_gr") \
				|| die "git diff -U0 failed for '$_old_gr -> $_gr' (exit $?)" 2
		else
			_hunks=$(git_ro --literal-pathspecs -C "$GIT_ROOT" diff -U0 --no-color --no-ext-diff --no-textconv "$MERGE_BASE" -- "$_gr") \
				|| die "git diff -U0 failed for '$_gr' (exit $?)" 2
		fi
		printf '%s\n' "$_hunks" | awk -v f="$f" '
			BEGIN { OFS = "\t" }
			/^@@ / && match($0, /\+[0-9]+(,[0-9]+)? @@/) {
				s = substr($0, RSTART + 1, RLENGTH - 4)
				n = split(s, a, ",")
				if (n == 1) a[2] = 1
				if (a[2] + 0 > 0) print f, a[1] + 0, a[2] + 0
			}
		' >>"$ADDED_TMP"
	done <<EOF
$ALL_CHANGED
EOF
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

IS_SHALLOW=$(git -C "$GIT_ROOT" rev-parse --is-shallow-repository) \
	|| die "git rev-parse --is-shallow-repository failed (exit $?)" 2
# merge-base exits 1 when the histories share no ancestor: that is the
# legitimate "empty result" case handled below; any other code is a git
# failure and must not be mislabeled as a baseline problem.
MERGE_BASE=""
_mb_rc=0
MERGE_BASE=$(git -C "$GIT_ROOT" merge-base HEAD "$BASE_REF") || _mb_rc=$?
if [ "$_mb_rc" != "0" ] && [ "$_mb_rc" != "1" ]; then
	die "git merge-base HEAD '$BASE_REF' failed (exit $_mb_rc)" 2
fi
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

# --- changed file sets -------------------------------------------------------

# TAB: field separator of `git diff --name-status` output; splitting on it
# keeps paths with spaces intact.
TAB=$(printf '\t')

# parse_name_status <raw --name-status output>: update in the caller's shell
# (here-doc, not a pipe, so globals survive):
#   CHANGED_FILES     module-relative paths of added/copied/modified/renamed
#                     .go files (rename/copy = destination path)
#   DELETED_OR_MANIFEST  1 when any .go path leaves the module (D, or rename/
#                     copy source) or go.mod/go.work changes: checks must run
#                     even with no other changes
#   NEW_FILES         newline list of module-relative .go destinations of
#                     A/C* entries: their findings match on every line
#   CROSS_RENAMED     newline list of module-relative .go destinations renamed
#                     across directories: archcheck flags their findings even
#                     with zero added lines, in BOTH modes
#   SAMEDIR_PURE      newline list of module-relative .go destinations of
#                     same-directory R100 (pure) renames: findings match ONLY
#                     with --whole-files, never in normal line mode
#   RENAMED_MAP       tab-separated "module-rel dest<tab>git-root-rel old"
#                     lines for R* entries: build_added_lines diffs BOTH
#                     paths so only truly edited lines count as added
parse_name_status() {
	while IFS= read -r line; do
		[ -n "$line" ] || continue
		_st=${line%%"$TAB"*}
		_rest=${line#*"$TAB"}
		[ "$_st" != "$line" ] || die "unparseable git diff --name-status output: $line" 2
		# C-quoted paths (tab/quote/backslash/newline in the filename) cannot
		# be decoded line-wise: fail closed instead of silently dropping them.
		case "$_rest" in
			'"'*) die "C-quoted path in git diff output is unsupported by the shell fallback; build bin/kit-engine" 2 ;;
		esac
		case "$_st" in
			R*|C*)
				_old=${_rest%%"$TAB"*}
				_dst=${_rest#*"$TAB"}
				[ "$_old" != "$_rest" ] || die "unparseable git rename/copy line: $line" 2
				case "$_dst" in
					'"'*) die "C-quoted path in git diff output is unsupported by the shell fallback; build bin/kit-engine" 2 ;;
				esac
				_oldp=$(module_path "$_old")
				_dstp=$(module_path "$_dst")
				if [ "${_st%%[0-9]*}" = "R" ]; then
					# Every R* score: cross-directory destinations are flagged in
					# BOTH modes; only same-dir R100 (pure) renames are restricted
					# to --whole-files.
					if [ "$(dirname_sh "$_old")" != "$(dirname_sh "$_dst")" ]; then
						case "$_dstp" in
							*.go) CROSS_RENAMED="$CROSS_RENAMED$_dstp
" ;;
						esac
					elif [ "$_st" = "R100" ]; then
						case "$_dstp" in
							*.go) SAMEDIR_PURE="$SAMEDIR_PURE$_dstp
" ;;
						esac
					fi
					case "$_dstp" in
						*.go) RENAMED_MAP="$RENAMED_MAP$_dstp$TAB$_old
" ;;
					esac
					# Rename source: from the module's view the old path is
					# gone (a copied source still exists, so C never sets it).
					case "$_oldp" in
						*.go) DELETED_OR_MANIFEST=1 ;;
					esac
					case "$(basename_sh "$_oldp")" in
						go.mod|go.work) DELETED_OR_MANIFEST=1 ;;
					esac
				fi
				# Destination of a copy, or of a rename back into the module.
				# Copies (C*) are new files from the module's view; rename
				# destinations are not.
				case "$_dstp" in
					*.go)
						[ -n "$_dstp" ] && CHANGED_FILES="$CHANGED_FILES$_dstp
"
						if [ "${_st%%[0-9]*}" = "C" ]; then
							NEW_FILES="$NEW_FILES$_dstp
"
						fi
						;;
				esac
				case "$(basename_sh "$_dstp")" in
					go.mod|go.work) DELETED_OR_MANIFEST=1 ;;
				esac
				;;
			D)
				_p=$(module_path "$_rest")
				case "$_p" in
					*.go) DELETED_OR_MANIFEST=1 ;;
				esac
				case "$(basename_sh "$_p")" in
					go.mod|go.work) DELETED_OR_MANIFEST=1 ;;
				esac
				;;
			A|M|T)
				_p=$(module_path "$_rest")
				case "$_p" in
					*.go) [ -n "$_p" ] && CHANGED_FILES="$CHANGED_FILES$_p
" ;;
				esac
				# Added destinations match on every line (they had no baseline
				# content), like the engine's IsNewFile.
				if [ "$_st" = "A" ]; then
					case "$_p" in
						*.go) [ -n "$_p" ] && NEW_FILES="$NEW_FILES$_p
" ;;
					esac
				fi
				case "$(basename_sh "$_p")" in
					go.mod|go.work) DELETED_OR_MANIFEST=1 ;;
				esac
				;;
			*) die "unrecognized git diff --name-status status: $line" 2 ;;
		esac
	done <<EOF
$1
EOF
}

# Single snapshot: working tree (staged + unstaged) vs merge-base, so a
# change committed in HEAD and reverted in the worktree is invisible here,
# and an uncommitted edit is always counted. Name-status (not name-only)
# so deletions and manifest changes are never dropped. -M handles renames
# cleanly. Git failures are fatal: an empty result must never be confused
# with "no changes" (capture the exit code before any filtering).
GIT_DIFF_STATUS=$(git_ro -C "$GIT_ROOT" diff --name-status -M --no-color --no-ext-diff --no-textconv "$MERGE_BASE") \
	|| die "git diff $MERGE_BASE failed (exit $?)" 2
CHANGED_FILES=""
DELETED_OR_MANIFEST=0
CROSS_RENAMED=""
SAMEDIR_PURE=""
NEW_FILES=""
RENAMED_MAP=""
parse_name_status "$GIT_DIFF_STATUS"

# Untracked new Go files (local dev before `git add`) never appear in the
# snapshot above, so track them separately; the lint pass covers the whole
# module and the filter below restricts findings to these files.
UNTRACKED_RAW=$(git_ro -C "$GIT_ROOT" ls-files --others --exclude-standard) \
	|| die "git ls-files --others failed (exit $?)" 2
# C-quoted untracked paths (tab/quote/backslash/newline in the filename)
# cannot be decoded line-wise: fail closed instead of silently skipping them.
while IFS= read -r _qf; do
	case "$_qf" in
		'"'*) die "C-quoted path in git ls-files output is unsupported by the shell fallback; build bin/kit-engine" 2 ;;
	esac
done <<EOF
$UNTRACKED_RAW
EOF
UNTRACKED_GO=$(printf '%s\n' "$UNTRACKED_RAW" \
	| while IFS= read -r f; do
		_rel=$(module_path "$f")
		[ -n "$_rel" ] || continue
		[ -f "$MODULE_DIR/$_rel" ] && printf '%s\n' "$_rel"
	done \
	| grep -E '\.go$' || true)

ALL_CHANGED=$( { printf '%s\n' "$CHANGED_FILES"; printf '%s\n' "$UNTRACKED_GO"; } \
	| sort -u | grep -v '^$' || true)
if [ -z "$ALL_CHANGED" ]; then
	if [ "$DELETED_OR_MANIFEST" = "1" ]; then
		# A deleted .go file or a go.mod/go.work change must still be
		# typechecked/linted (a broken deletion exits 2 below), never
		# short-circuited to "nothing to check".
		log "no changed Go files, but deletion/manifest change since baseline: checking module anyway"
	else
		log "no changed Go files since baseline: nothing to check"
		exit 0
	fi
fi

LINT_TMP=$(mktemp "${TMPDIR:-/tmp}/check-changes-lint.XXXXXX") || die "mktemp failed"
ARCH_TMP=$(mktemp "${TMPDIR:-/tmp}/check-changes-arch.XXXXXX") || die "mktemp failed"
ADDED_TMP=""
trap 'rm -f "$LINT_TMP" "$ARCH_TMP" "$ADDED_TMP"; [ -z "${_PPROF_DIR:-}" ] || rm -rf "$_PPROF_DIR"' EXIT INT TERM

# Per-file added-line ranges shared by the golangci-lint and archcheck
# filters; --whole-files matches any line of ALL_CHANGED and never needs it.
# The cleanup trap above is already installed so an early die cannot leak it.
if [ "$WHOLE_FILES" = "0" ]; then
	ADDED_TMP=$(mktemp "${TMPDIR:-/tmp}/check-changes-added.XXXXXX") || die "mktemp failed"
	build_added_lines
fi

# --- golangci-lint on new lines --------------------------------------------

if ! command -v golangci-lint >/dev/null 2>&1; then
	die "golangci-lint not found in PATH" 2
fi

# prepare_profile_config <config>: when <config> is a kit profile
# ($KIT_ROOT/profiles/{minimal,standard,strict}/.golangci.yml — NEVER a user's
# local .golangci.yml), print a temp dir holding a .golangci.yml copy with
# relative-path-mode switched to gitroot (inside a git work tree) or gomod
# (outside git), so path-based exclusions like (^|/)(cmd|cli)(/|$) can never
# match a /cmd/ or /cli/ segment of the repo's absolute location. Prints ""
# for any other config.
prepare_profile_config() {
	_pcfg=$1
	[ "$(basename -- "$_pcfg")" = ".golangci.yml" ] || return 0
	_pdir=$(dirname -- "$_pcfg")
	case "$(basename -- "$_pdir")" in
		minimal|standard|strict) ;;
		*) return 0 ;;
	esac
	_parent=$(dirname -- "$_pdir")
	[ "$(basename -- "$_parent")" = "profiles" ] || return 0
	# Physical comparison: the kit checkout may be reached through a symlink,
	# so the config path and $KIT_ROOT can spell differently.
	_kitdir=$(CDPATH= cd -P -- "$(dirname -- "$_parent")" 2>/dev/null && pwd) || return 0
	_match=0
	[ "$_kitdir" = "$KIT_ROOT" ] && _match=1
	if [ "$_match" = "0" ] && [ -n "$KIT_ROOT_ARG" ] && [ "$_kitdir" = "$KIT_ROOT_ARG" ]; then
		_match=1
	fi
	[ "$_match" = "1" ] || return 0
	_ptdir=$(mktemp -d "${TMPDIR:-/tmp}/check-changes-profile.XXXXXX") || die "mktemp failed"
	_pmode=gomod
	if git -C "$MODULE_DIR" rev-parse --is-inside-work-tree >/dev/null 2>&1; then
		_pmode=gitroot
	fi
	awk -v m="$_pmode" '
		/^[[:space:]]*relative-path-mode:[[:space:]]*(gomod|cfg)[[:space:]]*$/ {
			match($0, /^[[:space:]]*/)
			print substr($0, 1, RLENGTH) "relative-path-mode: " m
			next
		}
		{ print }
	' "$_pcfg" >"$_ptdir/.golangci.yml" || { rm -rf "$_ptdir"; die "cannot rewrite kit profile config: $_pcfg"; }
	printf '%s\n' "$_ptdir"
}

gargs=""
_cfg="$CONFIG"
if [ -z "$_cfg" ] && [ -f "$MODULE_DIR/.golangci.yml" ]; then
	_cfg=""
elif [ -z "$_cfg" ] && [ -f "$MODULE_DIR/.golangci.yaml" ]; then
	_cfg=""
elif [ -z "$_cfg" ] && [ -f "$KIT_ROOT/profiles/$PROFILE/.golangci.yml" ]; then
	_cfg="$KIT_ROOT/profiles/$PROFILE/.golangci.yml"
fi
# A kit profile runs from a temp gitroot/gomod copy; the existing trap below
# removes the temp dir on every exit path.
_PPROF_DIR=""
if [ -n "$_cfg" ]; then
	_PPROF_DIR=$(prepare_profile_config "$_cfg")
	if [ -n "$_PPROF_DIR" ]; then
		_cfg="$_PPROF_DIR/.golangci.yml"
	fi
fi

# Multiple golangci-lint processes on the same module must not serialize on
# the lock file; opt out with KIT_ALLOW_PARALLEL_RUNNERS=0. Feature-detect
# the flag: older golangci-lint releases reject it.
GOLINT_PARALLEL=""
if [ "${KIT_ALLOW_PARALLEL_RUNNERS:-1}" != "0" ]; then
	if golangci-lint run --help 2>&1 | grep -q -- --allow-parallel-runners; then
		GOLINT_PARALLEL="--allow-parallel-runners"
	fi
fi

cd "$MODULE_DIR"
FINDINGS=0

# Build the golangci-lint argv with set -- so paths with spaces survive.
set -- run
# P0: never mutate sources; neutralize every configured output.*.path so a
# local .golangci.yml cannot write report files into the repo or drain the
# issue lines away from stdout (that would silently pass the untracked-file
# pass); never drop duplicate diagnostics before diff/new-file filtering.
set -- "$@" \
	--fix=false --issues-exit-code=1 \
	--new=false --new-from-rev= --new-from-patch= --new-from-merge-base= \
	--max-same-issues=0 --max-issues-per-linter=0 --uniq-by-line=false \
	--show-stats=false \
	--output.text.path=stdout --output.text.print-linter-name=true \
	--output.text.print-issued-lines=false --output.text.colors=false \
	--output.json.path=/dev/null --output.tab.path=/dev/null \
	--output.html.path=/dev/null --output.checkstyle.path=/dev/null \
	--output.code-climate.path=/dev/null --output.junit-xml.path=/dev/null \
	--output.teamcity.path=/dev/null --output.sarif.path=/dev/null
[ -n "$_cfg" ] && set -- "$@" -c "$_cfg"
[ -n "$GOLINT_PARALLEL" ] && set -- "$@" "$GOLINT_PARALLEL"
[ -n "$TAGS" ] && set -- "$@" --build-tags="$TAGS"
[ "$WHOLE_FILES" = "1" ] && set -- "$@" --whole-files
set -- "$@" ./...

# golangci-lint runs over the whole module here (no --new-from-rev: it cannot
# be trusted with spaced/Unicode filenames); the findings are filtered below
# with the same mechanism as archcheck. It runs inside the module directory
# so package resolution and finding paths line up with the change sets.
set +e
_n=${GIT_CONFIG_COUNT:-0}
case "$_n" in ''|*[!0-9]*) _n=0 ;; esac
env GIT_OPTIONAL_LOCKS=0 "GIT_CONFIG_COUNT=$((_n + 1))" "GIT_CONFIG_KEY_${_n}=diff.autoRefreshIndex" "GIT_CONFIG_VALUE_${_n}=false" golangci-lint "$@" >"$LINT_TMP" 2>&1
LINT_RC=$?
set -e
if [ "$LINT_RC" -gt 1 ]; then
	sed 's/^/  /' "$LINT_TMP" >&2
	die "golangci-lint failed to run (exit $LINT_RC)" 2
fi
if grep -Eq ' \(typecheck\)[[:space:]]*$' "$LINT_TMP"; then
	sed 's/^/  /' "$LINT_TMP" >&2
	die "golangci-lint typecheck error" 2
fi
if [ "$LINT_RC" = "0" ] && grep -Eq '^.+:[0-9]+:' "$LINT_TMP"; then
	sed 's/^/  /' "$LINT_TMP" >&2
	die "golangci-lint exited 0 with diagnostics" 2
fi
if [ "$LINT_RC" = "1" ]; then
	# Diagnostic lines only (file:line[:col]: ...); no leading-char
	# restriction so filenames starting with a space still match.
	LINT_DIAG=$(grep -E '^.+:[0-9]+:' "$LINT_TMP" || true)
	if [ -n "$LINT_DIAG" ]; then
		CFG_DIR_HINT=""
		[ -n "$_cfg" ] && CFG_DIR_HINT=$(dirname -- "$_cfg")
		RELEVANT=$(printf '%s\n' "$LINT_DIAG" | while IFS= read -r line; do
			_f=$(normalize_finding_path "$(diag_path_golangci "$line")")
			[ -n "$_f" ] || continue
			if [ "$WHOLE_FILES" = "1" ]; then
				if printf '%s\n' "$ALL_CHANGED" | grep -qxF -e "$_f"; then
					printf '%s\n' "$line"
				fi
				continue
			fi
			# Normal mode: new files (A/C*), cross-directory rename
			# destinations, and untracked files match on every line;
			# same-dir pure renames and untouched legacy lines never do.
			if printf '%s\n' "$NEW_FILES" | grep -qxF -e "$_f" \
				|| printf '%s\n' "$CROSS_RENAMED" | grep -qxF -e "$_f" \
				|| printf '%s\n' "$UNTRACKED_GO" | grep -qxF -e "$_f"; then
				printf '%s\n' "$line"
				continue
			fi
			if printf '%s\n' "$SAMEDIR_PURE" | grep -qxF -e "$_f"; then
				continue
			fi
			_ln=$(diag_line_golangci "$line")
			[ -n "$_ln" ] || continue
			if has_added_line "$_f" "$_ln"; then
				printf '%s\n' "$line"
			fi
		done || true)
		if [ -n "$RELEVANT" ]; then
			FINDINGS=1
			echo "golangci-lint found new issues since baseline:"
			printf '%s\n' "$RELEVANT" | sed 's/^/  /'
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
	# -min-severity=audit: ARCHCHECK_MIN_SEVERITY must never suppress
	# advisory/audit findings before the classification below.
	"$_abin" -config "$_aconfig" -min-severity=audit ./... >"$ARCH_TMP" 2>&1
	ARCH_RC=$?
	set -e
	if [ "$ARCH_RC" = "1" ]; then
		sed 's/^/  /' "$ARCH_TMP" >&2
		die "archcheck failed to run (config or load error)" 2
	fi
	if [ "$ARCH_RC" != "0" ] && [ "$ARCH_RC" != "3" ]; then
		sed 's/^/  /' "$ARCH_TMP" >&2
		die "archcheck exited with unexpected code $ARCH_RC" 2
	fi
	# An exit 0 with diagnostics is an inconsistent tool run: never pass
	# silently (same guard as run_archcheck and audit_report).
	if [ "$ARCH_RC" = "0" ] && grep -Eq ': \[ARCH[0-9]{3}\][[:space:]]+[^[:space:]]' "$ARCH_TMP"; then
		sed 's/^/  /' "$ARCH_TMP" >&2
		die "archcheck exited 0 with diagnostics" 2
	fi

	# New packages: directories containing changed files that did not exist
	# at the merge-base. Root-level files (package ".") are handled too.
	# (The case statement lives in a function: bash-in-posix-mode misparses
	# multi-line case inside $( ) command substitution.)
	NEW_PKGS=$(list_changed_pkg_dirs | filter_unchanged_at_base)

	if [ "$ARCH_RC" = "3" ] && ! awk '
		/^[[:space:]]*$/ { next }
		{
			idx = index($0, ": [ARCH")
			if (idx <= 1) { bad = 1; exit 1 }
			loc = substr($0, 1, idx - 1)
			rest = substr($0, idx + 2)
			if (rest !~ /^\[ARCH[0-9][0-9][0-9]\][[:space:]]+[^[:space:]]/) { bad = 1; exit 1 }
			msg = substr(rest, 10)
			sub(/^[[:space:]]+/, "", msg)
			if (msg ~ /^\[(blocking|advisory|audit)\]/) {
				sub(/^\[(blocking|advisory|audit)\][[:space:]]*/, "", msg)
				if (msg !~ /[^[:space:]]/) { bad = 1; exit 1 }
			}
			n = split(loc, parts, ":")
			if (n < 2) { bad = 1; exit 1 }
			if (n >= 3 && parts[n-1] ~ /^-?[0-9]+$/ && parts[n] ~ /^-?[0-9]+$/) {
				if (parts[n-1] !~ /^[1-9][0-9]*$/ || parts[n] !~ /^[1-9][0-9]*$/) { bad = 1; exit 1 }
				filelen = length(loc) - length(parts[n-1]) - length(parts[n]) - 2
				if (filelen <= 0) { bad = 1; exit 1 }
			} else if (parts[n] ~ /^[1-9][0-9]*$/) {
				if (n >= 3 && parts[n-1] ~ /^-[0-9]*$/) { bad = 1; exit 1 }
				filelen = length(loc) - length(parts[n]) - 1
				if (filelen <= 0) { bad = 1; exit 1 }
			} else {
				bad = 1; exit 1
			}
			count++
		}
		END { if (bad || count == 0) exit 1 }
	' "$ARCH_TMP"; then
		sed 's/^/  /' "$ARCH_TMP" >&2
		die "archcheck exited 3 with unparseable output" 2
	fi
	ARCH_FINDINGS=$(grep -E ': \[ARCH[0-9]{3}\][[:space:]]+[^[:space:]]' "$ARCH_TMP" || true)
	if [ -n "$ARCH_FINDINGS" ]; then
		CFG_DIR_HINT=""
		[ -n "$_aconfig" ] && CFG_DIR_HINT=$(dirname -- "$_aconfig")
		RELEVANT=$(printf '%s\n' "$ARCH_FINDINGS" | while IFS= read -r line; do
			_f=$(normalize_finding_path "$(diag_path_arch "$line")")
			[ -n "$_f" ] || continue
			_d=$(printf '%s\n' "$_f" | sed 's|/[^/]*$||')
			if [ "$WHOLE_FILES" = "1" ]; then
				if printf '%s\n' "$ALL_CHANGED" | grep -qxF -e "$_f" \
					|| printf '%s\n' "$NEW_PKGS" | grep -qxF -e "$_d"; then
					printf '%s\n' "$line"
				fi
				continue
			fi
			# Normal mode: cross-directory renamed destinations, new packages,
			# untracked files, and genuinely added lines match; same-dir pure
			# renames (SAMEDIR_PURE) and deletion-only edits never do.
			if printf '%s\n' "$CROSS_RENAMED" | grep -qxF -e "$_f" \
				|| printf '%s\n' "$NEW_PKGS" | grep -qxF -e "$_d" \
				|| printf '%s\n' "$UNTRACKED_GO" | grep -qxF -e "$_f"; then
				printf '%s\n' "$line"
				continue
			fi
			if printf '%s\n' "$SAMEDIR_PURE" | grep -qxF -e "$_f"; then
				continue
			fi
			_ln=$(diag_line_arch "$line")
			[ -n "$_ln" ] || continue
			if has_added_line "$_f" "$_ln"; then
				printf '%s\n' "$line"
			fi
		done || true)
		if [ -n "$RELEVANT" ]; then
			# Unified severity policy: tagged [advisory]/[audit] lines are
			# printed but only advisory fails with --fail-on-advisory;
			# untagged lines are blocking. Golangci findings above stay
			# blocking (no tool-side tier in text output).
			ARC_RELEVANT_BLOCKING=$(printf '%s\n' "$RELEVANT" | grep -Ev ': \[ARCH[0-9]{3}\] \[(advisory|audit)\]' || true)
			ARC_RELEVANT_ADVISORY=$(printf '%s\n' "$RELEVANT" | grep -E ': \[ARCH[0-9]{3}\] \[advisory\]' || true)
			ARC_RELEVANT_AUDIT=$(printf '%s\n' "$RELEVANT" | grep -E ': \[ARCH[0-9]{3}\] \[audit\]' || true)
			echo "archcheck found issues in changed files/new packages since baseline:"
			if [ -n "$ARC_RELEVANT_BLOCKING" ]; then
				printf '%s\n' "$ARC_RELEVANT_BLOCKING" | sed 's/^/  /'
			fi
			if [ -n "$ARC_RELEVANT_ADVISORY" ]; then
				printf '%s\n' "$ARC_RELEVANT_ADVISORY" | sed 's/^/  /'
			fi
			if [ -n "$ARC_RELEVANT_AUDIT" ]; then
				printf '%s\n' "$ARC_RELEVANT_AUDIT" | sed 's/^/  /'
			fi
			if [ -n "$ARC_RELEVANT_BLOCKING" ]; then
				FINDINGS=1
			elif [ -n "$ARC_RELEVANT_ADVISORY" ]; then
				if [ "$FAIL_ON_ADVISORY" = "1" ]; then
					FINDINGS=1
				else
					log "archcheck advisory findings do not fail this gate (set --fail-on-advisory to fail)"
				fi
			fi
		fi
	fi
fi

if [ "$FINDINGS" = "1" ]; then
	log "FAILED: new violations since baseline (fix them or, for legacy code, see docs/brownfield.md)"
	exit 1
fi
log "PASSED: no new violations since baseline"
exit 0
