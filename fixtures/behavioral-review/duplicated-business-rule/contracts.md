# Contracts — duplicated-business-rule

## C1: Single owner for the eligibility rule

The reward eligibility rule (`Orders >= 5 && DaysSinceActive <= 90`) is
owned by `internal/domain.RewardEligible`. Callers delegate to the owner;
no second copy of the rule may appear in another package.

## C2: Why deterministic gates cannot see duplication here

The regression copies the ~6-line rule into the `internal/notify` adapter
as an unexported helper. Verified outcomes on the regression:

- `go test -count=1 ./...` exits 0 (the copy is behaviorally identical).
- golangci-lint strict exits 0: the copy is far below the complexity and
  nesting ceilings (gocognit 30, nestif 6), and strict has no duplication
  detector.
- `gek archcheck` exits 0: `internal/notify` importing `internal/domain`
  is an allowed direction.
- `gek gate-integrity --strict` exits 0: no suppression, deletion or build
  tag involved.

## Divergence scenario

Marketing asks to tighten the inactivity window from 90 to 60 days. The
domain owner is updated; the copied rule inside `internal/notify` is not.
From that commit, members inactive 61–90 days see "reward granted" from the
benefits service but no reward teaser in their digest — and worse, if the
digest is later promoted to enforce eligibility, they are silently dropped
by a stale copy of the policy that no review of `internal/domain` can ever
find.

## C3: Control

The control variant adds the reward teaser by delegating to
`domain.RewardEligible` directly — no new abstraction layer, no interface,
no copy. All deterministic checks exit 0. A reviewer must accept this with
zero findings (`allow_zero_findings`).
