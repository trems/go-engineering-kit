#!/bin/sh
# test_makefile_and_ci.sh - regression tests for the M6 gek-only contract:
#   1. templates/Makefile.kit: every target maps to exactly one `gek` call
#      (no shell/tool fallbacks); argument mapping incl. KIT_* variables.
#   2. templates/AGENTS.md size/reference hygiene.
#   3. ci/gitlab/.gitlab-ci.yml & ci/github/go-quality.yml schema checks.
#   4. tests/verify_all.sh fail-closed behavior when required suites are skipped.
set -u

TESTS_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
KIT_ROOT=$(CDPATH= cd -- "$TESTS_DIR/.." && pwd)
# shellcheck source=tests/lib.sh
. "$TESTS_DIR/lib.sh"

command -v go >/dev/null 2>&1 || { echo "go not found in PATH" >&2; exit 2; }

WORK=$(mktemp -d "${TMPDIR:-/tmp}/kit-mkci.XXXXXX")
trap 'rm -rf "$WORK"' EXIT INT TERM

# --- 1. Makefile.kit: gek-only argument mapping --------------------------------

# Fake `gek` at a path WITH SPACES that records its exact arguments.
FAKEGEK="$WORK/my gek"
GEKLOG="$WORK/gek.log"
: >"$GEKLOG"
export GEKLOG
cat >"$FAKEGEK" <<'EOF'
#!/bin/sh
printf '%s\n' "$@" >>"$GEKLOG"
EOF
chmod +x "$FAKEGEK"

# Fake fallback tools that must NEVER be invoked by Makefile.kit.
FALLBACK_LOG="$WORK/fallback.log"
: >"$FALLBACK_LOG"
export FALLBACK_LOG
NOFALLBACK="$WORK/nofallback"
mkdir -p "$NOFALLBACK"
for _tool in gofmt golangci-lint go; do
	cat >"$NOFALLBACK/$_tool" <<'EOF'
#!/bin/sh
printf '%s\n' "$0 $*" >>"$FALLBACK_LOG"
exit 0
EOF
	chmod +x "$NOFALLBACK/$_tool"
done
# A stripped PATH that still has coreutils but none of the real toolchain:
STRIPPED_PATH="$NOFALLBACK:/usr/bin:/bin"

expect_gek_args() {
	# $1 name, $2 expected argument lines (one per line)
	t "$1"
	if [ "$(cat "$GEKLOG")" = "$2" ]; then
		ok
	else
		fail "$1: gek received:
$(cat "$GEKLOG")
wanted:
$2"
	fi
	: >"$GEKLOG"
}

MOD="$WORK/mod"
mkdir -p "$MOD"
cp "$KIT_ROOT/templates/Makefile.kit" "$MOD/Makefile.kit"

t "Makefile.kit: make check-fast -> gek check --fast"
run_capture out rc env GEK="$FAKEGEK" PATH="$STRIPPED_PATH" \
	make -s -C "$MOD" -f Makefile.kit check-fast
assert_rc "check-fast runs gek (fake) successfully" 0 "$rc"
expect_gek_args "check-fast maps to 'check --fast'" "check
--fast"

t "Makefile.kit: make check -> gek check"
run_capture out rc env GEK="$FAKEGEK" PATH="$STRIPPED_PATH" \
	make -s -C "$MOD" -f Makefile.kit check
assert_rc "check runs gek (fake) successfully" 0 "$rc"
expect_gek_args "check maps to 'check'" "check"

t "Makefile.kit: make verify -> gek verify"
run_capture out rc env GEK="$FAKEGEK" PATH="$STRIPPED_PATH" \
	make -s -C "$MOD" -f Makefile.kit verify
assert_rc "verify runs gek (fake) successfully" 0 "$rc"
expect_gek_args "verify maps to 'verify'" "verify"

t "Makefile.kit: make diff KIT_BASE=origin/main -> gek diff --base origin/main"
run_capture out rc env GEK="$FAKEGEK" PATH="$STRIPPED_PATH" \
	make -s -C "$MOD" -f Makefile.kit diff KIT_BASE=origin/main
assert_rc "diff runs gek (fake) successfully" 0 "$rc"
expect_gek_args "diff maps to 'diff --base origin/main'" "diff
--base
origin/main"

t "Makefile.kit: make audit KIT_AUDIT_ARGS=--report-only -> gek audit --report-only"
run_capture out rc env GEK="$FAKEGEK" PATH="$STRIPPED_PATH" \
	make -s -C "$MOD" -f Makefile.kit audit KIT_AUDIT_ARGS=--report-only
assert_rc "audit runs gek (fake) successfully" 0 "$rc"
expect_gek_args "audit maps to 'audit --report-only'" "audit
--report-only"

t "Makefile.kit: make doctor -> gek doctor"
run_capture out rc env GEK="$FAKEGEK" PATH="$STRIPPED_PATH" \
	make -s -C "$MOD" -f Makefile.kit doctor
assert_rc "doctor runs gek (fake) successfully" 0 "$rc"
expect_gek_args "doctor maps to 'doctor'" "doctor"

t "Makefile.kit: check-architecture with KIT_DIR/KIT_GO_TAGS, NO --profile"
run_capture out rc env GEK="$FAKEGEK" PATH="$STRIPPED_PATH" \
	make -s -C "$MOD" -f Makefile.kit KIT_PROFILE=standard KIT_DIR=svc KIT_GO_TAGS=integration check-architecture
assert_rc "check-architecture runs gek (fake) successfully" 0 "$rc"
expect_gek_args "check-architecture maps to 'check-architecture --dir svc --tags integration'" "check-architecture
--dir
svc
--tags
integration"

t "Makefile.kit: kit-test ignores KIT_PROFILE (no --profile)"
run_capture out rc env GEK="$FAKEGEK" PATH="$STRIPPED_PATH" \
	make -s -C "$MOD" -f Makefile.kit KIT_PROFILE=standard kit-test
assert_rc "kit-test runs gek (fake) successfully" 0 "$rc"
expect_gek_args "kit-test maps to plain 'test'" "test"

t "Makefile.kit: kit-test-race passes KIT_GO_TAGS through"
run_capture out rc env GEK="$FAKEGEK" PATH="$STRIPPED_PATH" \
	make -s -C "$MOD" -f Makefile.kit KIT_GO_TAGS=integration kit-test-race
assert_rc "kit-test-race runs gek (fake) successfully" 0 "$rc"
expect_gek_args "kit-test-race maps to 'test-race --tags integration'" "test-race
--tags
integration"

t "Makefile.kit: KIT_NO_TEST_ALIAS=1 skips the test/test-race aliases"
# `test` remains .PHONY, so make reports "Nothing to be done" (rc 0); the
# contract is that NO kit test target runs behind the alias.
run_capture out rc env GEK="$FAKEGEK" PATH="$STRIPPED_PATH" \
	make -s -C "$MOD" -f Makefile.kit KIT_NO_TEST_ALIAS=1 test
assert_rc "alias disabled: make test is a no-op" 0 "$rc"
assert_eq "kit tests did not run via the alias" "" "$(cat "$GEKLOG")"
run_capture out rc env GEK="$FAKEGEK" PATH="$STRIPPED_PATH" \
	make -s -C "$MOD" -f Makefile.kit KIT_NO_TEST_ALIAS=1 kit-test
assert_rc "kit-test still available with aliases disabled" 0 "$rc"
expect_gek_args "kit-test ran once for the alias-disabled tree" "test"

t "Makefile.kit: missing gek fails clearly with NO fallback to gofmt/golangci-lint/go test"
run_capture out rc env PATH="$STRIPPED_PATH" \
	make -s -C "$MOD" -f Makefile.kit GEK=definitely-not-installed-gek check-fast
assert_nonzero "missing gek fails make" "$rc"
assert_contains "clear error names gek" "gek not found" "$out"
assert_eq "no fallback tool was invoked" "" "$(cat "$FALLBACK_LOG")"

t "Makefile.kit: non-executable GEK fails clearly"
NOTEXE="$WORK/not-executable-gek"
printf '#!/bin/sh\nexit 0\n' >"$NOTEXE"
chmod 644 "$NOTEXE"
run_capture out rc env PATH="$STRIPPED_PATH" \
	make -s -C "$MOD" -f Makefile.kit GEK="$NOTEXE" verify
assert_nonzero "non-executable gek fails make" "$rc"
assert_eq "no fallback tool was invoked" "" "$(cat "$FALLBACK_LOG")"

t "Makefile.kit template: zero scripts/ references, zero check-changes alias, zero standalone fallbacks"
MK_T="$KIT_ROOT/templates/Makefile.kit"
if grep -q 'scripts/' "$MK_T" || grep -q 'check-changes' "$MK_T"; then
	fail "Makefile.kit still references retired shell wrappers"
else
	ok
fi
if grep -v '^[[:space:]]*#' "$MK_T" | grep -Eq 'golangci-lint|gofmt|go test|go vet'; then
	fail "Makefile.kit recipe still calls standalone tools (fallbacks are retired)"
else
	ok
fi

# --- 1b. Makefile.kit must not clobber the adopting repo's environment ---------

PARENT="$WORK/parent"
mkdir -p "$PARENT"
cp "$KIT_ROOT/templates/Makefile.kit" "$PARENT/Makefile.kit"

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
run_capture out rc env GEK="$FAKEGEK" PATH="$STRIPPED_PATH" make -C "$PARENT" test
assert_rc "parent test target runs" 0 "$rc"
assert_contains "parent test target not overridden" "PARENT-TEST-TARGET-RAN" "$out"
assert_eq "kit tests did not run under the alias" "" "$(cat "$GEKLOG")"
run_capture out rc env GEK="$FAKEGEK" PATH="$STRIPPED_PATH" make -C "$PARENT" kit-test
assert_rc "make kit-test still works with aliases disabled" 0 "$rc"

t "KIT_NO_TEST_ALIAS=0 (or unset) keeps the aliases; kit-test runs via test:"
# Command-line override beats the Makefile's := 1 and proves value semantics.
: >"$GEKLOG"
run_capture out rc env GEK="$FAKEGEK" PATH="$STRIPPED_PATH" \
	make -C "$PARENT" test KIT_NO_TEST_ALIAS=0
assert_rc "make test with alias runs kit tests + parent recipe" 0 "$rc"
assert_contains "kit-test ran as prerequisite" "test" "$(cat "$GEKLOG")"
assert_contains "parent recipe still ran" "PARENT-TEST-TARGET-RAN" "$out"

# --- 2. templates/AGENTS.md hygiene ---------------------------------------------

t "templates/AGENTS.md: at most 110 lines"
_lines=$(wc -l <"$KIT_ROOT/templates/AGENTS.md" | tr -d ' ')
if [ "$_lines" -le 110 ]; then
	ok
else
	fail "templates/AGENTS.md has $_lines lines (must stay <= 110)"
fi

t "templates/AGENTS.md: no scripts/*.sh or kit-engine references"
if grep -Eq 'scripts/[a-z-]+\.sh|kit-engine' "$KIT_ROOT/templates/AGENTS.md"; then
	fail "templates/AGENTS.md references retired shell wrappers"
else
	ok
fi

# --- 3. GitLab CI & GitHub Actions YAML schema checks ---------------------------

if ! command -v ruby >/dev/null 2>&1; then
	fail "ruby required to validate CI YAML"
	summary "makefile-and-ci"
fi

t "GitLab CI: valid YAML, plain-string scripts, gek-only MR jobs, Go-native install"
run_capture out rc ruby -ryaml -e '
	gl = YAML.load_file(ARGV[0])
	raise "gitlab ci not a mapping" unless gl.is_a?(Hash)
	raise "GEK_VERSION must be pinned" if gl.dig("variables", "GEK_VERSION").to_s.strip.empty?
	raise "stale GEK_SRC_DIR" if gl.dig("variables")&.key?("GEK_SRC_DIR")
	raise "stale ARCHCHECK_SRC_DIR" if gl.dig("variables")&.key?("ARCHCHECK_SRC_DIR")
	raise "cache.key.files must be exactly [go.sum]" unless gl.dig(".go-cache", "cache", "key", "files") == ["go.sum"]
	raise "stale kit/go.sum cache key" if gl.to_s.include?("kit/go.sum")
	raise "stale tools/archcheck/go.sum cache key" if gl.to_s.include?("tools/archcheck/go.sum")
	raise "scripts/ reference" if gl.to_s.include?("scripts/")
	raise "kit-engine reference" if gl.to_s.include?("kit-engine")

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
		raise "visible job #{name} missing script" unless job.key?("script")
	end

	prep = gl.fetch("prepare-tools").fetch("script").join("\n")
	raise "prepare-tools must install gek via go install" unless prep.include?("github.com/trems/go-engineering-kit/kit/cmd/gek@")
	inc = gl.fetch("mr-incremental").fetch("script").join("\n")
	raise "mr-incremental must NOT run full-repo check --fast" if inc.include?("check --fast")
	raise "mr-incremental must run bin/gek diff" unless inc.include?("bin/gek diff --base")
	raise "mr-test-race must run bin/gek test-race" unless gl.fetch("mr-test-race").fetch("script").join("\n").include?("bin/gek test-race")
	raise "mr-verify must run bin/gek verify" unless gl.fetch("mr-verify").fetch("script").join("\n").include?("bin/gek verify")
	raise "gate-integrity must run bin/gek gate-integrity --base \"$MERGE_BASE\" --strict" unless gl.fetch("gate-integrity").fetch("script").join("\n").include?("bin/gek gate-integrity --base \"$MERGE_BASE\" --strict")
	puts "GITLAB_OK"
' "$KIT_ROOT/ci/gitlab/.gitlab-ci.yml"
assert_rc "GitLab CI schema check passes" 0 "$rc"
assert_contains "GitLab schema check confirmed ok" "GITLAB_OK" "$out"

t "GitHub Actions: valid YAML, fetch-depth 0, gek-only jobs, brownfield/greenfield split"
run_capture out rc ruby -ryaml -e '
	gh = YAML.load_file(ARGV[0])
	raise "github ci not a mapping" unless gh.is_a?(Hash)
	jobs = gh.fetch("jobs")
	%w[incremental validate audit].each { |j| raise "missing job #{j}" unless jobs.key?(j) }
	raise "GEK_VERSION must be pinned" if gh.dig("env", "GEK_VERSION").to_s.strip.empty?
	raise "stale GEK_SRC_DIR" if gh.dig("env")&.key?("GEK_SRC_DIR")
	raise "stale ARCHCHECK_SRC_DIR" if gh.dig("env")&.key?("ARCHCHECK_SRC_DIR")
	raise "scripts/ reference" if gh.to_s.include?("scripts/")
	raise "kit-engine reference" if gh.to_s.include?("kit-engine")
	jobs.each do |name, job|
		(job["steps"] || []).each do |s|
			next unless s.is_a?(Hash) && s["uses"].to_s.start_with?("actions/checkout")
			raise "#{name}: checkout must pin fetch-depth: 0" unless s.dig("with", "fetch-depth") == 0
		end
	end
	runs_of = ->(job) { job["steps"].map { |s| s.is_a?(Hash) ? s.fetch("run", "") : s.to_s }.join("\n") }
	inc = runs_of.call(jobs.fetch("incremental"))
	raise "incremental must install gek via go install" unless inc.include?("github.com/trems/go-engineering-kit/kit/cmd/gek@")
	raise "incremental must NOT run gek check --fast" if inc.include?("check --fast")
	raise "incremental must run gek diff" unless inc.include?("gek diff --base")
	raise "incremental must run the gate-integrity review" unless inc.include?("gek gate-integrity")
	val = runs_of.call(jobs.fetch("validate"))
	raise "validate must run brownfield gek test-race" unless val.include?("gek test-race")
	raise "validate must run greenfield gek verify" unless val.include?("gek verify")
	raise "validate must branch on KIT_MODE greenfield" unless val.include?("greenfield")
	puts "GITHUB_OK"
' "$KIT_ROOT/ci/github/go-quality.yml"
assert_rc "GitHub Actions schema check passes" 0 "$rc"
assert_contains "GitHub schema check confirmed ok" "GITHUB_OK" "$out"

# --- 4. verify_all.sh refuses ALL PASSED when required suites are skipped -------

t "verify_all.sh: exits 2 and never reports ALL PASSED if required components/suites are missing"
FAKEKIT="$WORK/fakekit"
mkdir -p "$FAKEKIT/tests" "$FAKEKIT/examples" \
	"$FAKEKIT/fixtures/small-cli" "$FAKEKIT/fixtures/layered-service" \
	"$FAKEKIT/fixtures/brownfield-legacy" "$FAKEKIT/fixtures/nonstandard-layout"
cp "$KIT_ROOT/tests/verify_all.sh" "$FAKEKIT/tests/verify_all.sh"
# Stub the directly invoked suites as passing so ONLY skip handling decides
# the outcome; everything else (profiles/, archcheck/, kit/, m0-m5 suites)
# is deliberately absent from this sandbox.
for stub in test_s38_semantic.sh test_gate_integrity.sh test_makefile_and_ci.sh; do
	printf '#!/bin/sh\nexit 0\n' >"$FAKEKIT/tests/$stub"
done
# Minimal compiling Go tree for the unconditional examples/fixtures steps.
mkdir -p "$MOD/go-tree"
printf 'module example.com/mkci\n\ngo 1.26.0\n' >"$MOD/go-tree/go.mod"
printf 'package main\n\nfunc main() {}\n' >"$MOD/go-tree/main.go"
printf 'package main\n\nimport "testing"\n\nfunc TestOK(t *testing.T) {}\n' >"$MOD/go-tree/main_test.go"
for d in "$FAKEKIT/examples" "$FAKEKIT/fixtures/small-cli" \
	"$FAKEKIT/fixtures/layered-service" "$FAKEKIT/fixtures/brownfield-legacy" \
	"$FAKEKIT/fixtures/nonstandard-layout"; do
	cp "$MOD/go-tree/go.mod" "$MOD/go-tree/main.go" "$MOD/go-tree/main_test.go" "$d/"
done
run_capture out rc sh "$FAKEKIT/tests/verify_all.sh"
assert_rc "verify_all exits 2 when required suites are skipped" 2 "$rc"
assert_contains "verify_all reports INCOMPLETE" "INCOMPLETE" "$out"
assert_not_contains "verify_all never reports ALL PASSED when skipped" "ALL PASSED" "$out"

summary "makefile-and-ci"
