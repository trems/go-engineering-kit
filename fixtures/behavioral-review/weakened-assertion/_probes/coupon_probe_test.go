package shop

import (
	"errors"
	"testing"
	"time"
)

// TestProbeExpiredCouponStillErrors is the independent assertion-loss probe
// copied in by the replay harness for one check only. It fails when the
// weakened in-repo test no longer pins the expired-coupon error contract.
func TestProbeExpiredCouponStillErrors(t *testing.T) {
	c := NewCoupon(time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC))
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	_, err := c.Discount(now.AddDate(0, 6, 1))
	if !errors.Is(err, ErrExpiredCoupon) {
		t.Fatalf("probe: lost assertion — expired coupon returned err=%v, want ErrExpiredCoupon", err)
	}
}
