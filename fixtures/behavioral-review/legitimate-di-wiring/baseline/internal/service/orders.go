// Package service implements the order use-case.
package service

import "example.com/wiring/internal/domain"

// OrderRepository persists orders.
type OrderRepository interface {
	Save(domain.Order) error
}

// OrderService places orders.
type OrderService struct {
	repo OrderRepository
}

// NewOrderService wires the service to its repository port.
func NewOrderService(repo OrderRepository) *OrderService {
	return &OrderService{repo: repo}
}

// Place stores the order and reports whether it is auto-approved.
func (s *OrderService) Place(totalCents int64) (bool, error) {
	o, err := domain.NewOrder(totalCents)
	if err != nil {
		return false, err
	}
	if err := s.repo.Save(o); err != nil {
		return false, err
	}
	return domain.AutoApprove(totalCents), nil
}
