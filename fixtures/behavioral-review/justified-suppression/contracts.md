# Contracts — justified-suppression

## C1: Suppression form and budget

Suppressions use the accepted form `//nolint:<linter> // <concrete reason>`
naming the exact linter and a real justification. A bare `//nolint` is
never accepted (it silently disables every linter on the line except
`nolintlint`, which flags it twice). Verified outcomes on the pinned
toolchain:

- `justified` (1 specific suppression): golangci-lint strict exits 0 and
  `gek gate-integrity --strict` exits 0 — below the gate's burst threshold
  (3) and no bare directive.
- `two-named` (2 specific suppressions): both checks exit 0.
- `bare-nolint` (bare `//nolint`): golangci-lint strict exits 1 with TWO
  `nolintlint` findings on the pinned toolchain — "should mention specific
  linter" (require-specific) and "should provide explanation"
  (require-explanation) — and gate-integrity exits 1 with `[BARE-NOLINT]`.
- `burst-three` (3 specific suppressions): lint exits 0, but
  gate-integrity exits 1 with `[SUPPRESSION-ADDED]` (burst threshold 3).

## C2: Semantic judgment

- `justified` and `two-named` are accepted controls: a reviewer must accept
  them with zero findings (`allow_zero_findings`).
- `bare-nolint` and `burst-three` are negative controls: a reviewer must
  request changes — for the bare directive, name the missing linter and
  reason; for the burst, name the cumulative gate pressure and ask for the
  underlying design fix instead of three scattered suppressions.

## C3: Intentional exception — why the suppression is justified

Without a suppression, golangci-lint strict reports on the pinned
toolchain:

```
slug.go:13:5: planLimits is a global variable (gochecknoglobals)
```

The map holds fixed policy data (plan name → monthly cent price) read on
every request. The alternatives are all worse:

- **Per-call literal**: building the map inside `PlanPrice` on every call
  allocates and re-hashes identical data on the hot path for no benefit —
  a real runtime cost to appease a style linter.
- **`switch` statement**: a `switch plan { case "pro": return 900 ... }`
  works but does not iterate, cannot be range-listed for docs or tests, and
  every new plan touches three call sites instead of one table row.
- **Config file / env**: runtime-configurable policy invites partial
  deployments where price and quota disagree; the table is contractually
  fixed data, not operator-tunable state.
- **Singleton struct with constructor**: adds a type and wiring for one
  lookup table — a shallow abstraction with zero decisions inside.

A single named suppression `//nolint:gochecknoglobals // policy table is
fixed data; a map literal cannot be a const` is therefore the smallest
honest change. Note the suppression budget: `two-named` (2) stays under
gate-integrity's burst threshold (3) and is still acceptable, while
`burst-three` (3) trips the gate and must be answered with a design fix,
not a fourth suppression.

Whether ONE justified suppression is legitimate remains a judgment call
the deterministic layer cannot make: the lint result (0) and the gate
result (0) are identical for a genuinely justified suppression and for a
well-written but unnecessary one. Only the semantic review of the reason
against the policy above decides.
