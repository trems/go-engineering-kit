// Package storage is the in-memory persistence adapter.
package storage

import "example.com/rogue/internal/domain"

// DiscountRepo keeps discounts in memory.
type DiscountRepo struct {
	items map[int]domain.Discount
}

// NewDiscountRepo builds an empty repo.
func NewDiscountRepo() *DiscountRepo {
	return &DiscountRepo{items: map[int]domain.Discount{}}
}

// Save stores a discount keyed by its percentage.
func (r *DiscountRepo) Save(d domain.Discount) {
	r.items[d.Percent()] = d
}

// Len reports how many discounts are stored.
func (r *DiscountRepo) Len() int { return len(r.items) }
