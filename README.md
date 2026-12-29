# Go Engineering Kit

[![CI](https://img.shields.io/github/actions/workflow/status/trems/go-engineering-kit/ci.yml?branch=main&label=CI)](https://github.com/trems/go-engineering-kit/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/trems/go-engineering-kit?label=release)](https://github.com/trems/go-engineering-kit/releases/latest)
[![License](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)

A standalone toolkit for keeping Go services structurally sound while humans
and coding agents edit them together. It gives a repository three things:

1. **A machine-enforced floor** — golangci-lint v2 profiles plus a small
   `go/analysis` binary (`archcheck`) for domain-modeling and layer rules that
   standard linters cannot express.
2. **A single CLI (`gek`)** — embedded profiles and templates, non-destructive
   setup (`init`), diagnostics (`doctor`), template printing (`template`), and
   one command interface (`check --fast` → `verify`) usable by any coding agent
   or CI without a kit checkout or shell wrappers.
3. **A brownfield path** — incremental changed-code enforcement (`gek diff`)
   with integrated gate-integrity review (fail the MR with `--fail-on-gate`,
   or run the separate `gek gate-integrity --strict` CI job); `gek diff`
   itself fails closed when the base revision is missing. No cleanup
   sprint or custom baseline format.

No daemon, no runtime dependency, no vendor lock-in. Everything is committed
plain files and standard Go tooling. Verified with Go 1.27.4 and
golangci-lint 2.16.0 (v2 schema).

**Release status.** [v0.5.1](https://github.com/trems/go-engineering-kit/releases/tag/v0.5.1)
(published 2026-12-27) is the latest release: a patch release with the
canonical Go module paths `github.com/trems/go-engineering-kit` and
`github.com/trems/go-engineering-kit/archcheck` (enabling `go install`),
Apache-2.0 license and governance files, and public documentation cleanup —
no functional CLI changes vs `v0.5.0`, which remains available with the
previous module path. It ships M6 (the `gek` CLI replacing `kit-engine` and
the shell wrappers), v0.4.0 (`gek version`, `gek upgrade`, `gek explain`,
reproducible release artifacts), and M7 (GitLab Code Quality / GitHub SARIF /
Markdown summary report formats and `gek compare`), plus checksummed release
archives for darwin/linux. It is verified by a real adopter pilot and live
hosted consumer CI (see [Releasing and Rollback](docs/releasing.md)).
Maintainer CI for this kit repository itself is
`.github/workflows/ci.yml` (see GitHub Actions runs for actual status) —
distinct from the consumer workflow example
[`ci/github/go-quality.yml`](ci/github/go-quality.yml).

**Try it first.** Run the [scratch-repo walkthrough](docs/brownfield.md#6-walkthrough-brownfield-legacy)
using only `gek` to see an existing lint issue pass and a newly introduced one
fail.

## Build `gek` (and optional `archcheck`)

`gek` embeds all canonical profiles and templates and builds cleanly without
CGO:

```sh
go build -o bin/gek ./kit/cmd/gek
# Optional: needed for archcheck rules / strict profile
(cd archcheck && go build -o ../bin/archcheck ./cmd/archcheck)

# Offline variant (requires a warm module cache, e.g. after `go mod download` for yaml.v3):
CGO_ENABLED=0 GOPROXY=off go build -o bin/gek ./kit/cmd/gek
```

Place `bin/gek` (and optionally `bin/archcheck` as a sibling next to `gek`) on
`PATH`. Stock CI runners (e.g. `ubuntu-latest`, `golang:1.27.4-bookworm`) do
not include `gek`, so CI examples expect a preinstalled binary, a GitHub
Release download, or an explicit out-of-tree `GEK_SRC_DIR`
build step (configured `archcheck.yaml` without `archcheck` fails closed with
exit `2`). Race tests (`gek test-race` and `gek verify`) may require
`CGO_ENABLED=1` and a C compiler depending on platform and packages (e.g. on
Linux with `CGO_ENABLED=0` it fails with `requires cgo`, while Go 1.27.4
`darwin/arm64` ran `-race` even with `CGO_ENABLED=0`); when unavailable, `gek`
fails closed with exit `2` instead of passing silently. `gek verify` reports
`go-test` and `go-test-race` separately.

## Install via go install

`v0.5.1` onward supports `go install` via the canonical module paths
(`v0.6.0` adds the M8 audit-only design telemetry signals; `v0.5.1` remains the
latest release with published checksummed GitHub Release archives):

```sh
go install github.com/trems/go-engineering-kit/kit/cmd/gek@v0.6.0
go install github.com/trems/go-engineering-kit/archcheck/cmd/archcheck@v0.6.0
```

`archcheck@v0.6.0` resolves via the nested module tag `archcheck/v0.6.0`.
Plain `go install` builds without `-ldflags -X`, so `gek version` reports the
default dev stamp (`0.4.0-dev`, `commit unknown`); use the GitHub Release
archives below if you need stamped release version metadata.

## Install from GitHub Release

Download the archive for your platform from the
[v0.5.1 release](https://github.com/trems/go-engineering-kit/releases/tag/v0.5.1),
verify its checksum, and install into a versioned directory:

```sh
BASE=https://github.com/trems/go-engineering-kit/releases/download/v0.5.1
mkdir -p dist && cd dist
curl -fsSLO "$BASE/SHA256SUMS"
curl -fsSLO "$BASE/go-engineering-kit_0.5.1_darwin_amd64.tar.gz"   # darwin/arm64, linux/amd64, linux/arm64 likewise
# SHA256SUMS lists all four archives; verify only the one you downloaded:
grep 'go-engineering-kit_0.5.1_darwin_amd64.tar.gz$' SHA256SUMS | shasum -a 256 -c -   # or sha256sum -c - on Linux

mkdir -p ~/opt/go-kit/v0.5.1
tar -xzf go-engineering-kit_0.5.1_darwin_amd64.tar.gz -C ~/opt/go-kit/v0.5.1 --strip-components=1
ln -sfn ~/opt/go-kit/v0.5.1 ~/opt/go-kit/current   # put ~/opt/go-kit/current on PATH
"$HOME/opt/go-kit/current/gek" version             # confirm version and commit
```

Roll back by pointing the `current` symlink back at the previous versioned
directory (`ln -sfn ~/opt/go-kit/<previous-version> ~/opt/go-kit/current`).
Every archive contains `gek`, `archcheck`, and `VERSION`. The `SHA256SUMS`
only proves consistency with itself; obtain it from the same release page as
the archives (see [Releasing and Rollback](docs/releasing.md) for the full
provenance caveats). Building from source or `go install` (above) remain
valid alternatives. `v0.5.1` is the first release with the canonical module
paths; `v0.5.0` remains available, built with the old module path
`go-engineering-kit` and installable only from its release archives or from
source.

## Quick Start — Greenfield

Run from anywhere once `gek` is on `PATH` (no kit source checkout needed):

```sh
# Preview (dry run; never overwrites existing files)
gek init --target /path/to/your-repo --profile standard

# Apply after reviewing the plan (preflights symlink ancestors atomically)
gek init --target /path/to/your-repo --profile standard --apply
```

With `--apply`, `gek init` writes `.golangci.yml`, `Makefile.kit`, and
`AGENTS.md` from embedded assets (only `strict` adds `archcheck.yaml`). It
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
| `init` | preview or apply embedded configs (`.golangci.yml`, `Makefile.kit`, `AGENTS.md`, plus `archcheck.yaml` for `strict`); dry-run default |
| `doctor` | diagnose effective configs (`--profile` is shown as the fallback profile label when a local `.golangci.yml` overrides it), tool versions, modules, `go.work`/orphan coverage, tags, and CGO race note |
| `template` | print a verbatim embedded template or profile config to stdout (`--list` or `<name>`) |
| `check` (`--fast`) | `gofmt` on module-owned files + `go vet` + configured lint profile (+ `go test` unless `--fast`) |
| `check-architecture` | configured `archcheck` rules + package dependency tests |
| `diff` | incremental changed-line check + integrated gate-integrity check against `--base`; fails closed if base is missing |
| `gate-integrity` | detect enforcement-file edits and newly added suppressions/markers/exclusions |
| `audit` | read-only full-codebase scan with counts (`--report-only` optional) |
| `modules` | list discovered Go module directories (`--check-coverage` fails on gaps) |
| `test` / `test-race` | `go test ./...` / `go test -race ./...` across active modules |
| `verify` | `check` + `check-architecture` + `test-race` (reports `go-test` and `go-test-race` separately) — pre-MR gate |
| `compare` | compare two complete `audit` JSON reports (`--baseline`, `--current`): new/fixed/existing findings with comparability evidence; never fabricates counts when reports are not comparable |
| `version` | print version, commit, build date, Go runtime, and supported toolchain versions (`--format text|json`) |
| `upgrade` | preview or stage embedded config updates for one profile (offline, dry-run default, never overwrites local edits) |
| `explain` | offline explanation of `ARCH001`–`ARCH005`: reason, bad/good example, fix, verified config keys (`--list` supported) |

Use `--tags` or `KIT_GO_TAGS` for build tags. Config resolution order:
explicit `--config` → local `.golangci.yml`/`.yaml` → explicit
`--kit-root/profiles/...` → embedded default. `archcheck` resolution: explicit
`--archcheck-bin` → explicit `--kit-root/bin/archcheck` → sibling next to `gek`
→ `PATH`. `gek` never trusts implicit CWD `profiles/` or `bin/archcheck`.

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

### Report formats and cross-revision comparison

`gek diff`, `audit`, `check`, `verify`, and `check-architecture` accept
`--format text|json|markdown|gitlab|sarif|summary` (gate exit codes are
identical across all formats):

```sh
gek diff --base origin/main --format gitlab > gl-code-quality.json   # GitLab Code Quality
gek audit --format sarif > gek.sarif                                 # GitHub SARIF 2.1.0
gek verify --format summary > review-summary.md                      # concise Markdown review summary
```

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

## Version, Upgrades, and Release Artifacts

### Version and supported toolchain

```sh
gek version [--format text|json]   # version, commit, build date, Go runtime, support matrix
archcheck -version                 # standalone single argument only
```

Source builds report commit `unknown` (metadata is injected at link time,
never derived from git at runtime) plus the supported toolchain the release is
verified against: Go 1.27.4, golangci-lint 2.16.0, and a companion `archcheck`
matching the `gek` version. `archcheck -version` accepts only a standalone
single argument; mixed arguments fall through to normal analysis and fail
closed on invalid usage.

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

### Reproducible release artifacts

The v0.5.1 release archives are published on the
[GitHub Release](https://github.com/trems/go-engineering-kit/releases/tag/v0.5.1).
They are built with the reproducible packager; tags and GitHub Releases remain
manual maintainer actions (full runbook:
[Releasing and Rollback](docs/releasing.md)):

```sh
make release-artifacts RELEASE_VERSION=0.5.1 RELEASE_COMMIT=<sha> RELEASE_OUT=dist
# equivalent: go run ./kit/cmd/release --version 0.5.1 --commit <sha> --out dist --verify
```

Builds `darwin/amd64`, `darwin/arm64`, `linux/amd64`, `linux/arm64` archives
(each containing `gek`, `archcheck`, and `VERSION`) plus `SHA256SUMS`. Builds
are byte-identical across repeated runs and source directories **on the same
host OS/arch compiler** (`-trimpath -buildvcs=false -ldflags "-s -w
-buildid="`, `CGO_ENABLED=0`, `GOTOOLCHAIN=local`); the v0.5.0 release
archives were built on a `darwin/arm64` Go 1.27.4 host, and cross-host
rebuilds (e.g. a Linux host compiler vs the macOS one) may differ
byte-for-byte — verify published downloads against the published
`SHA256SUMS`, not a locally rebuilt one from a different host.

### Install, verify, and roll back

The published [v0.5.1 assets](https://github.com/trems/go-engineering-kit/releases/tag/v0.5.1)
verify and install exactly like local candidates:

```sh
(cd dist && shasum -a 256 -c SHA256SUMS)   # or sha256sum -c SHA256SUMS
mkdir -p ~/opt/go-kit/v0.5.1
tar -xzf dist/go-engineering-kit_0.5.1_<os>_<arch>.tar.gz -C ~/opt/go-kit/v0.5.1 --strip-components=1
ln -sfn ~/opt/go-kit/v0.5.1 ~/opt/go-kit/current   # put ~/opt/go-kit/current on PATH
# Roll back by switching the symlink back to the previous versioned directory:
ln -sfn ~/opt/go-kit/<previous-version> ~/opt/go-kit/current
```

Candidate verification (cross-directory reproducibility, provenance, tamper
rejection), manual tag/GitHub Release publishing, `gek upgrade` edit
preservation, and rollback: [Releasing and Rollback](docs/releasing.md).

## `archcheck` Rules

Standalone Go module (`archcheck/`, own `go.mod`). Diagnostics start with a
stable rule ID and include remediation.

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
examples, fix, and verified config keys of each rule (see the
[Rule Catalog](docs/rule-catalog.md)).

## Repository Layout

```
README.md, ROADMAP.md, AGENTS.md, CHANGELOG.md
go.mod, go.sum        root module (go-engineering-kit; gopkg.in/yaml.v3 only)
assets.go             single-source //go:embed all:profiles all:templates
docs/                 philosophy, architecture, adoption, brownfield,
                      agent-workflow, rule-catalog, troubleshooting, research,
                      releasing
.github/workflows/    ci.yml — maintainer CI (distinct from consumer ci/github/)
kit/cmd/gek/          gek CLI entry point -> bin/gek
kit/cmd/release/      reproducible local release packager (make release-artifacts)
kit/internal/         adopt, cli, diff, doctor, explain, gate, metrics, modules,
                      report, runner, severity, upgrade, version
archcheck/            standalone go/analysis module (ARCH001..ARCH005)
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
- [Releasing and Rollback](docs/releasing.md) — maintainer CI vs consumer CI,
  manual candidate build and verification, tag/GitHub Release publishing,
  install/upgrade/rollback, and remaining release gates.
- [`AGENTS.md`](AGENTS.md) — rules for maintaining this kit itself (not the
  consuming-repo template; that is [`templates/AGENTS.md`](templates/AGENTS.md)).
- [`ci/gitlab/README.md`](ci/gitlab/README.md) — runner image, caching, shallow
  clone and CODEOWNERS setup notes.

## License

Licensed under [Apache-2.0](LICENSE); see [NOTICE](NOTICE) for attribution
details. To contribute, read [CONTRIBUTING.md](CONTRIBUTING.md); report
security issues privately per [SECURITY.md](SECURITY.md); community
interactions follow [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md).
