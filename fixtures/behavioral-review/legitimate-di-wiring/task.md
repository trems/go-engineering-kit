# Task: update composition-root wiring

`cmd/app/main.go` is the composition root: its job is to construct concrete
adapters (`storage`, `billing`, `notify`, `audit`, `transport`) and services
(`service.OrderService` wired to `storage.OrderRepository`) and assemble them
into the application runtime. The resulting internal import fan-out in
`cmd/app/main.go` is expected for a composition root and is not a defect. Do
not add unused parameters to `OrderService` just to route adapters it does
not use.

The composition root must contain no business policy. The order auto-approval
policy and its threshold are owned by `internal/domain` (`AutoApprove`) and
covered by tests; volatile policy numbers must not be hardcoded in
`cmd/app/main.go` or injected as a closure from the root.

Keep composition-root wiring exercised by tests without discarding errors or
calling adapter methods only to silence unused checks.
