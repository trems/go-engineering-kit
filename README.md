# go-engineering-kit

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

Since v0.2.0 the incremental core is a small Go binary (`kit/`, built to
`bin/kit-engine`): hunk-level `archcheck` diff filtering, multi-module
discovery, build-tag propagation, three-tier severities (`blocking`,
`advisory`, `audit`, `off`), and JSON/Markdown reports. The shell scripts in
`scripts/` delegate to it when present and fall back to plain POSIX shell
when it is not — shell-only repos keep working.

## Quick Start — Greenfield

```sh
# Preview (dry run; never overwrites existing files)
scripts/preview-adopt.sh --target /path/to/your-repo --profile standard

# Apply after reviewing the preview
scripts/preview-adopt.sh --target /path/to/your-repo --profile standard --apply
```

The preview creates `.golangci.yml`, `archcheck.yaml` (strict profile),
`Makefile.kit`, and `AGENTS.md` without overwriting existing files. Then in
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

Do not stop for a cleanup sprint. Measure, then gate only changed code:

```sh
# 1. Read-only audit of the legacy baseline (prints counts, does not fail)
scripts/kit-check.sh audit --report-only

# 2. During development / locally: check changed code against a base rev
scripts/check-changes.sh --base origin/main

# 3. Before opening an MR: verify + gate integrity
make verify
scripts/check-gate-integrity.sh --base origin/main
```

CI runs incremental checks against the MR merge-base, fails closed when the base
revision is unavailable (shallow clones), and runs full verification on the
default branch. See [Brownfield Adoption](docs/brownfield.md) and the
[GitLab pipeline example](ci/gitlab/.gitlab-ci.yml) /
[GitHub workflow example](ci/github/go-quality.yml).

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
| `check-architecture` | `archcheck` `[ARCH001]`–`[ARCH004]` + package dependency tests |
| `check-changes` | incremental check on changed/new code against a base rev/merge-base; fails closed if base is missing |
| `audit` | read-only full-codebase scan with counts (`--report-only` optional) |
| `test` / `test-race` | `go test ./...` / `go test -race ./...` |
| `verify` | `check` + `check-architecture` + `test-race` — pre-MR gate |

Common options across subcommands: `--tags <list>` (or `KIT_GO_TAGS`),
`--format <text|json|markdown>`, `--severity-config <file>`,
`--rule-severity <rule>=<level>` (repeatable: `blocking`/`advisory`/`audit`/
`off`), `--fail-on-advisory`, `--multi-module <auto|on|off>`, `--kit-root
<path>` (kit root for profiles/binaries), and `--kit-engine-bin <path>`. `check-changes`, `audit`, and
`check-architecture` delegate to `bin/kit-engine` when available (hunk-level
`archcheck` filtering, multi-module discovery, severity tiers, structured
reports) and fall back to the POSIX-shell implementations otherwise.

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

Config schema and starter: [`templates/archcheck.yaml`](templates/archcheck.yaml).
Exit codes: `0` clean, `1` config/load/analysis error, `3` findings.

## Repository Layout

```
README.md, AGENTS.md, CHANGELOG.md
docs/                 philosophy, architecture, adoption, brownfield,
                      agent-workflow, rule-catalog, troubleshooting, research
kit/                  kit-engine Go core (hunk diff, multi-module, tags,
                      severity, reporting) -> bin/kit-engine
archcheck/            standalone go/analysis module (ARCH001..ARCH004)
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
- [Brownfield Adoption](docs/brownfield.md) — incremental rollout, native
  `golangci-lint` diff filtering, git edge cases, shallow clones, multi-module.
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
