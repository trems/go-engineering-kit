#!/bin/sh
# test_m5_telemetry.sh - M5 (v0.3.0) Ousterhout Phase 2 suite:
#   1. kit-engine audit --design-metrics (text/json/markdown), omitted when unset,
#      never alters exit code, fail-closed exit 2 without kit-engine
#   2. archcheck [ARCH005] passthrough: omitted=off, enabled:true defaults to
#      audit (exit 0 in kit-engine audit/check-architecture), --rule-severity
#      ARCH005=advisory + --fail-on-advisory -> exit 1, blocking -> exit 1
#   3. Shell fallback ARCH005 audit summary + YAML/docs sanity
#   4. Dogfood: --design-metrics on kit/ itself produces valid JSON/text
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

# Isolated script copy without bin/ so we can test shell fallback cleanly.
NOENG_KIT="$WORK/noeng-kit"
mkdir -p "$NOENG_KIT/scripts" "$NOENG_KIT/profiles"
cp "$KIT_ROOT/scripts/kit-check.sh" "$NOENG_KIT/scripts/"
cp -R "$KIT_ROOT/profiles/." "$NOENG_KIT/profiles/"

ISOBIN="$WORK/isobin"
mkdir -p "$ISOBIN"
for _b in go gofmt golangci-lint git ruby; do
	ln -s "$(command -v "$_b")" "$ISOBIN/$_b" || exit 1
done
ln -s "$ARCHCHECK" "$ISOBIN/archcheck"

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
OUT=$("$KIT_ENGINE" audit --dir "$REPO" --profile minimal --kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK" --archcheck-config "$REPO/archcheck-omitted.yaml" --format json 2>"$WORK/e1")
RC=$?
assert_eq "rc" "0" "$RC"
assert_not_contains "json" "design_metrics" "$OUT"

t "audit without --design-metrics omits Design Metrics in text"
OUT_TXT=$("$KIT_ENGINE" audit --dir "$REPO" --profile minimal --kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK" --archcheck-config "$REPO/archcheck-omitted.yaml" --format text 2>"$WORK/e1t")
RC=$?
assert_eq "rc" "0" "$RC"
assert_not_contains "text" "Design Metrics" "$OUT_TXT"

t "audit --design-metrics JSON structure and metrics"
OUT_JSON=$("$KIT_ENGINE" audit --dir "$REPO" --profile minimal --kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK" --archcheck-config "$REPO/archcheck-omitted.yaml" --design-metrics --format json 2>"$WORK/e2")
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
OUT_DM_TXT=$("$KIT_ENGINE" audit --dir "$REPO" --profile minimal --kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK" --archcheck-config "$REPO/archcheck-omitted.yaml" --design-metrics --format text 2>"$WORK/e2t")
RC=$?
assert_eq "rc" "0" "$RC"
assert_contains "section" "Design Metrics" "$OUT_DM_TXT"
assert_contains "pkg" "internal/core" "$OUT_DM_TXT"

t "audit --design-metrics markdown output"
OUT_DM_MD=$("$KIT_ENGINE" audit --dir "$REPO" --profile minimal --kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK" --archcheck-config "$REPO/archcheck-omitted.yaml" --design-metrics --format markdown 2>"$WORK/e2m")
RC=$?
assert_eq "rc" "0" "$RC"
assert_contains "heading" "## Design Metrics" "$OUT_DM_MD"

t "kit-check.sh audit --design-metrics forwards to kit-engine"
OUT_WRAP=$(sh "$KIT_ROOT/scripts/kit-check.sh" audit --dir "$REPO" --profile minimal --kit-root "$KIT_ROOT" --kit-engine-bin "$KIT_ENGINE" --archcheck-bin "$ARCHCHECK" --archcheck-config "$REPO/archcheck-omitted.yaml" --design-metrics --format text 2>"$WORK/e2w")
RC=$?
assert_eq "rc" "0" "$RC"
assert_contains "section" "Design Metrics" "$OUT_WRAP"

t "kit-check.sh audit --design-metrics without kit-engine fails closed (exit 2)"
PATH="$ISOBIN:/usr/bin:/bin" sh "$NOENG_KIT/scripts/kit-check.sh" audit --dir "$REPO" --profile minimal --design-metrics >"$WORK/e3out" 2>"$WORK/e3err"
RC=$?
assert_eq "rc" "2" "$RC"
assert_contains "stderr" "kit-engine" "$(cat "$WORK/e3err")"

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
"$KIT_ENGINE" audit --dir "$BADREPO" --profile minimal --kit-root "$KIT_ROOT" --design-metrics --format json >"$WORK/badout" 2>"$WORK/baderr"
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

t "kit-engine audit with default ARCH005 audit exits 0"
OUT_AUD=$("$KIT_ENGINE" audit --dir "$REPO" --profile minimal --kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK" --format text 2>"$WORK/a2")
RC=$?
assert_eq "rc" "0" "$RC"
assert_contains "section" "AUDIT (1):" "$OUT_AUD"
assert_contains "rule" '\[ARCH005\]' "$OUT_AUD"

t "kit-engine check-architecture with default ARCH005 audit exits 0"
OUT_CA=$("$KIT_ENGINE" check-architecture --dir "$REPO" --kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK" --format text 2>"$WORK/a3")
RC=$?
assert_eq "rc" "0" "$RC"
assert_contains "rule" '\[ARCH005\]' "$OUT_CA"

t "ARCH005=advisory without --fail-on-advisory exits 0"
OUT_ADV=$("$KIT_ENGINE" check-architecture --dir "$REPO" --kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK" --rule-severity ARCH005=advisory --format text 2>"$WORK/a4")
RC=$?
assert_eq "rc" "0" "$RC"
assert_contains "section" "ADVISORY (1):" "$OUT_ADV"

t "ARCH005=advisory with --fail-on-advisory exits 1"
"$KIT_ENGINE" check-architecture --dir "$REPO" --kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK" --rule-severity ARCH005=advisory --fail-on-advisory --format text >"$WORK/a5" 2>&1
RC=$?
assert_eq "rc" "1" "$RC"

t "ARCH005=blocking exits 1"
OUT_BLK=$("$KIT_ENGINE" check-architecture --dir "$REPO" --kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK" --rule-severity ARCH005=blocking --format text 2>"$WORK/a6")
RC=$?
assert_eq "rc" "1" "$RC"
assert_contains "section" "BLOCKING (1):" "$OUT_BLK"

t "shell fallback audit treats ARCH005 [audit] as exit 0 and summarizes count"
OUT_SH=$(PATH="$ISOBIN:/usr/bin:/bin" sh "$NOENG_KIT/scripts/kit-check.sh" audit --dir "$REPO" --profile minimal --archcheck-bin "$ARCHCHECK" 2>"$WORK/a7")
RC=$?
assert_eq "rc" "0" "$RC"
assert_contains "summary" "ARCH005: 1" "$OUT_SH"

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

# --- 4. Dogfood: --design-metrics on kit/ itself ----------------------------
t "dogfood audit --design-metrics on kit/ JSON"
DOG_JSON=$("$KIT_ENGINE" audit --dir "$KIT_ROOT/kit" --profile strict --kit-root "$KIT_ROOT" --design-metrics --format json 2>"$WORK/dogerr")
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

t "dogfood audit --design-metrics on kit/ text"
DOG_TXT=$("$KIT_ENGINE" audit --dir "$KIT_ROOT/kit" --profile strict --kit-root "$KIT_ROOT" --design-metrics --format text 2>"$WORK/dogerr2")
RC=$?
assert_eq "rc" "0" "$RC"
assert_contains "section" "Design Metrics" "$DOG_TXT"

summary "m5-telemetry"
