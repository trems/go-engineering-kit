// Package service implements the checkout use-case on top of the domain.
package service

import "example.com/rogue/internal/domain"

// Pricer computes discounted totals through the domain owner.
type Pricer struct{}

// Total applies a validated discount to a gross amount.
func (Pricer) Total(cents int64, percent int) (int64, error) {
	d, err := domain.NewDiscount(percent)
	if err != nil {
		return 0, err
	}
	return d.Apply(cents), nil
}
