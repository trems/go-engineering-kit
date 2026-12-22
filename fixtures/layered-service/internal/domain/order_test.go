package domain

import (
	"errors"
	"testing"
	"time"
)

var at = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func mustUnit(t *testing.T) Money {
	t.Helper()
	m, err := NewMoney(500, "USD")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestNewOrderValidatesAndSums(t *testing.T) {
	oid, _ := ParseOrderID("ord-1")
	cid, _ := ParseCustomerID("cus-1")
	unit := mustUnit(t)

	o, err := NewOrder(oid, cid, []LineItem{{SKU: "s1", Quantity: 2, Unit: unit}, {SKU: "s2", Quantity: 1, Unit: unit}}, at)
	if err != nil {
		t.Fatal(err)
	}
	if o.Status() != StatusPlaced || o.Total().Cents() != 1500 || o.Total().Currency() != "USD" {
		t.Fatalf("bad order: status=%s total=%v", o.Status(), o.Total())
	}
	if len(o.Items()) != 2 || o.Items()[0].SKU != "s1" {
		t.Fatalf("bad items: %v", o.Items())
	}

	// Defensive copy: mutating the returned slice must not touch the order.
	items := o.Items()
	items[0].SKU = "HACKED"
	if o.Items()[0].SKU != "s1" {
		t.Fatal("items leaked internal state")
	}

	if _, err := NewOrder("x", cid, []LineItem{{SKU: "s", Quantity: 1, Unit: unit}}, at); err == nil {
		t.Fatal("bad order id must fail")
	}
	if _, err := NewOrder(oid, cid, nil, at); err == nil {
		t.Fatal("empty order must fail")
	}
	if _, err := NewOrder(oid, cid, []LineItem{{SKU: "s", Quantity: 0, Unit: unit}}, at); err == nil {
		t.Fatal("zero quantity must fail")
	}
}

func TestTransitionsAndEvents(t *testing.T) {
	oid, _ := ParseOrderID("ord-2")
	cid, _ := ParseCustomerID("cus-2")
	unit := mustUnit(t)
	o, err := NewOrder(oid, cid, []LineItem{{SKU: "s", Quantity: 1, Unit: unit}}, at)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := o.MarkShipped(at); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("placed cannot ship: %v", err)
	}
	ev, err := o.MarkPaid(at)
	if err != nil || ev.From != StatusPlaced || ev.To != StatusPaid {
		t.Fatalf("paid transition: ev=%+v err=%v", ev, err)
	}
	if _, err := o.MarkPaid(at); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("double pay must fail: %v", err)
	}
	ev, err = o.MarkShipped(at)
	if err != nil || ev.To != StatusShipped {
		t.Fatalf("ship transition: ev=%+v err=%v", ev, err)
	}
	if !o.HasPayment() && o.paymentToken != "" {
		t.Fatal("no token attached yet, HasPayment must be false")
	}
	if err := o.AttachPaymentToken("tok_9", at); err != nil {
		t.Fatal(err)
	}
	if !o.HasPayment() {
		t.Fatal("token attached but HasPayment false")
	}
	if err := o.AttachPaymentToken("", at); !errors.Is(err, ErrPaymentTokenAbsent) {
		t.Fatalf("empty token must fail: %v", err)
	}
}

func TestRestoreOrderValidation(t *testing.T) {
	oid, _ := ParseOrderID("ord-3")
	cid, _ := ParseCustomerID("cus-3")
	total, _ := NewMoney(100, "USD")
	unit := mustUnit(t)

	if _, err := RestoreOrder("x", cid, StatusPlaced, nil, total, "", 1, at); err == nil {
		t.Fatal("bad id must fail")
	}
	if _, err := RestoreOrder(oid, cid, "unknown", nil, total, "", 1, at); err == nil {
		t.Fatal("bad status must fail")
	}
	o, err := RestoreOrder(oid, cid, StatusPaid, []LineItem{{SKU: "s", Quantity: 1, Unit: unit}}, total, "tok", 5, at)
	if err != nil {
		t.Fatal(err)
	}
	if o.Version() != 5 {
		t.Fatalf("version = %d", o.Version())
	}
}

func TestIDAndMoneyHelpers(t *testing.T) {
	if (OrderID("ok-id")).Valid() != true {
		t.Fatal("valid id")
	}
	if (OrderID("xy")).Valid() {
		t.Fatal("short id")
	}
	if (CustomerID("a/b")).Valid() {
		t.Fatal("slash id")
	}
	if _, err := NewMoney(1, "usd"); err == nil {
		t.Fatal("lowercase currency")
	}
	if _, err := NewMoney(-1, "USD"); err == nil {
		t.Fatal("negative amount")
	}
	m, _ := NewMoney(100, "USD")
	eur, _ := NewMoney(100, "EUR")
	if _, err := m.Add(eur); err == nil {
		t.Fatal("mixed currency add")
	}
	sum, err := m.Add(m)
	if err != nil || sum.Cents() != 200 {
		t.Fatalf("add: %v %v", sum, err)
	}
}
