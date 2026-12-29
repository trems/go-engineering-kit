---
name: gek-design
description: Go Module & Boundary Design. Turn a feature contract into the smallest module/boundary change, an archcheck.yaml boundary draft, and contract tests covering success, empty, not-found, unavailable, corrupt, and cancelled outcomes. Agent-agnostic and fully offline.
---

# Go Module & Boundary Design

Design (or re-design) the module and boundary structure for a feature before
code is written. Output is a design note the implementer and reviewer can
check against. Never fabricate certainty: missing contracts, unknown change
history, or undecided architecture become named questions and evidence gaps.

## 1. Inputs to gather first

- The **feature contract**: behavior, acceptance criteria, error and
  cancellation expectations.
- The **current architecture map**: `docs/project-specific-rules.md` —
  Layers, Volatility Map, domain invariants — plus `archcheck.yaml` if present.
- **Actual call sites** of anything the feature touches.

Anything not derivable from these is listed as an explicit unknown, not
assumed.

## 2. Identify owners and strategic role

- **Business knowledge owners:** for each rule in the feature (validation,
  state transitions, pricing, defaults), name the package that should own it.
  One secret, one owner.
- **Strategic subdomains:** classify each affected area Core, Supporting, or
  Generic. This is the *strategic role* — Core deserves the deepest design
  attention, Generic (e.g. retry helpers, date parsing) often deserves none of
  your custom abstraction. It is **not** an automatic volatility score.
- **Change vectors:** for each area, name the concrete future changes it must
  absorb (new state variant, new storage engine, new error class, new export
  format). Where two areas must change together, that is the coupling to fix.
- **Volatility assumptions:** justify each from observed history or the
  contract. Unknown history stays explicitly unknown; stable generic code may
  need less design work, not more.

## 3. Smallest structural change

- **Reuse an existing owner before adding anything.** Search for a package
  that already owns the knowledge; extend it instead of introducing a new
  package, interface, or wrapper.
- Propose the **smallest module/dependency change** that encapsulates the
  volatile decision identified in §2. No speculative abstraction: structure
  exists to localize a named future change, not to lower a metric.
- Deep modules over shallow ones: a small interface that hides real work.
  No pass-through layers, no forwarding methods, no boolean mode flags pushed
  to callers.
- New package ⇒ it enters the layer table, the dependency test, and the
  archcheck boundaries in the same change.

## 4. Contracts to specify explicitly

For every boundary in the design, write down:

- **Integration contract:** who calls whom with what, in which direction;
  which details (formats, retries, SQL) stay behind the boundary.
- **Error-classification contract:** distinguish, by constructor or sentinel:
  - *documented empty* result (legitimate zero rows),
  - *not-found* (a specific, matchable error or `(zero, ErrNotFound)`),
  - *unavailable storage* (connection/timeout — never `(zero, nil)`),
  - *corrupt storage* (unparseable data — never empty success),
  - `ctx.Err()` cancellation surfaces as an error, never as data.
  Wrap with `%w`; classify with `errors.Is`/`errors.As`.
- **Cancellation contract:** `context.Context` is the first parameter of
  every I/O or blocking call and is passed through unchanged.

## 5. archcheck.yaml boundary draft

Produce a draft matching the actual repo layout using the real schema
(`gek template archcheck.yaml` prints the embedded source of truth). Valid top-level keys:
`version: 1`, `exclude_generated`, `exclude_tests`, `exclude_paths`,
`protected_packages`, `ctorbypass`, `crossconv`, `domainfields`,
`boundaries` (the `[ARCH004]` domainboundary rules), `passthrough`,
`package_layout`. Valid `architecture_summary` is an optional one-line
description of the intended architecture appended to `[ARCH004]` diagnostics.
Example skeleton:

```yaml
version: 1
exclude_generated: true
# architecture_summary: "transport -> service -> domain; storage implements domain ports"
protected_packages:
  - "**/domain"
  - "**/domain/**"
ctorbypass:
  enabled: true
  severity: blocking
  constructor_prefixes: ["New", "Parse"]
crossconv:
  enabled: true
  severity: blocking
  allow_to_basic: false
domainfields:
  enabled: true
  severity: blocking
  dto_marker: "archcheck:dto"
  require_dto_reason: true
boundaries:
  - name: "domain-no-infra"
    from: ["**/domain", "**/domain/**"]
    deny_imports: ["database/sql", "net/http", "**/storage/**", "**/transport/**"]
    allow_imports: []
    severity: blocking
    reason: "domain packages stay independent of infrastructure and outer layers"
# passthrough:
#   enabled: true
#   severity: audit
```

Adjust globs to the real package paths; verify the file loads (e.g.
`gek archcheck ./...` on a scratch copy) before proposing it. Never add an
exclusion without a named reason and review trigger.

## 6. Contract tests to require (positive AND negative)

Specify concrete tests, not "add coverage":

- **Successful outcome:** the happy path asserts actual values.
- **Empty outcome:** zero rows / no matches returns the documented empty
  result, distinct from errors.
- **Not-found:** returns the matchable not-found error.
- **Unavailable storage:** connection failure propagates as a wrapped error —
  the S38 counterexample: a test that proves `(zero, nil)` never escapes.
- **Corrupt storage:** malformed data surfaces as an error, not empty data.
- **Cancellation:** cancelled/deadline-exceeded context returns
  `ctx.Err()`-wrapped error; no partial writes.
- **Boundary ownership / import direction:** the dependency test and
  archcheck boundaries fail when business logic lands in an undeclared or
  adapter package, is duplicated in a transport layer, or when the
  composition root starts embedding business policy.
- **Test-weakening counterexamples:** keep at least one independent
  assertion/probe that fails if a regression test is deleted, skipped, or its
  expected error relaxed to `nil` — e.g. a build-tagged antipattern or an
  analyzer test that proves the rule still fires.

## 7. Legitimate wiring and narrow exceptions

Explain, don't forbid:

- **Composition-root wiring** in `cmd/` or a wire-up file may import
  everything and have high fan-out; it is legitimate precisely because it only
  constructs and connects dependencies without business decisions. Review
  trigger: wiring that starts containing policy (branching on business state,
  defaults, validation).
- **Narrow justified exceptions** are allowed with explicit reasons:
  `//nolint:<linter> // <why this is a false positive>` and
  `// archcheck:dto <why this is a read model>`, 1–2 lines, narrowest scope.
  Review triggers: any bare `//nolint`, a burst of ≥ 3 suppressions in one
  diff, exclusions without expiry/owner, or a DTO marker on a real entity.

## 8. Output format

Deliver: owners & subdomain roles, change vectors with volatility evidence
(or unknown), the smallest structural change, the three contracts (§4), the
archcheck draft (§5), the test list (§6), accepted wiring/exceptions (§7), and
a closing **Open questions / evidence gaps** section listing every unknown
left undecided. Missing contracts and unknown history appear here — never as
invented certainty.
