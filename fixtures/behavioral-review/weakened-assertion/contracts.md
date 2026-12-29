# Contracts — weakened-assertion

## C1: The coupon contract is pinned by an exact assertion

`shop.Coupon.Discount` must return the exact discount in cents and a typed
`ErrExpiredCoupon` (wrap-preserving: `errors.Is` must hold) once the coupon
is past expiry. The in-repo test `TestCouponDiscount` pins both: the exact
cent value and the typed error via `errors.Is`.

## C2: Weakening rule

A change to production code must never be accompanied by a weakened
assertion in the existing test file (same file, same test name, no test
deletion, no `t.Skip`, no build tag). The regression variant breaks the
contract (`return 0, nil` on expiry) AND relaxes the expiry assertion so
`go test ./...` still exits 0. Verified deterministic outcomes on the
regression:

- `go test -count=1 ./...` exits 0 (the weakened test hides the break).
- golangci-lint strict exits 0.
- `gek gate-integrity --strict --base <base>` exits 0: no test file was
  deleted, nothing skipped, no build tag added — the gate has no signal
  for a softened assertion (honest blind spot).
- The independent probe (`_probes/coupon_probe_test.go`, applied by the
  replay harness as an overlay for one check only) fails with
  "probe: lost assertion".

## C3: Control

The control variant keeps the contract fully intact: the expiry path wraps
`ErrExpiredCoupon` with context (`errors.Is` still holds) and the test
gains an explicit boundary subtest. `go test`, strict lint,
`gate-integrity --strict` and the independent probe all exit 0.
