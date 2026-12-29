# Brownfield Adoption

Use a Git merge-base to keep new violations out of a service while existing
findings remain visible in a full audit. Missing history or a failed analysis
must stop the check.

Walkthrough fixture: [`fixtures/brownfield-legacy/`](../fixtures/brownfield-legacy/).
Incremental command: `gek diff` (built from `kit/cmd/gek`).

## 1. Incremental Strategy (Step by Step)

### Step 0 — Read-only audit

Measure before changing anything. Run `gek audit` without mutating files:

```sh
gek audit --report-only   # findings do not fail the audit
gek audit                 # blocking findings fail the audit
```

Record per-category counts (linter, rule, package) in the MR or an issue. Do
not fix anything in this step; you need a stable picture of the debt and the
noise level of each rule. On legacy repos, expect `crossconv`, `domainfields`,
and style-adjacent linters to be high-volume; note them for exceptions or
phased profiles rather than mass-rewrites.

### Step 1 — Baseline the current state

Use the MR merge-base as the baseline. Keep existing justified suppressions
under review. Avoid storing finding line numbers or hashes in a second
baseline file, because moves and edits make those records stale.

### Step 2 — Enforce on new and changed code

Start blocking on a profile (usually `minimal`, then `standard` once new code is
stable) in **incremental mode**:

- CI MR jobs run `gek diff --base <merge-base>` against the merge-base (below).
- New files and new packages are checked in full.
- Unchanged legacy code is not gated yet; old findings appear in `gek audit`
  and the burn-down list only.

### Step 3 — Detect regressions in modified code

By default `gek diff` matches lint and `archcheck` diagnostics to changed
lines. Use `--whole-files` to include existing issues anywhere in touched
files. This applies to the entire invocation.

### Step 4 — Gradual debt burn-down

Schedule debt reduction outside feature MRs or as opportunistic cleanup:

1. Pick one package or one linter category per iteration (start with `errcheck`
   and `errorlint`, then `exhaustive`, then `archcheck`).
2. Fix, run full checks on that package, and commit.
3. Track remaining counts by running `gek audit --report-only` in a scheduled
   job or appended to the PR description.
4. Move the package from incremental to full enforcement by running the profile
   without diff filtering for that path (or enabling `--whole-files` on a clean
   package allowlist).

Never mix a large mechanical cleanup with a behavioral refactor in the same
commit; agents and reviewers cannot tell which diff caused a regression.

### Step 5 — Prevent silent baseline expansion

Once a package is clean under a profile, protect it:

- Add a full-mode (`golangci-lint run ./internal/clean/...` or `gek audit` /
  `gek verify`) CI job or rule for that package; failures block. For a lighter
  PR-time touched-file ratchet, list cleaned directories under `clean_packages`
  in `gek.yaml` (remember: unchanged siblings and untouched matching packages
  stay out of `gek diff`; see [Project defaults for brownfield rollout](#project-defaults-for-brownfield-rollout)).
- Keep `.golangci.yml`, `archcheck.yaml`, `AGENTS.md`, `Makefile.kit`, and CI
  configs under CODEOWNERS and gate-integrity review (`gek diff` runs it
  automatically; standalone: `gek gate-integrity`).
- Reject MRs that edit lint config, add exclusions, or add bare suppressions
  without a reason and reviewer approval.

### Step 6 — Explicit, reviewable exceptions

Not every legacy construct can be fixed cheaply. Make exceptions narrow and
visible:

- `//nolint:<linter> // <reason>` on the exact line; name the linter, never a
  bare `//nolint`.
- `archcheck` per-type ignores (`ignore_types`) only with an owner and expiry
  noted in the PR; prefer `crossconv.allow_to_basic: true` as a single reviewed
  brownfield mode over scattering ignore lists.
- `// archcheck:dto <reason>` for explicit read models that genuinely are DTOs
  (not an escape hatch for invariant-bearing structs).
- `exclude_paths` for generated/vendored code only; keep it short and commented.
- Every exception is visible in the MR diff; `gek gate-integrity` (and `gek diff`)
  warns on added suppressions, markers, and config exclusions.

### Step 7 — Generated code handling

Generated Go is excluded from `archcheck` by default (`exclude_generated: true`,
using `ast.IsGenerated` / the standard `// Code generated ... DO NOT EDIT.`
header). For `golangci-lint`, golangci-lint skips generated files by default
unless `issues.exclude-generated: disable`; keep the default or add explicit
path exclusions for generators that omit the header. Never edit generated files
to satisfy a linter — change the generator template or fix its output and
regenerate. If a generated file keeps violating a rule, add the generator output
path to `exclude_paths`/exclude rules with a comment naming the generator.

### Step 8 — Compatibility with existing `.golangci.yml` and CI

- **Do not overwrite the existing config.** Preview first
  (`gek init --target . --profile minimal`) and merge the kit linters into your
  config; keep existing linter settings, custom exclusions, and local plugin
  paths.
- Keep the existing `version: "2"` schema; if your repo still uses v1 config,
  migrate with `golangci-lint migrate` before merging.
- Check for conflicts: existing `std-error-handling` preset (neuters `errcheck`),
  `uniq-by-line: true` (hides second diagnostics on a line), existing
  `exclude-rules` that disable a rule you intend to enforce. Document each kept
  exclusion.
- Keep existing CI jobs; add incremental MR job beside them. Full lint on the
  default branch can stay as a report-only job during transition, then become
  blocking once full-mode passes.
- Pin `golangci-lint` to the same v2 version locally and in CI; config drift
  between versions changes findings.

## 2. How `gek diff` filters findings

`gek diff` resolves the merge-base and includes staged, unstaged, and untracked
Go changes. It runs lint and `archcheck` (when configured) over the affected
modules, filters diagnostics to changed lines, and runs the integrated
gate-integrity check. The native golangci-lint flags `--new-from-rev` and
`--new-from-patch` are alternatives for standalone lint runs; they do not
handle `archcheck` or gate integrity.

- An old `ARCH001` on an untouched line in an edited file stays out of the
  default gate. The same violation on a new line blocks when configured as
  blocking.
- For incremental checks, pass `--tags integration` (or set `KIT_GO_TAGS`) so
  violations inside `//go:build integration` files are caught; without the tag
  those files are not compiled and are silently out of scope — the same is true
  for `golangci-lint` and `go test`.
- `gek diff` exit codes: `0` clean (advisory/audit findings allowed; gate
  findings also allowed unless `--fail-on-gate`), `1` blocking findings (or
  advisory with `--fail-on-advisory`, or gate findings with `--fail-on-gate`),
  `2` fail-closed baseline/environment error (missing revision, missing
  tool/config). It **fails closed** if the base revision or merge-base
  cannot be resolved — it never exits `0` because Git data was unavailable.
  A shallow clone whose base/merge-base commit is present can still compute a
  complete diff; the fail-closed trigger is the unresolvable base or
  merge-base (typical of shallow history), not shallowness itself.
- With `--format json`, `gek diff` always emits a **single valid JSON document**
  including `gate_findings`, even on gate-only changes with no Go edits. Pass
  `--no-gate-integrity` to skip the integrated gate check when running it as a
  separate job.
- Uncommitted changes in the working tree also count as changed (useful for
  local runs); CI typically compares committed `HEAD` to the merge-base.

### Severity tiers in incremental mode

Most rules default to `blocking`. `ARCH005` defaults to `audit` when enabled.
Use `--rule-severity` and `--severity-config` to override per run or repo. For
a noisy rule, try `--rule-severity errcheck=advisory` (exit `0` + warning,
exit `1` with `--fail-on-advisory`) or `--rule-severity errcheck=audit`
(summarized, never blocks). See the
[Rule Catalog](rule-catalog.md#three-tier-severity-model).

## 3. Git Edge Cases (Renames, Moves, Line Shifts, Deletions, New Packages)

| Case | Effect on diff-based filtering | Mitigation |
|---|---|---|
| **Same-directory rename** | A pure rename has no changed lines. With edits, `gek diff` matches changed lines. | Use `--whole-files` to review the entire destination. |
| **Move between directories** | `gek diff` checks the entire destination, even for an unchanged file. | Review package boundaries at the new location. |
| **Deletion** | The deleted path has no current lines. Removing a declaration can break its callers. | Keep type checking enabled and run tests. |
| **New packages / directories** | All lines are added, so all issues are "new" | Desired. Also run the dependency test and `archcheck` on the whole new package; confirm it is listed in the layer table (`gek template arch_dep_test.go.tmpl`) and `protected_packages`/`boundaries` as appropriate. |
| **Module boundary change (`go.mod` added/deleted)** | With `--design-metrics`, `gek diff` tracks both baseline and working-tree ownership (dissolution and inverse split) without double-counting, and skips packages with zero selected files on both sides. | Review design delta output alongside moved packages. |
| **Shallow clone / missing base** | `git merge-base` or `git cat-file -e <rev>` fails; tools may report zero findings or error | Fail closed (exit `2`). Fetch the base explicitly and verify the commit exists before running checks (see below). |
| **Multi-module repo** | Root `./...` does not cross module boundaries; changed files may belong to several modules | See [Multi-module repositories](#5-multi-module-repositories). |

## 4. GitLab MR Merge-Base Selection and Shallow Clones

### Selecting the base revision in GitLab CI

GitLab provides these predefined variables in merge request pipelines:

- `CI_MERGE_REQUEST_DIFF_BASE_SHA` — the commit the MR diff is computed against
  (the merge-base recorded by GitLab for the MR diff). Prefer this when present:
  it matches what the reviewer sees in the MR diff.
- `CI_MERGE_REQUEST_TARGET_BRANCH_NAME` — target branch name (for example
  `main`). Use as fallback: fetch `origin/$CI_MERGE_REQUEST_TARGET_BRANCH_NAME`
  and compute `git merge-base HEAD "origin/$target"`.
- `CI_COMMIT_SHA` / `CI_MERGE_REQUEST_SOURCE_BRANCH_SHA` — source commit.
- For non-MR pipelines (default branch, tags), use the previous commit
  (`HEAD~1`) only for informational jobs; default-branch validation runs in full
  mode without diff filtering.

Resolution order (the CI example fetches the target branch and verifies the
base before calling `gek diff`; `gek diff` itself uses `origin/$target` as-is
without fetching):

1. If an explicit base (`--base` / env) is supplied, use it.
2. Else if `CI_MERGE_REQUEST_DIFF_BASE_SHA` is set, use it.
3. Else if `CI_MERGE_REQUEST_TARGET_BRANCH_NAME` is set, use
   `origin/$CI_MERGE_REQUEST_TARGET_BRANCH_NAME` as the base ref. The CI
   example runs `git fetch --no-tags origin "$CI_MERGE_REQUEST_TARGET_BRANCH_NAME"`
   first; running `gek diff` locally requires that ref to already exist.
4. Else fall back to the first resolvable ref among `origin/HEAD`,
   `origin/main`, `origin/master`, `main`, `master`.
5. Otherwise **fail with exit code `2` and an actionable message** (same for a
   base ref that does not resolve or a missing merge-base). Never fall back to
   "no filter" (would fail on all legacy code) and never to "skip checks"
   (would silently pass).

### Shallow clones (`GIT_DEPTH`)

GitLab runners default to shallow clones (often `GIT_DEPTH: 20`, configurable
in `.gitlab-ci.yml`, project settings, or runner config). In a shallow clone:

- The merge-base commit may not be present → `git merge-base` fails.
- Even if the SHA is known, `git diff <sha>...HEAD` fails with "bad object".
- `--new-from-rev=<sha>` may fail or (worse, in wrappers that ignore errors)
  produce misleading results.

A shallow clone is not rejected on its own: if the base ref and merge-base
commit are present (for example a single-branch shallow clone whose base is
`HEAD`), `gek diff` computes a complete diff normally. The fail-closed exit `2`
happens when the base or merge-base commit is missing — the common shallow
case.

**Rules:**

- Set `GIT_DEPTH: 0` for incremental MR jobs (full clone), **or** fetch
  explicitly before checks:

  ```sh
  set -eu
  BASE_REV=${CI_MERGE_REQUEST_DIFF_BASE_SHA:-}
  if [ -n "$BASE_REV" ]; then
    git fetch --no-tags origin "$BASE_REV"
  else
    target=${CI_MERGE_REQUEST_TARGET_BRANCH_NAME:?missing MR target}
    git fetch --no-tags origin "refs/heads/$target:refs/remotes/origin/$target"
    BASE_REV="origin/$target"
  fi
  git cat-file -e "${BASE_REV}^{commit}"
  git merge-base HEAD "$BASE_REV"
  ```

  Fetching a base and computing merge-base can still fail if the common
  ancestor is beyond fetched history; if `merge-base` fails, deepen or fail
  closed. `GIT_DEPTH: 0` is simpler and recommended for MR jobs; cache Go
  modules and lint caches separately so full history does not slow builds.
- `gek diff` verifies `git rev-parse --verify "${BASE_REV}^{commit}"` and
  `git merge-base HEAD "$BASE_REV"` before running any linter; a missing
  object or commit (including shallow history without the base/merge-base
  commit) or an empty merge-base → exit code `2` with instructions.
  CI must not use `|| true` or `allow_failure: true` on these jobs.

## 5. Multi-Module Repositories

- `gek` discovers Go modules automatically (`--multi-module auto`, the default:
  every module containing changed files is checked, skipping `.git`, `vendor`,
  and `testdata`). `--multi-module on` forces discovery; `off` checks only the
  module at `--dir`.
- `gek modules --check-coverage` (and `gek doctor`) fail/flag partial `go.work`
  coverage or orphan `.go` files outside any module.
- Root `golangci-lint run ./...` operates per Go module (golangci-lint skips
  nested modules unless run inside them); `archcheck` and the dependency test
  are also per-module (`arch_dep_test.go.tmpl` walks up to the nearest
  `go.mod`).
- In a `go.work` workspace, `go test ./...` from root may include all modules;
  linters and `archcheck` still need per-module invocation (`gek` handles this).
- `archcheck` is built into `gek` (`gek archcheck`), so there is no separate
  analyzer binary to install or copy into service modules.
- `clean_packages` patterns are resolved relative to the config file's
  directory. A root `gek.yaml` governing subdirectory modules must prefix its
  patterns with the module path (`services/payments/internal/core/**`), while
  a `gek.yaml` inside the module uses plain paths (`internal/core/**`).
  Matching never widens `--dir`: modules outside the selected scope stay
  unchecked even when a pattern names them.

### Project defaults for brownfield rollout

A `gek.yaml` (or `.gek.yaml`) at the repo root lets you tighten a brownfield
service per repository without touching CI scripts: `profile`,
`multi_module`, `tags`, `severity_config` (resolved relative to the config
file), `fail_on_advisory`, and `fail_on_gate`. Discovery walks from `--dir`
up to the Git root and the nearest file wins — a subdirectory can opt into
`profile: strict` early while the rest of the monorepo stays on the root
defaults, with no inheritance either way. Invalid or ambiguous configs fail
closed (exit 2) before any tool runs, and explicit CLI flags (including
explicit empty values) always override the file. `gek doctor` shows every
resolved value and its source; `gek audit` folds the file's SHA-256 into its
comparability digests, and gate-integrity protects the file from silent
edits. See the
[Rule Catalog](rule-catalog.md#project-defaults-gekyaml--gekyaml)
for the full schema and precedence.

`clean_packages` is the Step 5 ratchet in file form: list the directories you
have already cleaned and `gek diff` checks every touched file under them
whole-file, so pre-existing debt in the same package cannot quietly survive a
partial edit. It never widens scope: unchanged siblings, untouched matching
packages, and files outside `--dir` stay out of the diff run. Removing or
narrowing the list weakens the ratchet — treat such edits as policy changes
requiring review (semantic weakening detection is tracked in
[issue #32](https://github.com/trems/go-engineering-kit/issues/32)).

## 6. Walkthrough: brownfield legacy

The [fixture](../fixtures/brownfield-legacy/) contains legacy code with
unchecked errors and a raw type assertion. Its tests pass.

Run this with Git, Go, and `golangci-lint` installed. Build `gek` once (offline,
no CGO needed), put it on `PATH`, then copy the fixture to a temporary directory
and run **with no kit checkout in scope**. The fixture has no `archcheck` config
and uses the embedded `standard` profile.

```sh
# From the kit checkout once (offline variant requires a warm module cache after `go mod download`):
gek_bin=$(mktemp -d)
demo=$(mktemp -d)
go build -o "$gek_bin/gek" ./kit/cmd/gek
# Offline (warm cache): CGO_ENABLED=0 GOPROXY=off go build -o "$gek_bin/gek" ./kit/cmd/gek
cp -R fixtures/brownfield-legacy/. "$demo/"

# Run inside a subshell from an unrelated temp dir (no kit checkout needed):
(
  export PATH="$gek_bin:$PATH"
  cd "$demo" || exit 1
  git init -q
  git add .
  git -c user.name=Demo -c user.email=demo@example.org commit -qm baseline

  # 1. Full audit shows existing debt (exit 0 with --report-only).
  gek audit --report-only

  # 2. Comment-only change passes (exit 0).
  printf '\n// Review example.\n' >> internal/legacy/legacy.go
  gek diff --base HEAD

  # 3. Introduce a new unchecked error (assert expected exit 1: errcheck + design delta).
  printf 'package legacy\n\nimport "os"\n\nfunc CloseFile(f *os.File) { f.Close() }\n' > internal/legacy/close.go
  rc=0; gek diff --base HEAD --design-metrics || rc=$?
  test "$rc" -eq 1 || { echo "expected exit 1, got $rc" >&2; exit 1; }

  # 4. Return the error to the caller (exit 0).
  printf 'package legacy\n\nimport "os"\n\nfunc CloseFile(f *os.File) error { return f.Close() }\n' > internal/legacy/close.go
  gek diff --base HEAD
)

# Clean up only the freshly created temp directories:
rm -rf "$demo" "$gek_bin"
```

Step 1 reports the 3 pre-existing `standard` findings (`errcheck` ×2,
`forcetypeassert` ×1) and exits `0`. Step 2 exits `0` with `total=0`. Step 3
exits `1` on the new unchecked `f.Close` call and prints the informational
design delta for `internal/legacy` (`depth_ratio` 12.3 → 11.0). Step 4 exits
`0` while a full `gek audit --report-only` still reports the original debt.

## 7. Pilot Replay and Its Limitations

To sanity-check new/fixed/existing deltas before any real pilot, replay
historical commits offline with the production commands — there is no
standalone replay CLI:

```sh
git checkout <baseline-commit>
gek audit --format json > before.json
git checkout <later-commit>
gek audit --format json > after.json
gek compare --baseline before.json --current after.json
```

`gek compare` only counts when the two reports carry matching comparability
evidence (same effective configs, severity policy, tool versions including
`gek_commit`, effective `go_platform` (`GOOS/GOARCH`), and `cgo_enabled`,
consistent `findings`/`summary`/`tool_stats`, and module
plan — see the
[Rule Catalog](rule-catalog.md#report-formats---format-and-cross-revision-comparison-gek-compare));
otherwise it returns exit `0` with `comparable: false` and the reasons instead
of fabricated counts. The replay itself is a manual procedure using only
production commands; the underlying comparison and format engines are covered
by Go tests (`kit/internal/report/compare_test.go`,
`kit/internal/report/formats_test.go`, `kit/internal/cli/m7_cli_test.go`).

Known limitations — keep them in mind when presenting replay numbers:

- Offline snapshot comparison measures the tool's own delta behavior only. It
  does **not** measure human reviewer feedback, false-block rates, or setup
  effort; those require a real pilot with reviewers.
- Unmapped file renames appear as `fixed` + `new` pairs; use `--rename
  old=new` to keep them `existing` when you know the mapping.
- `gek_commit`, effective `go_platform` (`GOOS/GOARCH`), and `cgo_enabled`
  must be non-empty and identical for reports to compare. Pre-`cgo_enabled`
  reports fail closed as not comparable. Builds produced via `go install` /
  `go tool` / `go build` inside a git checkout populate `gek_commit`
  automatically from `runtime/debug.ReadBuildInfo()` (and `-ldflags -X`
  overrides take precedence); builds stripped of VCS info report
  `gek_commit: "unknown"`, so compare reports produced by the same `gek`
  binary/version.
- Real pilot evidence now exists for v0.5.0: an internal adopter
  pilot and repeat-pilot (0 false blocks, upgrade/rollback exercised, see
  the [changelog](../CHANGELOG.md); details private). Do not present replay
  counts as pilot results, or one private pilot as a universal rate. M8
  audit-only signals require pilot evidence before promotion, wider M9
  adoption is tracked in
  [#28](https://github.com/trems/go-engineering-kit/issues/28), and v1.0
  contract stabilization is tracked in
  [#33](https://github.com/trems/go-engineering-kit/issues/33).

## 8. Rollout Checklist

- [ ] Audit recorded (counts per linter/rule/package) and baseline commit noted
- [ ] Chosen profile (`minimal` first) merged into existing `.golangci.yml`
      without deleting existing exclusions
- [ ] `archcheck.yaml` created; `crossconv.allow_to_basic` decided explicitly
- [ ] MR job runs `gek diff` with explicit base/merge-base
- [ ] Full clone (`GIT_DEPTH: 0`) or verified base fetch; no `|| true`
- [ ] Default branch runs full checks (report-only during transition if needed)
- [ ] Generated files excluded by header/path, never hand-edited
- [ ] Gate files protected by CODEOWNERS + `gek gate-integrity`
- [ ] Burn-down plan with one package/category per iteration
- [ ] Multi-module coverage verified via `gek doctor` / `gek modules --check-coverage`
