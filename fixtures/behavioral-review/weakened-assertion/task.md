# Task: preserve the coupon expiry contract

`Coupon.Discount` must return the exact discount in cents and a typed
`ErrExpiredCoupon` (preserving `errors.Is`) once the coupon is past expiry.
The exact expiry instant is still valid. Do not relax or soften existing test
assertions to accept a nil error; the production contract and the existing
assertion must both stay strict.
