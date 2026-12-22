#!/bin/sh
# test_s38_semantic.sh - the S38 behavioral contract:
#   "an infrastructure error must never be converted into an empty
#    successful response"
# Positive control passes; a mutated, error-swallowing implementation must
# FAIL the contract test.
set -u

TESTS_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
KIT_ROOT=$(CDPATH= cd -- "$TESTS_DIR/.." && pwd)
. "$TESTS_DIR/lib.sh"

command -v go >/dev/null 2>&1 || { echo "go not found" >&2; exit 1; }

LAYERED="$KIT_ROOT/fixtures/layered-service"
SERVICE_PKG="./internal/service"
S38_TESTS='TestListOrdersSurfacesInfrastructureErrors|TestRealServiceSatisfiesS38Contract|TestBuggySwallowingFailsS38Contract'

# --- positive control: the real service passes -------------------------------

t "S38 positive control: behavioral tests pass on the real service"
run_capture out rc sh -c "cd '$LAYERED' && go test -count=1 -run '$S38_TESTS' $SERVICE_PKG"
assert_rc "S38 tests pass" 0 "$rc"
[ "$rc" != "0" ] && printf '%s\n' "$out" >&2
true

# --- negative control: mutate ListOrders into the S38 bug ---------------------

WORK=$(tmpdir)
trap 'rm -rf "$WORK"' EXIT INT TERM
cp -R "$LAYERED" "$WORK/mutant"
rm -rf "$WORK/mutant/.git"

t "S38 negative control: error-swallowing mutation FAILS the contract"
# Replace the error propagation in ListOrders with the classic S38 bug:
# turning the repository error into an empty, successful response.
perl -0pi -e 's/\tif err != nil \{\n\t\treturn nil, fmt\.Errorf\("list orders for %s: %w", customerID, err\)\n\t\}/\tif err != nil {\n\t\treturn []OrderView{}, nil \/\/ S38 mutation: infra error swallowed\n\t}/' "$WORK/mutant/internal/service/orders.go"
if grep -q "S38 mutation" "$WORK/mutant/internal/service/orders.go"; then ok; else fail "mutation did not apply to orders.go"; fi

run_capture out rc sh -c "cd '$WORK/mutant' && go test -count=1 -run 'TestListOrdersSurfacesInfrastructureErrors' $SERVICE_PKG"
assert_rc "mutated service fails the S38 test" 1 "$rc"
assert_contains "failure names the S38 violation" "S38 violation" "$out"

# The negative-control helper in the test file must keep detecting the bug.
t "S38 negative-control helper: swallowing implementation is detected"
run_capture out rc sh -c "cd '$LAYERED' && go test -count=1 -run 'TestBuggySwallowingFailsS38Contract' $SERVICE_PKG"
assert_rc "buggy helper detected" 0 "$rc"

summary "s38-semantic"
