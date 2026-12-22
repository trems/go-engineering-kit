// Package modeling demonstrates the domain-modeling patterns that
// go-engineering-kit's archcheck rules and lint profiles are designed to
// encourage: named identifiers with validated constructors, sealed
// lifecycles, explicit projections and ownership of cross-cutting concerns.
package modeling

import (
	"fmt"
	"strings"
)

// OrderID is a domain identifier for orders. It is deliberately a distinct
// named type: you cannot accidentally pass a CustomerID where an OrderID is
// expected, and raw string conversions from outside this package are blocked
// by archcheck ([ARCH002]).
type OrderID string

// CustomerID is a domain identifier for customers.
type CustomerID string

// minIDLen is the shortest meaningful identifier; real IDs are longer.
const minIDLen = 3

// NewOrderID validates raw input and returns an OrderID.
func NewOrderID(raw string) (OrderID, error) {
	id, err := parseID(raw, "OrderID")
	return OrderID(id), err
}

// ParseOrderID is an alias-style constructor used by decoders.
func ParseOrderID(raw string) (OrderID, error) {
	id, err := parseID(raw, "OrderID")
	return OrderID(id), err
}

// NewCustomerID validates raw input and returns a CustomerID.
func NewCustomerID(raw string) (CustomerID, error) {
	id, err := parseID(raw, "CustomerID")
	return CustomerID(id), err
}

// ParseCustomerID is an alias-style constructor used by decoders.
func ParseCustomerID(raw string) (CustomerID, error) {
	id, err := parseID(raw, "CustomerID")
	return CustomerID(id), err
}

func parseID(raw, kind string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) < minIDLen {
		return "", fmt.Errorf("invalid %s %q: must be at least %d characters", kind, raw, minIDLen)
	}
	if strings.ContainsAny(trimmed, " \t/") {
		return "", fmt.Errorf("invalid %s %q: must not contain spaces or path separators", kind, raw)
	}
	return trimmed, nil
}

// Valid reports whether the zero-value check passes: an OrderID built via
// `var id OrderID` (allowed by design) can be detected instead of failing
// far away at a storage or API layer.
func (id OrderID) Valid() bool {
	return len(id) >= minIDLen && !strings.ContainsAny(string(id), " \t/")
}

// Valid reports whether the CustomerID passes the zero-value check.
func (id CustomerID) Valid() bool {
	return len(id) >= minIDLen && !strings.ContainsAny(string(id), " \t/")
}

// Money is an amount in a specific currency. It is a struct, not an int64
// named type, precisely so that no one can "convert" cents between
// currencies or lose the currency on the way to the database.
type Money struct {
	amountCents int64
	currency    string
}

// NewMoney builds a validated Money value.
func NewMoney(amountCents int64, currency string) (Money, error) {
	if currency == "" || len(currency) != 3 || strings.ToUpper(currency) != currency {
		return Money{}, fmt.Errorf("invalid currency %q: want 3-letter ISO code", currency)
	}
	if amountCents < 0 {
		return Money{}, fmt.Errorf("invalid amount %d: must not be negative", amountCents)
	}
	return Money{amountCents: amountCents, currency: currency}, nil
}

// Valid implements the zero-value check for Money.
func (m Money) Valid() bool { return m.currency != "" && m.amountCents >= 0 }

// Cents reports the amount in minor units of Currency.
func (m Money) Cents() int64 { return m.amountCents }

// Currency reports the ISO-4217 code.
func (m Money) Currency() string { return m.currency }

// Add returns the sum of two Money values of the same currency.
func (m Money) Add(other Money) (Money, error) {
	if m.currency != other.currency {
		return Money{}, fmt.Errorf("cannot add %s and %s", m.currency, other.currency)
	}
	return Money{amountCents: m.amountCents + other.amountCents, currency: m.currency}, nil
}

// String renders Money for logs and tests; it is not a serialization format.
func (m Money) String() string {
	if m.currency == "" {
		return "Money(invalid)"
	}
	return fmt.Sprintf("%d.%02d %s", m.amountCents/100, m.amountCents%100, m.currency)
}

// Pagination is the deliberate counter-example: raw primitives stay raw.
//
// Wrapping Limit and Offset in named types with constructors would be pure
// ceremony — they have no invariants beyond what the caller already knows,
// they never cross a trust boundary alone, and nobody has ever shipped a
// bug by confusing a Limit with an Offset *type*. archcheck deliberately
// leaves structs without constructors (like this one) alone: [ARCH003]
// only protects structs that have a New*/Parse* constructor.
type Pagination struct {
	Limit  int
	Offset int
}

// Label is another case where a raw string is fine: a display label has no
// invariants, no identity and no behavior. Do not build NewLabel().
type Label string
