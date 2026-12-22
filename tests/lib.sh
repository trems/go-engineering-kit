# tests/lib.sh - shared helpers for go-engineering-kit verification suites.
# Sourced, not executed. Suites call t/ok/fail and finish with summary.

CURRENT=""
FAILED=0
TOTAL=0

t() {
	CURRENT=$1
}

ok() {
	TOTAL=$((TOTAL + 1))
	printf '  PASS %s\n' "$CURRENT"
}

fail() {
	TOTAL=$((TOTAL + 1))
	FAILED=$((FAILED + 1))
	printf '  FAIL %s\n' "$CURRENT" >&2
	if [ $# -gt 0 ]; then
		printf '       %s\n' "$1" >&2
	fi
}

assert_eq() {
	if [ "$2" = "$3" ]; then
		ok
	else
		fail "$1: got '$3', want '$2'"
	fi
}

assert_contains() {
	if printf '%s' "$3" | grep -q -- "$2"; then
		ok
	else
		fail "$1: output does not contain '$2'"
	fi
}

assert_not_contains() {
	if printf '%s' "$3" | grep -q -- "$2"; then
		fail "$1: output must NOT contain '$2'"
	else
		ok
	fi
}

assert_rc() {
	if [ "$3" = "$2" ]; then
		ok
	else
		fail "$1: exit code $3, want $2"
	fi
}

assert_nonzero() {
	if [ "$2" != "0" ]; then
		ok
	else
		fail "$1: expected non-zero exit code, got 0"
	fi
}

# run_capture <var-out> <var-rc> <cmd...>: runs a command, captures stdout+
# stderr and the exit code without aborting on failure. Restores the
# caller's set -e state afterwards.
run_capture() {
	_out_var=$1
	_rc_var=$2
	shift 2
_had_e=0
case $- in *e*) _had_e=1 ;; esac
	set +e
	_val=$("$@" 2>&1)
	_code=$?
	[ "$_had_e" = "1" ] && set -e
	eval "$_out_var=\$_val"
	eval "$_rc_var=\$_code"
}

tmpdir() {
	mktemp -d "${TMPDIR:-/tmp}/go-kit-test.XXXXXX"
}

summary() {
	if [ "$FAILED" = "0" ]; then
		printf 'SUITE PASS %s (%d checks)\n' "$1" "$TOTAL"
		exit 0
	fi
	printf 'SUITE FAIL %s: %d of %d checks failed\n' "$1" "$FAILED" "$TOTAL" >&2
	exit 1
}
