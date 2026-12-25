# Brownfield Adoption for Legacy Go Services

Legacy Go microservices cannot stop for a lint-cleanup sprint. The goal is to
stop the bleeding first — no new violations in new or modified code — then
shrink existing debt deliberately. This guide is practical: audit read-only,
use `golangci-lint`'s native diff filters before building any baseline, fail
closed on incomplete Git data, and make every exception explicit and reviewable.

Walkthrough fixture: [`fixtures/brownfield-legacy/`](../fixtures/brownfield-legacy/).
Incremental command implementation: [`scripts/check-changes.sh`](../scripts/check-changes.sh).

## 1. Incremental Strategy (Step by Step)

### Step 0 — Read-only audit

Measure before changing anything. Use the kit's `audit` command or run the
configured checks without mutating files:

```sh
scripts/kit-check.sh audit --report-only   # prints counts, exits 0
scripts/kit-check.sh audit                 # exits non-zero if findings exist
```

Record per-category counts (linter, rule, package) in the MR or an issue. Do
not fix anything in this step; you need a stable picture of the debt and the
noise level of each rule. On legacy repos, expect `crossconv`, `domainfields`,
and style-adjacent linters to be high-volume; note them for exceptions or
phased profiles rather than mass-rewrites.

### Step 1 — Baseline the current state

Two baselines are useful, in this order:

1. **Native Git revision baseline (preferred).** Record the commit SHA of the
   default branch before adopting the kit (for example `git rev-parse HEAD >
   .kit-baseline-rev` or simply use the MR merge-base in CI). All incremental
   checks compare against this revision or the MR merge-base. No file to maintain.
2. **Existing config suppressions (only where native diff filtering cannot
   decide).** Existing `//nolint` comments and `issues.exclude-rules` stay as
   they are; do not delete them. If a rule fires on untouched legacy code, leave
   it for the burn-down list — do not expand exclusions project-wide.

Do **not** create a custom baseline file of line numbers or a formatter that
records current findings by file hash. `golangci-lint --new-from-rev` already
handles changed lines; a custom baseline becomes stale on renames, moves, and
line shifts and silently hides new code inserted next to old lines.

### Step 2 — Enforce on new and changed code

Start blocking on a profile (usually `minimal`, then `standard` once new code is
stable) in **incremental mode**:

- CI MR jobs run incremental checks against the merge-base (below).
- New files and new packages are checked in full.
- Unchanged legacy code is not gated yet; old findings appear in the audit and
  burn-down list only.

### Step 3 — Detect regressions in modified code

Two scopes:

- **Changed lines** (default): `--new-from-rev` / `--new-from-patch` catches a
  violation on a line added or modified in this MR. Cheap, low noise.
- **Whole modified files** (`--whole-files`): any issue anywhere in a file you
  touched. Stricter; useful for teams that want "leave a file cleaner than you
  found it" or when `golangci-lint` line mapping is noisy. Trade-off: touching a
  2,000-line legacy file for one typo demands fixing every finding in it. Offer
  it as a package-level opt-in or apply it to critical directories only.

Use changed lines by default; enable `--whole-files` when the MR already
rewrites most of a file or for protected packages (`protected_packages`).

### Step 4 — Gradual debt burn-down

Schedule debt reduction outside feature MRs or as opportunistic cleanup:

1. Pick one package or one linter category per iteration (start with `errcheck`
   and `errorlint`, then `exhaustive`, then `archcheck`).
2. Fix, run full checks on that package, and commit.
3. Track remaining counts by running `scripts/kit-check.sh audit --report-only`
   in a scheduled job or appended to the PR description.
4. Move the package from incremental to full enforcement by running the profile
   with no `--new` flags for that path (or enabling a `--whole-files` clean
   package allowlist).

Never mix a large mechanical cleanup with a behavioral refactor in the same
commit; agents and reviewers cannot tell which diff caused a regression.

### Step 5 — Prevent silent baseline expansion

Once a package is clean under a profile, protect it:

- Add a full-mode (`golangci-lint run ./internal/clean/...`) CI job or rule for
  that package; failures block.
- Keep `.golangci.yml`, `archcheck.yaml`, `AGENTS.md`, CI configs, and
  `scripts/` under CODEOWNERS and gate-integrity review
  (`scripts/check-gate-integrity.sh`).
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
- Every exception is visible in the MR diff; `check-gate-integrity.sh` warns on
  added suppressions, markers, and config exclusions.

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
  (`scripts/preview-adopt.sh --target . --profile minimal`) and merge the kit
  linters into your config; keep existing linter settings, custom exclusions,
  and local plugin paths.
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

## 2. Native `golangci-lint` Diff Filtering (Preferred Over Custom Baselines)

`golangci-lint` v2 natively filters findings to changed code. Use these before
inventing any baseline format.

| Flag | What it selects | When to use |
|---|---|---|
| `--new-from-rev=REV` | Issues on lines added/changed relative to Git revision `REV` (raw `golangci-lint` compares `REV..working tree` for tracked files only; `scripts/check-changes.sh` additionally runs a filtered pass over untracked new `.go` files so local uncommitted files are never silently skipped) | Local loop and CI after computing an explicit base revision/merge-base |
| `--new-from-merge-base=REF` | Same, using the merge-base of `HEAD` and `REF` | MR CI where the target branch ref is available locally (`origin/main`), but you want the tool to compute the merge-base |
| `--new-from-patch=PATH` | Issues on lines added/changed in a unified patch file | CI pipelines that already have the MR diff patch (e.g. downloaded artifact), or non-Git review flows |
| `--whole-files` | Expands `--new-from-rev`/`--new-from-patch` to the **entire** contents of any file touched by the diff; requires one of the new-from flags | "Clean file on touch" enforcement, or when line mapping around moves is unreliable |
| `--new` | Issues in newly added/modified code relative to staged/default state; discouraged for CI | Only ad-hoc local use; its help text warns it can skip unstaged changes |

Practical notes:

- For CI, prefer an **explicit revision**: compute `MERGE_BASE` (or use the
  pipeline-provided diff base SHA) and run
  `golangci-lint run --new-from-rev="$MERGE_BASE" ./...`. This is
  deterministic and raises a clear error if the revision is missing.
- `--new-from-merge-base=origin/main` is convenient when the ref is fetched,
  but it recomputes the best common ancestor; in shallow clones the merge-base
  can be wrong or absent. Fail closed if the required ref/commit is not present.
- A finding counts as "new" if its line overlaps an added/modified line in the
  diff. That is why `--whole-files` exists for strict modes.
- `--new-from-rev` can miss issues when a file is **renamed without content
  changes** or **moved**: Git diff may treat it as a pure rename with no added
  lines. Combine with an explicit new-package/full-check step (below) and
  `--whole-files` for protected directories.

### Where `archcheck` Diff Filtering Complements Native Filtering

`archcheck` is a `go/analysis` binary, not a `golangci-lint` linter, so it does
not implement `--new-from-rev`. `scripts/check-changes.sh` bridges this:

- Computes and verifies the same merge-base/base SHA used by golangci-lint.
- With the kit-engine Go core (`bin/kit-engine`), `archcheck` findings are
  filtered at **hunk level**: a legacy `[ARCH001]` on an untouched line of a
  file you edited does not block; the same rule on a line you added or
  modified does. The POSIX-shell fallback filters at file level (any
  `archcheck` finding in a changed file or new package is reported), so
  shell-only repos are stricter, never looser.
- Findings on untouched files stay out of the MR gate either way. Use
  `--whole-files` for `golangci-lint` when you want every finding in every
  touched file.
- Build tags are honored everywhere: pass `--tags integration` (or set
  `KIT_GO_TAGS`) so violations inside `//go:build integration` files are
  caught; without the tag those files are not compiled and are silently
  out of scope — the same is true for `golangci-lint` and `go test`.
- `scripts/check-changes.sh` exit codes: `0` clean (advisory/audit findings
  allowed), `1` blocking findings (or advisory with `--fail-on-advisory`),
  `2` fail-closed baseline/environment error (missing revision, shallow
  clone, missing tool/config). It **fails closed** if the base revision or
  merge-base cannot be resolved — it never exits 0 because Git data was
  unavailable.
- Uncommitted changes in the working tree also count as changed (useful for
  local runs); CI typically compares committed HEAD to the merge-base.

### Severity tiers in incremental mode

By default every new finding is blocking. When a rule is too noisy for a
legacy area, downgrade it explicitly instead of disabling it:
`--rule-severity errcheck=advisory` (exit 0 + warning, exit 1 with
`--fail-on-advisory`) or `--rule-severity errcheck=audit` (summarized, never
blocks). See the [Rule Catalog](rule-catalog.md#three-tier-severity-model).

## 3. Git Edge Cases (Renames, Moves, Line Shifts, Deletions, New Packages)

| Case | Effect on diff-based filtering | Mitigation |
|---|---|---|
| **File rename, no content change** | Git's rename detection yields no added lines; new/changed-line filters report nothing in that file | Treat renamed files as changed files: compute changed paths with `git diff --name-status -M` and run full-file checks for renamed Go files (or enable `--whole-files`). New package paths still get full-package checks. |
| **File rename plus edits** | Only edited lines count as new; unchanged legacy lines in the new path stay hidden | Same as above: check whole renamed files for protected packages; `archcheck` filters by changed file and line, so review the rename explicitly. |
| **Code moved between files/packages** | Moved lines may appear as additions in the target and deletions in the source; context can shift line numbers | Moved code is treated as new, which is usually desirable (revalidates invariants at the new location). If Git maps poorly, `--whole-files` or `--new-from-patch` with a consistent diff gives stable results. |
| **Changed line numbers** | Diff hunks are mapped to current-file line numbers by golangci-lint | Use an explicit `--new-from-rev` base; do not cache line-number baselines across commits. |
| **Deleted files** | No findings possible; diff may still list path as deleted | Ensure scripts ignore deleted files when collecting changed Go files, and never treat "no files matched" as an error unless the diff genuinely is empty. |
| **New packages / directories** | All lines are added, so all issues are "new" | Desired. Also run the dependency test and `archcheck` on the whole new package; confirm it is listed in the layer table (`templates/arch_dep_test.go.tmpl`) and `protected_packages`/`boundaries` as appropriate. |
| **Shallow clone / missing base** | `git merge-base` or `git cat-file -e <rev>` fails; tools may report zero findings or error | Fail closed. Fetch the base explicitly and verify the commit exists before running checks (see below). |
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
base before calling the script; `scripts/check-changes.sh` itself uses
`origin/$target` as-is without fetching):

1. If an explicit base (`--base` / env) is supplied, use it.
2. Else if `CI_MERGE_REQUEST_DIFF_BASE_SHA` is set, use it.
3. Else if `CI_MERGE_REQUEST_TARGET_BRANCH_NAME` is set, use
   `origin/$CI_MERGE_REQUEST_TARGET_BRANCH_NAME` as the base ref. The CI
   example runs `git fetch --no-tags origin "$CI_MERGE_REQUEST_TARGET_BRANCH_NAME"`
   first; running `scripts/check-changes.sh` locally requires that ref to
   already exist locally.
4. Else fall back to the first resolvable ref among `origin/HEAD`,
   `origin/main`, `origin/master`, `main`, `master`.
5. Otherwise **fail with exit code 2 and an actionable message** (same for a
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

**Rules:**

- Set `GIT_DEPTH: 0` for incremental MR jobs (full clone), **or** fetch
  explicitly before checks:

  ```sh
  git fetch --no-tags --depth=1 origin "$CI_MERGE_REQUEST_DIFF_BASE_SHA" || \
    git fetch --no-tags origin "$CI_MERGE_REQUEST_TARGET_BRANCH_NAME"
  git cat-file -e "${BASE_REV}^{commit}"
  git merge-base HEAD "$BASE_REV"
  ```

  Fetching a shallow base and computing merge-base can still fail if the common
  ancestor is beyond fetched history; if `merge-base` fails, deepen or fail
  closed. `GIT_DEPTH: 0` is simpler and recommended for MR jobs; cache Go
  modules and lint caches separately so full history does not slow builds.
- `scripts/check-changes.sh` verifies `git rev-parse --verify "${BASE_REV}^{commit}"`
  and `git merge-base HEAD "$BASE_REV"` before running any linter; missing
  object, shallow-history error, or empty merge-base → exit code `2` with
  instructions. CI must not use `|| true` or `allow_failure: true` on these jobs.

## 5. Multi-Module Repositories

- With `bin/kit-engine` present, `scripts/check-changes.sh` discovers Go
  modules automatically (`--multi-module auto`, the default: every module
  containing changed files is checked, skipping `.git`, `vendor`, and
  `testdata`). `--multi-module on` forces discovery, `off` checks only the
  module at `--dir` (v0.1.0 behavior).
- Without the engine (shell fallback), exactly **one** module is checked (the
  current directory or `--dir <module>`). Run the script once per module
  containing changed files and fail the job if any invocation fails; see the
  per-module loop in [Troubleshooting](troubleshooting.md#multi-module-invocation).
- Root `golangci-lint run ./...` operates per Go module (golangci-lint skips
  nested modules unless run inside them); `archcheck` and the dependency test
  are also per-module (`templates/arch_dep_test.go.tmpl` walks up to the
  nearest `go.mod`).
- In a `go.work` workspace, `go test ./...` from root may include all modules;
  linters and `archcheck` still need per-module invocation.
- Keep one `archcheck` module per repo (for example `tools/archcheck/`) rather
  than copying it into every service module; reference it with `-config` paths
  and build it once in CI.

## 6. Walkthrough: `fixtures/brownfield-legacy/`

The fixture [`fixtures/brownfield-legacy/`](../fixtures/brownfield-legacy/) is a
small legacy-style Go module with intentional pre-existing debt: raw string
conversions, exported fields on a constructor-backed type, ignored errors,
non-exhaustive switches, and a domain package importing infrastructure. It also
contains a clean package and tests that must keep passing.

Typical local rehearsal:

```sh
cd fixtures/brownfield-legacy
git init && git add -A && git commit -m 'baseline legacy'   # in a scratch copy

# 1. Audit the legacy baseline read-only (full tree, expect findings)
../../scripts/kit-check.sh audit --report-only

# 2. Make a small MR-like change on a new branch (new file or modified func)
git checkout -b feature/new-handler
# ... add a handler that follows the rules, plus intentionally violate one rule

# 3. Incremental gate: only new/changed code is blocked
../../scripts/check-changes.sh --base main

# 4. Full legacy code is still reported by audit, not by the MR gate
```

What to observe:

- `scripts/check-changes.sh` resolves the merge-base, runs `golangci-lint` with
  `--new-from-rev`, and runs `archcheck` filtered to changed files and new
  packages.
- A violation introduced on a changed line fails with a rule ID/remediation.
- Pre-existing `golangci-lint` findings in untouched lines of the same legacy
  file do not block the MR (unless `--whole-files` is enabled). `archcheck`
  filters by changed file/new package, so a legacy file you touch is checked
  as a whole by `archcheck`.
- Deleting the base commit or running in a shallow clone without it causes a
  non-zero exit and an explicit error — never a green build.
- Renaming a legacy file: confirm the script treats the renamed file as changed
  and checks it (or warns to review with whole-file scope).

If you do not have `golangci-lint`/`archcheck` installed locally, the fixture
still demonstrates the workflow with the fallbacks documented in
[Troubleshooting](troubleshooting.md) and the CI pipeline in
[`ci/gitlab/.gitlab-ci.yml`](../ci/gitlab/.gitlab-ci.yml).

## 7. Rollout Checklist

- [ ] Audit recorded (counts per linter/rule/package) and baseline commit noted
- [ ] Chosen profile (`minimal` first) merged into existing `.golangci.yml`
      without deleting existing exclusions
- [ ] `archcheck.yaml` created; `crossconv.allow_to_basic` decided explicitly
- [ ] MR job runs `scripts/check-changes.sh` with explicit base/merge-base
- [ ] Full clone (`GIT_DEPTH: 0`) or verified base fetch; no `|| true`
- [ ] Default branch runs full checks (report-only during transition if needed)
- [ ] Generated files excluded by header/path, never hand-edited
- [ ] Gate files protected by CODEOWNERS + `check-gate-integrity.sh`
- [ ] Burn-down plan with one package/category per iteration
- [ ] Multi-module: per-module loop verified for changed modules
