// Package notify renders customer-facing digests.
package notify

import "fmt"

// Digest renders the monthly digest line for a member.
func Digest(orders, daysSinceActive int) string {
	return fmt.Sprintf("orders=%d inactive_days=%d", orders, daysSinceActive)
}
