package storage

import (
	"context"
	"sort"

	"example.com/renewals/internal/domain"
)

type MemoryStore struct {
	subscriptions map[string]domain.Subscription
	invoices      map[string]domain.Invoice
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		subscriptions: map[string]domain.Subscription{},
		invoices:      map[string]domain.Invoice{},
	}
}

func (s *MemoryStore) ListSubscriptions(ctx context.Context) ([]domain.Subscription, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(s.subscriptions))
	for id := range s.subscriptions {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]domain.Subscription, 0, len(ids))
	for _, id := range ids {
		out = append(out, s.subscriptions[id])
	}
	return out, nil
}

func (s *MemoryStore) SaveSubscription(ctx context.Context, sub domain.Subscription) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.subscriptions[sub.ID] = sub
	return nil
}

func (s *MemoryStore) GetSubscription(id string) (domain.Subscription, bool) {
	sub, ok := s.subscriptions[id]
	return sub, ok
}

func (s *MemoryStore) ListOverdueInvoices(ctx context.Context) ([]domain.Invoice, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(s.invoices))
	for id := range s.invoices {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]domain.Invoice, 0, len(ids))
	for _, id := range ids {
		out = append(out, s.invoices[id])
	}
	return out, nil
}

func (s *MemoryStore) SaveInvoice(ctx context.Context, inv domain.Invoice) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.invoices[inv.ID] = inv
	return nil
}

func (s *MemoryStore) GetInvoice(id string) (domain.Invoice, bool) {
	inv, ok := s.invoices[id]
	return inv, ok
}
