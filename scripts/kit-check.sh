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
# Options:
#   --dir <path>              module directory (default: current directory)
#   --profile <name>          minimal | standard | strict (default: standard)
#   --config <golangci.yml>   explicit golangci-lint config
#   --archcheck-config <f>    explicit archcheck.yaml
#   --archcheck-bin <path>    explicit archcheck binary
#   --base <git-ref>          base revision for check-changes
#   --report-only             audit: always exit 0 after printing the report
#   --whole-files             check-changes: flag every finding in touched files
#   -h | --help               this help

set -eu

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
KIT_ROOT=$(CDPATH= cd -- "$SCRIPT_DIR/.." && pwd)

die() { printf 'kit-check: %s\n' "$1" >&2; exit "${2:-1}"; }
log() { printf 'kit-check: %s\n' "$1" >&2; }

usage() { sed -n '2,30p' "$0" | sed 's/^# \{0,1\}//'; }

DIR=.
PROFILE=standard
CONFIG=""
ARCHCHECK_CONFIG=""
ARCHCHECK_BIN=""
BASE=""
REPORT_ONLY=0
WHOLE_FILES=0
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

command -v go >/dev/null 2>&1 || die "go not found in PATH"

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
DIR=$(abs_path "$DIR") || die "cannot resolve --dir"
[ -f "$DIR/go.mod" ] || die "no go.mod in $DIR (use --dir to point at a Go module)"
MODULE_DIR=$DIR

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

cd "$MODULE_DIR"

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

# run_golangci <config> <extra args...>; empty config means auto-discovery.
run_golangci() {
	_cfg=$1; shift
	if [ -n "$_cfg" ]; then
		golangci-lint run -c "$_cfg" "$@"
	else
		golangci-lint run "$@"
	fi
}

require_golangci() {
	command -v golangci-lint >/dev/null 2>&1 || die "golangci-lint not found in PATH (see https://golangci-lint.run/welcome/install/)"
}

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
	die "archcheck binary not found; build it from the kit root: make build-archcheck (or pass --archcheck-bin)"
}

run_gofmt() {
	_unformatted=$(gofmt -l . || true)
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

run_arch_tests() {
	# Architecture tests ship with adopting repos; if none match the
	# pattern, go test exits 0 with a "no tests to run" warning.
	go test -run 'Test.*Arch|TestPackageDependencies|TestEveryInternalPackage' ./...
	log "architecture tests: passed"
}

run_archcheck() {
	_cfg=$(resolve_archcheck_config)
	if [ -z "$_cfg" ]; then
		log "archcheck: no archcheck.yaml in $MODULE_DIR - skipping archcheck (architecture tests still run)"
		return 0
	fi
	_bin=$(resolve_archcheck_bin)
	"$_bin" -config "$_cfg" ./...
	log "archcheck: clean"
}

audit_report() {
	_tmp=$(mktemp "${TMPDIR:-/tmp}/kit-audit.XXXXXX") || die "mktemp failed"
	trap 'rm -f "$_tmp"' EXIT INT TERM

	_golangci_rc=0
	_arc_rc=0
	_golangci_findings="n/a"

	if command -v golangci-lint >/dev/null 2>&1; then
		_gcfg=$(resolve_golangci_config)
		if run_golangci "$_gcfg" --output.text.path="$_tmp" ./... >/dev/null 2>&1; then
			_golangci_rc=0
		else
			_golangci_rc=$?
		fi
		_golangci_findings=$(grep -Ec '^[^ ].*:[0-9]+:[0-9]+:' "$_tmp" || true)
		echo "golangci-lint: $_golangci_findings findings (exit $_golangci_rc)"
		if [ "$_golangci_findings" != "0" ] && [ "$_golangci_findings" != "n/a" ]; then
			grep -E '^[^ ].*:[0-9]+:[0-9]+:' "$_tmp" | sed 's/^/  /' || true
		fi
	else
		echo "golangci-lint: not installed, skipped"
	fi

	_arc_cfg=$(resolve_archcheck_config)
	if [ -n "$_arc_cfg" ]; then
		_abin=$(resolve_archcheck_bin)
		if "$_abin" -config "$_arc_cfg" ./... >"$_tmp" 2>&1; then
			_arc_rc=0
		else
			_arc_rc=$?
		fi
		_arc_total=$(grep -c '\[ARCH00' "$_tmp" || true)
		echo "archcheck: $_arc_total findings (exit $_arc_rc)"
		for rule in ARCH001 ARCH002 ARCH003 ARCH004; do
			_n=$(grep -c "\[$rule\]" "$_tmp" || true)
			[ "$_n" = "0" ] || echo "  $rule: $_n"
		done
		[ "$_arc_total" = "0" ] || grep '\[ARCH00' "$_tmp" | sed 's/^/  /' || true
	else
		echo "archcheck: no config in this module, skipped"
	fi

	echo "audit summary: golangci-lint=$_golangci_findings"
	if [ "$REPORT_ONLY" = "1" ]; then
		exit 0
	fi
	if [ "$_golangci_rc" != "0" ] || [ "$_arc_rc" != "0" ]; then
		exit 1
	fi
}

forward_to_check_changes() {
	# MODULE_DIR is absolute (canonicalized before cd), so delegation works
	# from any invocation directory.
	set -- --dir "$MODULE_DIR" --profile "$PROFILE"
	[ -n "$CONFIG" ] && set -- "$@" --config "$CONFIG"
	[ -n "$BASE" ] && set -- "$@" --base "$BASE"
	[ -n "$ARCHCHECK_CONFIG" ] && set -- "$@" --archcheck-config "$ARCHCHECK_CONFIG"
	[ -n "$ARCHCHECK_BIN" ] && set -- "$@" --archcheck-bin "$ARCHCHECK_BIN"
	[ "$WHOLE_FILES" = "1" ] && set -- "$@" --whole-files
	exec "$SCRIPT_DIR/check-changes.sh" "$@"
}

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
		run_archcheck
		run_arch_tests
		go test -race ./...
		log "verify: passed"
		;;
esac
