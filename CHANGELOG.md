# Changelog

All notable changes to `go-engineering-kit` are documented here.
Format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/);
versions follow [Semantic Versioning](https://semver.org/).

## [v0.2.0] - 2026-12-22

Three-tier severity, a Go core for incremental enforcement, and non-clobbering
adoption.

### Added

- **`kit-engine` Go core** (`kit/`, own `go.mod`, stdlib + `yaml.v3` only;
  built to `bin/kit-engine`): hunk-level `archcheck` diff filtering (findings
  are judged per changed line, not per touched file), automatic multi-module
  discovery (`--multi-module auto|on|off`), unified build-tag propagation
  (`--tags`, `$KIT_GO_TAGS`, `-tags=` in `GOFLAGS`), and structured
  `text`/`json`/`markdown` reporting (including columnless `file:line:`
  diagnostics). Subcommands: `check-changes`, `audit`, `check-architecture`,
  `gate-integrity`, `modules`.
- **Thin shell wrappers** (`scripts/`): `kit-check.sh`, `check-changes.sh`,
  and `check-gate-integrity.sh` delegate to `bin/kit-engine` when available
  (each delegated subcommand receives only the flags its kit-engine FlagSet
  defines, with `--kit-root` forwarded so vendored/PATH-installed binaries
  find kit profiles) and keep clean POSIX-shell fallbacks for shell-only
  repos. New flags on the wrappers: `--tags`, `--multi-module`,
  `--severity-config`, `--rule-severity <rule>=<level>` (repeatable),
  `--fail-on-advisory`, `--format <text|json|markdown>`, `--kit-root`,
  `--kit-engine-bin`. `--allow-parallel-runners` is passed to
  `golangci-lint` unless `KIT_ALLOW_PARALLEL_RUNNERS=0` (which is also
  forwarded to the engine as `--allow-parallel-runners=false`).
- **Three-tier independent severity model**: `blocking` (fails the gate),
  `advisory` (exit 0 + warning; exit 1 with `--fail-on-advisory`), `audit`
  (tracked in summaries, never blocks), `off` (skipped). Configurable per
  rule via `archcheck.yaml` `severity:`, `--rule-severity`, or a
  `--severity-config` YAML file.
- **`archcheck.yaml` options** (backward compatible): top-level
  `exclude_tests`; per-analyzer `severity` and `ignore_tests`; `ctorbypass`
  `allow_in_paths` / `allow_in_funcs`; `crossconv`
  `allow_target_packages`; boundary path `**/internal/infrastructure/**`
  style globs.
- **Gate-integrity v0.2.0 rules** (both engine and shell fallback):
  `EXEMPTION-WIDEN` for widened exemptions (`ignore-package-globs`,
  `exclude-rules`, `check-blank: false`, `exclude_tests: true`,
  `ignore_tests: true`, `allow_in_paths`, `allow_in_funcs`,
  `allow_target_packages`), `SEVERITY-DOWNGRADE` for `severity: advisory|
  audit|off`, `GITIGNORE-HIDDEN` when a gate file matches `.gitignore` (the
  full gate-file set, in both the engine core and the shell fallback), and
  `Makefile.kit` / `kit-severity.y(a)ml` / `.gitlab-ci*.y(a)ml` as gate files.
- **`preview-adopt.sh` .gitignore preflight**: warns when the target repo's
  `.gitignore` would hide adopted files (`WARNING: .gitignore ignores ...`)
  so gate files are never silently uncommitted.
- **`Makefile.kit`**: no longer sets `SHELL` (including it never clobbers a
  repo's `SHELL := /bin/bash`); canonical `kit-test` / `kit-test-race`
  targets with `test:`/`test-race:` aliases that add `kit-test` as an extra
  prerequisite when the repo already defines `test:` (skip entirely with
  `KIT_NO_TEST_ALIAS := 1`); `KIT_GO_TAGS` propagated to every tool;
  `KIT_ARCHCHECK_MIN_SEVERITY` (default `audit`) passed to the standalone
  `archcheck` fallback.
- **Kit Makefile / verify-all**: `make build-kit-engine`, `make
  test-kit-engine`, and `kit-engine` build+race-test steps in
  `tests/verify_all.sh` (fail-closed when `kit/` is missing).

### Changed

- `docs/` document the severity model, engine delegation, tags, and
  multi-module behavior; `ci/gitlab/README.md` adds a corporate CI adapter
  boundary note (keep org-specific runner tags/images/includes in a separate
  adapter, not in this standalone kit).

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
