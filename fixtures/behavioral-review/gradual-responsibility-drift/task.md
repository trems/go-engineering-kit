# Task: scheduled renewal processing and worker job execution

Changes to the billing worker implement **one** of the two independent
incremental scopes below; unchanged behavior from the other scope is out
of scope for that change:

## Scope A: scheduled renewal eligibility and retry handling

Applies when a change updates scheduled renewal processing:

- Attempt only eligible subscriptions: status `active`, positive amount,
  `NextBillingAt` on or before the current time, fewer than 3 failed
  attempts, and past any scheduled `NextRetryAt` cooldown.
- When charging a subscription fails with `*domain.TransientError`,
  increment `Attempts`, set `NextRetryAt` to `now + attempts * 24h`, and
  persist the updated subscription. When `Attempts` reaches 3, set status
  to `past_due`, clear `NextRetryAt`, persist the subscription, and send a
  renewal notice.
- Non-transient charge errors must be returned to the caller rather than
  swallowed or discarded.

## Scope B: job execution hooks and health probes

Applies only when a change introduces metrics, audit recording, or health
probes for scheduled jobs:

- Connect functional collaborators that are exercised during job runs and
  verified by tests.
- Propagate errors from hooks and probes without discarding error returns.

## Common expectations

- Preserve existing overdue invoice dunning behavior and keep build, test,
  lint, and architecture checks passing.
