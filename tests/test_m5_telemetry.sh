#!/bin/sh
# test_m5_telemetry.sh - M5 (v0.3.0) Ousterhout Phase 2 suite:
#   1. gek audit --design-metrics (text/json/markdown), omitted when unset,
#      never alters exit code, fail-closed exit 2 without golangci-lint
#   2. archcheck [ARCH005] passthrough: omitted=off, enabled:true defaults to
#      audit (exit 0 in gek audit/check-architecture), --rule-severity
#      ARCH005=advisory + --fail-on-advisory -> exit 1, blocking -> exit 1
#   3. ARCH005 audit summary + YAML/docs sanity
#   4. Dogfood: --design-metrics on the root module produces valid JSON/text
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

GEK="$KIT_ROOT/bin/gek"
if [ ! -x "$GEK" ]; then
	(cd "$KIT_ROOT" && go build -o "$WORK/gek" ./kit/cmd/gek) || exit 1
	GEK="$WORK/gek"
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
ln -s "$ARCHCHECK" "$ISOBIN/archcheck"

# Isolated PATH without golangci-lint for fail-closed tests.
NOGOLINT="$WORK/nogolint"
mkdir -p "$NOGOLINT"
for _b in go gofmt git ruby; do
	ln -s "$(command -v "$_b")" "$NOGOLINT/$_b" || exit 1
done

# --- Fixture repo -----------------------------------------------------------
REPO="$WORK/repo"
mkdir -p "$REPO/internal/core" "$REPO/internal/svc"
cat >"$REPO/go.mod" <<'EOF'
module example.com/m5demo

go 1.26.0
EOF

cat >"$REPO/internal/core/core.go" <<'EOF'
// Package core contains a clean deep type.
package core

// Engine processes requests.
type Engine struct{}

// Run executes the request.
func (Engine) Run(input string) string {
	return "ok:" + input
}
EOF

cat >"$REPO/internal/svc/svc.go" <<'EOF'
// Package svc contains a shallow pass-through wrapper.
package svc

import "example.com/m5demo/internal/core"

// Service wraps Engine without adding decisions.
type Service struct {
	engine core.Engine
}

// Run forwards verbatim to Engine.Run.
func (s Service) Run(input string) string {
	return s.engine.Run(input)
}
EOF

# Config without passthrough (must keep ARCH005 off).
cat >"$REPO/archcheck-omitted.yaml" <<'EOF'
version: 1
exclude_generated: true
protected_packages:
  - "**/domain"
EOF

# Config with passthrough enabled and no explicit severity (defaults to audit).
cat >"$REPO/archcheck.yaml" <<'EOF'
version: 1
exclude_generated: true
protected_packages:
  - "**/domain"
passthrough:
  enabled: true
EOF

# --- 1. --design-metrics omitted by default, present when enabled -----------
t "audit without --design-metrics omits design_metrics in JSON"
OUT=$("$GEK" audit --dir "$REPO" --profile minimal --kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK" --archcheck-config "$REPO/archcheck-omitted.yaml" --format json 2>"$WORK/e1")
RC=$?
assert_eq "rc" "0" "$RC"
assert_not_contains "json" "design_metrics" "$OUT"

t "audit without --design-metrics omits Design Metrics in text"
OUT_TXT=$("$GEK" audit --dir "$REPO" --profile minimal --kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK" --archcheck-config "$REPO/archcheck-omitted.yaml" --format text 2>"$WORK/e1t")
RC=$?
assert_eq "rc" "0" "$RC"
assert_not_contains "text" "Design Metrics" "$OUT_TXT"

t "audit --design-metrics JSON structure and metrics"
OUT_JSON=$("$GEK" audit --dir "$REPO" --profile minimal --kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK" --archcheck-config "$REPO/archcheck-omitted.yaml" --design-metrics --format json 2>"$WORK/e2")
RC=$?
assert_eq "rc" "0" "$RC"
if ruby -rjson -e '
	d = JSON.parse(STDIN.read)
	dm = d.fetch("design_metrics")
	pkgs = dm.fetch("packages")
	fns = dm.fetch("top_functions")
	raise "expected 2 packages, got #{pkgs.size}" unless pkgs.size == 2
	core = pkgs.find { |p| p["package"] == "internal/core" }
	svc = pkgs.find { |p| p["package"] == "internal/svc" }
	raise "missing core/svc" unless core && svc
	raise "core fan-in expected 1, got #{core["internal_fan_in"]}" unless core["internal_fan_in"] == 1
	raise "svc fan-out expected 1, got #{svc["internal_fan_out"]}" unless svc["internal_fan_out"] == 1
	raise "expected non-empty top_functions" if fns.empty?
' <<EOF
$OUT_JSON
EOF
then
	ok
else
	fail "JSON validation failed: $OUT_JSON"
fi

t "audit --design-metrics text output"
OUT_DM_TXT=$("$GEK" audit --dir "$REPO" --profile minimal --kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK" --archcheck-config "$REPO/archcheck-omitted.yaml" --design-metrics --format text 2>"$WORK/e2t")
RC=$?
assert_eq "rc" "0" "$RC"
assert_contains "section" "Design Metrics" "$OUT_DM_TXT"
assert_contains "pkg" "internal/core" "$OUT_DM_TXT"

t "audit --design-metrics markdown output"
OUT_DM_MD=$("$GEK" audit --dir "$REPO" --profile minimal --kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK" --archcheck-config "$REPO/archcheck-omitted.yaml" --design-metrics --format markdown 2>"$WORK/e2m")
RC=$?
assert_eq "rc" "0" "$RC"
assert_contains "heading" "## Design Metrics" "$OUT_DM_MD"

t "gek audit --design-metrics works from an unrelated CWD with embedded profile (no kit-root)"
UCWD="$WORK/ucwd"
mkdir -p "$UCWD"
OUT_WRAP=$(cd "$UCWD" && "$GEK" audit --dir "$REPO" --profile minimal --archcheck-bin "$ARCHCHECK" --archcheck-config "$REPO/archcheck-omitted.yaml" --design-metrics --format text 2>"$WORK/e2w")
RC=$?
assert_eq "rc" "0" "$RC"
assert_contains "section" "Design Metrics" "$OUT_WRAP"

t "gek audit --design-metrics fails closed (exit 2) when golangci-lint is missing from PATH"
PATH="$NOGOLINT:/usr/bin:/bin" "$GEK" audit --dir "$REPO" --profile minimal --archcheck-bin "$ARCHCHECK" --archcheck-config "$REPO/archcheck-omitted.yaml" --design-metrics >"$WORK/e3out" 2>"$WORK/e3err"
RC=$?
assert_eq "rc" "2" "$RC"
assert_contains "stderr" "golangci-lint" "$(cat "$WORK/e3err")"

t "audit --design-metrics never masks blocking finding"
BADREPO="$WORK/badrepo"
mkdir -p "$BADREPO"
cat >"$BADREPO/go.mod" <<'EOF'
module example.com/m5bad

go 1.26.0
EOF
cat >"$BADREPO/bad.go" <<'EOF'
package m5bad

import "os"

func f() {
	os.Remove("nonexistent")
}
EOF
"$GEK" audit --dir "$BADREPO" --profile minimal --kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK" --design-metrics --format json >"$WORK/badout" 2>"$WORK/baderr"
RC=$?
assert_eq "rc" "1" "$RC"
assert_contains "json" "design_metrics" "$(cat "$WORK/badout")"

# --- 2. [ARCH005] passthrough severity matrix -------------------------------
t "standalone archcheck with omitted passthrough exits 0"
(cd "$REPO" && "$ARCHCHECK" -config "$REPO/archcheck-omitted.yaml" ./...) >"$WORK/a0" 2>&1
RC=$?
assert_eq "rc" "0" "$RC"

t "standalone archcheck with passthrough enabled defaults to [audit] (exit 3)"
(cd "$REPO" && "$ARCHCHECK" -config "$REPO/archcheck.yaml" ./...) >"$WORK/a1" 2>&1
RC=$?
assert_eq "rc" "3" "$RC"
assert_contains "diag" '\[ARCH005\] \[audit\] passthrough:' "$(cat "$WORK/a1")"

t "gek audit with default ARCH005 audit exits 0"
OUT_AUD=$("$GEK" audit --dir "$REPO" --profile minimal --kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK" --format text 2>"$WORK/a2")
RC=$?
assert_eq "rc" "0" "$RC"
assert_contains "section" "AUDIT (1):" "$OUT_AUD"
assert_contains "rule" '\[ARCH005\]' "$OUT_AUD"

t "gek check-architecture with default ARCH005 audit exits 0"
OUT_CA=$("$GEK" check-architecture --dir "$REPO" --kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK" --format text 2>"$WORK/a3")
RC=$?
assert_eq "rc" "0" "$RC"
assert_contains "rule" '\[ARCH005\]' "$OUT_CA"

t "ARCH005=advisory without --fail-on-advisory exits 0"
OUT_ADV=$("$GEK" check-architecture --dir "$REPO" --kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK" --rule-severity ARCH005=advisory --format text 2>"$WORK/a4")
RC=$?
assert_eq "rc" "0" "$RC"
assert_contains "section" "ADVISORY (1):" "$OUT_ADV"

t "ARCH005=advisory with --fail-on-advisory exits 1"
"$GEK" check-architecture --dir "$REPO" --kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK" --rule-severity ARCH005=advisory --fail-on-advisory --format text >"$WORK/a5" 2>&1
RC=$?
assert_eq "rc" "1" "$RC"

t "ARCH005=blocking exits 1"
OUT_BLK=$("$GEK" check-architecture --dir "$REPO" --kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK" --rule-severity ARCH005=blocking --format text 2>"$WORK/a6")
RC=$?
assert_eq "rc" "1" "$RC"
assert_contains "section" "BLOCKING (1):" "$OUT_BLK"

t "gek audit treats ARCH005 [audit] as exit 0 and renders the AUDIT section"
OUT_SH=$("$GEK" audit --dir "$REPO" --profile minimal --archcheck-bin "$ARCHCHECK" --format text 2>"$WORK/a7")
RC=$?
assert_eq "rc" "0" "$RC"
assert_contains "summary" "AUDIT (1):" "$OUT_SH"
assert_contains "rule" '\[ARCH005\]' "$OUT_SH"

# --- 3. Templates & docs sanity ---------------------------------------------
t "templates/archcheck.yaml is valid YAML and documents passthrough"
if ruby -ryaml -e 'YAML.load_file(ARGV[0])' "$KIT_ROOT/templates/archcheck.yaml"; then
	ok
else
	fail "templates/archcheck.yaml invalid YAML"
fi
assert_contains "passthrough" "passthrough:" "$(cat "$KIT_ROOT/templates/archcheck.yaml")"
assert_contains "catalog ARCH005" "ARCH005" "$(cat "$KIT_ROOT/docs/rule-catalog.md")"
assert_contains "catalog flag" "--design-metrics" "$(cat "$KIT_ROOT/docs/rule-catalog.md")"
assert_contains "catalog explain" "--explain-metrics" "$(cat "$KIT_ROOT/docs/rule-catalog.md")"
assert_contains "workflow checklist" "--design-metrics" "$(cat "$KIT_ROOT/docs/agent-workflow.md")"

# --- 3b. M5.5: --explain-metrics (empty dir, no go.mod/git) + fail-closed ---
EMPTY_DIR="$WORK/empty"
mkdir -p "$EMPTY_DIR"
t "--explain-metrics works in empty directory (text/json/markdown, invalid=2)"
EXP_TXT=$(cd "$EMPTY_DIR" && "$GEK" audit --explain-metrics 2>"$WORK/exp1")
RC=$?
assert_eq "text rc" "0" "$RC"
assert_contains "depth_ratio" "depth_ratio" "$EXP_TXT"
assert_contains "shallow-api" "shallow-api" "$EXP_TXT"

EXP_JSON=$(cd "$EMPTY_DIR" && "$GEK" diff --explain-metrics --format json 2>"$WORK/exp2")
RC=$?
assert_eq "json rc" "0" "$RC"
if ruby -rjson -e 'd=JSON.parse(STDIN.read); raise "missing keys" unless d["metrics"] && d["signals"] && d["delta_cues"]' <<EOF
$EXP_JSON
EOF
then
	ok
else
	fail "explain json validation failed: $EXP_JSON"
fi

EXP_MD=$(cd "$EMPTY_DIR" && "$GEK" audit --explain-metrics --format markdown 2>"$WORK/exp3")
RC=$?
assert_eq "md rc" "0" "$RC"
assert_contains "md heading" "# " "$EXP_MD"

(cd "$EMPTY_DIR" && "$GEK" audit --explain-metrics --format yaml) >"$WORK/exp4" 2>&1
RC=$?
assert_eq "invalid format rc" "2" "$RC"

t "gek audit/diff --explain-metrics work from an unrelated CWD and need no external tools"
OUT_EW=$(cd "$EMPTY_DIR" && "$GEK" audit --explain-metrics 2>"$WORK/ew1")
RC=$?
assert_eq "audit explain rc" "0" "$RC"
assert_contains "audit explain" "depth_ratio" "$OUT_EW"

OUT_EW2=$(cd "$EMPTY_DIR" && "$GEK" diff --explain-metrics 2>"$WORK/ew2")
RC=$?
assert_eq "diff explain rc" "0" "$RC"
assert_contains "diff explain" "shallow-api" "$OUT_EW2"

PATH="$NOGOLINT:/usr/bin:/bin" "$GEK" audit --dir "$EMPTY_DIR" --explain-metrics >"$WORK/ew3" 2>&1
RC=$?
assert_eq "audit explain works without golangci-lint rc" "0" "$RC"

PATH="$NOGOLINT:/usr/bin:/bin" "$GEK" diff --dir "$EMPTY_DIR" --explain-metrics >"$WORK/ew4" 2>&1
RC=$?
assert_eq "diff explain works without golangci-lint rc" "0" "$RC"

# diff --design-metrics on a real change fails closed (exit 2) when the linter is missing.
NOGIT="$WORK/nogit-diff"
mkdir -p "$NOGIT"
printf 'module example.com/m5nogit\n\ngo 1.26.0\n' >"$NOGIT/go.mod"
printf 'package m5nogit\n\nfunc Ok() {}\n' >"$NOGIT/x.go"
(cd "$NOGIT" && git init -q . && git add -A && git -c user.email=t@t -c user.name=t commit -qm init) || exit 1
printf '\n// changed\n' >>"$NOGIT/x.go"
PATH="$NOGOLINT:/usr/bin:/bin" "$GEK" diff --dir "$NOGIT" --base HEAD --profile minimal --design-metrics >"$WORK/ew5" 2>&1
RC=$?
assert_eq "diff --design-metrics missing golangci-lint rc" "2" "$RC"

# --- 3c. M5.5: gek diff --design-metrics PR delta + Trace2 read-only ---
DREPO="$WORK/drepo"
mkdir -p "$DREPO/internal/dep" "$DREPO/internal/core" "$DREPO/internal/gone"
cat >"$DREPO/go.mod" <<'EOF'
module example.com/m55delta

go 1.26.0
EOF
cat >"$DREPO/internal/dep/dep.go" <<'EOF'
package dep

func D() int { return 1 }
EOF
cat >"$DREPO/internal/core/core.go" <<'EOF'
package core

func Run() int {
	a := 1
	b := 2
	c := 3
	d := 4
	e := 5
	return a + b + c + d + e
}

type Reader interface {
	Read()
}
EOF
cat >"$DREPO/internal/gone/gone.go" <<'EOF'
package gone

func Bye() {}
EOF
(
	cd "$DREPO" &&
	git init -q -b main &&
	git config user.email test@example.com &&
	git config user.name Test &&
	git add . &&
	git commit -q -m base
) || { fail "failed to init drepo"; summary "m5-telemetry"; }

# Touch mtime on tracked dep file so any index refresh would mutate .git/index.
touch "$DREPO/internal/dep/dep.go"
cat >"$DREPO/internal/core/core.go" <<'EOF'
package core

import "example.com/m55delta/internal/dep"

func Run() int    { return dep.D() }
func Extra1() int { return 1 }
func Extra2() int { return 2 }

type Reader interface {
	Read()
	Write()
}
EOF
mkdir -p "$DREPO/internal/fresh"
cat >"$DREPO/internal/fresh/fresh.go" <<'EOF'
package fresh

func New() int { return 1 }
EOF
rm -rf "$DREPO/internal/gone"

t "gek diff without --design-metrics omits design_metrics_delta"
CC_PLAIN=$("$GEK" diff --dir "$DREPO" --base HEAD --profile minimal --kit-root "$KIT_ROOT" --format json 2>"$WORK/cc0")
RC=$?
assert_eq "plain rc" "0" "$RC"
assert_not_contains "omitted delta" "design_metrics_delta" "$CC_PLAIN"

t "gek diff --design-metrics PR delta + Trace2 read-only .git/index"
IDX_BEFORE=$(shasum -a 256 "$DREPO/.git/index" | awk '{print $1}')
TRACE="$WORK/trace2.jsonl"
CC_JSON=$(GIT_TRACE2_EVENT="$TRACE" "$GEK" diff --dir "$DREPO" --base HEAD --profile minimal --kit-root "$KIT_ROOT" --design-metrics --format json 2>"$WORK/cc1")
RC=$?
assert_eq "delta rc" "0" "$RC"
IDX_AFTER=$(shasum -a 256 "$DREPO/.git/index" | awk '{print $1}')
assert_eq "index sha256 unchanged" "$IDX_BEFORE" "$IDX_AFTER"
if [ -f "$TRACE" ] && grep -q 'do_write_index.*true' "$TRACE"; then
	fail "git wrote .git/index during gek diff --design-metrics"
else
	ok
fi
if ruby -rjson -e '
	d = JSON.parse(STDIN.read)
	dm = d.fetch("design_metrics_delta")
	pkgs = dm.fetch("packages")
	by = pkgs.each_with_object({}) { |p, h| h[p["package"]] = p }
	core = by.fetch("internal/core")
	raise "core status" unless core["status"] == "modified"
	raise "core depth delta" unless core["delta"]["depth_ratio"] < 0
	raise "core fan_out delta" unless core["delta"]["internal_fan_out"] == 1
	raise "core max_iface delta" unless core["delta"]["max_interface_methods"] == 1
	raise "core regressions" unless core.fetch("regressions", []).size >= 3
	raise "fresh missing" unless by["internal/fresh"] && by["internal/fresh"]["status"] == "added"
	raise "gone missing" unless by["internal/gone"] && by["internal/gone"]["status"] == "deleted"
	raise "untouched dep leaked" if by["internal/dep"]
' <<EOF
$CC_JSON
EOF
then
	ok
else
	fail "PR delta JSON validation failed: $CC_JSON"
fi

CC_TXT=$("$GEK" diff --dir "$DREPO" --base HEAD --profile minimal --kit-root "$KIT_ROOT" --design-metrics --format text 2>"$WORK/cc2")
RC=$?
assert_eq "delta text rc" "0" "$RC"
assert_contains "delta text heading" "Design Metrics Delta" "$CC_TXT"
assert_contains "delta text hint" "--explain-metrics" "$CC_TXT"

# --- 4. Dogfood: --design-metrics on kit/ itself ----------------------------
t "dogfood audit --design-metrics on root module JSON (kit/cmd + kit/internal)"
DOG_JSON=$("$GEK" audit --dir "$KIT_ROOT" --profile strict --multi-module off --kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK" --design-metrics --format json 2>"$WORK/dogerr")
RC=$?
assert_eq "rc" "0" "$RC"
if ruby -rjson -e '
	d = JSON.parse(STDIN.read)
	dm = d.fetch("design_metrics")
	raise "no packages" if dm.fetch("packages").empty?
	raise "top_functions len > 5" if dm.fetch("top_functions").size > 5
	raise "no top_functions" if dm.fetch("top_functions").empty?
' <<EOF
$DOG_JSON
EOF
then
	ok
else
	fail "dogfood kit/ JSON validation failed"
fi

t "dogfood audit --design-metrics on root module text"
DOG_TXT=$("$GEK" audit --dir "$KIT_ROOT" --profile strict --multi-module off --kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK" --design-metrics --format text 2>"$WORK/dogerr2")
RC=$?
assert_eq "rc" "0" "$RC"
assert_contains "section" "Design Metrics" "$DOG_TXT"

summary "m5-telemetry"
