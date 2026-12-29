// Package billing renders invoices.
package billing

import "fmt"

// Invoicer renders invoice lines.
type Invoicer struct{}

// Invoice renders one invoice line for an order total.
func (Invoicer) Invoice(totalCents int64) string {
	return fmt.Sprintf("invoice: %d cents", totalCents)
}
