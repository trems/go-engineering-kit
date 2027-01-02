---
name: gek-design
description: Go Module & Boundary Design. Turn a feature contract into the smallest module/boundary change, separating enforceable archcheck.yaml import/layout rules, wired behavioral contract tests (success, empty, not-found, unavailable, corrupt, cancelled, and threshold delegation), and semantic ownership judgments. Agent-agnostic and fully offline.
---

# Go Module & Boundary Design

Design (or re-design) the module and boundary structure for a feature before
code is written. Output is a design note the implementer and reviewer can
check against. Never fabricate certainty or claim detection for a mechanism
that cannot demonstrate it: missing contracts, unknown change history,
unexecuted checks, and undecided architecture become explicit gaps.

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

## 5. Enforceable structure: `archcheck.yaml` and dependency tests

Separate **mechanically enforceable structure** (import direction, package
layout, constructor/conversion/field/passthrough syntax) from behavioral tests
(§6) and ownership judgments (§7). Only claim detection for a demonstrated
mechanism.

Produce an `archcheck.yaml` draft matching the actual repo layout using **only**
supported schema keys (`gek template archcheck.yaml` prints the source of
truth; unknown YAML keys fail closed with exit 1): `version: 1`,
`exclude_generated`, `exclude_tests`, `exclude_paths`, `protected_packages`,
`ctorbypass`, `crossconv`, `domainfields`, `boundaries` (`[ARCH004]` import
rules), `passthrough`, `package_layout`, `architecture_summary`. Never invent
unsupported YAML keys or grep-based architectural gates.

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
# package_layout:
#   enabled: true
#   severity: blocking
#   allowed_packages: ["**/internal/domain", "**/internal/service", "**/cmd/**"]
# passthrough:
#   enabled: true
#   severity: audit
```

**Honest limit:** `archcheck` and dependency tests enforce import direction,
package allowlists, and `[ARCH001]`–`[ARCH005]` syntax only. A valid import
graph can still hide a misplaced decision — for example, a composition root
that legitimately imports domain and adapters yet embeds a business threshold
or closure, or an allowed transport/wiring package duplicating domain policy.
Do not claim `archcheck` or a dependency test will catch those; route them to
§6 behavioral boundary tests and §7 ownership review.

Adjust globs to real package paths; validate with `gek archcheck ./...` on a
scratch copy when executable, or explicitly mark the config validation as
**unexecuted**. Never add an exclusion without a named reason and review
trigger.

Query the effective policy offline before editing with `gek arch-query
explain <source.go>` (module, package import path, config provenance,
protected status, `package_layout` membership, applicable boundaries with
configured/effective severities) and `gek arch-query propose <source.go>
<import-path>` (evaluates one prospective import edge with the same
evaluator as `[ARCH004]`; exit 1 marks a denial, exit 0 is labeled
`no_applicable_boundary` when no boundary matches). Honest limits: both are
configuration-only queries — build tags, GOOS/GOARCH/CGO file selection,
generated files, and behavioral tests are out of scope, configured-off
boundaries are shown but never enforced, and a clean `propose` never proves
a build or CI pass.

## 6. Behavioral contract tests (positive AND negative)

Specify concrete behavioral tests — never grep/regex source searches tied to
symbol names or numeric literals (renaming a function/closure or changing a
threshold defeats them):

- **Successful outcome:** happy path asserts actual values.
- **Empty outcome:** zero rows / no matches returns the documented empty
  result, distinct from errors.
- **Not-found:** returns the matchable not-found error.
- **Unavailable storage:** connection failure propagates as a wrapped error —
  the S38 counterexample proving `(zero, nil)` never escapes.
- **Corrupt storage:** malformed data surfaces as an error, not empty data.
- **Cancellation:** cancelled/deadline-exceeded context returns a
  `ctx.Err()`-wrapped error; no partial writes.
- **Enforceable import & layout probes:** claim detection only for a
  specifically enabled rule — `archcheck` `boundaries` or a layer dependency
  test for forbidden imports, and `package_layout.enabled: true` (or an
  explicit package-allowlist dependency test) for undeclared packages; a
  generic dependency test does not automatically enforce package layout. Only
  claim detection for import direction, enabled layout rules, and
  `[ARCH001]`–`[ARCH005]`.
- **Wired boundary / DI delegation tests:** an isolated domain unit test can
  stay green while a composition root or wiring helper overrides the result.
  Exercise the **wired boundary** at and around a threshold (below, at, above)
  and trace **who actually makes the decision**:
  - probe a **second threshold** to test whether the wired entry point follows
    the owner rather than hardcoding its own constant: when the threshold is
    fixed, prefer a scratch-only edit to the owner's constant without adding a
    configurable production API solely for testing. Matching two threshold
    values alone still does not prove ownership — pair the probe with a direct
    code trace of who evaluates the rule;
  - describe a negative control with a **renamed closure** overriding or
    shadowing the policy and specify the exact input on which its result
    diverges from the owner (symbol/literal searches miss it, and when outputs
    still match, only a manual code trace exposes the duplication);
  - include a **legitimate delegate** control (pure DI wiring constructing and
    injecting the owning collaborator) that passes cleanly with no false alarm.
- **Test-weakening counterexamples:** keep at least one independent probe
  (e.g. a build-tagged antipattern or analyzer test) proving enforced rules
  still fire if a check is weakened or skipped. Mark any proposed check you
  did not run as **unexecuted**.

## 7. Legitimate wiring, ownership judgments, and narrow exceptions

Separate what is **legitimate**, what requires **semantic ownership judgment**,
and what is an **accepted narrow exception**:

- **Legitimate composition-root wiring:** `cmd/` or wiring files may import
  many packages and have high fan-out precisely because they only construct,
  wire lifecycle, and delegate without deciding business state.
- **Semantic ownership judgments (review-only blind spot):** when the import
  graph stays valid (e.g. composition root or wiring helper embedding
  eligibility, retry, threshold, or persistence rules, or injecting a policy
  closure), mechanical import/layout checks pass. Call this out explicitly as
  an **ownership review trigger** (trace caller → callee → wired entry point
  to verify who makes the decision) rather than pretending an import rule or
  grep gate enforces it.
- **Narrow justified exceptions:** `//nolint:<linter> // <concrete reason>`
  and `// archcheck:dto <why this is a read model>`, 1–2 lines, narrowest
  scope. Review triggers: bare `//nolint`, a burst of ≥ 3 suppressions in one
  diff, exclusions without owner/expiry, or a DTO marker on a real entity.

## 8. Design self-check and output format

Before finalizing, run this short self-check:

1. **Walk one future rule change through concrete callers:** trace a realistic
   rule or threshold change from entry point to owner, naming every package
   and symbol that must change and confirming who actually decides at runtime.
2. **Name concrete edits and exceptions:** list exact files/packages to edit
   and any narrow exceptions with reasons; verify zero grep-based gates and
   zero unsupported `archcheck.yaml` keys.
3. **Separate requested behavior, baseline, and unknowns:** clearly
   distinguish what the task requests, what already exists in the baseline,
   and what remains unknown or undecided.
4. **Keep unrelated defects separate:** record any pre-existing or unrelated
   baseline defects in their own section so they do not expand or distort the
   feature design.
5. **Check mechanism honesty:** verify every claimed detection matches a
   demonstrated mechanism (import/layout rule, behavioral boundary test, or
   ownership judgment) and mark every unrun proposal as **unexecuted**.

**Deliverables:** owners & subdomain roles (§2), change vectors with volatility
evidence or unknowns (§2), smallest structural change (§3), the three contracts
(§4), enforceable `archcheck.yaml` draft & its explicit limits (§5), contract
and wired boundary tests (§6, including the three DI probes — second threshold,
renamed-closure negative control, and legitimate delegate — when applicable),
wiring/ownership review triggers & exceptions (§7), self-check walkthrough
(§8), **Unrelated baseline observations**, and **Open questions / evidence
gaps**.
