# Changelog

All notable changes to `go-engineering-kit` are documented here.
Format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/);
versions follow [Semantic Versioning](https://semver.org/).

## [Unreleased]

### Added

- **`gek arch-query explain|propose` (read-only pre-edit policy queries)** —
  explain one source file's archcheck policy context (module, package import
  path incl. external `_test` identity, config provenance, protected status,
  `architecture_summary`, `package_layout` membership, applicable boundaries
  with configured/effective severities, build-selection limits) and propose
  one prospective import edge evaluated with the same
  `archcheck.BoundaryEvaluator` as `[ARCH004]` plus the layered severity
  engine (CLI > severity-config > archcheck.yaml; configured `off` can never
  be reactivated). Exit `0` allowed / `1` denied (any effective non-off
  denial) / `2` excluded-indeterminate or validation error. Fail-closed path
  validation (traversal, symlinks, skipped dirs, unowned or inactive-module
  files, ambiguous or future `*_test.go`), prospective files evaluated as
  ordinary non-generated source. New reusable `kit/internal/archquery`
  package; `docs/public-contract.md` inventory grows 19 -> 20 subcommands.

### Changed

- **Single binary (`gek archcheck`) and single root Go module** — merged
  `archcheck/` into the root module `github.com/trems/go-engineering-kit` and
  exposed the analyzers directly as `gek archcheck` (preserving exit codes
  `0`/`1`/`2`/`3` and fail-closed config validation). `gek` invokes its built-in
  `gek archcheck` by default (`--archcheck-bin` remains an explicit override)
  and `gek doctor` reports `archcheck` as `built-in`, eliminating the separate
  `archcheck` binary and nested `archcheck/vX.Y.Z` tag.
- **`runtime/debug.ReadBuildInfo()` fallback in `gek version`** — `go install`
  and Go 1.24+ `go tool gek` builds automatically report module version, VCS
  revision (with `-dirty` suffix when modified), and build timestamp without
  `-ldflags -X` (explicit `-ldflags -X` still takes precedence).
- **Go-native distribution (`go install` / `go tool`)** — retired
  `kit/cmd/release`, `make release-artifacts`, manual tarball/`SHA256SUMS`
  packaging, and the CI `release-candidate` job in favor of standard Go module
  distribution (`go get -tool` / `go install`).

## [v0.6.0] - 2026-12-29

Milestone M8: opt-in, strictly audit-only review signals integrated into
`--design-metrics` and documented via `--explain-metrics` (code-as-SSOT in
`kit/internal/metrics/spec.go`). Zero new external dependencies; M8 signals
never affect `DecideExit` or exit codes (`0`/`1`/`2`). Tagged at `v0.6.0` and
`archcheck/v0.6.0` for `go install` (no new prebuilt GitHub Release archives
attached yet; `v0.5.1` remains the latest release with published checksummed
tarballs).

### Added

- **Logical layer dependency cycles (`layer-cycle`)** — `gek audit
  --design-metrics` projects intra-module imports onto logical layers
  (`internal/<layer>`, `pkg/<layer>`, `cmd/<layer>`, or the first non-root
  directory segment) and detects directed cycles between distinct layers with
  sample concrete package edges (`design_metrics.layer_cycles`).
- **Exported API growth (`exported-api-growth`)** — `gek diff --design-metrics`
  flags meaningful exported symbol growth on modified or newly added packages
  even when `depth_ratio` stays flat or increases.
- **Temporal coupling (`temporal-coupling`)** — `gek audit --design-metrics`
  inspects bounded read-only git history (last 200 non-merge commits, ignoring
  bulk commits touching >20 packages; gracefully skipped outside git or in
  shallow/single-commit repos, never mutating `.git/index`) to identify
  co-changing package pairs (`design_metrics.temporal_coupling`).
- **Suppressions inventory & new suppressions (`suppression-inventory`,
  `new-suppressions`)** — AST-based counting of non-generated `//nolint`,
  `// archcheck:dto`, and testing `Skip`/`Skipf`/`SkipNow` calls per package
  in `audit` (`design_metrics.suppressions`) and per touched package delta in
  `diff` (`design_metrics_delta.suppression_deltas`, including test-only PRs).
- **Dependency drift (`dependency-drift`)** — stdlib-only `go.mod` parser
  summarizing direct, indirect, and replace counts per active module in `audit`
  (`design_metrics.dependencies`) and reporting added/removed/version-changed
  direct module dependencies vs merge-base in `diff`
  (`design_metrics_delta.dependency_drift`).
- **Renderers & verification** — `text`, `json`, `markdown`, and `summary`
  render the new optional blocks cleanly (strictly omitted when empty or when
  `--design-metrics` is unset), keeping `gek compare` compatibility intact;
  added unit tests (`kit/internal/metrics/m8_signals_test.go`,
  `kit/internal/report/m8_render_test.go`) and E2E suite
  `tests/test_m8_audit_signals.sh` wired into `tests/verify_all.sh`.

### Fixed

- `gek gate-integrity` reports only existing untracked gitignored gate files
  (previously committed after `v0.5.1`).

## [v0.5.1] - 2026-12-27

Released at
[`github.com/trems/go-engineering-kit/releases/tag/v0.5.1`](https://github.com/trems/go-engineering-kit/releases/tag/v0.5.1)
— a patch release with **no functional CLI changes** vs `v0.5.0`, which
remains available at
[`.../releases/tag/v0.5.0`](https://github.com/trems/go-engineering-kit/releases/tag/v0.5.0).
Release archives and `SHA256SUMS` are published on the release page.

### Added

- **Canonical Go module paths** — root module
  `github.com/trems/go-engineering-kit` and nested analyzer module
  `github.com/trems/go-engineering-kit/archcheck`, enabling
  `go install github.com/trems/go-engineering-kit/kit/cmd/gek@v0.5.1` (tag
  `v0.5.1`) and
  `go install github.com/trems/go-engineering-kit/archcheck/cmd/archcheck@v0.5.1`
  (nested module tag `archcheck/v0.5.1`). `v0.5.1` is the first release
  supporting `go install`; `v0.5.0` was built with the previous
  `go-engineering-kit` module path.
- **License and governance files** — Apache-2.0 `LICENSE`, plus `NOTICE`,
  `SECURITY.md`, `CONTRIBUTING.md`, and `CODE_OF_CONDUCT.md`.

### Changed

- Public documentation cleanup and private-adopter redaction (no private
  repository names, run IDs, or personal paths in public docs).

## [v0.5.0] - 2026-12-27

Released at
[`github.com/trems/go-engineering-kit/releases/tag/v0.5.0`](https://github.com/trems/go-engineering-kit/releases/tag/v0.5.0)
from `main` `01a9160` — the first release with published checksummed binaries
(darwin/{amd64,arm64}, linux/{amd64,arm64} archives plus `SHA256SUMS`), verified
by a real pilot in a private adopter repository; gate `#6` closed) and live
hosted consumer CI (gate `#7` closed). This release ships M6, the v0.4.0
tooling work, and M7 together:

### Added

- **Unified `gek` CLI (M6)** — `kit/cmd/gek` under the root `go.mod` with
  embedded `assets.go`, replacing `kit-engine` and the shell wrappers
  (retired without compatibility aliases): `check`, `check-architecture`,
  `test`, `test-race`, `verify`, `diff`, `audit`, `modules`,
  `gate-integrity`, `init`, `doctor`, `template`. Consumer `Makefile.kit`
  targets delegate only to `gek`; `archcheck` stays the standalone analyzer
  module.
- **Version metadata (v0.4.0)** — `gek version [--format text|json]` and
  `archcheck -version` with link-time-injected build metadata (`-ldflags -X`;
  never derived from git at runtime) and the verified toolchain report
  (Go 1.27.4, golangci-lint 2.16.0).
- **Reproducible release artifacts (v0.4.0)** — `make release-artifacts`
  builds the four platform archives plus `SHA256SUMS`, byte-identical across
  repeated builds and source directories on the same host OS/arch compiler.
- **`gek upgrade` (v0.4.0)** — offline (embedded assets) config refresh
  reusing the `gek init` planner; dry-run default, never overwrites local
  edits (`*.kit-new` staging), `--dry-run --apply` fails closed (exit `2`).
- **`gek explain` (v0.4.0)** — offline explanations for `ARCH001`–`ARCH005`
  (`--list`, text/json/markdown); unknown rule exits `2`.
- **Report formats (M7)** — `diff`/`audit`/`check`/`verify`/
  `check-architecture` accept `--format gitlab|sarif|summary`; gate exit
  codes unchanged across formats.
- **`gek compare` (M7)** — new/fixed/existing deltas between two complete
  audit JSON reports, gated by comparability evidence; non-comparable reports
  return exit `0` with `comparable: false` and concrete reasons (exit `2`
  only on unreadable/unparseable JSON or invalid flags).
- **Consumer E2E suite** — standalone consumer CLI E2E test driving a scratch
  consumer repository through `init`/`doctor`/`check`/`verify`/`upgrade`/
  rollback from release artifacts (`tests/test_e2e_consumer.sh`).
- **Maintainer CI** — `.github/workflows/ci.yml`: full verification job plus a
  non-publishing release-candidate job (cross-directory reproducibility,
  tamper rejection, fresh-install smoke test, upgrade/rollback flow) with
  SHA-pinned actions, a checksum-verified golangci-lint tarball, read-only
  token, and a 7-day non-publishing workflow artifact.
- **Release runbook** — manual tag/GitHub Release publishing, candidate
  verification, install/upgrade/rollback procedures
  ([docs/releasing.md](docs/releasing.md)).

### Hardened

- Review fixes `#1`–`#5`: audit comparability evidence pinned with
  `gek_commit`/`go_platform` (`#2`); gate hardening (option-like base refs
  rejected, `.go-kit-version` edits flagged, future `.github/workflows`
  handled as a gate-file directory candidate); release/upgrade hardening
  (pinned `GOENV`/`attributesFile`, bounded upgrade diffs, stale-archive
  rejection, hardened checksum verification); honest failed-run
  SARIF/summary output and non-empty SARIF messages for textless gate
  findings; effective-`go env` build context recorded and verified in
  runner evidence.

### Release verification

- Real pilot in a private adopter repository: initial pilot plus repeat-pilot
  and the `v0.5.0` upgrade/rollback flow (4/4 exit 0, 0 findings, 16 justified
  inline `//nolint:`, 0 false blocks).
- Live hosted consumer CI green; details private (`gek 0.5.0` `01a9160`
  `linux/amd64`: `doctor`/`check-architecture`/`verify`, 0 findings).

## [M5–M5.5] - historical (implemented pre-`gek`; shipped in v0.5.0)

M5 (v0.3.0-dev) — Ousterhout Phase 2: opt-in design telemetry and an
experimental pass-through audit analyzer. Implemented when `kit-engine` and
the shell wrappers were still current; both were retired in v0.3.0 (M6), so
the `kit-engine`/`scripts/` command names below are historical.

### Added

- **Structural design telemetry (`kit-engine audit --design-metrics`)**:
  stdlib-only `kit/internal/metrics` package computing per-package `files`,
  `impl_loc`, `exported_symbols`, `depth_ratio`, `internal_fan_in`,
  `internal_fan_out`, `max_interface_methods`, and `top_functions` (top 5
  longest non-test, non-generated functions) with build-tag awareness.
  Strictly informational (never affects `DecideExit` or exit codes); omitted
  from text/json/markdown unless `--design-metrics` is passed. Forwarded by
  `scripts/kit-check.sh audit --design-metrics` (fail-closed exit `2`
  without `kit-engine`).
- **Experimental `[ARCH005]` `passthrough` analyzer** (`archcheck/`): flags
  single-statement functions/methods that forward parameters verbatim to
  another non-builtin, non-type-conversion callee, plus 0-arg same-name
  field forwarding (`r.dep.Foo()`) excluding Go protocol methods. Disabled
  (`off`) when omitted from `archcheck.yaml`; defaults to `audit`
  (non-blocking) when `enabled: true` without explicit `severity`. Supports
  `ignore_tests`, `allow_in_paths`, `ignore_funcs`, and `--rule-severity
  ARCH005=...`.
- **Code-as-SSOT metric help (`--explain-metrics`) & Review Radar (M5.5)**:
  - `kit/internal/metrics/spec.go` defines single-source-of-truth threshold
    constants and structured metadata (`MetricSpec`, `SignalSpec`,
    `DeltaCueSpec`) rendered by `Explain(text|json|markdown)` and guarded by
    a reflection test against `report.PackageMetrics`.
  - `--explain-metrics` on `kit-engine audit` and `check-changes` (and
    shell wrappers; fail-closed exit `2` without engine) prints the help
    and exits `0` immediately without requiring `go.mod` or a git repo.
  - Review Radar (`design_metrics.signals`): informational `shallow-api`,
    `wide-interface`, `high-fan-out`, and `long-function` cues derived from
    the same SSOT constants.
  - Read-only PR diff delta (`check-changes --design-metrics`,
    `design_metrics_delta`): compares merge-base (in-memory via
    `diff.NewReadOnlyGitCmd`, zero `.git/index` writes) against the working
    tree for touched packages (`added`/`modified`/`deleted` + regression cues
    and Review Radar signals). Never affects `DecideExit` or exit codes.
- **Verification suite**: `tests/test_m5_telemetry.sh` (wired into
  `tests/verify_all.sh`).

## [v0.2.0] - 2026-12-25

Three-tier severity, a hardened Go core for incremental enforcement,
Ousterhout design discipline, strict self-dogfooding, and non-clobbering
adoption.

### Added

- **`kit-engine` Go core** (`kit/`, own `go.mod`, stdlib + `yaml.v3` only;
  built to `bin/kit-engine`): hunk-level `archcheck` diff filtering (findings
  are judged per changed line, not per touched file), automatic multi-module
  discovery (`--multi-module auto|on|off`), `go.work` and orphan `.go` file
  coverage validation (fail-closed exit `2`), unified build-tag propagation
  (`--tags`, `$KIT_GO_TAGS`, `-tags=` in `GOFLAGS`) separated from explicit
  `--run-tagged-tests`, and structured `text`/`json`/`markdown` reporting
  (including `module_plan`, context, tool versions/stats, and columnless
  `file:line:` diagnostics). Subcommands: `check-changes`, `audit`,
  `check-architecture`, `gate-integrity`, `modules`.
- **Unified policy layer (`DecideExit`)**: single source of truth across
  `check-changes`, `audit`, and `check-architecture`. Collects all active
  diagnostics (forcing `archcheck -min-severity=audit` so `advisory` findings
  stay visible and promotable), preserves native `golangci-lint` `Severity`
  as `tool_severity`, and maps blocking/advisory/audit/off consistently
  (including `audit --fail-on-advisory` and `verify` engine delegation).
- **Thin shell wrappers** (`scripts/`): `kit-check.sh`, `check-changes.sh`,
  and `check-gate-integrity.sh` delegate to `bin/kit-engine` when available
  (each delegated subcommand receives only the flags its kit-engine FlagSet
  defines, with `--kit-root` forwarded so vendored/PATH-installed binaries
  find kit profiles) and keep clean POSIX-shell fallbacks for shell-only
  repos. New flags on the wrappers: `--tags`, `--multi-module`,
  `--run-tagged-tests`, `--severity-config`, `--rule-severity <rule>=<level>`
  (repeatable), `--fail-on-advisory`, `--format <text|json|markdown>`,
  `--kit-root`, `--kit-engine-bin`. `--allow-parallel-runners` is passed to
  `golangci-lint` unless `KIT_ALLOW_PARALLEL_RUNNERS=0` (which is also
  forwarded to the engine as `--allow-parallel-runners=false`).
- **Three-tier independent severity model**: `blocking` (fails the gate),
  `advisory` (exit 0 + warning; exit 1 with `--fail-on-advisory`), `audit`
  (tracked in summaries, never blocks), `off` (skipped). Configurable per
  rule via `archcheck.yaml` `severity:`, `--rule-severity`, or a
  `--severity-config` YAML file (`version: 1`).
- **`archcheck.yaml` options** (backward compatible): top-level
  `exclude_tests`; per-analyzer `severity` and `ignore_tests`; `ctorbypass`
  `allow_in_paths` / `allow_in_funcs`; `crossconv`
  `allow_target_packages`; boundary path `**/internal/infrastructure/**`
  style globs; order-independent `[ARCH004]` reporting (emits every matching
  boundary violation with its boundary name `[ARCH004:<name>]`).
- **Ousterhout design discipline (M4)**:
  - `templates/AGENTS.md` (107 lines, under the ~110-line cap) adds 7
    falsifiable `Design and Module Quality` rules (deep modules, information
    hiding, pull complexity downward, decompose by knowledge, narrow
    consumer-side interfaces, benign edge cases, no metric gaming).
  - `docs/architecture.md`, `docs/philosophy.md`, and `docs/agent-workflow.md`
    add Go module-design guidance and `Ousterhout Design Red Flags` for
    independent reviews.
  - Paired compiling examples: `examples/modeling/deep_modules.go` (with
    tests) and `examples/antipatterns/shallow_modules.go` (`antipattern` tag).
  - `profiles/strict/.golangci.yml` adds high-ceiling structural signals
    `interfacebloat` (`max: 10`), `nestif` (`min-complexity: 6`), and
    `gocognit` (`min-complexity: 30`) with `_test.go` exclusions and
    documented brownfield demotion in `docs/rule-catalog.md` (leaving
    `minimal` and `standard` unchanged and rejecting gaming-prone linters
    such as `funlen`, `cyclop`, `lll`, `varnamelen`, and `flag-parameter`).
- **Self-dogfooding gate**: `make dogfood` and the `dogfood: strict lint
  (kit+archcheck)` step in `tests/verify_all.sh` verify both `kit/` and
  `archcheck/` pass `profiles/strict/.golangci.yml` with 0 issues.
- **Gate-integrity v0.2.0 rules** (both engine and shell fallback):
  `EXEMPTION-WIDEN` for widened exemptions (`ignore-package-globs`,
  `exclude-rules`, `check-blank: false`, `exclude_tests: true`,
  `ignore_tests: true`, `allow_in_paths`, `allow_in_funcs`,
  `allow_target_packages`), `SEVERITY-DOWNGRADE` for `severity: advisory|
  audit|off`, `GITIGNORE-HIDDEN` when a gate file matches `.gitignore` (the
  full gate-file set, in both the engine core and the shell fallback), and
  `Makefile.kit` / `kit-severity.y(a)ml` / `.gitlab-ci*.y(a)ml` as gate files.
- **Non-shadowing `preview-adopt.sh`**: treats `.golangci.yaml` <->
  `.golangci.yml` and `.archcheck.yaml` <-> `archcheck.yaml` as conflicts,
  writes kit templates to `.kit-new` instead of shadowing existing configs,
  refuses write-through onto symlinks (including dangling targets), and warns
  when `.gitignore` would hide adopted files.
- **`Makefile.kit`**: no longer sets `SHELL` (including it never clobbers a
  repo's `SHELL := /bin/bash`); canonical `kit-test` / `kit-test-race`
  targets with `test:`/`test-race:` aliases that add `kit-test` as an extra
  prerequisite when the repo already defines `test:` (skip entirely with
  `KIT_NO_TEST_ALIAS := 1`); `KIT_GO_TAGS` propagated to every tool;
  `KIT_ARCHCHECK_MIN_SEVERITY` (default `audit`) passed to the standalone
  `archcheck` fallback.
- **Verification suites** (`tests/verify_all.sh`, 19/19): added
  `test_m0_reliability.sh`, `test_m1_incremental.sh`, `test_m2_coverage.sh`,
  `test_m3_policy_and_adoption.sh`, and `test_m4_design_quality.sh`, plus
  `make build-kit-engine`, `make test-kit-engine`, and `make dogfood`.

### Changed

- **Read-only git SSOT (`M0`–`M3`)**: `diff.NewReadOnlyGitCmd` (shared by
  both `diff` and `gate`) pins `GIT_OPTIONAL_LOCKS=0`, 6 defensive `-c`
  overrides (`core.quotePath=false`, `diff.autoRefreshIndex=false`,
  `color.ui=false`, `diff.noprefix=false`, `diff.mnemonicPrefix=false`,
  `diff.relative=false`), and process-group cancellation so read-only checks
  never mutate `.git/index` or get bypassed by user git config. Shell
  fallbacks mirror this via `git_ro()`.
- **Exact incremental diff & attribution (`M1`)**: single-snapshot diff
  handling for typechanges (`T`), tricky `" b/"` paths, pure renames, and
  spaces/Unicode; shell fallback removes `--new-from-rev` in favor of a
  single lint pass with exact filtering.
- **Profile path resolution & coverage (`M2`)**: `profiles/strict/.golangci.yml`
  uses `relative-path-mode: cfg` for copied configs, while `kit-engine` and
  shell scripts materialize a temporary kit-profile copy with `gitroot` (in
  git repos) or `gomod` (outside git) so `/cmd/` in ancestor paths never
  disables `forbidigo`; `go test -json` distinguishes build/setup errors
  (exit `2`) from real test failures (exit `1`).
- **Fail-closed shell fallbacks**: shell wrappers exit `2` when
  `kit-engine` is unavailable for `--multi-module on`, `--rule-severity`, or
  `--severity-config`, and when `archcheck` exits `0` with diagnostics.
  `check-gate-integrity.sh` preserves `check-ignore` stderr and handles
  untracked gate files under `--base --include-working-tree`.
- **Dogfooding cleanup**: `kit/` (40 → 0 issues) and `archcheck/` (35 → 0
  issues) pass `profiles/strict/.golangci.yml` cleanly, including a
  fail-closed `CheckGoWorkCoverage` fix for non-`ErrNotExist` `os.Stat`
  errors, honest caller `context.Context` propagation, `exec.CommandContext`
  in CLI tests, and responsibility-based decomposition (0 `//nolint` added
  in `kit/`, contract-only `nilnil`/`gochecknoglobals` notes in `archcheck/`).
- `docs/` document the severity model, engine delegation, tags, and
  multi-module behavior; CI examples (`ci/gitlab/.gitlab-ci.yml`,
  `ci/github/go-quality.yml`) build `kit-engine` alongside `archcheck`;
  `ci/gitlab/README.md` adds a corporate CI adapter boundary note.

### Known Limitations

- Static analysis enforces floors, not architectural ceilings; semantic design
  quality still requires human/cross-family review.
- Some failure classes remain review/test-only (for example infrastructure
  errors silently converted into empty successes).
- `gochecksumtype` checks exhaustiveness only inside the sum type's declaring
  package.
- The shell fallbacks check one module at a time and print text only;
  severity tiers, multi-module discovery, and JSON/Markdown output require
  `bin/kit-engine`.
- Verified against Go 1.27.4 and golangci-lint 2.16.0; other versions may need
  config adjustments.

## [v0.1.0] - 2026-12-22

Initial public release. A standalone toolkit for keeping Go services structurally
sound while humans and multiple coding agents edit them.

### Added

- **Linter profiles** (`profiles/`), golangci-lint v2 schema:
  - `minimal` — adoption profile: standard linter set + `errorlint` +
    `nolintlint`; low noise for brownfield MRs and small tools.
  - `standard` — recommended default for active Go services: correctness,
    exhaustiveness, resource/context lifetime, import boundaries, test hygiene.
  - `strict` — standard plus serialization tags, printing/exit discipline,
    globals, `noctx`, `nilnil`, and targeted `revive` rules; shipped with a
    matching `archcheck.yaml`.
- **`archcheck` analyzer** (`archcheck/`, standalone Go module with its own
  `go.mod`, `go/analysis` multichecker):
  - `[ARCH001]` `ctorbypass` — blocks composite-literal/`new(T)` construction
    bypassing `New<T>`/`Parse<T>` constructors outside the declaring package.
  - `[ARCH002]` `crossconv` — blocks named-domain-type conversions to/from raw
    basic or other named types outside the declaring package, with optional
    `allow_to_basic` brownfield mode.
  - `[ARCH003]` `domainfields` — requires exported fields on constructor-backed
    domain structs to be explicit DTO projections with `// archcheck:dto <reason>`.
  - `[ARCH004]` `domainboundary` — configurable YAML import boundaries with
    exact, prefix, and `*`/`**` glob matching.
  - Fail-closed config discovery (`archcheck.yaml` / `.archcheck.yaml`), strict
    YAML key validation, generated-file skipping, alias/generics handling.
- **Scripts & command interface** (`scripts/`, `Makefile`):
  - `kit-check.sh` with `check-fast`, `check`, `check-architecture`,
    `check-changes`, `audit`, `test`, `test-race`, `verify`.
  - `check-changes.sh` — brownfield incremental enforcement on changed code
    only, failing closed when the base revision or merge-base is unavailable.
  - `check-gate-integrity.sh` — review warnings when a change weakens
    enforcement config, adds suppressions, or alters CI/agent rules.
  - `preview-adopt.sh` — non-destructive dry-run preview of kit adoption.
- **Templates** (`templates/`): compact `AGENTS.md` for consuming repos,
  fill-in `project-specific-rules.md`, commented `archcheck.yaml`, includeable
  `Makefile.kit`, and a dependency-free `go/parser` package dependency test.
- **CI examples** (`ci/`): GitLab MR-first pipeline with merge-base incremental
  checks, caching, fail-closed clone handling, and a gate-integrity review job;
  optional GitHub Actions workflow.
- **Documentation** (`docs/`): philosophy, Go domain-modeling architecture guide
  (17 topics plus "When Primitives Win"), adoption and distribution options,
  brownfield incremental adoption, cross-agent workflow with anti-gaming guide,
  rule catalog, troubleshooting, and an empirically honest research summary.
- **Examples and fixtures**: modeling and antipattern examples, plus fixture
  modules for small CLI, layered service, legacy brownfield, and
  non-standard layouts.

### Known Limitations

- Static analysis enforces floors, not architectural ceilings; semantic design
  quality still requires human/cross-family review.
- Some failure classes remain review/test-only (for example infrastructure
  errors silently converted into empty successes).
- `gochecksumtype` checks exhaustiveness only inside the sum type's declaring
  package.
- Verified against Go 1.27.4 and golangci-lint 2.16.0; other versions may need
  config adjustments.
