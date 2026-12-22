#!/bin/sh
# test_profiles.sh - validate the lint profiles and that clean fixtures pass
# them. Zero tolerance: any unexpected finding fails the suite.
set -u

TESTS_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
KIT_ROOT=$(CDPATH= cd -- "$TESTS_DIR/.." && pwd)
. "$TESTS_DIR/lib.sh"

command -v golangci-lint >/dev/null 2>&1 || { echo "golangci-lint not found in PATH" >&2; exit 1; }
command -v go >/dev/null 2>&1 || { echo "go not found in PATH" >&2; exit 1; }

# --- 1. Profile configs verify ---------------------------------------------

for p in minimal standard strict; do
	t "profile $p: golangci-lint config verify"
	cfg="$KIT_ROOT/profiles/$p/.golangci.yml"
	if [ ! -f "$cfg" ]; then
		fail "missing $cfg (profiles/ not built yet?)"
		continue
	fi
	run_capture out rc golangci-lint config verify -c "$cfg"
	assert_rc "config verify $p" 0 "$rc"
done

# --- 2. small-cli passes Minimal and Standard cleanly ----------------------

t "small-cli: check-fast (minimal profile)"
run_capture out rc "$KIT_ROOT/scripts/kit-check.sh" check-fast --dir "$KIT_ROOT/fixtures/small-cli" --profile minimal
assert_rc "check-fast small-cli" 0 "$rc"
[ "$rc" = "0" ] || printf '%s\n' "$out" >&2

t "small-cli: check (standard profile)"
run_capture out rc "$KIT_ROOT/scripts/kit-check.sh" check --dir "$KIT_ROOT/fixtures/small-cli" --profile standard
assert_rc "check small-cli standard" 0 "$rc"
[ "$rc" = "0" ] || printf '%s\n' "$out" >&2

t "small-cli: verify (no archcheck config: archcheck is skipped, not failed)"
run_capture out rc "$KIT_ROOT/scripts/kit-check.sh" verify --dir "$KIT_ROOT/fixtures/small-cli" --profile standard
assert_rc "verify small-cli" 0 "$rc"
assert_contains "verify small-cli skips archcheck with a note" "skipping archcheck" "$out"

t "layered-service: verify (strict profile, archcheck configured)"
run_capture out rc "$KIT_ROOT/scripts/kit-check.sh" verify --dir "$KIT_ROOT/fixtures/layered-service" --profile strict
assert_rc "verify layered-service" 0 "$rc"
[ "$rc" = "0" ] || printf '%s\n' "$out" >&2

# --- 3. layered-service passes Standard + Strict + archcheck ---------------

t "layered-service: check (standard profile)"
run_capture out rc "$KIT_ROOT/scripts/kit-check.sh" check --dir "$KIT_ROOT/fixtures/layered-service" --profile standard
assert_rc "check layered-service standard" 0 "$rc"
[ "$rc" = "0" ] || printf '%s\n' "$out" >&2

t "layered-service: check (strict profile)"
run_capture out rc "$KIT_ROOT/scripts/kit-check.sh" check --dir "$KIT_ROOT/fixtures/layered-service" --profile strict
assert_rc "check layered-service strict" 0 "$rc"
[ "$rc" = "0" ] || printf '%s\n' "$out" >&2

t "layered-service: check-architecture (archcheck 0 issues)"
run_capture out rc "$KIT_ROOT/scripts/kit-check.sh" check-architecture --dir "$KIT_ROOT/fixtures/layered-service"
assert_rc "check-architecture layered-service" 0 "$rc"
[ "$rc" = "0" ] || printf '%s\n' "$out" >&2

# --- 4. nonstandard-layout passes with its own config ----------------------

t "nonstandard-layout: check (own .golangci.yml)"
run_capture out rc "$KIT_ROOT/scripts/kit-check.sh" check --dir "$KIT_ROOT/fixtures/nonstandard-layout"
assert_rc "check nonstandard-layout" 0 "$rc"
[ "$rc" = "0" ] || printf '%s\n' "$out" >&2

t "nonstandard-layout: check-architecture (archcheck 0 issues)"
run_capture out rc "$KIT_ROOT/scripts/kit-check.sh" check-architecture --dir "$KIT_ROOT/fixtures/nonstandard-layout"
assert_rc "check-architecture nonstandard-layout" 0 "$rc"
[ "$rc" = "0" ] || printf '%s\n' "$out" >&2

# --- 5. examples module -----------------------------------------------------

t "examples: check (standard profile)"
run_capture out rc "$KIT_ROOT/scripts/kit-check.sh" check --dir "$KIT_ROOT/examples" --profile standard
assert_rc "check examples" 0 "$rc"
[ "$rc" = "0" ] || printf '%s\n' "$out" >&2

t "examples: check-architecture (archcheck 0 issues)"
run_capture out rc "$KIT_ROOT/scripts/kit-check.sh" check-architecture --dir "$KIT_ROOT/examples"
assert_rc "check-architecture examples" 0 "$rc"
[ "$rc" = "0" ] || printf '%s\n' "$out" >&2

summary "profiles"
