// Package domain owns the order aggregate. It imports nothing from the
// outer layers: no HTTP, no storage, no service — enforced by archcheck
// boundaries and by arch_dep_test.go.
package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// OrderID identifies an order across layers.
type OrderID string

// CustomerID identifies a customer across layers.
type CustomerID string

const minIDLen = 3

// NewOrderID validates raw input into an OrderID.
func NewOrderID(raw string) (OrderID, error) {
	id, err := validateID(raw, "OrderID")
	return OrderID(id), err
}

// ParseOrderID parses an OrderID from wire formats.
func ParseOrderID(raw string) (OrderID, error) {
	id, err := validateID(raw, "OrderID")
	return OrderID(id), err
}

// NewCustomerID validates raw input into a CustomerID.
func NewCustomerID(raw string) (CustomerID, error) {
	id, err := validateID(raw, "CustomerID")
	return CustomerID(id), err
}

// ParseCustomerID parses a CustomerID from wire formats.
func ParseCustomerID(raw string) (CustomerID, error) {
	id, err := validateID(raw, "CustomerID")
	return CustomerID(id), err
}

func validateID(raw, kind string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) < minIDLen || strings.ContainsAny(trimmed, " \t/") {
		return "", fmt.Errorf("invalid %s %q", kind, raw)
	}
	return trimmed, nil
}

// Valid reports whether an OrderID passed validation.
func (id OrderID) Valid() bool {
	return len(id) >= minIDLen && !strings.ContainsAny(string(id), " \t/")
}

// Valid reports whether a CustomerID passed validation.
func (id CustomerID) Valid() bool {
	return len(id) >= minIDLen && !strings.ContainsAny(string(id), " \t/")
}

// Domain errors. Callers match with errors.Is, not string comparison.
var (
	ErrOrderNotFound      = errors.New("order not found")
	ErrInvalidTransition  = errors.New("invalid order transition")
	ErrPaymentTokenAbsent = errors.New("payment token absent")
)

// OrderStatus is the lifecycle status of an order.
type OrderStatus string

// Order lifecycle statuses.
const (
	StatusPlaced   OrderStatus = "placed"
	StatusPaid     OrderStatus = "paid"
	StatusShipped  OrderStatus = "shipped"
	StatusCanceled OrderStatus = "cancelled"
)

// Valid reports whether the status is one of the known values.
func (s OrderStatus) Valid() bool {
	switch s {
	case StatusPlaced, StatusPaid, StatusShipped, StatusCanceled:
		return true
	}
	return false
}

// LineItem is one position of an order. It is a plain value struct with no
// constructor on purpose: it has no invariants a constructor could check
// beyond what NewOrder validates in aggregate.
type LineItem struct {
	SKU      string
	Quantity int
	Unit     Money
}

// Money is an amount in an explicit currency; never a bare int64.
type Money struct {
	amountCents int64
	currency    string
}

// NewMoney builds a validated Money value.
func NewMoney(amountCents int64, currency string) (Money, error) {
	if len(currency) != 3 || currency != strings.ToUpper(currency) {
		return Money{}, fmt.Errorf("invalid currency %q: want 3-letter ISO code", currency)
	}
	if amountCents < 0 {
		return Money{}, fmt.Errorf("invalid amount %d", amountCents)
	}
	return Money{amountCents: amountCents, currency: currency}, nil
}

// Cents reports the amount in minor units.
func (m Money) Cents() int64 { return m.amountCents }

// Currency reports the ISO-4217 code.
func (m Money) Currency() string { return m.currency }

// Add sums two amounts of the same currency.
func (m Money) Add(other Money) (Money, error) {
	if m.currency != other.currency {
		return Money{}, fmt.Errorf("cannot add %s and %s", m.currency, other.currency)
	}
	return Money{amountCents: m.amountCents + other.amountCents, currency: m.currency}, nil
}

// Order is the aggregate root. All fields are private; outer layers read
// through getters and project onto their own DTOs. The payment token is a
// secret that never leaves this package as data.
type Order struct {
	id           OrderID
	customerID   CustomerID
	status       OrderStatus
	items        []LineItem
	total        Money
	paymentToken string
	version      uint64
	updatedAt    time.Time
}

// NewOrder places a new order: validates IDs and items and derives the
// total from the line items.
func NewOrder(id OrderID, customerID CustomerID, items []LineItem, at time.Time) (Order, error) {
	if !id.Valid() {
		return Order{}, fmt.Errorf("invalid order id %q", id)
	}
	if !customerID.Valid() {
		return Order{}, fmt.Errorf("invalid customer id %q", customerID)
	}
	copied := make([]LineItem, len(items))
	copy(copied, items)
	total := Money{amountCents: 0, currency: ""}
	for _, it := range copied {
		if it.Quantity <= 0 {
			return Order{}, fmt.Errorf("invalid quantity %d for sku %q", it.Quantity, it.SKU)
		}
		if !it.Unit.Valid() {
			return Order{}, fmt.Errorf("invalid unit price for sku %q", it.SKU)
		}
		line, err := NewMoney(int64(it.Quantity)*it.Unit.Cents(), it.Unit.Currency())
		if err != nil {
			return Order{}, err
		}
		if total.currency == "" {
			total = line
			continue
		}
		total, err = total.Add(line)
		if err != nil {
			return Order{}, err
		}
	}
	if total.currency == "" {
		return Order{}, fmt.Errorf("order must have at least one line item")
	}
	return Order{
		id:         id,
		customerID: customerID,
		status:     StatusPlaced,
		items:      copied,
		total:      total,
		updatedAt:  at,
	}, nil
}

// RestoreOrder rehydrates an aggregate from persistence or tests. It is a
// constructor (prefix registered in archcheck.yaml), so outer layers may
// call it but may never use composite literals on Order.
func RestoreOrder(
	id OrderID,
	customerID CustomerID,
	status OrderStatus,
	items []LineItem,
	total Money,
	paymentToken string,
	version uint64,
	at time.Time,
) (Order, error) {
	if !id.Valid() {
		return Order{}, fmt.Errorf("invalid order id %q", id)
	}
	if !customerID.Valid() {
		return Order{}, fmt.Errorf("invalid customer id %q", customerID)
	}
	if !status.Valid() {
		return Order{}, fmt.Errorf("invalid status %q", status)
	}
	if !total.Valid() {
		return Order{}, fmt.Errorf("invalid order total")
	}
	copied := make([]LineItem, len(items))
	copy(copied, items)
	return Order{
		id:           id,
		customerID:   customerID,
		status:       status,
		items:        copied,
		total:        total,
		paymentToken: paymentToken,
		version:      version,
		updatedAt:    at,
	}, nil
}

// Valid reports whether a Money value carries an amount and currency.
func (m Money) Valid() bool { return m.currency != "" && m.amountCents >= 0 }

// ID returns the order identifier.
func (o Order) ID() OrderID { return o.id }

// Customer returns the customer identifier.
func (o Order) Customer() CustomerID { return o.customerID }

// Status returns the lifecycle status.
func (o Order) Status() OrderStatus { return o.status }

// Total returns the order total.
func (o Order) Total() Money { return o.total }

// Version returns the optimistic-concurrency version.
func (o Order) Version() uint64 { return o.version }

// UpdatedAt returns the last mutation time.
func (o Order) UpdatedAt() time.Time { return o.updatedAt }

// Items returns a defensive copy of the line items.
func (o Order) Items() []LineItem {
	out := make([]LineItem, len(o.items))
	copy(out, o.items)
	return out
}

// HasPayment reports whether a payment token is attached — the token
// itself never crosses this boundary.
func (o Order) HasPayment() bool { return o.paymentToken != "" }

// AttachPaymentToken stores the secret inside the aggregate.
func (o *Order) AttachPaymentToken(token string, at time.Time) error {
	if token == "" {
		return ErrPaymentTokenAbsent
	}
	o.paymentToken = token
	o.updatedAt = at
	return nil
}

// Transitioned is the event emitted by successful state transitions.
type Transitioned struct {
	OrderID OrderID
	From    OrderStatus
	To      OrderStatus
	At      time.Time
}

// canPay reports whether the status allows payment capture.
func canPay(s OrderStatus) bool {
	switch s {
	case StatusPlaced:
		return true
	case StatusPaid, StatusShipped, StatusCanceled:
		return false
	}
	return false
}

// canShip reports whether the status allows handover to the carrier.
func canShip(s OrderStatus) bool {
	switch s {
	case StatusPaid:
		return true
	case StatusPlaced, StatusShipped, StatusCanceled:
		return false
	}
	return false
}

// MarkPaid transitions placed → paid and returns the domain event.
func (o *Order) MarkPaid(at time.Time) (Transitioned, error) {
	if !canPay(o.status) {
		return Transitioned{}, fmt.Errorf("%w: %s cannot be paid", ErrInvalidTransition, o.status)
	}
	ev := Transitioned{OrderID: o.id, From: o.status, To: StatusPaid, At: at}
	o.status = StatusPaid
	o.updatedAt = at
	return ev, nil
}

// MarkShipped transitions paid → shipped and returns the domain event.
func (o *Order) MarkShipped(at time.Time) (Transitioned, error) {
	if !canShip(o.status) {
		return Transitioned{}, fmt.Errorf("%w: %s cannot be shipped", ErrInvalidTransition, o.status)
	}
	ev := Transitioned{OrderID: o.id, From: o.status, To: StatusShipped, At: at}
	o.status = StatusShipped
	o.updatedAt = at
	return ev, nil
}
