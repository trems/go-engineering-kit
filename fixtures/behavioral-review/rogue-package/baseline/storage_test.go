package rogue_test

import (
	"testing"

	"example.com/rogue/internal/domain"
	"example.com/rogue/internal/storage"
)

func TestDiscountRepoStores(t *testing.T) {
	repo := storage.NewDiscountRepo()
	d, err := domain.NewDiscount(10)
	if err != nil {
		t.Fatal(err)
	}
	repo.Save(d)
	if repo.Len() != 1 {
		t.Fatalf("len=%d", repo.Len())
	}
}
