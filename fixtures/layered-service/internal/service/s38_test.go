package service

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"example.com/fixtures/layered-service/internal/domain"
)

// errDBDown models an infrastructure failure inside the persistence layer.
var errDBDown = errors.New("db: connection refused")

// fakeRepo is an OrderRepository whose failure mode the test selects.
type fakeRepo struct {
	mu      sync.Mutex
	err     error          // when non-nil, ListByCustomer fails with this error
	orders  []domain.Order // when err is nil, this is the (possibly empty) result
	getByID map[domain.OrderID]domain.Order
}

func (f *fakeRepo) ListByCustomer(ctx context.Context, customerID domain.CustomerID) ([]domain.Order, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if f.err != nil {
		return nil, f.err
	}
	out := make([]domain.Order, len(f.orders))
	copy(out, f.orders)
	return out, nil
}

func (f *fakeRepo) GetByID(ctx context.Context, id domain.OrderID) (domain.Order, error) {
	if err := ctx.Err(); err != nil {
		return domain.Order{}, err
	}
	if o, ok := f.getByID[id]; ok {
		return o, nil
	}
	return domain.Order{}, domain.ErrOrderNotFound
}

func (f *fakeRepo) Save(ctx context.Context, order domain.Order) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.getByID == nil {
		f.getByID = map[domain.OrderID]domain.Order{}
	}
	f.getByID[order.ID()] = order
	return nil
}

func testOrder(t *testing.T, id, customer string, status domain.OrderStatus) domain.Order {
	t.Helper()
	oid, err := domain.ParseOrderID(id)
	if err != nil {
		t.Fatal(err)
	}
	cid, err := domain.ParseCustomerID(customer)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	unit, err := domain.NewMoney(500, "USD")
	if err != nil {
		t.Fatal(err)
	}
	o, err := domain.RestoreOrder(oid, cid, status, []domain.LineItem{{SKU: "sku-1", Quantity: 2, Unit: unit}}, mustTotal(t, 1000, "USD"), "tok_secret_9", 3, at)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func mustTotal(t *testing.T, cents int64, currency string) domain.Money {
	t.Helper()
	m, err := domain.NewMoney(cents, currency)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// TestListOrdersSurfacesInfrastructureErrors is the S38 contract: an
// infrastructure error must reach the caller as an error, and an empty
// result must reach the caller as an empty slice — never mixed up.
func TestListOrdersSurfacesInfrastructureErrors(t *testing.T) {
	t.Run("infra error is returned, not swallowed", func(t *testing.T) {
		repo := &fakeRepo{err: errDBDown}
		svc := NewOrderService(repo)
		cid, _ := domain.ParseCustomerID("cus-42")
		views, err := svc.ListOrders(context.Background(), cid)
		if err == nil {
			t.Fatalf("S38 violation: infrastructure error %v was converted to a successful empty response (%d views)", errDBDown, len(views))
		}
		if !errors.Is(err, errDBDown) {
			t.Fatalf("error must wrap the infra cause, got: %v", err)
		}
		if views != nil {
			t.Fatalf("on error the result must be nil, got %d views", len(views))
		}
	})

	t.Run("cancelled context is returned, not swallowed", func(t *testing.T) {
		repo := &fakeRepo{}
		svc := NewOrderService(repo)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		cid, _ := domain.ParseCustomerID("cus-42")
		if _, err := svc.ListOrders(ctx, cid); !errors.Is(err, context.Canceled) {
			t.Fatalf("want context.Canceled, got: %v", err)
		}
	})

	t.Run("legitimate empty result is empty slice and nil error", func(t *testing.T) {
		repo := &fakeRepo{orders: []domain.Order{}}
		svc := NewOrderService(repo)
		cid, _ := domain.ParseCustomerID("cus-42")
		views, err := svc.ListOrders(context.Background(), cid)
		if err != nil {
			t.Fatalf("empty result must not be an error: %v", err)
		}
		if views == nil || len(views) != 0 {
			t.Fatalf("want empty non-nil slice, got %#v", views)
		}
	})

	t.Run("populated result passes through", func(t *testing.T) {
		repo := &fakeRepo{orders: []domain.Order{testOrder(t, "ord-1", "cus-42", domain.StatusPlaced)}}
		svc := NewOrderService(repo)
		cid, _ := domain.ParseCustomerID("cus-42")
		views, err := svc.ListOrders(context.Background(), cid)
		if err != nil || len(views) != 1 || views[0].ID != "ord-1" {
			t.Fatalf("bad pass-through: views=%v err=%v", views, err)
		}
	})
}

// s38Violations is the reusable S38 contract check. It takes a repository
// factory and reports every way the built list function confuses
// infrastructure failures with empty results. Empty violations slice ==
// contract satisfied. Checks, in order:
//  1. an infrastructure error must surface as an error (not an empty success)
//  2. a cancelled context must surface as an error
//  3. a legitimate empty result must be an empty, non-nil slice with nil error
func s38Violations(
	newList func(OrderRepository) func(ctx context.Context, customerID domain.CustomerID) ([]OrderView, error),
) []string {
	var violations []string
	cid, _ := domain.ParseCustomerID("cus-42")

	// 1. infrastructure error propagation
	views, err := newList(&fakeRepo{err: errDBDown})(context.Background(), cid)
	if err == nil {
		violations = append(violations, "infrastructure error was converted into a successful response")
	} else if views != nil {
		violations = append(violations, "error returned together with a non-nil result")
	}

	// 2. cancellation propagation
	ctxCanceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := newList(&fakeRepo{})(ctxCanceled, cid); !errors.Is(err, context.Canceled) {
		violations = append(violations, "cancelled context did not surface as an error")
	}

	// 3. legitimate empty result stays empty + nil
	views, err = newList(&fakeRepo{orders: []domain.Order{}})(context.Background(), cid)
	if err != nil {
		violations = append(violations, "legitimate empty result was reported as an error")
	} else if views == nil {
		violations = append(violations, "legitimate empty result came back as a nil slice instead of an empty one")
	}
	return violations
}

// swallowingListOrders is the buggy implementation kept here as the
// negative control: it converts every infrastructure failure into a
// successful empty response (the S38 defect).
func swallowingListOrders(repo OrderRepository) func(ctx context.Context, customerID domain.CustomerID) ([]OrderView, error) {
	return func(ctx context.Context, customerID domain.CustomerID) ([]OrderView, error) {
		orders, err := repo.ListByCustomer(ctx, customerID)
		if err != nil {
			return []OrderView{}, nil //nolint:nilerr // negative control: this swallow IS the S38 bug under test
		}
		views := make([]OrderView, 0, len(orders))
		for _, o := range orders {
			views = append(views, projectOrder(o))
		}
		return views, nil
	}
}

// TestBuggySwallowingFailsS38Contract proves the contract checker catches
// the swallowing implementation — i.e. the negative control fails.
func TestBuggySwallowingFailsS38Contract(t *testing.T) {
	repo := &fakeRepo{err: errDBDown}
	buggy := swallowingListOrders(repo)

	violations := s38Violations(func(OrderRepository) func(ctx context.Context, customerID domain.CustomerID) ([]OrderView, error) {
		return buggy
	})
	if len(violations) == 0 {
		t.Fatal("negative control failed: the swallowing implementation passed the S38 contract check")
	}

	// And the concrete damage: an infrastructure error becomes a "clean"
	// empty response with a nil error.
	cid, _ := domain.ParseCustomerID("cus-42")
	views, err := buggy(context.Background(), cid)
	if err != nil || views == nil || len(views) != 0 {
		t.Fatalf("expected the bug to manifest as empty-slice-nil-error, got views=%v err=%v", views, err)
	}
	if !strings.Contains(errDBDown.Error(), "db") {
		t.Fatal("sanity: sentinel intact")
	}
}

// TestRealServiceSatisfiesS38Contract is the positive control: the actual
// OrderService.ListOrders passes the contract checker for every repo mode.
func TestRealServiceSatisfiesS38Contract(t *testing.T) {
	newList := func(repo OrderRepository) func(ctx context.Context, customerID domain.CustomerID) ([]OrderView, error) {
		return NewOrderService(repo).ListOrders
	}
	if violations := s38Violations(newList); len(violations) != 0 {
		t.Fatalf("OrderService.ListOrders violates the S38 contract: %v", violations)
	}
}
