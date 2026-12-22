// Package transport is the HTTP adapter. It projects service views onto
// JSON DTOs and never leaks domain internals (private fields cannot be
// marshaled; DTOs are explicit types, see the archcheck:dto markers).
package transport

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"example.com/fixtures/layered-service/internal/domain"
	"example.com/fixtures/layered-service/internal/service"
)

// OrderResponse is the public HTTP projection of an order. It is a
// separate type from service.OrderView so the wire format evolves
// independently of the application layer.
//
// archcheck:dto public HTTP response projection; contains no secrets or persistence fields
type OrderResponse struct {
	ID       domain.OrderID     `json:"id"`
	Customer domain.CustomerID  `json:"customer_id"`
	Status   domain.OrderStatus `json:"status"`
	Total    MoneyJSON          `json:"total"`
	Items    []ItemJSON         `json:"items"`
}

// ItemJSON is the public HTTP projection of a line item.
//
// archcheck:dto public HTTP response projection; wire shape of one line item
type ItemJSON struct {
	SKU      string    `json:"sku"`
	Quantity int       `json:"quantity"`
	Unit     MoneyJSON `json:"unit_price"`
}

// MoneyJSON is the public HTTP projection of Money.
//
// archcheck:dto public HTTP response projection; wire shape of a money amount
type MoneyJSON struct {
	Cents    int64  `json:"cents"`
	Currency string `json:"currency"`
}

// Handler serves the order API.
type Handler struct {
	service *service.OrderService
}

// NewHandler builds the HTTP handler for the order service.
func NewHandler(svc *service.OrderService) *Handler {
	return &Handler{service: svc}
}

// Register mounts routes on mux.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /orders", h.listOrders)
	mux.HandleFunc("GET /orders/{id}", h.getOrder)
	mux.HandleFunc("POST /orders", h.placeOrder)
}

func (h *Handler) listOrders(w http.ResponseWriter, r *http.Request) {
	customerID, err := domain.ParseCustomerID(r.URL.Query().Get("customer_id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	views, err := h.service.ListOrders(r.Context(), customerID)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	out := make([]OrderResponse, 0, len(views))
	for _, v := range views {
		out = append(out, toResponse(v))
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *Handler) getOrder(w http.ResponseWriter, r *http.Request) {
	id, err := domain.ParseOrderID(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	view, err := h.service.GetOrder(r.Context(), id)
	if err != nil {
		if errors.Is(err, domain.ErrOrderNotFound) {
			writeError(w, http.StatusNotFound, err)
			return
		}
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, toResponse(view))
}

// PlaceOrderRequest is the request body projection.
//
// archcheck:dto public HTTP request projection; client-supplied order draft
type PlaceOrderRequest struct {
	Customer string   `json:"customer_id"`
	SKUs     []string `json:"skus"`
	Quantity int      `json:"quantity"`
	Cents    int64    `json:"unit_cents"`
	Currency string   `json:"currency"`
}

func (h *Handler) placeOrder(w http.ResponseWriter, r *http.Request) {
	var req PlaceOrderRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	customerID, err := domain.ParseCustomerID(req.Customer)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	unit, err := domain.NewMoney(req.Cents, req.Currency)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	items := make([]domain.LineItem, 0, len(req.SKUs))
	for _, sku := range req.SKUs {
		items = append(items, domain.LineItem{SKU: sku, Quantity: req.Quantity, Unit: unit})
	}
	view, err := h.service.PlaceOrder(r.Context(), service.PlaceOrderInput{
		CustomerID: customerID,
		Items:      items,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusCreated, toResponse(view))
}

func toResponse(v service.OrderView) OrderResponse {
	items := make([]ItemJSON, 0, len(v.Items))
	for _, it := range v.Items {
		items = append(items, ItemJSON{SKU: it.SKU, Quantity: it.Quantity, Unit: MoneyJSON{Cents: it.Unit.Cents, Currency: it.Unit.Currency}})
	}
	return OrderResponse{
		ID:       v.ID,
		Customer: v.Customer,
		Status:   v.Status,
		Total:    MoneyJSON{Cents: v.Cents, Currency: v.Currency},
		Items:    items,
	}
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if body != nil {
		_ = json.NewEncoder(w).Encode(body)
	}
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": fmt.Sprint(err)})
}
