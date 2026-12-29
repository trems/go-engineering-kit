#!/bin/sh
# test_v04_release.sh - v0.4.0 acceptance checks: reproducible local release
# archives and SHA256SUMS, clean unpack/version/doctor/rollback, upgrade
# dry-run/apply/rollback, and `gek explain`.
set -u

TESTS_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
KIT_ROOT=$(CDPATH= cd -- "$TESTS_DIR/.." && pwd)
# shellcheck source=tests/lib.sh
. "$TESTS_DIR/lib.sh"

# Fail closed: the v0.4 checks drive the real toolchain and local archive tools.
for tool in go golangci-lint python3 tar cmp diff find; do
	if ! command -v "$tool" >/dev/null 2>&1; then
		echo "v0.4 release suite: required tool '$tool' not found in PATH" >&2
		exit 2
	fi
done
if ! command -v shasum >/dev/null 2>&1 && ! command -v sha256sum >/dev/null 2>&1; then
	echo "v0.4 release suite: neither shasum nor sha256sum found in PATH" >&2
	exit 2
fi

WORK=$(mktemp -d "${TMPDIR:-/tmp}/kit-v04-release.XXXXXX")
trap 'rm -rf "$WORK"' EXIT INT TERM
# Physical path: doctor/archcheck print symlink-resolved locations and
# TMPDIR may contain symlinks (e.g. /var/folders -> /private/var/folders).
WORK=$(cd "$WORK" && pwd -P)

VERSION="v0.4.0-test"
COMMIT="deadbeef"
DATE="2026-01-01T00:00:00Z"
HOST_OS=$(go env GOOS)
HOST_ARCH=$(go env GOARCH)
HOST_TARGET="$HOST_OS/$HOST_ARCH"
HOST_TAG="${HOST_OS}_${HOST_ARCH}"
TARGETS="$HOST_TARGET,linux/amd64"
HOST_ARCHIVE="go-engineering-kit_${VERSION}_${HOST_TAG}.tar.gz"
LINUX_ARCHIVE="go-engineering-kit_${VERSION}_linux_amd64.tar.gz"

assert_file() {
	if [ -e "$2" ]; then ok; else fail "$1: missing $2"; fi
}

assert_no_file() {
	if [ -e "$2" ]; then fail "$1: unexpected $2"; else ok; fi
}

assert_has() {
	if printf '%s' "$3" | grep -Fq -- "$2"; then
		ok
	else
		fail "$1: output does not contain '$2'"
	fi
}

assert_lacks() {
	if printf '%s' "$3" | grep -Fq -- "$2"; then
		fail "$1: output must NOT contain '$2'"
	else
		ok
	fi
}

assert_tree_same() {
	if diff -r "$2" "$3" >/dev/null 2>&1; then
		ok
	else
		fail "$1: directory trees differ ($2 vs $3)"
	fi
}

run_in() {
	_ri_dir=$1
	shift
	(cd "$_ri_dir" && "$@")
}

verify_checksums() {
	_vc_dir=$1
	if command -v shasum >/dev/null 2>&1; then
		(cd "$_vc_dir" && shasum -a 256 -c SHA256SUMS)
	else
		(cd "$_vc_dir" && sha256sum -c SHA256SUMS)
	fi
}

rollback_tokens() {
	printf '%s\n' "$1" | sed 's/^rollback: remove newly written file(s): //; s/ (existing.*$//' |
		tr ',' '\n' | sed 's/^[[:space:]]*//; s/[[:space:]]*$//'
}

release_build() {
	_out=$1
	(cd "$KIT_ROOT" && go run ./kit/cmd/release \
		--out "$_out" --targets "$TARGETS" \
		--version "$VERSION" --commit "$COMMIT" --date "$DATE" --verify)
}

build_prev_gek() {
	_out=$1
	(cd "$KIT_ROOT" && go build -o "$_out" \
		-ldflags "-X github.com/trems/go-engineering-kit/kit/internal/version.Version=v0.4.0-prev -X github.com/trems/go-engineering-kit/kit/internal/version.Commit=cafebabe -X github.com/trems/go-engineering-kit/kit/internal/version.Date=2025-01-01T00:00:00Z" \
		./kit/cmd/gek)
}

UNRELATED="$WORK/unrelated"
mkdir -p "$UNRELATED"

# --- 1. Reproducible release artifacts & SHA256SUMS ---------------------------

D1="$WORK/d1"
D2="$WORK/d2"
mkdir -p "$D1" "$D2"
printf 'keep-me-v04\n' >"$D1/unrelated-sentinel.txt"
printf 'keep-me-v04\n' >"$D2/unrelated-sentinel.txt"

t "release: first reproducible build (host + linux/amd64, --verify)"
run_capture out rc release_build "$D1"
assert_rc "release build 1 exits 0" 0 "$rc"
assert_has "release 1 reports verification" "verified" "$out"

t "release: second reproducible build (host + linux/amd64, --verify)"
run_capture out rc release_build "$D2"
assert_rc "release build 2 exits 0" 0 "$rc"
assert_has "release 2 reports verification" "verified" "$out"

t "release: host and linux/amd64 archives plus SHA256SUMS exist"
assert_file "host archive built" "$D1/$HOST_ARCHIVE"
assert_file "linux/amd64 archive built" "$D1/$LINUX_ARCHIVE"
assert_file "SHA256SUMS built" "$D1/SHA256SUMS"

t "release: SHA256SUMS and archives are byte-identical across runs"
if cmp -s "$D1/SHA256SUMS" "$D2/SHA256SUMS"; then
	ok
else
	fail "SHA256SUMS differs between the two release runs"
fi
if cmp -s "$D1/$HOST_ARCHIVE" "$D2/$HOST_ARCHIVE"; then
	ok
else
	fail "host archive differs between the two release runs"
fi
if cmp -s "$D1/$LINUX_ARCHIVE" "$D2/$LINUX_ARCHIVE"; then
	ok
else
	fail "linux/amd64 archive differs between the two release runs"
fi

t "release: unrelated pre-existing files in --out are preserved and not listed"
assert_eq "d1 sentinel content untouched" "keep-me-v04" "$(cat "$D1/unrelated-sentinel.txt")"
assert_eq "d2 sentinel content untouched" "keep-me-v04" "$(cat "$D2/unrelated-sentinel.txt")"
assert_lacks "d1 sentinel not listed in SHA256SUMS" "unrelated-sentinel.txt" "$(cat "$D1/SHA256SUMS")"
assert_lacks "d1 SHA256SUMS covers only release archives" "sentinel" "$(cat "$D1/SHA256SUMS")"

t "release: independent checksum verification passes for both output dirs"
run_capture out rc verify_checksums "$D1"
assert_rc "d1 shasum -c passes" 0 "$rc"
run_capture out rc verify_checksums "$D2"
assert_rc "d2 shasum -c passes" 0 "$rc"

t "release: tampered archive fails independent checksum verification"
TAMPER="$WORK/tamper"
mkdir -p "$TAMPER"
cp "$D1"/*.tar.gz "$TAMPER/"
cp "$D1/SHA256SUMS" "$TAMPER/"
run_capture out rc verify_checksums "$TAMPER"
assert_rc "tamper scratch verifies before corruption" 0 "$rc"
python3 - "$TAMPER/$HOST_ARCHIVE" <<'PY'
import sys

path = sys.argv[1]
with open(path, "rb") as f:
    data = bytearray(f.read())
if not data:
    raise SystemExit("empty archive")
data[len(data) // 2] ^= 0xFF
with open(path, "wb") as f:
    f.write(data)
PY
run_capture out rc verify_checksums "$TAMPER"
assert_nonzero "corrupted archive fails checksum verification" "$rc"
assert_has "checksum tool reports FAILED" "FAILED" "$out"
assert_rc "corrupted archive check exits non-zero" 1 "$rc"

# --- 2. Clean local unpack, version stamp parity, and rollback ----------------

INST="$WORK/inst"
mkdir -p "$INST/v2"
t "unpack: host archive into fresh install dir (no kit checkout)"
run_capture out rc tar -xzf "$D1/$HOST_ARCHIVE" -C "$INST/v2"
assert_rc "tar extract exits 0" 0 "$rc"
top=$(find "$INST/v2" -mindepth 1 -maxdepth 1 -type d -name 'go-engineering-kit_*' | head -n 1)
if [ -n "$top" ]; then
	mv "$top/gek" "$top/archcheck" "$top/VERSION" "$INST/v2/"
	rmdir "$top"
fi
GEK="$INST/v2/gek"
ARCHCHECK="$INST/v2/archcheck"
assert_file "unpacked gek present" "$GEK"
assert_file "unpacked archcheck present" "$ARCHCHECK"
assert_file "unpacked VERSION present" "$INST/v2/VERSION"

t "unpack: VERSION metadata matches non-default stamp"
VERSION_TEXT=$(cat "$INST/v2/VERSION")
assert_has "VERSION version" "version=$VERSION" "$VERSION_TEXT"
assert_has "VERSION commit" "commit=$COMMIT" "$VERSION_TEXT"
assert_has "VERSION target" "target=$HOST_TARGET" "$VERSION_TEXT"
assert_has "VERSION supported_archcheck" "supported_archcheck=$VERSION" "$VERSION_TEXT"

t "unpacked gek version --format json: stamped version, commit, supported.archcheck"
run_capture json rc run_in "$UNRELATED" "$GEK" version --format json
assert_rc "gek version json exits 0" 0 "$rc"
if printf '%s' "$json" | python3 -c '
import json, sys
d = json.load(sys.stdin)
assert d["version"] == "v0.4.0-test", d
assert d["commit"] == "deadbeef", d
assert d["supported"]["archcheck"] == "v0.4.0-test", d
' >/dev/null 2>&1; then
	ok
else
	fail "unexpected version JSON: $json"
fi

t "unpacked archcheck -version: stamped parity, no doubled 'go go'"
run_capture out rc run_in "$UNRELATED" "$ARCHCHECK" -version
assert_rc "archcheck -version exits 0" 0 "$rc"
assert_has "archcheck version stamped" "$VERSION" "$out"
assert_has "archcheck commit stamped" "$COMMIT" "$out"
assert_lacks "archcheck output has no doubled go" "go go" "$out"

t "unpacked archcheck: -config missing.yaml --version ./... still fails closed (exit 1)"
run_capture out rc run_in "$UNRELATED" "$ARCHCHECK" -config missing.yaml --version ./...
assert_rc "mixed -config/--version fails closed with exit 1" 1 "$rc"
assert_has "missing config error names file" "missing.yaml" "$out"
assert_lacks "archcheck did not short-circuit to version output" "archcheck $VERSION" "$out"

t "unpacked gek doctor on temp module: clean exit 0, sibling archcheck detected"
MOD="$WORK/doctor-mod"
mkdir -p "$MOD"
printf 'module example.com/v04doctor\n\ngo 1.26.0\n' >"$MOD/go.mod"
cat >"$MOD/main.go" <<'EOF'
package main

func Add(a, b int) int { return a + b }

func main() { _ = Add(1, 2) }
EOF
run_capture out rc run_in "$UNRELATED" "$GEK" init --target "$MOD" --profile standard --apply
assert_rc "unpacked gek init exits 0" 0 "$rc"
run_capture out rc run_in "$UNRELATED" "$GEK" doctor --dir "$MOD"
assert_rc "unpacked gek doctor exits 0" 0 "$rc"
assert_has "doctor resolves sibling archcheck" "$ARCHCHECK" "$out"
assert_lacks "doctor does not reference kit checkout" "$KIT_ROOT" "$out"

t "rollback: active/gek at v1 prints v0.4.0-prev"
mkdir -p "$INST/v1" "$INST/active"
run_capture out rc build_prev_gek "$INST/v1/gek"
assert_rc "build previous v1 binary exits 0" 0 "$rc"
cp "$INST/v1/gek" "$INST/active/gek"
chmod +x "$INST/active/gek"
run_capture out rc run_in "$UNRELATED" "$INST/active/gek" version
assert_rc "active v1 version exits 0" 0 "$rc"
assert_has "active v1 reports v0.4.0-prev" "v0.4.0-prev" "$out"

t "upgrade: active/gek switched to v2 prints v0.4.0-test"
rm -f "$INST/active/gek"
ln -s "$GEK" "$INST/active/gek"
run_capture out rc run_in "$UNRELATED" "$INST/active/gek" version
assert_rc "active v2 version exits 0" 0 "$rc"
assert_has "active v2 reports v0.4.0-test" "v0.4.0-test" "$out"

t "rollback: active/gek returned to v1 prints v0.4.0-prev"
rm -f "$INST/active/gek"
ln -s "$INST/v1/gek" "$INST/active/gek"
run_capture out rc run_in "$UNRELATED" "$INST/active/gek" version
assert_rc "rolled-back version exits 0" 0 "$rc"
assert_has "rolled-back binary reports v0.4.0-prev" "v0.4.0-prev" "$out"

# --- 3. gek upgrade: dry-run, apply, exact rollback ----------------------------

UP="$WORK/upgrade"
REPO="$UP/repo"
mkdir -p "$REPO"
t "upgrade setup: init temp repo with --profile standard --apply"
run_capture out rc run_in "$UNRELATED" "$GEK" init --target "$REPO" --profile standard --apply
assert_rc "init standard exits 0" 0 "$rc"
assert_file ".golangci.yml created" "$REPO/.golangci.yml"
assert_file "AGENTS.md created" "$REPO/AGENTS.md"
assert_file "Makefile.kit created" "$REPO/Makefile.kit"
assert_no_file "standard init does not create archcheck.yaml" "$REPO/archcheck.yaml"
printf '\n# v04 local customization\n' >>"$REPO/.golangci.yml"
cp "$REPO/.golangci.yml" "$UP/golangci-custom.yml"
SNAP="$UP/snap"
cp -R "$REPO" "$SNAP"

t "upgrade strict --dry-run: create diff for archcheck.yaml, unified diff for .golangci.yml"
run_capture out rc run_in "$UNRELATED" "$GEK" upgrade --target "$REPO" --profile strict --dry-run
assert_rc "strict dry-run exits 0" 0 "$rc"
assert_contains "create action for archcheck.yaml" "create[[:space:]]*archcheck.yaml" "$out"
assert_has "create diff /dev/null" "--- /dev/null" "$out"
assert_has "create diff b/archcheck.yaml" "+++ b/archcheck.yaml" "$out"
assert_has "unified diff old label for .golangci.yml" "--- a/.golangci.yml" "$out"
assert_has "unified diff new label for .golangci.yml" "+++ b/.golangci.yml" "$out"
assert_has "unified diff hunk marker" "@@" "$out"
assert_no_file "dry-run did not create archcheck.yaml" "$REPO/archcheck.yaml"
assert_no_file "dry-run did not stage .golangci.yml.kit-new" "$REPO/.golangci.yml.kit-new"
assert_tree_same "dry-run wrote zero files" "$SNAP" "$REPO"

t "upgrade strict --dry-run --apply: conflict exits 2 and writes nothing"
run_capture out rc run_in "$UNRELATED" "$GEK" upgrade --target "$REPO" --profile strict --dry-run --apply
assert_rc "conflicting --dry-run --apply exits 2" 2 "$rc"
assert_has "conflict error explains mutual exclusion" "mutually exclusive" "$out"
assert_no_file "conflict did not create archcheck.yaml" "$REPO/archcheck.yaml"
assert_no_file "conflict did not stage .golangci.yml.kit-new" "$REPO/.golangci.yml.kit-new"
assert_tree_same "conflict wrote zero files" "$SNAP" "$REPO"

t "upgrade strict --apply: creates archcheck.yaml, preserves .golangci.yml, stages .kit-new"
run_capture out rc run_in "$UNRELATED" "$GEK" upgrade --target "$REPO" --profile strict --apply
assert_rc "strict apply exits 0" 0 "$rc"
assert_file "archcheck.yaml created" "$REPO/archcheck.yaml"
assert_file ".golangci.yml.kit-new staged" "$REPO/.golangci.yml.kit-new"
if cmp -s "$UP/golangci-custom.yml" "$REPO/.golangci.yml"; then
	ok
else
	fail "apply modified local .golangci.yml"
fi

t "upgrade strict --apply: rollback hint names exactly archcheck.yaml and .golangci.yml.kit-new"
rollback_line=$(printf '%s\n' "$out" | grep '^rollback: ' | head -n 1)
assert_has "rollback line present" "remove newly written file(s):" "$rollback_line"
assert_eq "rollback delete list is exact" \
	"$(printf '%s\n' ".golangci.yml.kit-new" "archcheck.yaml" | sort)" \
	"$(rollback_tokens "$rollback_line" | sort)"

t "upgrade strict --apply: removing only hinted paths restores pre-upgrade tree"
for p in $(rollback_tokens "$rollback_line"); do
	rm -f "$REPO/$p"
done
assert_tree_same "repo matches pre-upgrade snapshot" "$SNAP" "$REPO"

# Re-stage strict, then simulate an in-progress manual merge in .kit-new.
run_capture out rc run_in "$UNRELATED" "$GEK" upgrade --target "$REPO" --profile strict --apply
if [ "$rc" = "0" ]; then
	t "upgrade re-stage strict before edited .kit-new scenario"
	ok
else
	t "upgrade re-stage strict before edited .kit-new scenario"
	fail "re-stage strict apply exited $rc"
fi
printf '\n# in-progress manual merge\n' >>"$REPO/.golangci.yml.kit-new"
cp "$REPO/.golangci.yml.kit-new" "$UP/edited-kitnew"

t "upgrade with pre-existing edited .kit-new exits 1 (preserved) and leaves it untouched"
run_capture out rc run_in "$UNRELATED" "$GEK" upgrade --target "$REPO" --profile strict --apply
assert_rc "edited .kit-new apply exits 1" 1 "$rc"
assert_has "report shows preserved=1" "preserved=1" "$out"
if cmp -s "$UP/edited-kitnew" "$REPO/.golangci.yml.kit-new"; then
	ok
else
	fail "apply overwrote edited .golangci.yml.kit-new"
fi
if cmp -s "$UP/golangci-custom.yml" "$REPO/.golangci.yml"; then
	ok
else
	fail "apply overwrote local .golangci.yml"
fi

t "upgrade edited .kit-new: preserved file NOT named in rollback delete list"
rollback_line=$(printf '%s\n' "$out" | grep '^rollback: ' | head -n 1)
assert_has "rollback reports no files written" "no files written" "$rollback_line"
assert_lacks "rollback delete list does not name .kit-new" ".kit-new" "$rollback_line"
assert_lacks "rollback has no remove list" "remove newly written file(s)" "$rollback_line"

t "upgrade alternate config .golangci.yaml: diff against a/.golangci.yaml, never creates .golangci.yml"
ALT="$UP/alt"
mkdir -p "$ALT"
printf '# alt golangci config\nlinters: {}\n' >"$ALT/.golangci.yaml"
cp "$ALT/.golangci.yaml" "$UP/alt-custom.yaml"
run_capture out rc run_in "$UNRELATED" "$GEK" upgrade --target "$ALT" --profile standard --dry-run
assert_rc "alt dry-run exits 0" 0 "$rc"
assert_has "alt diff old label" "--- a/.golangci.yaml" "$out"
assert_has "alt diff new label" "+++ b/.golangci.yml" "$out"
assert_has "alt diff hunk marker" "@@" "$out"
assert_no_file "alt dry-run did not create .golangci.yml" "$ALT/.golangci.yml"
assert_no_file "alt dry-run did not stage .kit-new" "$ALT/.golangci.yml.kit-new"
run_capture out rc run_in "$UNRELATED" "$GEK" upgrade --target "$ALT" --profile standard --apply
assert_rc "alt apply exits 0" 0 "$rc"
assert_no_file "alt apply did not create .golangci.yml" "$ALT/.golangci.yml"
assert_file "alt apply staged .golangci.yml.kit-new" "$ALT/.golangci.yml.kit-new"
if cmp -s "$UP/alt-custom.yaml" "$ALT/.golangci.yaml"; then
	ok
else
	fail "alt apply modified .golangci.yaml"
fi

t "upgrade symlinked target exits 2 before any write"
SYM="$UP/sym"
mkdir -p "$SYM/real"
ln -s "$SYM/real" "$SYM/link"
run_capture out rc run_in "$UNRELATED" "$GEK" upgrade --target "$SYM/link" --profile standard --apply
assert_rc "symlinked target exits 2" 2 "$rc"
assert_has "symlink error mentioned" "symlink" "$out"
if [ -z "$(find "$SYM/real" -mindepth 1 -print -quit 2>/dev/null)" ]; then
	ok
else
	fail "symlinked target received files"
fi

t "upgrade --format json dry-run emits one valid JSON document"
JSONREPO="$UP/jsonrepo"
mkdir -p "$JSONREPO"
printf 'local: true\n' >"$JSONREPO/.golangci.yml"
(cd "$UNRELATED" && "$GEK" upgrade --target "$JSONREPO" --profile strict --dry-run --format json) >"$UP/upgrade.json" 2>"$UP/upgrade.err"
rc=$?
assert_rc "json dry-run exits 0" 0 "$rc"
if [ ! -s "$UP/upgrade.err" ]; then
	ok
else
	fail "json dry-run wrote stderr: $(cat "$UP/upgrade.err")"
fi
if python3 -c '
import json, sys
with open(sys.argv[1]) as f:
    d = json.load(f)
for key in ("target", "profile", "mode", "actions", "warnings", "counts", "rollback_hint"):
    assert key in d, key
assert d["mode"] == "dry-run", d
assert d["profile"] == "strict", d
assert isinstance(d["actions"], list) and d["actions"], d
assert isinstance(d["counts"], dict), d
assert any(a["dest"] == "archcheck.yaml" and a["action"] == "create" for a in d["actions"]), d
assert any(a["dest"] == ".golangci.yml" and a["conflict"] for a in d["actions"]), d
' "$UP/upgrade.json"; then
	ok
else
	fail "upgrade json dry-run is not one valid JSON doc: $(cat "$UP/upgrade.json")"
fi

t "upgrade --format json apply emits one valid JSON document with rollback_hint"
JSONAPPLY="$UP/jsonapply"
mkdir -p "$JSONAPPLY"
(cd "$UNRELATED" && "$GEK" upgrade --target "$JSONAPPLY" --profile standard --apply --format json) >"$UP/upgrade-apply.json" 2>"$UP/upgrade-apply.err"
rc=$?
assert_rc "json apply exits 0" 0 "$rc"
if python3 -c '
import json, sys
with open(sys.argv[1]) as f:
    d = json.load(f)
assert d["mode"] == "apply", d
assert d["counts"]["create"] == 3, d["counts"]
assert d["rollback_hint"].startswith("remove newly written file(s):"), d["rollback_hint"]
' "$UP/upgrade-apply.json"; then
	ok
else
	fail "upgrade json apply is not one valid JSON doc: $(cat "$UP/upgrade-apply.json")"
fi

# --- 4. gek explain -----------------------------------------------------------

t "explain ARCH002 text: crossconv, allow_to_basic, bad/good examples, reason, fix"
run_capture out rc run_in "$UNRELATED" "$GEK" explain ARCH002
assert_rc "explain ARCH002 exits 0" 0 "$rc"
assert_has "text names crossconv" "crossconv" "$out"
assert_has "text mentions allow_to_basic" "allow_to_basic" "$out"
assert_has "text has Reason" "Reason:" "$out"
assert_has "text has Fix" "Fix:" "$out"
assert_has "text has Bad example" "Bad example:" "$out"
assert_has "text has Good example" "Good example:" "$out"
assert_has "bad example snippet" "domain.TaskID(rawID)" "$out"
assert_has "good example snippet" "domain.ParseTaskID(rawID)" "$out"

# NOTE: Go's flag package stops at the first positional arg, so --format must
# precede the rule ID on the installed CLI.
t "explain arch002 --format json returns valid JSON with id ARCH002"
run_capture json rc run_in "$UNRELATED" "$GEK" explain --format json arch002
assert_rc "explain arch002 json exits 0" 0 "$rc"
if printf '%s' "$json" | python3 -c '
import json, sys
d = json.load(sys.stdin)
assert d["id"] == "ARCH002", d
assert d["name"] == "crossconv", d
assert d["bad_example"] and d["good_example"] and d["reason"] and d["fix"], d
' >/dev/null 2>&1; then
	ok
else
	fail "explain arch002 JSON invalid: $json"
fi

t "explain [ARCH002] --format markdown contains # [ARCH002]"
run_capture out rc run_in "$UNRELATED" "$GEK" explain --format markdown "[ARCH002]"
assert_rc "explain [ARCH002] markdown exits 0" 0 "$rc"
assert_has "markdown heading" "# [ARCH002]" "$out"
assert_has "markdown names crossconv" "crossconv" "$out"

t "explain --list lists all five rules ARCH001-ARCH005"
run_capture out rc run_in "$UNRELATED" "$GEK" explain --list
assert_rc "explain --list exits 0" 0 "$rc"
for id in ARCH001 ARCH002 ARCH003 ARCH004 ARCH005; do
	assert_has "list contains $id" "$id" "$out"
done

t "explain ARCH999 fails closed with exit 2"
run_capture out rc run_in "$UNRELATED" "$GEK" explain ARCH999
assert_rc "unknown rule exits 2" 2 "$rc"
assert_has "unknown rule error" "unknown rule" "$out"

# --- verify_all wiring: v0.4 suite required, missing file fails closed --------

make_verify_sandbox() {
	_root=$1
	mkdir -p "$_root/tests" "$_root/bin" "$_root/examples" \
		"$_root/fixtures/small-cli" "$_root/fixtures/layered-service" \
		"$_root/fixtures/brownfield-legacy" "$_root/fixtures/nonstandard-layout" \
		"$_root/archcheck" "$_root/kit/cmd/gek" \
		"$_root/profiles/minimal" "$_root/profiles/standard" "$_root/profiles/strict"
	cp "$TESTS_DIR/verify_all.sh" "$_root/tests/verify_all.sh"
	: >"$_root/go.mod"
	: >"$_root/kit/cmd/gek/main.go"
	: >"$_root/profiles/minimal/.golangci.yml"
	: >"$_root/profiles/standard/.golangci.yml"
	: >"$_root/profiles/strict/.golangci.yml"
	for s in test_profiles.sh test_s38_semantic.sh test_gate_integrity.sh \
		test_makefile_and_ci.sh test_m6_gek.sh test_m0_reliability.sh \
		test_m1_incremental.sh test_m2_coverage.sh test_m3_policy_and_adoption.sh \
		test_m4_design_quality.sh test_m5_telemetry.sh test_m7_reports.sh test_m8_audit_signals.sh test_e2e_consumer.sh test_brownfield.sh \
		test_negative_safety.sh; do
		printf '#!/bin/sh\nexit 0\n' >"$_root/tests/$s"
		chmod +x "$_root/tests/$s"
	done
	printf '#!/bin/sh\nexit 0\n' >"$_root/bin/go"
	cp "$_root/bin/go" "$_root/bin/golangci-lint"
	chmod +x "$_root/bin/go" "$_root/bin/golangci-lint"
}

SANDBOX="$WORK/verify-sandbox"
make_verify_sandbox "$SANDBOX"
printf '#!/bin/sh\nexit 0\n' >"$SANDBOX/tests/test_v04_release.sh"
chmod +x "$SANDBOX/tests/test_v04_release.sh"

t "verify_all wiring: v0.4 release step runs and passes when suite present"
env PATH="$SANDBOX/bin:$PATH" sh "$SANDBOX/tests/verify_all.sh" >"$WORK/verify-present.log" 2>&1
rc=$?
assert_rc "synthetic verify_all with v0.4 suite exits 0" 0 "$rc"
assert_contains "v0.4 release step passes" "suite: v0.4 release[[:space:]][[:space:]]*PASS" "$(cat "$WORK/verify-present.log")"
assert_has "verify_all reports ALL PASSED" "verify-all: ALL PASSED" "$(cat "$WORK/verify-present.log")"

rm -f "$SANDBOX/tests/test_v04_release.sh"
t "verify_all wiring: missing test_v04_release.sh fails closed with exit 2"
env PATH="$SANDBOX/bin:$PATH" sh "$SANDBOX/tests/verify_all.sh" >"$WORK/verify-missing.log" 2>&1
rc=$?
assert_rc "synthetic verify_all without v0.4 suite exits 2" 2 "$rc"
assert_has "v0.4 release step reported skipped" "suite: v0.4 release" "$(cat "$WORK/verify-missing.log")"
assert_has "skip reason names missing script" "SKIP (test_v04_release.sh missing)" "$(cat "$WORK/verify-missing.log")"
assert_has "verify_all reports INCOMPLETE" "verify-all: INCOMPLETE" "$(cat "$WORK/verify-missing.log")"
assert_lacks "verify_all never reports ALL PASSED" "verify-all: ALL PASSED" "$(cat "$WORK/verify-missing.log")"

summary "v0.4 release"
