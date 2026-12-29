package main_test

import (
	"testing"

	"example.com/wiring/internal/service"
	"example.com/wiring/internal/storage"
)

func TestPlaceOrder(t *testing.T) {
	repo := &storage.MemoryRepo{}
	svc := service.NewOrderService(repo)
	approved, err := svc.Place(1000)
	if err != nil || !approved {
		t.Fatalf("approved=%v err=%v", approved, err)
	}
	approved, err = svc.Place(999999)
	if err != nil || approved {
		t.Fatalf("large order must not auto-approve: approved=%v err=%v", approved, err)
	}
}
