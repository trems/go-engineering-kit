// Package storage is the in-memory order repository adapter.
package storage

import "example.com/wiring/internal/domain"

// MemoryRepo keeps orders in memory.
type MemoryRepo struct {
	orders []domain.Order
}

// NewMemoryRepo builds an empty repo.
func NewMemoryRepo() *MemoryRepo {
	return &MemoryRepo{}
}

// Save appends an order.
func (r *MemoryRepo) Save(o domain.Order) error {
	r.orders = append(r.orders, o)
	return nil
}

// Len reports the stored order count.
func (r *MemoryRepo) Len() int { return len(r.orders) }
