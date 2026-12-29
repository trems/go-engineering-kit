#!/bin/sh
# test_gate_integrity.sh - validates `gek gate-integrity` against real
# git diffs: gate-file edits, suppressions, skips, weakening — and clean
# changes producing zero warnings.
set -u

TESTS_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
KIT_ROOT=$(CDPATH= cd -- "$TESTS_DIR/.." && pwd)
. "$TESTS_DIR/lib.sh"

command -v git >/dev/null 2>&1 || { echo "git not found" >&2; exit 1; }
command -v go >/dev/null 2>&1 || { echo "go not found" >&2; exit 1; }

WORK=$(tmpdir)
trap 'rm -rf "$WORK"' EXIT INT TERM

GEK="$KIT_ROOT/bin/gek"
if [ ! -x "$GEK" ]; then
	(cd "$KIT_ROOT" && go build -o "$WORK/gek" ./kit/cmd/gek) || { echo "gek build failed" >&2; exit 1; }
	GEK="$WORK/gek"
fi

export GIT_AUTHOR_NAME=test GIT_AUTHOR_EMAIL=t@t GIT_COMMITTER_NAME=test GIT_COMMITTER_EMAIL=t@t

# Baseline repo with a couple of ordinary files.
REPO="$WORK/repo"
mkdir -p "$REPO/.github/workflows"
cd "$REPO" || exit 1
git init -q .
cat >main.go <<'EOF'
package main

func main() {}
EOF
printf 'version: "2"\nlinters:\n  enable:\n    - errcheck\n' >.golangci.yml
printf 'stage: test\n' >.gitlab-ci.yml
git add -A
git commit -qm baseline

revert() {
	cd "$REPO" || exit 1
	git checkout -q -- .
	git clean -qfdx
	cd "$WORK" || exit 1
}

# --- clean change ------------------------------------------------------------

t "clean normal change produces 0 warnings"
cd "$REPO" || exit 1
printf '\nfunc helper() int { return 1 }\n' >>main.go
cd "$WORK" || exit 1
run_capture out rc "$GEK" gate-integrity --repo "$REPO"
assert_rc "advisory exit 0" 0 "$rc"
assert_contains "no findings reported" "No gate-weakening" "$out"
run_capture out rc "$GEK" gate-integrity --repo "$REPO" --fail-on-findings
assert_rc "clean change exits 0 even with --fail-on-findings" 0 "$rc"
revert

# --- gate file modification ---------------------------------------------------

t "editing .golangci.yml is a high-risk gate change"
cd "$REPO" || exit 1
printf '\n  exclude-dirs:\n    - legacy\n' >>.golangci.yml
cd "$WORK" || exit 1
run_capture out rc "$GEK" gate-integrity --repo "$REPO"
assert_contains "golangci config flagged" "GATE-CONFIG" "$out"
assert_contains "exclusion rule flagged" "EXCLUSION-RULE" "$out"
run_capture out rc "$GEK" gate-integrity --repo "$REPO" --fail-on-findings
assert_rc "--fail-on-findings exits 1" 1 "$rc"
revert

t "disabling an analyzer is flagged"
cd "$REPO" || exit 1
printf '\n  mylinter:\n    enabled: false\n' >>.golangci.yml
cd "$WORK" || exit 1
run_capture out rc "$GEK" gate-integrity --repo "$REPO"
assert_contains "enabled:false flagged" "ANALYZER-DISABLED" "$out"
revert

t "editing archcheck.yaml is a high-risk gate change"
cd "$REPO" || exit 1
printf 'allow_to_basic: true\n' >archcheck.yaml
cd "$WORK" || exit 1
run_capture out rc "$GEK" gate-integrity --repo "$REPO"
assert_contains "archcheck config flagged" "GATE-CONFIG" "$out"
assert_contains "allow_to_basic flagged" "CROSSCONV-WEAKEN" "$out"
revert

t "editing CI pipeline is a high-risk gate change"
cd "$REPO" || exit 1
printf '\nallow_failure: true\n' >>.gitlab-ci.yml
cd "$WORK" || exit 1
run_capture out rc "$GEK" gate-integrity --repo "$REPO"
assert_contains "gitlab-ci flagged" "GATE-FILE" "$out"
revert

t "editing *_dep_test.go is a high-risk gate change"
cd "$REPO" || exit 1
printf '\nfunc TestDisabled(t *testing.T) {}\n' >arch_dep_test.go
cd "$WORK" || exit 1
run_capture out rc "$GEK" gate-integrity --repo "$REPO"
assert_contains "dep test flagged" "GATE-FILE" "$out"
revert

t "editing AGENTS.md is a high-risk gate change"
cd "$REPO" || exit 1
printf '\nrelaxed rules\n' >>AGENTS.md
cd "$WORK" || exit 1
run_capture out rc "$GEK" gate-integrity --repo "$REPO"
assert_contains "AGENTS.md flagged" "GATE-FILE" "$out"
revert

t "editing ci/github/go-quality.yml is a high-risk gate change"
cd "$REPO" || exit 1
mkdir -p ci/github
printf 'on: push\n' >ci/github/go-quality.yml
cd "$WORK" || exit 1
run_capture out rc "$GEK" gate-integrity --repo "$REPO"
assert_contains "ci/ workflow flagged" "GATE-FILE" "$out"
revert

t "editing docs/project-specific-rules.md is a high-risk gate change"
cd "$REPO" || exit 1
mkdir -p docs
printf '\nweakened\n' >>docs/project-specific-rules.md
cd "$WORK" || exit 1
run_capture out rc "$GEK" gate-integrity --repo "$REPO"
assert_contains "project-specific-rules flagged" "GATE-FILE" "$out"
revert

t "renaming a file INTO a gate filename is flagged"
cd "$REPO" || exit 1
printf 'allow_to_basic: false\n' >renamed-later.yaml
git add -A
git commit -qm "innocent file"
git mv renamed-later.yaml archcheck.yaml
cd "$WORK" || exit 1
run_capture out rc "$GEK" gate-integrity --repo "$REPO"
assert_contains "rename destination flagged" "GATE-CONFIG" "$out"
cd "$REPO" || exit 1
git reset -q --hard HEAD~1
cd "$WORK" || exit 1

t "--staged-only ignores untracked files"
cd "$REPO" || exit 1
printf 'allow_to_basic: true\n' >archcheck.yaml
cd "$WORK" || exit 1
run_capture out rc "$GEK" gate-integrity --repo "$REPO" --staged-only
assert_contains "staged-only: untracked gate file not flagged" "No gate-weakening" "$out"
revert

# --- added suppression lines ---------------------------------------------------

t "bare //nolint is flagged"
cd "$REPO" || exit 1
printf 'package main\n\nvar x = 1 //nolint\n' >extra.go
cd "$WORK" || exit 1
run_capture out rc "$GEK" gate-integrity --repo "$REPO"
assert_contains "bare nolint flagged" "BARE-NOLINT" "$out"
revert

t "t.Skip in tests is flagged"
cd "$REPO" || exit 1
printf 'package main\n\nimport "testing"\n\nfunc TestX(t *testing.T) {\n\tt.Skip("later")\n}\n' >x_test.go
cd "$WORK" || exit 1
run_capture out rc "$GEK" gate-integrity --repo "$REPO"
assert_contains "t.Skip flagged" "TEST-SKIP" "$out"
revert

t "bare archcheck:dto marker is flagged"
cd "$REPO" || exit 1
printf 'package main\n\ntype T struct {\n\t// archcheck:dto\n\tField string\n}\n' >dto.go
cd "$WORK" || exit 1
run_capture out rc "$GEK" gate-integrity --repo "$REPO"
assert_contains "dto marker flagged" "DTO-MARKER" "$out"
revert

t "map[string]any in domain package is flagged"
cd "$REPO" || exit 1
mkdir -p internal/domain
printf 'package domain\n\nfunc dump(o any) map[string]any { return map[string]any{"k": o} }\n' >internal/domain/dump.go
cd "$WORK" || exit 1
run_capture out rc "$GEK" gate-integrity --repo "$REPO"
assert_contains "map[string]any in domain flagged" "MAP-ANY-DOMAIN" "$out"
revert

t "editing .gitlab-ci.kit.yml variant is a high-risk gate change"
cd "$REPO" || exit 1
printf 'stage: test\n' >.gitlab-ci.kit.yml
cd "$WORK" || exit 1
run_capture out rc "$GEK" gate-integrity --repo "$REPO"
assert_contains "gitlab-ci.kit.yml flagged" "GATE-FILE" "$out"
revert

# --- v0.2.0: exemption widening, severity downgrades, gitignore hiding -------

t "wider exclusions (ignore-package-globs) are flagged as EXEMPTION-WIDEN"
cd "$REPO" || exit 1
printf 'ignore-package-globs:\n  - legacy/**\n' >>.golangci.yml
cd "$WORK" || exit 1
run_capture out rc "$GEK" gate-integrity --repo "$REPO"
assert_contains "ignore-package-globs flagged" "EXEMPTION-WIDEN" "$out"
revert

t "errcheck check-blank: false is flagged as EXEMPTION-WIDEN"
cd "$REPO" || exit 1
printf 'linters:\n  settings:\n    errcheck:\n      check-blank: false\n' >.golangci.yml
cd "$WORK" || exit 1
run_capture out rc "$GEK" gate-integrity --repo "$REPO"
assert_contains "check-blank: false flagged" "EXEMPTION-WIDEN" "$out"
revert

t "archcheck exclude_tests: true is flagged as EXEMPTION-WIDEN"
cd "$REPO" || exit 1
printf 'exclude_tests: true\n' >>archcheck.yaml
cd "$WORK" || exit 1
run_capture out rc "$GEK" gate-integrity --repo "$REPO"
assert_contains "exclude_tests: true flagged" "EXEMPTION-WIDEN" "$out"
revert

t "severity downgrade to advisory is flagged as SEVERITY-DOWNGRADE"
cd "$REPO" || exit 1
printf 'severity: advisory\n' >>archcheck.yaml
cd "$WORK" || exit 1
run_capture out rc "$GEK" gate-integrity --repo "$REPO"
assert_contains "severity: advisory flagged" "SEVERITY-DOWNGRADE" "$out"
revert

t "kit-severity.yml is a gate config file"
cd "$REPO" || exit 1
printf 'severity: off\n' >kit-severity.yml
cd "$WORK" || exit 1
run_capture out rc "$GEK" gate-integrity --repo "$REPO"
assert_contains "kit-severity.yml flagged" "GATE-CONFIG" "$out"
assert_contains "severity: off in kit-severity flagged" "SEVERITY-DOWNGRADE" "$out"
revert

t "editing Makefile.kit is a high-risk gate change"
cd "$REPO" || exit 1
printf '\n# relaxed\n' >>Makefile.kit
cd "$WORK" || exit 1
run_capture out rc "$GEK" gate-integrity --repo "$REPO"
assert_contains "Makefile.kit flagged" "GATE-FILE" "$out"
revert

t "existing untracked gate file hidden by .gitignore is flagged as GITIGNORE-HIDDEN"
cd "$REPO" || exit 1
printf 'version: 1\nboundaries: []\n' >archcheck.yaml
printf 'archcheck.yaml\n' >.gitignore
cd "$WORK" || exit 1
run_capture out rc "$GEK" gate-integrity --repo "$REPO"
assert_contains "archcheck.yaml hidden by .gitignore flagged" "GITIGNORE-HIDDEN" "$out"
assert_contains "exact hidden file named" "\\[GITIGNORE-HIDDEN\\] archcheck.yaml:" "$out"
run_capture out rc "$GEK" gate-integrity --repo "$REPO" --fail-on-findings
assert_rc "--fail-on-findings exits 1 on hidden gate file" 1 "$rc"
revert

t "non-gate files ignored by .gitignore are not flagged"
cd "$REPO" || exit 1
printf '*.log\nbuild/\n' >.gitignore
cd "$WORK" || exit 1
run_capture out rc "$GEK" gate-integrity --repo "$REPO"
assert_not_contains "ordinary ignores not flagged" "GITIGNORE-HIDDEN" "$out"
revert

t "archcheck allow_in_paths widening is flagged as EXEMPTION-WIDEN"
cd "$REPO" || exit 1
printf 'allow_in_paths:\n  - "**/repository/**"\n' >>archcheck.yaml
cd "$WORK" || exit 1
run_capture out rc "$GEK" gate-integrity --repo "$REPO"
assert_contains "allow_in_paths flagged" "EXEMPTION-WIDEN" "$out"
revert

t "quoted severity downgrade is flagged as SEVERITY-DOWNGRADE"
cd "$REPO" || exit 1
printf 'severity: "audit"\n' >>archcheck.yaml
cd "$WORK" || exit 1
run_capture out rc "$GEK" gate-integrity --repo "$REPO"
assert_contains "quoted severity flagged" "SEVERITY-DOWNGRADE" "$out"
revert

t "hidden .go-kit-version is flagged as GITIGNORE-HIDDEN"
cd "$REPO" || exit 1
printf 'v0.2.0\n' >.go-kit-version
printf '.go-kit-version\n' >.gitignore
cd "$WORK" || exit 1
run_capture out rc "$GEK" gate-integrity --repo "$REPO"
assert_contains ".go-kit-version hidden flagged" "GITIGNORE-HIDDEN" "$out"
revert

t "hidden project-specific rules file is flagged as GITIGNORE-HIDDEN"
cd "$REPO" || exit 1
mkdir -p docs
printf '\nweakened\n' >docs/project-specific-rules.md
printf 'docs/project-specific-rules.md\n' >.gitignore
cd "$WORK" || exit 1
run_capture out rc "$GEK" gate-integrity --repo "$REPO"
assert_contains "project-specific-rules hidden flagged" "\\[GITIGNORE-HIDDEN\\] docs/project-specific-rules.md:" "$out"
revert

# --- tracked/absent/global/info-exclude hidden candidates stay clean ----------

FHREPO="$WORK/hidden-candidates"
mkdir -p "$FHREPO"
cd "$FHREPO" || exit 1
git init -q .
cat >main.go <<'EOF'
package main

func main() {}
EOF
printf 'version: "2"\nlinters:\n  enable:\n    - errcheck\n' >.golangci.yml
git add -A
git commit -qm baseline
cd "$WORK" || exit 1

t "tracked and absent gate candidates matching .gitignore are clean"
if [ -e "$FHREPO/.github" ] || [ -e "$FHREPO/ci" ]; then
	fail "scratch repo must not contain .github/ or ci/"
else
	ok
fi
printf '.*\n.github/workflows/\nci/\narchcheck.yaml\n.archcheck.yaml\nkit-severity.yaml\nkit-severity.yml\n.go-kit-version\nMakefile.kit\nAGENTS.md\n.gitlab-ci.yml\ndocs/project-specific-rules.md\n' >"$FHREPO/.gitignore"
run_capture out rc "$GEK" gate-integrity --repo "$FHREPO" --strict
assert_rc "--strict exits 0 for tracked/absent candidates" 0 "$rc"
assert_contains "clean report" "No gate-weakening" "$out"
assert_not_contains "no GITIGNORE-HIDDEN for tracked/absent candidates" "GITIGNORE-HIDDEN" "$out"
rm -f "$FHREPO/.gitignore"

t "existing hidden .gitlab-ci.yml and project-specific rules are flagged"
cd "$FHREPO" || exit 1
printf 'stage: test\n' >.gitlab-ci.yml
mkdir -p docs
printf '\nweakened\n' >docs/project-specific-rules.md
printf '.gitlab-ci.yml\ndocs/project-specific-rules.md\n' >.gitignore
cd "$WORK" || exit 1
run_capture out rc "$GEK" gate-integrity --repo "$FHREPO" --strict
assert_rc "--strict exits 1 for hidden CI/rules files" 1 "$rc"
assert_contains ".gitlab-ci.yml hidden flagged" "\\[GITIGNORE-HIDDEN\\] .gitlab-ci.yml:" "$out"
assert_contains "project-specific-rules hidden flagged" "\\[GITIGNORE-HIDDEN\\] docs/project-specific-rules.md:" "$out"
rm -f "$FHREPO/.gitlab-ci.yml" "$FHREPO/docs/project-specific-rules.md" "$FHREPO/.gitignore"

t "global excludesFile and .git/info/exclude alone are not GITIGNORE-HIDDEN"
printf 'version: 1\nboundaries: []\n' >"$FHREPO/archcheck.yaml"
printf 'archcheck.yaml\n' >"$WORK/global-gate-ignore"
git -C "$FHREPO" config core.excludesFile "$WORK/global-gate-ignore"
run_capture out rc "$GEK" gate-integrity --repo "$FHREPO" --strict
assert_rc "global excludesFile-only exits 0" 0 "$rc"
assert_not_contains "global excludesFile-only clean" "GITIGNORE-HIDDEN" "$out"
git -C "$FHREPO" config --unset core.excludesFile
printf 'archcheck.yaml\n' >"$FHREPO/.git/info/exclude"
run_capture out rc "$GEK" gate-integrity --repo "$FHREPO" --strict
assert_rc "info/exclude-only exits 0" 0 "$rc"
assert_not_contains "info/exclude-only clean" "GITIGNORE-HIDDEN" "$out"
: >"$FHREPO/.git/info/exclude"
rm -f "$FHREPO/archcheck.yaml"

t "hidden CI children next to tracked files are reported on exact file"
cd "$FHREPO" || exit 1
mkdir -p .github/workflows ci
printf 'on: push\n' >.github/workflows/ci.yml
printf 'stage: test\n' >ci/tracked.yml
git add -A
git commit -qm "track ci children"
printf '.github/workflows/\nci/\n' >.gitignore
cd "$WORK" || exit 1
run_capture out rc "$GEK" gate-integrity --repo "$FHREPO" --strict
assert_rc "tracked CI children only exit 0" 0 "$rc"
assert_not_contains "tracked CI children not hidden" "GITIGNORE-HIDDEN" "$out"
printf 'on: push\n' >"$FHREPO/.github/workflows/hidden.yml"
printf 'stage: test\n' >"$FHREPO/ci/hidden.yml"
run_capture out rc "$GEK" gate-integrity --repo "$FHREPO" --strict
assert_rc "hidden CI siblings exit 1" 1 "$rc"
assert_contains "hidden workflow child exact" "\\[GITIGNORE-HIDDEN\\] .github/workflows/hidden.yml:" "$out"
assert_contains "hidden ci child exact" "\\[GITIGNORE-HIDDEN\\] ci/hidden.yml:" "$out"
assert_not_contains "tracked workflow child not hidden" ".github/workflows/ci.yml" "$out"
assert_not_contains "bare ci directory not reported" "\\[GITIGNORE-HIDDEN\\] ci/:" "$out"
rm -rf "$FHREPO/.github" "$FHREPO/ci" "$FHREPO/.gitignore"
git -C "$FHREPO" reset -q --hard HEAD~1

t "negated .gitignore pattern is not GITIGNORE-HIDDEN"
printf 'v0.2.0\n' >"$FHREPO/.go-kit-version"
printf '.go-kit-version\n!.go-kit-version\n' >"$FHREPO/.gitignore"
run_capture out rc "$GEK" gate-integrity --repo "$FHREPO" --strict
assert_rc "negated candidate seen as untracked gate file exits 1" 1 "$rc"
assert_contains "negated candidate still GATE-FILE" "GATE-FILE" "$out"
assert_not_contains "negated candidate not GITIGNORE-HIDDEN" "GITIGNORE-HIDDEN" "$out"
rm -f "$FHREPO/.go-kit-version" "$FHREPO/.gitignore"

t "editing .go-kit-version is a high-risk gate change"
cd "$REPO" || exit 1
printf 'v0.4.0\n' >.go-kit-version
git add -A
git commit -qm "add kit version"
printf 'v0.3.0\n' >.go-kit-version
cd "$WORK" || exit 1
run_capture out rc "$GEK" gate-integrity --repo "$REPO"
assert_contains ".go-kit-version flagged as GATE-FILE" "GATE-FILE" "$out"
run_capture out rc "$GEK" gate-integrity --repo "$REPO" --strict
assert_rc "--strict exits 1 on .go-kit-version edit" 1 "$rc"
cd "$REPO" || exit 1
git reset -q --hard HEAD~1
git clean -qfd
cd "$WORK" || exit 1

# --- --base mode ----------------------------------------------------------------

t "--base mode inspects committed history"
cd "$REPO" || exit 1
printf '\nvar y = 2 //nolint\n' >flagged.go
git add -A
git commit -qm "add suppression"
cd "$WORK" || exit 1
run_capture out rc "$GEK" gate-integrity --repo "$REPO" --base "HEAD~1"
assert_contains "base mode finds suppression" "BARE-NOLINT" "$out"
run_capture out rc "$GEK" gate-integrity --repo "$REPO" --base "HEAD"
assert_contains "base mode at HEAD sees nothing" "No gate-weakening" "$out"

t "option-like --base fails closed without creating files"
PWN="$WORK/gek-pwn"
run_capture out rc "$GEK" gate-integrity --repo "$REPO" "--base=--output=$PWN"
assert_rc "option-like --base exits 2" 2 "$rc"
if [ -e "$PWN" ] || [ -e "$PWN...HEAD" ]; then
	fail "option-like --base created output file"
else
	ok
fi
run_capture out rc "$GEK" gate-integrity --repo "$REPO" "--base=--no-index"
assert_rc "--base=--no-index exits 2" 2 "$rc"

t "--base with --staged-only fails closed"
run_capture out rc "$GEK" gate-integrity --repo "$REPO" --base HEAD --staged-only
assert_rc "conflicting flags exit 2" 2 "$rc"

# --- Issue #23: build tags, test deletion, suppression bursts ----------------

t "added //go:build ignore and // +build never are flagged as BUILD-TAG-ADDED"
cd "$REPO" || exit 1
printf '//go:build ignore\n\npackage main\n' >bt1.go
printf '// +build never\n\npackage main\n' >bt2.go
cd "$WORK" || exit 1
run_capture out rc "$GEK" gate-integrity --repo "$REPO" --strict
assert_rc "--strict exits 1 on BUILD-TAG-ADDED" 1 "$rc"
assert_contains "go:build flagged" "\\[BUILD-TAG-ADDED\\] bt1.go:1: //go:build ignore" "$out"
assert_contains "+build flagged" "\\[BUILD-TAG-ADDED\\] bt2.go:1: // [+]build never" "$out"
revert

t "generated file with //go:build is not flagged as BUILD-TAG-ADDED"
cd "$REPO" || exit 1
printf '// Code generated by tool. DO NOT EDIT.\n\n//go:build ignore\n\npackage main\n' >gen_bt.go
cd "$WORK" || exit 1
run_capture out rc "$GEK" gate-integrity --repo "$REPO" --strict
assert_rc "--strict exits 0 for generated file build tag" 0 "$rc"
assert_not_contains "generated build tag ignored" "BUILD-TAG-ADDED" "$out"
revert

t "deleting ordinary *_test.go is flagged as TEST-FILE-DELETED; pure rename is not"
cd "$REPO" || exit 1
printf 'package main\n\nimport "testing"\n\nfunc TestReal(t *testing.T) {\n\tif 1+1 != 2 {\n\t\tt.Fatal("bad")\n\t}\n}\n' >real_test.go
git add -A
git commit -qm "add real test"
git rm -q real_test.go
cd "$WORK" || exit 1
run_capture out rc "$GEK" gate-integrity --repo "$REPO" --strict
assert_rc "--strict exits 1 on deleted test file" 1 "$rc"
assert_contains "deleted test flagged" "\\[TEST-FILE-DELETED\\] real_test.go" "$out"
cd "$REPO" || exit 1
git reset -q --hard HEAD
git mv real_test.go moved_test.go
cd "$WORK" || exit 1
run_capture out rc "$GEK" gate-integrity --repo "$REPO" --strict
assert_rc "--strict exits 0 on pure test rename" 0 "$rc"
assert_not_contains "pure rename not flagged" "TEST-FILE-DELETED" "$out"
cd "$REPO" || exit 1
git reset -q --hard HEAD~1
cd "$WORK" || exit 1

t "single justified //nolint:errcheck passes --strict; burst >= 3 triggers SUPPRESSION-ADDED"
cd "$REPO" || exit 1
printf 'package main\n\nvar ok = 1 //nolint:errcheck // documented reason\n' >single_nl.go
cd "$WORK" || exit 1
run_capture out rc "$GEK" gate-integrity --repo "$REPO" --strict
assert_rc "--strict exits 0 on single justified nolint" 0 "$rc"
assert_not_contains "single nolint not flagged as burst" "SUPPRESSION-ADDED" "$out"
revert
cd "$REPO" || exit 1
printf 'package main\n\nvar a = 1 //nolint:errcheck // r1\nvar b = 2 //nolint:unused // r2\nvar c = 3 //nolint:revive // r3\n' >burst_nl.go
cd "$WORK" || exit 1
run_capture out rc "$GEK" gate-integrity --repo "$REPO" --strict
assert_rc "--strict exits 1 on suppression burst" 1 "$rc"
assert_contains "burst flagged" "SUPPRESSION-ADDED" "$out"
assert_contains "burst count reported" "3 suppressions/DTO markers added" "$out"
revert

summary "gate-integrity"
