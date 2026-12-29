// Package shop holds the coupon contract: an expired coupon is a typed
// error, and the granted discount is an exact cent amount.
package shop

import (
	"errors"
	"time"
)

// ErrExpiredCoupon is returned when a coupon is past its expiry.
var ErrExpiredCoupon = errors.New("coupon expired")

// birthdayDiscountCents is the exact discount an active coupon grants.
const birthdayDiscountCents = 250

// Coupon grants a fixed discount until it expires.
type Coupon struct {
	expires time.Time
}

// NewCoupon builds a coupon expiring at the given instant.
func NewCoupon(expires time.Time) Coupon { return Coupon{expires: expires} }

// Discount returns the exact discount in cents, or ErrExpiredCoupon once
// the coupon has expired. now exactly at expiry is still valid.
func (c Coupon) Discount(now time.Time) (int64, error) {
	if now.After(c.expires) {
		return 0, ErrExpiredCoupon
	}
	return birthdayDiscountCents, nil
}
