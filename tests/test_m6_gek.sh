#!/bin/sh
# test_m6_gek.sh - M6 release checks for the unified `gek` CLI plus the
# generic mixed-tree pilot scenario. Everything runs against binaries built
# into a unique scratch bin dir on PATH: no kit checkout at the call sites,
# no scripts/*.sh wrappers, no fixed /tmp paths.
set -u

TESTS_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
KIT_ROOT=$(CDPATH= cd -- "$TESTS_DIR/.." && pwd)
# shellcheck source=tests/lib.sh
. "$TESTS_DIR/lib.sh"

# Fail closed: the M6 checks drive the real toolchain.
command -v go >/dev/null 2>&1 || { echo "go not found in PATH" >&2; exit 2; }
command -v golangci-lint >/dev/null 2>&1 || { echo "golangci-lint not found in PATH" >&2; exit 2; }

WORK=$(mktemp -d "${TMPDIR:-/tmp}/kit-m6.XXXXXX")
trap 'rm -rf "$WORK"' EXIT INT TERM

TMPBIN="$WORK/bin"
mkdir -p "$TMPBIN"
# Physical path: doctor/archcheck print symlink-resolved locations, and TMPDIR
# may contain symlinks (e.g. /var/folders -> /private/var/folders).
TMPBIN=$(cd "$TMPBIN" && pwd -P)
WORK=$(dirname "$TMPBIN")
# Children spawned via sh -c (JSON redirection, decoy CWD) need these.
export WORK

# --- offline warm-cache build -------------------------------------------------

t "offline warm-cache build: CGO_ENABLED=0 GOPROXY=off go build ./kit/cmd/gek"
run_capture out rc env -C "$KIT_ROOT" CGO_ENABLED=0 GOPROXY=off go build -o "$TMPBIN/gek" ./kit/cmd/gek
assert_rc "offline gek build from warm cache" 0 "$rc"

t "offline warm-cache build: CGO_ENABLED=0 GOPROXY=off go build archcheck"
run_capture out rc env -C "$KIT_ROOT/archcheck" CGO_ENABLED=0 GOPROXY=off go build -o "$TMPBIN/archcheck" ./cmd/archcheck
assert_rc "offline archcheck build from warm cache" 0 "$rc"

PATH="$TMPBIN:$PATH"
export PATH

t "standalone: gek on PATH resolves to the scratch bin dir"
run_capture out rc command -v gek
assert_rc "gek found on PATH" 0 "$rc"
assert_eq "gek resolves to $TMPBIN/gek" "$TMPBIN/gek" "$out"

# --- fixture helpers ----------------------------------------------------------

# write_clean_module <dir>: tiny module that passes the full gate.
write_clean_module() {
	_d=$1
	mkdir -p "$_d"
	printf 'module example.com/m6mod\n\ngo 1.26.0\n' >"$_d/go.mod"
	cat >"$_d/main.go" <<'EOF'
package main

func Add(a, b int) int { return a + b }

func main() { _ = Add(1, 2) }
EOF
	cat >"$_d/main_test.go" <<'EOF'
package main

import "testing"

func TestAdd(t *testing.T) {
	if Add(2, 3) != 5 {
		t.Fatal("bad sum")
	}
}
EOF
	cp "$KIT_ROOT/profiles/minimal/.golangci.yml" "$_d/.golangci.yml"
}

# write_arch_module <dir>: clean crossconv setup whose ONLY [ARCH002] violation
# hides behind the `integration` build tag.
write_arch_module() {
	_d=$1
	mkdir -p "$_d/domain"
	printf 'module example.com/m6arch\n\ngo 1.26.0\n' >"$_d/go.mod"
	cat >"$_d/domain/user.go" <<'EOF'
package domain

type UserID int

func ParseUserID(n int) UserID {
	if n < 0 {
		return 0
	}
	return UserID(n)
}
EOF
	cat >"$_d/main.go" <<'EOF'
package main

import "example.com/m6arch/domain"

func ToID(n int) domain.UserID { return domain.ParseUserID(n) }

func main() { _ = ToID(1) }
EOF
	cat >"$_d/integration_cov.go" <<'EOF'
//go:build integration

package main

import "example.com/m6arch/domain"

func TaggedConvert(n int) domain.UserID { return domain.UserID(n) }
EOF
	cp "$KIT_ROOT/profiles/minimal/.golangci.yml" "$_d/.golangci.yml"
	cp "$KIT_ROOT/profiles/strict/archcheck.yaml" "$_d/archcheck.yaml"
}

# assert_json <name> <file> <python-expr over d> <ruby-expr over h>
assert_json() {
	_name=$1
	_file=$2
	_py=$3
	_rb=$4
	t "$_name"
	if command -v python3 >/dev/null 2>&1; then
		run_capture out rc python3 -c 'import json,sys; d=json.load(open(sys.argv[1])); sys.exit(0 if ('"$_py"') else 1)' "$_file"
		assert_rc "$_name" 0 "$rc"
	elif command -v ruby >/dev/null 2>&1; then
		run_capture out rc ruby -rjson -e 'h=JSON.parse(File.read(ARGV[0])); exit(('"$_rb"') ? 0 : 1)' "$_file"
		assert_rc "$_name" 0 "$rc"
	else
		fail "$_name: python3 or ruby required to parse JSON"
	fi
}

# --- adoption (gek init) ------------------------------------------------------

INIT_D="$WORK/init-standard"
mkdir -p "$INIT_D"

t "init: dry-run writes nothing (rc 0, dry-run notice, empty dir)"
run_capture out rc gek init --profile standard --target "$INIT_D"
assert_rc "dry-run exits 0" 0 "$rc"
assert_contains "dry-run reports nothing written" "Dry run only" "$out"
assert_eq "dry-run left the target empty" "" "$(ls -A "$INIT_D")"

t "init standard: apply writes exactly 3 files"
run_capture out rc gek init --profile standard --target "$INIT_D" --apply
assert_rc "apply minimal set" 0 "$rc"
for _f in .golangci.yml Makefile.kit AGENTS.md; do
	assert_contains "apply standard wrote $_f" "$_f" "$(ls -A "$INIT_D")"
done

t "init: NO scripts/, NO *.sh, NO generated *.go placeholders"
if [ -d "$INIT_D/scripts" ] || [ -n "$(find "$INIT_D" -name '*.sh' -o -name '*.go')" ]; then
	fail "init must not ship scripts/*.sh or generated Go placeholders"
else
	ok
fi

INIT_STRICT="$WORK/init-strict"
mkdir -p "$INIT_STRICT"
t "init strict: apply writes 4 files including archcheck.yaml"
run_capture out rc gek init --profile strict --target "$INIT_STRICT" --apply
assert_rc "apply strict set" 0 "$rc"
for _f in .golangci.yml Makefile.kit AGENTS.md archcheck.yaml; do
	assert_contains "apply strict wrote $_f" "$_f" "$(ls -A "$INIT_STRICT")"
done

t "init: second run is idempotent (identical, rc 0, zero diff)"
run_capture out rc gek init --profile standard --target "$INIT_D" --apply
assert_rc "idempotent re-run exits 0" 0 "$rc"
assert_not_contains "idempotent re-run creates nothing" "CONFLICT" "$out"
assert_contains "idempotent re-run reports identical" "identical" "$out"
assert_eq "idempotent re-run wrote zero files" "" "$(find "$INIT_D" -name '*.kit-new')"

t "init: symlinked target fails closed (exit 2) before ANY write"
REAL="$WORK/sym-real"
mkdir -p "$REAL"
ln -s "$REAL" "$WORK/sym-link"
run_capture out rc gek init --profile minimal --target "$WORK/sym-link" --apply
assert_rc "symlinked target refused (exit 2)" 2 "$rc"
assert_eq "nothing written through the link" "" "$(ls -A "$REAL")"

INIT_EDIT="$WORK/init-edit"
mkdir -p "$INIT_EDIT"
run_capture out rc gek init --profile minimal --target "$INIT_EDIT" --apply
cp "$INIT_EDIT/.golangci.yml" "$WORK/edit-baseline.yml"
printf '# local edit\n' >>"$INIT_EDIT/.golangci.yml"

t "init: local edits preserved (.kit-new staged, original untouched, rc 0)"
run_capture out rc gek init --profile minimal --target "$INIT_EDIT" --apply
assert_rc "conflict with fresh staging exits 0" 0 "$rc"
assert_contains "staged .kit-new written" ".golangci.yml.kit-new" "$(ls -A "$INIT_EDIT")"
assert_contains "original keeps the local edit" "# local edit" "$(cat "$INIT_EDIT/.golangci.yml")"

t "init: edited .kit-new is PRESERVED with exit 1 on --apply"
printf '# my manual merge\n' >"$INIT_EDIT/.golangci.yml.kit-new"
run_capture out rc gek init --profile minimal --target "$INIT_EDIT" --apply
assert_rc "preserved local .kit-new exits 1" 1 "$rc"
assert_contains "edited .kit-new untouched" "# my manual merge" "$(cat "$INIT_EDIT/.golangci.yml.kit-new")"
assert_contains "reported as PRESERVED" "PRESERVED" "$out"

INIT_ALT="$WORK/init-alt"
mkdir -p "$INIT_ALT"
cp "$KIT_ROOT/profiles/standard/.golangci.yml" "$INIT_ALT/.golangci.yaml"
t "init: alt config .golangci.yaml shadows .golangci.yml (staged, not created)"
run_capture out rc gek init --profile standard --target "$INIT_ALT" --apply
assert_rc "alt-config conflict exits 0" 0 "$rc"
assert_contains ".golangci.yml NOT created (shadowed)" "NOT created" "$out"
assert_contains "config staged as .kit-new" ".golangci.yml.kit-new" "$(ls -A "$INIT_ALT")"
assert_eq "no .golangci.yml next to .golangci.yaml" "" "$(find "$INIT_ALT" -maxdepth 1 -name '.golangci.yml')"

# --- templates (gek template) --------------------------------------------------

t "template: --list prints embedded template names"
run_capture out rc gek template --list
assert_rc "template --list exits 0" 0 "$rc"
for _n in arch_dep_test.go.tmpl Makefile.kit AGENTS.md archcheck.yaml project-specific-rules.md; do
	assert_contains "template --list includes $_n" "$_n" "$out"
done

t "template: arch_dep_test.go.tmpl is byte-identical to the kit source"
run_capture out rc sh -c "gek template arch_dep_test.go.tmpl | cmp -s - '$KIT_ROOT/templates/arch_dep_test.go.tmpl'"
assert_rc "arch_dep_test.go.tmpl byte-identical" 0 "$rc"

t "template: standard profile byte-identical to profiles/standard/.golangci.yml"
run_capture out rc sh -c "gek template profiles/standard/.golangci.yml | cmp -s - '$KIT_ROOT/profiles/standard/.golangci.yml'"
assert_rc "standard profile byte-identical" 0 "$rc"

t "template: path traversal rejected (exit 2)"
run_capture out rc gek template ../go.mod
assert_rc "traversal rejected" 2 "$rc"

# --- coverage: tagged ARCH002 + GOFLAGS preservation ---------------------------

ARCH_M="$WORK/archmod"
write_arch_module "$ARCH_M"

t "coverage: clean module passes check-architecture without the tag"
run_capture out rc gek check-architecture --dir "$ARCH_M"
assert_rc "untagged tree is clean" 0 "$rc"

t "coverage: tagged ARCH002 violation blocks with --tags integration"
run_capture out rc gek check-architecture --dir "$ARCH_M" --tags integration
assert_nonzero "tagged ARCH002 violation blocks" "$rc"
assert_contains "finding is ARCH002" "[ARCH002]" "$out"

t "coverage: unrelated quoted GOFLAGS survive the -tags rewrite verbatim"
# GOFLAGS="-gcflags='all=-N -l'" cannot be parsed by the go command itself, so
# the run fails; the observable contract is that gek re-joins GOFLAGS
# losslessly (the trailing quote of `-l'` must survive into go's parse error).
run_capture out rc env GOFLAGS="-mod=readonly -gcflags='all=-N -l'" \
	gek check-architecture --dir "$ARCH_M" --tags integration
assert_contains "quoted GOFLAGS token preserved" "unknown flag -l'" "$out"

t "coverage: partial go.work fails closed via modules --check-coverage (exit 2)"
printf 'go 1.26.0\n\nuse ./nosuchmodule\n' >"$ARCH_M/go.work"
run_capture out rc gek modules --check-coverage --dir "$ARCH_M"
assert_rc "partial go.work refused" 2 "$rc"
assert_contains "reports missing use entries" "missing use entries" "$out"
rm -f "$ARCH_M/go.work"

# --- doctor ---------------------------------------------------------------------

CLEAN_M="$WORK/cleanmod"
write_clean_module "$CLEAN_M"

DECOY="$WORK/decoy"
mkdir -p "$DECOY/profiles/strict" "$DECOY/bin"
cp "$KIT_ROOT/profiles/standard/.golangci.yml" "$DECOY/profiles/strict/.golangci.yml"
printf '#!/bin/sh\necho "decoy archcheck failure" >&2\nexit 7\n' >"$DECOY/bin/archcheck"
chmod +x "$DECOY/bin/archcheck"
export DECOY CLEAN_M

t "doctor: unrelated CWD decoys (profiles/, bin/archcheck) are ignored"
run_capture out rc sh -c 'cd "$DECOY" && exec gek doctor --dir "$CLEAN_M"'
assert_rc "doctor clean with decoy CWD" 0 "$rc"
assert_contains "real archcheck resolved (sibling of gek)" "$TMPBIN/archcheck" "$out"
assert_not_contains "decoy archcheck ignored" "decoy" "$out"

t "doctor: no kit checkout is consulted (zero-kit standalone)"
assert_not_contains "kit root path never appears in doctor output" "$KIT_ROOT" "$out"

t "doctor: fallback profile label when local .golangci.yml overrides it"
assert_contains "fallback profile label shown" "fallback profile:" "$out"

t "doctor: CGO_ENABLED=0 emits a non-blocking, qualified race note (exit 0)"
run_capture out rc env CGO_ENABLED=0 gek doctor --dir "$CLEAN_M"
assert_rc "CGO_ENABLED=0 doctor stays green" 0 "$rc"
assert_contains "race note present" "CGO_ENABLED=0" "$out"
assert_contains "note qualifies per platform/package (may require, not always fails)" "may require" "$out"

t "doctor: partial go.work reported (exit 1)"
printf 'go 1.26.0\n\nuse ./nosuchmodule\n' >"$CLEAN_M/go.work"
run_capture out rc gek doctor --dir "$CLEAN_M"
assert_rc "partial go.work is a problem" 1 "$rc"
assert_contains "go.work problem reported" "missing use entries" "$out"
rm -f "$CLEAN_M/go.work"

t "doctor: missing archcheck when archcheck.yaml is configured (exit 1)"
GEKONLY="$WORK/gekonly"
mkdir -p "$GEKONLY"
cp "$TMPBIN/gek" "$GEKONLY/gek"
GODIR=$(dirname "$(command -v go)")
GLDIR=$(dirname "$(command -v golangci-lint)")
run_capture out rc env PATH="$GEKONLY:$GODIR:$GLDIR:/usr/bin:/bin" \
	gek doctor --dir "$ARCH_M"
assert_rc "configured archcheck missing is a problem" 1 "$rc"
assert_contains "missing archcheck reported" "archcheck" "$out"

# --- diff gate-only JSON --------------------------------------------------------

# JSON goes straight to a file: run_capture merges stderr, which would corrupt
# a strict JSON parse.
GATE_REPO="$WORK/gaterepo"
write_clean_module "$GATE_REPO"
(cd "$GATE_REPO" && git init -q . && git add -A && git -c user.email=t@t -c user.name=t commit -qm init)
printf '\n# local tweak comment\n' >>"$GATE_REPO/.golangci.yml"
export GATE_REPO

t "diff: gate-only change (zero .go changes) exits 0 by default"
run_capture out rc gek diff --base HEAD --dir "$GATE_REPO"
assert_rc "gate-only change does not block by default" 0 "$rc"

t "diff: gate-only change yields ONE valid JSON doc with GATE-CONFIG"
run_capture out rc sh -c 'gek diff --base HEAD --dir "$GATE_REPO" --format json >"$WORK/diff.json" 2>/dev/null'
assert_rc "json diff exits 0" 0 "$rc"
assert_json "diff output is a single JSON document with gate findings" "$WORK/diff.json" \
	"any(g.get('tag') == 'GATE-CONFIG' for g in (d.get('gate_findings') or []))" \
	"(h['gate_findings'] or []).any? { |g| g['tag'] == 'GATE-CONFIG' }"

t "diff: --fail-on-gate turns the gate finding into exit 1"
run_capture out rc gek diff --base HEAD --dir "$GATE_REPO" --fail-on-gate
assert_rc "fail-on-gate exits 1" 1 "$rc"

t "diff: missing base revision fails closed (exit 2)"
run_capture out rc sh -c 'cd "$GATE_REPO" && exec gek diff --base no-such-ref'
assert_rc "missing base refused" 2 "$rc"
assert_contains "actionable fail-closed message" "does not resolve" "$out"

# --- verify: separate go-test / go-test-race stats ------------------------------

t "verify: --format json reports BOTH go-test and go-test-race tool stats"
run_capture out rc sh -c 'gek verify --dir "$CLEAN_M" --format json >"$WORK/verify.json" 2>/dev/null'
assert_rc "clean verify passes" 0 "$rc"
assert_json "tool_stats contains go-test" "$WORK/verify.json" \
	"'go-test' in (d.get('tool_stats') or {})" \
	"(h['tool_stats'] || {}).key?('go-test')"
assert_json "tool_stats contains go-test-race" "$WORK/verify.json" \
	"'go-test-race' in (d.get('tool_stats') or {})" \
	"(h['tool_stats'] || {}).key?('go-test-race')"

# --- brownfield & greenfield CI flows (local simulation) ------------------------

BF="$WORK/brownfield"
cp -R "$KIT_ROOT/fixtures/brownfield-legacy" "$BF"
(cd "$BF" && git init -q . && git add -A && git -c user.email=t@t -c user.name=t commit -qm init)
cp "$KIT_ROOT/profiles/minimal/.golangci.yml" "$BF/.golangci.yml"
(cd "$BF" && git add .golangci.yml && git -c user.email=t@t -c user.name=t commit -qm config)
printf '\n// comment-only tweak\n' >>"$BF/internal/legacy/legacy.go"

t "brownfield: comment-only change over legacy debt passes gek diff"
run_capture out rc gek diff --base HEAD --dir "$BF"
assert_rc "comment-only diff is clean" 0 "$rc"

t "brownfield: comment-only change passes gek test-race"
run_capture out rc gek test-race --dir "$BF"
assert_rc "test-race clean" 0 "$rc"

t "brownfield: comment-only change passes strict gate-integrity"
run_capture out rc gek gate-integrity --base HEAD --repo "$BF" --strict
assert_rc "gate-integrity strict clean" 0 "$rc"

cat >>"$BF/internal/legacy/legacy.go" <<'EOF'

func MightFail() error { return nil }

func Caller() { MightFail() }
EOF

t "brownfield: new unchecked error blocks gek diff (exit 1)"
run_capture out rc gek diff --base HEAD --dir "$BF"
assert_nonzero "unchecked error blocks incremental diff" "$rc"
assert_contains "finding is errcheck" "errcheck" "$out"

t "greenfield: gek verify fails (exit 1) on legacy debt"
run_capture out rc gek verify --dir "$BF"
assert_nonzero "legacy debt blocks full verify" "$rc"
assert_contains "blocking findings reported" "BLOCKING" "$out"

t "greenfield: gek verify passes (exit 0) on a clean repo"
run_capture out rc gek verify --dir "$CLEAN_M"
assert_rc "clean repo passes full verify" 0 "$rc"

# --- generic mixed-tree pilot: Python/JS repo with a nested Go module ----------

APP="$WORK/pilot"
SVC="$APP/service"
mkdir -p "$SVC"
printf '[project]\nname = "app"\n' >"$APP/pyproject.toml"
printf '{ "name": "app" }\n' >"$APP/package.json"
printf 'print("hi")\n' >"$APP/app.py"
printf 'console.log("hi");\n' >"$APP/index.js"
printf 'module example.com/app/service\n\ngo 1.26.0\n' >"$SVC/go.mod"
cat >"$SVC/service.go" <<'EOF'
package service

import "errors"

func Do(n int) (int, error) {
	if n < 0 {
		return 0, errors.New("negative")
	}
	return n * 2, nil
}
EOF
cat >"$SVC/service_test.go" <<'EOF'
package service

import "testing"

func TestDo(t *testing.T) {
	if _, err := Do(2); err != nil {
		t.Fatal(err)
	}
}
EOF
PARENT_SUM_BEFORE=$(find "$APP" -maxdepth 1 -type f | sort | xargs shasum | shasum)
export SVC APP

t "pilot: gek init --target service writes ONLY inside service/"
run_capture out rc gek init --target "$SVC" --profile standard --apply
assert_rc "init into the nested module" 0 "$rc"
for _f in .golangci.yml Makefile.kit AGENTS.md; do
	assert_contains "service adopted $_f" "$_f" "$(ls -A "$SVC")"
done

t "pilot: parent tree untouched after init"
PARENT_SUM_AFTER=$(find "$APP" -maxdepth 1 -type f | sort | xargs shasum | shasum)
assert_eq "parent files identical" "$PARENT_SUM_BEFORE" "$PARENT_SUM_AFTER"
assert_eq "no new entries at parent top level" \
	"app.py
index.js
package.json
pyproject.toml
service" "$(ls -A "$APP")"

t "pilot: second init run shows identical / zero diff (exit 0)"
run_capture out rc gek init --target "$SVC" --profile standard
assert_rc "second init exits 0" 0 "$rc"
assert_contains "second init reports identical" "identical" "$out"
assert_not_contains "second init creates nothing" "CONFLICT" "$out"

t "pilot: gek doctor --dir service passes (exit 0)"
run_capture out rc gek doctor --dir "$SVC"
assert_rc "doctor passes in the nested module" 0 "$rc"

t "pilot: gek check --dir service passes (exit 0)"
run_capture out rc gek check --dir "$SVC"
assert_rc "check passes in the nested module" 0 "$rc"

t "pilot: CGO_ENABLED=1 gek verify --dir service passes and reports go-test-race"
run_capture out rc env CGO_ENABLED=1 sh -c 'gek verify --dir "$SVC" --format json >"$WORK/pilot-verify.json" 2>/dev/null'
assert_rc "verify (with race) passes" 0 "$rc"
assert_json "pilot verify reports go-test-race" "$WORK/pilot-verify.json" \
	"'go-test-race' in (d.get('tool_stats') or {})" \
	"(h['tool_stats'] || {}).key?('go-test-race')"

t "pilot: orphan .go outside every module fails closed (exit 2)"
printf 'package stray\n' >"$APP/stray.go"
run_capture out rc gek modules --check-coverage --dir "$APP"
assert_rc "orphan .go fails closed" 2 "$rc"
assert_contains "orphan reported" "stray.go" "$out"

t "pilot: gek doctor --dir parent detects the orphan (exit 1)"
run_capture out rc gek doctor --dir "$APP"
assert_rc "doctor flags the orphan" 1 "$rc"
assert_contains "doctor names the orphan" "stray.go" "$out"
rm -f "$APP/stray.go"

# --- empirical platform-aware -race check (NEVER silent green) ------------------
# Add a //go:build race failing test AFTER the verify pass above, then prove
# that test-race either really executes the detector (rc 1 + test output) or
# fails closed with an actionable message (rc 2 + CGO_ENABLED=1 hint).
cat >"$SVC/race_fail_test.go" <<'EOF'
//go:build race

package service

import "testing"

func TestRaceDetectorActive(t *testing.T) { t.Fatal("race detector is active") }
EOF

GOHOST=$(go env GOHOSTOS)
GOARCH=$(go env GOHOSTARCH)
GOVER=$(go env GOVERSION)

if [ "$GOHOST" = "darwin" ] && [ "$GOARCH" = "arm64" ] &&
	case "$GOVER" in go1.2[7-9] | go1.2[7-9].* | go1.[3-9][0-9] | go1.[3-9][0-9].*) true ;; *) false ;; esac; then
	t "pilot: darwin/arm64 Go 1.27+: CGO_ENABLED=0 test-race really runs -race (rc 1, no silent green)"
	run_capture out rc env CGO_ENABLED=0 gek test-race --dir "$SVC"
	assert_rc "race detector must execute the tagged test (exit 1)" 1 "$rc"
	assert_contains "tagged race test actually executed" "race detector is active" "$out"
else
	t "pilot: host without cgo-free -race: CGO_ENABLED=0 test-race never passes silently"
	run_capture out rc env CGO_ENABLED=0 gek test-race --dir "$SVC"
	assert_nonzero "unavailable -race must not exit 0" "$rc"
	if [ "$rc" = "2" ]; then
		assert_contains "fail-closed message mentions CGO_ENABLED=1" "CGO_ENABLED=1" "$out"
	else
		ok
	fi
fi

t "pilot: GOOS=linux CGO_ENABLED=0 test-race fails closed (exit 2) with CGO_ENABLED=1 hint"
run_capture out rc env GOOS=linux CGO_ENABLED=0 gek test-race --dir "$SVC"
assert_rc "cross-GOOS -race without cgo fails closed" 2 "$rc"
assert_contains "actionable message mentions CGO_ENABLED=1" "CGO_ENABLED=1" "$out"

summary "m6-gek"
