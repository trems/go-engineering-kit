#!/usr/bin/env bash
set -euo pipefail

# Reproduces the real Gremlins v0.10.2 compatibility spike used to capture the
# sanitized JSON fixtures in this directory. Requires network access only to
# install Gremlins v0.10.2 into a temporary GOBIN.

BIN_DIR=$(mktemp -d "${TMPDIR:-/tmp}/gek-gremlins-bin-XXXXXX")
WORK=$(mktemp -d "${TMPDIR:-/tmp}/gek-gremlins-spike-XXXXXX")
trap 'rm -rf "$BIN_DIR" "$WORK"' EXIT

GOBIN="$BIN_DIR" go install github.com/go-gremlins/gremlins/cmd/gremlins@v0.10.2
GREMLINS="$BIN_DIR/gremlins"

echo "go: $(go version)"
echo "gremlins --version: $("$GREMLINS" --version)"
go version -m "$GREMLINS" | head -n 5

EMPTY_CFG="$WORK/empty.yaml"
printf "# isolated\n" > "$EMPTY_CFG"

MOD="$WORK/spikemod"
mkdir -p "$MOD"
cd "$MOD"
git init -q -b main
git config user.email "spike@example.com"
git config user.name "Spike"

cat <<'GOMOD' > go.mod
module example.com/spikemod

go 1.27.0
GOMOD

cat <<'GO' > calc.go
package spikemod

func Add(a, b int) int {
	return a + b
}

func IsPositive(n int) bool {
	if n > 0 {
		return true
	}
	return false
}

func Uncovered(x int) int {
	if x > 10 {
		return x + 1
	}
	return x - 1
}
GO

cat <<'GO' > calc_test.go
package spikemod

import "testing"

func TestAdd(t *testing.T) {
	if got := Add(2, 3); got != 5 {
		t.Fatalf("Add(2, 3) = %d, want 5", got)
	}
}

func TestIsPositive(t *testing.T) {
	if !IsPositive(1) {
		t.Fatal("expected IsPositive(1) == true")
	}
	if IsPositive(-1) {
		t.Fatal("expected IsPositive(-1) == false")
	}
}
GO

git add .
git commit -q -m "base"
BASE=$(git rev-parse HEAD)

cat <<'GO' > calc.go
package spikemod

func Add(a, b int) int {
	sum := a + b
	return sum
}

func IsPositive(n int) bool {
	if n > 0 { // changed
		return true
	}
	return false
}

func Uncovered(x int) int {
	if x > 10 {
		return x + 2
	}
	return x - 1
}

func Clamp(x int) int {
	if x >= 5 {
		return 5
	}
	return x
}
GO

cat <<'GO' >> calc_test.go

func TestClamp(t *testing.T) {
	if got := Clamp(6); got != 5 {
		t.Fatalf("Clamp(6) = %d, want 5", got)
	}
	if got := Clamp(3); got != 3 {
		t.Fatalf("Clamp(3) = %d, want 3", got)
	}
}
GO

cat <<'YAML' > .gremlins.yaml
unleash:
  threshold:
    efficacy: 99
    mutant-coverage: 99
  fail-on: timed-out,errored,flaky
YAML

"$GREMLINS" unleash --config "$EMPTY_CFG" --test-map-dir "$WORK/tm1" --diff "$BASE" --output "$WORK/diff_survivor.json"
cat <<'GO' >> calc_test.go

func TestIsPositiveZero(t *testing.T) {
	if IsPositive(0) {
		t.Fatal("expected IsPositive(0) == false")
	}
}
GO
"$GREMLINS" unleash --config "$EMPTY_CFG" --test-map-dir "$WORK/tm1b" --diff "$BASE" --output "$WORK/diff_killed.json"

git add calc.go calc_test.go
git commit -q -m "changes"
HEAD_SHA=$(git rev-parse HEAD)
"$GREMLINS" unleash --config "$EMPTY_CFG" --test-map-dir "$WORK/tm2" --diff "$HEAD_SHA" --output "$WORK/clean_diff.json"

echo "Spike complete. Reports in $WORK (deleted on exit)."
