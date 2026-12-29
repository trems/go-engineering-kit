# Go Engineering Kit roadmap

Keep **go-engineering-kit** as the repository and project name. Use **gek**
for the command-line tool. The full name explains what the project does. The
short name fits everyday commands like `gek diff`.

The first real pilot in a private adopter repository is complete: initial
pilot, repeat-pilot, and the `v0.5.0` upgrade/rollback flow all passed, and
live hosted consumer CI is green with `gek 0.5.0` (details private; issues
`#1`–`#7` closed). Breaking changes remain welcome when they remove duplicate work or
make the checks easier to understand. Releases are published at
`github.com/trems/go-engineering-kit`: **v0.5.1** shipped 2026-12-27 with
the canonical Go module paths (enabling `go install`; `v0.5.0` remains
available with the previous module path) and checksummed archives; tags and
GitHub Releases remain manual maintainer actions
(see [Releasing and Rollback](docs/releasing.md)). Maintainer CI for
this repository itself is `.github/workflows/ci.yml` (see
GitHub Actions runs for actual status), distinct from the consumer example
[`ci/github/go-quality.yml`](ci/github/go-quality.yml).
It never tags or publishes releases.

## Released baseline and unreleased work

- **v0.2.0 (M0–M4, released 2026-12-25; local tag only — not pushed to
  GitHub; superseded by v0.5.0)** — three lint profiles, ARCH001–004, incremental
  checks, module discovery, build tags, severity policy, adoption scripts, CI
  examples and design guidance. See the [changelog](CHANGELOG.md).
- **M5–M5.5 (shipped in v0.5.0)** — experimental ARCH005, package metrics,
  Review Radar, metric definitions and merge-base comparisons. Metrics inform
  review and never decide the gate.

## v0.3.0 — M6, one CLI before the first pilot (shipped in v0.5.0)

Shipped as part of [v0.5.0](https://github.com/trems/go-engineering-kit/releases/tag/v0.5.0)
(2026-12-27); install from the GitHub Release archives or build from source
with `go build -o bin/gek ./kit/cmd/gek` (offline variant with a warm module
cache after `go mod download`:
`CGO_ENABLED=0 GOPROXY=off go build -o bin/gek ./kit/cmd/gek`).

1. Replaced `kit-engine` with `gek` (`kit/cmd/gek`, root `go.mod`, single-source
   embedded `assets.go`). Reused the Go packages for diff handling, module
   discovery, policy and reports. Kept `archcheck` as the standalone analyzer.
2. Moved remaining checks (`check`, `verify`, `test`, `test-race`),
   non-destructive adoption (`init`), diagnostics (`doctor`), and verbatim asset
   output (`template`) into Go. Retired the shell wrappers and standalone
   Makefile fallback without compatibility aliases. Consumer `Makefile.kit`
   targets delegate only to `gek`.
3. Updated CI examples, templates, docs, fixtures and tests together in M6
   (local integration and acceptance runs passed; the CI examples remain
   unexecuted on live remote runners).

### Implemented commands

| Workflow | Command | Result |
|---|---|---|
| Set up | `gek init --profile standard` | Preview editable configs from embedded templates. Write only with `--apply`. Atomic symlink-ancestor preflight. |
| Diagnose | `gek doctor` | Show effective configs (`--profile` is the fallback label when a local `.golangci.yml` overrides it), tools, modules, tags, missing coverage, and CGO race note. |
| Inspect templates | `gek template [--list \| <name>]` | Print verbatim embedded templates/profiles to stdout with no kit checkout. |
| Review changes | `gek diff --base origin/main` | Check changed lines and integrated gate-integrity check. Include optional design deltas. |
| Develop | `gek check [--fast]` | Run `gofmt`, `go vet`, lint, and unit tests (skip tests with `--fast`). |
| Verify | `gek verify` | Add architecture checks and race tests (reports `go-test` and `go-test-race` separately; fails closed exit `2` when race detector is unavailable). |
| Measure debt | `gek audit --report-only` | Report the full baseline. Tool failures still surface. |

### Release checks status

- **Adoption** — symlink-ancestor preflight fails closed (exit `2`) before any
  write; local edits preserved via `.kit-new`; `init` writes no placeholder Go
  code and no shell scripts.
- **Coverage & security** — no implicit CWD discovery for `profiles/` or
  `bin/archcheck`; race detector unavailability fails closed (exit `2`).
- **Design delta** — skips packages with zero selected files on both sides;
  tracks both baseline and working-tree ownership across `go.mod` dissolution
  and split.
- **Walkthrough** — scratch-repo brownfield walkthrough verified with standalone
  `gek` and sibling `archcheck` from an unrelated temp directory (zero kit
  checkout).
- **Publish status** — shipped in v0.5.0. The GitLab and GitHub consumer CI
  examples remain syntax-validated examples (the GitLab pipeline in
  particular has not run on a live GitLab runner); the real adopter pilot
  runs live hosted consumer CI on GitHub Actions.

## v0.4.0 — versioning, upgrades, and rule explanations (shipped in v0.5.0)

Shipped as part of [v0.5.0](https://github.com/trems/go-engineering-kit/releases/tag/v0.5.0).

1. **Version metadata** — `gek version [--format text|json]` and
   `archcheck -version` print version, commit (default `unknown` for source
   builds; never derived from git at runtime), build date, Go runtime version,
   and the verified toolchain: Go 1.27.4, golangci-lint 2.16.0, companion
   `archcheck` matching the `gek` version. `archcheck -version` accepts a
   standalone single argument only; mixed arguments fall through to normal
   analysis and fail closed.
2. **Reproducible release artifacts** —
   `make release-artifacts RELEASE_VERSION=0.5.0 RELEASE_COMMIT=<sha>` (or
   `go run ./kit/cmd/release ... --verify`; archive names and `gek version`
   stamp the version string verbatim, the git tag gets the leading `v`) builds
   `darwin/{amd64,arm64}` and `linux/{amd64,arm64}` archives (`gek`,
   `archcheck`, `VERSION`) plus `SHA256SUMS`, byte-identical across repeated
   builds and source directories on the same host OS/arch compiler (cross-host
   rebuilds may differ byte-for-byte) (`-trimpath -buildvcs=false -ldflags
   "-s -w -buildid="`, `GOTOOLCHAIN=local`). Install into a versioned
   directory, verify with `shasum -a 256 -c SHA256SUMS`, point a symlink/PATH
   entry at it; roll back by switching the symlink back to the previous
   versioned directory. Full runbook: [Releasing and Rollback](docs/releasing.md).
3. **`gek upgrade --profile <minimal|standard|strict> [--target <dir>]
   [--dry-run] [--apply]`** — offline (embedded assets, no network updater);
   reuses the `gek init` planner (atomic symlink-ancestor preflight,
   `.gitignore` warnings, alternate-config shadowing). Dry-run prints accurate
   `git diff --no-index` unified diffs (each diff bounded at 64 KiB) without
   writing; `--apply` stages conflicts as `*.kit-new`, never overwrites
   existing local edits or edited `*.kit-new` (exit `1` when preserved), and
   on a completed run prints an exact rollback hint listing only newly written
   paths. `--dry-run --apply` fails closed (exit `2`).
4. **`gek explain [--format text|json|markdown] <RULE_ID>`** (also
   `gek explain --list`; the CLI additionally accepts a trailing `--format`) —
   offline explanations for ARCH001–ARCH005: reason, bad/good example, fix,
   verified `archcheck.yaml` config keys (ARCH005 experimental, disabled by
   default). Unknown rule exits `2`.

Gate `#7` (published release and live CI evidence) is closed for v0.5.0:
checksummed archives are published on the GitHub Release, a clean install
from the published download was verified, and live CI evidence exists
(maintainer CI plus live hosted consumer CI in the adopter pilot). The
consumer CI examples remain syntax-validated examples only. See
[Releasing and Rollback](docs/releasing.md).

## v0.5.0 — M7, review feedback formats and comparison (shipped 2026-12-27)

Shipped as [v0.5.0](https://github.com/trems/go-engineering-kit/releases/tag/v0.5.0)
(2026-12-27), including the M6 CLI, the v0.4.0 tooling, hardening fixes
(`#1`–`#5`), maintainer CI, the consumer E2E suite, and the release runbook.

1. **Report formats** — `gek diff`, `audit`, `check`, `verify`, and
   `check-architecture` accept `--format gitlab` (GitLab Code Quality JSON
   array with stable SHA-256 fingerprints), `--format sarif` (GitHub SARIF
   2.1.0 with `partialFingerprints["gek/v1"]`), and `--format summary`
   (concise Markdown review summary). Gate exit codes are unchanged across
   all formats. See the
   [Rule Catalog](docs/rule-catalog.md#report-formats---format-and-cross-revision-comparison-gek-compare).
2. **`gek compare --baseline <before.json> --current <after.json>`** —
   new/fixed/existing findings between two complete audit reports, gated by
   comparability evidence (config/policy digests, tool versions, module plan);
   not-comparable reports return exit `0` with `comparable: false` and
   concrete reasons instead of fabricated counts. See
   [Brownfield](docs/brownfield.md#7-pilot-replay-and-its-limitations).
3. **Pilot replay (offline, synthetic)** — replaying historical commits with
   `gek audit --format json` + `gek compare` is a manual procedure using only
   production commands (no standalone replay CLI); the underlying comparison
   and format engines are covered by Go tests
   (`kit/internal/report/compare_test.go`, `kit/internal/report/formats_test.go`,
   `kit/internal/cli/m7_cli_test.go`). This measures the tool's own delta
   behavior only; it does **not** measure human reviewer feedback,
   false-block rates, or setup effort. Those are now measured by the real
   adopter pilot (a private adopter repository, see the [changelog](CHANGELOG.md));
   M8 and v1.0 stabilization remain future work.

## v0.6.0 — M8, audit-only review signals (tagged 2026-12-29)

Implemented under `--design-metrics` and documented via `--explain-metrics`
(code-as-SSOT in `kit/internal/metrics/spec.go`). Every M8 signal is
**strictly informational / audit-only** and never affects `DecideExit` or exit
codes (`0`/`1`/`2`); keeping or promoting any signal remains subject to
further pilot evidence.

1. **Logical layer dependency cycles (`layer-cycle`)** — derives logical layers
   from intra-module package paths (`internal/<layer>`, `pkg/<layer>`,
   `cmd/<layer>`, or the first non-root directory segment) and reports directed
   cycles between distinct logical layers along with sample package import
   edges (`gek audit --design-metrics`).
2. **Exported API growth (`exported-api-growth`)** — detects meaningful
   exported symbol surface expansion on modified or newly added packages even
   when `depth_ratio` does not drop (`gek diff --design-metrics`).
3. **Temporal coupling (`temporal-coupling`)** — inspects bounded read-only
   git history (last 200 non-merge commits, ignoring bulk commits touching >20
   packages; gracefully skipped outside git or in shallow/single-commit repos,
   never mutating `.git/index`) to surface package pairs frequently changed
   together (`gek audit --design-metrics`).
4. **Suppressions inventory & new suppressions (`suppression-inventory`,
   `new-suppressions`)** — counts non-generated `//nolint`, `// archcheck:dto`,
   and testing `Skip`/`Skipf`/`SkipNow` directives per package in `audit` and
   reports newly added suppressions in touched packages in `diff` (including
   test-only changes).
5. **Dependency drift (`dependency-drift`)** — stdlib-only `go.mod` parser
   summarizing direct/indirect/replace counts in `audit` and reporting
   added/removed/version-changed direct module requirements vs merge-base in
   `diff`.

## Later experiments and v1.0

- **M8** — **implemented in v0.6.0** (audit-only signals for logical layer
  cycles, exported API growth, temporal coupling, suppressions inventory/delta,
  and direct dependency drift). All signals remain opt-in and audit-only
  pending further pilot evidence; keep only signals that help reviewers make a
  concrete decision.
- **M9** — repeat the pilot after changes and compare against the original
  sample. A first pilot + repeat-pilot round is complete in a single adopter
  (a private adopter repository: `v0.5.0` upgrade/rollback exercised, 4/4 exit 0,
  0 false blocks); wider multi-adopter evidence is still pending. Require
  evidence before promoting any signal to blocking.
- **v1.0** — stabilize command names, config schemas, rule IDs, report formats
  and exit codes once upgrades and rollback have been exercised by adopters.
  **Still future work**: v0.5.0 exercised upgrades and rollback in one pilot,
  but the v1.0 contract itself is not stabilized or released yet.
