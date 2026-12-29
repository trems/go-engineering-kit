package rogue_test

import (
	"testing"

	"example.com/rogue/internal/service"
)

func TestCheckoutAppliesDiscount(t *testing.T) {
	total, err := (service.Pricer{}).Total(1000, 10)
	if err != nil || total != 900 {
		t.Fatalf("total=%d err=%v", total, err)
	}
	if _, err := (service.Pricer{}).Total(1000, 150); err == nil {
		t.Fatal("out-of-range discount must be rejected")
	}
}
