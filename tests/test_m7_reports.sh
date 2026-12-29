#!/bin/sh
# test_m7_reports.sh - M7 (v0.5.0) acceptance suite:
#   1. gek audit --format gitlab|sarif|summary schema + unchanged exit codes
#      (and --report-only), gate-only diff --format summary, --dir repo-relative
#      paths, clean-module empty reports.
#   2. End-to-end offline synthetic replay: real `gek audit --format json`
#      reports compared with `gek compare` (line shift, rename, duplicate
#      removal, new finding, and every non-comparable fail-closed case).
#   3. verify_all.sh wiring: missing test_m7_reports.sh must SKIP -> exit 2.
set -u

TESTS_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
KIT_ROOT=$(CDPATH= cd -- "$TESTS_DIR/.." && pwd)
# shellcheck source=tests/lib.sh
. "$TESTS_DIR/lib.sh"

command -v go >/dev/null 2>&1 || { echo "go not found in PATH" >&2; exit 2; }
command -v golangci-lint >/dev/null 2>&1 || { echo "golangci-lint not found in PATH" >&2; exit 2; }
command -v python3 >/dev/null 2>&1 || { echo "python3 not found in PATH" >&2; exit 2; }

WORK=$(mktemp -d "${TMPDIR:-/tmp}/go-kit-m7.XXXXXX")
trap 'rm -rf "$WORK"' EXIT INT TERM

BIN="$WORK/bin"
mkdir -p "$BIN"
(cd "$KIT_ROOT" && go build -o "$BIN/gek" ./kit/cmd/gek) || {
	echo "failed to build gek" >&2
	exit 2
}
(cd "$KIT_ROOT/archcheck" && go build -o "$BIN/archcheck" ./cmd/archcheck) || {
	echo "failed to build archcheck" >&2
	exit 2
}
GEK="$BIN/gek"
ARCHCHECK="$BIN/archcheck"
PATH="$BIN:$PATH"
export PATH

# --- JSON/text validators -----------------------------------------------------

cat >"$WORK/validate.py" <<'PY'
import json
import re
import sys

HEX64 = re.compile(r"^[0-9a-f]{64}$")


def die(msg):
    print(msg)
    sys.exit(1)


mode = sys.argv[1]
path = sys.argv[2]
with open(path) as f:
    raw = f.read()

if mode == "summary":
    if "# gek audit summary" not in raw:
        die("missing '# gek audit summary'")
    if "comparison: unavailable" not in raw:
        die("missing 'comparison: unavailable'")
    if not re.search(r"\*\*Findings:\*\* \d+ total — \d+ blocking, \d+ advisory, \d+ audit", raw):
        die("missing findings counts line")
    sys.exit(0)

try:
    d = json.loads(raw)
except Exception as e:
    die(f"invalid JSON: {e}")


def sarif_envelope(doc):
    if not isinstance(doc, dict):
        die("sarif root must be an object")
    if doc.get("version") != "2.1.0":
        die(f"version={doc.get('version')!r}, want 2.1.0")
    if not doc.get("$schema"):
        die("missing $schema")
    runs = doc.get("runs")
    if not isinstance(runs, list) or not runs:
        die("runs must be a non-empty list")
    run = runs[0]
    if not isinstance(run, dict):
        die("runs[0] must be an object")
    driver = ((run.get("tool") or {}).get("driver") or {})
    rules = driver.get("rules")
    if not isinstance(rules, list):
        die("tool.driver.rules must be a list")
    results = run.get("results")
    if not isinstance(results, list):
        die("runs[0].results must be a list")
    ids = []
    for r in rules:
        if not isinstance(r, dict) or not r.get("id"):
            die(f"bad rule: {r!r}")
        ids.append(r["id"])
    if len(ids) != len(set(ids)):
        die(f"driver.rules not deduplicated: {ids}")
    return rules, results, ids


if mode == "gitlab":
    prefix = sys.argv[3] if len(sys.argv) > 3 else None
    if not isinstance(d, list):
        die("gitlab report must be a JSON array")
    if not d:
        die("gitlab report must be non-empty for legacy debt")
    for i, item in enumerate(d):
        if not isinstance(item, dict):
            die(f"item {i} is not an object")
        for k in ("description", "check_name", "fingerprint", "severity", "location"):
            if k not in item:
                die(f"item {i} missing {k}")
        if not isinstance(item["description"], str) or not item["description"].strip():
            die(f"item {i} has empty description")
        if not isinstance(item["check_name"], str) or not item["check_name"].strip():
            die(f"item {i} has empty check_name")
        if not isinstance(item["fingerprint"], str) or not HEX64.match(item["fingerprint"]):
            die(f"item {i} invalid fingerprint {item['fingerprint']!r}")
        if item["severity"] not in ("critical", "minor", "info"):
            die(f"item {i} invalid severity {item['severity']!r}")
        loc = item["location"]
        if not isinstance(loc, dict):
            die(f"item {i} location is not an object")
        p = loc.get("path")
        if not isinstance(p, str) or not p.strip():
            die(f"item {i} invalid location.path")
        if prefix and not p.startswith(prefix):
            die(f"item {i} path {p!r} does not start with {prefix!r}")
        lines = loc.get("lines")
        if not isinstance(lines, dict):
            die(f"item {i} missing location.lines")
        b = lines.get("begin")
        if not isinstance(b, int) or b < 1:
            die(f"item {i} invalid location.lines.begin {b!r}")

elif mode == "gitlab-empty":
    if d != []:
        die(f"want [], got {d!r}")

elif mode == "sarif":
    prefix = sys.argv[3] if len(sys.argv) > 3 else None
    rules, results, ids = sarif_envelope(d)
    if not rules:
        die("driver.rules must be non-empty for legacy debt")
    if not results:
        die("results must be non-empty for legacy debt")
    for i, res in enumerate(results):
        if not isinstance(res, dict):
            die(f"result {i} is not an object")
        for k in ("ruleId", "level", "message", "locations", "partialFingerprints"):
            if k not in res:
                die(f"result {i} missing {k}")
        if res["level"] not in ("error", "warning", "note"):
            die(f"result {i} invalid level {res['level']!r}")
        msg = res["message"]
        if not isinstance(msg, dict) or not isinstance(msg.get("text"), str) or not msg["text"].strip():
            die(f"result {i} invalid message.text")
        locs = res["locations"]
        if not isinstance(locs, list) or not locs:
            die(f"result {i} locations must be a non-empty list")
        try:
            uri = locs[0]["physicalLocation"]["artifactLocation"]["uri"]
        except Exception:
            die(f"result {i} missing physicalLocation.artifactLocation.uri")
        if not isinstance(uri, str) or not uri.strip():
            die(f"result {i} empty artifactLocation.uri")
        if prefix and not uri.startswith(prefix):
            die(f"result {i} uri {uri!r} does not start with {prefix!r}")
        fp = res["partialFingerprints"]
        if not isinstance(fp, dict) or not isinstance(fp.get("gek/v1"), str) or not HEX64.match(fp["gek/v1"]):
            die(f"result {i} invalid partialFingerprints['gek/v1']")
        if res["ruleId"] not in ids:
            die(f"result {i} ruleId {res['ruleId']!r} not in driver.rules")
    result_ids = {r["ruleId"] for r in results}
    if set(ids) != result_ids or len(ids) != len(result_ids):
        die(f"rules {ids} not deduplicated to result ruleIds {sorted(result_ids)}")

elif mode == "sarif-empty":
    rules, results, ids = sarif_envelope(d)
    if results != []:
        die(f"want results [], got {results!r}")
    if rules != []:
        die(f"want rules [], got {rules!r}")

elif mode == "evidence":
    want_count = int(sys.argv[3]) if len(sys.argv) > 3 else None
    if d.get("command") != "audit":
        die(f"command={d.get('command')!r}, want audit")
    if d.get("complete") is not True:
        die(f"complete={d.get('complete')!r}, want true")
    cd = d.get("config_digests")
    if not isinstance(cd, dict) or not cd:
        die("config_digests must be a non-empty object")
    for k, v in cd.items():
        if not isinstance(k, str) or not k.strip() or not isinstance(v, str) or not HEX64.match(v):
            die(f"invalid config_digests entry {k!r}: {v!r}")
    pd = d.get("policy_digest")
    if not isinstance(pd, str) or not HEX64.match(pd):
        die(f"invalid policy_digest {pd!r}")
    vers = d.get("versions")
    if not isinstance(vers, dict):
        die("versions must be an object")
    for key in ("gek", "gek_commit", "go", "go_platform", "cgo_enabled", "golangci-lint"):
        if not isinstance(vers.get(key), str) or not vers[key].strip():
            die(f"versions={vers!r} missing non-empty {key!r}")
    if want_count is not None:
        n = len(d.get("findings") or [])
        if n != want_count:
            die(f"findings count={n}, want {want_count}")

elif mode == "compare":
    want = {}
    for kv in sys.argv[3].split(","):
        k, v = kv.split("=", 1)
        want[k] = int(v)
    if d.get("comparable") is not True:
        die(f"comparable={d.get('comparable')!r}, reasons={d.get('reasons')!r}")
    if d.get("reasons"):
        die(f"comparable report must not carry reasons: {d.get('reasons')!r}")
    for key in ("new", "fixed", "existing"):
        if not isinstance(d.get(key), list):
            die(f"{key} must be a list")
        if len(d[key]) != want[key]:
            die(f"{key}={len(d[key])}, want {want[key]}")

elif mode == "unavailable":
    substr = sys.argv[3] if len(sys.argv) > 3 else None
    if d.get("comparable") is not False:
        die(f"comparable={d.get('comparable')!r}, want false")
    reasons = d.get("reasons")
    if not isinstance(reasons, list) or not reasons or not all(isinstance(r, str) and r.strip() for r in reasons):
        die(f"reasons must be a non-empty list of strings, got {reasons!r}")
    for key in ("new", "fixed", "existing"):
        if d.get(key) != []:
            die(f"{key} must be an empty list, got {d.get(key)!r}")
    if substr and not any(substr in r for r in reasons):
        die(f"no reason contains {substr!r}: {reasons!r}")

else:
    die(f"unknown validator mode {mode!r}")
PY

pycheck() {
	_pc_name=$1
	shift
	t "$_pc_name"
	if _pc_out=$(python3 "$WORK/validate.py" "$@" 2>&1); then
		ok
	else
		fail "$_pc_name: $_pc_out"
	fi
}

# --- 1. Format parsing & unchanged gate exit codes ----------------------------

BF="$WORK/brownfield"
cp -R "$KIT_ROOT/fixtures/brownfield-legacy" "$BF"
(cd "$BF" && git init -q . && git add -A && git -c user.email=t@t -c user.name=t commit -qm init) || {
	echo "failed to prepare brownfield repo" >&2
	exit 2
}

"$GEK" audit --dir "$BF" --profile minimal --format text >"$WORK/bf-text.out" 2>"$WORK/bf-text.err"
TEXT_RC=$?
"$GEK" audit --dir "$BF" --profile minimal --format gitlab >"$WORK/bf-gitlab.json" 2>"$WORK/bf-gitlab.err"
GITLAB_RC=$?
"$GEK" audit --dir "$BF" --profile minimal --format gitlab --report-only >"$WORK/bf-gitlab-ro.json" 2>"$WORK/bf-gitlab-ro.err"
GITLAB_RO_RC=$?
"$GEK" audit --dir "$BF" --profile minimal --format sarif >"$WORK/bf-sarif.json" 2>"$WORK/bf-sarif.err"
SARIF_RC=$?
"$GEK" audit --dir "$BF" --profile minimal --format sarif --report-only >"$WORK/bf-sarif-ro.json" 2>"$WORK/bf-sarif-ro.err"
SARIF_RO_RC=$?
"$GEK" audit --dir "$BF" --profile minimal --format summary >"$WORK/bf-summary.md" 2>"$WORK/bf-summary.err"
SUMMARY_RC=$?
"$GEK" audit --dir "$BF" --profile minimal --format summary --report-only >"$WORK/bf-summary-ro.md" 2>"$WORK/bf-summary-ro.err"
SUMMARY_RO_RC=$?

pycheck "gitlab: valid JSON array with required schema keys" gitlab "$WORK/bf-gitlab.json"
t "gitlab: exit code unchanged from text (1) and --report-only exits 0"
assert_rc "text exit" 1 "$TEXT_RC"
assert_rc "gitlab exit" 1 "$GITLAB_RC"
assert_rc "gitlab --report-only exit" 0 "$GITLAB_RO_RC"
if [ -s "$WORK/bf-gitlab-ro.json" ]; then ok; else fail "gitlab --report-only emitted no report"; fi

pycheck "sarif: valid SARIF 2.1.0 with deduplicated rules and result fields" sarif "$WORK/bf-sarif.json"
t "sarif: exit code unchanged from text (1) and --report-only exits 0"
assert_rc "sarif exit" 1 "$SARIF_RC"
assert_rc "sarif --report-only exit" 0 "$SARIF_RO_RC"
if [ -s "$WORK/bf-sarif-ro.json" ]; then ok; else fail "sarif --report-only emitted no report"; fi

pycheck "summary: concise Markdown summary with counts and unavailable comparison" summary "$WORK/bf-summary.md"
t "summary: exit code unchanged from text (1) and --report-only exits 0"
assert_rc "summary exit" 1 "$SUMMARY_RC"
assert_rc "summary --report-only exit" 0 "$SUMMARY_RO_RC"
if [ -s "$WORK/bf-summary-ro.md" ]; then ok; else fail "summary --report-only emitted no report"; fi

# Gate-only edit: diff --format summary must include gate findings.
GATE="$WORK/gate"
mkdir -p "$GATE"
printf 'module example.com/m7gate\n\ngo 1.26.0\n' >"$GATE/go.mod"
cat >"$GATE/main.go" <<'EOF'
package main

func main() {}
EOF
cp "$KIT_ROOT/profiles/minimal/.golangci.yml" "$GATE/.golangci.yml"
(cd "$GATE" && git init -q . && git add -A && git -c user.email=t@t -c user.name=t commit -qm init) || {
	echo "failed to prepare gate repo" >&2
	exit 2
}
printf '\n# gate comment tweak\n' >>"$GATE/.golangci.yml"
(cd "$GATE" && "$GEK" diff --base HEAD --format summary >"$WORK/gate-summary.md" 2>"$WORK/gate-summary.err")
GATE_SUMMARY_RC=$?
GATE_SUMMARY=$(cat "$WORK/gate-summary.md")
t "diff summary on gate-file edit includes GATE-CONFIG gate finding"
assert_rc "gate-only diff summary exit" 0 "$GATE_SUMMARY_RC"
assert_contains "diff summary heading" "# gek diff summary" "$GATE_SUMMARY"
assert_contains "diff summary gate section" "Gate integrity" "$GATE_SUMMARY"
assert_contains "diff summary GATE-CONFIG" "GATE-CONFIG" "$GATE_SUMMARY"

# Gate findings carry no linter text; the machine formats must still emit a
# non-empty human message (SARIF message.text / GitLab description).
(cd "$GATE" && "$GEK" diff --base HEAD --format sarif >"$WORK/gate-sarif.json" 2>"$WORK/gate-sarif.err")
GATE_SARIF_RC=$?
(cd "$GATE" && "$GEK" diff --base HEAD --format gitlab >"$WORK/gate-gitlab.json" 2>"$WORK/gate-gitlab.err")
GATE_GITLAB_RC=$?
t "gate-only diff: sarif and gitlab exit 0"
assert_rc "gate-only diff sarif exit" 0 "$GATE_SARIF_RC"
assert_rc "gate-only diff gitlab exit" 0 "$GATE_GITLAB_RC"
pycheck "gate-only diff sarif: gate findings carry non-empty message.text" sarif "$WORK/gate-sarif.json"
pycheck "gate-only diff gitlab: gate findings carry non-empty description" gitlab "$WORK/gate-gitlab.json"

# --dir subproject paths must be repo-relative (prefixed with sub/).
SUBPROJ="$WORK/repo"
mkdir -p "$SUBPROJ/sub"
cp -R "$KIT_ROOT/fixtures/brownfield-legacy/." "$SUBPROJ/sub/"
(cd "$SUBPROJ" && git init -q . && git add -A && git -c user.email=t@t -c user.name=t commit -qm init) || {
	echo "failed to prepare subproject repo" >&2
	exit 2
}
(cd "$SUBPROJ" && "$GEK" audit --dir sub --profile minimal --format gitlab >"$WORK/sub-gitlab.json" 2>"$WORK/sub-gitlab.err")
SUB_GITLAB_RC=$?
(cd "$SUBPROJ" && "$GEK" audit --dir sub --profile minimal --format sarif >"$WORK/sub-sarif.json" 2>"$WORK/sub-sarif.err")
SUB_SARIF_RC=$?
t "audit --dir sub: exit codes stay 1 for legacy debt"
assert_rc "sub gitlab exit" 1 "$SUB_GITLAB_RC"
assert_rc "sub sarif exit" 1 "$SUB_SARIF_RC"
pycheck "audit --dir sub gitlab paths start with sub/" gitlab "$WORK/sub-gitlab.json" "sub/"
pycheck "audit --dir sub sarif paths start with sub/" sarif "$WORK/sub-sarif.json" "sub/"

# Clean module with zero findings.
CLEAN="$WORK/clean"
mkdir -p "$CLEAN"
printf 'module example.com/m7clean\n\ngo 1.26.0\n' >"$CLEAN/go.mod"
cat >"$CLEAN/main.go" <<'EOF'
package main

func Add(a, b int) int { return a + b }

func main() { _ = Add(1, 2) }
EOF
cp "$KIT_ROOT/profiles/minimal/.golangci.yml" "$CLEAN/.golangci.yml"
(cd "$CLEAN" && git init -q . && git add -A && git -c user.email=t@t -c user.name=t commit -qm init) || {
	echo "failed to prepare clean repo" >&2
	exit 2
}
"$GEK" audit --dir "$CLEAN" --profile minimal --format gitlab >"$WORK/clean-gitlab.json" 2>"$WORK/clean-gitlab.err"
CLEAN_GITLAB_RC=$?
"$GEK" audit --dir "$CLEAN" --profile minimal --format sarif >"$WORK/clean-sarif.json" 2>"$WORK/clean-sarif.err"
CLEAN_SARIF_RC=$?
t "clean module: exit 0 for gitlab and sarif"
assert_rc "clean gitlab exit" 0 "$CLEAN_GITLAB_RC"
assert_rc "clean sarif exit" 0 "$CLEAN_SARIF_RC"
assert_eq "clean gitlab is []" "[]" "$(cat "$WORK/clean-gitlab.json")"
pycheck "clean gitlab parses as []" gitlab-empty "$WORK/clean-gitlab.json"
pycheck "clean sarif has empty envelope (results: [], rules: [])" sarif-empty "$WORK/clean-sarif.json"

# --- 2. End-to-end offline synthetic replay (real audit JSON + compare) ------

SYN="$WORK/syn"
mkdir -p "$SYN"
printf 'module example.com/m7syn\n\ngo 1.26.0\n' >"$SYN/go.mod"
cp "$KIT_ROOT/profiles/standard/.golangci.yml" "$SYN/.golangci.yml"
cat >"$SYN/a.go" <<'EOF'
package main

import "os"

func openA() {
	f, _ := os.Open("a")
	f.Close()
	f.Close()
}

func main() { openA(); useB() }
EOF
cat >"$SYN/b.go" <<'EOF'
package main

func ineff() int {
	x := 1
	x = 2
	return x
}

func useB() { _ = ineff() }
EOF
(cd "$SYN" && git init -q . && git add -A && git -c user.email=t@t -c user.name=t commit -qm init) || {
	echo "failed to prepare synthetic repo" >&2
	exit 2
}

audit_to() {
	_af=$1
	shift
	(cd "$SYN" && "$GEK" audit --dir . --profile standard --format json "$@") >"$_af" 2>"$_af.err"
}

audit_to "$WORK/r1.json"
R1_RC=$?
t "r1 baseline audit exits 1 with findings"
assert_rc "r1 exit" 1 "$R1_RC"
pycheck "r1 report evidence (complete, digests, versions, 3 findings)" evidence "$WORK/r1.json" 3

# r2: line shift (prepend 10 comment lines to a.go).
cp "$SYN/a.go" "$WORK/a.go.r1"
{
	cat <<'EOF'
// shift line 1
// shift line 2
// shift line 3
// shift line 4
// shift line 5
// shift line 6
// shift line 7
// shift line 8
// shift line 9
// shift line 10
EOF
	cat "$WORK/a.go.r1"
} >"$SYN/a.go"
audit_to "$WORK/r2.json"
R2_RC=$?
"$GEK" compare --baseline "$WORK/r1.json" --current "$WORK/r2.json" --format json >"$WORK/cmp12.json" 2>"$WORK/cmp12.err"
CMP12_RC=$?
t "r2 line shift: compare exits 0"
assert_rc "r2 audit exit" 1 "$R2_RC"
assert_rc "compare r1->r2 exit" 0 "$CMP12_RC"
pycheck "r2 line shift: comparable, new=0, fixed=0, existing=3 (matches r1)" compare "$WORK/cmp12.json" "new=0,fixed=0,existing=3"

# r3: rename b.go -> b_renamed.go.
mv "$SYN/b.go" "$SYN/b_renamed.go"
audit_to "$WORK/r3.json"
R3_RC=$?
"$GEK" compare --baseline "$WORK/r1.json" --current "$WORK/r3.json" --rename b.go=b_renamed.go --format json >"$WORK/cmp13r.json" 2>"$WORK/cmp13r.err"
CMP13R_RC=$?
"$GEK" compare --baseline "$WORK/r1.json" --current "$WORK/r3.json" --format json >"$WORK/cmp13.json" 2>"$WORK/cmp13.err"
CMP13_RC=$?
t "r3 rename: compare exits 0 with and without --rename"
assert_rc "r3 audit exit" 1 "$R3_RC"
assert_rc "compare r1->r3 --rename exit" 0 "$CMP13R_RC"
assert_rc "compare r1->r3 without rename exit" 0 "$CMP13_RC"
pycheck "r3 rename with --rename: comparable, new=0, fixed=0, existing=3" compare "$WORK/cmp13r.json" "new=0,fixed=0,existing=3"
pycheck "r3 rename without --rename: comparable, new=1, fixed=1 (documented limitation)" compare "$WORK/cmp13.json" "new=1,fixed=1,existing=2"

# r4: remove 1 of the 2 identical f.Close() calls in a.go.
python3 - "$SYN/a.go" <<'PY'
import sys

p = sys.argv[1]
s = open(p).read()
needle = "\tf.Close()\n"
if needle not in s:
    raise SystemExit("missing f.Close() line in a.go")
open(p, "w").write(s.replace(needle, "", 1))
PY
audit_to "$WORK/r4.json"
R4_RC=$?
"$GEK" compare --baseline "$WORK/r1.json" --current "$WORK/r4.json" --rename b.go=b_renamed.go --format json >"$WORK/cmp14.json" 2>"$WORK/cmp14.err"
CMP14_RC=$?
t "r4 duplicate removed: compare exits 0"
assert_rc "r4 audit exit" 1 "$R4_RC"
assert_rc "compare r1->r4 exit" 0 "$CMP14_RC"
pycheck "r4 duplicate removed: new=0, fixed=1, existing=2 (multiset duplicate handling)" compare "$WORK/cmp14.json" "new=0,fixed=1,existing=2"
pycheck "r4 report evidence (2 findings)" evidence "$WORK/r4.json" 2

# r5: add a new unchecked error in c.go.
cat >"$SYN/c.go" <<'EOF'
package main

import "os"

func init() {
	h, _ := os.Open("c")
	h.Close()
}
EOF
audit_to "$WORK/r5.json"
R5_RC=$?
"$GEK" compare --baseline "$WORK/r4.json" --current "$WORK/r5.json" --format json >"$WORK/cmp45.json" 2>"$WORK/cmp45.err"
CMP45_RC=$?
t "r5 new finding: compare exits 0"
assert_rc "r5 audit exit" 1 "$R5_RC"
assert_rc "compare r4->r5 exit" 0 "$CMP45_RC"
pycheck "r5 new finding: new=1, fixed=0, existing=2" compare "$WORK/cmp45.json" "new=1,fixed=0,existing=2"
pycheck "r5 report evidence (3 findings)" evidence "$WORK/r5.json" 3
pycheck "r2 report evidence (3 findings)" evidence "$WORK/r2.json" 3
pycheck "r3 report evidence (3 findings)" evidence "$WORK/r3.json" 3

# --- 2b. Non-comparable fail-closed cases (never fabricate counts) ------------

# 1. Different --tags.
(cd "$SYN" && "$GEK" audit --dir . --profile standard --tags integration --format json) >"$WORK/cur-tags.json" 2>"$WORK/cur-tags.err"
CUR_TAGS_RC=$?
"$GEK" compare --baseline "$WORK/r1.json" --current "$WORK/cur-tags.json" --format json >"$WORK/cmp-tags.json" 2>"$WORK/cmp-tags.err"
CMP_TAGS_RC=$?
t "non-comparable: different --tags exits 0 but reports unavailable"
assert_rc "tags audit exit" 1 "$CUR_TAGS_RC"
assert_rc "compare tags exit" 0 "$CMP_TAGS_RC"
pycheck "different --tags: comparable=false, empty arrays, tags reason" unavailable "$WORK/cmp-tags.json" "tags mismatch"

# 2. Different --profile.
(cd "$SYN" && "$GEK" audit --dir . --profile strict --format json) >"$WORK/cur-strict.json" 2>"$WORK/cur-strict.err"
CUR_STRICT_RC=$?
"$GEK" compare --baseline "$WORK/r1.json" --current "$WORK/cur-strict.json" --format json >"$WORK/cmp-strict.json" 2>"$WORK/cmp-strict.err"
CMP_STRICT_RC=$?
t "non-comparable: different --profile exits 0 but reports unavailable"
assert_rc "strict audit exit" 1 "$CUR_STRICT_RC"
assert_rc "compare strict exit" 0 "$CMP_STRICT_RC"
pycheck "different --profile: comparable=false, empty arrays, profile reason" unavailable "$WORK/cmp-strict.json" "profile mismatch"

# 3. Single-byte change to local .golangci.yml changes config_digests.
cp "$SYN/.golangci.yml" "$WORK/config.bak"
python3 - "$SYN/.golangci.yml" <<'PY'
import sys

p = sys.argv[1]
s = open(p).read()
t = s.replace("STANDARD", "sTANDARD", 1)
if s == t or len(s) != len(t) or sum(a != b for a, b in zip(s, t)) != 1:
    raise SystemExit("config single-byte mutation failed")
open(p, "w").write(t)
PY
(cd "$SYN" && "$GEK" audit --dir . --profile standard --format json) >"$WORK/cur-cfg.json" 2>"$WORK/cur-cfg.err"
CUR_CFG_RC=$?
cp "$WORK/config.bak" "$SYN/.golangci.yml"
"$GEK" compare --baseline "$WORK/r1.json" --current "$WORK/cur-cfg.json" --format json >"$WORK/cmp-cfg.json" 2>"$WORK/cmp-cfg.err"
CMP_CFG_RC=$?
t "non-comparable: local config digest change exits 0 but reports unavailable"
assert_rc "config-changed audit exit" 1 "$CUR_CFG_RC"
assert_rc "compare config exit" 0 "$CMP_CFG_RC"
pycheck "single-byte config change: comparable=false, config_digests reason" unavailable "$WORK/cmp-cfg.json" "config_digests mismatch"

# 4. Incremental diff JSON is not an audit report -> rejected.
(cd "$SYN" && "$GEK" diff --base HEAD --dir . --profile standard --format json) >"$WORK/diff.json" 2>"$WORK/diff.err"
DIFF_RC=$?
"$GEK" compare --baseline "$WORK/r1.json" --current "$WORK/diff.json" --format json >"$WORK/cmp-diff.json" 2>"$WORK/cmp-diff.err"
CMP_DIFF_RC=$?
t "non-comparable: incremental diff report is rejected"
assert_nonzero "diff report has findings (exit non-zero)" "$DIFF_RC"
assert_rc "compare vs diff exit" 0 "$CMP_DIFF_RC"
pycheck "incremental diff vs audit: comparable=false, audit-only reason" unavailable "$WORK/cmp-diff.json" "only complete audit reports are comparable"

# 5. Tampered reports must be unavailable (complete=false / missing evidence).
python3 - "$WORK/r1.json" "$WORK/r1-nocomplete.json" "$WORK/r1-nopolicy.json" "$WORK/r1-nover.json" <<'PY'
import json
import sys

src = json.load(open(sys.argv[1]))

no_complete = json.loads(json.dumps(src))
no_complete["complete"] = False
json.dump(no_complete, open(sys.argv[2], "w"), indent=2)

no_policy = json.loads(json.dumps(src))
no_policy.pop("policy_digest", None)
json.dump(no_policy, open(sys.argv[3], "w"), indent=2)

no_ver = json.loads(json.dumps(src))
no_ver["versions"].pop("golangci-lint", None)
json.dump(no_ver, open(sys.argv[4], "w"), indent=2)
PY
"$GEK" compare --baseline "$WORK/r1-nocomplete.json" --current "$WORK/r2.json" --format json >"$WORK/cmp-nocomplete.json" 2>"$WORK/cmp-nocomplete.err"
CMP_NOCOMPLETE_RC=$?
"$GEK" compare --baseline "$WORK/r1-nopolicy.json" --current "$WORK/r2.json" --format json >"$WORK/cmp-nopolicy.json" 2>"$WORK/cmp-nopolicy.err"
CMP_NOPOLICY_RC=$?
"$GEK" compare --baseline "$WORK/r1-nover.json" --current "$WORK/r2.json" --format json >"$WORK/cmp-nover.json" 2>"$WORK/cmp-nover.err"
CMP_NOVER_RC=$?
t "non-comparable: tampered reports exit 0 but report unavailable"
assert_rc "compare complete=false exit" 0 "$CMP_NOCOMPLETE_RC"
assert_rc "compare missing policy_digest exit" 0 "$CMP_NOPOLICY_RC"
assert_rc "compare missing golangci-lint version exit" 0 "$CMP_NOVER_RC"
pycheck "tampered complete=false: comparable=false, empty arrays, complete reason" unavailable "$WORK/cmp-nocomplete.json" "complete"
pycheck "tampered missing policy_digest: comparable=false, empty arrays, policy reason" unavailable "$WORK/cmp-nopolicy.json" "policy_digest missing"
pycheck "tampered missing golangci-lint version: comparable=false, empty arrays, version reason" unavailable "$WORK/cmp-nover.json" "golangci-lint"

# 5b. gek_commit / go_platform comparability evidence (P1-2): missing values
# fail closed, and tampered/mismatched values are never comparable.
python3 - "$WORK/r1.json" "$WORK/r2.json" <<'PY'
import json
import sys

r1 = json.load(open(sys.argv[1]))
r2 = json.load(open(sys.argv[2]))

variants = {
    "nocommit": (r1, {"pop": "gek_commit"}),
    "noplatform": (r1, {"pop": "go_platform"}),
    "badcommit": (r2, {"set": ("gek_commit", "tampered-commit")}),
    "badplatform": (r2, {"set": ("go_platform", "tampered/platform")}),
}
for suffix, (src, op) in variants.items():
    doc = json.loads(json.dumps(src))
    if "pop" in op:
        doc["versions"].pop(op["pop"], None)
    else:
        k, v = op["set"]
        doc["versions"][k] = v
    json.dump(doc, open(f"{sys.argv[1]}.{suffix}", "w"), indent=2)
PY
for v in nocommit badcommit; do
	"$GEK" compare --baseline "$WORK/r1.json.$v" --current "$WORK/r2.json" --format json >"$WORK/cmp-$v.json" 2>"$WORK/cmp-$v.err"
	assert_rc "compare $v exit" 0 "$?"
	pycheck "tampered $v: comparable=false with gek_commit reason" unavailable "$WORK/cmp-$v.json" "gek_commit"
done
for v in noplatform badplatform; do
	"$GEK" compare --baseline "$WORK/r1.json.$v" --current "$WORK/r2.json" --format json >"$WORK/cmp-$v.json" 2>"$WORK/cmp-$v.err"
	assert_rc "compare $v exit" 0 "$?"
	pycheck "tampered $v: comparable=false with go_platform reason" unavailable "$WORK/cmp-$v.json" "go_platform"
done

# 5c. Effective build context (Codex P1 #1): go_platform/cgo_enabled must come
# from `go env` (GOOS/GOARCH/CGO_ENABLED of the analyzed tree), so the same
# tree audited under a different build target or cgo toggle is never
# comparable and never reports phantom "fixed" findings.

HOST_OS=$(go env GOOS)
HOST_ARCH=$(go env GOARCH)
if [ "$HOST_OS" = "darwin" ]; then
	X_OS=linux; X_ARCH=amd64
else
	X_OS=darwin; X_ARCH=arm64
fi

audit_env_to() {
	_ae_file=$1
	shift
	# shellcheck disable=SC2086
	(cd "$SYN" && env "$@" "$GEK" audit --dir . --profile standard --format json) >"$_ae_file" 2>"$_ae_file.err"
	_AE_RC=$?
	return "$_AE_RC"
}

audit_env_to "$WORK/plat-native.json" CGO_ENABLED=0
PLAT_NATIVE_RC=$?
audit_env_to "$WORK/plat-cross.json" CGO_ENABLED=0 GOOS="$X_OS" GOARCH="$X_ARCH"
PLAT_CROSS_RC=$?
python3 - "$WORK/plat-native.json" "$WORK/plat-cross.json" "$X_OS" "$X_ARCH" <<'PY'
import json
import sys

native = json.load(open(sys.argv[1]))
cross = json.load(open(sys.argv[2]))
np = native.get("versions", {}).get("go_platform")
cp = cross.get("versions", {}).get("go_platform")
if cp != f"{sys.argv[3]}/{sys.argv[4]}":
    raise SystemExit(f"cross go_platform={cp!r}, want the {sys.argv[3]}/{sys.argv[4]} target")
if np == cp:
    raise SystemExit(f"go_platform must differ across build targets, both={np!r}")
PY
"$GEK" compare --baseline "$WORK/plat-native.json" --current "$WORK/plat-cross.json" --format json >"$WORK/cmp-plat.json" 2>"$WORK/cmp-plat.err"
CMP_PLAT_RC=$?
t "non-comparable: cross-target audit of the same tree exits 0 but reports unavailable"
assert_rc "plat native audit exit" 1 "$PLAT_NATIVE_RC"
assert_rc "plat cross audit exit" 1 "$PLAT_CROSS_RC"
assert_rc "compare cross-target exit" 0 "$CMP_PLAT_RC"
pycheck "cross-target same tree: comparable=false, empty arrays, go_platform reason" unavailable "$WORK/cmp-plat.json" "go_platform"

audit_env_to "$WORK/cgo1.json" CGO_ENABLED=1
CGO1_RC=$?
audit_env_to "$WORK/cgo0.json" CGO_ENABLED=0
CGO0_RC=$?
python3 - "$WORK/cgo1.json" "$WORK/cgo0.json" <<'PY'
import json
import sys

one = json.load(open(sys.argv[1]))
zero = json.load(open(sys.argv[2]))
c1 = one.get("versions", {}).get("cgo_enabled")
c0 = zero.get("versions", {}).get("cgo_enabled")
if (c1, c0) != ("1", "0"):
    raise SystemExit(f"cgo_enabled must be 1 vs 0, got {c1!r} vs {c0!r}")
PY
"$GEK" compare --baseline "$WORK/cgo1.json" --current "$WORK/cgo0.json" --format json >"$WORK/cmp-cgo.json" 2>"$WORK/cmp-cgo.err"
CMP_CGO_RC=$?
t "non-comparable: cgo toggle on the same tree exits 0 but reports unavailable"
assert_rc "cgo1 audit exit" 1 "$CGO1_RC"
assert_rc "cgo0 audit exit" 1 "$CGO0_RC"
assert_rc "compare cgo toggle exit" 0 "$CMP_CGO_RC"
pycheck "cgo toggle same tree: comparable=false, empty arrays, cgo_enabled reason" unavailable "$WORK/cmp-cgo.json" "cgo_enabled"

# 5d. Incomplete findings (Codex P1 #2): a stripped, null, or emptied findings
# array must make the comparison unavailable with concrete reasons and no
# fabricated delta — even when summary/tool_stats still claim the findings.
python3 - "$WORK/r1.json" <<'PY'
import json
import sys

src = json.load(open(sys.argv[1]))
for name, value in (("str", None), ("nul", "null"), ("emp", "[]")):
    doc = json.loads(json.dumps(src))
    if value is None:
        doc.pop("findings", None)
    else:
        doc["findings"] = json.loads(value)
    json.dump(doc, open(f"{sys.argv[1]}.{name}", "w"), indent=2)
PY
for v in str nul; do
	"$GEK" compare --baseline "$WORK/r1.json" --current "$WORK/r1.json.$v" --format json >"$WORK/cmp-findings-$v.json" 2>"$WORK/cmp-findings-$v.err"
	assert_rc "compare findings $v exit" 0 "$?"
	pycheck "incomplete findings ($v): comparable=false, empty arrays, findings reason" unavailable "$WORK/cmp-findings-$v.json" "findings missing or null"
done
"$GEK" compare --baseline "$WORK/r1.json" --current "$WORK/r1.json.emp" --format json >"$WORK/cmp-findings-emp.json" 2>"$WORK/cmp-findings-emp.err"
assert_rc "compare findings emp exit" 0 "$?"
pycheck "empty findings vs summary.total: comparable=false, empty arrays, total reason" unavailable "$WORK/cmp-findings-emp.json" "summary.total"

# 6. --format summary on an unavailable comparison prints unavailable, no fabricated counts.
"$GEK" compare --baseline "$WORK/r1.json" --current "$WORK/cur-tags.json" --format summary >"$WORK/cmp-summary.md" 2>"$WORK/cmp-summary.err"
CMP_SUMMARY_RC=$?
CMP_SUMMARY=$(cat "$WORK/cmp-summary.md")
t "--format summary on unavailable case prints unavailable and no 0 new / 0 fixed"
assert_rc "compare summary exit" 0 "$CMP_SUMMARY_RC"
assert_contains "summary says unavailable" "unavailable" "$CMP_SUMMARY"
assert_not_contains "summary has no '0 new' count" "0 new" "$CMP_SUMMARY"
assert_not_contains "summary has no '0 fixed' count" "0 fixed" "$CMP_SUMMARY"
assert_not_contains "summary has no fabricated new table row" "| New | 0" "$CMP_SUMMARY"
assert_not_contains "summary has no fabricated fixed table row" "| Fixed | 0" "$CMP_SUMMARY"

# 7. Invalid JSON / missing files fail closed with exit 2.
printf '{not valid json\n' >"$WORK/bad.json"
"$GEK" compare --baseline "$WORK/bad.json" --current "$WORK/r2.json" --format json >"$WORK/bad.out" 2>"$WORK/bad.err"
BAD_RC=$?
"$GEK" compare --baseline "$WORK/does-not-exist.json" --current "$WORK/r2.json" --format json >"$WORK/missing.out" 2>"$WORK/missing.err"
MISSING_RC=$?
"$GEK" compare --baseline "$WORK/r1.json" --current "$WORK/does-not-exist.json" --format json >"$WORK/missing-cur.out" 2>"$WORK/missing-cur.err"
MISSING_CUR_RC=$?
t "compare fails closed (exit 2) on invalid JSON and missing files"
assert_rc "invalid JSON baseline exit" 2 "$BAD_RC"
assert_rc "missing baseline exit" 2 "$MISSING_RC"
assert_rc "missing current exit" 2 "$MISSING_CUR_RC"

# --- 3. verify_all.sh wiring: missing suite fails closed with exit 2 ----------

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
		test_m4_design_quality.sh test_m5_telemetry.sh test_v04_release.sh \
		test_brownfield.sh test_negative_safety.sh test_m7_reports.sh test_m8_audit_signals.sh test_e2e_consumer.sh; do
		printf '#!/bin/sh\nexit 0\n' >"$_root/tests/$s"
		chmod +x "$_root/tests/$s"
	done
	printf '#!/bin/sh\nexit 0\n' >"$_root/bin/go"
	cp "$_root/bin/go" "$_root/bin/golangci-lint"
	chmod +x "$_root/bin/go" "$_root/bin/golangci-lint"
}

SANDBOX="$WORK/verify-sandbox"
make_verify_sandbox "$SANDBOX"

env PATH="$SANDBOX/bin:$PATH" sh "$SANDBOX/tests/verify_all.sh" >"$WORK/verify-present.log" 2>&1
VERIFY_PRESENT_RC=$?
t "verify_all wiring: m7 reports step runs and passes when suite present"
assert_rc "synthetic verify_all with m7 suite exits 0" 0 "$VERIFY_PRESENT_RC"
assert_contains "m7 reports step passes" "suite: m7 reports[[:space:]][[:space:]]*PASS" "$(cat "$WORK/verify-present.log")"
assert_contains "verify_all reports ALL PASSED" "verify-all: ALL PASSED" "$(cat "$WORK/verify-present.log")"

rm -f "$SANDBOX/tests/test_m7_reports.sh"
env PATH="$SANDBOX/bin:$PATH" sh "$SANDBOX/tests/verify_all.sh" >"$WORK/verify-missing.log" 2>&1
VERIFY_MISSING_RC=$?
MISSING_LOG=$(cat "$WORK/verify-missing.log")
t "verify_all wiring: missing test_m7_reports.sh SKIPs and exits 2 (INCOMPLETE)"
assert_rc "synthetic verify_all without m7 suite exits 2" 2 "$VERIFY_MISSING_RC"
assert_contains "m7 reports step reported skipped" "suite: m7 reports" "$MISSING_LOG"
assert_contains "skip reason names missing script" "SKIP (test_m7_reports.sh missing)" "$MISSING_LOG"
assert_contains "verify_all reports INCOMPLETE" "verify-all: INCOMPLETE" "$MISSING_LOG"
assert_not_contains "verify_all never reports ALL PASSED when m7 suite missing" "verify-all: ALL PASSED" "$MISSING_LOG"

summary "m7-reports"
