#!/bin/sh
# test_m4_design_quality.sh - M4 Design Quality & Ousterhout Discipline suite:
#   1. templates/AGENTS.md size (<= 110L) and Ousterhout rules section
#   2. profiles/strict/.golangci.yml high-threshold non-gaming linters
#      (interfacebloat max:10, nestif min-complexity:6, gocognit min-complexity:30),
#      _test.go exclusions, minimal/standard untouched, no funlen/cyclop/lll/varnamelen
#   3. Positive/negative probes for interfacebloat, nestif, gocognit + kit-engine
#      advisory overrides (--rule-severity & --fail-on-advisory)
#   4. Paired compilable Go examples (deep_modules.go + shallow_modules.go)
#   5. Documentation sections and valid internal relative Markdown links
set -u

TESTS_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
KIT_ROOT=$(CDPATH= cd -- "$TESTS_DIR/.." && pwd)
# shellcheck source=tests/lib.sh
. "$TESTS_DIR/lib.sh"

command -v go >/dev/null 2>&1 || { echo "go not found" >&2; exit 1; }
command -v golangci-lint >/dev/null 2>&1 || { echo "golangci-lint not found" >&2; exit 1; }
command -v ruby >/dev/null 2>&1 || { echo "ruby not found" >&2; exit 1; }

WORK=$(tmpdir)
trap 'rm -rf "$WORK"' EXIT INT TERM

KIT_ENGINE="$KIT_ROOT/bin/kit-engine"
if [ ! -x "$KIT_ENGINE" ]; then
	(cd "$KIT_ROOT/kit" && go build -o "$WORK/kit-engine" ./cmd/kit-engine) || exit 1
	KIT_ENGINE="$WORK/kit-engine"
fi
ARCHCHECK="$KIT_ROOT/bin/archcheck"
if [ ! -x "$ARCHCHECK" ]; then
	(cd "$KIT_ROOT/archcheck" && go build -o "$WORK/archcheck" ./cmd/archcheck) || exit 1
	ARCHCHECK="$WORK/archcheck"
fi

ISOBIN="$WORK/isobin"
mkdir -p "$ISOBIN"
for _b in go gofmt golangci-lint git ruby; do
	ln -s "$(command -v "$_b")" "$ISOBIN/$_b" || exit 1
done
CLEAN_PATH="$ISOBIN:/usr/bin:/bin"

MINIMAL="$KIT_ROOT/profiles/minimal/.golangci.yml"
STANDARD="$KIT_ROOT/profiles/standard/.golangci.yml"
STRICT="$KIT_ROOT/profiles/strict/.golangci.yml"

# =============================================================================
# 1. templates/AGENTS.md
# =============================================================================

t "templates/AGENTS.md stays <= 110 lines and includes Ousterhout design rules"
AGENTS_LINES=$(wc -l <"$KIT_ROOT/templates/AGENTS.md" | tr -d ' ')
if [ "$AGENTS_LINES" -le 110 ]; then
	ok
else
	fail "templates/AGENTS.md has $AGENTS_LINES lines (must be <= 110)"
fi
AGENTS_TEXT=$(cat "$KIT_ROOT/templates/AGENTS.md")
assert_contains "AGENTS has Design and Module Quality heading" "Design and Module Quality" "$AGENTS_TEXT"
assert_contains "AGENTS covers deep modules" "Deep modules" "$AGENTS_TEXT"
assert_contains "AGENTS covers information hiding" "Information hiding" "$AGENTS_TEXT"
assert_contains "AGENTS covers pull complexity downward" "Pull complexity downward" "$AGENTS_TEXT"
assert_contains "AGENTS covers decompose by knowledge" "knowledge" "$AGENTS_TEXT"
assert_contains "AGENTS covers narrow consumer interfaces" "consumer" "$AGENTS_TEXT"
assert_contains "AGENTS covers metric gaming" "metric gaming" "$AGENTS_TEXT"

# =============================================================================
# 2. Profile YAML contract & config verify
# =============================================================================

t "profiles verify and only strict enables high-threshold structural linters"
for _p in "$MINIMAL" "$STANDARD" "$STRICT"; do
	run_capture out rc golangci-lint config verify -c "$_p"
	assert_rc "config verify $(basename "$(dirname "$_p")")" 0 "$rc"
done

ruby -ryaml -e '
def load_yml(p)
  YAML.safe_load(File.read(p), permitted_classes: [], aliases: true)
end
min = load_yml(ARGV[0])
std = load_yml(ARGV[1])
str = load_yml(ARGV[2])

%w[interfacebloat nestif gocognit].each do |l|
  raise "minimal must not enable #{l}" if (min.dig("linters", "enable") || []).include?(l)
  raise "standard must not enable #{l}" if (std.dig("linters", "enable") || []).include?(l)
  raise "strict must enable #{l}" unless (str.dig("linters", "enable") || []).include?(l)
end

%w[funlen cyclop lll varnamelen flag-parameter].each do |l|
  raise "strict must not enable gaming linter #{l}" if (str.dig("linters", "enable") || []).include?(l)
end
revive_rules = (str.dig("linters", "settings", "revive", "rules") || []).map { |r| r["name"] }
raise "strict must not enable revive flag-parameter rule" if revive_rules.include?("flag-parameter")

ib = str.dig("linters", "settings", "interfacebloat", "max")
ni = str.dig("linters", "settings", "nestif", "min-complexity")
gc = str.dig("linters", "settings", "gocognit", "min-complexity")
raise "interfacebloat.max must be 10, got #{ib.inspect}" unless ib == 10
raise "nestif.min-complexity must be 6, got #{ni.inspect}" unless ni == 6
raise "gocognit.min-complexity must be 30, got #{gc.inspect}" unless gc == 30

rules = str.dig("linters", "exclusions", "rules") || []
test_rule = rules.find { |r| r["path"].to_s.include?("_test") }
raise "missing _test.go exclusion rule in strict" unless test_rule
%w[interfacebloat nestif gocognit].each do |l|
  raise "strict _test.go exclusion missing #{l}" unless (test_rule["linters"] || []).include?(l)
end
' "$MINIMAL" "$STANDARD" "$STRICT" || fail "profile YAML structural linter contract failed"
ok

# =============================================================================
# 3. Positive / negative linter probes & advisory override
# =============================================================================

make_probe_mod() {
	_dir=$1
	mkdir -p "$_dir"
	printf 'module example.org/m4probe\n\ngo 1.26.0\n' >"$_dir/go.mod"
}

t "strict positive control: narrow interface (2 methods) and guard-clause function pass"
POS="$WORK/pos"
make_probe_mod "$POS"
cat >"$POS/clean.go" <<'EOF'
package m4probe

import (
	"context"
	"errors"
)

// Store is a narrow consumer-side interface.
type Store interface {
	Get(ctx context.Context, id string) (string, error)
	Save(ctx context.Context, id, val string) error
}

// Validate checks inputs with flat guard clauses.
func Validate(a, b, c string) error {
	if a == "" {
		return errors.New("a required")
	}
	if b == "" {
		return errors.New("b required")
	}
	if c == "" {
		return errors.New("c required")
	}
	return nil
}
EOF
run_capture out rc env PATH="$CLEAN_PATH" sh -c "cd '$POS' && golangci-lint run -c '$STRICT' ./..."
assert_rc "strict clean narrow+flat passes" 0 "$rc"

t "strict negative control: bloated interface (11 methods) caught by interfacebloat"
NEG_IB="$WORK/neg-ib"
make_probe_mod "$NEG_IB"
cat >"$NEG_IB/bloat.go" <<'EOF'
package m4probe

// BloatedStore has 11 methods (above max: 10).
type BloatedStore interface {
	M1()
	M2()
	M3()
	M4()
	M5()
	M6()
	M7()
	M8()
	M9()
	M10()
	M11()
}
EOF
run_capture out rc env PATH="$CLEAN_PATH" sh -c "cd '$NEG_IB' && golangci-lint run -c '$STRICT' ./..."
assert_rc "interfacebloat exits 1" 1 "$rc"
assert_contains "interfacebloat rule reported" "(interfacebloat)" "$out"

t "strict negative control: deep nesting caught by nestif"
NEG_NI="$WORK/neg-ni"
make_probe_mod "$NEG_NI"
cat >"$NEG_NI/deep.go" <<'EOF'
package m4probe

// Deep returns a score using excessive nesting (complexity >= 6).
func Deep(a, b, c, d, e bool) int {
	if a {
		if b {
			if c {
				if d {
					if e {
						return 5
					}
					return 4
				}
				return 3
			}
			return 2
		}
		return 1
	}
	return 0
}
EOF
run_capture out rc env PATH="$CLEAN_PATH" sh -c "cd '$NEG_NI' && golangci-lint run -c '$STRICT' ./..."
assert_rc "nestif exits 1" 1 "$rc"
assert_contains "nestif rule reported" "(nestif)" "$out"

t "strict negative control: high cognitive complexity caught by gocognit"
NEG_GC="$WORK/neg-gc"
make_probe_mod "$NEG_GC"
cat >"$NEG_GC/cog.go" <<'EOF'
package m4probe

// Monster accumulates cognitive complexity above 30.
func Monster(xs []int, flag bool) int {
	total := 0
	for _, x := range xs {
		if x > 0 {
			for i := 0; i < x; i++ {
				if i%2 == 0 {
					if flag && (i%3 == 0 || i%5 == 0) {
						total += i
					} else if i%7 == 0 {
						total -= i
					}
				} else if flag {
					for j := 0; j < 2; j++ {
						if j == 1 && x > 3 {
							total++
						}
					}
				}
			}
		} else if x < -5 && flag {
			total--
		}
	}
	return total
}
EOF
run_capture out rc env PATH="$CLEAN_PATH" sh -c "cd '$NEG_GC' && golangci-lint run -c '$STRICT' ./..."
assert_rc "gocognit exits 1" 1 "$rc"
assert_contains "gocognit rule reported" "(gocognit)" "$out"

t "brownfield override: kit-engine demotes interfacebloat and nestif to advisory"
MIX="$WORK/mix"
make_probe_mod "$MIX"
cp "$NEG_IB/bloat.go" "$MIX/bloat.go"
cp "$NEG_NI/deep.go" "$MIX/deep.go"
run_capture out rc env PATH="$CLEAN_PATH" "$KIT_ENGINE" audit \
	--dir "$MIX" --profile strict --kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK" \
	--rule-severity interfacebloat=advisory --rule-severity nestif=advisory
assert_rc "advisory override exits 0 without --fail-on-advisory" 0 "$rc"
assert_contains "advisory section printed" "ADVISORY" "$out"
assert_contains "interfacebloat reported" "interfacebloat" "$out"
assert_contains "nestif reported" "nestif" "$out"

run_capture out rc env PATH="$CLEAN_PATH" "$KIT_ENGINE" audit \
	--dir "$MIX" --profile strict --kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK" \
	--rule-severity interfacebloat=advisory --rule-severity nestif=advisory --fail-on-advisory
assert_rc "advisory override exits 1 with --fail-on-advisory" 1 "$rc"

SEV_CFG="$WORK/kit-severity.yaml"
cat >"$SEV_CFG" <<'EOF'
version: 1
rules:
  interfacebloat: advisory
  nestif: audit
EOF
run_capture out rc env PATH="$CLEAN_PATH" "$KIT_ENGINE" audit \
	--dir "$MIX" --profile strict --kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK" \
	--severity-config "$SEV_CFG"
assert_rc "severity-config with version: 1 exits 0" 0 "$rc"
assert_contains "severity-config prints ADVISORY" "ADVISORY" "$out"
assert_contains "severity-config prints AUDIT" "AUDIT" "$out"

# =============================================================================
# 4. Paired compilable Go examples
# =============================================================================

t "paired Ousterhout Go examples exist, compile, pass vet/race and -tags=antipattern"
[ -f "$KIT_ROOT/examples/modeling/deep_modules.go" ] && ok || fail "missing examples/modeling/deep_modules.go"
[ -f "$KIT_ROOT/examples/antipatterns/shallow_modules.go" ] && ok || fail "missing examples/antipatterns/shallow_modules.go"
run_capture out rc env PATH="$CLEAN_PATH" sh -c "cd '$KIT_ROOT/examples' && go vet ./... && go test -race -count=1 ./... && go build -tags antipattern ./..."
assert_rc "examples vet+test-race+antipattern build" 0 "$rc"

# =============================================================================
# 5. Documentation sections & internal Markdown links
# =============================================================================

t "docs cover Ousterhout design principles, red flags, and rule catalog entries"
ARCH_DOC=$(cat "$KIT_ROOT/docs/architecture.md")
PHIL_DOC=$(cat "$KIT_ROOT/docs/philosophy.md")
WF_DOC=$(cat "$KIT_ROOT/docs/agent-workflow.md")
CAT_DOC=$(cat "$KIT_ROOT/docs/rule-catalog.md")
assert_contains "architecture.md links deep_modules.go" "deep_modules.go" "$ARCH_DOC"
assert_contains "architecture.md links shallow_modules.go" "shallow_modules.go" "$ARCH_DOC"
assert_contains "philosophy.md mentions deep modules" "deep module" "$PHIL_DOC"
assert_contains "agent-workflow.md has Ousterhout Design Red Flags" "Ousterhout Design Red Flags" "$WF_DOC"
assert_contains "rule-catalog.md lists interfacebloat" "interfacebloat" "$CAT_DOC"
assert_contains "rule-catalog.md lists nestif" "nestif" "$CAT_DOC"
assert_contains "rule-catalog.md lists gocognit" "gocognit" "$CAT_DOC"
assert_contains "rule-catalog.md mentions funlen rejected" "funlen" "$CAT_DOC"
assert_contains "rule-catalog.md mentions kit-severity.yaml" "kit-severity.yaml" "$CAT_DOC"
assert_contains "rule-catalog.md severity config example includes version: 1" "version: 1" "$(grep -A3 'kit-severity.yaml' "$KIT_ROOT/docs/rule-catalog.md" || true)"

t "internal relative Markdown links in changed docs resolve to existing paths"
ruby -e '
root = ARGV[0]
docs = %w[docs/architecture.md docs/philosophy.md docs/agent-workflow.md docs/rule-catalog.md examples/README.md]
missing = []
docs.each do |rel|
  path = File.join(root, rel)
  dir = File.dirname(path)
  File.read(path).scan(/\[[^\]]+\]\(([^)#]+)(?:#[^)]*)?\)/) do |m|
    target = m[0].strip
    next if target.empty? || target.match?(/^[a-z]+:\/\//) || target.start_with?("mailto:")
    full = File.expand_path(target, dir)
    missing << "#{rel} -> #{target}" unless File.exist?(full)
  end
end
raise "broken relative links:\n  " + missing.join("\n  ") unless missing.empty?
' "$KIT_ROOT" || fail "broken internal Markdown link"
ok

summary "m4-design-quality"
