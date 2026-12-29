#!/bin/sh
# smoke_consumer.sh - real consumer-install smoke for a pinned gek ref (Issue #30).
#
# Installs gek via a real `go install ...@$REF` from the Go module proxy into an
# isolated GOBIN (never the kit checkout), asserts install identity, drives the
# full consumer flow (init/doctor/diff/verify), and runs the consumer e2e suite
# against the installed binary. Prints `SMOKE PASS <ref> -> <resolved>` only if
# every step passes.
#
# Usage: sh tests/smoke_consumer.sh <ref>   (or GEK_SMOKE_REF=<ref>)
#   <ref>: full 40-char commit SHA or exact semver tag (vX.Y.Z). Moving refs
#          (latest/main/master/HEAD) are rejected.
# Env:   SMOKE_BIN=/dir  install into /dir and keep it on exit (caller can then
#          run GEK_BIN="$SMOKE_BIN/gek" sh tests/test_e2e_consumer.sh); without
#          it a temp dir is used and cleaned up on exit.
# Requires on PATH: go, golangci-lint, git, make, python3, and Go module proxy
# access (NOT offline).
set -eu

TESTS_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)

REF="${1:-${GEK_SMOKE_REF:-}}"
if [ -z "$REF" ]; then
	echo "smoke_consumer: no ref given (pass \$1 or \$GEK_SMOKE_REF)" >&2
	exit 2
fi
case "$REF" in
	"" | latest | main | master | HEAD)
		echo "smoke_consumer: ref '$REF' is empty or a moving ref; pass an immutable commit SHA or exact tag" >&2
		exit 2 ;;
	*[[:space:]]* | */* | -*)
		echo "smoke_consumer: ref '$REF' contains whitespace, a slash, or a leading dash" >&2
		exit 2 ;;
esac
if ! printf '%s' "$REF" | grep -Eq '^[0-9a-f]{40}$|^v[0-9]+\.[0-9]+\.[0-9]+([-._a-zA-Z0-9]+)?$'; then
	echo "smoke_consumer: ref '$REF' is not a 40-char commit SHA or vX.Y.Z semver tag" >&2
	exit 2
fi

MISSING=""
for tool in go golangci-lint git make python3; do
	command -v "$tool" >/dev/null 2>&1 || MISSING="$MISSING $tool"
done
if [ -n "$MISSING" ]; then
	echo "smoke_consumer: required tool(s) not found in PATH:$MISSING" >&2
	exit 2
fi

WORK=$(mktemp -d "${TMPDIR:-/tmp}/gek-smoke-consumer.XXXXXX")
WORK=$(cd "$WORK" && pwd -P)
if [ -n "${SMOKE_BIN:-}" ]; then
	mkdir -p "$SMOKE_BIN"
	SMOKE_BIN=$(cd "$SMOKE_BIN" && pwd -P)
else
	SMOKE_BIN="$WORK/bin"
	mkdir -p "$SMOKE_BIN"
fi
# WORK (and the temp SMOKE_BIN when unset) is always cleaned; a caller-supplied
# SMOKE_BIN lives outside WORK and is kept.
trap 'rm -rf "$WORK"' EXIT
trap 'rm -rf "$WORK"; exit 130' INT TERM HUP

# Real installation from an unrelated directory outside the kit checkout.
UNRELATED="$WORK/unrelated"
mkdir -p "$UNRELATED"
cd "$UNRELATED"
echo "smoke_consumer: installing gek@$REF via go install (GOBIN=$SMOKE_BIN)"
if ! GOBIN="$SMOKE_BIN" go install "github.com/trems/go-engineering-kit/kit/cmd/gek@$REF"; then
	echo "smoke_consumer: ERROR: 'go install github.com/trems/go-engineering-kit/kit/cmd/gek@$REF' failed; no fallback" >&2
	exit 1
fi

[ -x "$SMOKE_BIN/gek" ] || {
	echo "smoke_consumer: ERROR: $SMOKE_BIN/gek is not executable after install" >&2
	exit 1
}
[ ! -e "$SMOKE_BIN/archcheck" ] || {
	echo "smoke_consumer: ERROR: standalone archcheck binary found in $SMOKE_BIN; gek must be single-binary" >&2
	exit 1
}
PATH="$SMOKE_BIN:$PATH"
export PATH
RESOLVED_GEK="$(command -v gek)"
if [ "$RESOLVED_GEK" != "$SMOKE_BIN/gek" ]; then
	echo "smoke_consumer: ERROR: 'command -v gek' resolved to '$RESOLVED_GEK', expected $SMOKE_BIN/gek" >&2
	exit 1
fi

echo "--- requested ref: $REF"
go version
golangci-lint --version
go version -m "$SMOKE_BIN/gek" >"$WORK/mod.txt"
cat "$WORK/mod.txt"
gek version --format json >"$WORK/version.json"
# Record resolved version/commit/date/supported matrix in the smoke output.
cat "$WORK/version.json"
gek archcheck -version

# Install-boundary identity assertion (python3; exit 1 on any mismatch).
cat >"$WORK/check_identity.py" <<'PY'
import json
import re
import sys

ref, vjson_path, mod_path = sys.argv[1], sys.argv[2], sys.argv[3]
with open(vjson_path) as f:
    d = json.load(f)
ver = d.get("version", "")
arch = (d.get("supported") or {}).get("archcheck")
modver = None
with open(mod_path) as f:
    for line in f.read().splitlines():
        parts = line.split("\t")
        if "mod" in parts:
            i = parts.index("mod")
            if i + 2 < len(parts) and parts[i + 1] == "github.com/trems/go-engineering-kit":
                modver = parts[i + 2]


def die(msg):
    print("smoke_consumer: IDENTITY MISMATCH: " + msg, file=sys.stderr)
    sys.exit(1)


if re.fullmatch(r"[0-9a-f]{40}", ref):
    short = ref[:12]
    pat = r"^v[0-9]+\.[0-9]+\.[0-9]+(?:-(?:0|[a-zA-Z0-9.-]+))?\.[0-9]{14}-" + short + r"$"
    if not re.match(pat, ver):
        die(f"version {ver!r} does not match pseudo-version pattern for commit {ref}")
    if arch != ver:
        die(f"supported.archcheck {arch!r} != version {ver!r}")
    if modver != ver:
        die(f"go version -m module version {modver!r} != {ver!r}")
else:
    if ver != ref:
        die(f"version {ver!r} != requested tag {ref!r}")
    if arch != ref:
        die(f"supported.archcheck {arch!r} != requested tag {ref!r}")
    if modver != ref:
        die(f"go version -m module version {modver!r} != requested tag {ref!r}")
print(ver)
PY

if ! python3 "$WORK/check_identity.py" "$REF" "$WORK/version.json" "$WORK/mod.txt" >"$WORK/identity.out"; then
	cat "$WORK/identity.out" >&2
	exit 1
fi
RESOLVED=$(tail -n 1 "$WORK/identity.out")
cat "$WORK/identity.out"

CONS="$WORK/consumer"
mkdir -p "$CONS/internal/domain" "$CONS/internal/service" "$CONS/cmd/app"
printf 'module example.com/smoke-consumer\n\ngo 1.26.0\n' >"$CONS/go.mod"
cat >"$CONS/internal/domain/task.go" <<'EOF'
package domain

// TaskID identifies a task.
type TaskID string

// Task is a validated domain entity.
type Task struct {
	id    TaskID
	title string
}

// NewTask validates raw input and builds a Task; the string -> TaskID
// conversion stays inside the declaring package (strict archcheck).
func NewTask(raw, title string) Task {
	return Task{id: TaskID(raw), title: title}
}

// ID returns the task identifier.
func (t Task) ID() TaskID { return t.id }
EOF
cat >"$CONS/internal/service/service.go" <<'EOF'
package service

import "example.com/smoke-consumer/internal/domain"

// Create builds a task through the domain constructor.
func Create(raw, title string) domain.Task {
	return domain.NewTask(raw, title)
}
EOF
cat >"$CONS/cmd/app/main.go" <<'EOF'
package main

import (
	"fmt"
	"os"

	"example.com/smoke-consumer/internal/service"
)

func main() {
	if _, err := fmt.Fprintln(os.Stdout, service.Create("t1", "first").ID()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
EOF
git -C "$CONS" init -q -b main
git -C "$CONS" add -A
git -C "$CONS" -c user.email=smoke@example.com -c user.name=smoke-consumer commit -qm "baseline"

echo "smoke_consumer: gek init --profile strict --apply"
(cd "$CONS" && gek init --profile strict --apply) || {
	echo "smoke_consumer: ERROR: gek init failed" >&2
	exit 1
}
[ -f "$CONS/archcheck.yaml" ] || {
	echo "smoke_consumer: ERROR: strict init did not write archcheck.yaml" >&2
	exit 1
}
grep -q '\*\*/domain' "$CONS/archcheck.yaml" || {
	echo "smoke_consumer: ERROR: archcheck.yaml does not protect the domain package" >&2
	exit 1
}
git -C "$CONS" add -A
git -C "$CONS" -c user.email=smoke@example.com -c user.name=smoke-consumer commit -qm "adopt strict profile"

echo "smoke_consumer: gek doctor --profile strict"
(cd "$CONS" && gek doctor --profile strict) || {
	echo "smoke_consumer: ERROR: gek doctor failed" >&2
	exit 1
}

printf '\n// Clean consumer change.\n' >>"$CONS/internal/service/service.go"
git -C "$CONS" add -A
git -C "$CONS" -c user.email=smoke@example.com -c user.name=smoke-consumer commit -qm "clean change"

echo "smoke_consumer: gek diff --base HEAD~1 --profile strict"
(cd "$CONS" && gek diff --base HEAD~1 --profile strict) || {
	echo "smoke_consumer: ERROR: gek diff on clean change failed" >&2
	exit 1
}

echo "smoke_consumer: gek verify --profile strict"
(cd "$CONS" && gek verify --profile strict) || {
	echo "smoke_consumer: ERROR: gek verify failed" >&2
	exit 1
}

echo "smoke_consumer: running tests/test_e2e_consumer.sh with GEK_BIN"
E2E_RC=0
GEK_BIN="$SMOKE_BIN/gek" sh "$TESTS_DIR/test_e2e_consumer.sh" || E2E_RC=$?
if [ "$E2E_RC" -ne 0 ]; then
	echo "smoke_consumer: ERROR: test_e2e_consumer.sh failed with exit $E2E_RC" >&2
	exit "$E2E_RC"
fi

echo "SMOKE PASS $REF -> $RESOLVED"
