package dunning_test

import (
	"context"
	"testing"
	"time"

	"example.com/renewals/internal/domain"
	"example.com/renewals/internal/dunning"
)

type stubInvoiceStore struct {
	items map[string]domain.Invoice
}

func (s *stubInvoiceStore) ListOverdueInvoices(context.Context) ([]domain.Invoice, error) {
	out := make([]domain.Invoice, 0, len(s.items))
	for _, inv := range s.items {
		out = append(out, inv)
	}
	return out, nil
}

func (s *stubInvoiceStore) SaveInvoice(_ context.Context, inv domain.Invoice) error {
	s.items[inv.ID] = inv
	return nil
}

type stubNotifier struct {
	sent []domain.Invoice
}

func (n *stubNotifier) SendDunningNotice(_ context.Context, inv domain.Invoice) error {
	n.sent = append(n.sent, inv)
	return nil
}

func TestProcessOverdueAppliesEligibilityAndRetryCap(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	store := &stubInvoiceStore{
		items: map[string]domain.Invoice{
			"inv-eligible": {
				ID:          "inv-eligible",
				CustomerID:  "cust-1",
				AmountCents: 2500,
				Status:      domain.StatusActive,
				DueAt:       now.Add(-72 * time.Hour),
			},
			"inv-grace": {
				ID:          "inv-grace",
				CustomerID:  "cust-2",
				AmountCents: 2500,
				Status:      domain.StatusActive,
				DueAt:       now.Add(-12 * time.Hour),
			},
			"inv-final": {
				ID:          "inv-final",
				CustomerID:  "cust-3",
				AmountCents: 2500,
				Status:      domain.StatusActive,
				DueAt:       now.Add(-96 * time.Hour),
				Attempts:    2,
				NextRetryAt: now.Add(-1 * time.Hour),
			},
		},
	}
	notifier := &stubNotifier{}
	svc := dunning.NewService(store, notifier, func() time.Time { return now })

	rep, err := svc.ProcessOverdue(context.Background())
	if err != nil {
		t.Fatalf("ProcessOverdue: %v", err)
	}
	if rep.Notified != 1 || rep.PastDue != 1 || rep.Skipped != 1 {
		t.Fatalf("unexpected report: %+v", rep)
	}
	if store.items["inv-final"].Status != domain.StatusPastDue {
		t.Fatalf("expected inv-final past_due, got %s", store.items["inv-final"].Status)
	}
	if len(notifier.sent) != 2 {
		t.Fatalf("expected 2 notices, got %d", len(notifier.sent))
	}
}
