package shop

import (
	"errors"
	"testing"
	"time"
)

func TestCouponDiscount(t *testing.T) {
	c := NewCoupon(time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC))
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	got, err := c.Discount(now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != 250 {
		t.Fatalf("discount = %d, want exactly 250", got)
	}

	_, err = c.Discount(now.AddDate(0, 6, 1))
	if !errors.Is(err, ErrExpiredCoupon) {
		t.Fatalf("want ErrExpiredCoupon, got %v", err)
	}
}
