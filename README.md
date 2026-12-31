# Go Engineering Kit

[![CI](https://img.shields.io/github/actions/workflow/status/trems/go-engineering-kit/ci.yml?branch=main&label=CI)](https://github.com/trems/go-engineering-kit/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/trems/go-engineering-kit?label=release)](https://github.com/trems/go-engineering-kit/releases/latest)
[![License](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)

A standalone toolkit for keeping Go services structurally sound while humans
and coding agents edit them together. It gives a repository three things:

1. **A machine-enforced floor** — golangci-lint v2 profiles plus built-in
   `go/analysis` analyzers (`gek archcheck`) for domain-modeling and layer
   rules that standard linters cannot express.
2. **A single CLI (`gek`)** — single self-contained binary embedding profiles,
   templates, and `archcheck` analyzers; non-destructive setup (`init`),
   diagnostics (`doctor`), template printing (`template`), and one command
   interface (`check --fast` → `verify`) usable by any coding agent or CI
   without a kit checkout or shell wrappers.
3. **A brownfield path** — incremental changed-code enforcement (`gek diff`)
   with integrated gate-integrity review (fail the MR with `--fail-on-gate`,
   or run the separate `gek gate-integrity --strict` CI job); `gek diff`
   itself fails closed when the base revision is missing. No cleanup
   sprint or custom baseline format.

No daemon, no runtime dependency, no vendor lock-in. Everything is committed
plain files and standard Go tooling. Verified with Go 1.27.4 and
golangci-lint 2.16.0 (v2 schema).

**Release status.** `go-engineering-kit` is distributed through the standard Go
toolchain (`go install` or Go 1.24+ `go get -tool` / `go tool gek`) from a
single root Go module (`github.com/trems/go-engineering-kit`) that bundles the
`gek` CLI, embedded profiles/templates, and built-in `gek archcheck` analyzers.
Tags remain manual maintainer actions (see [Releasing and Rollback](docs/releasing.md)).
Maintainer CI for this kit repository itself is
`.github/workflows/ci.yml` (see GitHub Actions runs for actual status) —
distinct from the consumer workflow example
[`ci/github/go-quality.yml`](ci/github/go-quality.yml).

**Try it first.** Run the [scratch-repo walkthrough](docs/brownfield.md#6-walkthrough-brownfield-legacy)
using only `gek` to see an existing lint issue pass and a newly introduced one
fail.

## Install `gek`

`gek` is a single self-contained Go binary (embedding profiles, templates, and
`gek archcheck`). No separate `archcheck` binary or manual tarball download is
required.

### Option 1: Pin per repository with Go 1.24+ `go tool` (recommended)

Pin `gek` directly in your repository's `go.mod`:

```sh
go get -tool github.com/trems/go-engineering-kit/kit/cmd/gek@83a95ba81a35209a0d26eb8896b7c986350a3706
go tool gek version
go tool gek doctor
```

To keep tool dependencies out of your application's main `go.mod`, pin them in a
separate `tools.mod` file and pass `-modfile=tools.mod`:

```sh
go mod init -modfile=tools.mod example.com/myrepo/tools
go get -modfile=tools.mod -tool github.com/trems/go-engineering-kit/kit/cmd/gek@83a95ba81a35209a0d26eb8896b7c986350a3706
go tool -modfile=tools.mod gek verify
```

### Option 2: Install globally with `go install`

```sh
go install github.com/trems/go-engineering-kit/kit/cmd/gek@83a95ba81a35209a0d26eb8896b7c986350a3706
gek version
```

> **Temporary version pin.** These snippets install a verified, immutable
> post-#11 commit (`83a95ba81a35209a0d26eb8896b7c986350a3706`, resolved Go
> pseudo-version `v0.6.1-0.20261229111318-83a95ba81a35`) instead of `@latest`.
> This is deliberate: the published tag `v0.6.0` (what `@latest` currently
> resolves to) predates the single-binary embedded `archcheck` (#11) and would
> require a standalone `archcheck` binary. Once a post-#11 release tag is cut,
> updating this pin to that tag is a separate, explicit step.

`gek version` reads Go's embedded `runtime/debug.ReadBuildInfo()` automatically,
so `go install ...@vX.Y.Z` and `go tool gek` report the real module version and
VCS commit without custom `-ldflags`.

### Option 3: Build from source

```sh
go build -o bin/gek ./kit/cmd/gek

# Offline variant (requires a warm module cache after `go mod download`):
CGO_ENABLED=0 GOPROXY=off go build -o bin/gek ./kit/cmd/gek
```

Place `gek` on `PATH` (or invoke `go tool gek`). Stock CI runners (e.g.
`ubuntu-latest`, `golang:1.27.4-bookworm`) install pinned `gek` and
`golangci-lint` via `go install` or `go tool`. Race tests (`gek test-race` and
`gek verify`) may require `CGO_ENABLED=1` and a C compiler depending on
platform and packages (e.g. on Linux with `CGO_ENABLED=0` it fails with
`requires cgo`, while Go 1.27.4 `darwin/arm64` runs `-race` even with
`CGO_ENABLED=0`); when unavailable, `gek` fails closed with exit `2` instead of
passing silently. `gek verify` reports `go-test` and `go-test-race` separately.

## Quick Start — Greenfield

Run from anywhere once `gek` is on `PATH` (no kit source checkout needed):

```sh
# Preview (dry run; never overwrites existing files)
gek init --target /path/to/your-repo --profile standard

# Apply after reviewing the plan (preflights symlink ancestors atomically)
gek init --target /path/to/your-repo --profile standard --apply
```

With `--apply`, `gek init` writes `.golangci.yml`, `Makefile.kit`, and
`AGENTS.md` from embedded assets (only `strict` adds `archcheck.yaml`; with
`--discover`, strict instead proposes a tailored, commented `archcheck.yaml`
per discovered Go module — a reviewable heuristic, never a proof of
architecture). It
never writes shell scripts or placeholder Go code, and it never overwrites
existing files (conflicts are staged as `*.kit-new`). For optional starter
files, print them verbatim from the consuming project root under `set -C`
(noclobber) so existing customized files are never overwritten:

```sh
gek template --list
(
  set -C
  mkdir -p docs
  gek template project-specific-rules.md > docs/project-specific-rules.md
  gek template arch_dep_test.go.tmpl > arch_dep_test.go
)
```

Update the module path and layer table in `arch_dep_test.go`, add
`include Makefile.kit` to your `Makefile`, and run:

```sh
gek doctor
make check-fast   # gek check --fast
make verify       # gek verify
```

### Optional: review, design, and modularity skills for coding agents

`gek` embeds three agent-agnostic skill files — plain Markdown, fully offline,
no plugin or agent-specific manifest:

- [`templates/skills/gek-review/SKILL.md`](templates/skills/gek-review/SKILL.md)
  — Go Modularity & Anti-Gaming Review (Balanced Coupling review lens,
  deterministic gek checks, the 12 anti-gaming families).
- [`templates/skills/gek-design/SKILL.md`](templates/skills/gek-design/SKILL.md)
  — Go Module & Boundary Design (owners, change vectors, contracts,
  archcheck draft, contract tests).
- [`templates/skills/gek-modularity/SKILL.md`](templates/skills/gek-modularity/SKILL.md)
  — Go Snapshot Modularity Review (offline review of an existing package,
  subsystem, or repo without a base revision: actual responsibilities,
  cross-boundary knowledge, change cost, counterevidence, prioritized repairs).

Print them for manual copying anywhere:

```sh
gek template --list
gek template skills/gek-review/SKILL.md
gek template skills/gek-design/SKILL.md
gek template skills/gek-modularity/SKILL.md
```

Or install them with `gek init` (off by default; dry-run unless `--apply`):

```sh
gek init --profile <minimal|standard|strict> --skills [--apply]
```

This writes `.agents/skills/gek-review/SKILL.md`,
`.agents/skills/gek-design/SKILL.md`, and
`.agents/skills/gek-modularity/SKILL.md` from embedded assets (existing files
are never overwritten; conflicts stage as `*.kit-new`). Skills are guidance for
agents and reviewers only: they never replace `gek` gate exit codes or the
enforced checks.

For a Go module nested inside a non-Go (e.g. Python/JS) repository, run
`gek init --target <subdir> --profile standard --apply` (writes only inside
`<subdir>`, leaves the parent untouched) and pass `--dir <subdir>` to
`gek doctor`/`check`/`verify`/`diff`. Full steps:
[Adoption](docs/adoption.md).

## Quick Start — Brownfield Microservice

From an [adopted repository](docs/adoption.md), substitute your target branch
for `origin/main`. Fetch its history first.

```sh
gek audit --report-only
gek diff --base origin/main
gek test-race
gek gate-integrity --base origin/main
```

`gek diff` runs changed-line lint, changed-line `archcheck` (when configured),
and the integrated gate-integrity check in one invocation (emitting a single
valid JSON document with `--format json`, including on gate-only changes).
[GitLab](ci/gitlab/.gitlab-ci.yml) defaults to incremental MR checks and
race tests, with a report-only audit on the default branch. The
[GitHub example](ci/github/go-quality.yml) runs full checks on PRs too.
Both CI examples are starting points, not drop-in pipelines: the GitLab
example is syntax-validated only and has **not** been executed on live GitLab
runners — adapt them before requiring them on a legacy project. As evidence
the model works end to end, a private adopter repository runs
live hosted consumer CI on GitHub Actions with `gek 0.5.0` (details private). Distinct from
those consumer examples, `.github/workflows/ci.yml`
is the maintainer CI for this kit repository itself (see GitHub Actions runs
for actual status; it never tags or publishes
releases). See [Brownfield Adoption](docs/brownfield.md).

## Profiles

Pick the smallest profile that catches your real risks; all are golangci-lint v2
configs embedded in `gek` and can be merged into an existing `.golangci.yml`.

| Profile | Use when | Character |
|---|---|---|
| [`minimal`](profiles/minimal/.golangci.yml) | adopting the kit, agent loops, legacy services | standard linter set + `errorlint` + `nolintlint`; low noise |
| [`standard`](profiles/standard/.golangci.yml) | default for active Go services and microservices | minimal + exhaustiveness, resource/context lifetime, import boundaries, test hygiene |
| [`strict`](profiles/strict/.golangci.yml) + [`archcheck.yaml`](profiles/strict/archcheck.yaml) | invariant-critical packages and mature repos | standard + serialization tags, forbidigo, globals, `noctx`, `nilnil`, `revive`; explicit architecture boundaries |

Details and trade-offs: [`profiles/README.md`](profiles/README.md) and the
[Rule Catalog](docs/rule-catalog.md).

## Command Interface

`gek` (wrapped thinly by [`templates/Makefile.kit`](templates/Makefile.kit))
exposes:

| Command | Scope |
|---|---|
| `init` | preview or apply embedded configs (`.golangci.yml`, `Makefile.kit`, `AGENTS.md`, plus `archcheck.yaml` for `strict`; `--skills` adds `.agents/skills/gek-{review,design,modularity}/SKILL.md`, off by default; `--discover` (strict only) proposes a tailored, commented `archcheck.yaml` per discovered module — a reviewable heuristic, dry-run default) |
| `doctor` | diagnose effective configs (`--profile` is shown as the fallback profile label when a local `.golangci.yml` overrides it), verify them (`golangci-lint config verify` + strict archcheck parse; failures are problems, exit 1), warn about risky settings (`std-error-handling` preset, `issues.uniq-by-line: true`) and toolchain drift (exit stays 0; exit 2 = invalid input), tool versions, modules, `go.work`/orphan coverage, tags, and CGO race note |
| `template` | print a verbatim embedded template or profile config to stdout (`--list` or `<name>`; includes the agent skills `skills/gek-review/SKILL.md`, `skills/gek-design/SKILL.md`, and `skills/gek-modularity/SKILL.md`) |
| `check` (`--fast`) | `gofmt` on module-owned files + `go vet` + configured lint profile (+ `go test` unless `--fast`) |
| `check-architecture` | configured `archcheck` rules + package dependency tests |
| `archcheck` | run the built-in `go/analysis` architecture analyzers directly (`-config`, `-min-severity`, `-json`, `-version`, `./...`) |
| `diff` | incremental changed-line check + integrated gate-integrity check against `--base`; fails closed if base is missing |
| `review-pack` | one-collection reviewer evidence bundle (`--base` required for a meaningful pack, `--format markdown\|json`): typed diff report, changed-file manifest, architecture contracts, review checklist; pack exits 0 with `source_exit_code` as evidence, exit 2 on fatal setup |
| `gate-integrity` | detect enforcement-file edits and newly added suppressions/markers/exclusions |
| `audit` | read-only full-codebase scan with counts (`--report-only` optional) |
| `modules` | list discovered Go module directories (`--check-coverage` fails on gaps) |
| `test` / `test-race` | `go test ./...` / `go test -race ./...` across active modules |
| `mutate` | opt-in incremental mutation testing via pinned Gremlins v0.10.2 — survivors are evidence to inspect, not proof of a defect; never part of `verify` (see [mutation testing](docs/mutation-testing.md)) |
| `verify` | `check` + `check-architecture` + `test-race` (reports `go-test` and `go-test-race` separately) — pre-MR gate |
| `compare` | compare two complete `audit` JSON reports (`--baseline`, `--current`): new/fixed/existing findings with comparability evidence; never fabricates counts when reports are not comparable |
| `version` | print version, commit, build date, Go runtime, and supported toolchain versions (`--format text|json`) |
| `upgrade` | preview or stage embedded config updates for one profile (offline, dry-run default, never overwrites local edits) |
| `explain` | offline explanations for `ARCH001`–`ARCH005`, all gate-integrity tags, and every profile linter: trigger, reason, bad/good example, fix, caveat (`--list` supported, `--list --category all\|archcheck\|gate\|linter` for category listings) |

Use `--tags` or `KIT_GO_TAGS` for build tags. Config resolution order:
explicit `--config` → local `.golangci.yml`/`.yaml` → explicit
`--kit-root/profiles/...` → embedded default. `archcheck` runs via the built-in
`gek archcheck` subcommand by default (`--archcheck-bin` remains an explicit
override). `gek` never trusts implicit CWD `profiles/` or `bin/archcheck`.

### Project defaults (`gek.yaml`)

Commands that run tools (`diff`, `check`, `verify`, `audit`,
`check-architecture`, `test`, `test-race`, `doctor`) read optional project
defaults from a `gek.yaml` or `.gek.yaml` file:

```yaml
version: 1
profile: strict          # minimal | standard | strict
tags: []                 # build tags; [] also suppresses KIT_GO_TAGS / GOFLAGS -tags
multi_module: off        # auto | on | off
severity_config: sev.yaml # resolved relative to the config file's directory
fail_on_advisory: true
fail_on_gate: true
clean_packages:          # touched-file ratchet for gek diff (config-dir-relative)
  - internal/domain/**
```

Discovery starts at `--dir` and walks ancestors to the Git worktree root
(outside Git: to the nearest `go.mod`, else `--dir` only); the nearest file
wins with no merge or inheritance. Having both `gek.yaml` and `.gek.yaml` in
one directory is an error, as is any invalid file — gek fails closed with
exit 2 before running tools. `--gek-config <file>` (resolved CWD-relative)
bypasses discovery.

Precedence per field: explicit CLI flag (including an explicit empty value
like `--tags=""`) → project config key → environment (`KIT_GO_TAGS`,
`GOFLAGS -tags`) → built-in default. Every value's provenance is visible in
`gek doctor` (`project_config` with per-field effective values and sources).
A missing non-empty project `severity_config` fails `Resolve` itself, so even
`check` (which ignores the severity layer) exits 2 until the file exists.

| Key | Applies to |
|---|---|
| `profile` | `diff`, `check`, `verify`, `audit`, `doctor` |
| `tags`, `multi_module` | all tool commands (never `archcheck`) |
| `severity_config`, `fail_on_advisory` | `diff`, `verify`, `audit`, `check-architecture` (doctor reports them, unenforced) |
| `fail_on_gate` | `diff` (exit code); `audit` (digest only, never the exit code) |
| `clean_packages` | `diff` (touched-file ratchet); `audit` (digest only); `doctor` (report-only) |

Not every command applies every key: `check` ignores the severity and gate
policies in its exit decision; `verify` has no `--fail-on-gate` flag and does
not apply the project `fail_on_gate`; `diff` is the only command that fails on
gate findings from project config; `test`/`test-race` apply only `tags` and
`multi_module`. `audit` records the raw-file SHA-256 under `config_digests
["project:gek"]`, and `gek compare` treats a changed project config as a
comparability break. Gate-integrity protects both file names like any other
enforcement config.

`clean_packages` (list of path globs) turns `gek diff` into a touched-file
ratchet for the listed directories: files under a matching pattern are checked
whole-file (unchanged siblings in the same package are NOT re-reported), so a
package you have fully cleaned stays clean as long as any file in it is
touched. It is not full-package enforcement — untouched matching packages
stay outside the gate (use `gek audit` / `gek verify` for full enforcement). Patterns are relative to
the config file's directory (in a monorepo, paths need the module prefix) and
are validated strictly; see the
[Rule Catalog](docs/rule-catalog.md#project-defaults-gekyaml--gekyaml).

### Design review telemetry

```sh
gek audit --explain-metrics
gek audit --design-metrics --report-only
gek diff --base origin/main --design-metrics --format markdown
```

Review Radar highlights shallow APIs, wide interfaces, high fan-out, and long
functions, plus the M8 audit-only signals: logical layer dependency cycles
(`layer-cycle`), temporal co-change coupling (`temporal-coupling`),
suppression inventory/delta (`suppression-inventory`, `new-suppressions`),
exported API growth (`exported-api-growth`), and direct `go.mod` dependency
drift (`dependency-drift`). `gek diff --design-metrics` compares touched
packages with the merge-base, skips packages with zero selected files on both
sides, and tracks both baseline and working-tree ownership when `go.mod`
boundaries change.
[Metrics](docs/rule-catalog.md#informational-design-telemetry---design-metrics---explain-metrics)
are strictly informational and never affect exit codes. Ordinary blocking
findings still fail the incremental check.

### Review packs for agents

```sh
gek review-pack --base origin/main                    # Markdown pack to stdout
gek review-pack --base origin/main --format json      # schema_version 1 JSON pack
```

`gek review-pack` assembles one deterministic reviewer evidence bundle from a
single diff collection (lint + archcheck on changed lines, gate integrity, and
the design-metrics delta — exactly what `gek diff --design-metrics` collects,
never run twice). The pack embeds the typed diff `report`, the changed-file
manifest (status, old path, binary flag; scope follows the active modules,
with a missing `archcheck.yaml` recorded as `not_configured`), the effective
architecture contracts per module, and a small evidence-triggered review
checklist (`gate-changes`, `suppressions`, `api-impact`, `boundary-flow`).

Exit semantics: the pack itself exits `0` whenever it is produced — even when
the source gate found blocking findings — and carries the source result as
`source_exit_code` (`0`/`1`) plus severity counts so a passing pack is never
mistaken for a passing gate. Fatal setup problems (invalid flags, unresolved
base, invalid `archcheck.yaml`, tool errors, cancellation) exit `2` with no
pack. Optional design metrics that fail keep `complete: false` with explicit
`unavailable` entries; the absent `#17` impact radius is reported as
`not_available`, never inferred from fan-in. Untrusted repository strings
(paths, messages, config text) are escaped in the Markdown pack so they can
never spoof section headers, fences, or status lines; JSON stays plain data.

### Report formats and cross-revision comparison

`gek diff`, `audit`, `check`, `verify`, and `check-architecture` accept
`--format text|json|markdown|gitlab|sarif|summary|agent` (gate exit codes are
identical across all formats):

```sh
gek diff --base origin/main --format gitlab > gl-code-quality.json   # GitLab Code Quality
gek audit --format sarif > gek.sarif                                 # GitHub SARIF 2.1.0
gek verify --format summary > review-summary.md                      # concise Markdown review summary
```

`--format agent` is a compact plain-text report aimed at coding agents: a
`STATUS` header with counts, an anti-gaming rule line, run errors, an
`EXCEPTIONS & SUPPRESSIONS` block (gate findings and positive suppression
deltas), ordered findings, and one deduplicated `HINTS` line per fired rule
(derived from the `gek explain` catalog fix text for every known ID —
`ARCH001`–`ARCH005`, gate tags, and linters).

`gek compare` diffs two complete audit JSON reports taken at different
revisions (e.g. before and after a refactor branch):

```sh
gek audit --format json > before.json        # on the baseline revision
# ... make changes ...
gek audit --format json > after.json
gek compare --baseline before.json --current after.json [--rename old/path=new/path]
```

Details on formats, comparability evidence, and the honest limitations of
offline replay: [Rule Catalog](docs/rule-catalog.md#report-formats---format-and-cross-revision-comparison-gek-compare)
and [Brownfield Adoption](docs/brownfield.md#7-pilot-replay-and-its-limitations).

## Version, Upgrades, and Rollback

### Version and supported toolchain

```sh
gek version [--format text|json]   # version, commit, build date, Go runtime, support matrix
gek archcheck -version             # standalone single argument only
```

`gek version` reports link-time `-ldflags -X` stamps when set and otherwise
falls back to `runtime/debug.ReadBuildInfo()` (populated automatically by
`go install ...@vX.Y.Z` and `go tool gek`), plus the supported toolchain the
release is verified against: Go 1.27.4, golangci-lint 2.16.0, and the built-in
`archcheck` version matching `gek`. `gek archcheck -version` accepts only a
standalone single argument; mixed arguments fall through to normal analysis and
fail closed on invalid usage.

### Upgrading adoption files (`gek upgrade`)

```sh
gek upgrade --profile <minimal|standard|strict> [--target <dir>] [--dry-run] [--apply] [--format text|json]
```

Offline only (embedded assets, no network updater). Reuses the `gek init`
planner: atomic symlink-ancestor preflight, `.gitignore` warnings,
alternate-config shadowing, `O_EXCL` writes. The default and `--dry-run` print
accurate `git diff --no-index` unified diffs (each diff bounded at 64 KiB) and
write nothing; `--dry-run --apply` fails closed (exit `2`). `--apply` computes
every diff first (zero writes on a diff error), stages conflicts as
`*.kit-new`, never overwrites existing local edits or edited `*.kit-new`
(exit `1` when preserved), and on a completed run prints an exact rollback
hint listing only the paths newly created or written by that run.

### Upgrading and rolling back `gek`

Switch versions with standard Go module pinning:

```sh
# With Go 1.24+ go tool:
go get -tool github.com/trems/go-engineering-kit/kit/cmd/gek@vX.Y.Z

# With go install:
go install github.com/trems/go-engineering-kit/kit/cmd/gek@vX.Y.Z
```

To roll back, pin the previous version tag (`go get -tool ...@v<prev>` or
`go install ...@v<prev>`). Maintainer release flow and config rollback notes:
[Releasing and Rollback](docs/releasing.md).

## `archcheck` Rules

Built into `gek` as `gek archcheck` (package `archcheck/` inside the single
root Go module). Diagnostics start with a stable rule ID and include
remediation.

| Rule | Name | Enforces |
|---|---|---|
| `[ARCH001]` | `ctorbypass` | No `pkg.T{...}` / `&pkg.T{...}` / `new(pkg.T)` outside the declaring package when `NewT`/`ParseT` constructors exist |
| `[ARCH002]` | `crossconv` | No conversions between protected named types and raw/basic/other named types outside the declaring package (`allow_to_basic` brownfield mode available) |
| `[ARCH003]` | `domainfields` | Exported fields on constructor-backed domain structs require an explicit `// archcheck:dto <reason>` marker |
| `[ARCH004]` | `domainboundary` | Configurable import boundaries (exact/prefix/`*`/`**` globs) with `allow_imports` and reasons |
| `[ARCH005]` | `passthrough` (experimental) | Flags simple forwarding wrappers. Disabled by default, audit severity when enabled unless overridden. |

Config schema and starter: [`templates/archcheck.yaml`](templates/archcheck.yaml).
Exit codes: `0` clean, `1` config/load/analysis error (including top-level
`-config`/`-min-severity` validation errors), `2` multichecker flag parse
error (for example an unknown flag), `3` findings in text mode (with `-json`,
findings are reported with exit
`0`; that is the mode `gek` parses).
`gek explain --list` / `gek explain <RULE_ID>` prints the offline rationale,
examples, fix, and valid-exception caveat of each rule (archcheck rules, gate
integrity tags, and profile linters; see the
[Rule Catalog](docs/rule-catalog.md)).

## Repository Layout

```
README.md, ROADMAP.md, AGENTS.md, CHANGELOG.md
go.mod, go.sum        single root module (github.com/trems/go-engineering-kit;
                      golang.org/x/tools and gopkg.in/yaml.v3 only)
assets.go             single-source //go:embed all:profiles all:templates
docs/                 philosophy, architecture, adoption, brownfield,
                      agent-workflow, rule-catalog, troubleshooting, research,
                      releasing
.github/workflows/    ci.yml — maintainer CI (distinct from consumer ci/github/)
kit/cmd/gek/          single gek CLI entry point -> bin/gek
kit/internal/         adopt, cli, diff, doctor, explain, gate, metrics, modules,
                      report, runner, severity, upgrade, version
archcheck/            built-in go/analysis analyzers (ARCH001..ARCH005; gek archcheck)
profiles/             minimal, standard, strict golangci-lint v2 profiles
templates/            AGENTS.md, project-specific-rules.md, archcheck.yaml,
                      Makefile.kit, arch_dep_test.go.tmpl
ci/                   GitLab pipeline example (+ setup notes), GitHub Actions
examples/             modeling/ good patterns, antipatterns/ (build-tagged)
fixtures/             small-cli, layered-service, brownfield-legacy,
                      nonstandard-layout
tests/                verification suites
Makefile              kit development/test entry points
```

## Documentation

- [Philosophy](docs/philosophy.md) — 10 principles, anti-ceremony stance,
  avoiding architectural degradation under multi-agent iteration.
- [Architecture](docs/architecture.md) — Go domain modeling across 17 topics,
  good/bad snippets, sealed interfaces, and "When Primitives Win".
- [Adoption and Distribution](docs/adoption.md) — greenfield workflow and
  evaluation of four distribution strategies.
- [Brownfield Adoption](docs/brownfield.md) — incremental rollout, changed-line
  filtering, git edge cases, shallow clones, multi-module.
- [Agent Workflow](docs/agent-workflow.md) — cross-agent cadence, 12 anti-gaming
  patterns, gate integrity, independent review checklist.
- [Rule Catalog](docs/rule-catalog.md) — every linter and rule, remediation,
  retained/modified/rejected rules from research.
- [Troubleshooting](docs/troubleshooting.md) — golangci-lint v2 pitfalls,
  merge-base failures, marker rules, suppressions, multi-module invocation.
- [Performance Benchmarks](docs/performance.md) — opt-in synthetic overhead
  benchmarks for diff/audit/--design-metrics, methodology and caveats.
- [Research](docs/research.md) — empirical findings, corrections and caveats,
  verified vs unverified behavior.
- [`examples/README.md`](examples/README.md) — runnable good and bad patterns.
- [Releasing and Rollback](docs/releasing.md) — maintainer CI vs consumer CI,
  manual tagging and GitHub Release publishing, pre-/post-tag smoke checks,
  and install/upgrade/rollback.
- [Roadmap](ROADMAP.md) — concise pointer to GitHub Milestones and Issues.
- [`AGENTS.md`](AGENTS.md) — rules for maintaining this kit itself (not the
  consuming-repo template; that is [`templates/AGENTS.md`](templates/AGENTS.md)).
- [`ci/gitlab/README.md`](ci/gitlab/README.md) — runner image, caching, shallow
  clone and CODEOWNERS setup notes.

## License

Licensed under [Apache-2.0](LICENSE); see [NOTICE](NOTICE) for attribution
details. To contribute, read [CONTRIBUTING.md](CONTRIBUTING.md); report
security issues privately per [SECURITY.md](SECURITY.md); community
interactions follow [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md).
