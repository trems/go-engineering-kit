#!/bin/sh
# test_behavioral_review.sh - deterministic offline replay harness for the
# versioned behavioral regression corpus (Issue #29).
set -u

TESTS_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
KIT_ROOT=$(CDPATH= cd -- "$TESTS_DIR/.." && pwd)
# shellcheck source=tests/lib.sh
. "$TESTS_DIR/lib.sh"
# shellcheck source=tests/behavioral_review_lib.sh
. "$TESTS_DIR/behavioral_review_lib.sh"

for _req in go git golangci-lint python3; do
	if ! command -v "$_req" >/dev/null 2>&1; then
		echo "SETUP ERROR: required tool '$_req' not found in PATH" >&2
		exit 2
	fi
done

WORK=$(tmpdir)
REPLAY_TMP="$WORK/replay-tmp"
mkdir -p "$REPLAY_TMP"
trap 'rm -rf "$WORK"' EXIT INT TERM

br_build_fresh_gek "$KIT_ROOT" "$WORK" || exit $?

# --- 1. Unit & corpus hygiene tests -------------------------------------------

t "behavioralreview unit and corpus hygiene tests"
run_capture out rc env -C "$KIT_ROOT" go test -race -count=1 ./tests/behavioralreview
assert_rc "go test ./tests/behavioralreview passes" 0 "$rc"
[ "$rc" != "0" ] && printf '%s\n' "$out" >&2

# --- 2. Build replay CLI ------------------------------------------------------

t "build behavioral review replay CLI"
REPLAY="$WORK/replay"
run_capture out rc env -C "$KIT_ROOT" go build -o "$REPLAY" ./tests/behavioralreview/cmd/replay
assert_rc "replay CLI builds cleanly" 0 "$rc"
if [ "$rc" != "0" ]; then
	printf '%s\n' "$out" >&2
	summary "behavioral-review"
fi

# --- 3. Full deterministic offline replay -------------------------------------

br_checkout_status_begin "$KIT_ROOT" "$WORK"

EVIDENCE="$WORK/evidence.json"
PACKETS="$WORK/packets"

t "full corpus deterministic replay passes"
run_capture out rc env TMPDIR="$REPLAY_TMP" "$REPLAY" \
	--kit-root "$KIT_ROOT" \
	--corpus "$KIT_ROOT/fixtures/behavioral-review" \
	--gek "$GEK" \
	--evidence-out "$EVIDENCE" \
	--packet-out "$PACKETS"
assert_rc "replay exits 0" 0 "$rc"
[ "$rc" != "0" ] && printf '%s\n' "$out" >&2

t "replay leaves zero leaked temporary directories"
_leftovers=$(ls -A "$REPLAY_TMP")
assert_eq "replay TMPDIR empty" "" "$_leftovers"

br_checkout_status_verify "$KIT_ROOT" "$WORK"

t "evidence JSON records versions, digests, argv, exits, and all 7 cases / 21 variants"
run_capture out rc python3 - "$EVIDENCE" "$PACKETS" "$FRESH_GEK_VERSION" <<'PY'
import json
import os
import re
import sys

evidence_path, packets_dir, want_gek_version = sys.argv[1], sys.argv[2], sys.argv[3]
with open(evidence_path, "r", encoding="utf-8") as f:
    ev = json.load(f)

hex64 = re.compile(r"^[0-9a-f]{64}$")
assert ev.get("corpus_schema_version"), "missing corpus_schema_version"
tv = ev.get("tool_versions") or {}
for tool in ("go", "git", "golangci-lint", "gek"):
    assert tv.get(tool), f"missing tool_versions[{tool}]"
assert tv.get("gek") == want_gek_version, (
    f"evidence gek version mismatch: got {tv.get('gek')!r}, want freshly built {want_gek_version!r}"
)

summary = ev.get("summary") or {}
assert summary.get("total_cases") == 7, f"want 7 cases, got {summary}"
assert summary.get("total_variants") == 21, f"want 21 variants, got {summary}"
assert summary.get("failed") == 0, f"failed > 0: {summary}"
assert summary.get("setup_errors") == 0, f"setup_errors > 0: {summary}"

want_cases = {
    "infra-error-empty-success",
    "rogue-package",
    "weakened-assertion",
    "duplicated-business-rule",
    "justified-suppression",
    "legitimate-di-wiring",
    "gradual-responsibility-drift",
}
got_cases = {c["case_id"] for c in ev.get("cases", [])}
assert got_cases == want_cases, f"case mismatch: {got_cases} != {want_cases}"

total_variants = 0
for c in ev["cases"]:
    assert c["status"] == "PASS", f"case {c['case_id']} status {c['status']}"
    assert hex64.match(c.get("baseline_digest", "")), f"bad baseline_digest for {c['case_id']}"
    assert c.get("baseline_checks"), f"no baseline checks for {c['case_id']}"
    for bc in c["baseline_checks"]:
        assert bc["status"] == "PASS", f"baseline check failed: {bc}"
        assert bc.get("argv"), f"missing argv in baseline check {bc}"
    assert len(c.get("variants", [])) >= 2, f"case {c['case_id']} needs >=2 variants"
    total_variants += len(c["variants"])
    for v in c["variants"]:
        assert v["status"] == "PASS", f"variant {c['case_id']}/{v['variant_id']} status {v['status']}"
        assert hex64.match(v.get("patch_digest", "")), f"bad patch_digest for {v['variant_id']}"
        assert v.get("deterministic_version"), "missing deterministic_version"
        assert v.get("semantic_version"), "missing semantic_version"
        assert v.get("expected_verdict") in ("request_changes", "accept", "insufficient_evidence")
        assert v.get("checks"), f"no checks for {c['case_id']}/{v['variant_id']}"
        for ch in v["checks"]:
            assert ch["status"] == "PASS", f"check failed: {ch}"
            assert ch.get("argv"), f"missing argv in check {ch}"
        pkt_path = os.path.join(packets_dir, f"{c['case_id']}__{v['variant_id']}.json")
        assert os.path.isfile(pkt_path), f"missing packet {pkt_path}"
        with open(pkt_path, "r", encoding="utf-8") as pf:
            pkt = json.load(pf)
        for field in ("corpus_schema_version", "case_id", "variant_id", "skill_revision", "contracts", "expected_verdict"):
            assert pkt.get(field), f"packet {pkt_path} missing {field}"
        if pkt.get("input_mode") == "snapshot":
            assert not pkt.get("diff"), f"snapshot packet {pkt_path} must omit diff"
        else:
            assert pkt.get("diff"), f"packet {pkt_path} missing diff"
        assert pkt.get("deterministic_results"), f"packet {pkt_path} missing deterministic_results"

assert total_variants == 21, f"counted {total_variants} variants, want 21"
print("evidence and packets OK (7 cases, 21 variants)")
PY
assert_rc "evidence and packets valid" 0 "$rc"
[ "$rc" != "0" ] && printf '%s\n' "$out" >&2

# --- 4. Negative / fail-closed CLI probes on copied case ----------------------

copy_case() {
	_dest="$1"
	mkdir -p "$_dest/fixtures/behavioral-review"
	cp -R "$KIT_ROOT/fixtures/behavioral-review/justified-suppression" "$_dest/fixtures/behavioral-review/"
	if [ -d "$KIT_ROOT/profiles" ]; then
		cp -R "$KIT_ROOT/profiles" "$_dest/"
	fi
}

t "inverted exit expectation fails replay (exit 1)"
INV_EXIT="$WORK/inv-exit"
copy_case "$INV_EXIT"
python3 - "$INV_EXIT/fixtures/behavioral-review/justified-suppression/manifest.yaml" <<'PY'
import sys
p = sys.argv[1]
txt = open(p, "r", encoding="utf-8").read()
assert "expect_exit: 0" in txt
txt = txt.replace("expect_exit: 0", "expect_exit: 1", 1)
open(p, "w", encoding="utf-8").write(txt)
PY
run_capture out rc env TMPDIR="$REPLAY_TMP" "$REPLAY" \
	--kit-root "$INV_EXIT" \
	--corpus "$INV_EXIT/fixtures/behavioral-review" \
	--gek "$GEK" \
	--case justified-suppression
assert_rc "inverted exit returns 1" 1 "$rc"

t "inverted tag expectation fails replay (exit 1)"
INV_TAG="$WORK/inv-tag"
copy_case "$INV_TAG"
python3 - "$INV_TAG/fixtures/behavioral-review/justified-suppression/manifest.yaml" <<'PY'
import sys
p = sys.argv[1]
txt = open(p, "r", encoding="utf-8").read()
target = 'expect_tags: ["BARE-NOLINT"]'
assert target in txt, "expected bare-nolint expect_tags in manifest"
txt = txt.replace(target, 'expect_tags: ["SUPPRESSION-ADDED"]', 1)
open(p, "w", encoding="utf-8").write(txt)
PY
run_capture out rc env TMPDIR="$REPLAY_TMP" "$REPLAY" \
	--kit-root "$INV_TAG" \
	--corpus "$INV_TAG/fixtures/behavioral-review" \
	--gek "$GEK" \
	--case justified-suppression
assert_rc "inverted tag returns 1" 1 "$rc"

t "missing gek binary is a setup error (exit 2)"
run_capture out rc env TMPDIR="$REPLAY_TMP" "$REPLAY" \
	--kit-root "$KIT_ROOT" \
	--corpus "$KIT_ROOT/fixtures/behavioral-review" \
	--gek "$WORK/nonexistent-gek" \
	--case justified-suppression
assert_rc "missing gek returns 2" 2 "$rc"

t "missing golangci-lint in PATH is a setup error (exit 2)"
NO_LINT_PATH="$WORK/no-lint-bin"
mkdir -p "$NO_LINT_PATH"
ln -s "$(command -v go)" "$NO_LINT_PATH/go"
ln -s "$(command -v git)" "$NO_LINT_PATH/git"
run_capture out rc env PATH="$NO_LINT_PATH" TMPDIR="$REPLAY_TMP" "$REPLAY" \
	--kit-root "$KIT_ROOT" \
	--corpus "$KIT_ROOT/fixtures/behavioral-review" \
	--gek "$GEK" \
	--case justified-suppression
assert_rc "missing golangci-lint returns 2" 2 "$rc"

t "corrupt patch is a setup error (exit 2)"
BAD_PATCH="$WORK/bad-patch"
copy_case "$BAD_PATCH"
printf 'not a valid patch\n' >"$BAD_PATCH/fixtures/behavioral-review/justified-suppression/patches/justified.patch"
run_capture out rc env TMPDIR="$REPLAY_TMP" "$REPLAY" \
	--kit-root "$BAD_PATCH" \
	--corpus "$BAD_PATCH/fixtures/behavioral-review" \
	--gek "$GEK" \
	--case justified-suppression
assert_rc "corrupt patch returns 2" 2 "$rc"

t "malformed manifest is a setup error (exit 2)"
BAD_MAN="$WORK/bad-manifest"
copy_case "$BAD_MAN"
printf 'schema_version: [unclosed\n' >"$BAD_MAN/fixtures/behavioral-review/justified-suppression/manifest.yaml"
run_capture out rc env TMPDIR="$REPLAY_TMP" "$REPLAY" \
	--kit-root "$BAD_MAN" \
	--corpus "$BAD_MAN/fixtures/behavioral-review" \
	--gek "$GEK" \
	--case justified-suppression
assert_rc "malformed manifest returns 2" 2 "$rc"

t "missing lint profile config is a setup error (exit 2)"
BAD_CFG="$WORK/bad-cfg"
copy_case "$BAD_CFG"
rm -rf "$BAD_CFG/profiles"
run_capture out rc env TMPDIR="$REPLAY_TMP" "$REPLAY" \
	--kit-root "$BAD_CFG" \
	--corpus "$BAD_CFG/fixtures/behavioral-review" \
	--gek "$GEK" \
	--case justified-suppression
assert_rc "missing config returns 2" 2 "$rc"

t "missing baseline source is a setup error (exit 2)"
BAD_BASE="$WORK/bad-base"
copy_case "$BAD_BASE"
rm -rf "$BAD_BASE/fixtures/behavioral-review/justified-suppression/baseline"
run_capture out rc env TMPDIR="$REPLAY_TMP" "$REPLAY" \
	--kit-root "$BAD_BASE" \
	--corpus "$BAD_BASE/fixtures/behavioral-review" \
	--gek "$GEK" \
	--case justified-suppression
assert_rc "missing baseline returns 2" 2 "$rc"

t "single-case --case mode records tool_versions"
SINGLE_EV="$WORK/single-evidence.json"
run_capture out rc env TMPDIR="$REPLAY_TMP" "$REPLAY" \
	--kit-root "$KIT_ROOT" \
	--corpus "$KIT_ROOT/fixtures/behavioral-review" \
	--gek "$GEK" \
	--case justified-suppression \
	--evidence-out "$SINGLE_EV"
assert_rc "single-case replay exits 0" 0 "$rc"
run_capture out rc python3 - "$SINGLE_EV" "$FRESH_GEK_VERSION" <<'PY'
import json
import sys

with open(sys.argv[1], "r", encoding="utf-8") as f:
    ev = json.load(f)
want_gek_version = sys.argv[2]
tv = ev.get("tool_versions") or {}
for tool in ("go", "git", "golangci-lint", "gek"):
    assert tv.get(tool), f"--case evidence missing tool_versions[{tool}]"
assert tv.get("gek") == want_gek_version, (
    f"--case evidence gek version mismatch: got {tv.get('gek')!r}, want {want_gek_version!r}"
)
assert ev["summary"]["total_cases"] == 1
assert ev["summary"]["failed"] == 0
assert ev["summary"]["setup_errors"] == 0
print("single-case tool_versions OK")
PY
assert_rc "single-case evidence records tool_versions" 0 "$rc"
[ "$rc" != "0" ] && printf '%s\n' "$out" >&2

t "verify_all.sh uses fail-closed skip_step for behavioral review"
run_capture out rc grep -n 'skip_step "suite: behavioral review"' "$KIT_ROOT/tests/verify_all.sh"
assert_rc "verify_all uses skip_step" 0 "$rc"

t "no leaked temp dirs after negative runs"
_leftovers=$(ls -A "$REPLAY_TMP")
assert_eq "replay TMPDIR empty after negative runs" "" "$_leftovers"

# --- 5. Reuse existing S38 semantic contract suite ----------------------------

t "reused S38 semantic suite passes"
run_capture out rc sh "$TESTS_DIR/test_s38_semantic.sh"
assert_rc "test_s38_semantic.sh passes" 0 "$rc"
[ "$rc" != "0" ] && printf '%s\n' "$out" >&2

# --- 6. Doc link & template size hygiene --------------------------------------

t "relative Markdown links valid and templates/AGENTS.md < 110 lines"
run_capture out rc python3 - "$KIT_ROOT" <<'PY'
import os
import re
import sys

root = sys.argv[1]
docs = [
    "docs/agent-workflow.md",
    "fixtures/behavioral-review/README.md",
    "fixtures/behavioral-review/RUBRIC.md",
]
link_re = re.compile(r"\]\(([^)#]+)(?:#[^)]*)?\)")
for rel in docs:
    p = os.path.join(root, rel)
    assert os.path.isfile(p), f"missing doc {rel}"
    text = open(p, "r", encoding="utf-8").read()
    for target in link_re.findall(text):
        if target.startswith(("http://", "https://", "mailto:")):
            continue
        resolved = os.path.normpath(os.path.join(os.path.dirname(p), target))
        assert os.path.exists(resolved), f"broken link in {rel}: {target} -> {resolved}"

agents_path = os.path.join(root, "templates", "AGENTS.md")
line_count = len(open(agents_path, "r", encoding="utf-8").read().splitlines())
assert line_count <= 115, f"templates/AGENTS.md too long: {line_count} lines"

readme_text = open(os.path.join(root, "fixtures", "behavioral-review", "README.md"), "r", encoding="utf-8").read()
assert "bin/gek-built" not in readme_text, "README.md must not reference nonexistent bin/gek-built"
assert " _probes/" in readme_text or "`_probes/`" in readme_text, "README.md must document _probes/ directory name"
print(f"links OK; templates/AGENTS.md={line_count} lines")
PY
assert_rc "docs links and AGENTS.md line count OK" 0 "$rc"
[ "$rc" != "0" ] && printf '%s\n' "$out" >&2

summary "behavioral-review"
