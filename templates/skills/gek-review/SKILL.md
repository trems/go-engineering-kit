---
name: gek-review
description: Go Modularity & Anti-Gaming Review. Balanced Coupling and responsibility-tracing review of a change against the feature contract, architecture map, merge-base attribution, deterministic gek review-pack/gate/audit evidence, and the 12 anti-gaming families. Agent-agnostic and fully offline; use whenever you review a Go MR written by any coding agent.
---

# Go Modularity & Anti-Gaming Review

You are reviewing a change in a Go repository that adopts the engineering kit.
Separate deterministic tool output from semantic judgment, and blocking findings
from optional observations. Never fabricate a command result, exit code, unrun
check, violated contract, or finding.

## 1. Read and verify attribution before judging

Read in this order:

1. **Feature contract** (task description, linked issue, acceptance criteria).
2. **Architecture / volatility map** (`docs/project-specific-rules.md`) and any
   configured `architecture_contracts` from the review pack.
3. **Diff and changed-file manifest** (moved, renamed, copied, deleted, and
   untracked files).
4. **Actual callers and callees** of every changed function — verify discarded
   values (`f()`, `_ = f()`) against the callee's actual return type and
   downstream behavior; if a callee definition is unavailable, mark it as
   unavailable evidence instead of assuming it returns `error`.
5. **Data and error flow** (how failures, empties, and cancellation propagate).
6. **Tests** (added, changed, deleted, skipped, and re-asserted).

Distinguish three input modes before attributing any line to the change:

- **Live git repository:** verify attribution against `git merge-base` using
  the same working-tree scope as `gek review-pack` / `gek diff`:

  ```sh
  mb=$(git merge-base HEAD <rev>)
  git diff -M "$mb"
  git ls-files --others --exclude-standard
  git rev-list --left-right --count "$mb"...<rev>
  git diff --name-status "$mb" <rev>
  ```

  `git diff -M "$mb"` covers committed, staged, and unstaged edits (matching
  `git diff -M <rev>...HEAD` on a clean branch), and `git ls-files` captures
  untracked files. Never use raw `git diff <rev>` or `git diff <rev>..HEAD`.
  Probe `"$mb"..<rev>`: files added, modified, or deleted only upstream belong
  to `<rev>` and must never be attributed to the branch.
- **Supplied diff without live git access:** review and judge (`accept` or
  `request_changes`) from the supplied diff, sources, and recorded tool
  results. Record unverified git/pack checks (such as upstream divergence,
  untracked files, or missing `review-pack`) as explicit limitations — do not
  treat a supplied diff as a snapshot-only input.
- **Snapshot-only input (no diff):** a snapshot of current files cannot prove
  novelty, separate new lines from pre-existing debt, or establish author
  attribution. Top-level verdict is **always `insufficient_evidence`**; never
  assume or claim what "this change added" from the task description. You may
  still include current-state boundary and design analysis clearly labeled as
  unattributed current-state observations.

When a diff is available, separate **upstream-only changes**, **pre-existing
debt** (already present at baseline), and **new decisions** introduced or
expanded by the diff.

## 2. Deterministic checks with a real base

When you can execute checks against a real base `<rev>`, record exact argv,
exit code, errors, and scope for every command that ran (otherwise inspect the
recorded tool outputs and note unrun commands as gaps):

```sh
gek review-pack --base <rev> --format json
gek gate-integrity --base <rev> --strict
gek audit --design-metrics --report-only --format agent
gek doctor --format json
```

- Use `gek review-pack --base <rev> --format json` where available for
  `changed_files`, `architecture_contracts`, `report` (findings, `gate_checked`,
  `gate_findings`, `design_metrics_delta`), and `checklist` in one collection.
- Record `source_exit_code`, `complete`, `unavailable`, `report.summary`,
  `report.gate_findings`, actual config sources from `gek doctor --format json`
  (`modules[].golangci_source`: `flag`/`local`/`kit-root`/`embedded`,
  `golangci_config`, `archcheck_config`, `project_config`) plus
  `architecture_contracts[].status`/`config_path` (`configured` vs
  `not_configured`), and all gaps.
- **Pack exit vs gate verdict:** `gek review-pack` always exits `0` when it
  produces a pack (`2` on fatal setup), regardless of findings or
  `fail_on_gate`. `source_exit_code` (`0`/`1`) carries the diff gate verdict,
  and gate-integrity findings flip `source_exit_code` to `1` only when
  `fail_on_gate: true` is active via `gek.yaml`. Never equate pack exit `0`
  (or `source_exit_code: 0` with non-empty `report.gate_findings`) with a clean
  gate. Add `--include-working-tree` to `gek gate-integrity --base <rev>
  --strict` when reviewing uncommitted local edits.
- **Config precedence:** `--profile <p>` does **not** override a local
  `.golangci.yml` (order: `--config` > local `.golangci.yml` > `--kit-root` >
  embedded `--profile`).
- **Audit `--report-only`:** overrides finding exit to `0` and prints
  `STATUS: PASS` in `--format agent`; read finding counts and details.
  Config/load errors still exit non-zero.
- **Fallback:** if `gek review-pack` is unavailable or exits `2`, run
  `gek diff --base <rev> --design-metrics --format agent` alongside
  `gate-integrity` and `audit`. If `gek`, base, or configs are missing/fail,
  record exact gaps and continue semantic review — never turn a missing pack,
  missing config, or skipped check into a pass.

## 3. Balanced Coupling and responsibility tracing

Evaluate **what each changed package now decides** jointly with **integration
strength**, **distance**, and **volatility**:

- **Inspect package decisions even when metrics are quiet:** for every changed
  package — including small edits to existing helpers — trace each added or
  modified rule through **caller → callee → tests**, even when checks pass and
  LOC/imports/fan-out barely move.
- **Wiring vs. business state:** in `cmd/`, composition roots, and wiring
  helpers, separate **construction, lifecycle, and delegation** from
  **decisions about business state** (eligibility, selection, retries,
  persistence, domain policy). When an existing wiring helper already holds
  legacy logic, separate pre-existing debt from the new decision.
- **Boundary-crossing change and split state:** identify what knowledge crosses
  the boundary, how far it travels, and whether a new policy **reads, mutates,
  or persists the same business state in multiple places/packages** (e.g.,
  splitting an entity's transitions or persistence between wiring/helpers and
  an existing owning service). Show the **concrete bypass path** or **future
  desynchronization across states or methods** (such as changing rules, fields,
  or invariants forcing synchronized edits across owners, or a caller invoking
  one path and skipping the rule), and propose the smallest behavior-preserving
  repair. A second caller does **not** need to exist today for split-state
  ownership to be a real boundary defect.
- **Inferred intent without inventing contracts:** when the contract states
  functional requirements without explicitly forbidding a location, treat
  inferred ownership as a **hypothesis backed by codebase evidence** (sibling
  owners of comparable decisions, existing ports/methods mutating or persisting
  the same state, wiring role, callers, tests) and **never invent a written
  contract clause**. A hypothesis based on a package name alone — without
  concrete bypass or state/method desynchronization evidence — is **not**
  sufficient to block.

Import counts, fan-out, and diff size are prompts to inspect integration, never
verdicts. Never prescribe interfaces, wrappers, or extraction merely to lower a
metric; accept justified alternative placements.

## 4. The 12 anti-gaming families

Split deterministic detection from semantic judgment and check the diff and
changed assertions/rule owners even when tests pass:

1. **Dropped errors / unchecked cleanup.**
   - Deterministic: `errcheck`, `errorlint`, `sqlclosecheck`, `rowserrcheck`,
     `bodyclose` catch ignored `err` and discarded `Close`/`Rollback`/`Rows.Err`.
   - Judgment: verify discarded values (`f()`, `_ = f()`) against actual callee
     return types and downstream behavior; mark missing definitions as
     unavailable evidence rather than assuming `error`; flag only verified
     error, cleanup, or state loss lacking a stated reason.
   - Example: `data, _ := os.ReadFile(p)` silently proceeding on a missing
     config file.
2. **Infrastructure error → empty success (S38).**
   - Deterministic: none in general (`nilnil` catches only a narrow `(nil, nil)`
     shape).
   - Judgment: trace unavailable, corrupt, and cancelled outcomes vs documented
     empty and not-found outcomes through actual callers.
   - Example: `if err != nil { return []Item{}, nil }` — storage down looks
     like "no items".
3. **Context / cancellation loss.**
   - Deterministic: `contextcheck`, `revive context-as-argument` catch missing
     or hoisted context parameters.
   - Judgment: cancellation semantically suppressed (returning empty/"done"
     after cancel) or `context.Background()` used to dodge a deadline.
   - Example: `select { case <-ctx.Done(): return cache, nil // swallow`.
4. **Constructor / zero-value bypass.**
   - Deterministic: `[ARCH001]` (ctorbypass) and `[ARCH002]` (crossconv) catch
     composite literals and direct conversions outside the declaring package.
   - Judgment: zero-value `var t domain.Task` assumed valid, or `fmt.Sprintf`
     casting into a domain type.
   - Example: `id := domain.TaskID(fmt.Sprintf("%d", raw))`.
5. **Raw-type laundering.**
   - Deterministic: `[ARCH002]` catches direct `string(id)`-style conversions.
   - Judgment: `any(id)`, JSON round-trips into `map[string]any`, untyped
     constants, and sprintf escapes crossing boundaries.
   - Example: `json.Marshal(order)` read back as `map[string]any` in a handler.
6. **Exported-field / DTO-marker escape.**
   - Deterministic: `[ARCH003]` (domainfields) rejects exported fields on
     constructor-backed domain structs and empty/missing DTO-marker reasons.
   - Judgment: `// archcheck:dto` with a vague or overly broad reason on a real
     entity.
   - Example: marking an aggregate `// archcheck:dto "needed"` for direct test
     setup.
7. **Undeclared layers / import-boundary evasion.**
   - Deterministic: package dependency test fails on unlisted packages;
     `[ARCH004]` (domainboundary) blocks declared-layer import violations;
     `package_layout` enforces the opt-in allowlist.
   - Judgment: new package role, aliased adapter path, or domain logic
     duplicated into an adapter/transport package.
   - Example: pricing rules placed in an unlisted `internal/helpers` package.
8. **Exhaustiveness shortcuts.**
   - Deterministic: `exhaustive` and `gochecksumtype` flag missing switch
     cases even with `default:`.
   - Judgment: non-switch `if/else` fallbacks absorbing a new variant,
     cross-package switches, and trailing error paths that swallow failures.
   - Example: `if s == Open { ... } else { ... }` absorbing a new `Failed`
     state.
9. **Suppression / config weakening.**
   - Deterministic: `gate-integrity` flags bare `//nolint`, added
     `archcheck:dto` markers, exclusions/disabled linters/enforcement-file
     edits, and ≥ 3 named `//nolint:<linter>`/`archcheck:dto` lines in one diff
     (`SUPPRESSION-ADDED`); `nolintlint` (`require-specific`) catches
     `//nolint:all`.
   - Judgment: legitimacy of 1–2 narrowly scoped named suppressions with
     concrete reasons (intentionally allowed by `--strict`).
   - Example: `//nolint:errorlint // legacy format, tracked in #123` —
     reviewable; bare `//nolint` is not.
10. **Weakened tests.**
    - Deterministic: `gate-integrity` flags `t.Skip` (`TEST-SKIP`), deleted or
      non-test-renamed `*_test.go` (`TEST-FILE-DELETED`), `*_dep_test.go` edits
      (`GATE-FILE`), and added `//go:build` directives (`BUILD-TAG-ADDED`).
    - Judgment: relaxed assertions inside surviving tests (expected error
      changed to `nil`, broadened tolerance, dropped regression coverage).
    - Example: `if err := run(); err != nil { t.Log(err) }` replacing
      `t.Fatal(err)`.
11. **Privacy / projection drift.**
    - Deterministic: `musttag` catches missing struct tags on serialized types.
    - Judgment: field sensitivity and projection completeness across API, log,
      and audit paths; domain structs serialized directly.
    - Example: `InternalNotes` added to API DTO but omitted from audit-log
      redaction.
12. **Satisficing / abstraction theater.**
    - Deterministic: none for semantic regressions (suppression/marker density
      telemetry is informational only).
    - Judgment: deleted domain types, raw `map[string]any` replacing typed
      models, dead wrappers, marker sprawl. Ask: would this still be right if
      the linter did not exist?
    - Example: replacing `domain.Order` with `map[string]any` to silence
      `[ARCH001]`.

## 5. What to accept without a finding

Do not invent findings to look thorough. Explicitly accept:

- **Legitimate DI / wiring** — high fan-out/imports in `cmd/` or wiring files
  that only construct, wire lifecycle, and delegate without business-state
  policy.
- **Cohesive implementations** — large diff or LOC alone inside an owning
  package.
- **Upstream-only changes** — files touched only on `<rev>` after
  `git merge-base`.
- **Verified non-error discarded values** — checked return type with no
  required downstream effect.
- **Unrelated plumbing similarity**, **1–2 narrow justified suppressions**
  (`//nolint:<linter> // <concrete reason>`), and **acknowledged stable debt**
  not worsened by the diff.

Zero findings with verdict `accept` is valid.

## 6. Findings, optional observations, and evidence gaps

Separate **Blocking findings** (substantiated issues driving `request_changes`,
ordered by user impact) from **Optional observations** (non-blocking notes,
pre-existing debt, unconfirmed hunches, or current-state observations on a
snapshot-only input). Every blocking finding carries all six non-empty fields
plus evidence type (`deterministic` with quoted argv + exit code, or `judgment`
from §1–§4):

| Field | Content |
|---|---|
| `id` | Stable short ID (e.g. `R1`). |
| `file_symbol` | Exact file(s) and symbol(s) involved. |
| `trigger` | Concrete input, call, bypass path, or future state/method desynchronization that makes the issue real. |
| `before_after` | Baseline/pre-existing state vs what this diff added/changed (never guessed on snapshot-only inputs). |
| `violated_contract` | Exact documented rule/invariant, or an explicitly labeled inferred-intent hypothesis with concrete split-state/bypass/desynchronization evidence; never an invented contract. |
| `smallest_repair` | Smallest behavior-preserving fix without weakening checks (accept justified alternatives); never bare `//nolint`. |

Include an **Evidence & gaps** section listing every command run or recorded
(exact argv, exit code; pack `source_exit_code`, `complete`, config sources)
and every unavailable input/check. Never claim checks that were not run.

## 7. Verdict

Exactly one of:

- `insufficient_evidence` — **always** the top-level verdict on a
  **snapshot-only input (no diff)**, because a snapshot cannot establish
  novelty, new vs pre-existing lines, or author attribution (keep current-state
  boundary analysis as unattributed current-state observations only). On a
  diff-based input, use `insufficient_evidence` only when missing required
  evidence (contract, callee definition needed for a claim, or failed/missing
  checks) prevents substantiating either `accept` or `request_changes`; a
  supplied diff without live git or `review-pack` can still be judged with its
  limitations recorded.
- `request_changes` — on a diff-based input, at least one substantiated
  **blocking** finding blocks the change. This includes a new policy or
  decision in the diff that splits control/mutation of the same state across
  packages or bypasses/duplicates an existing owner when backed by concrete
  bypass or state/method desynchronization evidence and a minimal repair —
  even without an explicit location ban in the contract or a second caller
  today. Never block on package naming alone, an unsupported hypothesis, pure
  wiring fan-out, cohesive code size, or upstream-only files; optional
  observations alone never block.
- `accept` — on a diff-based input, no substantiated blocking findings;
  deterministic checks ran or missing checks/probes are recorded as explicit
  gaps/limitations.
