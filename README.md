# Go Engineering Kit

A standalone toolkit for keeping Go services structurally sound while humans
and coding agents edit them together. It gives a repository three things:

1. **A machine-enforced floor** — golangci-lint v2 profiles plus a small
   `go/analysis` binary (`archcheck`) for domain-modeling and layer rules that
   standard linters cannot express.
2. **A cross-agent workflow** — a short `AGENTS.md` template and one shell
   command interface (`check-fast` → `verify`) usable by any coding agent or CI.
3. **A brownfield path** — incremental changed-code enforcement that fails
   closed, without a cleanup sprint or a custom baseline format.

No daemon, no runtime dependency, no vendor lock-in. Everything is committed
plain files and standard Go tooling. Verified with Go 1.27.4 and
golangci-lint 2.16.0 (v2 schema).

**Release status.** [v0.2.0](CHANGELOG.md) includes the Go engine and
ARCH001–004. Current master also includes experimental ARCH005 and design
metrics. Before the first pilot, the [roadmap](ROADMAP.md) proposes replacing
`kit-engine` and the shell entry points with `gek`. The commands below apply
to the current checkout and may change before adoption.

**Try it first.** Run the [scratch-repo walkthrough](docs/brownfield.md#6-walkthrough-brownfield-legacy)
to see an existing lint issue pass and a newly introduced one fail.

## Quick Start — Greenfield

```sh
# Preview (dry run; never overwrites existing files)
scripts/preview-adopt.sh --target /path/to/your-repo --profile standard

# Apply after reviewing the plan and checking that scripts/ is not a symlink
scripts/preview-adopt.sh --target /path/to/your-repo --profile standard --apply
```

With `--apply`, the script copies `.golangci.yml`, `Makefile.kit`, `AGENTS.md`
and three gate scripts. Only `strict` adds `archcheck.yaml` and requires an
[archcheck build](docs/adoption.md). Then in
your repo, copy and fill
[`project-specific-rules.md`](templates/project-specific-rules.md) to
`docs/project-specific-rules.md`, copy
[`arch_dep_test.go.tmpl`](templates/arch_dep_test.go.tmpl) to
`arch_dep_test.go` (update module path/layers), and add `include Makefile.kit`
to your `Makefile`:

```sh
make check-fast
make verify
```

Or copy manually:
[`templates/AGENTS.md`](templates/AGENTS.md),
[`templates/project-specific-rules.md`](templates/project-specific-rules.md),
[`templates/archcheck.yaml`](templates/archcheck.yaml),
[`templates/Makefile.kit`](templates/Makefile.kit),
[`templates/arch_dep_test.go.tmpl`](templates/arch_dep_test.go.tmpl), and a
profile from [`profiles/`](profiles/). Full steps:
[Adoption](docs/adoption.md).

## Quick Start — Brownfield Microservice

From an [adopted repository](docs/adoption.md), substitute your target branch
for `origin/main`. Fetch its history first.

```sh
scripts/kit-check.sh audit --report-only
scripts/check-changes.sh --base origin/main
scripts/kit-check.sh test-race
scripts/check-gate-integrity.sh --base origin/main
```

[GitLab](ci/gitlab/.gitlab-ci.yml) defaults to incremental MR checks and
race tests, with a report-only audit on the default branch. The
[GitHub example](ci/github/go-quality.yml) runs full checks on PRs too.
Adapt it before requiring it on a legacy project. See
[Brownfield Adoption](docs/brownfield.md).

## Profiles

Pick the smallest profile that catches your real risks; all are golangci-lint v2
configs and can be merged into an existing `.golangci.yml`.

| Profile | Use when | Character |
|---|---|---|
| [`minimal`](profiles/minimal/.golangci.yml) | adopting the kit, agent loops, legacy services | standard linter set + `errorlint` + `nolintlint`; low noise |
| [`standard`](profiles/standard/.golangci.yml) | default for active Go services and microservices | minimal + exhaustiveness, resource/context lifetime, import boundaries, test hygiene |
| [`strict`](profiles/strict/.golangci.yml) + [`archcheck.yaml`](profiles/strict/archcheck.yaml) | invariant-critical packages and mature repos | standard + serialization tags, forbidigo, globals, `noctx`, `nilnil`, `revive`; explicit architecture boundaries |

Details and trade-offs: [`profiles/README.md`](profiles/README.md) and the
[Rule Catalog](docs/rule-catalog.md).

## Command Interface

[`scripts/kit-check.sh`](scripts/kit-check.sh) (or `make` via
[`templates/Makefile.kit`](templates/Makefile.kit)) exposes:

| Command | Scope |
|---|---|
| `check-fast` | `gofmt` + `go vet` + configured lint profile (same lint scope as `check`, minus tests) — every edit iteration |
| `check` | full configured lint profile + unit tests — before declaring done |
| `check-architecture` | configured `archcheck` rules + package dependency tests |
| `check-changes` | incremental check on changed/new code against a base rev/merge-base; fails closed if base is missing |
| `audit` | read-only full-codebase scan with counts (`--report-only` optional) |
| `test` / `test-race` | `go test ./...` / `go test -race ./...` |
| `verify` | `check` + `check-architecture` + `test-race` — pre-MR gate |

Use `--tags` or `KIT_GO_TAGS` for build tags. With `kit-engine`,
`check-changes`, `audit` and `check-architecture` support structured reports,
module discovery and rule overrides. See the [capability matrix](docs/adoption.md#execution-modes).

### Design review on master

Build `kit-engine` from master and put it on PATH or in the adopted repo's
`bin/`. From that repo, run the matching scripts from master.

```sh
scripts/kit-check.sh audit --explain-metrics
scripts/kit-check.sh audit --design-metrics --report-only
scripts/check-changes.sh --base origin/main --design-metrics --format markdown
```

Review Radar highlights shallow APIs, wide interfaces, high fan-out and long
functions. The last command compares touched packages with the merge-base.
[Metrics](docs/rule-catalog.md#informational-design-telemetry---design-metrics---explain-metrics)
are informational. Ordinary blocking findings still fail the incremental check.

Supporting scripts:
[`check-changes.sh`](scripts/check-changes.sh),
[`check-gate-integrity.sh`](scripts/check-gate-integrity.sh),
[`preview-adopt.sh`](scripts/preview-adopt.sh).

## `archcheck` Rules

Standalone Go module (`archcheck/`, own `go.mod`). Diagnostics start with a
stable rule ID and include remediation.

| Rule | Name | Enforces |
|---|---|---|
| `[ARCH001]` | `ctorbypass` | No `pkg.T{...}` / `&pkg.T{...}` / `new(pkg.T)` outside the declaring package when `NewT`/`ParseT` constructors exist |
| `[ARCH002]` | `crossconv` | No conversions between protected named types and raw/basic/other named types outside the declaring package (`allow_to_basic` brownfield mode available) |
| `[ARCH003]` | `domainfields` | Exported fields on constructor-backed domain structs require an explicit `// archcheck:dto <reason>` marker |
| `[ARCH004]` | `domainboundary` | Configurable import boundaries (exact/prefix/`*`/`**` globs) with `allow_imports` and reasons |
| `[ARCH005]` | `passthrough` (experimental, master) | Flags simple forwarding wrappers. Disabled by default, audit severity when enabled unless overridden. |

Config schema and starter: [`templates/archcheck.yaml`](templates/archcheck.yaml).
Exit codes: `0` clean, `1` config/load/analysis error, `3` findings.

## Repository Layout

```
README.md, AGENTS.md, CHANGELOG.md
docs/                 philosophy, architecture, adoption, brownfield,
                      agent-workflow, rule-catalog, troubleshooting, research
kit/                  kit-engine Go core (hunk diff, multi-module, tags,
                      severity, reporting) -> bin/kit-engine
archcheck/            standalone go/analysis module (ARCH001..ARCH005)
profiles/             minimal, standard, strict golangci-lint v2 profiles
templates/            AGENTS.md, project-specific-rules.md, archcheck.yaml,
                      Makefile.kit, arch_dep_test.go.tmpl
scripts/              thin wrappers: kit-check.sh, check-changes.sh,
                      check-gate-integrity.sh, preview-adopt.sh
ci/                   GitLab pipeline example (+ setup notes), GitHub Actions
examples/             modeling/ good patterns, antipatterns/ (build-tagged)
fixtures/             small-cli, layered-service, brownfield-legacy,
                      nonstandard-layout
tests/                verification scripts
Makefile              kit development/test entry points (build-kit-engine,
                      build-archcheck, verify-all)
```

## Documentation

- [Philosophy](docs/philosophy.md) — 10 principles, anti-ceremony stance,
  avoiding architectural degradation under multi-agent iteration.
- [Architecture](docs/architecture.md) — Go domain modeling across 17 topics,
  good/bad snippets, sealed interfaces, and "When Primitives Win".
- [Adoption and Distribution](docs/adoption.md) — greenfield workflow and
  evaluation of five distribution strategies.
- [Brownfield Adoption](docs/brownfield.md) — incremental rollout, changed-line
  filtering, git edge cases, shallow clones, multi-module.
- [Agent Workflow](docs/agent-workflow.md) — cross-agent cadence, 12 anti-gaming
  patterns, gate integrity, independent review checklist.
- [Rule Catalog](docs/rule-catalog.md) — every linter and rule, remediation,
  retained/modified/rejected rules from research.
- [Troubleshooting](docs/troubleshooting.md) — golangci-lint v2 pitfalls,
  merge-base failures, marker rules, suppressions, multi-module invocation.
- [Research](docs/research.md) — empirical findings, corrections and caveats,
  verified vs unverified behavior.
- [`examples/README.md`](examples/README.md) — runnable good and bad patterns.
- [`AGENTS.md`](AGENTS.md) — rules for maintaining this kit itself (not the
  consuming-repo template; that is [`templates/AGENTS.md`](templates/AGENTS.md)).
- [`ci/gitlab/README.md`](ci/gitlab/README.md) — runner image, caching, shallow
  clone and CODEOWNERS setup notes.
