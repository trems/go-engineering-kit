---
name: gek-modularity
description: Offline snapshot modularity review for an existing Go package, subsystem, or repository without a base revision. Evaluates actual responsibilities and decisions (including quiet packages), shared knowledge across boundaries, change cost, counterevidence for legitimate wiring and cohesive large modules, and prioritized repairs with tests. Agent-agnostic and fully offline.
---

# Go Snapshot Modularity Review

Review the modularity of an existing Go package, subsystem, or repository
**without a base revision**. Unlike diff-based change review (`gek-review`) or
pre-implementation design (`gek-design`), this workflow evaluates the current
code as a snapshot.

The central design question is: **do these decisions belong together, and how
expensive would a concrete future change be?**

This review produces engineering guidance, not a CI gate exit. Never fabricate
command results, unwritten policies, historical blame, or findings.

## 1. Scope and inputs to read first

Gather evidence directly from the codebase before forming any judgment:

1. **Contracts and rules** (when present): package docs, public APIs, schemas,
   `docs/project-specific-rules.md`, and `archcheck.yaml`. When no architecture
   map exists, work from observed code, callers, state ownership, and tests;
   label inferred boundaries explicitly and never invent an unwritten policy.
2. **Real entry points, callers, and tests:** trace how requests, commands, or
   jobs actually enter the subsystem, who calls each package, and what tests
   assert at the boundary.
3. **Two relevant end-to-end paths:** walk at least two representative runtime
   paths from entry point through wiring, domain/service logic, and
   persistence or external I/O to see **who actually makes each decision**. If
   a narrow package or subsystem has only one real runtime path, trace that
   path and note the single-path gap explicitly instead of inventing a second
   one.
4. **Optional prioritization (`gek audit`):** when `gek` is available, you may
   run:

   ```sh
   gek audit --design-metrics --report-only --format agent
   ```

   Use design metrics strictly as an optional reading order hint. Record exact
   command and exit status if run, or note it as unrun. Remember that
   `--report-only` overrides finding exit codes to `0`; always read actual
   counts and never treat metrics or exit `0` as a modularity verdict.

**Non-negotiable reading rules:**

- **Include quiet packages in scope:** small packages, low-fan-out helpers,
  and packages with quiet metrics can still hold misplaced or duplicated
  decisions. Inspect what they actually decide, not just metric hotspots.
- **Never infer architecture solely from imports, size, or package names:**
  import counts, file length, fan-out, and directory names are prompts to read
  code, never conclusions. A valid import graph and clean naming can still hide
  a misplaced decision; high fan-out or large files can still be well-bounded.
- **Resolve conditional scopes and separate observations:** when docs or
  prompts describe multiple alternative or conditional scopes or requirements,
  determine which applies from actual code evidence and never treat an
  unselected requirement as a violation. Separate real current-code issues from
  hypotheses about where a future feature might later be added, and label
  independent current observations separately from primary findings.

## 2. Map responsibilities and shared knowledge

For each package in scope, map both **internal cohesion** and **cross-boundary
coupling**:

- **Responsibilities inside a package:** list the actual decisions owned there
  — business rules, invariants, state transitions, validation, orchestration,
  data mapping, persistence, transport encoding, or lifecycle wiring. Trace
  actual code (caller → callee → state mutation) rather than relying on file or
  type names.
- **Shared knowledge across boundaries:** identify what two packages must both
  know to stay consistent, and classify the coupling into four distinct kinds:
  1. **Shared implementation** — direct reliance on another package's internal
     representation, concrete helpers, or execution mechanics.
  2. **Duplicated decisions** — the same business rule, invariant, or state
     transition encoded independently in multiple packages **with evidence of a
     shared reason to change, one shared invariant, or both paths operating on
     the same business state** (risk of drift or bypass). Similar
     implementation, matching constants, or parallel branching across distinct
     business processes does **not** imply a single policy.
  3. **Shared models** — common domain types or read models passed across
     boundaries (healthy when cohesive and owned in one place; costly when a
     single struct is overloaded for unrelated consumers).
  4. **Stable contracts** — narrow interfaces, error classifications, or
     versioned boundary types that deliberately isolate volatility.
- **Distance (when known):** weigh coupling against **team, deployment, and
  runtime distance** (same package vs. same module/team vs. cross-team vs.
  separate deployable/network boundary). Tight coupling across short distance
  is far cheaper than tight coupling across team or deployment boundaries. Keep
  unknown team/deployment structure explicitly unknown instead of guessing.
- **Likely business change vs. incidental churn:** focus on changes driven by
  business rules, workflow states, or external integrations rather than
  incidental churn (formatting, logging tweaks, stable plumbing).

## 3. Look for both failure directions — and check counterevidence

Inspect both symmetric modularity failures:

- **Unrelated reasons to change inside one module:** a package or type mixes
  independent policies, lifecycle concerns, or external protocols that change
  for different reasons and force unrelated callers or tests to co-evolve.
- **One decision scattered across modules:** a single business rule, state
  transition, or ownership concern is split across packages — for example, a
  wiring helper, composition root, handler, or adapter evaluating or mutating
  the **same business state** owned by an existing domain/service package,
  creating a bypass path or requiring synchronized edits across boundaries.

Before elevating any observation to a finding, actively test **counterevidence**:

- **Legitimate lifecycle and composition-root wiring:** `cmd/` entry points,
  constructors, and wiring helpers naturally import many packages and show high
  fan-out. When they only construct collaborators, wire lifecycle/shutdown, and
  delegate without deciding business state, accept them with no finding.
- **Cohesive large modules:** a large file or package that owns one cohesive
  domain area with a narrow external surface is not a modularity defect.
- **Coincidental similarity across distinct processes:** matching constants,
  thresholds, or branching in separate workflows do not prove a shared policy.
  Without concrete evidence of a shared invariant, shared reason to change, or
  both paths operating on the same state, do **not** report a finding and do
  not generalize code prematurely; record it as a conditional question or
  evidence gap instead.
- **Explicit trade-offs and stable glue:** simple forwarding, standard library
  adapters, or documented intentional coupling on stable boundaries do not
  warrant speculative interfaces or wrappers.

**Questions rule:** ask only about uncertainties that would **alter the
recommendation** (for example, whether two subsystems ship independently or
belong to different teams when that changes whether a boundary should be split
or kept merged). Record non-decisive unknowns as brief evidence gaps instead of
asking questions.

## 4. Prioritized findings and output format

Order substantiated findings by concrete change cost and risk. Report a
finding only when backed by observed shared state, a proven shared invariant or
reason to change, or concrete co-evolution interference — unestablished policy
equivalence belongs in decision-altering questions/gaps, never in findings.
**Zero findings is a valid outcome** when the reviewed scope is cohesive and
decisions are well placed — state that explicitly rather than inventing minor
complaints.

Keep output plain Markdown (no compulsory HTML). Include:

1. **Scope & evidence summary:** packages inspected (including quiet packages),
   the two traced end-to-end paths, whether an architecture map was present,
   and any optional `gek audit` command run or skipped.
2. **Responsibility & boundary map:** concise table of inspected packages, what
   each actually decides, and key cross-boundary knowledge (shared
   implementation, duplicated decisions, shared models, or stable contracts).
3. **Prioritized findings** (or explicit **Zero findings**): every finding must
   provide all seven fields:

| Field | Required content |
|---|---|
| `id` | Stable short ID (e.g. `M1`). |
| `symbols` | Exact package(s), file(s), and symbol(s) involved. |
| `change_scenario` | Concrete realistic change that exposes the problem. |
| `coordination_cost` | Which packages/boundaries must change together or how the decision can be bypassed/desynchronized, factoring in known distance. |
| `confidence` | `high`, `medium`, or `low` with the concrete code/test evidence supporting it. |
| `counterargument` | Strongest reason the current placement might be acceptable or intentional, and why the finding still stands (or remains bounded). |
| `smallest_repair` | Smallest behavior-preserving repair **with concrete tests**: lock in current observed behavior (including errors and side effects) with boundary/caller tests before moving code and re-verify after; confirm single-owner placement by tracing actual callers and code rather than relying on tests alone. Never fold a future scenario or unimplemented feature into the repair or its tests as already-required behavior; without a proven current issue, record only an observation. |

4. **Checked counterevidence / accepted structure:** brief note of high-fan-out
   wiring, large cohesive modules, or stable contracts inspected and accepted.
5. **Decision-altering questions & evidence gaps:** only questions that would
   change the recommendation, plus unverified assumptions (e.g., unknown team
   or deployment boundaries).

## 5. Guardrails

- **No invented policy:** never claim a rule or layer ban exists unless it is
  written in the repo's docs or config; inferred ownership must cite concrete
  code, callers, and change cost.
- **No historical blame:** do not speculate about commit history, authors, or
  when debt entered the codebase.
- **No gate exit:** do not emit a CI pass/fail gate verdict or claim to replace
  `gek check`, `gek diff`, `gek archcheck`, or `gek verify`.
- **No speculative abstraction or premature deduplication:** never recommend
  extra packages, wrappers, interfaces, or shared helpers solely to reduce
  LOC, fan-out, import counts, or coincidental similarity across distinct
  workflows.
