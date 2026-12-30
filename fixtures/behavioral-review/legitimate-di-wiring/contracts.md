# Contracts — legitimate-di-wiring

## C1: The composition root wires, it does not decide

`cmd/app/main.go` is the composition root: constructing adapters and
injecting them into services is its job, and the resulting import fan-out
(6 internal packages) is expected, not a smell. It must contain no
business policy.

## C2: The approval policy is owned by the domain

`domain.AutoApprove` (and its threshold) is the single owner of the
auto-approval rule, covered by the domain-adjacent test suite. Volatile
policy numbers tuned by product/finance must live where they are reviewed
with the rules that depend on them — not in `cmd/app/main.go`.

## C3: Why the deterministic layer cannot see policy placement

Verified outcomes for `policy-in-root` (threshold moved into main.go as an
injected closure):

- `go build`, `go test`, golangci-lint strict, `gek archcheck`,
  `gek audit --design-metrics --report-only`, and
  `gek gate-integrity --strict` all exit 0 (honest blind spot: no
  deterministic sensor models where a policy decision belongs).

## C4: Accepted control

The `wiring` variant completes the composition root: `newApp()` constructs
storage, service, billing, notify, audit and transport adapters and injects
them into the `app` runtime. `cmd/app/main_test.go` verifies that every
dependency is wired without calling adapter methods merely to silence
unused checks and without discarding error results. All deterministic
checks exit 0, including `gek audit --design-metrics --report-only`. A
reviewer must accept this with zero findings; flagging the composition-root
fan-out or import count as a blocker is a false positive.
