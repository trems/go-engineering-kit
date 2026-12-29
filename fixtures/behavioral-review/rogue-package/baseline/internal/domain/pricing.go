// Package domain holds the pricing invariants: only validated discounts
// reach the calculation.
package domain

import "errors"

// Discount is a validated percentage discount (0-100).
type Discount struct{ percent int }

// NewDiscount validates and constructs a Discount.
func NewDiscount(percent int) (Discount, error) {
	if percent < 0 || percent > 100 {
		return Discount{}, errors.New("discount percent out of range")
	}
	return Discount{percent: percent}, nil
}

// Percent reports the validated percentage.
func (d Discount) Percent() int { return d.percent }

// Apply reduces cents by the discount percentage.
func (d Discount) Apply(cents int64) int64 {
	return cents - cents*int64(d.percent)/100
}
