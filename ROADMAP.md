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

## v0.4.0 — distribution and upgrades

- Publish versioned macOS and Linux binaries with checksums at
  `github.com/trems/go-engineering-kit`. Document supported Go, golangci-lint
  and archcheck versions and test a clean install.
- Add `gek upgrade --dry-run` to preview template changes and flag conflicts.
  Verify that local edits survive upgrades and rollback.
- Add `gek explain ARCH002` with the reason, an example and a suggested fix.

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
