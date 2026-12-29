// Package transport exposes the order API.
package transport

import "example.com/wiring/internal/service"

// Handler serves order requests.
type Handler struct {
	svc *service.OrderService
}

// NewHandler wires the handler to the order service.
func NewHandler(svc *service.OrderService) *Handler {
	return &Handler{svc: svc}
}

// Approve returns the approval decision for an order total.
func (h *Handler) Approve(totalCents int64) (bool, error) {
	return h.svc.Place(totalCents)
}
