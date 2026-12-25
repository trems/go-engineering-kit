#!/bin/sh
# kit-check.sh - unified quality gate CLI for repositories adopting go-engineering-kit.
#
# Usage: kit-check.sh <subcommand> [options]
#
# Subcommands:
#   check-fast          gofmt + go vet + fast linters
#   check               gofmt + go vet + profile linters + go test
#   check-architecture  archcheck (if configured) + architecture tests
#   check-changes       incremental check of new/changed lines vs a base revision
#   audit               read-only audit; prints finding counts per tool
#   test                go test ./...
#   test-race           go test -race ./...
#   verify              full gate: check + check-architecture + test-race
#
# When the kit's Go core is available ($KIT_ROOT/bin/kit-engine or
# `kit-engine` in PATH), check-changes, audit, and check-architecture are
# delegated to it (hunk-level archcheck diff filtering, multi-module
# discovery, severity tiers, JSON/Markdown reports). Each delegated
# subcommand receives only the flags its kit-engine FlagSet defines.
# Every subcommand falls back to clean POSIX shell when the core is absent.
#
# Options:
#   --dir <path>              module directory (default: current directory)
#   --profile <name>          minimal | standard | strict (default: standard)
#   --config <golangci.yml>   explicit golangci-lint config
#   --archcheck-config <f>    explicit archcheck.yaml
#   --archcheck-bin <path>    explicit archcheck binary
#   --base <git-ref>          base revision for check-changes
#   --report-only             audit: always exit 0 after printing the report
#   --whole-files             check-changes: flag every finding in touched files
#   --tags <list>             build tags, comma or space separated (default:
#                             $KIT_GO_TAGS, then -tags= in GOFLAGS); propagated
#                             across all subcommands and tools
#   --multi-module <auto|on|off>  kit-engine module discovery for delegated subcommands
#   --run-tagged-tests        check-architecture: also run arch tests declared
#                             under build tags (--tags); without it, -tags is
#                             stripped from GOFLAGS for the arch test run
#   --severity-config <file>  YAML severity overrides (rules: { <id>: <level> })
#   --rule-severity <r>=<lvl> per-rule severity override, repeatable
#                             (blocking | advisory | audit | off)
#   --fail-on-advisory        fail when advisory findings exist
#   --design-metrics          audit/check-changes: include informational design telemetry (kit-engine only)
#   --explain-metrics         audit/check-changes: print metric definitions/thresholds and exit 0 (kit-engine only)
#   --format <text|json|markdown>  report format (kit-engine output)
#   --kit-root <path>         kit root for profiles/binaries (default: this
#                             script's kit checkout)
#   --kit-engine-bin <path>   explicit kit-engine binary
#   -h | --help               this help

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
# resolve profiles/binaries against the physical root (macOS /var vs
# /private/var, adopted-repo symlinks).
SCRIPT_DIR=$(CDPATH= cd -P -- "$(dirname -- "$0")" && pwd)
KIT_ROOT=$(CDPATH= cd -P -- "$SCRIPT_DIR/.." && pwd)

die() { printf 'kit-check: %s\n' "$1" >&2; exit "${2:-1}"; }
log() { printf 'kit-check: %s\n' "$1" >&2; }

usage() { sed -n '2,49p' "$0" | sed 's/^# \{0,1\}//'; }

DIR=.
PROFILE=standard
CONFIG=""
ARCHCHECK_CONFIG=""
ARCHCHECK_BIN=""
BASE=""
REPORT_ONLY=0
WHOLE_FILES=0
TAGS=""
MULTI_MODULE=""
RUN_TAGGED_TESTS=0
GATE_SKIP_ARCH=0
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
		check-fast|check|check-architecture|check-changes|audit|test|test-race|verify)
			[ -z "$SUB" ] || die "multiple subcommands given: $SUB and $1"
			SUB=$1 ;;
		--dir) [ $# -ge 2 ] || die "--dir needs a value"; DIR=$2; shift ;;
		--profile) [ $# -ge 2 ] || die "--profile needs a value"; PROFILE=$2; shift ;;
		--config) [ $# -ge 2 ] || die "--config needs a value"; CONFIG=$2; shift ;;
		--archcheck-config) [ $# -ge 2 ] || die "--archcheck-config needs a value"; ARCHCHECK_CONFIG=$2; shift ;;
		--archcheck-bin) [ $# -ge 2 ] || die "--archcheck-bin needs a value"; ARCHCHECK_BIN=$2; shift ;;
		--base) [ $# -ge 2 ] || die "--base needs a value"; BASE=$2; shift ;;
		--report-only) REPORT_ONLY=1 ;;
		--whole-files) WHOLE_FILES=1 ;;
		--tags) [ $# -ge 2 ] || die "--tags needs a value"; TAGS=$2; shift ;;
		--multi-module) [ $# -ge 2 ] || die "--multi-module needs a value"; MULTI_MODULE=$2; shift ;;
		--run-tagged-tests) RUN_TAGGED_TESTS=1 ;;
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
		--) shift; break ;;
		*) die "unknown argument: $1 (try --help)" ;;
	esac
	shift
done

[ -n "$SUB" ] || { usage; die "no subcommand given"; }
case "$PROFILE" in
	minimal|standard|strict) ;;
	*) die "unknown profile '$PROFILE' (want minimal, standard or strict)" ;;
esac
case "$MULTI_MODULE" in ""|auto|on|off) ;; *) die "--multi-module wants auto|on|off" ;; esac
case "$FORMAT" in ""|text|json|markdown) ;; *) die "--format wants text|json|markdown" ;; esac

if [ "$EXPLAIN_METRICS" != "1" ]; then
	command -v go >/dev/null 2>&1 || die "go not found in PATH"
fi

# Canonicalize everything while the caller's cwd is still current, so
# relative --dir/--config/--archcheck-* paths resolve against the
# invocation directory and downstream `cd` calls cannot break them.
# Plain assignments (not command args) so `die` fails closed under set -e.
abs_path() {
	# $1 = path, prints absolute physical path; caller validates existence
	_p=$1
	_dir=$(dirname -- "$_p")
	_base=$(basename -- "$_p")
	_phys=$(CDPATH= cd -P -- "$_dir" 2>/dev/null && pwd) || return 1
	printf '%s/%s\n' "$_phys" "$_base"
}

[ -d "$DIR" ] || die "directory not found: $DIR"
# Physical canonicalization of the FINAL component too: abs_path only resolves
# the parent, so '.', '..', or a symlinked --dir would leave MODULE_DIR as
# '/cwd/.' and break arch_test_dirs' string comparison against go list dirs
# (silently skipping every architecture test).
MODULE_DIR=$(CDPATH= cd -P -- "$DIR" && pwd) || die "cannot resolve --dir" 2
DIR=$MODULE_DIR

if [ -n "$CONFIG" ]; then
	[ -f "$CONFIG" ] || die "config not found: $CONFIG"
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

# --- build tags (propagated to every tool) -----------------------------------

if [ -z "$TAGS" ]; then
	TAGS=${KIT_GO_TAGS:-}
fi
if [ -z "$TAGS" ] && [ -n "${GOFLAGS:-}" ]; then
	TAGS=$(printf '%s\n' $GOFLAGS | sed -n 's/^--\{0,1\}tags=//p' | head -n 1)
fi
# Normalize commas, spaces, and tabs to a single comma list: GOFLAGS is
# whitespace-split, so `-tags=a, b` would leak `b` as a stray argument.
if [ -n "$TAGS" ]; then
	TAGS=$( { printf '%s' "$TAGS" | tr ', \t' '\n\n\n' | grep . || true; } | paste -sd, - )
	GOFLAGS="${GOFLAGS:+$GOFLAGS }-tags=$TAGS"
	export GOFLAGS
	log "build tags: $TAGS"
fi

# --- kit-engine delegation ----------------------------------------------------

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

# --multi-module on is a kit-engine feature: the shell fallback cannot check
# every module, so it must fail closed instead of silently checking one.
if [ "$MULTI_MODULE" = "on" ] && [ -z "$ENGINE" ]; then
	die "--multi-module on requires kit-engine (build bin/kit-engine or pass --kit-engine-bin); refusing single-module fallback" 2
fi

# Severity policy overrides are kit-engine features: the shell fallback cannot
# honor them, so it must fail closed instead of silently ignoring the policy.
if [ -z "$ENGINE" ] && { [ -n "$RULE_SEVERITY" ] || [ -n "$SEVERITY_CONFIG" ]; }; then
	case "$SUB" in
		check-changes|audit|check-architecture|verify)
			die "--rule-severity/--severity-config require kit-engine (build bin/kit-engine or pass --kit-engine-bin); the shell fallback cannot honor policy overrides" 2
			;;
	esac
fi

# --design-metrics / --explain-metrics are kit-engine features: fail closed without engine.
if [ -z "$ENGINE" ] && { [ "$DESIGN_METRICS" = "1" ] || [ "$EXPLAIN_METRICS" = "1" ]; }; then
	case "$SUB" in
		audit|check-changes)
			die "--design-metrics/--explain-metrics require kit-engine (build bin/kit-engine or pass --kit-engine-bin); the shell fallback cannot collect or explain design telemetry" 2
			;;
	esac
fi

# Engine kit root: explicit --kit-root wins; otherwise this kit checkout is
# the best guess for PATH-installed binaries that cannot find profiles.
ENGINE_KIT_ROOT=$KIT_ROOT
[ -n "$KIT_ROOT_ARG" ] && ENGINE_KIT_ROOT=$KIT_ROOT_ARG

# KIT_ALLOW_PARALLEL_RUNNERS=0 must reach the engine too (defaults to true).
ENGINE_PARALLEL=""
[ "${KIT_ALLOW_PARALLEL_RUNNERS:-1}" = "0" ] && ENGINE_PARALLEL="--allow-parallel-runners=false"

case "$SUB" in
	check-changes|audit|check-architecture)
		if [ -n "$ENGINE" ]; then
			# Top-level `set --` so paths with spaces survive. Argv is built
			# per subcommand from that subcommand's exact kit-engine flag set
			# (check-architecture has no --profile/--config/--allow-parallel-
			# runners).
			set -- "$SUB" --dir "$MODULE_DIR" --kit-root "$ENGINE_KIT_ROOT"
			[ -n "$TAGS" ] && set -- "$@" --tags "$TAGS"
			[ -n "$MULTI_MODULE" ] && set -- "$@" --multi-module "$MULTI_MODULE"
			[ -n "$SEVERITY_CONFIG" ] && set -- "$@" --severity-config "$SEVERITY_CONFIG"
			for _rs in $RULE_SEVERITY; do set -- "$@" --rule-severity "$_rs"; done
			[ -n "$FORMAT" ] && set -- "$@" --format "$FORMAT"
			case "$SUB" in
				check-changes)
					set -- "$@" --profile "$PROFILE"
					[ -n "$CONFIG" ] && set -- "$@" --config "$CONFIG"
					[ -n "$ARCHCHECK_CONFIG" ] && set -- "$@" --archcheck-config "$ARCHCHECK_CONFIG"
					[ -n "$ARCHCHECK_BIN" ] && set -- "$@" --archcheck-bin "$ARCHCHECK_BIN"
					[ -n "$ENGINE_PARALLEL" ] && set -- "$@" "$ENGINE_PARALLEL"
					[ "$FAIL_ON_ADVISORY" = "1" ] && set -- "$@" --fail-on-advisory
					[ "$DESIGN_METRICS" = "1" ] && set -- "$@" --design-metrics
					[ "$EXPLAIN_METRICS" = "1" ] && set -- "$@" --explain-metrics
					[ "$WHOLE_FILES" = "1" ] && set -- "$@" --whole-files
					[ -n "$BASE" ] && set -- "$@" --base "$BASE"
					;;
				audit)
					set -- "$@" --profile "$PROFILE"
					[ -n "$CONFIG" ] && set -- "$@" --config "$CONFIG"
					[ -n "$ARCHCHECK_CONFIG" ] && set -- "$@" --archcheck-config "$ARCHCHECK_CONFIG"
					[ -n "$ARCHCHECK_BIN" ] && set -- "$@" --archcheck-bin "$ARCHCHECK_BIN"
					[ -n "$ENGINE_PARALLEL" ] && set -- "$@" "$ENGINE_PARALLEL"
					[ "$REPORT_ONLY" = "1" ] && set -- "$@" --report-only
					[ "$FAIL_ON_ADVISORY" = "1" ] && set -- "$@" --fail-on-advisory
					[ "$DESIGN_METRICS" = "1" ] && set -- "$@" --design-metrics
					[ "$EXPLAIN_METRICS" = "1" ] && set -- "$@" --explain-metrics
					;;
				check-architecture)
					[ -n "$ARCHCHECK_CONFIG" ] && set -- "$@" --archcheck-config "$ARCHCHECK_CONFIG"
					[ -n "$ARCHCHECK_BIN" ] && set -- "$@" --archcheck-bin "$ARCHCHECK_BIN"
					[ "$FAIL_ON_ADVISORY" = "1" ] && set -- "$@" --fail-on-advisory
					[ "$RUN_TAGGED_TESTS" = "1" ] && set -- "$@" --run-tagged-tests
					;;
			esac
			exec "$ENGINE" "$@"
		fi
		;;
esac

# Shell fallback functions below: they run inside a single Go module
# (run_single_module_gate cds into MODULE_DIR and fails closed without
# go.mod, exit 2).

# golangci config resolution: explicit --config wins, then a config in the
# module itself (golangci-lint auto-discovery), then the kit profile.
# Returns "" to mean "let golangci-lint auto-discover"; never dies.
resolve_golangci_config() {
	if [ -n "$CONFIG" ]; then
		printf '%s\n' "$CONFIG"
		return
	fi
	if [ -f ".golangci.yml" ] || [ -f ".golangci.yaml" ]; then
		printf '%s\n' ""
		return
	fi
	profile_cfg="$KIT_ROOT/profiles/$PROFILE/.golangci.yml"
	if [ -f "$profile_cfg" ]; then
		printf '%s\n' "$profile_cfg"
		return
	fi
	printf '%s\n' ""
}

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
	_ptdir=$(mktemp -d "${TMPDIR:-/tmp}/kit-profile.XXXXXX") || die "mktemp failed" 2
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
	' "$_pcfg" >"$_ptdir/.golangci.yml" || { rm -rf "$_ptdir"; die "cannot rewrite kit profile config: $_pcfg" 2; }
	printf '%s\n' "$_ptdir"
}

# run_golangci <config> <extra args...>; empty config means auto-discovery.
# A kit profile runs from a temp gitroot/gomod copy (prepare_profile_config);
# the temp dir is removed synchronously, so no trap bookkeeping is needed
# when golangci-lint fails under set -e.
# Parallel runners avoid serializing on the lint lock file when CI runs
# several gates at once; opt out with KIT_ALLOW_PARALLEL_RUNNERS=0 (older
# golangci-lint releases without the flag).
run_golangci() {
	_cfg=$1; shift
	_ptdir=""
	if [ -n "$_cfg" ]; then
		_ptdir=$(prepare_profile_config "$_cfg")
		if [ -n "$_ptdir" ]; then
			_cfg="$_ptdir/.golangci.yml"
		fi
	fi
	# P0: never mutate sources (a local issues.fix: true must not win over
	# the CLI); neutralize every configured output.*.path so a local
	# .golangci.yml cannot write report files into the repo; never let
	# default limits drop diagnostics before check-changes compares them
	# against the diff. Inserted BEFORE the caller's args so an audit
	# --output.text.path override wins (last flag occurrence wins).
	set -- \
		--fix=false --issues-exit-code=1 \
		--new=false --new-from-rev= --new-from-patch= --new-from-merge-base= \
		--max-same-issues=0 --max-issues-per-linter=0 --uniq-by-line=false \
		--show-stats=false \
		--output.text.path=stdout --output.text.print-linter-name=true \
		--output.text.print-issued-lines=false --output.text.colors=false \
		--output.json.path=/dev/null --output.tab.path=/dev/null \
		--output.html.path=/dev/null --output.checkstyle.path=/dev/null \
		--output.code-climate.path=/dev/null --output.junit-xml.path=/dev/null \
		--output.teamcity.path=/dev/null --output.sarif.path=/dev/null \
		"$@"
	set -- "$@" ${GOLINT_PARALLEL:+"$GOLINT_PARALLEL"}
	_n=${GIT_CONFIG_COUNT:-0}
	case "$_n" in ''|*[!0-9]*) _n=0 ;; esac
	set +e
	if [ -n "$_cfg" ]; then
		env GIT_OPTIONAL_LOCKS=0 "GIT_CONFIG_COUNT=$((_n + 1))" "GIT_CONFIG_KEY_${_n}=diff.autoRefreshIndex" "GIT_CONFIG_VALUE_${_n}=false" golangci-lint run -c "$_cfg" "$@"
	else
		env GIT_OPTIONAL_LOCKS=0 "GIT_CONFIG_COUNT=$((_n + 1))" "GIT_CONFIG_KEY_${_n}=diff.autoRefreshIndex" "GIT_CONFIG_VALUE_${_n}=false" golangci-lint run "$@"
	fi
	_rc=$?
	set -e
	if [ -n "$_ptdir" ]; then
		rm -rf "$_ptdir"
	fi
	return "$_rc"
}

require_golangci() {
	command -v golangci-lint >/dev/null 2>&1 || die "golangci-lint not found in PATH (see https://golangci-lint.run/welcome/install/)"
}

GOLINT_PARALLEL=""
if [ "${KIT_ALLOW_PARALLEL_RUNNERS:-1}" != "0" ]; then
	# Feature-detect the flag: older golangci-lint releases reject it.
	if command -v golangci-lint >/dev/null 2>&1 \
		&& golangci-lint run --help 2>&1 | grep -q -- --allow-parallel-runners; then
		GOLINT_PARALLEL="--allow-parallel-runners"
	fi
fi

# Effective archcheck config: explicit --archcheck-config (validated above)
# or one discovered in the module. Empty means "module is not configured
# for archcheck" — a skip condition, not an error.
resolve_archcheck_config() {
	if [ -n "$ARCHCHECK_CONFIG" ]; then
		printf '%s\n' "$ARCHCHECK_CONFIG"
		return
	fi
	if [ -f "archcheck.yaml" ]; then
		printf '%s\n' "archcheck.yaml"
		return
	fi
	if [ -f ".archcheck.yaml" ]; then
		printf '%s\n' ".archcheck.yaml"
		return
	fi
	printf '%s\n' ""
}

resolve_archcheck_bin() {
	if [ -n "$ARCHCHECK_BIN" ]; then
		printf '%s\n' "$ARCHCHECK_BIN"
		return
	fi
	if [ -x "$KIT_ROOT/bin/archcheck" ]; then
		printf '%s\n' "$KIT_ROOT/bin/archcheck"
		return
	fi
	if command -v archcheck >/dev/null 2>&1; then
		command -v archcheck
		return
	fi
	# Exit 2: a missing tool is an environment error, not a findings result
	# (parity with kit-engine and check-changes.sh).
	die "archcheck binary not found; build it from the kit root: make build-archcheck (or pass --archcheck-bin)" 2
}

run_gofmt() {
	set +e
	_unformatted=$(gofmt -l .)
	_rc=$?
	set -e
	if [ "$_rc" != "0" ]; then
		die "gofmt failed to run (exit $_rc)" 2
	fi
	if [ -n "$_unformatted" ]; then
		log "gofmt: the following files are not formatted:"
		printf '%s\n' "$_unformatted"
		log "run: gofmt -w ."
		return 1
	fi
	log "gofmt: clean"
}

run_vet() {
	go vet ./...
	log "go vet: clean"
}

# strip_goflags_tags <GOFLAGS>: drop -tags/--tags tokens, keep the rest
# (e.g. -mod=readonly). Handles both "-tags=v" and "-tags v" forms.
strip_goflags_tags() {
	_out=""
	_skip=0
	for _tok in $1; do
		if [ "$_skip" = "1" ]; then
			_skip=0
			continue
		fi
		case "$_tok" in
			-tags=*|--tags=*) ;;
			-tags|--tags) _skip=1 ;;
			*) _out="${_out:+$_out }$_tok" ;;
		esac
	done
	printf '%s\n' "$_out"
}

ARCH_TEST_RE='Test.*Arch|TestPackageDependencies|TestEveryInternalPackage'
# Top-level signature: func TestX(t *testing.T) { — anchored at column 0 so
# indented (nested) funcs and comments cannot match; trailing identifier
# characters after the matched name are allowed (TestArchFoo, and names like
# TestArchitectureInternalPackageDependencies), wrong signatures (return
# values, receivers) never match.
ARCH_TEST_SIG="^func[[:space:]]+(Test[^[:space:]()]*Arch[^[:space:]()]*|TestPackageDependencies[^[:space:]()]*|TestEveryInternalPackage[^[:space:]()]*)\([[:space:]]*[A-Za-z_][A-Za-z0-9_]*[[:space:]]+\*testing\.T[[:space:]]*\)[[:space:]]*\{"

# arch_test_files: absolute paths of *_test.go files that actually build under
# the requested build (tags stripped unless RUN_TAGGED_TESTS=1). go list runs
# WITHOUT -e and fails closed (exit 2): a package that does not load (e.g. a
# syntactically broken _test.go) must never silently skip architecture tests.
arch_test_files() {
	_lf="${GOFLAGS:-}"
	[ "$RUN_TAGGED_TESTS" = "1" ] || _lf=$(strip_goflags_tags "$_lf")
	set +e
	_out=$(env GOFLAGS="$_lf" go list -f '{{range .TestGoFiles}}{{$.Dir}}/{{.}}
{{end}}{{range .XTestGoFiles}}{{$.Dir}}/{{.}}
{{end}}' ./... 2>&1)
	_rc=$?
	set -e
	if [ "$_rc" != "0" ]; then
		printf '%s\n' "$_out" | sed 's/^/  /' >&2
		die "go list failed (exit $_rc): cannot determine which _test.go files build; refusing to skip architecture tests" 2
	fi
	printf '%s\n' "$_out"
}

# arch_test_dirs: dirs containing a real arch test function in a test file
# that builds under the requested build. Skips nested modules.
arch_test_dirs() {
	_files=$(arch_test_files)
	_dirs=""
	while IFS= read -r _f; do
		[ -n "$_f" ] || continue
		[ -f "$_f" ] || continue
		# A _test.go excluded from the build (build tags) is never parsed by
		# go list: gofmt -e catches syntax errors go list cannot see.
		if ! gofmt -e "$_f" >/dev/null; then
			die "syntax error in $_f: fix or remove the broken _test.go file" 2
		fi
		_d=$(dirname -- "$_f")
		_p=$_d
		_nested=0
		while [ -n "$_p" ] && [ "$_p" != "$MODULE_DIR" ] && [ "$_p" != "/" ]; do
			if [ -f "$_p/go.mod" ]; then
				_nested=1
				break
			fi
			_p=$(dirname -- "$_p")
		done
		[ "$_nested" = "0" ] || continue
		if grep -E "$ARCH_TEST_SIG" "$_f" >/dev/null; then
			_dirs="$_dirs$_d
"
		fi
	done <<EOF
$_files
EOF
	printf '%s\n' "$_dirs" | sort -u
}

# run_arch_tests runs `go test -json -run "$ARCH_TEST_RE"` per arch test dir.
# -json lets a build/setup/load failure be told apart from a real test
# failure: the former fails closed (exit 2) with readable Output lines /
# stderr, the latter exits 1 printing the failing test output. Parsed with
# pure POSIX awk (no jq dependency).
run_arch_tests() {
	# Analysis tags are for the linters: integration-tagged TestMain/init
	# side effects must not run here unless --run-tagged-tests is passed.
	# GOFLAGS is NOT mutated: verify's final `go test -race ./...` keeps the
	# requested tags (scope the strip to these calls only).
	_gf="${GOFLAGS:-}"
	[ "$RUN_TAGGED_TESTS" = "1" ] || _gf=$(strip_goflags_tags "$_gf")
	_dirs=$(arch_test_dirs)
	if [ -z "$_dirs" ]; then
		log "architecture tests: no matching test functions found - skipping go test"
		return 0
	fi
	_tdir=$(mktemp -d "${TMPDIR:-/tmp}/kit-arch.XXXXXX") || die "mktemp failed" 2
	trap 'rm -rf "$_tdir"' EXIT INT TERM
	while IFS= read -r _d; do
		[ -n "$_d" ] || continue
		set +e
		env GOFLAGS="$_gf" go test -json -run "$ARCH_TEST_RE" "$_d" >"$_tdir/out" 2>"$_tdir/err"
		_rc=$?
		set -e
		if [ "$_rc" = "0" ]; then
			continue
		fi
		_class=$(awk '
			/"Action":"build-fail"/ || /"FailedBuild":"[^"]+"/ { b = 1 }
			/\[build failed\]/ || /\[setup failed\]/ { b = 1 }
			/"Action":"fail"/ && !/"FailedBuild":"[^"]+"/ { t = 1 }
			END { if (b) print "build"; else if (t) print "test"; else print "other" }
		' "$_tdir/out")
		_read=$(awk '
			{
				line = $0
				i = index(line, "\"Output\":\"")
				while (i > 0) {
					rest = substr(line, i + 10)
					out = ""
					j = 1
					n = length(rest)
					while (j <= n) {
						c = substr(rest, j, 1)
						if (c == "\"") { break }
						if (c == "\\") {
							d = substr(rest, j + 1, 1)
							if (d == "n") out = out "\n"
							else if (d == "t") out = out "\t"
							else if (d == "r") out = out "\r"
							else out = out d
							j += 2
						} else {
							out = out c
							j++
						}
					}
					if (out != "") print out
					line = substr(rest, j)
					i = index(line, "\"Output\":\"")
				}
			}
		' "$_tdir/out")
		# rc > 1 is always a tool failure, never a test result: fail closed.
		if [ "$_rc" != "1" ]; then
			[ -n "$_read" ] && printf '%s\n' "$_read" >&2
			sed 's/^/  /' "$_tdir/err" >&2
			die "go test failed to run for $_d (exit $_rc); refusing to pass" 2
		fi
		case "$_class" in
			build)
				[ -n "$_read" ] && printf '%s\n' "$_read" >&2
				sed 's/^/  /' "$_tdir/err" >&2
				die "architecture tests build/setup failed in $_d (exit $_rc)" 2
				;;
			test)
				[ -n "$_read" ] && printf '%s\n' "$_read" >&2
				die "architecture tests failed in $_d (exit $_rc)" 1
				;;
			*)
				[ -n "$_read" ] && printf '%s\n' "$_read" >&2
				sed 's/^/  /' "$_tdir/err" >&2
				die "go test produced no test results for $_d (exit $_rc); refusing to pass" 2
				;;
		esac
	done <<EOF
$_dirs
EOF
	log "architecture tests: passed"
}

# classify_arch_findings <file>: count text findings by severity tag.
# Prints "<blocking> <advisory> <audit>" so callers can `set -- $(...)`.
# Lines without an [advisory]/[audit] tag count as blocking.
classify_arch_findings() {
	awk '
		{
			idx = index($0, ": [ARCH")
			if (idx <= 1) next
			rest = substr($0, idx + 2)
			if (rest ~ /^\[ARCH[0-9][0-9][0-9]\][[:space:]]+\[advisory\]/) adv++
			else if (rest ~ /^\[ARCH[0-9][0-9][0-9]\][[:space:]]+\[audit\]/) aud++
			else if (rest ~ /^\[ARCH[0-9][0-9][0-9]\]/) blk++
		}
		END { printf "%d %d %d\n", blk + 0, adv + 0, aud + 0 }
	' "$1"
}

# run_archcheck: shell-fallback archcheck with the unified severity policy.
# -min-severity=audit is passed explicitly so ARCHCHECK_MIN_SEVERITY can never
# suppress advisory/audit findings before classification. Returns 1 only for
# blocking findings or advisory findings with FAIL_ON_ADVISORY=1; tool/config
# errors and unparseable output die 2.
run_archcheck() {
	_cfg=$(resolve_archcheck_config)
	if [ -z "$_cfg" ]; then
		log "archcheck: no archcheck.yaml in $MODULE_DIR - skipping archcheck (architecture tests still run)"
		return 0
	fi
	_bin=$(resolve_archcheck_bin)
	_tdir=$(mktemp -d "${TMPDIR:-/tmp}/kit-archcheck.XXXXXX") || die "mktemp failed" 2
	set +e
	"$_bin" -config "$_cfg" -min-severity=audit ./... >"$_tdir/out" 2>&1
	_rc=$?
	set -e
	case "$_rc" in
		0)
			# An exit 0 with diagnostics is an inconsistent tool run: never
			# pass silently (same guard as audit_report and golangci-lint).
			if grep -Eq ': \[ARCH[0-9]{3}\][[:space:]]+[^[:space:]]' "$_tdir/out"; then
				sed 's/^/  /' "$_tdir/out" >&2
				rm -rf "$_tdir"
				die "archcheck exited 0 with diagnostics" 2
			fi
			rm -rf "$_tdir"
			log "archcheck: clean"
			return 0
			;;
		3) ;;
		*)
			sed 's/^/  /' "$_tdir/out" >&2
			rm -rf "$_tdir"
			die "archcheck failed to run (exit $_rc)" 2
			;;
	esac
	if ! validate_arch_exit3 "$_tdir/out"; then
		sed 's/^/  /' "$_tdir/out" >&2
		rm -rf "$_tdir"
		die "archcheck exited 3 with unparseable output" 2
	fi
	set -- $(classify_arch_findings "$_tdir/out")
	_blk=$1; _adv=$2; _aud=$3
	_total=$((_blk + _adv + _aud))
	log "archcheck: $_total findings (blocking=$_blk advisory=$_adv audit=$_aud)"
	# Tags stay visible: advisory/audit lines are printed as archcheck emitted
	# them, blocking lines are the gate's failure evidence.
	if [ "$_total" -gt 0 ]; then
		sed 's/^/  /' "$_tdir/out"
	fi
	rm -rf "$_tdir"
	if [ "$_blk" -gt 0 ]; then
		return 1
	fi
	if [ "$FAIL_ON_ADVISORY" = "1" ] && [ "$_adv" -gt 0 ]; then
		log "archcheck: advisory findings fail (--fail-on-advisory)"
		return 1
	fi
	log "archcheck: advisory/audit findings do not fail this gate (set --fail-on-advisory to fail on advisory)"
	return 0
}

validate_arch_exit3() {
	awk '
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
	' "$1"
}

audit_report() {
	case "$FORMAT" in ""|text) ;; *) log "shell fallback prints text output only (requested: --format $FORMAT)" ;; esac
	# One temp dir + one trap, installed before anything can fail: no leak
	# if the second creation path ever dies.
	_tdir=$(mktemp -d "${TMPDIR:-/tmp}/kit-audit.XXXXXX") || die "mktemp failed"
	trap 'rm -rf "$_tdir"' EXIT INT TERM
	_tmp="$_tdir/out"
	_err="$_tdir/err"
	: >"$_tmp" && : >"$_err"

	_golangci_rc=0
	_arc_rc=0
	_golangci_findings="n/a"

	if command -v golangci-lint >/dev/null 2>&1; then
		_gcfg=$(resolve_golangci_config)
		if run_golangci "$_gcfg" --output.text.path="$_tmp" ./... >/dev/null 2>"$_err"; then
			_golangci_rc=0
		else
			_golangci_rc=$?
		fi
		# Tool/config failure means the audit did not complete: never a
		# pass, even in report-only mode.
		if [ "$_golangci_rc" -gt 1 ]; then
			sed 's/^/  /' "$_tmp" >&2
			sed 's/^/  /' "$_err" >&2
			die "golangci-lint failed to run (exit $_golangci_rc)" 2
		fi
		# Compile/typecheck errors prevent full analysis: fail closed (exit 2)
		# even in report-only mode or if a tool exits 0 inconsistently.
		if grep -Eq ' \(typecheck\)[[:space:]]*$' "$_tmp"; then
			sed 's/^/  /' "$_tmp" >&2
			die "golangci-lint typecheck error" 2
		fi
		if [ "$_golangci_rc" = "0" ] && grep -Eq '^.+:[0-9]+:' "$_tmp"; then
			sed 's/^/  /' "$_tmp" >&2
			die "golangci-lint exited 0 with diagnostics" 2
		fi
		# Column and columnless diagnostics both count: file.go:12:34: and file.go:12:.
		_golangci_findings=$(grep -Ec '^[^ ].*:[0-9]+:' "$_tmp" || true)
		echo "golangci-lint: $_golangci_findings findings (exit $_golangci_rc)"
		if [ "$_golangci_findings" != "0" ] && [ "$_golangci_findings" != "n/a" ]; then
			grep -E '^[^ ].*:[0-9]+:' "$_tmp" | sed 's/^/  /' || true
		fi
	else
		die "golangci-lint not found in PATH: cannot complete audit" 2
	fi

	_arc_cfg=$(resolve_archcheck_config)
	_arc_blk=0
	_arc_adv=0
	_arc_aud=0
	if [ -n "$_arc_cfg" ]; then
		_abin=$(resolve_archcheck_bin)
		# -min-severity=audit: ARCHCHECK_MIN_SEVERITY must never hide
		# advisory/audit findings from the report before the policy layer.
		if "$_abin" -config "$_arc_cfg" -min-severity=audit ./... >"$_tmp" 2>&1; then
			_arc_rc=0
		else
			_arc_rc=$?
		fi
		# Only 0 (clean) and 3 (findings) are completed audits; anything
		# else (config/load error) is fail-closed even in report-only mode.
		case "$_arc_rc" in
			0|3) ;;
			*)
				sed 's/^/  /' "$_tmp" >&2
				die "archcheck failed to run (exit $_arc_rc)" 2
				;;
		esac
		if [ "$_arc_rc" = "3" ] && ! validate_arch_exit3 "$_tmp"; then
			sed 's/^/  /' "$_tmp" >&2
			die "archcheck exited 3 with unparseable output" 2
		fi
		# An exit 0 with diagnostics is an inconsistent tool run: never pass
		# silently, even in --report-only mode (same guard as run_archcheck).
		if [ "$_arc_rc" = "0" ] && grep -Eq ': \[ARCH[0-9]{3}\][[:space:]]+[^[:space:]]' "$_tmp"; then
			sed 's/^/  /' "$_tmp" >&2
			die "archcheck exited 0 with diagnostics" 2
		fi
		_arch_re=': \[ARCH[0-9]{3}\][[:space:]]+[^[:space:]]'
		_arc_total=$(grep -Ec "$_arch_re" "$_tmp" || true)
		set -- $(classify_arch_findings "$_tmp")
		_arc_blk=$1; _arc_adv=$2; _arc_aud=$3
		echo "archcheck: $_arc_total findings (exit $_arc_rc; blocking=$_arc_blk advisory=$_arc_adv audit=$_arc_aud)"
		for rule in ARCH001 ARCH002 ARCH003 ARCH004 ARCH005; do
			_n=$(grep -Ec ": \[$rule\][[:space:]]+[^[:space:]]" "$_tmp" || true)
			[ "$_n" = "0" ] || echo "  $rule: $_n"
		done
		[ "$_arc_total" = "0" ] || grep -E "$_arch_re" "$_tmp" | sed 's/^/  /' || true
	else
		echo "archcheck: no config in this module, skipped"
	fi

	echo "audit summary: golangci-lint=$_golangci_findings"
	if [ "$REPORT_ONLY" = "1" ]; then
		exit 0
	fi
	# Unified severity policy (mirrors kit-engine DecideExit): golangci-lint
	# findings have no tool-side tier, so they stay blocking; archcheck
	# advisory findings fail only with --fail-on-advisory; audit never fails.
	if [ "$_golangci_rc" != "0" ]; then
		exit 1
	fi
	if [ "$_arc_blk" -gt 0 ]; then
		exit 1
	fi
	if [ "$FAIL_ON_ADVISORY" = "1" ] && [ "$_arc_adv" -gt 0 ]; then
		exit 1
	fi
	exit 0
}

# run_engine_check_architecture: delegate the architecture step of verify to
# kit-engine check-architecture (archcheck + architecture tests in one pass).
# Only an explicitly supplied --archcheck-config is forwarded: the engine
# resolves per-module archcheck.yaml bottom-up, and passing the root config
# would override a nested module's own config.
run_engine_check_architecture() {
	# Keep the long-standing shell note: no config here means archcheck is
	# skipped (the engine still runs any architecture tests).
	if [ -z "$(resolve_archcheck_config)" ]; then
		log "archcheck: no archcheck.yaml in $MODULE_DIR - skipping archcheck (architecture tests still run)"
	fi
	# --multi-module must reach the engine: --multi-module off must skip
	# nested modules exactly like the shell fallback does.
	set -- check-architecture --dir "$MODULE_DIR" --kit-root "${KIT_ROOT_ARG:-$KIT_ROOT}"
	set -- "$@" --multi-module "${MULTI_MODULE:-auto}"
	[ -n "$TAGS" ] && set -- "$@" --tags "$TAGS"
	[ -n "$ARCHCHECK_CONFIG" ] && set -- "$@" --archcheck-config "$ARCHCHECK_CONFIG"
	[ -n "$ARCHCHECK_BIN" ] && set -- "$@" --archcheck-bin "$ARCHCHECK_BIN"
	[ -n "$SEVERITY_CONFIG" ] && set -- "$@" --severity-config "$SEVERITY_CONFIG"
	for _rs in $RULE_SEVERITY; do set -- "$@" --rule-severity "$_rs"; done
	[ "$RUN_TAGGED_TESTS" = "1" ] && set -- "$@" --run-tagged-tests
	[ "$FAIL_ON_ADVISORY" = "1" ] && set -- "$@" --fail-on-advisory
	[ -n "$FORMAT" ] && set -- "$@" --format "$FORMAT"
	"$ENGINE" "$@"
}

forward_to_check_changes() {
	# MODULE_DIR is absolute (canonicalized before cd), so delegation works
	# from any invocation directory.
	set -- --dir "$MODULE_DIR" --profile "$PROFILE" --kit-root "${KIT_ROOT_ARG:-$KIT_ROOT}"
	[ -n "$CONFIG" ] && set -- "$@" --config "$CONFIG"
	[ -n "$BASE" ] && set -- "$@" --base "$BASE"
	[ -n "$ARCHCHECK_CONFIG" ] && set -- "$@" --archcheck-config "$ARCHCHECK_CONFIG"
	[ -n "$ARCHCHECK_BIN" ] && set -- "$@" --archcheck-bin "$ARCHCHECK_BIN"
	[ -n "$TAGS" ] && set -- "$@" --tags "$TAGS"
	[ -n "$MULTI_MODULE" ] && set -- "$@" --multi-module "$MULTI_MODULE"
	[ -n "$SEVERITY_CONFIG" ] && set -- "$@" --severity-config "$SEVERITY_CONFIG"
	for _rs in $RULE_SEVERITY; do set -- "$@" --rule-severity "$_rs"; done
	[ "$FAIL_ON_ADVISORY" = "1" ] && set -- "$@" --fail-on-advisory
	[ "$WHOLE_FILES" = "1" ] && set -- "$@" --whole-files
	[ -n "$FORMAT" ] && set -- "$@" --format "$FORMAT"
	[ -n "$KIT_ENGINE_BIN" ] && set -- "$@" --kit-engine-bin "$KIT_ENGINE_BIN"
	exec "$SCRIPT_DIR/check-changes.sh" "$@"
}

# run_single_module_gate: the shell fallback for one Go module. Fails closed
# (exit 2) when MODULE_DIR has no go.mod.
run_single_module_gate() {
	[ -f "$MODULE_DIR/go.mod" ] || die "no go.mod in $MODULE_DIR (use --dir to point at a Go module)" 2
	cd "$MODULE_DIR" || die "cannot enter $MODULE_DIR" 2
	case "$SUB" in
		check-fast)
			require_golangci
			run_gofmt
			run_vet
			_gcfg=$(resolve_golangci_config)
			run_golangci "$_gcfg" ./...
			log "check-fast: passed"
			;;
		check)
			require_golangci
			run_gofmt
			run_vet
			_gcfg=$(resolve_golangci_config)
			run_golangci "$_gcfg" ./...
			go test ./...
			log "check: passed"
			;;
		check-architecture)
			run_archcheck
			run_arch_tests
			log "check-architecture: passed"
			;;
		check-changes)
			forward_to_check_changes
			;;
		audit)
			audit_report
			;;
		test)
			go test ./...
			log "test: passed"
			;;
		test-race)
			go test -race ./...
			log "test-race: passed"
			;;
		verify)
			require_golangci
			run_gofmt
			run_vet
			_gcfg=$(resolve_golangci_config)
			run_golangci "$_gcfg" ./...
			go test ./...
			if [ "$GATE_SKIP_ARCH" != "1" ]; then
				if [ -n "$ENGINE" ]; then
					# Engine check-architecture runs archcheck AND the
					# architecture tests once: never also run_arch_tests here
					# (no double execution). Only an explicit --archcheck-config
					# is forwarded — auto-discovered per-module configs are the
					# engine's job, and the root config would override them.
					run_engine_check_architecture
				else
					run_archcheck
					run_arch_tests
				fi
			fi
			go test -race ./...
			log "verify: passed"
			;;
	esac
}

# multi_loop_needed: the whole-repo shell subcommands must loop over modules
# when the single-module assumption fails: --multi-module on, no root go.mod,
# or nested modules discovered by kit-engine.
multi_loop_needed() {
	case "$SUB" in
		check-fast|check|test|test-race|verify) ;;
		*) return 1 ;;
	esac
	[ -n "$ENGINE" ] || return 1
	case "$MULTI_MODULE" in
		on) return 0 ;;
		off) return 1 ;;
	esac
	[ -f "$MODULE_DIR/go.mod" ] || return 0
	_mods=$("$ENGINE" modules --dir "$MODULE_DIR") || return 0
	# Any discovered module other than "." means nested modules exist.
	[ "$(printf '%s\n' "$_mods" | grep -c .)" -gt 1 ] && return 0
	return 1
}

# run_multi_module_gate: run the full single-module gate in every discovered
# module, then (verify) check-architecture via kit-engine once across the
# whole target root (go.work + orphan coverage). Tracks the worst exit code
# (2 > 1 > 0).
run_multi_module_gate() {
	MOD_LIST=$("$ENGINE" modules --dir "$MODULE_DIR") || die "kit-engine modules failed under $MODULE_DIR" 2
	[ -n "$MOD_LIST" ] || die "no Go modules found under $MODULE_DIR" 2
	# Whole-repo subcommands fail closed (exit 2) on partial go.work coverage
	# or orphan .go files before any module is checked.
	if [ "$MULTI_MODULE" != "off" ]; then
		"$ENGINE" modules --check-coverage --dir "$MODULE_DIR" || exit $?
	fi
	# Repo-root configs must reach nested modules in adopted repos: a nested
	# module's engine/shell resolution would otherwise miss them. Explicit
	# flags always win; a module's own config beats the root one.
	ROOT_CFG=""
	ROOT_ARC=""
	if [ -z "$CONFIG" ]; then
		if [ -f "$MODULE_DIR/.golangci.yml" ]; then
			ROOT_CFG="$MODULE_DIR/.golangci.yml"
		elif [ -f "$MODULE_DIR/.golangci.yaml" ]; then
			ROOT_CFG="$MODULE_DIR/.golangci.yaml"
		fi
	fi
	if [ -z "$ARCHCHECK_CONFIG" ]; then
		if [ -f "$MODULE_DIR/archcheck.yaml" ]; then
			ROOT_ARC="$MODULE_DIR/archcheck.yaml"
		elif [ -f "$MODULE_DIR/.archcheck.yaml" ]; then
			ROOT_ARC="$MODULE_DIR/.archcheck.yaml"
		fi
	fi
	_worst=0
	while IFS= read -r _m; do
		[ -n "$_m" ] || continue
		case "$_m" in
			.) _mdir=$MODULE_DIR ;;
			*) _mdir="$MODULE_DIR/$_m" ;;
		esac
		# verify's architecture checks run ONCE via kit-engine below, not
		# per module.
		_skip_arch=0
		[ "$SUB" = "verify" ] && _skip_arch=1
		set +e
		(
			MODULE_DIR=$_mdir
			GATE_SKIP_ARCH=$_skip_arch
			export GATE_SKIP_ARCH
			if [ -n "$CONFIG" ]; then
				CONFIG="$CONFIG"
			elif [ -f "$_mdir/.golangci.yml" ] || [ -f "$_mdir/.golangci.yaml" ]; then
				CONFIG=""
			else
				CONFIG="$ROOT_CFG"
			fi
			if [ -n "$ARCHCHECK_CONFIG" ]; then
				ARCHCHECK_CONFIG="$ARCHCHECK_CONFIG"
			elif [ -f "$_mdir/archcheck.yaml" ] || [ -f "$_mdir/.archcheck.yaml" ]; then
				ARCHCHECK_CONFIG=""
			else
				ARCHCHECK_CONFIG="$ROOT_ARC"
			fi
			export CONFIG ARCHCHECK_CONFIG
			run_single_module_gate
		)
		_rc=$?
		set -e
		[ "$_rc" -gt "$_worst" ] && _worst=$_rc
	done <<EOF
$MOD_LIST
EOF
	if [ "$SUB" = "verify" ]; then
		# Only an explicitly supplied --archcheck-config is forwarded: the
		# engine resolves per-module archcheck.yaml bottom-up, and passing the
		# root config would override nested sub/archcheck.yaml.
		_arc="$ARCHCHECK_CONFIG"
		set -- check-architecture --dir "$MODULE_DIR" --kit-root "$ENGINE_KIT_ROOT"
		[ -n "$TAGS" ] && set -- "$@" --tags "$TAGS"
		set -- "$@" --multi-module "${MULTI_MODULE:-auto}"
		[ -n "$_arc" ] && set -- "$@" --archcheck-config "$_arc"
		[ -n "$ARCHCHECK_BIN" ] && set -- "$@" --archcheck-bin "$ARCHCHECK_BIN"
		[ -n "$SEVERITY_CONFIG" ] && set -- "$@" --severity-config "$SEVERITY_CONFIG"
		for _rs in $RULE_SEVERITY; do set -- "$@" --rule-severity "$_rs"; done
		[ "$RUN_TAGGED_TESTS" = "1" ] && set -- "$@" --run-tagged-tests
		[ "$FAIL_ON_ADVISORY" = "1" ] && set -- "$@" --fail-on-advisory
		[ -n "$FORMAT" ] && set -- "$@" --format "$FORMAT"
		set +e
		"$ENGINE" "$@"
		_rc=$?
		set -e
		[ "$_rc" -gt "$_worst" ] && _worst=$_rc
	fi
	[ "$_worst" -gt 2 ] && _worst=2
	exit "$_worst"
}

if multi_loop_needed; then
	run_multi_module_gate
fi

run_single_module_gate
