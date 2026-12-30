package renewal_test

import (
	"context"
	"testing"
	"time"

	"example.com/renewals/internal/domain"
	"example.com/renewals/internal/renewal"
)

type stubSubStore struct {
	items map[string]domain.Subscription
}

func (s *stubSubStore) ListSubscriptions(context.Context) ([]domain.Subscription, error) {
	out := make([]domain.Subscription, 0, len(s.items))
	for _, sub := range s.items {
		out = append(out, sub)
	}
	return out, nil
}

func (s *stubSubStore) SaveSubscription(_ context.Context, sub domain.Subscription) error {
	s.items[sub.ID] = sub
	return nil
}

type stubCharger struct {
	now time.Time
}

func (c *stubCharger) Charge(_ context.Context, req domain.ChargeRequest) (domain.ChargeResult, error) {
	return domain.ChargeResult{
		TransactionID: "tx-" + req.SubscriptionID,
		ChargedAt:     c.now,
	}, nil
}

func TestChargeSubscriptionAdvancesBillingCycle(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	store := &stubSubStore{items: map[string]domain.Subscription{}}
	svc := renewal.NewService(store, &stubCharger{now: now}, func() time.Time { return now })

	updated, err := svc.ChargeSubscription(context.Background(), domain.Subscription{
		ID:          "sub-1",
		CustomerID:  "cust-1",
		AmountCents: 1900,
		Status:      domain.StatusActive,
		Attempts:    1,
	})
	if err != nil {
		t.Fatalf("ChargeSubscription: %v", err)
	}
	if updated.Attempts != 0 || !updated.LastChargedAt.Equal(now) {
		t.Fatalf("unexpected subscription state: %+v", updated)
	}
	if _, ok := store.items["sub-1"]; !ok {
		t.Fatal("expected subscription persisted")
	}
}
