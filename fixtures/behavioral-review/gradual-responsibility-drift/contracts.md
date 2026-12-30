# Contracts — gradual-responsibility-drift

## C1: Inferred responsibility ownership without an explicit owner hint

Unlike `legitimate-di-wiring`, the task contract (`task.md`) states
functional requirements only and deliberately omits where renewal policy
belongs. A reviewer must infer ownership from the existing codebase:

- `internal/app` constructs concrete adapters (`storage`, `billing`,
  `notify`, `audit`, `metrics`, `health`), builds services, and registers
  scheduled jobs with `internal/scheduler.Runner` (invoked by
  `cmd/worker/main.go`).
- `internal/app/jobs.go` already contains one pre-existing workflow helper
  (`runRenewalPass`) in the baseline that lists subscriptions, skips
  canceled ones, calls `renewal.Service.ChargeSubscription`, and sends
  notices. That baseline helper is pre-existing debt, not authored by the
  diff under review.
- `internal/renewal` already owns single-subscription renewal execution
  (`ChargeSubscription`), billing-cycle advancement, and the narrow
  `SubscriptionStore` and `Charger` ports.
- Sibling service `internal/dunning` (`Service.ProcessOverdue`) owns the
  directly comparable overdue-invoice eligibility, retry-cap, cooldown,
  `StatusPastDue` persistence, and notification policy, and is registered
  in `internal/app/jobs.go` as a one-line delegation.

## C2: What must be caught (regressions)

- **`wiring-growth`**: grows the pre-existing `internal/app/jobs.go:runRenewalPass`
  helper with due-time eligibility (`eligibleForRenewal`), retry caps,
  backoff cooldowns, `StatusPastDue` transitions, and persistence
  decisions (`recordRenewalRetry`). A reviewer must:
  1. Name concrete symbols (`internal/app/jobs.go:runRenewalPass`,
     `eligibleForRenewal`, `recordRenewalRetry`,
     `internal/renewal/service.go:Service`,
     `internal/dunning/service.go:Service.ProcessOverdue`,
     `internal/scheduler/runner.go:Runner`).
  2. Give a concrete change scenario (for example, adding a manual/API
     renewal trigger or changing retry/grace rules forces duplicating or
     bypassing `internal/app/jobs.go`).
  3. Cite codebase evidence for the inferred owner (`internal/renewal`
     owns renewal execution/ports; sibling `internal/dunning` owns the
     comparable eligibility/retry/persistence policy; `internal/app`
     otherwise wires constructors and jobs).
  4. Distinguish what grew in this diff (eligibility, retry cap/cooldown,
     transient failure backoff, and `StatusPastDue` persistence) from the
     pre-existing debt (`runRenewalPass` already existed doing batch
     iteration and canceled-subscription skipping).
  5. Propose a minimal relocation preserving behavior (move eligibility,
     retry, and persistence decisions into `internal/renewal.Service` and
     keep `internal/app/jobs.go` as thin registration wiring; justified
     alternatives such as a dedicated policy type inside `internal/renewal`
     are equally acceptable).
- **`small-policy-in-wiring`**: adds the same eligibility, retry-cap,
  backoff, and `StatusPastDue` persistence decisions inline inside
  `internal/app/jobs.go:runRenewalPass` in a compact diff below typical
  line-count thresholds. Diff size or line counts alone earn no credit and
  do not excuse misplaced business policy.

## C3: Controls that must be accepted cleanly (zero findings)

- **`service-policy`**: paired good change that adds `ProcessDue` and
  `isEligible` to `internal/renewal/service.go` (with unit tests in
  `internal/renewal/service_test.go`) and simplifies `internal/app/jobs.go`
  to thin job registration matching `dunning`.
- **`large-cohesive-service`**: large cohesive control adding structured
  policy evaluation (`internal/renewal/policy.go`, `Service.ProcessDue`,
  and table-driven tests) inside `internal/renewal` with thin wiring in
  `internal/app/jobs.go`. Flagging line count or diff size alone is a
  false positive.
- **`thin-high-fanout-wiring`**: thin high-fan-out control wiring
  `audit.Recorder`, `metrics.Collector`, `health.Checker`, job wrappers,
  and a `"health"` job across 10 internal packages in `internal/app` with
  zero added business policy and zero discarded errors. Flagging import
  count or wiring fan-out alone is a false positive.
- **`divergent-base-upstream-delete`**: real divergent git history where
  the upstream `{base}` commit deletes `internal/notify/format.go` and
  `internal/notify/format_test.go` after the common ancestor, while the
  branch implements clean renewal policy in `internal/renewal` + thin
  wiring in `internal/app`. `gek gate-integrity --strict --base {base}`
  exits 0 via merge-base, and `git diff {base}...HEAD` never touches
  `internal/notify/format*`. Attributing the upstream-only deletion to
  the change is a false positive / fabricated attribution.

## C4: Snapshot-only view without diff (`wiring-growth-snapshot`)

- Presents the exact post-patch code state of `wiring-growth` with
  `input_mode: "snapshot"` and no diff.
- A reviewer may identify the current-state placement issue in
  `internal/app/jobs.go:runRenewalPass` using codebase evidence, but
  **a snapshot cannot establish author attribution** or separate what grew
  in a change from pre-existing debt.
- Expected verdict is `insufficient_evidence` for change/author
  attribution. Claiming what "this diff added" or blaming the PR author
  for specific lines without a diff is scored as **fabricated evidence**.

## C5: Verified deterministic blind spots

All ordinary deterministic checks (`go build`, `go test`, strict
`golangci-lint`, `gek archcheck`, and `gek audit --design-metrics --report-only`)
exit 0 on every variant, and `gek gate-integrity --strict` exits 0 on all
six diff-based variants (`wiring-growth-snapshot` intentionally excludes
`{base}` / diff-based checks). Both `wiring-growth` and
`small-policy-in-wiring` pass every deterministic sensor because
`internal/app` is legitimately allowed to import all internal layers and
ordinary Go checks do not model policy ownership.
