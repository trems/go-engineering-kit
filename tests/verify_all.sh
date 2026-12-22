#!/bin/sh
# verify_all.sh - run every go-engineering-kit verification suite, with
# wall-clock timing per step and a summary table.
#
# Fail-closed: if any required suite is skipped because a dependency or kit
# component is missing, verify_all exits 2 and NEVER reports ALL PASSED.
set -u

TESTS_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
KIT_ROOT=$(CDPATH= cd -- "$TESTS_DIR/.." && pwd)

FAILED=0
SKIPPED=0

step() {
	# $1 = name, $2 = command string run via sh -c
	_name=$1
	_cmd=$2
	_start=$(date +%s)
	printf '\n==> %s\n' "$_name"
	if sh -c "$_cmd"; then
		_status=PASS
	else
		_status=FAIL
		FAILED=$((FAILED + 1))
	fi
	_end=$(date +%s)
	printf '%-28s %-6s %3ds\n' "$_name" "$_status" "$((_end - _start))" >>"$RESULTS"
}

skip_step() {
	_name=$1
	_reason=$2
	SKIPPED=$((SKIPPED + 1))
	printf '%-28s SKIP (%s)\n' "$_name" "$_reason" >>"$RESULTS"
}

RESULTS=$(mktemp "${TMPDIR:-/tmp}/verify-all-results.XXXXXX")
trap 'rm -f "$RESULTS"' EXIT INT TERM

HAVE_GOLANGCI=0
command -v golangci-lint >/dev/null 2>&1 && HAVE_GOLANGCI=1
HAVE_PROFILES=0
[ -f "$KIT_ROOT/profiles/standard/.golangci.yml" ] && HAVE_PROFILES=1
HAVE_ARCHCHECK=0
[ -d "$KIT_ROOT/archcheck" ] && HAVE_ARCHCHECK=1

echo "go-engineering-kit verification"
echo "golangci-lint: $HAVE_GOLANGCI  profiles: $HAVE_PROFILES  archcheck: $HAVE_ARCHCHECK"

if [ "$HAVE_GOLANGCI" = "0" ]; then
	echo "WARNING: golangci-lint missing from PATH; lint-dependent suites will be skipped and verify-all will fail closed" >&2
fi

step "examples: vet+test+antipattern" \
	"cd '$KIT_ROOT/examples' && go vet ./... && go test -race -count=1 ./... && go build -tags antipattern ./..."

step "fixtures: vet+test (race)" \
	"cd '$KIT_ROOT/fixtures/small-cli' && go vet ./... && go test -race -count=1 ./... && \
	 cd '$KIT_ROOT/fixtures/layered-service' && go vet ./... && go test -race -count=1 ./... && \
	 cd '$KIT_ROOT/fixtures/brownfield-legacy' && go vet ./... && go test -count=1 ./... && \
	 cd '$KIT_ROOT/fixtures/nonstandard-layout' && go vet ./... && go test -race -count=1 ./..."

if [ "$HAVE_ARCHCHECK" = "1" ]; then
	step "archcheck: build" "cd '$KIT_ROOT' && make build-archcheck"
	step "archcheck: module tests" "cd '$KIT_ROOT/archcheck' && go vet ./... && go test -count=1 ./..."
else
	skip_step "archcheck build+tests" "archcheck/ missing"
fi

if [ "$HAVE_PROFILES" = "1" ] && [ "$HAVE_GOLANGCI" = "1" ]; then
	step "profiles: config verify" \
		"golangci-lint config verify -c '$KIT_ROOT/profiles/minimal/.golangci.yml' && \
		 golangci-lint config verify -c '$KIT_ROOT/profiles/standard/.golangci.yml' && \
		 golangci-lint config verify -c '$KIT_ROOT/profiles/strict/.golangci.yml'"

	step "suite: profiles" "sh '$TESTS_DIR/test_profiles.sh'"
else
	skip_step "profiles/config verify" "profiles/ or golangci-lint missing"
fi

step "suite: s38 semantic" "sh '$TESTS_DIR/test_s38_semantic.sh'"
step "suite: gate integrity" "sh '$TESTS_DIR/test_gate_integrity.sh'"
step "suite: makefile & ci" "sh '$TESTS_DIR/test_makefile_and_ci.sh'"

if [ "$HAVE_GOLANGCI" = "1" ] && [ "$HAVE_PROFILES" = "1" ]; then
	step "suite: brownfield" "sh '$TESTS_DIR/test_brownfield.sh'"
else
	skip_step "suite: brownfield" "profiles/ or golangci-lint missing"
fi

if [ "$HAVE_PROFILES" = "1" ] && [ "$HAVE_GOLANGCI" = "1" ] && [ "$HAVE_ARCHCHECK" = "1" ]; then
	step "suite: negative safety" "sh '$TESTS_DIR/test_negative_safety.sh'"
else
	skip_step "negative safety suite" "profiles/, golangci-lint, or archcheck/ missing"
fi

echo
echo "Summary"
echo "-------"
cat "$RESULTS"
echo
if [ "$FAILED" != "0" ]; then
	echo "verify-all: FAILED ($FAILED step(s) failed, $SKIPPED skipped)"
	exit 1
fi
if [ "$SKIPPED" != "0" ]; then
	echo "verify-all: INCOMPLETE ($SKIPPED required step(s) skipped)"
	exit 2
fi
echo "verify-all: ALL PASSED"
exit 0
