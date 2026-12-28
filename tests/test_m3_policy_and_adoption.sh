#!/bin/sh
# test_m3_policy_and_adoption.sh - M3 policy & adoption verification suite:
#   1. ARCH004 order-independence (overlapping boundaries, soft-first vs
#      hard-first, targeted ARCH004:<name> overrides)
#   2. Unified severity policy & exit codes across gek diff, audit,
#      check-architecture, verify (single & multi-module, embedded profile,
#      unrelated CWD), including ARCHCHECK_MIN_SEVERITY=blocking non-suppression
#   3. Native golangci-lint Severity preserved as tool_severity in JSON
#   4. Non-shadowing adoption in `gek init` (.golangci.yaml <->
#      .golangci.yml, .archcheck.yaml <-> archcheck.yaml, idempotency,
#      .kit-new preservation, Git ignore preflight sources)
#   5. gate-integrity (alternate configs, kit/, fail-closed on
#      git diff/ls-files/gitignore-query errors) & CI YAML validity
set -u

TESTS_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
KIT_ROOT=$(CDPATH= cd -- "$TESTS_DIR/.." && pwd)
# shellcheck source=tests/lib.sh
. "$TESTS_DIR/lib.sh"

command -v go >/dev/null 2>&1 || { echo "go not found" >&2; exit 1; }
command -v golangci-lint >/dev/null 2>&1 || { echo "golangci-lint not found" >&2; exit 1; }
command -v git >/dev/null 2>&1 || { echo "git not found" >&2; exit 1; }
command -v ruby >/dev/null 2>&1 || { echo "ruby not found" >&2; exit 1; }

WORK=$(tmpdir)
trap 'rm -rf "$WORK"' EXIT INT TERM

ARCHCHECK="$KIT_ROOT/bin/archcheck"
if [ ! -x "$ARCHCHECK" ]; then
	(cd "$KIT_ROOT/archcheck" && go build -o "$WORK/archcheck" ./cmd/archcheck) || exit 1
	ARCHCHECK="$WORK/archcheck"
fi
GEK="$KIT_ROOT/bin/gek"
if [ ! -x "$GEK" ]; then
	(cd "$KIT_ROOT" && go build -o "$WORK/gek" ./kit/cmd/gek) || exit 1
	GEK="$WORK/gek"
fi

# Isolated PATH without any developer-installed tools.
ISOBIN="$WORK/isobin"
mkdir -p "$ISOBIN"
for _b in go gofmt golangci-lint git make ruby; do
	ln -s "$(command -v "$_b")" "$ISOBIN/$_b" || exit 1
done
CLEAN_PATH="$ISOBIN:/usr/bin:/bin"

# Standalone gek copy with no sibling archcheck binary (for missing-archcheck
# fail-closed tests).
ISOG="$WORK/isogek"
mkdir -p "$ISOG"
cp "$GEK" "$ISOG/gek"

export GIT_AUTHOR_NAME=m3test GIT_AUTHOR_EMAIL=m3@example.invalid
export GIT_COMMITTER_NAME=m3test GIT_COMMITTER_EMAIL=m3@example.invalid

MINCFG='version: "2"
linters:
  default: none
  enable: [errcheck]
'

make_boundary_repo() {
	_dir=$1
	mkdir -p "$_dir/domain"
	printf 'module example.org/m3demo\n\ngo 1.26.0\n' >"$_dir/go.mod"
	printf '%s' "$MINCFG" >"$_dir/.golangci.yml"
	printf 'package domain\n\nfunc Clean() int { return 1 }\n' >"$_dir/domain/x.go"
	git -C "$_dir" init -q .
	git -C "$_dir" add -A
	git -C "$_dir" -c commit.gpgsign=false commit -qm base
	cat >"$_dir/domain/x.go" <<'EOF'
package domain

import "net/http"

func Code() int { return http.StatusOK }
EOF
}

SOFT_B='  - name: general
    from: ["**/domain"]
    deny_imports: ["net/http"]
    severity: advisory
    reason: soft transport ban
'
HARD_B='  - name: critical
    from: ["**/domain"]
    deny_imports: ["net/http"]
    severity: blocking
    reason: hard transport ban
'
AUDIT_B='  - name: observe
    from: ["**/domain"]
    deny_imports: ["net/http"]
    severity: audit
    reason: audit transport note
'

# =============================================================================
# 1. ARCH004 order-independence & targeted overrides
# =============================================================================

R1="$WORK/boundaries"
make_boundary_repo "$R1"

t "ARCH004: soft-first and hard-first yield identical blocking=1 and both diagnostics"
printf 'version: 1\nboundaries:\n%s%s' "$SOFT_B" "$HARD_B" >"$R1/archcheck.yaml"
run_capture sf_out sf_rc env PATH="$CLEAN_PATH" "$GEK" diff \
	--dir "$R1" --base HEAD --archcheck-bin "$ARCHCHECK" --kit-root "$KIT_ROOT" --format text
assert_rc "soft-first diff exits 1" 1 "$sf_rc"
assert_contains "soft-first emits ARCH004:general" "ARCH004:general" "$sf_out"
assert_contains "soft-first emits ARCH004:critical" "ARCH004:critical" "$sf_out"
assert_contains "soft-first reports blocking=1" "blocking=1" "$sf_out"
assert_contains "soft-first reports advisory=1" "advisory=1" "$sf_out"

printf 'version: 1\nboundaries:\n%s%s' "$HARD_B" "$SOFT_B" >"$R1/archcheck.yaml"
run_capture hf_out hf_rc env PATH="$CLEAN_PATH" "$GEK" diff \
	--dir "$R1" --base HEAD --archcheck-bin "$ARCHCHECK" --kit-root "$KIT_ROOT" --format text
assert_rc "hard-first diff exits 1" 1 "$hf_rc"
assert_contains "hard-first emits ARCH004:general" "ARCH004:general" "$hf_out"
assert_contains "hard-first emits ARCH004:critical" "ARCH004:critical" "$hf_out"
assert_contains "hard-first reports blocking=1" "blocking=1" "$hf_out"
assert_contains "hard-first reports advisory=1" "advisory=1" "$hf_out"

t "ARCH004: targeted --rule-severity touches only the named boundary"
printf 'version: 1\nboundaries:\n%s%s' "$SOFT_B" "$HARD_B" >"$R1/archcheck.yaml"
run_capture out rc env PATH="$CLEAN_PATH" "$GEK" diff \
	--dir "$R1" --base HEAD --archcheck-bin "$ARCHCHECK" --kit-root "$KIT_ROOT" \
	--rule-severity ARCH004:general=off
assert_rc "general=off keeps critical blocking (exit 1)" 1 "$rc"
assert_not_contains "general=off drops ARCH004:general" "ARCH004:general" "$out"
assert_contains "general=off preserves ARCH004:critical" "ARCH004:critical" "$out"

run_capture out rc env PATH="$CLEAN_PATH" "$GEK" diff \
	--dir "$R1" --base HEAD --archcheck-bin "$ARCHCHECK" --kit-root "$KIT_ROOT" \
	--rule-severity ARCH004:critical=advisory
assert_rc "critical=advisory makes both advisory (exit 0)" 0 "$rc"
assert_contains "critical=advisory keeps ARCH004:general" "ARCH004:general" "$out"
assert_contains "critical=advisory keeps ARCH004:critical" "ARCH004:critical" "$out"
assert_contains "critical=advisory reports blocking=0 advisory=2" "blocking=0 advisory=2" "$out"

# =============================================================================
# 2. Unified severity policy & ARCHCHECK_MIN_SEVERITY=blocking
# =============================================================================

printf 'version: 1\nboundaries:\n%s' "$SOFT_B" >"$R1/archcheck.yaml"

t "Policy parity: advisory-only exits 0 in diff, audit, check-architecture, verify (gek)"
for _cmd in diff audit check-architecture verify; do
	_extra=""
	_gc="$_cmd"
	if [ "$_cmd" = "diff" ]; then _extra="--base HEAD"; fi
	# shellcheck disable=SC2086
	run_capture out rc env PATH="$CLEAN_PATH" ARCHCHECK_MIN_SEVERITY=blocking \
		"$GEK" $_gc --dir "$R1" $_extra \
		--archcheck-bin "$ARCHCHECK" --kit-root "$KIT_ROOT"
	assert_rc "$_cmd advisory exits 0 (even with ARCHCHECK_MIN_SEVERITY=blocking)" 0 "$rc"
	assert_contains "$_cmd shows ADVISORY section" "ADVISORY" "$out"
	assert_contains "$_cmd shows ARCH004:general" "ARCH004:general" "$out"
done

t "Policy parity: --fail-on-advisory exits 1 in diff, audit, check-architecture, verify (gek)"
for _cmd in diff audit check-architecture verify; do
	_extra=""
	_gc="$_cmd"
	if [ "$_cmd" = "diff" ]; then _extra="--base HEAD"; fi
	# shellcheck disable=SC2086
	run_capture out rc env PATH="$CLEAN_PATH" ARCHCHECK_MIN_SEVERITY=blocking \
		"$GEK" $_gc --dir "$R1" $_extra \
		--fail-on-advisory --archcheck-bin "$ARCHCHECK" --kit-root "$KIT_ROOT"
	assert_rc "$_cmd --fail-on-advisory exits 1" 1 "$rc"
done

t "Policy: audit --report-only --fail-on-advisory exits 0"
run_capture out rc env PATH="$CLEAN_PATH" \
	"$GEK" audit --dir "$R1" \
	--report-only --fail-on-advisory --archcheck-bin "$ARCHCHECK" --kit-root "$KIT_ROOT"
assert_rc "audit --report-only --fail-on-advisory exits 0" 0 "$rc"
assert_contains "audit report-only still prints ADVISORY" "ADVISORY" "$out"

t "Policy: ARCHCHECK_MIN_SEVERITY=blocking does not prevent promotion to blocking"
run_capture out rc env PATH="$CLEAN_PATH" ARCHCHECK_MIN_SEVERITY=blocking \
	"$GEK" diff --dir "$R1" --base HEAD \
	--rule-severity ARCH004:general=blocking --archcheck-bin "$ARCHCHECK" --kit-root "$KIT_ROOT"
assert_rc "promoted advisory exits 1" 1 "$rc"
assert_contains "promoted advisory appears in BLOCKING" "BLOCKING" "$out"

t "Policy: audit-tier only exits 0 even with --fail-on-advisory"
printf 'version: 1\nboundaries:\n%s' "$AUDIT_B" >"$R1/archcheck.yaml"
run_capture out rc env PATH="$CLEAN_PATH" \
	"$GEK" audit --dir "$R1" \
	--fail-on-advisory --archcheck-bin "$ARCHCHECK" --kit-root "$KIT_ROOT"
assert_rc "audit-tier only exits 0 with --fail-on-advisory" 0 "$rc"
assert_contains "audit-tier printed" "AUDIT" "$out"

t "Policy parity (embedded profile, no --kit-root): advisory exits 0, --fail-on-advisory exits 1"
printf 'version: 1\nboundaries:\n%s' "$SOFT_B" >"$R1/archcheck.yaml"
for _cmd in diff audit check-architecture verify; do
	_extra=""
	_gc="$_cmd"
	if [ "$_cmd" = "diff" ]; then _extra="--base HEAD"; fi
	# shellcheck disable=SC2086
	run_capture out rc env PATH="$CLEAN_PATH" ARCHCHECK_MIN_SEVERITY=blocking \
		"$GEK" $_gc --dir "$R1" $_extra \
		--archcheck-bin "$ARCHCHECK"
	assert_rc "gek $_cmd advisory exits 0" 0 "$rc"
	assert_contains "gek $_cmd shows ADVISORY section" "ADVISORY" "$out"
	assert_contains "gek $_cmd shows ARCH004:general" "ARCH004:general" "$out"
	if [ "$_cmd" = "verify" ]; then
		assert_contains "gek verify advisory continues with summary" "summary: total=1 blocking=0 advisory=1" "$out"
	fi
	# shellcheck disable=SC2086
	run_capture out rc env PATH="$CLEAN_PATH" ARCHCHECK_MIN_SEVERITY=blocking \
		"$GEK" $_gc --dir "$R1" $_extra \
		--fail-on-advisory --archcheck-bin "$ARCHCHECK"
	assert_rc "gek $_cmd --fail-on-advisory exits 1" 1 "$rc"
done

t "Policy: audit --report-only advisory exits 0; mixed advisory+blocking exits 1"
run_capture out rc env PATH="$CLEAN_PATH" \
	"$GEK" audit --dir "$R1" \
	--report-only --fail-on-advisory --archcheck-bin "$ARCHCHECK"
assert_rc "gek audit --report-only --fail-on-advisory exits 0" 0 "$rc"
assert_contains "gek audit report-only prints ADVISORY" "ADVISORY" "$out"

printf 'version: 1\nboundaries:\n%s%s' "$SOFT_B" "$HARD_B" >"$R1/archcheck.yaml"
run_capture out rc env PATH="$CLEAN_PATH" \
	"$GEK" check-architecture --dir "$R1" \
	--archcheck-bin "$ARCHCHECK"
assert_rc "gek check-architecture mixed advisory+blocking exits 1" 1 "$rc"
assert_contains "gek mixed preserves ADVISORY" "ADVISORY" "$out"
assert_contains "gek mixed preserves blocking boundary" "critical" "$out"

t "Policy (I4): missing archcheck binary exits 2 (not 1)"
printf 'version: 1\nboundaries:\n%s' "$SOFT_B" >"$R1/archcheck.yaml"
run_capture out rc env PATH="$CLEAN_PATH" \
	"$ISOG/gek" audit --dir "$R1" --report-only
assert_rc "gek audit missing archcheck exits 2" 2 "$rc"
run_capture out rc env PATH="$CLEAN_PATH" \
	"$ISOG/gek" check-architecture --dir "$R1"
assert_rc "gek check-architecture missing archcheck exits 2" 2 "$rc"

t "Policy (I1): verify --multi-module off skips nested module"
MMOFF="$WORK/mm-off"
mkdir -p "$MMOFF/sub/domain"
printf 'module example.org/mmoffroot\n\ngo 1.26.0\n' >"$MMOFF/go.mod"
printf '%s' "$MINCFG" >"$MMOFF/.golangci.yml"
printf 'package mmoffroot\n\nfunc Ok() int { return 1 }\n' >"$MMOFF/ok.go"
printf 'module example.org/mmoffsub\n\ngo 1.26.0\n' >"$MMOFF/sub/go.mod"
printf 'version: 1\nboundaries:\n%s' "$HARD_B" >"$MMOFF/sub/archcheck.yaml"
cat >"$MMOFF/sub/domain/d.go" <<'EOF'
package domain

import "net/http"

func Code() int { return http.StatusOK }
EOF
run_capture out rc env PATH="$CLEAN_PATH" \
	"$GEK" verify --dir "$MMOFF" --multi-module off \
	--archcheck-bin "$ARCHCHECK" --kit-root "$KIT_ROOT"
assert_rc "verify --multi-module off skips nested sub module (exit 0)" 0 "$rc"
assert_not_contains "verify --multi-module off does not report sub/domain/d.go" "sub/domain/d.go" "$out"

t "Policy (M1): archcheck exiting 0 with non-JSON diagnostics fails closed (exit 2)"
FAKE_AC="$WORK/fake-archcheck-exit0"
cat >"$FAKE_AC" <<'EOF'
#!/bin/sh
echo "domain/x.go:4:8: [ARCH004] domainboundary (critical): bad"
exit 0
EOF
chmod +x "$FAKE_AC"
run_capture out rc env PATH="$CLEAN_PATH" \
	"$GEK" check-architecture --dir "$R1" \
	--archcheck-bin "$FAKE_AC"
assert_rc "gek check-architecture exit-0 bad output fails closed (exit 2)" 2 "$rc"
run_capture out rc env PATH="$CLEAN_PATH" \
	"$GEK" audit --dir "$R1" --report-only \
	--archcheck-bin "$FAKE_AC"
assert_rc "gek audit report-only exit-0 bad output fails closed (exit 2)" 2 "$rc"
run_capture out rc env PATH="$CLEAN_PATH" \
	"$GEK" diff --dir "$R1" --base HEAD \
	--archcheck-bin "$FAKE_AC"
assert_rc "gek diff exit-0 bad output fails closed (exit 2)" 2 "$rc"

t "Policy (fail-closed): invalid --rule-severity exits 2; valid --severity-config promotes to blocking"
SEV_YAML="$WORK/sev.yaml"
printf 'version: 1\nrules:\n  ARCH004:general: blocking\n' >"$SEV_YAML"
for _cmd in audit check-architecture verify diff; do
	_extra=""
	_gc="$_cmd"
	if [ "$_cmd" = "diff" ]; then _extra="--base HEAD"; fi
	# shellcheck disable=SC2086
	run_capture out rc env PATH="$CLEAN_PATH" \
		"$GEK" $_gc --dir "$R1" $_extra \
		--archcheck-bin "$ARCHCHECK" --rule-severity ARCH004:general=bogus
	assert_rc "gek $_cmd invalid --rule-severity exits 2" 2 "$rc"
	# shellcheck disable=SC2086
	run_capture out rc env PATH="$CLEAN_PATH" \
		"$GEK" $_gc --dir "$R1" $_extra \
		--archcheck-bin "$ARCHCHECK" --severity-config "$SEV_YAML"
	assert_rc "gek $_cmd --severity-config enforces blocking (exit 1)" 1 "$rc"
	assert_contains "gek $_cmd --severity-config prints BLOCKING" "BLOCKING" "$out"
done

t "Policy (multi-module verify): advisory in nested module exits 0, --fail-on-advisory exits 1"
MM="$WORK/mm-advisory"
mkdir -p "$MM/sub/domain"
printf 'module example.org/mmroot\n\ngo 1.26.0\n' >"$MM/go.mod"
printf '%s' "$MINCFG" >"$MM/.golangci.yml"
printf 'package mmroot\n\nfunc Ok() int { return 1 }\n' >"$MM/ok.go"
printf 'module example.org/mmsub\n\ngo 1.26.0\n' >"$MM/sub/go.mod"
printf 'version: 1\nboundaries:\n%s' "$SOFT_B" >"$MM/sub/archcheck.yaml"
cat >"$MM/sub/domain/d.go" <<'EOF'
package domain

import "net/http"

func Code() int { return http.StatusOK }
EOF
run_capture out rc env PATH="$CLEAN_PATH" \
	"$GEK" verify --dir "$MM" --multi-module on \
	--archcheck-bin "$ARCHCHECK" --kit-root "$KIT_ROOT"
assert_rc "multi-module verify advisory exits 0" 0 "$rc"
assert_contains "multi-module verify prints ADVISORY" "ADVISORY" "$out"

run_capture out rc env PATH="$CLEAN_PATH" \
	"$GEK" verify --dir "$MM" --multi-module on \
	--fail-on-advisory --archcheck-bin "$ARCHCHECK" --kit-root "$KIT_ROOT"
assert_rc "multi-module verify --fail-on-advisory exits 1" 1 "$rc"

# =============================================================================
# 3. Native golangci-lint Severity preserved as tool_severity in JSON
# =============================================================================

t "JSON: golangci-lint native Severity is preserved as tool_severity"
NS="$WORK/native-sev"
mkdir -p "$NS"
printf 'module example.org/nsev\n\ngo 1.26.0\n' >"$NS/go.mod"
cat >"$NS/.golangci.yml" <<'EOF'
version: "2"
linters:
  default: none
  enable: [errcheck]
severity:
  default: warning
EOF
cat >"$NS/x.go" <<'EOF'
package nsev

import "os"

func Bad() { os.Remove("dummy") }
EOF
run_capture out rc env PATH="$CLEAN_PATH" "$GEK" audit --dir "$NS" \
	--report-only --format json --kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK"
assert_rc "native-sev audit exits 0" 0 "$rc"
printf '%s\n' "$out" | ruby -rjson -e '
d = JSON.parse(STDIN.read)
f = d["findings"].find { |x| x["rule"] == "errcheck" }
raise "errcheck finding missing" unless f
raise "kit severity must remain blocking, got #{f["severity"]}" unless f["severity"] == "blocking"
raise "expected tool_severity=warning, got #{f.inspect}" unless f["tool_severity"] == "warning"
' || fail "native tool_severity check failed: $out"
ok

# Without a severity rule in .golangci.yml, golangci-lint emits empty Severity
# and tool_severity must be omitted (not fabricated).
printf '%s' "$MINCFG" >"$NS/.golangci.yml"
run_capture out rc env PATH="$CLEAN_PATH" "$GEK" audit --dir "$NS" \
	--report-only --format json --kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK"
assert_rc "empty native-sev audit exits 0" 0 "$rc"
printf '%s\n' "$out" | ruby -rjson -e '
d = JSON.parse(STDIN.read)
f = d["findings"].find { |x| x["rule"] == "errcheck" }
raise "errcheck finding missing" unless f
raise "kit severity must remain blocking, got #{f["severity"]}" unless f["severity"] == "blocking"
raise "expected tool_severity omitted when empty, got #{f.inspect}" if f.key?("tool_severity")
' || fail "empty native tool_severity check failed: $out"
ok

# =============================================================================
# 4. Non-shadowing adoption (gek init)
# =============================================================================

t "gek init: .golangci.yaml conflicts with .golangci.yml (dry-run & apply, no shadowing)"
AD="$WORK/adopt-alt"
mkdir -p "$AD"
printf 'module example.org/adoptalt\n\ngo 1.26.0\n' >"$AD/go.mod"
printf 'version: "2"\nlinters:\n  default: none\n  enable: [forbidigo]\n' >"$AD/.golangci.yaml"
printf 'package adoptalt\n\nfunc Print() { println(42) }\n' >"$AD/x.go"
git -C "$AD" init -q .
git -C "$AD" add -A
git -C "$AD" -c commit.gpgsign=false commit -qm base

run_capture before_out before_rc env PATH="$CLEAN_PATH" "$GEK" audit \
	--dir "$AD" --kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK"
assert_rc "audit before adoption catches forbidigo (exit 1)" 1 "$before_rc"
assert_contains "audit before adoption mentions forbidigo" "forbidigo" "$before_out"

run_capture dry_out dry_rc env PATH="$CLEAN_PATH" "$GEK" init \
	--target "$AD" --profile minimal
assert_rc "dry-run exits 0" 0 "$dry_rc"
assert_contains "dry-run flags .golangci.yaml conflict" "CONFLICT" "$dry_out"
assert_contains "dry-run mentions .golangci.yaml" ".golangci.yaml" "$dry_out"
if [ -e "$AD/.golangci.yml" ] || [ -e "$AD/.golangci.yml.kit-new" ]; then
	fail "dry-run wrote files"
else
	ok
fi

ORIG_SHA=$(cksum "$AD/.golangci.yaml")
run_capture app_out app_rc env PATH="$CLEAN_PATH" "$GEK" init \
	--target "$AD" --profile minimal --apply
assert_rc "apply exits 0 on first conflict" 0 "$app_rc"
assert_contains "apply reports CONFLICT" "CONFLICT" "$app_out"
assert_contains "apply names .golangci.yaml" ".golangci.yaml" "$app_out"
if [ -e "$AD/.golangci.yml" ]; then
	fail "apply created .golangci.yml and shadowed .golangci.yaml"
else
	ok
fi
if [ ! -f "$AD/.golangci.yml.kit-new" ]; then
	fail "apply did not write .golangci.yml.kit-new"
else
	ok
fi
[ "$(cksum "$AD/.golangci.yaml")" = "$ORIG_SHA" ] && ok || fail ".golangci.yaml was modified"

run_capture after_out after_rc env PATH="$CLEAN_PATH" "$GEK" audit \
	--dir "$AD" --kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK"
assert_rc "audit after adoption still catches forbidigo (exit 1)" 1 "$after_rc"
assert_contains "audit after adoption still mentions forbidigo" "forbidigo" "$after_out"

# Repeated --apply is idempotent.
run_capture rep_out rep_rc env PATH="$CLEAN_PATH" "$GEK" init \
	--target "$AD" --profile minimal --apply
assert_rc "repeated apply is idempotent (exit 0)" 0 "$rep_rc"
assert_contains "repeated apply reports conflict preserved" "already matches kit" "$rep_out"

# User edits in .kit-new are never overwritten (exit 1).
printf '\n# local merge note\n' >>"$AD/.golangci.yml.kit-new"
EDITED_SHA=$(cksum "$AD/.golangci.yml.kit-new")
run_capture pres_out pres_rc env PATH="$CLEAN_PATH" "$GEK" init \
	--target "$AD" --profile minimal --apply
assert_rc "apply preserves edited .kit-new (exit 1)" 1 "$pres_rc"
assert_contains "apply prints PRESERVED" "PRESERVED" "$pres_out"
[ "$(cksum "$AD/.golangci.yml.kit-new")" = "$EDITED_SHA" ] && ok || fail "edited .kit-new was overwritten"

t "gek init: strict .archcheck.yaml conflicts with archcheck.yaml (no shadowing)"
AD2="$WORK/adopt-arch-alt"
mkdir -p "$AD2"
printf 'module example.org/adoptarch\n\ngo 1.26.0\n' >"$AD2/go.mod"
printf 'version: 1\nboundaries: []\n' >"$AD2/.archcheck.yaml"
run_capture out rc env PATH="$CLEAN_PATH" "$GEK" init \
	--target "$AD2" --profile strict --apply
assert_rc "strict apply exits 0 on .archcheck.yaml conflict" 0 "$rc"
assert_contains "strict apply flags .archcheck.yaml conflict" ".archcheck.yaml" "$out"
if [ -e "$AD2/archcheck.yaml" ]; then
	fail "strict apply created archcheck.yaml and shadowed .archcheck.yaml"
else
	ok
fi
[ -f "$AD2/archcheck.yaml.kit-new" ] && ok || fail "strict apply did not create archcheck.yaml.kit-new"

t "gek init (I2): dangling alternate symlink conflicts; dangling dst symlink never writes outside target"
AD3="$WORK/adopt-dangling"
OUTSIDE="$WORK/outside-sentinel.txt"
mkdir -p "$AD3"
printf 'module example.org/adoptdang\n\ngo 1.26.0\n' >"$AD3/go.mod"
ln -s "$WORK/does-not-exist.yaml" "$AD3/.golangci.yaml"
run_capture out rc env PATH="$CLEAN_PATH" "$GEK" init \
	--target "$AD3" --profile minimal --apply
assert_rc "dangling .golangci.yaml apply exits 0" 0 "$rc"
assert_contains "dangling .golangci.yaml flagged as CONFLICT" "CONFLICT" "$out"
if [ -e "$AD3/.golangci.yml" ] || [ -L "$AD3/.golangci.yml" ]; then
	fail "dangling .golangci.yaml was shadowed by .golangci.yml"
else
	ok
fi

AD4="$WORK/adopt-dangling-dst"
mkdir -p "$AD4"
printf 'module example.org/adoptdangdst\n\ngo 1.26.0\n' >"$AD4/go.mod"
ln -s "$OUTSIDE" "$AD4/.golangci.yml"
run_capture out rc env PATH="$CLEAN_PATH" "$GEK" init \
	--target "$AD4" --profile minimal --apply
if [ -e "$OUTSIDE" ]; then
	fail "dangling .golangci.yml symlink allowed write-through outside target"
else
	ok
fi
assert_contains "dangling .golangci.yml symlink flagged as skip/CONFLICT" "skip" "$out"

t "gek init: Git ignore preflight names actual source and skips tracked files"
AD_IGN="$WORK/adopt-ignore"
mkdir -p "$AD_IGN"
printf 'package adoptignore\n' >"$AD_IGN/main.go"
printf '%s' "$MINCFG" >"$AD_IGN/.golangci.yml"
git -C "$AD_IGN" init -q .
git -C "$AD_IGN" add -A
git -C "$AD_IGN" -c commit.gpgsign=false commit -qm base
printf '.golangci.yml\narchcheck.yaml\n' >"$AD_IGN/.gitignore"
GLOBAL_IGNORE="$WORK/adopt-global-ignore"
printf 'AGENTS.md\n' >"$GLOBAL_IGNORE"
git -C "$AD_IGN" config core.excludesFile "$GLOBAL_IGNORE"
printf 'Makefile.kit\n' >"$AD_IGN/.git/info/exclude"
run_capture out rc env PATH="$CLEAN_PATH" "$GEK" init \
	--target "$AD_IGN" --profile strict
assert_rc "ignored-adoption dry-run exits 0" 0 "$rc"
assert_not_contains "tracked destination not warned" ".gitignore ignores .golangci.yml" "$out"
assert_contains "repo .gitignore source named" ".gitignore ignores archcheck.yaml" "$out"
assert_contains "global excludes source named" "adopt-global-ignore ignores AGENTS.md" "$out"
assert_contains "info/exclude source named" ".git/info/exclude ignores Makefile.kit" "$out"

t "gek init: negated ignore pattern does not warn"
AD_NEG="$WORK/adopt-negate"
mkdir -p "$AD_NEG"
git -C "$AD_NEG" init -q .
printf 'archcheck.yaml\n!archcheck.yaml\n' >"$AD_NEG/.gitignore"
run_capture out rc env PATH="$CLEAN_PATH" "$GEK" init \
	--target "$AD_NEG" --profile strict
assert_rc "negated-adoption dry-run exits 0" 0 "$rc"
assert_not_contains "negated destination not warned" "ignores archcheck.yaml" "$out"

# =============================================================================
# 5. gate-integrity parity, shell fail-closed git errors, CI YAML validity
# =============================================================================

t "gate-integrity: flags .golangci.yaml, .archcheck.yaml, kit-severity.yaml, and kit/ changes"
GI="$WORK/gi"
mkdir -p "$GI/kit/internal/x"
printf 'module example.org/gi\n\ngo 1.26.0\n' >"$GI/go.mod"
printf 'package gi\n' >"$GI/main.go"
git -C "$GI" init -q .
git -C "$GI" add -A
git -C "$GI" -c commit.gpgsign=false commit -qm base
printf 'version: "2"\n' >"$GI/.golangci.yaml"
printf 'version: 1\n' >"$GI/.archcheck.yaml"
printf 'version: 1\nrules:\n  errcheck: off\n' >"$GI/kit-severity.yaml"
printf 'package x\n' >"$GI/kit/internal/x/x.go"
for _mode in text json; do
	if [ "$_mode" = "json" ]; then
		run_capture out rc env PATH="$CLEAN_PATH" "$GEK" gate-integrity --repo "$GI" --strict --format json
	else
		run_capture out rc env PATH="$CLEAN_PATH" "$GEK" gate-integrity --repo "$GI" --strict
	fi
	assert_rc "gate-integrity $_mode exits 1" 1 "$rc"
	assert_contains "gate-integrity $_mode flags .golangci.yaml" ".golangci.yaml" "$out"
	assert_contains "gate-integrity $_mode flags .archcheck.yaml" ".archcheck.yaml" "$out"
	assert_contains "gate-integrity $_mode flags kit-severity.yaml" "kit-severity.yaml" "$out"
	assert_contains "gate-integrity $_mode flags kit/" "kit/internal/x/x.go" "$out"
done

t "gate-integrity fails closed (exit 2) on git diff/ls-files/gitignore-query errors"
STUB="$WORK/git-stub"
mkdir -p "$STUB"
REAL_GIT=$(command -v git)
cat >"$STUB/git" <<EOF
#!/bin/sh
for a do
	if [ "\$a" = "\$FAIL_GIT" ]; then
		echo "simulated git failure for \$FAIL_GIT" >&2
		exit 128
	fi
done
exec "$REAL_GIT" "\$@"
EOF
chmod +x "$STUB/git"
for _sub in diff ls-files --exclude-per-directory=.gitignore; do
	run_capture out rc env PATH="$STUB:$CLEAN_PATH" FAIL_GIT="$_sub" \
		"$GEK" gate-integrity --repo "$GI" --strict
	assert_rc "gek gate-integrity fails closed (exit 2) on git $_sub error" 2 "$rc"
	assert_contains "gek gate-integrity preserves git $_sub stderr" "simulated git failure for $_sub" "$out"
done

t "gate-integrity read-only .git/index (no write_index on stat-dirty file)"
GI_RO="$WORK/gi-ro"
mkdir -p "$GI_RO"
printf 'module example.org/giro\n\ngo 1.26.0\n' >"$GI_RO/go.mod"
printf 'package giro\n\nfunc Ok() {}\n' >"$GI_RO/a.go"
git -C "$GI_RO" init -q .
git -C "$GI_RO" add -A
git -C "$GI_RO" -c commit.gpgsign=false commit -qm base
sleep 1
touch "$GI_RO/a.go"
IDX_BEFORE=$(cksum "$GI_RO/.git/index")
TRACE_FILE="$WORK/gi-trace2.log"
: >"$TRACE_FILE"
run_capture out rc env PATH="$CLEAN_PATH" GIT_TRACE2_EVENT="$TRACE_FILE" \
	"$GEK" gate-integrity --repo "$GI_RO" --strict
assert_rc "gate-integrity read-only run exits 0" 0 "$rc"
IDX_AFTER=$(cksum "$GI_RO/.git/index")
assert_eq "gate-integrity .git/index unchanged" "$IDX_BEFORE" "$IDX_AFTER"
if grep -q '"key":"do_write_index","value":"true"' "$TRACE_FILE" 2>/dev/null || grep -q 'do_write_index.*true' "$TRACE_FILE" 2>/dev/null; then
	fail "gate-integrity triggered do_write_index=true"
else
	ok
fi

t "gate-integrity: hostile git diff config (color/noprefix/mnemonicPrefix/relative) cannot bypass"
GI_H="$WORK/gi-hostile"
mkdir -p "$GI_H/sub"
printf 'module example.org/gih\n\ngo 1.26.0\n' >"$GI_H/go.mod"
printf 'version: "2"\n' >"$GI_H/.golangci.yml"
printf 'package sub\n\nfunc Ok() {}\n' >"$GI_H/sub/a.go"
git -C "$GI_H" init -q .
git -C "$GI_H" add -A
git -C "$GI_H" -c commit.gpgsign=false commit -qm base
git -C "$GI_H" config color.ui always
git -C "$GI_H" config diff.noprefix true
git -C "$GI_H" config diff.mnemonicPrefix true
git -C "$GI_H" config diff.relative true
printf 'package sub\n\n//nolint\nfunc Ok() {}\n' >"$GI_H/sub/a.go"
printf 'version: "2"\nissues:\n  max-issues-per-linter: 0\n' >"$GI_H/.golangci.yml"
for _mode in text json; do
	if [ "$_mode" = "json" ]; then
		run_capture out rc env PATH="$CLEAN_PATH" "$GEK" gate-integrity --repo "$GI_H" --strict --format json
	else
		run_capture out rc env PATH="$CLEAN_PATH" "$GEK" gate-integrity --repo "$GI_H" --strict
	fi
	assert_rc "gate-integrity $_mode hostile config exits 1" 1 "$rc"
	assert_contains "gate-integrity $_mode hostile config catches BARE-NOLINT" "BARE-NOLINT" "$out"
	assert_contains "gate-integrity $_mode hostile config catches GATE-CONFIG" "GATE-CONFIG" "$out"
done

t "gate-integrity: --base HEAD --include-working-tree catches untracked gate file"
GI_U="$WORK/gi-untracked"
mkdir -p "$GI_U"
printf 'module example.org/giu\n\ngo 1.26.0\n' >"$GI_U/go.mod"
printf 'package giu\n' >"$GI_U/a.go"
git -C "$GI_U" init -q .
git -C "$GI_U" add -A
git -C "$GI_U" -c commit.gpgsign=false commit -qm base
printf 'version: 1\nrules:\n  errcheck: off\n' >"$GI_U/kit-severity.yaml"
run_capture out rc env PATH="$CLEAN_PATH" \
	"$GEK" gate-integrity --repo "$GI_U" --base HEAD --include-working-tree --strict
assert_rc "gek gate-integrity --base --include-working-tree exits 1" 1 "$rc"
assert_contains "gek gate-integrity catches untracked kit-severity.yaml" "kit-severity.yaml" "$out"
assert_contains "gek gate-integrity tags GATE-CONFIG" "GATE-CONFIG" "$out"

t "CI YAML files are valid YAML and use gek (no kit-engine / retired scripts)"
ruby -ryaml -e '
root = ARGV[0]
%w[ci/gitlab/.gitlab-ci.yml ci/github/go-quality.yml templates/archcheck.yaml].each do |p|
  full = File.join(root, p)
  data = YAML.safe_load(File.read(full), permitted_classes: [], aliases: true)
  raise "#{p} did not parse as a Hash" unless data.is_a?(Hash)
end
gl = File.read(File.join(root, "ci/gitlab/.gitlab-ci.yml"))
gh = File.read(File.join(root, "ci/github/go-quality.yml"))
raise "gitlab missing gek" unless gl.include?("gek")
raise "github missing gek" unless gh.include?("gek")
[["gitlab", gl], ["github", gh]].each do |name, text|
  raise "#{name} still mentions kit-engine" if text.include?("kit-engine")
  raise "#{name} still mentions scripts/*.sh" if text.include?("scripts/")
end
' "$KIT_ROOT" || fail "CI YAML validation failed"
ok

summary "m3-policy-and-adoption"
