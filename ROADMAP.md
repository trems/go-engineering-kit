# Go Engineering Kit roadmap

Keep **go-engineering-kit** as the repository and project name. Use **gek**
for the planned command-line tool. The full name explains what the
project does. The short name fits everyday commands like `gek diff`.

No consuming repositories have adopted the kit yet. Use this window to
simplify the interface before the first pilot. Breaking changes are welcome
when they remove duplicate work or make the checks easier to understand.

## Available today

- **v0.2.0 (M0–M4)** — three lint profiles, ARCH001–004, incremental checks,
  module discovery, build tags, severity policy, adoption scripts, CI examples
  and design guidance. See the [changelog](CHANGELOG.md).
- **On master, unreleased (M5–M5.5)** — experimental ARCH005, package metrics,
  Review Radar, metric definitions and merge-base comparisons. Try the
  [walkthrough](docs/brownfield.md#6-walkthrough-brownfield-legacy).
  Metrics inform review and never decide the gate.

Use the [current commands](README.md#command-interface) today. The following
release targets are proposals. There is no published `gek` binary yet.

## v0.3.0 — M6, one CLI before the first pilot

1. Replace `kit-engine` with `gek`. Reuse the Go packages for diff handling,
   module discovery, policy and reports. Keep `archcheck` as the analyzer.
2. Move the remaining checks and adoption logic into Go. Remove duplicate
   shell implementations and the standalone Makefile fallback. Keep the
   kit's development Makefile. Any consumer Make targets should simply
   call `gek`.
3. Switch both CI examples, templates, docs, fixtures and tests together.
   Retire the old binaries and scripts they replace without compatibility
   aliases. Verify the behavior users need on the new entry point.

### Proposed commands

| Workflow | Command | Expected result |
|---|---|---|
| Set up | `gek init --profile standard` | Preview editable configs from embedded templates. Write only with explicit approval. |
| Diagnose | `gek doctor` | Show effective configs, tools, modules, tags and missing coverage. |
| Review changes | `gek diff --base origin/main` | Check changed lines and flag enforcement edits. Include optional design deltas. |
| Develop | `gek check` | Run formatting checks, vet, lint and unit tests. |
| Verify | `gek verify` | Add architecture checks and race tests. |
| Measure debt | `gek audit --report-only` | Report the full baseline. Tool failures still surface. |

### Release checks

- **Adoption** — fail before writing through a linked parent directory.
  Preserve local edits and test a second run on the same repo.
- **Coverage** — a tagged ARCH002 violation blocks with the tag selected.
  Preserve unrelated Go flags. Missing base or incomplete module coverage
  must fail explicitly.
- **CI** — a clean change over legacy debt passes both brownfield examples.
  A new violation fails. Keep full verification in greenfield mode.
  Validate GitLab cache keys and run both examples on real runners.
- **Design delta** — skip packages with zero selected files on both sides.
  Test generated files, excluded tags, deleted nested modules and moves
  between modules against their original owners.

Run regression tests and the documented scratch-repo walkthrough using
only the new CLI and its stated dependencies. A fresh consumer must need
no copied kit scripts, Makefile or kit source checkout.

## v0.4.0 — distribution and upgrades

- Publish versioned macOS and Linux binaries with checksums. Document
  supported Go, golangci-lint and archcheck versions and test a clean install.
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
