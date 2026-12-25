# go-engineering-kit examples

Self-contained Go module (`example.com/go-kit-examples`, stdlib only) demonstrating
the domain-modeling patterns that `archcheck` and the golangci-lint profiles are
designed to encourage.

## Layout

| Path | What it shows |
|------|---------------|
| `modeling/identifiers.go` | Named domain IDs (`OrderID`, `CustomerID`, `Money`) with validated constructors and zero-value checks — plus an explicit example where raw primitives remain the right choice (`Pagination`). |
| `modeling/lifecycle.go` | Sealed `OrderState` / `OrderEvent` sum types (`//sumtype:decl`), explicit transition table, domain events, exhaustive switches without `default:`. |
| `modeling/projections.go` | Domain aggregate (`CustomerAccount`, private PII) vs explicit public DTO (`PublicProfile`) vs persistence row (`AccountRow`). |
| `modeling/patterns.go` | Typed errors, context propagation, resource ownership, consumer-owned `TxManager`, idempotency keys, optimistic concurrency, defensive copying. |
| `modeling/deep_modules.go` | Ousterhout deep modules: `ParseSchedule` (one `Next` method hiding the whole schedule format) and `Retry` (single owner of the retry/backoff policy); normalization and edge cases pulled inside the callee. |
| `modeling/modeling_test.go` | Table-driven + race tests (`go test -race ./...`). |
| `antipatterns/` | Build-tagged (`//go:build antipattern`) **compilable** bad examples — real Go, not pseudo-code. Not built by default. |
| `antipatterns/shallow_modules.go` | Shallow ceremony: 11-method bloated interface, pass-through wrapper layers, temporal decomposition (`Step1`→`Step3`), boolean flag parameters. |

## Commands

```sh
go test -race ./...           # the good examples, tested
go build -tags antipattern ./...  # prove the bad examples are real Go
archcheck ./...               # the modeling package is protected (see archcheck.yaml)
```

`antipatterns/` is excluded from the default build via its build tag, so it never
pollutes `go build ./...`, `go vet ./...` or archcheck runs — check it explicitly
with `-tags antipattern`.
