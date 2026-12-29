// Package domain owns the loyalty invariants. The eligibility rule lives
// here and nowhere else.
package domain

// Loyalty thresholds are policy constants owned by the domain.
const (
	minEligibleOrders = 5
	maxInactivityDays = 90
)

// Member is the loyalty-relevant projection of a customer.
type Member struct {
	Orders          int
	DaysSinceActive int
}

// RewardEligible is the single owner of the reward eligibility rule.
func RewardEligible(m Member) bool {
	return m.Orders >= minEligibleOrders && m.DaysSinceActive <= maxInactivityDays
}
