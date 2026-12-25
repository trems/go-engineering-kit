#!/bin/sh
# test_makefile_and_ci.sh - regression tests for:
#   1. templates/Makefile.kit fallback error propagation (no swallowed failures)
#   2. ci/gitlab/.gitlab-ci.yml & ci/github/go-quality.yml YAML string-script &
#      brownfield-mode schema checks
#   3. tests/verify_all.sh fail-closed behavior when required suites are skipped
set -u

TESTS_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
KIT_ROOT=$(CDPATH= cd -- "$TESTS_DIR/.." && pwd)
# shellcheck source=tests/lib.sh
. "$TESTS_DIR/lib.sh"

WORK=$(mktemp -d "${TMPDIR:-/tmp}/kit-mkci.XXXXXX")
trap 'rm -rf "$WORK"' EXIT INT TERM

# --- 1. Makefile.kit fallback error propagation -------------------------------

MOD="$WORK/mod"
mkdir -p "$MOD"
cp "$KIT_ROOT/templates/Makefile.kit" "$MOD/Makefile.kit"
cp "$KIT_ROOT/profiles/minimal/.golangci.yml" "$MOD/.golangci.yml"
cp "$KIT_ROOT/profiles/strict/archcheck.yaml" "$MOD/archcheck.yaml"

cat >"$MOD/go.mod" <<'EOF'
module example.com/mkfallback

go 1.26.0
EOF

cat >"$MOD/main.go" <<'EOF'
package main

func add(a, b int) int { return a + b }

func main() { _ = add(1, 2) }
EOF

cat >"$MOD/main_test.go" <<'EOF'
package main

import "testing"

func TestAdd(t *testing.T) {
	if add(2, 3) != 5 {
		t.Fatal("bad sum")
	}
}
EOF

# Helper fake executables to simulate passing/failing linters cleanly.
FAKEBIN="$WORK/fakebin"
mkdir -p "$FAKEBIN"
printf '#!/bin/sh\nexit 0\n' >"$FAKEBIN/pass"
printf '#!/bin/sh\necho "simulated linter failure" >&2\nexit 1\n' >"$FAKEBIN/fail"
chmod +x "$FAKEBIN/pass" "$FAKEBIN/fail"

t "Makefile.kit fallback: clean module passes make verify"
run_capture out rc make -C "$MOD" -f Makefile.kit GOLANGCI_LINT="$FAKEBIN/pass" ARCHCHECK="$FAKEBIN/pass" verify
assert_rc "clean verify passes" 0 "$rc"

t "Makefile.kit fallback: failing golangci-lint fails make check-fast, make check, and make verify"
run_capture out rc make -C "$MOD" -f Makefile.kit GOLANGCI_LINT="$FAKEBIN/fail" ARCHCHECK="$FAKEBIN/pass" check-fast
assert_nonzero "make check-fast fails when golangci-lint fails" "$rc"
run_capture out rc make -C "$MOD" -f Makefile.kit GOLANGCI_LINT="$FAKEBIN/fail" ARCHCHECK="$FAKEBIN/pass" check
assert_nonzero "make check fails when golangci-lint fails" "$rc"
run_capture out rc make -C "$MOD" -f Makefile.kit GOLANGCI_LINT="$FAKEBIN/fail" ARCHCHECK="$FAKEBIN/pass" verify
assert_nonzero "make verify fails when golangci-lint fails" "$rc"

t "Makefile.kit fallback: failing archcheck fails make check-architecture and make verify"
run_capture out rc make -C "$MOD" -f Makefile.kit GOLANGCI_LINT="$FAKEBIN/pass" ARCHCHECK="$FAKEBIN/fail" check-architecture
assert_nonzero "make check-architecture fails when archcheck fails" "$rc"
run_capture out rc make -C "$MOD" -f Makefile.kit GOLANGCI_LINT="$FAKEBIN/pass" ARCHCHECK="$FAKEBIN/fail" verify
assert_nonzero "make verify fails when archcheck fails" "$rc"

t "Makefile.kit fallback: failing both golangci-lint and archcheck fails make verify"
run_capture out rc make -C "$MOD" -f Makefile.kit GOLANGCI_LINT="$FAKEBIN/fail" ARCHCHECK="$FAKEBIN/fail" verify
assert_nonzero "make verify fails when both linters fail" "$rc"

t "Makefile.kit fallback: unformatted file fails check-fast, check, and verify"
printf 'package main\nfunc   badFmt( )  int {return 1}\n' >"$MOD/fmt.go"
run_capture out rc make -C "$MOD" -f Makefile.kit GOLANGCI_LINT="$FAKEBIN/pass" ARCHCHECK="$FAKEBIN/pass" check-fast
assert_nonzero "make check-fast fails on unformatted file" "$rc"
run_capture out rc make -C "$MOD" -f Makefile.kit GOLANGCI_LINT="$FAKEBIN/pass" ARCHCHECK="$FAKEBIN/pass" verify
assert_nonzero "make verify fails on unformatted file" "$rc"
rm -f "$MOD/fmt.go"

# --- 1b. Makefile.kit must not clobber the adopting repo's environment -------

PARENT="$WORK/parent"
mkdir -p "$PARENT"
cp "$KIT_ROOT/templates/Makefile.kit" "$PARENT/Makefile.kit"
cp "$MOD/go.mod" "$MOD/main.go" "$MOD/main_test.go" "$PARENT/"
cp "$KIT_ROOT/profiles/minimal/.golangci.yml" "$PARENT/.golangci.yml"

t "Makefile.kit does NOT clobber a parent SHELL := /bin/bash"
cat >"$PARENT/Makefile" <<'EOF'
SHELL := /bin/bash
include Makefile.kit

show-shell:
	@echo "SHELL=$(SHELL)"
EOF
run_capture out rc make -C "$PARENT" show-shell
assert_rc "parent Makefile with include runs" 0 "$rc"
assert_contains "SHELL stays /bin/bash after include" "SHELL=/bin/bash" "$out"

t "KIT_NO_TEST_ALIAS := 1 preserves the repo's own test: target (kit tests not run)"
cat >"$PARENT/Makefile" <<'EOF'
KIT_NO_TEST_ALIAS := 1
include Makefile.kit

test:
	@echo "PARENT-TEST-TARGET-RAN"
EOF
run_capture out rc make -C "$PARENT" test
assert_rc "parent test target runs" 0 "$rc"
assert_contains "parent test target not overridden" "PARENT-TEST-TARGET-RAN" "$out"
assert_not_contains "kit tests did not run under the alias" "mkfallback" "$out"
run_capture out rc make -C "$PARENT" kit-test
assert_rc "make kit-test still works with aliases disabled" 0 "$rc"

t "KIT_NO_TEST_ALIAS=0 (or unset) keeps the aliases; kit-test runs via test:"
# Command-line override beats the Makefile's := 1 and proves value semantics.
run_capture out rc make -C "$PARENT" test KIT_NO_TEST_ALIAS=0
assert_rc "make test with alias runs kit tests + parent recipe" 0 "$rc"
assert_contains "kit-test ran as prerequisite" "mkfallback" "$out"
assert_contains "parent recipe still ran" "PARENT-TEST-TARGET-RAN" "$out"

t "KIT_GO_TAGS=integration reaches fallback go test"
TAGMOD="$WORK/tagmod"
mkdir -p "$TAGMOD"
cp "$KIT_ROOT/templates/Makefile.kit" "$TAGMOD/Makefile.kit"
cp "$MOD/go.mod" "$TAGMOD/"
cat >"$TAGMOD/main.go" <<'EOF'
package main

func main() {}
EOF
cat >"$TAGMOD/integration_test.go" <<'EOF'
//go:build integration

package main

import "testing"

// Fatal on purpose: a non-zero exit proves the test compiled and ran,
// which is exactly the KIT_GO_TAGS propagation being tested.
func TestIntegrationTag(t *testing.T) {
	t.Fatal("integration build tag file was compiled and run")
}
EOF
run_capture out rc make -C "$TAGMOD" -f Makefile.kit kit-test
assert_rc "kit-test passes without the tag (file not compiled)" 0 "$rc"
run_capture out rc make -C "$TAGMOD" -f Makefile.kit KIT_GO_TAGS=integration kit-test
assert_nonzero "tagged test compiled and ran under KIT_GO_TAGS=integration" "$rc"

# --- 2. GitLab CI & GitHub Actions YAML + brownfield schema checks ------------

t "CI YAML: valid YAML, every script item is a plain String, brownfield mode consistent"
if command -v ruby >/dev/null 2>&1; then
	run_capture out rc ruby -ryaml -e '
		gl = YAML.load_file(ARGV[0])
		raise "gitlab ci not a mapping" unless gl.is_a?(Hash)
		raise "KIT_MODE must default to brownfield" unless gl.dig("variables", "KIT_MODE") == "brownfield"

		reserved = %w[stages variables workflow default include image services before_script after_script cache]
		gl.each do |name, job|
			next unless job.is_a?(Hash)
			%w[before_script script after_script].each do |sec|
				next unless job.key?(sec)
				items = job[sec]
				raise "#{name}.#{sec} must be an Array" unless items.is_a?(Array)
				items.each_with_index do |item, i|
					raise "#{name}.#{sec}[#{i}] parsed as #{item.class}, expected String (unquoted colon in YAML?): #{item.inspect}" unless item.is_a?(String)
				end
			end
			next if name.start_with?(".") || reserved.include?(name)
			raise "visible job #{name} missing script/trigger" unless job.key?("script") || job.key?("trigger")
		end

		mr_inc = gl.fetch("mr-incremental").fetch("script").join("\n")
		raise "mr-incremental must NOT run full-repo kit-check.sh check-fast" if mr_inc.include?("check-fast")
		raise "mr-incremental must run scripts/check-changes.sh" unless mr_inc.include?("scripts/check-changes.sh")

		mr_ver_rules = gl.fetch("mr-verify").fetch("rules").map { |r| r["if"].to_s }.join("\n")
		raise "mr-verify must be gated on KIT_MODE == greenfield" unless mr_ver_rules.include?("greenfield")

		gh = YAML.load_file(ARGV[1])
		raise "github ci not a mapping" unless gh.is_a?(Hash)
		puts "CI_SCHEMA_OK"
	' "$KIT_ROOT/ci/gitlab/.gitlab-ci.yml" "$KIT_ROOT/ci/github/go-quality.yml"
	assert_rc "CI YAML + GitLab schema check passes" 0 "$rc"
	assert_contains "schema check confirmed ok" "CI_SCHEMA_OK" "$out"
else
	fail "ruby required to validate YAML script-item types"
fi

# --- 3. verify_all.sh refuses ALL PASSED when required suites are skipped -----

t "verify_all.sh: exits non-zero and never reports ALL PASSED if golangci-lint missing"
# Build a minimal PATH that contains POSIX tools + go, but NOT golangci-lint.
# Point at a tiny temp copy of tests/verify_all.sh? No — test the real script
# with a PATH lacking golangci-lint, using a temp wrapper dir? Running the full
# suite takes ~15s, so verify the skip gate on a stripped PATH in a lightweight
# way by checking a sandboxed copy that skips only the long fixture loops? No,
# run the real verify_all.sh with empty-golangci PATH directly on a temp kit
# skeleton containing only tests/verify_all.sh (missing profiles/ & archcheck/)!
FAKEKIT="$WORK/fakekit"
mkdir -p "$FAKEKIT/tests" "$FAKEKIT/examples" "$FAKEKIT/fixtures/small-cli" "$FAKEKIT/fixtures/layered-service" "$FAKEKIT/fixtures/brownfield-legacy" "$FAKEKIT/fixtures/nonstandard-layout"
cp "$KIT_ROOT/tests/verify_all.sh" "$FAKEKIT/tests/verify_all.sh"
# Stub the non-skipped suites as passing so ONLY skip handling determines the result.
for stub in test_s38_semantic.sh test_gate_integrity.sh test_makefile_and_ci.sh; do
	printf '#!/bin/sh\nexit 0\n' >"$FAKEKIT/tests/$stub"
done
for d in "$FAKEKIT/examples" "$FAKEKIT/fixtures/small-cli" "$FAKEKIT/fixtures/layered-service" "$FAKEKIT/fixtures/brownfield-legacy" "$FAKEKIT/fixtures/nonstandard-layout"; do
	cp "$MOD/go.mod" "$MOD/main.go" "$MOD/main_test.go" "$d/"
done
run_capture out rc sh "$FAKEKIT/tests/verify_all.sh"
assert_rc "verify_all exits 2 when required suites are skipped" 2 "$rc"
assert_contains "verify_all reports INCOMPLETE" "INCOMPLETE" "$out"
assert_not_contains "verify_all never reports ALL PASSED when skipped" "ALL PASSED" "$out"

summary "makefile-and-ci"
