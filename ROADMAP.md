# Go Engineering Kit roadmap

Keep **go-engineering-kit** as the repository and project name. Use **gek**
for the command-line tool. The full name explains what the project does. The
short name fits everyday commands like `gek diff`.

No consuming repositories have adopted the kit yet. Breaking changes remain
welcome when they remove duplicate work or make the checks easier to
understand. Future distribution is targeted at
`github.com/trems/go-engineering-kit` (`main`); no release binaries are
published yet.

## Released baseline and unreleased work

- **v0.2.0 (M0–M4, released)** — three lint profiles, ARCH001–004, incremental
  checks, module discovery, build tags, severity policy, adoption scripts, CI
  examples and design guidance. See the [changelog](CHANGELOG.md).
- **M5–M5.5 (unreleased)** — experimental ARCH005, package metrics, Review
  Radar, metric definitions and merge-base comparisons. Metrics inform review
  and never decide the gate.

## v0.3.0 — M6, one CLI before the first pilot (implemented in working tree, pending acceptance / not yet released)

No published release or prebuilt binaries yet; build `gek` (and optional
`archcheck`) from source with `go build -o bin/gek ./kit/cmd/gek` (offline
variant with a warm module cache after `go mod download`:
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
   (pending final integration and acceptance).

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
- **Pending acceptance** — full integration run across migrated CI examples,
  templates, and test suites; both GitLab and GitHub CI examples are
  syntax-validated only and remain unexecuted on live remote runners.

## v0.4.0 — versioning, upgrades, and rule explanations (implemented locally, pending acceptance / not yet released)

Implemented on the v0.4.0 branch; no release binaries are published yet
(planned destination `github.com/trems/go-engineering-kit`, `main`).

1. **Version metadata** — `gek version [--format text|json]` and
   `archcheck -version` print version, commit (default `unknown` for source
   builds; never derived from git at runtime), build date, Go runtime version,
   and the verified toolchain: Go 1.27.4, golangci-lint 2.16.0, companion
   `archcheck` matching the `gek` version. `archcheck -version` accepts a
   standalone single argument only; mixed arguments fall through to normal
   analysis and fail closed.
2. **Reproducible local release artifacts** —
   `make release-artifacts RELEASE_VERSION=v0.4.0 RELEASE_COMMIT=<sha>` (or
   `go run ./kit/cmd/release ... --verify`) builds `darwin/{amd64,arm64}` and
   `linux/{amd64,arm64}` archives (`gek`, `archcheck`, `VERSION`) plus
   `SHA256SUMS`, byte-identical across repeated builds and source directories
   (`-trimpath -buildvcs=false -ldflags "-s -w -buildid="`,
   `GOTOOLCHAIN=local`). Install into a versioned directory, verify with
   `shasum -a 256 -c SHA256SUMS`, point a symlink/PATH entry at it; roll back
   by switching the symlink back to the previous versioned directory.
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

Still open: publishing checksummed binaries to GitHub Releases and a clean
install test from the published artifact (blocked on acceptance/publishing).

## v0.5.0 — M7, review feedback and pilots

- Render the same findings as GitLab Code Quality, GitHub SARIF and a short
  Markdown review summary. Distinguish new, fixed and existing findings only
  when comparable reports exist for both revisions.
- Replay historical changes on representative services. Record false blocks,
  confirmed problems, runtime, setup effort and reviewer feedback per rule.
  Publish the sample size, versions and limitations alongside the results.

## Later experiments and v1.0

- **M8** — evaluate audit-only signals for dependency cycles between logical
  layers, exported API growth, packages frequently changed together, new
  suppressions and dependency drift. Keep only signals that help reviewers
  make a concrete decision.
- **M9** — repeat the pilot after changes and compare against the original
  sample. Require evidence before promoting any signal to blocking.
- **v1.0** — stabilize command names, config schemas, rule IDs, report formats
  and exit codes once upgrades and rollback have been exercised by adopters.
