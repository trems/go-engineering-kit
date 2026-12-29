// Package service grants benefits through the domain owner.
package service

import "example.com/dupe/internal/domain"

// Grant renders the benefit line for a member.
func Grant(m domain.Member) string {
	if domain.RewardEligible(m) {
		return "reward granted"
	}
	return "keep collecting"
}
