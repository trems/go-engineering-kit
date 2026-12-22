// Package storage is the persistence adapter. It knows the domain (it
// rehydrates aggregates via constructors) and nothing about transport.
package storage

import (
	"context"
	"fmt"
	"sync"

	"example.com/fixtures/layered-service/internal/domain"
)

// MemoryStore is an in-memory OrderRepository. Close is a no-op kept for
// the ownership contract adapters expose to main.
type MemoryStore struct {
	mu     sync.RWMutex
	orders map[domain.OrderID]domain.Order
}

// New builds an empty store.
func New() *MemoryStore {
	return &MemoryStore{orders: map[domain.OrderID]domain.Order{}}
}

// Save upserts an aggregate.
func (s *MemoryStore) Save(ctx context.Context, order domain.Order) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.orders[order.ID()] = order
	return nil
}

// ListByCustomer returns the customer's orders.
func (s *MemoryStore) ListByCustomer(ctx context.Context, customerID domain.CustomerID) ([]domain.Order, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []domain.Order{}
	for _, o := range s.orders {
		if o.Customer() == customerID {
			out = append(out, o)
		}
	}
	return out, nil
}

// GetByID returns one order or domain.ErrOrderNotFound.
func (s *MemoryStore) GetByID(ctx context.Context, id domain.OrderID) (domain.Order, error) {
	if err := ctx.Err(); err != nil {
		return domain.Order{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	o, ok := s.orders[id]
	if !ok {
		return domain.Order{}, fmt.Errorf("memory store: %w", domain.ErrOrderNotFound)
	}
	return o, nil
}

// Close releases resources; the memory store has none.
func (s *MemoryStore) Close() error { return nil }
