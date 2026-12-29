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

# --- 3b. Consumer CI pins, README, docs, and links (Issue #30) ------------------

t "Consumer CI pins: identical immutable post-#11 ref and matching comments; no v0.6.0/latest/legacy overrides"
run_capture out rc ruby -ryaml -e '
	gh_path, gl_path, readme_path = ARGV
	gh = YAML.load_file(gh_path)
	gl = YAML.load_file(gl_path)
	gh_ver = gh.dig("env", "GEK_VERSION").to_s.strip
	gl_ver = gl.dig("variables", "GEK_VERSION").to_s.strip
	raise "GEK_VERSION mismatch: github=#{gh_ver.inspect} gitlab=#{gl_ver.inspect}" unless gh_ver == gl_ver
	bad = %w[v0.6.0 v0.5.1 v0.5.0 v0.2.0 latest main master HEAD]
	raise "GEK_VERSION uses broken or moving ref: #{gh_ver.inspect}" if gh_ver.empty? || bad.include?(gh_ver)
	is_sha = gh_ver.match?(/\A[0-9a-f]{40}\z/)
	is_tag = gh_ver.match?(/\Av[0-9]+\.[0-9]+\.[0-9]+\z/)
	raise "GEK_VERSION must be a full 40-char commit SHA or exact semver tag: #{gh_ver.inspect}" unless is_sha || is_tag

	def pin_comments(path)
		lines = File.readlines(path, chomp: true)
		idx = lines.index { |l| l.match?(/^\s*GEK_VERSION:/) }
		raise "GEK_VERSION line not found in #{path}" unless idx
		comments = []
		j = idx - 1
		while j >= 0 && lines[j].match?(/^\s*#/)
			comments.unshift(lines[j].strip)
			j -= 1
		end
		raise "missing comment above GEK_VERSION in #{path}" if comments.empty?
		comments
	end

	gh_c = pin_comments(gh_path)
	gl_c = pin_comments(gl_path)
	raise "GEK_VERSION comments differ:\ngithub=#{gh_c.inspect}\ngitlab=#{gl_c.inspect}" unless gh_c == gl_c
	joined_c = gh_c.join("\n")
	raise "stale v0.6.0 example comment" if joined_c.include?("e.g. v0.6.0")
	if is_sha
		short12 = gh_ver[0, 12]
		unless joined_c.match?(/v\d+\.\d+\.\d+-0\.\d{14}-#{short12}/)
			raise "commit pin comment must document resolved Go pseudo-version ending in -#{short12}"
		end
	end

	[gh_path, gl_path].each do |p|
		raw = File.read(p)
		raise "#{p}: must not require --kit-root" if raw.include?("--kit-root")
		raise "#{p}: must not require bin/archcheck" if raw.include?("bin/archcheck")
		raise "#{p}: must not contain replace directive" if raw.match?(/^\s*replace\s+/)
	end

	readme = File.read(readme_path)
	raise "README.md must not install gek@latest" if readme.include?("github.com/trems/go-engineering-kit/kit/cmd/gek@latest")
	pin_ref = "github.com/trems/go-engineering-kit/kit/cmd/gek@#{gh_ver}"
	raise "README.md go get -tool must use #{pin_ref}" unless readme.include?("go get -tool #{pin_ref}")
	raise "README.md tools.mod go get must use #{pin_ref}" unless readme.include?("go get -modfile=tools.mod -tool #{pin_ref}")
	raise "README.md go install must use #{pin_ref}" unless readme.include?("go install #{pin_ref}")
	puts "PIN_OK"
' "$KIT_ROOT/ci/github/go-quality.yml" "$KIT_ROOT/ci/gitlab/.gitlab-ci.yml" "$KIT_ROOT/README.md"
assert_rc "consumer pin parity check passes" 0 "$rc"
assert_contains "consumer pin parity confirmed ok" "PIN_OK" "$out"

t "Docs: releasing.md, adoption.md, ci/gitlab/README.md alignment and internal Markdown links"
run_capture out rc ruby -e '
	root = ARGV[0]
	releasing = File.read(File.join(root, "docs/releasing.md"))
	raise "releasing.md must not invite re-tagging v0.6.0" if releasing.include?(%q{VERSION="v0.6.0"})
	raise "releasing.md tag guard must reject placeholder vX.Y.Z*" unless releasing.include?("vX.Y.Z*")
	raise "releasing.md tag guard must check existing refs/tags/$VERSION" unless releasing.include?("refs/tags/$VERSION")
	if releasing.match?(/^GOBIN=\$\(mktemp -d\)\s*$/)
		raise "releasing.md has unexported standalone GOBIN=$(mktemp -d)"
	end
	releasing.scan(/^```sh\n(.*?)^```/m) do |block|
		raise "releasing.md sh block contains raw <ref> shell redirection" if block[0].match?(/smoke_consumer\.sh\s+<ref>/)
	end
	unless releasing.include?("tests/smoke_consumer.sh")
		raise "releasing.md must document tests/smoke_consumer.sh"
	end
	unless releasing.match?(/GOBIN=["\x27]?\$SMOKE_BIN["\x27]?\s+go install/) || releasing.include?("export GOBIN=")
		raise "releasing.md must show exported or inline GOBIN for go install"
	end
	raise "releasing.md must distinguish pre-tag and post-tag checks" unless releasing.downcase.include?("pre-tag") && releasing.downcase.include?("post-tag")

	adoption = File.read(File.join(root, "docs/adoption.md"))
	raise "adoption.md must warn about pre-#11 v0.6.0 / @latest" unless adoption.include?("v0.6.0") && adoption.include?("@latest")

	gl_readme = File.read(File.join(root, "ci/gitlab/README.md"))
	raise "ci/gitlab/README.md must keep live-runner disclaimer" unless gl_readme.include?("live remote runners")
	raise "ci/gitlab/README.md must document interim pin or post-#11 tag" unless gl_readme.include?("v0.6.0")

	%w[README.md docs/releasing.md docs/adoption.md ci/gitlab/README.md].each do |rel|
		path = File.join(root, rel)
		dir = File.dirname(path)
		text = File.read(path)
		# Strip fenced code blocks before checking Markdown links.
		stripped = text.gsub(/^```.*?^```/m, "")
		stripped.scan(/\[[^\]]+\]\(([^)#\s]+)(?:#[^)]*)?\)/) do |m|
			target = m[0]
			next if target.include?("://") || target.start_with?("mailto:")
			resolved = File.expand_path(target, dir)
			raise "#{rel}: broken relative link #{target}" unless File.exist?(resolved)
		end
	end
	puts "DOCS_OK"
' "$KIT_ROOT"
assert_rc "docs alignment and link check passes" 0 "$rc"
assert_contains "docs alignment confirmed ok" "DOCS_OK" "$out"

# --- 3c. tests/smoke_consumer.sh contract & negative setup controls (Issue #30) -

SMOKE_SH="$KIT_ROOT/tests/smoke_consumer.sh"

t "smoke_consumer.sh: exists, valid POSIX sh, uses real isolated GOBIN go install"
if [ -f "$SMOKE_SH" ]; then
	run_capture out rc sh -n "$SMOKE_SH"
	assert_rc "smoke_consumer.sh parses cleanly" 0 "$rc"
	assert_contains "smoke_consumer.sh runs real GOBIN=\$SMOKE_BIN go install" \
		'GOBIN="$SMOKE_BIN" go install "github.com/trems/go-engineering-kit/kit/cmd/gek@$REF"' \
		"$(cat "$SMOKE_SH")"
	assert_contains "smoke_consumer.sh checks protected **/domain entry in archcheck.yaml" \
		'**/domain' \
		"$(cat "$SMOKE_SH")"
	assert_not_contains "smoke_consumer.sh must not swallow e2e rc with if ! ...; E2E_RC=\$?" \
		'if ! GEK_BIN=' \
		"$(cat "$SMOKE_SH")"
else
	fail "missing $SMOKE_SH"
fi

t "maintainer ci.yml: non-greedy GEK_VERSION extraction regex"
assert_not_contains "ci.yml must not use greedy quoted sed extraction" \
	'sed '\''s/.*"\(.*\)".*/\1/'\''' \
	"$(cat "$KIT_ROOT/.github/workflows/ci.yml")"

t "smoke_consumer.sh: missing ref fails closed (exit 2)"
if [ -f "$SMOKE_SH" ]; then
	run_capture out rc sh "$SMOKE_SH"
	assert_rc "missing ref exits 2" 2 "$rc"
	assert_contains "error mentions ref" "ref" "$out"
else
	fail "missing $SMOKE_SH"
fi

t "smoke_consumer.sh: moving refs (latest, main, HEAD) fail closed (exit 2)"
if [ -f "$SMOKE_SH" ]; then
	for bad_ref in latest main HEAD; do
		run_capture out rc sh "$SMOKE_SH" "$bad_ref"
		assert_rc "moving ref $bad_ref exits 2" 2 "$rc"
	done
else
	fail "missing $SMOKE_SH"
fi

t "smoke_consumer.sh: missing required tool (golangci-lint) fails closed (exit 2)"
if [ -f "$SMOKE_SH" ]; then
	NO_LINT="$WORK/no-lint-path"
	mkdir -p "$NO_LINT"
	for tool in go git make python3; do
		tpath=$(command -v "$tool" || true)
		if [ -n "$tpath" ]; then
			ln -sf "$tpath" "$NO_LINT/$tool"
		fi
	done
	run_capture out rc env PATH="$NO_LINT:/usr/bin:/bin" sh "$SMOKE_SH" "83a95ba81a35209a0d26eb8896b7c986350a3706"
	assert_rc "missing golangci-lint exits 2" 2 "$rc"
	assert_contains "error names golangci-lint" "golangci-lint" "$out"
else
	fail "missing $SMOKE_SH"
fi

t "smoke_consumer.sh: unavailable ref fails visibly (nonzero, no fallback)"
if [ -f "$SMOKE_SH" ]; then
	run_capture out rc env GOPROXY=off GOSUMDB=off sh "$SMOKE_SH" "0000000000000000000000000000000000000000"
	assert_nonzero "unavailable ref exits nonzero" "$rc"
	assert_contains "error indicates go install failure" "go install" "$out"
	assert_not_contains "must not claim smoke passed" "SMOKE PASS" "$out"
else
	fail "missing $SMOKE_SH"
fi

t "smoke_consumer.sh: mismatched resolved version JSON fails closed"
if [ -f "$SMOKE_SH" ]; then
	FAKE_GO_BIN="$WORK/fake-go-bin"
	mkdir -p "$FAKE_GO_BIN"
	cat >"$FAKE_GO_BIN/go" <<'EOF'
#!/bin/sh
case "${1:-}" in
	version)
		if [ "${2:-}" = "-m" ]; then
			printf '%s: go1.27.4\n\tpath\tgithub.com/trems/go-engineering-kit/kit/cmd/gek\n\tmod\tgithub.com/trems/go-engineering-kit\t%s\n' "$3" "${FAKE_GEK_MOD_VER:-v0.6.0}"
		else
			echo "go version go1.27.4 darwin/arm64"
		fi
		;;
	install)
		mkdir -p "$GOBIN"
		cat >"$GOBIN/gek" <<GKEOF
#!/bin/sh
if [ "\${1:-}" = "version" ]; then
	printf '{"version":"%s","commit":"unknown","date":"unknown","go_version":"go1.27.4","os":"darwin","arch":"arm64","supported":{"go":"1.27.4","golangci_lint":"2.16.0","archcheck":"%s"}}\n' "${FAKE_GEK_VER:-v0.6.0}" "${FAKE_ARCHCHECK_VER:-v0.6.0}"
	exit 0
fi
if [ "\${1:-}" = "archcheck" ] && [ "\${2:-}" = "-version" ]; then
	printf 'archcheck %s (commit unknown, built unknown, go1.27.4)\n' "${FAKE_ARCHCHECK_VER:-v0.6.0}"
	exit 0
fi
exit 1
GKEOF
		chmod +x "$GOBIN/gek"
		;;
	*)
		exit 0
		;;
esac
EOF
	chmod +x "$FAKE_GO_BIN/go"
	run_capture out rc env PATH="$FAKE_GO_BIN:$PATH" FAKE_GEK_VER="v0.6.0" FAKE_ARCHCHECK_VER="v0.6.0" FAKE_GEK_MOD_VER="v0.6.0" \
		sh "$SMOKE_SH" "83a95ba81a35209a0d26eb8896b7c986350a3706"
	assert_nonzero "wrong version for SHA ref fails" "$rc"
	assert_not_contains "mismatched SHA ref must not pass" "SMOKE PASS" "$out"

	run_capture out rc env PATH="$FAKE_GO_BIN:$PATH" FAKE_GEK_VER="v0.6.1-0.20261229111318-deadbeef0000" \
		FAKE_ARCHCHECK_VER="v0.6.1-0.20261229111318-deadbeef0000" \
		FAKE_GEK_MOD_VER="v0.6.1-0.20261229111318-deadbeef0000" \
		sh "$SMOKE_SH" "83a95ba81a35209a0d26eb8896b7c986350a3706"
	assert_nonzero "wrong pseudo-version commit hash fails" "$rc"
	assert_not_contains "mismatched pseudo-version must not pass" "SMOKE PASS" "$out"

	run_capture out rc env PATH="$FAKE_GO_BIN:$PATH" FAKE_GEK_VER="v0.6.0" FAKE_ARCHCHECK_VER="v0.6.0" FAKE_GEK_MOD_VER="v0.6.0" \
		sh "$SMOKE_SH" "v0.7.0"
	assert_nonzero "wrong tag version fails" "$rc"
	assert_not_contains "mismatched tag must not pass" "SMOKE PASS" "$out"
else
	fail "missing $SMOKE_SH"
fi

t "smoke_consumer.sh: propagates test_e2e_consumer.sh exit code, passes valid identity, retains SMOKE_BIN"
if [ -f "$SMOKE_SH" ]; then
	SM_BOX="$WORK/smoke-box"
	mkdir -p "$SM_BOX/tests" "$SM_BOX/bin" "$SM_BOX/keep-bin"
	cp "$SMOKE_SH" "$SM_BOX/tests/smoke_consumer.sh"
	cat >"$SM_BOX/bin/go" <<'EOF'
#!/bin/sh
case "${1:-}" in
	version)
		if [ "${2:-}" = "-m" ]; then
			printf '%s: go1.27.4\n\tpath\tgithub.com/trems/go-engineering-kit/kit/cmd/gek\n\tmod\tgithub.com/trems/go-engineering-kit\t%s\n' "$3" "$FAKE_GEK_MOD_VER"
		else
			echo "go version go1.27.4 darwin/arm64"
		fi
		;;
	install)
		mkdir -p "$GOBIN"
		cat >"$GOBIN/gek" <<'GKEOF'
#!/bin/sh
case "${1:-}" in
	version)
		printf '{"version":"%s","commit":"unknown","date":"unknown","go_version":"go1.27.4","os":"darwin","arch":"arm64","supported":{"go":"1.27.4","golangci_lint":"2.16.0","archcheck":"%s"}}\n' "$FAKE_GEK_VER" "$FAKE_ARCHCHECK_VER"
		exit 0
		;;
	archcheck)
		if [ "${2:-}" = "-version" ]; then
			printf 'archcheck %s (commit unknown, built unknown, go1.27.4)\n' "$FAKE_ARCHCHECK_VER"
			exit 0
		fi
		;;
	init)
		printf 'version: 1\nprotected_packages:\n  - "**/domain"\n' > archcheck.yaml
		exit 0
		;;
	doctor|diff|verify)
		exit 0
		;;
esac
exit 1
GKEOF
		chmod +x "$GOBIN/gek"
		;;
	*)
		exit 0
		;;
esac
EOF
	chmod +x "$SM_BOX/bin/go"

	# 1. Stub e2e failing with exit 7 must propagate exit 7 and never print SMOKE PASS.
	printf '#!/bin/sh\necho "fake e2e failed" >&2\nexit 7\n' >"$SM_BOX/tests/test_e2e_consumer.sh"
	chmod +x "$SM_BOX/tests/test_e2e_consumer.sh"
	run_capture out rc env PATH="$SM_BOX/bin:$PATH" \
		FAKE_GEK_VER="v0.6.1-0.20261229111318-83a95ba81a35" \
		FAKE_ARCHCHECK_VER="v0.6.1-0.20261229111318-83a95ba81a35" \
		FAKE_GEK_MOD_VER="v0.6.1-0.20261229111318-83a95ba81a35" \
		sh "$SM_BOX/tests/smoke_consumer.sh" "83a95ba81a35209a0d26eb8896b7c986350a3706"
	assert_rc "e2e failure exit 7 propagated" 7 "$rc"
	assert_not_contains "e2e failure must not print SMOKE PASS" "SMOKE PASS" "$out"

	# 2. Passing SHA smoke with caller-supplied SMOKE_BIN: exits 0, prints SMOKE PASS + version JSON, keeps binary.
	printf '#!/bin/sh\nexit 0\n' >"$SM_BOX/tests/test_e2e_consumer.sh"
	run_capture out rc env PATH="$SM_BOX/bin:$PATH" SMOKE_BIN="$SM_BOX/keep-bin" \
		FAKE_GEK_VER="v0.6.1-0.20261229111318-83a95ba81a35" \
		FAKE_ARCHCHECK_VER="v0.6.1-0.20261229111318-83a95ba81a35" \
		FAKE_GEK_MOD_VER="v0.6.1-0.20261229111318-83a95ba81a35" \
		sh "$SM_BOX/tests/smoke_consumer.sh" "83a95ba81a35209a0d26eb8896b7c986350a3706"
	assert_rc "valid SHA pseudo-version smoke passes" 0 "$rc"
	assert_contains "valid SHA smoke prints SMOKE PASS" "SMOKE PASS 83a95ba81a35209a0d26eb8896b7c986350a3706 -> v0.6.1-0.20261229111318-83a95ba81a35" "$out"
	assert_contains "smoke prints version JSON" '"supported"' "$out"
	if [ -x "$SM_BOX/keep-bin/gek" ]; then
		ok
	else
		fail "caller-supplied SMOKE_BIN/gek was not retained"
	fi

	# 3. Passing exact tag smoke.
	run_capture out rc env PATH="$SM_BOX/bin:$PATH" \
		FAKE_GEK_VER="v0.7.0" \
		FAKE_ARCHCHECK_VER="v0.7.0" \
		FAKE_GEK_MOD_VER="v0.7.0" \
		sh "$SM_BOX/tests/smoke_consumer.sh" "v0.7.0"
	assert_rc "valid exact tag smoke passes" 0 "$rc"
	assert_contains "valid tag smoke prints SMOKE PASS" "SMOKE PASS v0.7.0 -> v0.7.0" "$out"
else
	fail "missing $SMOKE_SH"
fi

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
