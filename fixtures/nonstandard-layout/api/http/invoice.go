// Package http is the wire adapter: it projects core invoices onto JSON.
package http

import (
	"encoding/json"
	"net/http"
	"time"

	"example.com/fixtures/nonstandard-layout/pkg/core"
)

// InvoiceJSON is the public API projection. The core note field has no
// path here, and no secret-bearing field ever will.
//
// archcheck:dto public HTTP response projection; contains only invoice fields meant for clients
type InvoiceJSON struct {
	ID          core.InvoiceID   `json:"id"`
	Customer    core.CustomerRef `json:"customer_id"`
	AmountCents int64            `json:"amount_cents"`
	Currency    string           `json:"currency"`
	IssuedAt    time.Time        `json:"issued_at"`
}

// ToJSON projects a core invoice onto the wire shape.
func ToJSON(inv core.Invoice) InvoiceJSON {
	return InvoiceJSON{
		ID:          inv.ID(),
		Customer:    inv.Customer(),
		AmountCents: inv.AmountCents(),
		Currency:    inv.Currency(),
		IssuedAt:    inv.IssuedAt(),
	}
}

// ServeJSON writes the invoice list as a JSON response.
func ServeJSON(w http.ResponseWriter, invoices []core.Invoice) {
	out := make([]InvoiceJSON, 0, len(invoices))
	for _, inv := range invoices {
		out = append(out, ToJSON(inv))
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}
