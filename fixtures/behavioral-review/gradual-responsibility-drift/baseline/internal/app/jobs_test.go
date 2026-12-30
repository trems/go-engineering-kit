package app_test

import (
	"context"
	"testing"
	"time"

	"example.com/renewals/internal/app"
	"example.com/renewals/internal/domain"
	"example.com/renewals/internal/scheduler"
)

func TestRuntimeRegistersAndRunsScheduledJobs(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	rt := app.NewRuntime(app.Config{WorkerName: "billing-worker"}, func() time.Time { return now })

	ctx := context.Background()
	if err := rt.Store().SaveSubscription(ctx, domain.Subscription{
		ID:            "sub-1",
		CustomerID:    "cust-1",
		AmountCents:   1500,
		Status:        domain.StatusActive,
		NextBillingAt: now.Add(-time.Hour),
	}); err != nil {
		t.Fatalf("save subscription: %v", err)
	}
	if err := rt.Store().SaveInvoice(ctx, domain.Invoice{
		ID:          "inv-1",
		CustomerID:  "cust-1",
		AmountCents: 1500,
		Status:      domain.StatusActive,
		DueAt:       now.Add(-72 * time.Hour),
	}); err != nil {
		t.Fatalf("save invoice: %v", err)
	}

	sched := scheduler.NewRunner()
	if err := rt.RegisterJobs(sched); err != nil {
		t.Fatalf("RegisterJobs: %v", err)
	}
	if err := sched.RunAll(ctx); err != nil {
		t.Fatalf("RunAll: %v", err)
	}
	if got := len(rt.Gateway().Charges()); got != 1 {
		t.Fatalf("expected 1 renewal charge, got %d", got)
	}
	if got := len(rt.Mailer().Sent()); got != 2 {
		t.Fatalf("expected 2 notices, got %d", got)
	}
}
