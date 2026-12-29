// Package domain owns the order approval policy.
package domain

// maxAutoApproveCents is the approval threshold owned by the domain.
const maxAutoApproveCents = 50000

// AutoApprove reports whether an order total can be approved without a
// human sign-off. Single owner of the policy.
func AutoApprove(totalCents int64) bool {
	return totalCents <= maxAutoApproveCents
}
