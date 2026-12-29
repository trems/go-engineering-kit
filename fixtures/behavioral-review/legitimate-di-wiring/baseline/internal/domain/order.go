package domain

import "errors"

// Order is a placed order with an invariant: totals are non-negative cents.
type Order struct {
	totalCents int64
}

// NewOrder validates and constructs an Order.
func NewOrder(totalCents int64) (Order, error) {
	if totalCents < 0 {
		return Order{}, errors.New("order total must be non-negative")
	}
	return Order{totalCents: totalCents}, nil
}

// TotalCents reports the order total.
func (o Order) TotalCents() int64 { return o.totalCents }
