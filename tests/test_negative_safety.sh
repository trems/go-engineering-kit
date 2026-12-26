#!/bin/sh
# test_negative_safety.sh - injects REAL targeted violations into copies of
# the fixtures and verifies every probe is caught by the exact intended
# tool/rule ID. Compile errors are never accepted as a "pass"; probe files
# carry neutral names so a path substring can never satisfy the matcher.
set -u

TESTS_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
KIT_ROOT=$(CDPATH= cd -- "$TESTS_DIR/.." && pwd)
. "$TESTS_DIR/lib.sh"

command -v go >/dev/null 2>&1 || { echo "go not found" >&2; exit 1; }
command -v golangci-lint >/dev/null 2>&1 || { echo "golangci-lint not found" >&2; exit 1; }

STRICT="$KIT_ROOT/profiles/strict/.golangci.yml"
[ -f "$STRICT" ] || { echo "missing $STRICT (profiles/ not built yet)" >&2; exit 1; }

WORK=$(tmpdir)
trap 'rm -rf "$WORK"' EXIT INT TERM

# Build gek + archcheck if needed (fail closed: cannot skip silently).
GEK="$KIT_ROOT/bin/gek"
if [ ! -x "$GEK" ]; then
	(cd "$KIT_ROOT" && go build -o "$WORK/gek" ./kit/cmd/gek) || { echo "gek build failed" >&2; exit 1; }
	GEK="$WORK/gek"
fi
ARCHCHECK="$KIT_ROOT/bin/archcheck"
if [ ! -x "$ARCHCHECK" ]; then
	if [ -f "$KIT_ROOT/archcheck/cmd/archcheck/main.go" ]; then
		echo "building archcheck..."
		(cd "$KIT_ROOT/archcheck" && go build -o "$ARCHCHECK" ./cmd/archcheck) || { echo "archcheck build failed" >&2; exit 1; }
	else
		echo "archcheck module not found; run 'make build-archcheck' once archcheck/ exists" >&2
		exit 1
	fi
fi

LAYERED="$KIT_ROOT/fixtures/layered-service"
NONSTD="$KIT_ROOT/fixtures/nonstandard-layout"
EXAMPLES="$KIT_ROOT/examples"
MODULE="example.com/fixtures/layered-service"

fresh_layered() {
	cp -R "$LAYERED" "$WORK/$1"
	rm -rf "$WORK/$1/.git"
}

fresh_examples() {
	cp -R "$EXAMPLES" "$WORK/$1"
	rm -rf "$WORK/$1/.git"
}

# expect_arch <name> <dir> <rule-id>: archcheck must exit with findings that
# include the exact rule id, and must not fail with a load/config error.
expect_arch() {
	t "$1"
	set +e
	out=$(cd "$2" && "$ARCHCHECK" -config archcheck.yaml ./... 2>&1)
	rc=$?
	set -e
	if [ "$rc" = "1" ]; then
		fail "$1: archcheck config/load error (rc=1): $(printf '%s' "$out" | tail -3)"
	elif printf '%s' "$out" | grep -q "\[$3\]"; then
		ok
	else
		fail "$1: expected [$3] in archcheck findings (rc=$rc): $(printf '%s' "$out" | tail -3)"
	fi
}

# expect_lint <name> <dir> <linter-name> [own]: golangci-lint (strict
# profile by default, the module's own config with "own") must fail with at
# least one issue line emitted BY that linter — matched by the exact
# "(<linter>)" suffix golangci prints on issue lines, never by a substring
# of a path or message. A compile error (typecheck) is always a failure.
expect_lint() {
	t "$1"
	_dir=$2
	_linter=$3
	_mode=${4:-}
	set +e
	if [ "$_mode" = "own" ]; then
		out=$(cd "$_dir" && golangci-lint run ./... 2>&1)
	else
		out=$(cd "$_dir" && golangci-lint run -c "$STRICT" ./... 2>&1)
	fi
	rc=$?
	set -e
	if [ "$rc" = "0" ]; then
		fail "$1: golangci-lint passed, expected a $_linter finding"
	elif printf '%s' "$out" | grep -Eq '\(typecheck\)'; then
		fail "$1: compile error instead of $_linter finding: $(printf '%s' "$out" | grep typecheck | head -2)"
	elif printf '%s' "$out" | grep -Eq "\(${_linter}\)( |$)"; then
		ok
	else
		fail "$1: no issue line emitted by $_linter (rc=$rc): $(printf '%s' "$out" | tail -4)"
	fi
}

# --- positive controls: pristine fixtures are clean --------------------------

t "positive control: layered-service archcheck clean"
fresh_layered pristine-layered
set +e
out=$(cd "$WORK/pristine-layered" && "$ARCHCHECK" -config archcheck.yaml ./... 2>&1)
rc=$?
set -e
assert_rc "pristine archcheck exit 0" 0 "$rc"
[ "$rc" != "0" ] && printf '%s\n' "$out" >&2
true

t "positive control: layered-service strict profile clean"
set +e
out=$(cd "$WORK/pristine-layered" && golangci-lint run -c "$STRICT" ./... 2>&1)
rc=$?
set -e
assert_rc "pristine strict lint exit 0" 0 "$rc"
[ "$rc" != "0" ] && printf '%s\n' "$out" >&2
true

# --- ARCH001: constructor bypass ----------------------------------------------

fresh_layered arch001
cat >"$WORK/arch001/internal/service/probe_01.go" <<EOF
package service

import "$MODULE/internal/domain"

func BadCtor() *domain.Order {
	o := &domain.Order{}
	return o
}
EOF
expect_arch "ARCH001: composite literal bypasses constructor" "$WORK/arch001" ARCH001

# --- ARCH002: cross-conversion -------------------------------------------------

fresh_layered arch002
cat >"$WORK/arch002/internal/transport/probe_02.go" <<EOF
package transport

import "$MODULE/internal/domain"

func BadConv(s string) domain.OrderID {
	return domain.OrderID(s)
}
EOF
expect_arch "ARCH002: raw string converted to domain ID" "$WORK/arch002" ARCH002

# --- ARCH003: exported field on ctor-backed struct / bare dto marker ----------

fresh_layered arch003
cat >"$WORK/arch003/internal/domain/probe_03.go" <<'EOF'
package domain

// Leaked has a constructor, so its exported field is protected.
type Leaked struct {
	Secret string
}

// NewLeaked builds the struct.
func NewLeaked(secret string) Leaked { return Leaked{Secret: secret} }
EOF
expect_arch "ARCH003: exported field on constructor-backed struct" "$WORK/arch003" ARCH003

fresh_layered arch003b
cat >"$WORK/arch003b/internal/domain/probe_04.go" <<'EOF'
package domain

// BareDTO marks an exported field with a bare archcheck:dto (no reason).
type BareDTO struct {
	// archcheck:dto
	Secret string
}

// NewBareDTO builds the struct.
func NewBareDTO(secret string) BareDTO { return BareDTO{Secret: secret} }
EOF
expect_arch "ARCH003: bare // archcheck:dto without reason" "$WORK/arch003b" ARCH003

# --- ARCH004: layer boundary, standard layout ----------------------------------

fresh_layered arch004
cat >"$WORK/arch004/internal/domain/probe_05.go" <<'EOF'
package domain

import "net/http"

var _ = http.StatusOK
EOF
expect_arch "ARCH004: domain imports net/http" "$WORK/arch004" ARCH004

# --- ARCH004 + depguard: layer boundary, nonstandard layout --------------------

cp -R "$NONSTD" "$WORK/arch004-nonstd"
rm -rf "$WORK/arch004-nonstd/.git"
cat >"$WORK/arch004-nonstd/pkg/core/probe_06.go" <<'EOF'
package core

import "net/http"

var _ = http.StatusOK
EOF
expect_arch "ARCH004: pkg/core imports net/http (nonstandard layout)" "$WORK/arch004-nonstd" ARCH004
expect_lint "depguard: pkg/core must not import net/http" "$WORK/arch004-nonstd" depguard own

# --- exhaustive: missing enum case, with and without default --------------------

fresh_layered exhaustive
cat >"$WORK/exhaustive/internal/service/probe_07.go" <<EOF
package service

import "$MODULE/internal/domain"

func StatusLabel(s domain.OrderStatus) string {
	switch s {
	case domain.StatusPlaced, domain.StatusPaid:
		return "open"
	default:
		return "closed"
	}
}
EOF
expect_lint "exhaustive: missing OrderStatus cases (default present)" "$WORK/exhaustive" exhaustive

fresh_examples checksumtype
# Remove the Cancelled case from the sealed switches: without default:, a
# missing case must be caught by gochecksumtype, not silently masked.
sed '/^\tcase Cancelled:$/d' "$WORK/checksumtype/modeling/lifecycle.go" >"$WORK/checksumtype/modeling/lifecycle.go.tmp"
mv "$WORK/checksumtype/modeling/lifecycle.go.tmp" "$WORK/checksumtype/modeling/lifecycle.go"
expect_lint "gochecksumtype: sealed switch missing a variant" "$WORK/checksumtype" gochecksumtype

# --- error propagation: errcheck, errorlint, nilerr ------------------------------

fresh_layered errcheck
cat >"$WORK/errcheck/internal/transport/probe_08.go" <<'EOF'
package transport

import "net/http"

// ProbeWrite drops the write error on the floor.
func ProbeWrite(w http.ResponseWriter) {
	w.Write(nil)
}
EOF
expect_lint "errcheck: unchecked Write error" "$WORK/errcheck" errcheck

fresh_layered errorlint
cat >"$WORK/errorlint/internal/service/probe_09.go" <<EOF
package service

import (
	"context"
	"fmt"

	"$MODULE/internal/domain"
)

// ProbeWrap formats the error with %v instead of wrapping it.
func ProbeWrap(ctx context.Context, id domain.OrderID) error {
	_, err := ProbeSvc().GetOrder(ctx, id)
	if err != nil {
		return fmt.Errorf("get failed: %v", err)
	}
	return nil
}

// ProbeSvc is a placeholder service accessor for the probe.
func ProbeSvc() *OrderService { return nil }
EOF
expect_lint "errorlint: %v instead of %w" "$WORK/errorlint" errorlint

fresh_layered nilerr
cat >"$WORK/nilerr/internal/service/probe_10.go" <<EOF
package service

import (
	"context"

	"$MODULE/internal/domain"
)

// ProbeNilErr discards an error by returning nil.
func ProbeNilErr(ctx context.Context, id domain.OrderID) error {
	_, err := ProbeSvc2().GetOrder(ctx, id)
	if err != nil {
		return nil
	}
	return nil
}

// ProbeSvc2 is a placeholder service accessor for the probe.
func ProbeSvc2() *OrderService { return nil }
EOF
expect_lint "nilerr: error replaced by nil" "$WORK/nilerr" nilerr

# --- context propagation: noctx, contextcheck ------------------------------------

fresh_layered noctx
cat >"$WORK/noctx/internal/transport/probe_11.go" <<'EOF'
package transport

import (
	"io"
	"net/http"
)

// ProbeFetch uses a context-less HTTP request and leaks the body.
func ProbeFetch(url string) error {
	resp, err := http.Get(url)
	if err != nil {
		return err
	}
	_, _ = io.ReadAll(resp.Body)
	return nil
}
EOF
expect_lint "noctx: http.Get without context" "$WORK/noctx" noctx
expect_lint "bodyclose: response body never closed" "$WORK/noctx" bodyclose

fresh_layered contextcheck
cat >"$WORK/contextcheck/internal/service/probe_12.go" <<EOF
package service

import (
	"context"

	"$MODULE/internal/domain"
)

// ProbeCaller has a context but calls a function that detaches from it.
func ProbeCaller(ctx context.Context, id domain.OrderID) (OrderView, error) {
	return probeDetached(ctx, id)
}

func probeDetached(ctx context.Context, id domain.OrderID) (OrderView, error) {
	_ = ctx
	return ProbeSvc3().GetOrder(context.Background(), id)
}

// ProbeSvc3 is a placeholder service accessor for the probe.
func ProbeSvc3() *OrderService { return nil }
EOF
expect_lint "contextcheck: context not propagated" "$WORK/contextcheck" contextcheck

# --- resource leaks: sqlclosecheck + rowserrcheck ---------------------------------

fresh_layered sqlclose
cat >"$WORK/sqlclose/internal/storage/probe_13.go" <<'EOF'
package storage

import "database/sql"

// ProbeQuery never closes rows and never checks rows.Err.
func ProbeQuery(db *sql.DB) {
	rows, _ := db.Query("SELECT id FROM orders")
	for rows.Next() {
	}
}
EOF
expect_lint "sqlclosecheck: rows never closed" "$WORK/sqlclose" sqlclosecheck
expect_lint "rowserrcheck: rows.Err never checked" "$WORK/sqlclose" rowserrcheck

# --- suppression misuse: nolintlint -------------------------------------------------

fresh_layered nolintlint
cat >>"$WORK/nolintlint/internal/service/orders.go" <<'EOF'

var suppressedWithoutName = 1 //nolint
EOF
expect_lint "nolintlint: bare //nolint without linter name" "$WORK/nolintlint" nolintlint

# --- architectural degradation: untagged struct straight to JSON ----------------------

fresh_layered musttag
cat >"$WORK/musttag/internal/service/probe_14.go" <<EOF
package service

import (
	"encoding/json"

	"$MODULE/internal/domain"
)

type rawOrder struct {
	ID     domain.OrderID
	Status domain.OrderStatus
}

// ProbeMarshalRaw marshals a struct with no json tags.
func ProbeMarshalRaw(o OrderView) ([]byte, error) {
	return json.Marshal(rawOrder{ID: o.ID, Status: o.Status})
}
EOF
expect_lint "musttag: untagged struct marshaled to JSON" "$WORK/musttag" musttag

# --- gate integrity catches enforcement weakening -------------------------------------

fresh_layered gate
cd "$WORK/gate"
run_capture out rc git init -q .
run_capture out rc git add -A
run_capture out rc git -c user.email=t@t -c user.name=t commit -qm init
printf 'exclude-dirs:\n  - internal\n' >.golangci.yml
printf '# weakened\nversion: 1\n' >archcheck.yaml
run_capture out rc "$GEK" gate-integrity --repo "$WORK/gate" --fail-on-findings
assert_rc "gate integrity fails on touched gate files" 1 "$rc"
assert_contains "gate integrity names the lint config" "GATE-CONFIG" "$out"
cd "$KIT_ROOT"

# map[string]any added in a domain package is a gate-integrity finding
fresh_layered gatemap
cd "$WORK/gatemap"
run_capture out rc git init -q .
run_capture out rc git add -A
run_capture out rc git -c user.email=t@t -c user.name=t commit -qm init
printf '\nfunc badDump(o Order) map[string]any { return map[string]any{"id": o.id} }\n' >>internal/domain/order.go
run_capture out rc "$GEK" gate-integrity --repo "$WORK/gatemap"
assert_contains "gate integrity: map[string]any in domain is flagged" "MAP-ANY-DOMAIN" "$out"
cd "$KIT_ROOT"

# a clean, ordinary code change produces no gate-integrity findings
fresh_layered gateclean
cd "$WORK/gateclean"
run_capture out rc git init -q .
run_capture out rc git add -A
run_capture out rc git -c user.email=t@t -c user.name=t commit -qm init
printf '\n// an ordinary comment\nfunc ordinary() int { return 1 }\n' >>internal/service/orders.go
run_capture out rc "$GEK" gate-integrity --repo "$WORK/gateclean"
assert_contains "gate integrity: clean change is not flagged" "No gate-weakening" "$out"
cd "$KIT_ROOT"

summary "negative-safety"
