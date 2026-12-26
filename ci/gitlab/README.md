# GitLab CI Setup Notes

`ci/gitlab/.gitlab-ci.yml` is an example pipeline wiring the kit's scripts into
a merge-request-first GitLab workflow. Every visible job has a `script:` block
with its real work (job-level `extend`ed `before_script` only sets up cached
tools).

> **Test status:** the shell logic in `scripts/kit-check.sh`,
> `scripts/check-changes.sh`, and `scripts/check-gate-integrity.sh` is tested
> locally by the kit's test suite. The GitLab YAML is YAML-validated and
> schema-reviewed (every job has a `script:`, stages/needs/rules/artifacts use
> standard GitLab keywords), but it has **not** been executed on a live GitLab
> instance. Expect to adjust image names, runner tags, proxy settings, and
> artifact policies.

> **Corporate CI adapter boundary:** this pipeline is a standalone example.
> Keep organization-specific runner tags, registry images, proxy mirrors,
> `include:` chains, and approval flows in a **separate adapter file** in your
> infrastructure repo — do not fold them into this kit or edit its scripts to
> accommodate one environment. The kit stays generic and removable; the
> adapter carries the corporate specifics and can be upgraded independently.

When `bin/kit-engine` (built from the kit's `kit/` module) is present on the
runner, the wrapper scripts automatically delegate to it for hunk-level
`archcheck` diff filtering, multi-module discovery, build tags
(`--tags` / `KIT_GO_TAGS`), severity tiers (`--rule-severity`,
`--severity-config`, `--fail-on-advisory`), and JSON/Markdown reports.
`prepare-tools` builds the engine when `KIT_DIR` exists and passes it in
the `bin/` artifact. For the [adoption layout](../../docs/adoption.md), set
`KIT_DIR: "tools/kit"` and `ARCHCHECK_DIR: "tools/archcheck"`. Without the
engine the scripts fall back to one module and text output.

Validate the pipeline with CI Lint on the target instance. The example uses
five `cache:key:files` entries. On instances with a two-entry limit, reduce
the list to `go.sum` and `"tools/*/go.sum"` for this layout. See
[GitLab cache key limits](https://docs.gitlab.com/ci/yaml/#cachekeyfiles).

## What the Pipeline Runs

| Job | Stage | When | What |
|---|---|---|---|
| `prepare-tools` | prepare | every pipeline | Installs pinned `golangci-lint` v2.16.0 and builds available tools from `ARCHCHECK_DIR` and `KIT_DIR` into `bin/` artifacts; verifies `.golangci.yml` |
| `mr-incremental` | fast | merge request | Resolves merge-base from `CI_MERGE_REQUEST_DIFF_BASE_SHA` (or target branch), fails closed if missing, runs `scripts/check-changes.sh --base "$MERGE_BASE"` (changed code only — never full-repo lint) |
| `mr-incremental-whole-files` | fast | MR with `KIT_WHOLE_FILES=1` | Same with `--whole-files` (strict "clean modified files" mode) |
| `mr-test-race` | validate | MR with `KIT_MODE=brownfield` (default) | `scripts/kit-check.sh test-race` — runs tests without blocking on historical lint debt in untouched files |
| `mr-verify` | validate | MR with `KIT_MODE=greenfield` | Full-repo `check`, `check-architecture`, `test-race` |
| `default-branch-verify` | validate | push to default branch | Full `verify` in `greenfield` mode, or `test-race` in `brownfield` mode, plus report-only `audit` |
| `gate-integrity` | review | merge request | `scripts/check-gate-integrity.sh --base "$MERGE_BASE" --strict` — flags enforcement/config/suppression edits |
| `weekly-audit` | review | schedule or manual | Report-only debt audit |

## Runner Image and Tool Install

- Default image: `golang:1.27.4-bookworm`, matching the kit's verified Go
  toolchain. Override `GO_IMAGE` to an internal mirror or digest-pinned image.
- `golangci-lint` is installed with `go install ...@v2.16.0` when not already
  present at the pinned version. If your runners are offline or use an internal
  proxy, preinstall/ mirror both `golangci-lint` and `archcheck` in an internal
  image and replace the install step (keep the version pinned).
- `archcheck` is built from committed source in `ARCHCHECK_DIR` (default
  `archcheck` in this kit; in consuming repos usually `tools/archcheck/`), so it
  is reproducible and never enters your application module's dependencies.
  Set `ARCHCHECK_DIR` if your path differs.
- `prepare-tools` uses `needs` artifacts so downstream jobs do not reinstall
  tools. If your runner image already has both tools, you can collapse
  `prepare-tools` and the `bin/` artifact logic.
- Jobs write caches inside `.cache/` in the project directory (`GOCACHE`,
  `GOMODCACHE`, `GOLANGCI_LINT_CACHE`) and cache them keyed on `go.sum` files.
  Adjust paths if your runner uses a persistent shared cache.

## Shallow Clone Pitfalls

MR jobs set `GIT_DEPTH: "0"` because diff filtering and merge-base computation
need the base commit and common ancestor. GitLab runner/global settings may
override or default to shallow clones (`GIT_DEPTH: 20`). Keep `GIT_DEPTH: "0"`
on `mr-incremental`, `mr-incremental-whole-files`, and `gate-integrity`.

The jobs resolve the base in this order:

1. `CI_MERGE_REQUEST_DIFF_BASE_SHA` (preferred; matches the MR diff GitLab shows)
2. fetch `CI_MERGE_REQUEST_TARGET_BRANCH_NAME` → `origin/<target>` → `git merge-base`
3. otherwise fail with an explicit error

Every branch verifies the commit with `git cat-file -e` and computes a non-empty
`git merge-base`; if either fails the job exits 1. **Never** add `|| true`,
`allow_failure: true`, or a fallback to full-tree lint (would fail on legacy
debt) or to skipping checks (would silently pass).

If your network policy forbids full clones, explicitly fetch the base and
verify it before `scripts/check-changes.sh`; keep the fail-closed checks.
`scripts/check-changes.sh` itself also refuses to run when the base revision is
missing.

## Protecting Enforcement Files (CODEOWNERS + MR Approval)

Add a `CODEOWNERS` entry (GitLab supports `.gitlab/CODEOWNERS` or root
`CODEOWNERS`) so changes to the gate require maintainer review. Example —
replace team/user names with your own:

```gitlab
# .gitlab/CODEOWNERS
.golangci.yml                     @org/go-platform
archcheck.yaml                    @org/go-platform
AGENTS.md                         @org/go-platform
docs/project-specific-rules.md    @org/go-platform
scripts/kit-check.sh              @org/go-platform
scripts/check-changes.sh          @org/go-platform
scripts/check-gate-integrity.sh   @org/go-platform
ci/                               @org/go-platform
.gitlab-ci.yml                    @org/go-platform
tools/archcheck/                  @org/go-platform
```

Enable in project settings:

- **Code Owners**: require approval from Code Owners for protected branches /
  merge requests.
- **Merge request approval rules**: at least one maintainer approval, reset
  approvals on new pushes, and (optionally) block merging when new commits are
  added.
- **Protected branches**: restrict pushes to the default branch.

`gate-integrity` uses `--strict`, so warnings fail the job. If your team wants
enforcement changes to be reviewed manually rather than blocking on the script,
change that job to omit `--strict` (warnings remain visible in the job log) and
rely on CODEOWNERS approval; keep the job required in both cases. Do not make
it `allow_failure: true`.

## Recommended Branch Protection / Workflow

1. Start existing services with `KIT_MODE: "brownfield"` (default). Open an MR → `mr-incremental`, `mr-test-race`, and `gate-integrity` run without failing on untouched legacy debt.
2. Fix code or discuss/justify any gate-integrity warnings with a CODEOWNER.
3. Squash merge to default branch → `default-branch-verify` runs `test-race` + report-only `audit`.
4. Weekly schedule → `weekly-audit` tracks debt burn-down with `--report-only`.
5. Once the repository is clean under the full profile, flip `KIT_MODE: "greenfield"` so MRs run full `mr-verify` and default-branch runs full `verify`.

## Optional Job: nilaway Audit

If your project uses the optional `nilaway` nil-safety audit, add a manual or
scheduled `allow_failure: true` job pinned to a specific version:

```yaml
nilaway-audit:
  stage: review
  image: $GO_IMAGE
  rules:
    - if: '$CI_PIPELINE_SOURCE == "schedule"'
  allow_failure: true
  script:
    - go install go.uber.org/nilaway/cmd/nilaway@<pinned-version>
    - nilaway -include-errors-in-files="$PWD" ./...
```

Do not make it a required MR gate: experiments measured ≥50% false positives on
idiomatic Go contracts.

## Adapting to Your Repo

- If you do not use `archcheck`, delete the `ARCHCHECK_DIR` build step and keep
  the dependency test (`templates/arch_dep_test.go.tmpl`) in `check-architecture`.
- If scripts live in a subdirectory, adjust `scripts/...` paths consistently.
- If your default branch is not `main`, rules compare against
  `$CI_DEFAULT_BRANCH`, so no change is needed.
- Keep tool versions pinned and identical to local developer tooling; bumping
  `golangci-lint` requires `golangci-lint config verify` and a full re-check
  (see [Troubleshooting](../../docs/troubleshooting.md)).
