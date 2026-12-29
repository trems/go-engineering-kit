# GitLab CI Setup Notes

`ci/gitlab/.gitlab-ci.yml` is an example pipeline wiring `gek` (with built-in
`gek archcheck`) into a merge-request-first GitLab workflow. Every visible job
has a `script:` block with its real work (job-level `extend`ed `before_script`
only sets up cached tools).

> **Test status:** `gek` subcommands and gate-integrity logic are tested
> locally by the kit's Go and shell test suites. Both CI examples (GitLab
> `ci/gitlab/.gitlab-ci.yml` and GitHub `ci/github/go-quality.yml`) are
> syntax-validated and schema-reviewed, but have **not** been executed on live remote runners.
> Expect to adjust image names, runner tags, proxy settings,
> and artifact policies.

> **Corporate CI adapter boundary:** this pipeline is a standalone example.
> Keep organization-specific runner tags, registry images, proxy mirrors,
> `include:` chains, and approval flows in a **separate adapter file** in your
> infrastructure repo — do not fold them into this kit or edit `gek` to
> accommodate one environment. The kit stays generic and removable; the
> adapter carries the corporate specifics and can be upgraded independently.

`gek` embeds all canonical profiles and templates and handles hunk-level
`archcheck` diff filtering, multi-module discovery, build tags
(`--tags` / `KIT_GO_TAGS`), severity tiers (`--rule-severity`,
`--severity-config`, `--fail-on-advisory`), integrated gate-integrity checks,
and JSON/Markdown reports — no copied shell scripts and no default kit source
checkout inside the consuming repository root.

The pipeline installs pinned `gek` and `golangci-lint` via `go install` (or
uses preinstalled binaries on the runner image). `gek` embeds the `archcheck`
analyzers (`gek archcheck`), linter profiles, and templates in a single binary,
so no separate `archcheck` install or kit checkout is needed. Teams on Go 1.24+
can alternatively pin `gek` via `go get -tool github.com/trems/go-engineering-kit/kit/cmd/gek@<version>`
and invoke `go tool gek` directly.

> **Version pin:** the example pipelines currently pin
> `GEK_VERSION: "83a95ba81a35209a0d26eb8896b7c986350a3706"` — a temporary,
> immutable post-#11 commit (resolved Go pseudo-version
> `v0.6.1-0.20261229111318-83a95ba81a35`). The published tag `v0.6.0`
> predates the single-binary embedded `archcheck` (#11) and would require a
> standalone `archcheck` install, so do not use `v0.6.0` or `@latest`. Once a
> post-#11 release tag is cut, moving this pin to the new tag is a separate,
> explicit maintainer step.

Validate the pipeline with CI Lint on the target instance. Keep
`cache:key:files` within your instance's entry limit (e.g. `go.sum` on
instances with a two-entry limit). See
[GitLab cache key limits](https://docs.gitlab.com/ci/yaml/#cachekeyfiles).

## What the Pipeline Runs

| Job | Stage | When | What |
|---|---|---|---|
| `prepare-tools` | prepare | every pipeline | Installs pinned `golangci-lint` v2.16.0 and `gek` via `go install` (or reuses preinstalled binaries) into `bin/` artifacts; verifies `.golangci.yml` |
| `mr-incremental` | fast | merge request | Resolves merge-base from `CI_MERGE_REQUEST_DIFF_BASE_SHA` (or target branch), fails closed if missing, runs `gek diff --base "$MERGE_BASE"` (changed code only + gate integrity — never full-repo lint) |
| `mr-incremental-whole-files` | fast | MR with `KIT_WHOLE_FILES=1` | Same with `--whole-files` (strict "clean modified files" mode) |
| `mr-test-race` | validate | MR with `KIT_MODE=brownfield` (default) | `gek test-race` — runs race tests (in a CGO-enabled job where platform/packages require it) without blocking on historical lint debt in untouched files |
| `mr-verify` | validate | MR with `KIT_MODE=greenfield` | Full-repo `gek verify` (`check`, `check-architecture`, `test-race`; reports `go-test` and `go-test-race` separately) |
| `default-branch-verify` | validate | push to default branch | Full `gek verify` in `greenfield` mode, or `gek test-race` in `brownfield` mode, plus report-only `gek audit` |
| `gate-integrity` | review | merge request | `gek gate-integrity --base "$MERGE_BASE" --strict` — flags enforcement/config/suppression edits |
| `weekly-audit` | review | schedule or manual | Report-only debt audit (`gek audit --report-only`) |

## Runner Image and Tool Install

- Default image: `golang:1.27.4-bookworm`, matching the kit's verified Go
  toolchain. Override `GO_IMAGE` to an internal mirror or digest-pinned image.
- `golangci-lint` and `gek` are installed with `go install ...@<version>` when
  not already present on the runner image. If your runners are offline or use an
  internal proxy, preinstall/mirror `golangci-lint` and `gek` in an internal
  image or configure `GOPROXY` (keep versions pinned).
- **CGO and race tests:** `gek` builds cleanly with `CGO_ENABLED=0` (and
  offline with `GOPROXY=off` given a warm module cache).
  For `gek test-race` and `gek verify`, `-race` may require `CGO_ENABLED=1` and
  a C compiler depending on platform and packages (e.g. on Linux with
  `CGO_ENABLED=0` it fails with `requires cgo`, while Go 1.27.4 `darwin/arm64`
  ran `-race` with `CGO_ENABLED=0`); when unavailable, `gek` fails closed with
  exit `2`, never silent green. `gek check`/`gek diff` CGO needs likewise
  depend on whether target packages import C. On platforms/packages requiring
  CGO for `-race`, run `gek test-race` in a separate CGO-enabled job.
- `archcheck` is built into `gek` (`gek archcheck`), so `gek` invokes itself by
  default (`--archcheck-bin` remains available as an explicit override, never
  CWD).
- `prepare-tools` uses `needs` artifacts so downstream jobs do not rebuild
  tools. If your runner image already has all tools, you can collapse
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
`git merge-base`; if either fails the job exits non-zero. **Never** add
`|| true`, `allow_failure: true`, or a fallback to full-tree lint (would fail
on legacy debt) or to skipping checks (would silently pass).

If your network policy forbids full clones, explicitly fetch the base and
verify it before `gek diff`; keep the fail-closed checks. `gek diff` itself
also refuses to run (exit `2`) when the base revision is missing.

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
Makefile.kit                      @org/go-platform
ci/                               @org/go-platform
.gitlab-ci.yml                    @org/go-platform
.go-kit-version                   @org/go-platform
```

Enable in project settings:

- **Code Owners**: require approval from Code Owners for protected branches /
  merge requests.
- **Merge request approval rules**: at least one maintainer approval, reset
  approvals on new pushes, and (optionally) block merging when new commits are
  added.
- **Protected branches**: restrict pushes to the default branch.

`gate-integrity` uses `--strict`, so warnings fail the job. If your team wants
enforcement changes to be reviewed manually rather than blocking on the tool,
change that job to omit `--strict` (warnings remain visible in the job log) and
rely on CODEOWNERS approval; keep the job required in both cases. Do not make
it `allow_failure: true`.

## Recommended Branch Protection / Workflow

1. Start existing services with `KIT_MODE: "brownfield"` (default). Open an MR → `mr-incremental`, `mr-test-race`, and `gate-integrity` run without failing on untouched legacy debt.
2. Fix code or discuss/justify any gate-integrity warnings with a CODEOWNER.
3. Squash merge to default branch → `default-branch-verify` runs `gek test-race` + report-only `gek audit`.
4. Weekly schedule → `weekly-audit` tracks debt burn-down with `gek audit --report-only`.
5. Once the repository is clean under the full profile, flip `KIT_MODE: "greenfield"` so MRs run full `mr-verify` and default-branch runs full `gek verify`.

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

- If you do not configure `archcheck.yaml`, `gek check-architecture` runs any
  dependency tests (`gek template arch_dep_test.go.tmpl > arch_dep_test.go`)
  and skips `archcheck`.
- For a Go module nested inside a non-Go repo, pass `--dir <subdir>` to `gek`
  commands.
- If your default branch is not `main`, rules compare against
  `$CI_DEFAULT_BRANCH`, so no change is needed.
- Keep tool versions pinned and identical to local developer tooling; bumping
  `golangci-lint` requires `golangci-lint config verify` and a full re-check
  (see [Troubleshooting](../../docs/troubleshooting.md)).
