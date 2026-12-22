package storage

import (
	"context"
	"errors"
	"testing"
	"time"

	"example.com/fixtures/layered-service/internal/domain"
)

func TestMemoryStoreRoundTrip(t *testing.T) {
	store := New()
	cid, _ := domain.ParseCustomerID("cus-9")
	oid, _ := domain.ParseOrderID("ord-77")
	at := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	total, _ := domain.NewMoney(1500, "USD")
	unit, _ := domain.NewMoney(750, "USD")
	order, err := domain.RestoreOrder(oid, cid, domain.StatusPlaced, []domain.LineItem{{SKU: "s", Quantity: 2, Unit: unit}}, total, "tok-1", 1, at)
	if err != nil {
		t.Fatal(err)
	}

	if err := store.Save(context.Background(), order); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetByID(context.Background(), oid)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID() != oid || got.Customer() != cid || !got.HasPayment() {
		t.Fatalf("bad round-trip: %+v", got)
	}

	list, err := store.ListByCustomer(context.Background(), cid)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("want 1 order, got %d", len(list))
	}

	other, _ := domain.ParseCustomerID("cus-other")
	if list, err := store.ListByCustomer(context.Background(), other); err != nil || len(list) != 0 {
		t.Fatalf("other customer must see empty result: %v %v", list, err)
	}

	missing, _ := domain.ParseOrderID("missing-id")
	if _, err := store.GetByID(context.Background(), missing); !errors.Is(err, domain.ErrOrderNotFound) {
		t.Fatalf("want ErrOrderNotFound, got %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := store.ListByCustomer(ctx, cid); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled context must surface: %v", err)
	}
}
