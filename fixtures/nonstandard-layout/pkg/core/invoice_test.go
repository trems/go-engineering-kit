package core

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestNewInvoiceValidation(t *testing.T) {
	at := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	id, err := NewInvoiceID("inv-2026-0001")
	if err != nil {
		t.Fatal(err)
	}
	customer, err := NewCustomerRef("cus-8899")
	if err != nil {
		t.Fatal(err)
	}

	inv, err := NewInvoice(id, customer, 9900, "EUR", at)
	if err != nil {
		t.Fatal(err)
	}
	if inv.ID() != id || inv.Customer() != customer || inv.AmountCents() != 9900 {
		t.Fatalf("bad invoice: %+v", inv)
	}

	bad := []struct {
		name string
		fn   func() error
	}{
		{"bad id", func() error { _, err := NewInvoice("x", customer, 1, "EUR", at); return err }},
		{"bad customer", func() error { _, err := NewInvoice(id, "y", 1, "EUR", at); return err }},
		{"negative amount", func() error { _, err := NewInvoice(id, customer, -1, "EUR", at); return err }},
		{"bad currency", func() error { _, err := NewInvoice(id, customer, 1, "eur", at); return err }},
	}
	for _, tt := range bad {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.fn(); err == nil {
				t.Fatal("want error")
			}
		})
	}
}

type stubReader struct {
	invoices []Invoice
	err      error
}

func (s stubReader) Find(context.Context, InvoiceFilter) ([]Invoice, error) {
	return s.invoices, s.err
}

func TestInvoiceReaderPort(t *testing.T) {
	id, _ := NewInvoiceID("inv-2026-0002")
	customer, _ := NewCustomerRef("cus-8899")
	inv, err := NewInvoice(id, customer, 100, "USD", time.Now())
	if err != nil {
		t.Fatal(err)
	}

	var reader InvoiceReader = stubReader{invoices: []Invoice{inv}}
	got, err := reader.Find(context.Background(), InvoiceFilter{Customer: customer, Currency: "USD", Limit: 10})
	if err != nil || len(got) != 1 || got[0].ID() != id {
		t.Fatalf("got %v err %v", got, err)
	}

	var empty InvoiceReader = stubReader{}
	out, err := empty.Find(context.Background(), InvoiceFilter{})
	if err != nil || len(out) != 0 {
		t.Fatalf("empty reader: %v %v", out, err)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("unreachable")
	}
}
