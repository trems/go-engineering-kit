// Package service holds application use-cases. It owns the OrderRepository
// interface (consumer-owned port) and never imports storage or transport.
package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"example.com/fixtures/layered-service/internal/domain"
)

// OrderRepository is the persistence port, defined here in the package
// that consumes it. The storage adapter implements it with whatever
// backend it has.
type OrderRepository interface {
	ListByCustomer(ctx context.Context, customerID domain.CustomerID) ([]domain.Order, error)
	GetByID(ctx context.Context, id domain.OrderID) (domain.Order, error)
	Save(ctx context.Context, order domain.Order) error
}

// OrderService implements the order use-cases.
type OrderService struct {
	repo OrderRepository
}

// NewOrderService wires the service to a repository port.
func NewOrderService(repo OrderRepository) *OrderService {
	return &OrderService{repo: repo}
}

// OrderView is the service-layer projection of an order. Status stays a
// domain.OrderStatus on purpose: converting to a raw string here would be
// exactly the [ARCH002] conversion archcheck bans.
type OrderView struct {
	ID       domain.OrderID     `json:"id"`
	Customer domain.CustomerID  `json:"customer"`
	Status   domain.OrderStatus `json:"status"`
	Cents    int64              `json:"total_cents"`
	Currency string             `json:"currency"`
	Items    []ItemView         `json:"items"`
	Updated  time.Time          `json:"updated_at"`
}

// ItemView is the service-layer projection of a line item.
type ItemView struct {
	SKU      string    `json:"sku"`
	Quantity int       `json:"quantity"`
	Unit     MoneyView `json:"unit"`
}

// MoneyView is the service-layer projection of Money.
type MoneyView struct {
	Cents    int64  `json:"cents"`
	Currency string `json:"currency"`
}

func projectOrder(o domain.Order) OrderView {
	items := o.Items()
	views := make([]ItemView, 0, len(items))
	for _, it := range items {
		views = append(views, ItemView{
			SKU:      it.SKU,
			Quantity: it.Quantity,
			Unit:     MoneyView{Cents: it.Unit.Cents(), Currency: it.Unit.Currency()},
		})
	}
	return OrderView{
		ID:       o.ID(),
		Customer: o.Customer(),
		Status:   o.Status(),
		Cents:    o.Total().Cents(),
		Currency: o.Total().Currency(),
		Items:    views,
		Updated:  o.UpdatedAt(),
	}
}

// ListOrders returns a customer's orders. It preserves the exact shape of
// success and failure: an infrastructure failure is an error (never an
// empty slice — see s38_test.go), and a legitimate empty result is an
// empty, non-nil slice with a nil error.
func (s *OrderService) ListOrders(ctx context.Context, customerID domain.CustomerID) ([]OrderView, error) {
	orders, err := s.repo.ListByCustomer(ctx, customerID)
	if err != nil {
		return nil, fmt.Errorf("list orders for %s: %w", customerID, err)
	}
	views := make([]OrderView, 0, len(orders))
	for _, o := range orders {
		views = append(views, projectOrder(o))
	}
	return views, nil
}

// GetOrder fetches one order and maps unknown IDs to a typed error.
func (s *OrderService) GetOrder(ctx context.Context, id domain.OrderID) (OrderView, error) {
	order, err := s.repo.GetByID(ctx, id)
	if err != nil {
		if errors.Is(err, domain.ErrOrderNotFound) {
			return OrderView{}, fmt.Errorf("get order %s: %w", id, domain.ErrOrderNotFound)
		}
		return OrderView{}, fmt.Errorf("get order %s: %w", id, err)
	}
	return projectOrder(order), nil
}

// PlaceOrderInput is the command for PlaceOrder.
type PlaceOrderInput struct {
	CustomerID domain.CustomerID
	Items      []domain.LineItem
	At         time.Time
}

// PlaceOrder creates a new order for the customer.
func (s *OrderService) PlaceOrder(ctx context.Context, in PlaceOrderInput) (OrderView, error) {
	if !in.CustomerID.Valid() {
		return OrderView{}, fmt.Errorf("place order: %w", domain.ErrOrderNotFound)
	}
	at := in.At
	if at.IsZero() {
		at = time.Now()
	}
	oid, err := domain.NewOrderID(fmt.Sprintf("ord-%d", at.UnixNano()))
	if err != nil {
		return OrderView{}, fmt.Errorf("place order: %w", err)
	}
	order, err := domain.NewOrder(oid, in.CustomerID, in.Items, at)
	if err != nil {
		return OrderView{}, fmt.Errorf("place order: %w", err)
	}
	if err := s.repo.Save(ctx, order); err != nil {
		return OrderView{}, fmt.Errorf("place order: %w", err)
	}
	return projectOrder(order), nil
}
