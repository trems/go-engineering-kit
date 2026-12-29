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
# gek is a required M6 component: root go.mod + kit/cmd/gek. Missing either
# must skip (and thus make the run INCOMPLETE), never silently pass.
HAVE_GEK_SRC=0
if [ -f "$KIT_ROOT/go.mod" ] && [ -f "$KIT_ROOT/kit/cmd/gek/main.go" ]; then
	HAVE_GEK_SRC=1
fi

echo "go-engineering-kit verification"
echo "golangci-lint: $HAVE_GOLANGCI  profiles: $HAVE_PROFILES  archcheck: $HAVE_ARCHCHECK  gek-src: $HAVE_GEK_SRC"

if [ "$HAVE_GOLANGCI" = "0" ]; then
	echo "WARNING: golangci-lint missing from PATH; lint-dependent suites will be skipped and verify-all will fail closed" >&2
fi
if [ "$HAVE_GEK_SRC" = "0" ]; then
	echo "WARNING: go.mod or kit/cmd/gek missing; gek build/tests will be skipped and verify-all will fail closed" >&2
fi

step "examples: vet+test+antipattern" \
	"cd '$KIT_ROOT/examples' && go vet ./... && go test -race -count=1 ./... && go build -tags antipattern ./..."

step "fixtures: vet+test (race)" \
	"cd '$KIT_ROOT/fixtures/small-cli' && go vet ./... && go test -race -count=1 ./... && \
	 cd '$KIT_ROOT/fixtures/layered-service' && go vet ./... && go test -race -count=1 ./... && \
	 cd '$KIT_ROOT/fixtures/brownfield-legacy' && go vet ./... && go test -count=1 ./... && \
	 cd '$KIT_ROOT/fixtures/nonstandard-layout' && go vet ./... && go test -race -count=1 ./..."

if [ "$HAVE_ARCHCHECK" = "1" ]; then
	step "archcheck: build" "cd '$KIT_ROOT/archcheck' && go build -o '$KIT_ROOT/bin/archcheck' ./cmd/archcheck"
	step "archcheck: module tests" "cd '$KIT_ROOT/archcheck' && go vet ./... && go test -count=1 ./..."
else
	skip_step "archcheck build+tests" "archcheck/ missing"
fi

if [ "$HAVE_GEK_SRC" = "1" ]; then
	step "gek: build" "cd '$KIT_ROOT' && go build -o '$KIT_ROOT/bin/gek' ./kit/cmd/gek"
	step "gek: offline build" \
		"cd '$KIT_ROOT' && _d=\$(mktemp -d \"\${TMPDIR:-/tmp}/gek-offline.XXXXXX\") && \
		 CGO_ENABLED=0 GOPROXY=off go build -o \"\$_d/gek\" ./kit/cmd/gek && rm -rf \"\$_d\""
	step "gek: vet+test (race)" "cd '$KIT_ROOT' && go vet ./... && go test -race -count=1 ./..."
else
	# Fail-closed: gek is a required v0.3.0 component, never silently absent.
	skip_step "gek build+vet+tests" "go.mod or kit/cmd/gek missing"
fi

if [ "$HAVE_PROFILES" = "1" ] && [ "$HAVE_GOLANGCI" = "1" ]; then
	step "profiles: config verify" \
		"golangci-lint config verify -c '$KIT_ROOT/profiles/minimal/.golangci.yml' && \
		 golangci-lint config verify -c '$KIT_ROOT/profiles/standard/.golangci.yml' && \
		 golangci-lint config verify -c '$KIT_ROOT/profiles/strict/.golangci.yml'"

	step "suite: profiles" "sh '$TESTS_DIR/test_profiles.sh'"

	if [ "$HAVE_ARCHCHECK" = "1" ] && [ "$HAVE_GEK_SRC" = "1" ]; then
		step "dogfood: strict lint (root+kit+archcheck)" \
			"cd '$KIT_ROOT' && golangci-lint run -c '$KIT_ROOT/profiles/strict/.golangci.yml' . ./kit/... && \
			 cd '$KIT_ROOT/archcheck' && golangci-lint run -c '$KIT_ROOT/profiles/strict/.golangci.yml' ./..."
	else
		skip_step "dogfood: strict lint" "archcheck/ or go.mod/kit/cmd/gek missing"
	fi
else
	skip_step "profiles/config verify" "profiles/ or golangci-lint missing"
fi

step "suite: s38 semantic" "sh '$TESTS_DIR/test_s38_semantic.sh'"
step "suite: gate integrity" "sh '$TESTS_DIR/test_gate_integrity.sh'"
step "suite: makefile & ci" "sh '$TESTS_DIR/test_makefile_and_ci.sh'"
# Skip (never silently pass) if the suite script is absent — sandbox copies
# of verify_all stub only a subset of suites, and a missing suite must keep
# the run INCOMPLETE.
if [ -f "$TESTS_DIR/test_m6_gek.sh" ]; then
	step "suite: m6 gek" "sh '$TESTS_DIR/test_m6_gek.sh'"
else
	skip_step "suite: m6 gek" "test_m6_gek.sh missing"
fi

if [ -f "$TESTS_DIR/test_m0_reliability.sh" ]; then
	step "suite: m0 reliability" "sh '$TESTS_DIR/test_m0_reliability.sh'"
else
	skip_step "suite: m0 reliability" "test_m0_reliability.sh missing"
fi

if [ -f "$TESTS_DIR/test_m1_incremental.sh" ]; then
	step "suite: m1 incremental" "sh '$TESTS_DIR/test_m1_incremental.sh'"
else
	skip_step "suite: m1 incremental" "test_m1_incremental.sh missing"
fi

if [ -f "$TESTS_DIR/test_m2_coverage.sh" ]; then
	step "suite: m2 coverage" "sh '$TESTS_DIR/test_m2_coverage.sh'"
else
	skip_step "suite: m2 coverage" "test_m2_coverage.sh missing"
fi

if [ -f "$TESTS_DIR/test_m3_policy_and_adoption.sh" ]; then
	step "suite: m3 policy & adoption" "sh '$TESTS_DIR/test_m3_policy_and_adoption.sh'"
else
	skip_step "suite: m3 policy & adoption" "test_m3_policy_and_adoption.sh missing"
fi

if [ -f "$TESTS_DIR/test_m4_design_quality.sh" ]; then
	step "suite: m4 design quality" "sh '$TESTS_DIR/test_m4_design_quality.sh'"
else
	skip_step "suite: m4 design quality" "test_m4_design_quality.sh missing"
fi

if [ -f "$TESTS_DIR/test_m5_telemetry.sh" ]; then
	step "suite: m5 telemetry" "sh '$TESTS_DIR/test_m5_telemetry.sh'"
else
	skip_step "suite: m5 telemetry" "test_m5_telemetry.sh missing"
fi

if [ -f "$TESTS_DIR/test_v04_release.sh" ]; then
	step "suite: v0.4 release" "sh '$TESTS_DIR/test_v04_release.sh'"
else
	skip_step "suite: v0.4 release" "test_v04_release.sh missing"
fi

if [ -f "$TESTS_DIR/test_m7_reports.sh" ]; then
	step "suite: m7 reports" "sh '$TESTS_DIR/test_m7_reports.sh'"
else
	skip_step "suite: m7 reports" "test_m7_reports.sh missing"
fi

if [ -f "$TESTS_DIR/test_m8_audit_signals.sh" ]; then
	step "suite: m8 audit signals" "sh '$TESTS_DIR/test_m8_audit_signals.sh'"
else
	skip_step "suite: m8 audit signals" "test_m8_audit_signals.sh missing"
fi

if [ -f "$TESTS_DIR/test_e2e_consumer.sh" ]; then
	step "suite: consumer e2e" "sh '$TESTS_DIR/test_e2e_consumer.sh'"
else
	skip_step "suite: consumer e2e" "test_e2e_consumer.sh missing"
fi

if [ "$HAVE_GOLANGCI" = "1" ] && [ "$HAVE_PROFILES" = "1" ]; then
	# The brownfield suite exits 2 only when it is partially skipped
	# (e.g. a sandbox copy): count that as a skip, not a failure. No set -e
	# here, so the rc capture is plain.
	printf '\n==> suite: brownfield\n'
	_bf_start=$(date +%s)
	sh "$TESTS_DIR/test_brownfield.sh"
	_bf_rc=$?
	_bf_end=$(date +%s)
	if [ "$_bf_rc" = "0" ]; then
		printf '%-28s %-6s %3ds\n' "suite: brownfield" PASS "$((_bf_end - _bf_start))" >>"$RESULTS"
	elif [ "$_bf_rc" = "2" ]; then
		SKIPPED=$((SKIPPED + 1))
		printf '%-28s SKIP (%s)\n' "suite: brownfield" "brownfield suite reported incomplete (exit 2)" >>"$RESULTS"
	else
		FAILED=$((FAILED + 1))
		printf '%-28s %-6s %3ds\n' "suite: brownfield" FAIL "$((_bf_end - _bf_start))" >>"$RESULTS"
	fi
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
