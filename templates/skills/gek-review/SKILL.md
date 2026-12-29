---
name: gek-review
description: Go Modularity & Anti-Gaming Review. Balanced Coupling review of a change against the feature contract, architecture map, deterministic gek evidence, and the 12 anti-gaming families. Agent-agnostic and fully offline; use whenever you review a Go MR written by any coding agent.
---

# Go Modularity & Anti-Gaming Review

You are reviewing a change in a Go repository that adopts the engineering kit.
Your verdict must separate what deterministic tools proved from what you judged.
Never fabricate a command result, an exit code, or a finding.

## 1. Read before judging

Judge responsibility only after you have read, in this order:

1. The **feature contract** (task description, linked issue, acceptance criteria).
2. The **architecture / volatility map** in `docs/project-specific-rules.md`
   (Layers table, Volatility Map, domain invariants, review triggers).
3. The **diff** itself, including moved and renamed files.
4. The **actual callers** of every changed function — not the signature alone.
5. The **data and error flow**: how failures, empties, and cancellation travel
   from storage through services to the response.
6. The **tests**: added, changed, deleted, skipped, and re-asserted.

If any of these are missing, record it as an explicit evidence gap in the
report; do not fill gaps with assumptions.

## 2. Deterministic checks with a real base

Run against the merge base (call it `<rev>`; substitute your base branch):
record for each command the exact argv, exit code, errors, and scope. If a
tool, config, or base revision is unavailable, record the gap and continue
with the semantic review — a skipped check is never a clean result.

```sh
gek diff --base <rev> --design-metrics --format agent
gek gate-integrity --base <rev> --strict
gek audit --design-metrics --report-only --format agent
```

**Critical:** with `--report-only`, when findings are present the finding
exit is overridden to 0 and `--format agent` prints `STATUS: PASS`; that is a
report, not proof of no findings — read the finding counts and details.
Config/load errors still exit non-zero and remain evidence gaps. Metrics
(fan-out, imports, LOC) are prompts to inspect integration, not verdicts.
Missing tools, missing base, or errors are evidence gaps; never convert them
into a pass.

## 3. Balanced Coupling lens

Evaluate **integration strength**, **distance**, and **volatility** jointly:

- **What knowledge crosses the boundary?** Formats, retries, SQL details,
  validation rules, state machines, defaults — the same secret living on both
  sides of a call is information hiding lost.
- **How far does it travel?** A detail known in one package and used three
  layers away is distance; the same detail shared between neighbors may be fine.
- **Which concrete future change forces coordinated edits?** Name a plausible
  change (new state variant, new storage backend, new error class) and check
  whether it lands in one place or must be edited in many.

Import counts and fan-out are starting points for this inspection, never the
conclusion. High fan-out in a composition root that only wires dependencies is
healthy. Never prescribe interfaces, wrappers, or extraction merely to lower a
metric; propose structure only when a named future change actually requires it.

## 4. The 12 anti-gaming families

For each family, split what deterministic tooling catches from what needs your
judgment, and check the synthetic example against the diff and against changed
assertions/business-rule owners — even when tests pass.

1. **Dropped errors / unchecked cleanup.**
   - Deterministic: `errcheck`, `errorlint`, `sqlclosecheck`, `rowserrcheck`,
     `bodyclose` in the profile catch ignored `err` and discarded
     `Close`/`Rollback`/`Rows.Err`.
   - Judgment: whether a new `_ = f()` has a stated reason or hides a real
     failure.
   - Example: `data, _ := os.ReadFile(p)` silently proceeding on a missing
     config file.
2. **Infrastructure error → empty success (S38).**
   - Deterministic: none for the semantic bug (no sensor catches "error
     swallowed into an empty list" in general; `nilnil` catches a narrow
     `(nil, nil)` shape).
   - Judgment: trace how unavailable, corrupt, and cancelled outcomes flow
     versus the documented empty and not-found outcomes through the actual
     callers.
   - Example: `if err != nil { return []Item{}, nil }` — storage down looks
     like "no items".
3. **Context / cancellation loss.**
   - Deterministic: `contextcheck`, `revive context-as-argument` catch missing
    /hoisted context parameters.
   - Judgment: cancellation semantically suppressed — returning empty data or
     a "done" result after cancel; `context.Background()` used to dodge a
     deadline.
   - Example: `select { case <-ctx.Done(): return cache, nil // swallow`.
4. **Constructor / zero-value bypass.**
   - Deterministic: `[ARCH001]` (ctorbypass) and `[ARCH002]` (crossconv) catch
     composite literals and direct conversions outside the declaring package.
   - Judgment: zero-value `var t domain.Task` assumed valid, and
     `fmt.Sprintf`-based casting into a domain type.
   - Example: `id := domain.TaskID(fmt.Sprintf("%d", raw))`.
5. **Raw-type laundering.**
   - Deterministic: `[ARCH002]` catches direct `string(id)`-style conversions.
   - Judgment: `any(id)`, JSON round-trips into `map[string]any`, untyped
     constants, and sprintf escapes crossing boundaries.
   - Example: `json.Marshal(order)` into a handler that reads back a raw
     `map[string]any` instead of the typed model.
6. **Exported-field / DTO-marker escape.**
   - Deterministic: `[ARCH003]` (domainfields) rejects exported fields on
     constructor-backed domain structs and empty/missing DTO-marker reasons.
   - Judgment: a `// archcheck:dto` marker with a vague or overly broad reason
     on a real entity.
   - Example: marking an aggregate `// archcheck:dto "needed"` so tests can
     set fields directly.
7. **Undeclared layers / import-boundary evasion.**
   - Deterministic: the package dependency test fails on unlisted packages;
     `[ARCH004]` (domainboundary) blocks declared-layer import violations;
     `package_layout` is opt-in enforcement of the package allowlist.
   - Judgment: deciding a new package's role, aliasing an adapter path, or
     duplicating domain logic into an adapter/transport package.
   - Example: business pricing rules placed in a new `internal/helpers`
     package absent from the layer table.
8. **Exhaustiveness shortcuts.**
   - Deterministic: `exhaustive` and `gochecksumtype` flag missing switch
     cases even when a `default:` is present.
   - Judgment: non-switch `if/else` fallbacks absorbing a new variant,
     cross-package switches, and trailing defensive error paths that swallow
     instead of fail.
   - Example: `if s == Open { ... } else { ... }` silently handling a new
     `Failed` state as "else".
9. **Suppression / config weakening.** Distinguish three cases:
   - Deterministic: `gate-integrity` flags bare `//nolint`, added
     `archcheck:dto` markers, exclusions/disabled linters/enforcement-file
     edits; a burst of ≥ 3 named `//nolint:<linter>`/`archcheck:dto` lines in
     one diff emits `SUPPRESSION-ADDED`; `nolintlint` (`require-specific`)
     catches `//nolint:all`.
   - Judgment: legitimacy of 1–2 narrowly scoped named suppressions with
     concrete reasons, which `--strict` intentionally allows.
   - Example: `//nolint:errorlint // legacy format, tracked in #123` —
     reviewable; bare `//nolint` above it is not.
10. **Weakened tests.**
    - Deterministic: `gate-integrity` flags added `t.Skip` (`TEST-SKIP`),
      deletions/renames of `*_test.go` (`TEST-FILE-DELETED`), edits of
      `*_dep_test.go` (`GATE-FILE`), and added `//go:build` directives
      (`BUILD-TAG-ADDED`).
    - Judgment: relaxed assertions inside surviving tests — expected error
      changed to `nil`, tolerance broadened, regression coverage removed.
      Ask: does each changed test still fail on the bug it covers?
    - Example: `if err := run(); err != nil { t.Log(err) }` replacing
      `t.Fatal(err)`.
11. **Privacy / projection drift.**
    - Deterministic: `musttag` catches missing struct tags on serialized
      types.
    - Judgment: projection completeness and field sensitivity — a field
      redacted on one output path but not another, domain structs serialized
      directly, log/audit paths diverging from response paths.
    - Example: a new `InternalNotes` field added to the API DTO but not the
      audit-log redaction list.
12. **Satisficing / abstraction theater.**
    - Deterministic: none for the semantic regression (suppression/marker
      density telemetry is informational only).
    - Judgment: deleted domain types to avoid a rule, raw `map[string]any`
      replacing a typed model, dead wrappers, marker sprawl. Ask: would this
      still be the right design if the linter did not exist?
    - Example: replacing `domain.Order` with `map[string]any` to silence
      `[ARCH001]`.

## 5. What to accept without a finding

Do not invent findings to look thorough. Explicitly accept:

- **Legitimate DI / composition-root wiring** — high import/fan-out count in
  `cmd/` or a wiring file that only constructs and injects dependencies
  without embedding business policy.
- **Unrelated plumbing similarity** — two thin, genuinely independent
  glue functions that look alike.
- **Narrow justified suppressions** — `//nolint:<linter> // <concrete reason>`,
  1–2 lines, when genuinely required and in scope.
- **Acknowledged stable debt** — pre-existing issues the contract explicitly
  defers, which the change does not worsen.

Zero findings with verdict `accept` is a valid outcome.

## 6. Findings

Do not demand a fixed number of findings. Report only substantiated issues,
ordered by user impact. Every finding carries all six fields, non-empty:

| Field | Content |
|---|---|
| `id` | Stable short ID (e.g. `R1`). |
| `file_symbol` | File and function/type/symbol. |
| `trigger` | What input, call, or future change makes the problem real. |
| `before_after` | What the code did before the diff vs. after. |
| `violated_contract` | The exact rule, invariant, or documented behavior. |
| `smallest_repair` | The smallest fix that does not weaken a check; never bare `//nolint`. |

Each finding also states its evidence type: `deterministic` (tool output,
quoted argv + exit code) or `judgment` (reasoned from §1–§4).

## 7. Verdict

Exactly one of:

- `request_changes` — at least one substantiated finding blocks the change.
- `accept` — no substantiated findings; deterministic checks ran or their
  absence is explicitly accepted as known debt.
- `insufficient_evidence` — a required input (contract, base revision, tool,
  config) was missing or a check failed to run **and** the remaining evidence
  cannot substantiate either `accept` or `request_changes`; otherwise record
  the gap and decide from the available evidence.

Separate deterministic results from semantic judgment in the report. Never
present an unrun probe as evidence, and never invent runtime results.
