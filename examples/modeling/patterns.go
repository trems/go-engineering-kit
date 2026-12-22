package modeling

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"
)

// ---------------------------------------------------------------------------
// Typed domain errors
// ---------------------------------------------------------------------------

// Code is a closed vocabulary of domain error codes, safe to expose to API
// consumers (unlike internal error strings).
type Code string

// Domain error codes.
const (
	CodeNotFound      Code = "not_found"
	CodeInvalidInput  Code = "invalid_input"
	CodeConflict      Code = "conflict"
	CodeIdempotentHit Code = "idempotent_hit"
)

// Error is the single typed error of the domain. Wrap it with fmt.Errorf
// %w or errors.Join as it travels; errors.As/Is still find it.
//
// archcheck:dto typed domain error contract; the code and op are part of the public error API consumers match on
type Error struct {
	Code Code
	Op   string
	Err  error
}

func (e *Error) Error() string {
	if e.Err == nil {
		return fmt.Sprintf("%s: %s", e.Op, e.Code)
	}
	return fmt.Sprintf("%s: %s: %v", e.Op, e.Code, e.Err)
}

// Unwrap lets errors.Is / errors.As traverse into the cause.
func (e *Error) Unwrap() error { return e.Err }

// NewError builds a typed domain error.
func NewError(code Code, op string, err error) *Error {
	return &Error{Code: code, Op: op, Err: err}
}

// ErrNotFound is a sentinel for callers that prefer errors.Is.
var ErrNotFound = errors.New("not found")

// ---------------------------------------------------------------------------
// Context propagation & cancellation
// ---------------------------------------------------------------------------

// ChargeGateway models a slow outbound call. It propagates ctx into
// blocking work (contextcheck/noctx verify callers do the same).
type ChargeGateway interface {
	Charge(ctx context.Context, id OrderID, m Money) error
}

// SlowCharge simulates an outbound call that honors cancellation.
func SlowCharge(ctx context.Context, d time.Duration) error {
	select {
	case <-time.After(d):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// ---------------------------------------------------------------------------
// Resource ownership: the owner closes, and errors are joined, not dropped
// ---------------------------------------------------------------------------

// Use closes the resource it was given ownership of, joining the close
// error with the body error so neither is silently lost. Callers pass
// ownership away and never call Close themselves.
func Use(ctx context.Context, r io.Closer, fn func(ctx context.Context) error) error {
	bodyErr := fn(ctx)
	closeErr := r.Close()
	return errors.Join(bodyErr, closeErr)
}

// ---------------------------------------------------------------------------
// Transaction boundary: the interface is owned by the consumer
// ---------------------------------------------------------------------------

// TxManager is defined HERE, in the package that needs it, shaped exactly
// the way this domain wants it (context first, error-returning closure).
// It is not the storage layer's interface with 14 methods imported out of
// convenience. The storage adapter implements it with whatever primitives
// its database actually has.
type TxManager interface {
	WithinTx(ctx context.Context, fn func(ctx context.Context) error) error
}

// Checkout runs fn inside a transaction; domain code depends on the
// abstraction, never on database/sql.
func Checkout(ctx context.Context, tx TxManager, fn func(ctx context.Context) error) error {
	return tx.WithinTx(ctx, fn)
}

// ---------------------------------------------------------------------------
// Idempotency + concurrent mutation guard
// ---------------------------------------------------------------------------

// IdempotencyKey deduplicates retried submissions. It is a validated type,
// not a raw string, so handlers cannot pass empty keys by accident.
type IdempotencyKey string

// NewIdempotencyKey validates and wraps a client-supplied key.
func NewIdempotencyKey(raw string) (IdempotencyKey, error) {
	if len(raw) < 8 {
		return "", fmt.Errorf("idempotency key must be at least 8 characters")
	}
	return IdempotencyKey(raw), nil
}

// Valid reports whether the zero-value check passes.
func (k IdempotencyKey) Valid() bool { return len(k) >= 8 }

// SubmissionResult reports what happened to a submission attempt.
type SubmissionResult struct {
	OrderID  OrderID
	Original bool // true if this call created the order, false if it was a duplicate
}

// OrderService accepts submissions exactly once per idempotency key and
// guards in-memory state with a mutex (the optimistic-version variant is
// shown on Ledger below).
type OrderService struct {
	mu       sync.Mutex
	seen     map[IdempotencyKey]SubmissionResult
	generate func() (OrderID, error)
}

// NewOrderService builds a service; generate produces order IDs.
func NewOrderService(generate func() (OrderID, error)) *OrderService {
	return &OrderService{seen: map[IdempotencyKey]SubmissionResult{}, generate: generate}
}

// Submit is idempotent per key: concurrent retries see the same result
// instead of double-charging the customer.
func (s *OrderService) Submit(key IdempotencyKey) (SubmissionResult, error) {
	if !key.Valid() {
		return SubmissionResult{}, NewError(CodeInvalidInput, "submit", fmt.Errorf("invalid idempotency key"))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if res, ok := s.seen[key]; ok {
		duplicate := res
		duplicate.Original = false // only the caller that created the order sees Original=true
		return duplicate, nil
	}
	id, err := s.generate()
	if err != nil {
		return SubmissionResult{}, NewError(CodeConflict, "submit", err)
	}
	res := SubmissionResult{OrderID: id, Original: true}
	s.seen[key] = res
	return res, nil
}

// ---------------------------------------------------------------------------
// Optimistic concurrency: version-checked mutation
// ---------------------------------------------------------------------------

// Ledger is an aggregate mutated under optimistic concurrency: callers read
// a version and their write only lands if nobody else moved the version.
type Ledger struct {
	mu      sync.Mutex
	balance int64
	version uint64
}

// Balance reports the current balance and version.
func (l *Ledger) Balance() (int64, uint64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.balance, l.version
}

// Withdraw applies a withdrawal only if version still matches; on a stale
// version it returns a conflict error instead of silently corrupting state.
func (l *Ledger) Withdraw(amountCents int64, seenVersion uint64) error {
	if amountCents <= 0 {
		return NewError(CodeInvalidInput, "withdraw", fmt.Errorf("amount must be positive"))
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.version != seenVersion {
		return NewError(CodeConflict, "withdraw", fmt.Errorf("stale read: version %d, want %d", seenVersion, l.version))
	}
	if l.balance-amountCents < 0 {
		return NewError(CodeConflict, "withdraw", fmt.Errorf("insufficient funds: %d", l.balance))
	}
	l.balance -= amountCents
	l.version++
	return nil
}

// ---------------------------------------------------------------------------
// Immutable-by-convention: defensive copying at the boundary
// ---------------------------------------------------------------------------

// Basket holds line items. The slice is private; accessors return copies,
// so no caller can mutate the aggregate's internals behind its back.
type Basket struct {
	items []string
	tags  map[string]string
}

// NewBasket builds a basket, copying the inputs.
func NewBasket(items []string, tags map[string]string) Basket {
	b := Basket{items: make([]string, len(items)), tags: make(map[string]string, len(tags))}
	copy(b.items, items)
	for k, v := range tags {
		b.tags[k] = v
	}
	return b
}

// Items returns a defensive copy; mutating it never touches the basket.
func (b Basket) Items() []string {
	out := make([]string, len(b.items))
	copy(out, b.items)
	return out
}

// Tags returns a defensive copy of the tag map.
func (b Basket) Tags() map[string]string {
	out := make(map[string]string, len(b.tags))
	for k, v := range b.tags {
		out[k] = v
	}
	return out
}
