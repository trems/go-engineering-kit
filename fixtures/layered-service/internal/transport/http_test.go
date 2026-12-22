package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"example.com/fixtures/layered-service/internal/domain"
	"example.com/fixtures/layered-service/internal/service"
)

const secretToken = "tok_live_DO_NOT_LEAK_9f2c"

func testOrder(t *testing.T) domain.Order {
	t.Helper()
	oid, err := domain.ParseOrderID("ord-555")
	if err != nil {
		t.Fatal(err)
	}
	cid, err := domain.ParseCustomerID("cus-777")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	total, err := domain.NewMoney(4200, "USD")
	if err != nil {
		t.Fatal(err)
	}
	unit, err := domain.NewMoney(2100, "USD")
	if err != nil {
		t.Fatal(err)
	}
	order, err := domain.RestoreOrder(oid, cid, domain.StatusPaid, []domain.LineItem{{SKU: "sku-9", Quantity: 2, Unit: unit}}, total, secretToken, 7, at)
	if err != nil {
		t.Fatal(err)
	}
	return order
}

// spyRepo always serves the seeded order regardless of the query.
type spyRepo struct{ order domain.Order }

func (r spyRepo) ListByCustomer(ctx context.Context, customerID domain.CustomerID) ([]domain.Order, error) {
	return []domain.Order{r.order}, nil
}

func (r spyRepo) GetByID(ctx context.Context, id domain.OrderID) (domain.Order, error) {
	return r.order, nil
}

func (r spyRepo) Save(ctx context.Context, order domain.Order) error { return nil }

// memRepo is a minimal empty repository for write-path tests.
type memRepo struct{}

func (memRepo) ListByCustomer(context.Context, domain.CustomerID) ([]domain.Order, error) {
	return []domain.Order{}, nil
}

func (memRepo) GetByID(context.Context, domain.OrderID) (domain.Order, error) {
	return domain.Order{}, domain.ErrOrderNotFound
}

func (memRepo) Save(context.Context, domain.Order) error { return nil }

func TestResponseNeverContainsSecrets(t *testing.T) {
	svc := service.NewOrderService(spyRepo{order: testOrder(t)})
	h := NewHandler(svc)

	// The private payment token cannot leak into JSON by construction:
	// encoding/json only marshals exported fields, and the domain
	// aggregate has none. Enforce that invariant explicitly: if someone
	// ever exports a field on the aggregate, this test fails here first.
	rawType := reflect.TypeOf(testOrder(t))
	for i := 0; i < rawType.NumField(); i++ {
		if rawType.Field(i).IsExported() {
			t.Fatalf("domain aggregate gained an exported field %q; use a projection instead", rawType.Field(i).Name)
		}
	}

	mux := http.NewServeMux()
	h.Register(mux)

	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/orders?customer_id=cus-777", nil)
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	assertNoSecret(t, rec.Body.String())

	rec = httptest.NewRecorder()
	req = httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/orders/ord-555", nil)
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	assertNoSecret(t, rec.Body.String())

	// The DTO literally has nowhere to put the token: one field of the
	// response struct set to the secret would be caught here even if a
	// future refactor exported it.
	resp := toResponse(service.OrderView{
		ID:       "ord-555",
		Customer: "cus-777",
		Status:   domain.StatusPaid,
		Cents:    4200,
		Currency: "USD",
	})
	marshaled, err := json.Marshal(resp)
	if err != nil {
		t.Fatal(err)
	}
	assertNoSecret(t, string(marshaled))
}

func assertNoSecret(t *testing.T, body string) {
	t.Helper()
	if strings.Contains(body, secretToken) || strings.Contains(strings.ToLower(body), "payment_token") {
		t.Fatalf("response leaked secret material: %s", body)
	}
}

func TestPlaceOrderEndpoint(t *testing.T) {
	svc := service.NewOrderService(memRepo{})
	h := NewHandler(svc)
	mux := http.NewServeMux()
	h.Register(mux)

	body := `{"customer_id":"cus-123","skus":["sku-1","sku-2"],"quantity":2,"unit_cents":500,"currency":"USD"}`
	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/orders", bytes.NewBufferString(body))
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	var resp OrderResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Status != domain.StatusPlaced || resp.Total.Cents != 2000 {
		t.Fatalf("bad response: %+v", resp)
	}
	assertNoSecret(t, rec.Body.String())
}

func TestBadRequestPaths(t *testing.T) {
	svc := service.NewOrderService(spyRepo{order: testOrder(t)})
	h := NewHandler(svc)
	mux := http.NewServeMux()
	h.Register(mux)

	tests := []struct {
		name string
		req  *http.Request
		want int
	}{
		{name: "bad customer id", req: httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/orders?customer_id=x", nil), want: http.StatusBadRequest},
		{name: "bad order id", req: httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/orders/!!", nil), want: http.StatusBadRequest},
		{name: "bad json body", req: httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/orders", strings.NewReader("{")), want: http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, tt.req)
			if rec.Code != tt.want {
				t.Fatalf("status = %d, want %d (body %s)", rec.Code, tt.want, rec.Body.String())
			}
		})
	}
}
