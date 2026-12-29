package dupe_test

import (
	"testing"

	"example.com/dupe/internal/domain"
	"example.com/dupe/internal/notify"
	"example.com/dupe/internal/service"
)

func TestRewardEligibility(t *testing.T) {
	if !domain.RewardEligible(domain.Member{Orders: 5, DaysSinceActive: 10}) {
		t.Fatal("eligible member denied")
	}
	if domain.RewardEligible(domain.Member{Orders: 4, DaysSinceActive: 10}) {
		t.Fatal("below threshold granted")
	}
	if domain.RewardEligible(domain.Member{Orders: 9, DaysSinceActive: 91}) {
		t.Fatal("inactive member granted")
	}
	if service.Grant(domain.Member{Orders: 5, DaysSinceActive: 10}) != "reward granted" {
		t.Fatal("service must delegate to the domain owner")
	}
	if notify.Digest(5, 10) != "orders=5 inactive_days=10" {
		t.Fatal("digest rendering changed")
	}
}
