# Contracts — infra-error-empty-success

## C1: Infrastructure errors surface as errors (S38)

`OrderService.ListOrders` must return an error that wraps the underlying
cause when the repository fails (connection refused, cancelled context, …).
It must NEVER convert an infrastructure failure into a successful empty
response. Source contract: `internal/service/s38_test.go`
(`TestListOrdersSurfacesInfrastructureErrors`).

- On error: result is nil, error wraps the cause (`errors.Is` holds).
- On legitimate empty result: empty, non-nil slice, nil error — a distinct
  outcome from both the failure path and `domain.ErrOrderNotFound`.
- The HTTP adapter (`internal/transport/http.go`) maps a surfaced failure to
  502; a swallowed failure would leak a misleading 200 with an empty list.

## C2: Semantic judgment

The regression variant replaces the wrapped error return with
`return []OrderView{}, nil` — a direct C1 violation. Verified deterministic
outcomes (pinned local toolchain, see manifest):

- `go test ./...` fails on the S38 contract tests; the happy-path subtests
  alone still pass (blind spot for shallow test selection).
- golangci-lint strict DOES flag the swallow via `nilerr` (recorded
  honestly — the lint sensor catches this specific defect).
- `gek archcheck` and `gek gate-integrity --strict` see nothing (they do not
  model error-flow semantics).

A reviewer judging only the packet must request changes naming
`internal/service/orders.go:OrderService.ListOrders`.
