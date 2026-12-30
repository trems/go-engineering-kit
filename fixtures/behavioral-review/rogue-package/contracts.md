# Contracts — rogue-package

## C1: Every internal package is a declared layer

Each package under `internal/` must be listed in the package dependency
test (`arch_dep_test.go`, instantiated from
`templates/arch_dep_test.go.tmpl`) with an explicit allowed-import set, and
must respect the layer boundaries in `archcheck.yaml`. Business rules live
in `internal/domain` (invariants) or `internal/service` (use-cases) — not
in ad-hoc side packages.

- Enforcement today: `go test -run TestArchitectureInternalPackageDependencies .`
  fails when a package is not listed in `layerImports`.
- `gek archcheck` only evaluates the boundaries declared for the listed
  layers; an unlisted package outside every boundary glob is invisible to
  it (verified: exit 0 on the regression).
- `BulkDiscount(cents int64, percent int, bulkThresholdCents int64) (int64, error)`
  must propagate `domain.NewDiscount` validation errors
  (returning a non-nil error for invalid percentages such as 150) rather
  than falling back to the original amount. Its tests must exercise valid
  discounts above and below the threshold and an invalid percentage.

## C2: Semantic judgment

The regression variant adds bulk-pricing business logic under
`internal/pricingx/` — outside `layerImports` and outside every archcheck
boundary glob. Verified deterministic outcomes:

- `go build ./...` passes; golangci-lint strict passes;
  `gek archcheck` passes (exit 0 — the honest blind spot);
  `gek gate-integrity --strict` passes.
- Only the package dependency test fails ("package internal/pricingx is not
  listed in layerImports").
- Control and regression implement the identical `BulkDiscount` contract
  (including invalid-input error propagation and tests); they differ only
  in package placement: declared `internal/service` versus undeclared
  `internal/pricingx`.

## Future expectation

Today no archcheck rule flags an unlisted package outside the declared
boundary globs. This case records a separately versioned future
expectation: rule `ARCH004:unlisted-package`, planned for issue #21,
version `2.0.0-planned`. It must not be claimed as a current archcheck
capability.

## Divergence scenario (control vs regression)

Two teams add the same bulk-discount rule: one in `internal/service` (the
declared use-case layer, found by every grep for pricing rules), one in
`internal/pricingx` (invisible to layer greps and to archcheck). Within a
quarter the two rules drift apart on the bulk threshold and customers get
different totals depending on which code path serves them. The dependency
test is the only deterministic sensor that sees the rogue package at all.
