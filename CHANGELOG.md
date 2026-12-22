# Changelog

All notable changes to `go-engineering-kit` are documented here.
Format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/);
versions follow [Semantic Versioning](https://semver.org/).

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
