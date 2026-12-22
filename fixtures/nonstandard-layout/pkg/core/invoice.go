// Package core is the domain of this nonstandard module. It lives in
// pkg/core — not internal/domain — and that is fine: the kit's globs match
// by path pattern, not by convention.
package core

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// InvoiceID identifies an invoice.
type InvoiceID string

// CustomerRef identifies the billed party.
type CustomerRef string

// NewInvoiceID validates raw input into an InvoiceID.
func NewInvoiceID(raw string) (InvoiceID, error) {
	id, err := validateRef(raw, "InvoiceID")
	return InvoiceID(id), err
}

// ParseInvoiceID parses an InvoiceID from wire formats.
func ParseInvoiceID(raw string) (InvoiceID, error) {
	id, err := validateRef(raw, "InvoiceID")
	return InvoiceID(id), err
}

// NewCustomerRef validates raw input into a CustomerRef.
func NewCustomerRef(raw string) (CustomerRef, error) {
	id, err := validateRef(raw, "CustomerRef")
	return CustomerRef(id), err
}

// ParseCustomerRef parses a CustomerRef from wire formats.
func ParseCustomerRef(raw string) (CustomerRef, error) {
	id, err := validateRef(raw, "CustomerRef")
	return CustomerRef(id), err
}

func validateRef(raw, kind string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) < 4 || strings.ContainsAny(trimmed, " \t/") {
		return "", fmt.Errorf("invalid %s %q", kind, raw)
	}
	return trimmed, nil
}

// Valid reports whether the InvoiceID passed validation.
func (id InvoiceID) Valid() bool { return len(id) >= 4 && !strings.ContainsAny(string(id), " \t/") }

// Valid reports whether the CustomerRef passed validation.
func (r CustomerRef) Valid() bool { return len(r) >= 4 && !strings.ContainsAny(string(r), " \t/") }

// Invoice is the aggregate. Private fields, constructor-only access.
type Invoice struct {
	id          InvoiceID
	customer    CustomerRef
	amountCents int64
	currency    string
	issuedAt    time.Time
	note        string // free text, may contain internal details — never exported
}

// NewInvoice creates a validated invoice.
func NewInvoice(id InvoiceID, customer CustomerRef, amountCents int64, currency string, issuedAt time.Time) (Invoice, error) {
	if !id.Valid() {
		return Invoice{}, fmt.Errorf("invalid invoice id %q", id)
	}
	if !customer.Valid() {
		return Invoice{}, fmt.Errorf("invalid customer ref %q", customer)
	}
	if amountCents < 0 {
		return Invoice{}, fmt.Errorf("negative amount %d", amountCents)
	}
	if len(currency) != 3 || currency != strings.ToUpper(currency) {
		return Invoice{}, fmt.Errorf("invalid currency %q", currency)
	}
	return Invoice{id: id, customer: customer, amountCents: amountCents, currency: currency, issuedAt: issuedAt}, nil
}

// ID returns the invoice identifier.
func (i Invoice) ID() InvoiceID { return i.id }

// Customer returns the customer reference.
func (i Invoice) Customer() CustomerRef { return i.customer }

// AmountCents returns the amount in minor units.
func (i Invoice) AmountCents() int64 { return i.amountCents }

// Currency returns the ISO-4217 code.
func (i Invoice) Currency() string { return i.currency }

// IssuedAt returns the issue timestamp.
func (i Invoice) IssuedAt() time.Time { return i.issuedAt }

// SetNote records an internal note; there is deliberately no Note getter
// that the API layer could accidentally expose.
func (i *Invoice) SetNote(note string) { i.note = note }

// InvoiceFilter selects which invoices a reader wants.
type InvoiceFilter struct {
	Customer CustomerRef
	Currency string
	Limit    int
}

// InvoiceReader is the persistence port, owned by core (the consumer).
type InvoiceReader interface {
	Find(ctx context.Context, filter InvoiceFilter) ([]Invoice, error)
}
