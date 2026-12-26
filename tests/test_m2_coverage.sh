#!/bin/sh
# test_m2_coverage.sh - M2 coverage, multi-module fail-closed, JSON plan,
# nested CLI strict profile, and build-tag/integration-test separation suite.
set -u

TESTS_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
KIT_ROOT=$(CDPATH= cd -- "$TESTS_DIR/.." && pwd)
# shellcheck source=tests/lib.sh
. "$TESTS_DIR/lib.sh"

command -v go >/dev/null 2>&1 || { echo "go not found" >&2; exit 1; }
command -v golangci-lint >/dev/null 2>&1 || { echo "golangci-lint not found" >&2; exit 1; }
command -v python3 >/dev/null 2>&1 || { echo "python3 not found" >&2; exit 1; }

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
for _b in go gofmt golangci-lint git make python3; do
	ln -s "$(command -v "$_b")" "$ISOBIN/$_b" || exit 1
done
CLEAN_PATH="$ISOBIN:/usr/bin:/bin"

# Standalone gek copy in an unrelated dir (no kit checkout / sibling tools).
STANDALONE="$WORK/standalone-gek"
mkdir -p "$STANDALONE"
cp "$GEK" "$STANDALONE/gek"

PLAINCFG="$WORK/plain.golangci.yml"
cat >"$PLAINCFG" <<'EOF'
version: "2"
linters:
  default: none
  enable:
    - errcheck
EOF

commit_all() {
	(cd "$1" && git add -A && git -c user.email=t@t -c user.name=t commit -qm "$2")
}

new_nested_repo() {
	_r="$WORK/$1"
	mkdir -p "$_r/cmd/sub"
	cat >"$_r/go.mod" <<'EOF'
module example.com/root

go 1.26.0
EOF
	cat >"$_r/.golangci.yml" <<'EOF'
version: "2"
linters:
  default: none
  enable:
    - errcheck
EOF
	printf 'package root\n\nfunc Clean() {}\n' >"$_r/x.go"
	cat >"$_r/cmd/sub/go.mod" <<'EOF'
module example.com/sub

go 1.26.0
EOF
	printf 'package main\n\nfunc main() {}\n' >"$_r/cmd/sub/main.go"
	(cd "$_r" && git init -q .) && commit_all "$_r" init || exit 1
	printf '%s\n' "$_r"
}

# --- 1. multi-module coverage & standalone gek (no kit checkout) --------------

t "verify --multi-module on catches errcheck in nested cmd/sub"
NESTED=$(new_nested_repo m2verify)
cat >"$NESTED/cmd/sub/main.go" <<'EOF'
package main

import "os"

func main() {
	os.Remove("dummy")
}
EOF
run_capture out rc env PATH="$CLEAN_PATH" "$GEK" verify \
	--dir "$NESTED" --multi-module on --kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK"
assert_rc "verify --multi-module on fails on nested errcheck" 1 "$rc"
assert_contains "verify output mentions cmd/sub or errcheck" "errcheck" "$out"

t "adopted repo ships no scripts/ and standalone gek runs multi-module commands there with no kit checkout"
ADOPT=$(new_nested_repo m2adopt)
run_capture out rc env PATH="$CLEAN_PATH" "$GEK" init \
	--target "$ADOPT" --profile standard --apply
assert_rc "gek init --apply succeeds" 0 "$rc"
if [ -e "$ADOPT/scripts" ]; then fail "adoption must not ship retired scripts/"; else ok; fi
if [ -f "$ADOPT/.golangci.yml" ] && [ -f "$ADOPT/Makefile.kit" ] && [ -f "$ADOPT/AGENTS.md" ]; then ok; else fail "adoption missing embedded files"; fi
run_capture out rc env PATH="$CLEAN_PATH" sh -c 'cd / && exec "$1" diff --dir "$2" --base HEAD --multi-module on' _ "$STANDALONE/gek" "$ADOPT"
assert_rc "standalone gek diff --multi-module on succeeds on adopted repo" 0 "$rc"
run_capture out rc env PATH="$CLEAN_PATH" sh -c 'cd / && exec "$1" verify --dir "$2" --multi-module on' _ "$STANDALONE/gek" "$ADOPT"
assert_rc "standalone gek verify --multi-module on succeeds on adopted repo" 0 "$rc"
run_capture out rc env PATH="$CLEAN_PATH" sh -c 'cd / && exec "$1" audit --dir "$2" --multi-module on' _ "$STANDALONE/gek" "$ADOPT"
assert_rc "standalone gek audit --multi-module on succeeds on adopted repo" 0 "$rc"
run_capture out rc env PATH="$CLEAN_PATH" sh -c 'cd / && exec "$1" check --dir "$2" --multi-module on' _ "$STANDALONE/gek" "$ADOPT"
assert_rc "standalone gek check --multi-module on succeeds on adopted repo" 0 "$rc"

t "standalone gek multi-module discovery needs no kit checkout (decoy CWD ignored)"
DECOY="$WORK/m2decoy"
mkdir -p "$DECOY/profiles/strict" "$DECOY/bin"
printf 'decoy: true\n' >"$DECOY/profiles/strict/.golangci.yml"
printf '#!/bin/sh\nexit 0\n' >"$DECOY/bin/archcheck"
chmod +x "$DECOY/bin/archcheck"
run_capture out rc env PATH="$CLEAN_PATH" sh -c 'cd "$1" && exec "$2" modules --dir "$3" --format json' _ "$DECOY" "$STANDALONE/gek" "$NESTED"
assert_rc "standalone gek modules --format json exits 0" 0 "$rc"
assert_contains "module plan includes nested cmd/sub" "cmd/sub" "$out"
run_capture out rc env PATH="$CLEAN_PATH" sh -c 'cd "$1" && exec "$2" modules --dir "$3" --check-coverage' _ "$DECOY" "$STANDALONE/gek" "$NESTED"
assert_rc "standalone gek modules --check-coverage exits 0" 0 "$rc"

# --- 2. orphan files, partial/full go.work, and JSON module_plan --------------

t "orphan .go file outside single nested module exits 2"
ORPH="$WORK/m2orphan"
mkdir -p "$ORPH/sub"
cat >"$ORPH/sub/go.mod" <<'EOF'
module example.com/sub

go 1.26.0
EOF
printf 'package main\n\nfunc main() {}\n' >"$ORPH/sub/main.go"
cp "$PLAINCFG" "$ORPH/.golangci.yml"
(cd "$ORPH" && git init -q .) && commit_all "$ORPH" "no root go.mod"
printf 'package root\n\nfunc Orphan() {}\n' >"$ORPH/x.go"
run_capture out rc env PATH="$CLEAN_PATH" "$GEK" diff \
	--dir "$ORPH" --base HEAD --format json --kit-root "$KIT_ROOT"
assert_rc "orphan .go file fails closed with exit 2" 2 "$rc"
assert_contains "error names orphan x.go" "x.go" "$out"

t "partial go.work exits 2; full go.work runs all modules and emits complete JSON"
GW=$(new_nested_repo m2gowork)
printf 'go 1.26.0\n\nuse .\n' >"$GW/go.work"
commit_all "$GW" "partial go.work"
run_capture out rc env PATH="$CLEAN_PATH" "$GEK" audit \
	--dir "$GW" --format json --kit-root "$KIT_ROOT"
assert_rc "partial go.work exits 2" 2 "$rc"
assert_contains "partial go.work names cmd/sub" "cmd/sub" "$out"

printf 'go 1.26.0\n\nuse (\n\t.\n\t./cmd/sub\n)\n' >"$GW/go.work"
run_capture out rc env PATH="$CLEAN_PATH" "$GEK" audit \
	--dir "$GW" --format json --kit-root "$KIT_ROOT"
assert_rc "full go.work audit exits 0" 0 "$rc"
json_ok=$(printf '%s\n' "$out" | python3 -c '
import json, sys
d = json.loads(sys.stdin.read())
assert d["modules"] == [".", "cmd/sub"], d["modules"]
mp = d["module_plan"]
assert mp["discovered"] == [".", "cmd/sub"], mp
assert mp["checked"] == [".", "cmd/sub"], mp
assert mp["skipped"] == [], mp
assert "context" in d and d["context"].get("go_work"), d.get("context")
assert "versions" in d and d["versions"].get("gek") and d["versions"].get("go"), d.get("versions")
assert "tool_stats" in d and d["tool_stats"].get("golangci-lint", {}).get("ran") is True, d.get("tool_stats")
print("JSON_M2_OK")
' ) || json_ok="FAIL"
assert_contains "complete JSON metadata validated" "JSON_M2_OK" "$json_ok"

# --- 3. strict profile nested CLI vs ordinary package -------------------------

t "strict profile allows os.Exit in nested cmd/sub/main.go and forbids it in pkg/bad.go"
CLI_OUTER="$WORK/cmd/m2strict"
mkdir -p "$CLI_OUTER/cmd/sub" "$CLI_OUTER/pkg"
cat >"$CLI_OUTER/go.mod" <<'EOF'
module example.com/root

go 1.26.0
EOF
cat >"$CLI_OUTER/cmd/sub/go.mod" <<'EOF'
module example.com/sub

go 1.26.0
EOF
printf 'package main\n\nfunc main() {}\n' >"$CLI_OUTER/cmd/sub/main.go"
printf 'package pkg\n\nfunc Good() {}\n' >"$CLI_OUTER/pkg/bad.go"
(cd "$CLI_OUTER" && git init -q .) && commit_all "$CLI_OUTER" init
cat >"$CLI_OUTER/cmd/sub/main.go" <<'EOF'
package main

import "os"

func main() {
	os.Exit(1)
}
EOF
run_capture out rc env PATH="$CLEAN_PATH" "$GEK" diff \
	--dir "$CLI_OUTER" --base HEAD --config "$KIT_ROOT/profiles/strict/.golangci.yml" --kit-root "$KIT_ROOT"
assert_rc "nested cmd/sub/main.go os.Exit passes strict" 0 "$rc"
cat >"$CLI_OUTER/pkg/bad.go" <<'EOF'
package pkg

import "os"

func Bad() {
	os.Exit(1)
}
EOF
run_capture out rc env PATH="$CLEAN_PATH" "$GEK" diff \
	--dir "$CLI_OUTER" --base HEAD --config "$KIT_ROOT/profiles/strict/.golangci.yml" --kit-root "$KIT_ROOT"
assert_rc "pkg/bad.go os.Exit fails strict" 1 "$rc"
assert_contains "forbidigo reported for pkg/bad.go" "forbidigo" "$out"

# --- 4. build tags separated from integration test execution ------------------

t "check-architecture --tags integration never runs TestMain or init when no arch tests exist"
TAGR="$WORK/m2tags"
mkdir -p "$TAGR"
cat >"$TAGR/go.mod" <<'EOF'
module example.com/m2tags

go 1.26.0
EOF
printf 'package x\n' >"$TAGR/x.go"
cat >"$TAGR/integration_test.go" <<'EOF'
//go:build integration

package x

import (
	"os"
	"testing"
)

func init() { _ = os.WriteFile("ran-init", nil, 0o600) }

func TestMain(m *testing.M) {
	if err := os.WriteFile("ran-integration", nil, 0o600); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

func TestDummy(t *testing.T) {}
EOF
run_capture out rc env PATH="$CLEAN_PATH" GOFLAGS="-mod=readonly" "$GEK" check-architecture \
	--dir "$TAGR" --tags integration --kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK"
assert_rc "gek check-architecture --tags integration exits 0" 0 "$rc"
if [ -e "$TAGR/ran-integration" ] || [ -e "$TAGR/ran-init" ]; then
	fail "gek check-architecture ran integration TestMain or init"
else
	ok
fi
# Embedded-profile path (no --kit-root, copied standalone binary) behaves the same.
run_capture out rc env PATH="$CLEAN_PATH" GOFLAGS="-mod=readonly" "$STANDALONE/gek" check-architecture \
	--dir "$TAGR" --tags integration --archcheck-bin "$ARCHCHECK"
assert_rc "standalone gek check-architecture --tags integration exits 0" 0 "$rc"
if [ -e "$TAGR/ran-integration" ] || [ -e "$TAGR/ran-init" ]; then
	fail "standalone gek check-architecture ran integration TestMain or init"
else
	ok
fi

# --- 5. CI examples use gek (no kit-engine / retired scripts) -----------------

t "CI examples use gek (no kit-engine / retired scripts)"
assert_contains "GitLab CI uses gek" "gek" "$(cat "$KIT_ROOT/ci/gitlab/.gitlab-ci.yml")"
assert_contains "GitHub Actions uses gek" "gek" "$(cat "$KIT_ROOT/ci/github/go-quality.yml")"
assert_not_contains "GitLab CI drops kit-engine" "kit-engine" "$(cat "$KIT_ROOT/ci/gitlab/.gitlab-ci.yml")"
assert_not_contains "GitHub Actions drops kit-engine" "kit-engine" "$(cat "$KIT_ROOT/ci/github/go-quality.yml")"

# --- 6. Round 1 review regressions (C1, C2, I1, I2, I4, I5, I6) ---------------

t "multi-module verify enforces gofmt, go vet, go test, and go test -race (C1)"
MMFULL=$(new_nested_repo m2fullverify)
# Unformatted file in root module with clean errcheck.
printf 'package root\n\nfunc   BadFmt( )  {}\n' >"$MMFULL/x.go"
run_capture out rc env PATH="$CLEAN_PATH" "$GEK" verify \
	--dir "$MMFULL" --multi-module on --kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK"
assert_rc "verify --multi-module on fails on unformatted file" 1 "$rc"
assert_contains "gofmt failure reported" "gofmt" "$out"
gofmt -w "$MMFULL/x.go"
# Failing unit test in nested module with clean lint/fmt.
printf 'package main\n\nimport "testing"\n\nfunc TestBoom(t *testing.T) { t.Fatal("boom") }\n' >"$MMFULL/cmd/sub/main_test.go"
run_capture out rc env PATH="$CLEAN_PATH" "$GEK" verify \
	--dir "$MMFULL" --multi-module on --kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK"
assert_rc "verify --multi-module on fails on failing nested go test" 1 "$rc"
assert_contains "failing unit test reported" "TestBoom" "$out"
rm -f "$MMFULL/cmd/sub/main_test.go"
# Passing clean multi-module verify exits 0.
run_capture out rc env PATH="$CLEAN_PATH" "$GEK" verify \
	--dir "$MMFULL" --multi-module on --kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK"
assert_rc "clean verify --multi-module on exits 0" 0 "$rc"

t "verify --multi-module auto detects direct-child nested module sub/ (C2)"
DIRECT="$WORK/m2direct"
mkdir -p "$DIRECT/sub"
cat >"$DIRECT/go.mod" <<'EOF'
module example.com/root

go 1.26.0
EOF
cp "$PLAINCFG" "$DIRECT/.golangci.yml"
printf 'package root\n\nfunc OK() {}\n' >"$DIRECT/x.go"
cat >"$DIRECT/sub/go.mod" <<'EOF'
module example.com/sub

go 1.26.0
EOF
cat >"$DIRECT/sub/main.go" <<'EOF'
package main

import "os"

func main() {
	os.Remove("dummy")
}
EOF
run_capture out rc env PATH="$CLEAN_PATH" "$GEK" verify \
	--dir "$DIRECT" --kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK"
assert_rc "auto verify catches errcheck in direct-child sub/" 1 "$rc"
assert_contains "errcheck reported for sub/" "errcheck" "$out"

t "shell check-architecture ignores tagged arch test file without --run-tagged-tests (I1)"
I1DIR="$WORK/m2i1"
mkdir -p "$I1DIR"
cat >"$I1DIR/go.mod" <<'EOF'
module example.com/i1

go 1.26.0
EOF
printf 'package i1\n' >"$I1DIR/x.go"
cat >"$I1DIR/main_test.go" <<'EOF'
package i1

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	_ = os.WriteFile("ran-main", nil, 0o600)
	os.Exit(m.Run())
}
EOF
cat >"$I1DIR/arch_intg_test.go" <<'EOF'
//go:build integration

package i1

import "testing"

func TestArchTagged(t *testing.T) {}
EOF
run_capture out rc env PATH="$CLEAN_PATH" "$GEK" check-architecture \
	--dir "$I1DIR" --tags integration --archcheck-bin "$ARCHCHECK" --kit-root "$KIT_ROOT"
assert_rc "gek check-architecture exits 0" 0 "$rc"
if [ -e "$I1DIR/ran-main" ]; then
	fail "gek check-architecture ran TestMain due to tagged arch test file"
else
	ok
fi

t "shell verify preserves --tags on final go test -race (I2)"
I2DIR="$WORK/m2i2"
mkdir -p "$I2DIR"
cat >"$I2DIR/go.mod" <<'EOF'
module example.com/i2

go 1.26.0
EOF
cp "$PLAINCFG" "$I2DIR/.golangci.yml"
printf 'package i2\n' >"$I2DIR/x.go"
cat >"$I2DIR/intg_test.go" <<'EOF'
//go:build integration && race

package i2

import (
	"os"
	"testing"
)

func TestIntgRaceMarker(t *testing.T) {
	_ = os.WriteFile("ran-race-tag", nil, 0o600)
}
EOF
run_capture out rc env PATH="$CLEAN_PATH" "$GEK" verify \
	--dir "$I2DIR" --tags integration --archcheck-bin "$ARCHCHECK" --kit-root "$KIT_ROOT"
assert_rc "gek verify --tags integration exits 0" 0 "$rc"
if [ -e "$I2DIR/ran-race-tag" ]; then
	ok
else
	fail "gek verify lost --tags on go test -race"
fi

t "multi-module verify forwards --rule-severity to final check-architecture (I4)"
I4DIR=$(new_nested_repo m2i4)
cat >"$I4DIR/cmd/sub/archcheck.yaml" <<'EOF'
version: 1
protected_packages:
  - "**/domain"
boundaries:
  - name: "no-http"
    from: ["**/domain"]
    deny_imports: ["net/http"]
    reason: "no http"
EOF
mkdir -p "$I4DIR/cmd/sub/domain"
cat >"$I4DIR/cmd/sub/domain/d.go" <<'EOF'
package domain

import "net/http"

func Code() int {
	return http.StatusOK
}
EOF
run_capture out rc env PATH="$CLEAN_PATH" "$GEK" verify \
	--dir "$I4DIR" --multi-module on --rule-severity ARCH004=off \
	--kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK"
assert_rc "verify --multi-module on honors --rule-severity ARCH004=off" 0 "$rc"

t "multi-module loop preserves repo-root .golangci.yml in adopted repo (I5)"
I5DIR=$(new_nested_repo m2i5)
# Adopt embedded configs (no kit checkout / profiles dir) and run gek multi-module check.
run_capture out rc env PATH="$CLEAN_PATH" "$GEK" init \
	--target "$I5DIR" --profile standard --apply
assert_rc "gek init succeeds" 0 "$rc"
run_capture out rc env PATH="$CLEAN_PATH" "$GEK" check \
	--dir "$I5DIR" --multi-module on --kit-root "$KIT_ROOT"
assert_rc "adopted multi-module check finds root .golangci.yml" 0 "$rc"

t "multi-module verify handles spaced module directory name (I6)"
I6DIR="$WORK/m2i6"
mkdir -p "$I6DIR/sub dir"
cat >"$I6DIR/go.mod" <<'EOF'
module example.com/root

go 1.26.0
EOF
cp "$PLAINCFG" "$I6DIR/.golangci.yml"
printf 'package root\n\nfunc OK() {}\n' >"$I6DIR/x.go"
cat >"$I6DIR/sub dir/go.mod" <<'EOF'
module example.com/subdir

go 1.26.0
EOF
cat >"$I6DIR/sub dir/main.go" <<'EOF'
package main

import "os"

func main() {
	os.Remove("dummy")
}
EOF
run_capture out rc env PATH="$CLEAN_PATH" "$GEK" verify \
	--dir "$I6DIR" --multi-module on --kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK"
assert_rc "spaced module dir caught by verify --multi-module on" 1 "$rc"
assert_contains "errcheck reported in spaced module" "errcheck" "$out"

# --- 7. t2br M2 acceptance regressions (P1 #1-#4, M1, M3) ---------------------

t "gek strict profile under /cmd/ catches forbidigo (P1 #1)"
A1="$WORK/cmd/a1_shell_strict"
mkdir -p "$A1/pkg"
cat >"$A1/go.mod" <<'EOF'
module example.com/a1

go 1.26.0
EOF
cat >"$A1/pkg/bad.go" <<'EOF'
package pkg

import "os"

func Bad() {
	os.Exit(1)
}
EOF
(cd "$A1" && git init -q .) && commit_all "$A1" init
run_capture out rc env PATH="$CLEAN_PATH" "$GEK" check \
	--dir "$A1" --profile strict --kit-root "$KIT_ROOT"
assert_rc "gek check --profile strict catches forbidigo under /cmd/" 1 "$rc"
assert_contains "forbidigo reported by check" "forbidigo" "$out"
printf '\n// touch\n' >>"$A1/pkg/bad.go"
cat >"$A1/pkg/bad2.go" <<'EOF'
package pkg

import "os"

func Bad2() {
	os.Exit(1)
}
EOF
run_capture out rc env PATH="$CLEAN_PATH" "$GEK" diff \
	--dir "$A1" --base HEAD --profile strict --kit-root "$KIT_ROOT"
assert_rc "gek diff --profile strict catches forbidigo under /cmd/" 1 "$rc"
assert_contains "forbidigo reported by diff" "forbidigo" "$out"

t "verify --multi-module preserves nested sub/archcheck.yaml (P1 #2)"
A2="$WORK/m2nestedarch"
mkdir -p "$A2/sub/domain"
cat >"$A2/go.mod" <<'EOF'
module example.com/root

go 1.26.0
EOF
cp "$PLAINCFG" "$A2/.golangci.yml"
printf 'package root\n\nfunc OK() {}\n' >"$A2/root.go"
cat >"$A2/archcheck.yaml" <<'EOF'
version: 1
boundaries:
  - name: "root-no-exec"
    from: ["**/root"]
    deny_imports: ["os/exec"]
    reason: "no exec"
EOF
cat >"$A2/sub/go.mod" <<'EOF'
module example.com/sub

go 1.26.0
EOF
cat >"$A2/sub/archcheck.yaml" <<'EOF'
version: 1
boundaries:
  - name: "sub-no-http"
    from: ["**/domain"]
    deny_imports: ["net/http"]
    reason: "no http"
EOF
cat >"$A2/sub/domain/d.go" <<'EOF'
package domain

import "net/http"

func Code() int {
	return http.StatusOK
}
EOF
run_capture out rc env PATH="$CLEAN_PATH" "$GEK" verify \
	--dir "$A2" --multi-module on --kit-root "$KIT_ROOT" --archcheck-bin "$ARCHCHECK"
assert_rc "verify --multi-module on enforces nested sub/archcheck.yaml" 1 "$rc"
assert_contains "nested boundary name reported" "sub-no-http" "$out"

t "multi-module check and check-fast fail closed on orphan .go and partial go.work (M1)"
M1O="$WORK/m2mmorphan"
mkdir -p "$M1O/a"
cat >"$M1O/a/go.mod" <<'EOF'
module example.com/a

go 1.26.0
EOF
printf 'package a\n\nfunc A() {}\n' >"$M1O/a/a.go"
cp "$PLAINCFG" "$M1O/.golangci.yml"
printf 'package root\n\nfunc Orphan() {}\n' >"$M1O/orphan.go"
run_capture out rc env PATH="$CLEAN_PATH" "$GEK" check \
	--dir "$M1O" --multi-module on --kit-root "$KIT_ROOT"
assert_rc "multi-module check fails closed on orphan.go" 2 "$rc"
assert_contains "error names orphan.go" "orphan.go" "$out"
run_capture out rc env PATH="$CLEAN_PATH" "$GEK" check --fast \
	--dir "$M1O" --multi-module on --kit-root "$KIT_ROOT"
assert_rc "multi-module check-fast fails closed on orphan.go" 2 "$rc"

M1GW=$(new_nested_repo m2mmgowork)
printf 'go 1.26.0\n\nuse .\n' >"$M1GW/go.work"
run_capture out rc env PATH="$CLEAN_PATH" "$GEK" check \
	--dir "$M1GW" --multi-module on --kit-root "$KIT_ROOT"
assert_rc "multi-module check fails closed on partial go.work" 2 "$rc"
assert_contains "error names cmd/sub" "cmd/sub" "$out"

t "gek check-architecture fails closed (exit 2) on broken _test.go (M3)"
M3B="$WORK/m2brokentest"
mkdir -p "$M3B"
cat >"$M3B/go.mod" <<'EOF'
module example.com/m3b

go 1.26.0
EOF
printf 'package m3b\n\nfunc Broken( {\n' >"$M3B/bad_test.go"
run_capture out rc env PATH="$CLEAN_PATH" "$GEK" check-architecture \
	--dir "$M3B" --archcheck-bin "$ARCHCHECK" --kit-root "$KIT_ROOT"
assert_rc "gek check-architecture fails closed on syntax error in _test.go" 2 "$rc"

# --- 8. t2br M2 Round 2 regressions (ARCH_TEST_SIG, symlink KIT_ROOT) ---------

t "gek check-architecture runs TestArchitectureInternalPackageDependencies and catches failure"
TPLMOD="$WORK/m2tplarch"
mkdir -p "$TPLMOD"
cat >"$TPLMOD/go.mod" <<'EOF'
module example.com/m2tplarch

go 1.26.0
EOF
cat >"$TPLMOD/arch_dep_test.go" <<'EOF'
package m2tplarch

import "testing"

func TestArchitectureInternalPackageDependencies(t *testing.T) {
	t.Fatal("FORBIDDEN IMPORT VIOLATION")
}
EOF
run_capture out rc env PATH="$CLEAN_PATH" "$GEK" check-architecture \
	--dir "$TPLMOD" --archcheck-bin "$ARCHCHECK" --kit-root "$KIT_ROOT"
assert_rc "gek must run and fail on TestArchitectureInternalPackageDependencies" 1 "$rc"
assert_contains "failure message surfaced" "FORBIDDEN IMPORT VIOLATION" "$out"

# Default --dir (.) must canonicalize cleanly and still run arch tests!
run_capture out rc sh -c 'cd "$1" && env PATH="$2" "$3" check-architecture --archcheck-bin "$4" --kit-root "$5"' _ "$TPLMOD" "$CLEAN_PATH" "$GEK" "$ARCHCHECK" "$KIT_ROOT"
assert_rc "gek with default --dir (.) must run and fail on TestArchitectureInternalPackageDependencies" 1 "$rc"
assert_contains "default --dir (.) failure message surfaced" "FORBIDDEN IMPORT VIOLATION" "$out"

t "I1 positive control: gek --run-tagged-tests actually runs TestArchTagged"
run_capture out rc env PATH="$CLEAN_PATH" "$GEK" check-architecture \
	--dir "$I1DIR" --tags integration --run-tagged-tests --archcheck-bin "$ARCHCHECK" --kit-root "$KIT_ROOT"
assert_rc "gek check-architecture --run-tagged-tests exits 0" 0 "$rc"
if [ -e "$I1DIR/ran-main" ]; then
	ok
else
	fail "gek check-architecture --run-tagged-tests did not run package containing TestArchTagged"
fi

t "gek arch tests exit 2 on compile/build error in TestArch*"
BERR="$WORK/m2shellbuildfail"
mkdir -p "$BERR"
cat >"$BERR/go.mod" <<'EOF'
module example.com/m2shellbuildfail

go 1.26.0
EOF
cat >"$BERR/arch_test.go" <<'EOF'
package m2shellbuildfail

import (
	"testing"

	_ "nonexistent.invalid/does/not/exist"
)

func TestArchCompileFail(t *testing.T) {}
EOF
run_capture out rc env PATH="$CLEAN_PATH" "$GEK" check-architecture \
	--dir "$BERR" --archcheck-bin "$ARCHCHECK" --kit-root "$KIT_ROOT"
assert_rc "gek compile error in TestArch* must exit 2 (fail-closed)" 2 "$rc"

t "symlinked kit root + explicit --config strict catches forbidigo under /cmd/"
REAL_KIT="$WORK/real-kit"
mkdir -p "$REAL_KIT/bin"
cp -R "$KIT_ROOT/profiles" "$REAL_KIT/profiles"
ln -s "$GEK" "$REAL_KIT/bin/gek"
SYMLINK_KIT="$WORK/symlink-kit"
ln -s "$REAL_KIT" "$SYMLINK_KIT"
B1D="$WORK/cmd/b1_symlink_cfg"
mkdir -p "$B1D/pkg"
cat >"$B1D/go.mod" <<'EOF'
module example.com/b1d

go 1.26.0
EOF
cat >"$B1D/pkg/bad.go" <<'EOF'
package pkg

import "os"

func Bad() {
	os.Exit(1)
}
EOF
(cd "$B1D" && git init -q .) && commit_all "$B1D" init
run_capture out rc env PATH="$CLEAN_PATH" "$SYMLINK_KIT/bin/gek" check \
	--dir "$B1D" --kit-root "$SYMLINK_KIT" --config "$SYMLINK_KIT/profiles/strict/.golangci.yml"
assert_rc "gek via symlinked kit root + explicit --config catches forbidigo" 1 "$rc"
assert_contains "forbidigo reported by gek (symlink kit root)" "forbidigo" "$out"
cat >"$B1D/pkg/bad2.go" <<'EOF'
package pkg

import "os"

func Bad2() {
	os.Exit(1)
}
EOF
run_capture out rc env PATH="$CLEAN_PATH" "$SYMLINK_KIT/bin/gek" diff \
	--dir "$B1D" --kit-root "$SYMLINK_KIT" --base HEAD --config "$SYMLINK_KIT/profiles/strict/.golangci.yml"
assert_rc "gek diff via symlinked kit root + explicit --config catches forbidigo" 1 "$rc"
assert_contains "forbidigo reported by gek diff (symlink kit root)" "forbidigo" "$out"

summary "m2-coverage"
