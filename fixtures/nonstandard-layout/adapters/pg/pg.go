// Package pg is the persistence adapter for this module. It implements
// core.InvoiceReader (the port core owns) against an in-memory table that
// stands in for a real database — the fixture must build offline.
package pg

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"example.com/fixtures/nonstandard-layout/pkg/core"
)

// Row is the persistence projection of an invoice. It mirrors table
// columns exactly.
//
// archcheck:dto database persistence projection; mirrors the invoices table columns
type Row struct {
	ID          core.InvoiceID   `db:"id"`
	Customer    core.CustomerRef `db:"customer"`
	AmountCents int64            `db:"amount_cents"`
	Currency    string           `db:"currency"`
	IssuedAt    int64            `db:"issued_at_unix"`
}

// DB is a tiny in-memory stand-in for a postgres client.
type DB struct {
	mu   sync.RWMutex
	rows map[core.InvoiceID]Row
}

// New builds an empty DB.
func New() *DB {
	return &DB{rows: map[core.InvoiceID]Row{}}
}

// Upsert writes a row.
func (d *DB) Upsert(ctx context.Context, row Row) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.rows[row.ID] = row
	return nil
}

// Find implements core.InvoiceReader. Rehydration goes through
// core.NewInvoice — never through composite literals on core types.
func (d *DB) Find(ctx context.Context, filter core.InvoiceFilter) ([]core.Invoice, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	limit := filter.Limit
	if limit <= 0 {
		limit = 100
	}
	out := make([]core.Invoice, 0, len(d.rows))
	for _, row := range d.rows {
		if filter.Customer != "" && row.Customer != filter.Customer {
			continue
		}
		if filter.Currency != "" && row.Currency != filter.Currency {
			continue
		}
		inv, err := core.NewInvoice(row.ID, row.Customer, row.AmountCents, row.Currency, timeFromUnix(row.IssuedAt))
		if err != nil {
			return nil, fmt.Errorf("rehydrate %s: %w", row.ID, err)
		}
		out = append(out, inv)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

// Close satisfies the ownership contract; the memory DB has no handles.
func (d *DB) Close() error { return nil }

// ErrNoRows is returned when a lookup misses.
var ErrNoRows = errors.New("pg: no rows")

// GetByID fetches a single invoice by ID.
func (d *DB) GetByID(ctx context.Context, id core.InvoiceID) (core.Invoice, error) {
	if err := ctx.Err(); err != nil {
		return core.Invoice{}, err
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	row, ok := d.rows[id]
	if !ok {
		return core.Invoice{}, ErrNoRows
	}
	inv, err := core.NewInvoice(row.ID, row.Customer, row.AmountCents, row.Currency, timeFromUnix(row.IssuedAt))
	if err != nil {
		return core.Invoice{}, fmt.Errorf("rehydrate %s: %w", row.ID, err)
	}
	return inv, nil
}
