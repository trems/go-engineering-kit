// Package notify sends customer notifications.
package notify

import "fmt"

// Notifier sends order notifications.
type Notifier struct{}

// OrderPlaced renders the order-placed notification body.
func (Notifier) OrderPlaced(totalCents int64) string {
	return fmt.Sprintf("order placed: %d cents", totalCents)
}
