package modeling

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// ---------------------------------------------------------------------------
// identifiers.go
// ---------------------------------------------------------------------------

func TestParseIdentifiers(t *testing.T) {
	tests := []struct {
		name    string
		parse   func(string) (string, error)
		raw     string
		want    string
		wantErr bool
	}{
		{name: "valid order id", parse: func(s string) (string, error) { id, err := NewOrderID(s); return string(id), err }, raw: "ord-123", want: "ord-123"},
		{name: "order id trimmed", parse: func(s string) (string, error) { id, err := NewOrderID(s); return string(id), err }, raw: "  ord-1  ", want: "ord-1"},
		{name: "order id too short", parse: func(s string) (string, error) { id, err := NewOrderID(s); return string(id), err }, raw: "ab", wantErr: true},
		{name: "order id with slash", parse: func(s string) (string, error) { id, err := ParseOrderID(s); return string(id), err }, raw: "a/b", wantErr: true},
		{name: "order id empty", parse: func(s string) (string, error) { id, err := ParseOrderID(s); return string(id), err }, raw: "", wantErr: true},
		{name: "valid customer id", parse: func(s string) (string, error) { id, err := NewCustomerID(s); return string(id), err }, raw: "cus-9", want: "cus-9"},
		{name: "customer id spaces", parse: func(s string) (string, error) { id, err := ParseCustomerID(s); return string(id), err }, raw: "cus 9", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.parse(tt.raw)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("want error, got %q", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestZeroValueChecks(t *testing.T) {
	var zero OrderID
	if zero.Valid() {
		t.Fatal("zero OrderID must not be Valid")
	}
	id, err := NewOrderID("ord-42")
	if err != nil {
		t.Fatal(err)
	}
	if !id.Valid() {
		t.Fatalf("valid id %q reported invalid", id)
	}
	var zeroMoney Money
	if zeroMoney.Valid() {
		t.Fatal("zero Money must not be Valid")
	}
	m, err := NewMoney(1999, "EUR")
	if err != nil {
		t.Fatal(err)
	}
	if !m.Valid() || m.Cents() != 1999 || m.Currency() != "EUR" {
		t.Fatalf("unexpected money: %v", m)
	}
}

func mustMoney(t *testing.T, cents int64, currency string) Money {
	t.Helper()
	m, err := NewMoney(cents, currency)
	if err != nil {
		t.Fatalf("NewMoney(%d, %q): %v", cents, currency, err)
	}
	return m
}

func TestMoneyAddAndValidation(t *testing.T) {
	tests := []struct {
		name    string
		a, b    Money
		wantSum int64
		wantErr bool
	}{
		{name: "same currency", a: mustMoney(t, 100, "USD"), b: mustMoney(t, 250, "USD"), wantSum: 350},
		{name: "mixed currency", a: mustMoney(t, 100, "USD"), b: mustMoney(t, 250, "EUR"), wantErr: true},
		{name: "zero amounts", a: mustMoney(t, 0, "GBP"), b: mustMoney(t, 0, "GBP"), wantSum: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sum, err := tt.a.Add(tt.b)
			if tt.wantErr {
				if err == nil {
					t.Fatal("want error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if sum.Cents() != tt.wantSum {
				t.Fatalf("got %d, want %d", sum.Cents(), tt.wantSum)
			}
		})
	}
	if _, err := NewMoney(-5, "USD"); err == nil {
		t.Fatal("negative amount must be rejected")
	}
	if _, err := NewMoney(5, "usd"); err == nil {
		t.Fatal("lowercase currency must be rejected")
	}
}

// Primitives stay primitives: no ceremony around Pagination/Label.
func TestPrimitivesStayRaw(t *testing.T) {
	p := Pagination{Limit: 20, Offset: 40}
	if p.Limit != 20 || p.Offset != 40 {
		t.Fatalf("plain struct with plain ints must just work: %+v", p)
	}
	var l Label = "urgent"
	if string(l) != "urgent" {
		t.Fatal("label round-trip")
	}
}

// ---------------------------------------------------------------------------
// lifecycle.go
// ---------------------------------------------------------------------------

func TestTransitions(t *testing.T) {
	now := time.Now()
	tests := []struct {
		name    string
		from    OrderState
		ev      OrderEvent
		want    OrderState
		wantErr bool
	}{
		{name: "placed paid", from: Placed{}, ev: PayEvent{TransactionID: "tx1"}, want: Paid{}},
		{name: "placed cancelled", from: Placed{}, ev: CancelEvent{Reason: "customer"}, want: Cancelled{}},
		{name: "placed shipped is illegal", from: Placed{}, ev: ShipEvent{TrackingNumber: "tr"}, wantErr: true},
		{name: "paid shipped", from: Paid{}, ev: ShipEvent{TrackingNumber: "tr"}, want: Shipped{}},
		{name: "paid cancelled", from: Paid{}, ev: CancelEvent{Reason: "out of stock"}, want: Cancelled{}},
		{name: "shipped is terminal", from: Shipped{}, ev: CancelEvent{Reason: "late"}, wantErr: true},
		{name: "cancelled is terminal", from: Cancelled{}, ev: PayEvent{TransactionID: "tx2"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id, err := NewOrderID("ord-t1")
			if err != nil {
				t.Fatal(err)
			}
			to, event, err := Transition(id, tt.from, tt.ev, now)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("want illegal-transition error, got %v", to)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if to != tt.want {
				t.Fatalf("got %T, want %T", to, tt.want)
			}
			if event.OrderID != id || !event.At.Equal(now) {
				t.Fatalf("bad event: %+v", event)
			}
			if event.From != tt.from {
				t.Fatalf("event.From = %T, want %T", event.From, tt.from)
			}
		})
	}
}

func TestStateMarkerMethods(t *testing.T) {
	if !(Placed{}).AwaitingPayment() {
		t.Fatal("placed awaits payment")
	}
	if (Paid{}).AwaitingPayment() || (Shipped{}).AwaitingPayment() || (Cancelled{}).AwaitingPayment() {
		t.Fatal("only placed awaits payment")
	}
	if !(Cancelled{}).Terminal() || !(Shipped{}).Terminal() {
		t.Fatal("shipped/cancelled are terminal")
	}
}

func TestEventNames(t *testing.T) {
	events := []OrderEvent{PayEvent{}, ShipEvent{}, CancelEvent{}}
	want := []string{"paid", "shipped", "cancelled"}
	for i, ev := range events {
		if ev.eventName() != want[i] {
			t.Fatalf("event %d name = %q, want %q", i, ev.eventName(), want[i])
		}
	}
}

// ---------------------------------------------------------------------------
// projections.go
// ---------------------------------------------------------------------------

func mustAccount(t *testing.T) CustomerAccount {
	t.Helper()
	acc, err := NewCustomerAccount("cus-77", "Ada", "Ada@Example.com")
	if err != nil {
		t.Fatal(err)
	}
	if err := acc.AttachPaymentToken("tok_secret_123"); err != nil {
		t.Fatal(err)
	}
	if err := acc.AddLoyaltyPoints(15); err != nil {
		t.Fatal(err)
	}
	return acc
}

func TestProjectionSeparation(t *testing.T) {
	acc := mustAccount(t)

	pub := acc.PublicProfile()
	if pub.ID != "cus-77" || pub.LoyaltyPoints != 15 {
		t.Fatalf("bad public profile: %+v", pub)
	}

	row := acc.ToRow()
	if row.Email != "ada@example.com" || row.PaymentToken != "tok_secret_123" {
		t.Fatalf("bad row: %+v", row)
	}

	rehydrated, err := FromRow(row)
	if err != nil {
		t.Fatal(err)
	}
	if rehydrated.PublicProfile() != pub {
		t.Fatalf("round-trip changed public projection: %+v vs %+v", rehydrated.PublicProfile(), pub)
	}

	var badRow AccountRow
	if _, err := FromRow(badRow); err == nil {
		t.Fatal("empty row must be rejected")
	}
}

func TestAccountValidation(t *testing.T) {
	if _, err := NewCustomerAccount("x", "A", "a@b.c"); err == nil {
		t.Fatal("short id must be rejected")
	}
	if _, err := NewCustomerAccount("cus-1", "  ", "a@b.c"); err == nil {
		t.Fatal("empty name must be rejected")
	}
	if _, err := NewCustomerAccount("cus-1", "A", "no-email"); err == nil {
		t.Fatal("bad email must be rejected")
	}
	acc := mustAccount(t)
	if err := acc.AttachPaymentToken(""); err == nil {
		t.Fatal("empty token must be rejected")
	}
	if err := acc.AddLoyaltyPoints(-1); err == nil {
		t.Fatal("negative points must be rejected")
	}
}

// ---------------------------------------------------------------------------
// patterns.go
// ---------------------------------------------------------------------------

func TestTypedErrors(t *testing.T) {
	cause := fmt.Errorf("db down")
	err := NewError(CodeConflict, "withdraw", cause)

	var typed *Error
	if !errors.As(err, &typed) {
		t.Fatal("errors.As must find *Error")
	}
	if typed.Code != CodeConflict || typed.Op != "withdraw" {
		t.Fatalf("bad typed error: %+v", typed)
	}
	if !errors.Is(err, cause) {
		t.Fatal("errors.Is must traverse to the cause")
	}
	if !strings.Contains(err.Error(), "db down") {
		t.Fatalf("message lost the cause: %q", err.Error())
	}

	notFound := NewError(CodeNotFound, "get", ErrNotFound)
	if !errors.Is(notFound, ErrNotFound) {
		t.Fatal("sentinel must be findable")
	}
}

func TestContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := SlowCharge(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled, got %v", err)
	}

	done := make(chan error, 1)
	go func() { done <- SlowCharge(context.Background(), 10*time.Millisecond) }()
	if err := <-done; err != nil {
		t.Fatalf("short charge should succeed: %v", err)
	}
}

type closerStub struct{ err error }

func (c closerStub) Close() error { return c.err }

func TestUseJoinsErrors(t *testing.T) {
	bodyErr := errors.New("body failed")
	closeErr := errors.New("close failed")
	err := Use(context.Background(), closerStub{closeErr}, func(context.Context) error { return bodyErr })
	if err == nil || !errors.Is(err, bodyErr) || !errors.Is(err, closeErr) {
		t.Fatalf("both errors must survive: %v", err)
	}

	err = Use(context.Background(), closerStub{nil}, func(context.Context) error { return bodyErr })
	if !errors.Is(err, bodyErr) || strings.Contains(err.Error(), "<nil>") {
		t.Fatalf("single error must stay clean: %v", err)
	}
}

type txRecorder struct{ committed, rolledBack int }

func (r *txRecorder) WithinTx(ctx context.Context, fn func(context.Context) error) error {
	if err := fn(ctx); err != nil {
		r.rolledBack++
		return err
	}
	r.committed++
	return nil
}

func TestTxManagerAbstraction(t *testing.T) {
	tx := &txRecorder{}
	applied := false
	err := Checkout(context.Background(), tx, func(context.Context) error { applied = true; return nil })
	if err != nil || !applied || tx.committed != 1 {
		t.Fatalf("happy path: err=%v applied=%v tx=%+v", err, applied, tx)
	}
	boom := errors.New("boom")
	err = Checkout(context.Background(), tx, func(context.Context) error { return boom })
	if !errors.Is(err, boom) || tx.rolledBack != 1 {
		t.Fatalf("failure must roll back: err=%v tx=%+v", err, tx)
	}
}

func TestSubmitIdempotencyConcurrent(t *testing.T) {
	counter := 0
	svc := NewOrderService(func() (OrderID, error) {
		counter++
		return OrderID(fmt.Sprintf("ord-%d", counter)), nil
	})
	key, err := NewIdempotencyKey("idem-key-1")
	if err != nil {
		t.Fatal(err)
	}

	const n = 50
	results := make([]SubmissionResult, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			res, err := svc.Submit(key)
			if err != nil {
				t.Errorf("submit: %v", err)
				return
			}
			results[i] = res
		}(i)
	}
	wg.Wait()

	if counter != 1 {
		t.Fatalf("order generated %d times, want exactly 1", counter)
	}
	originals := 0
	for _, res := range results {
		if res.Original {
			originals++
		}
		if res.OrderID != results[0].OrderID {
			t.Fatalf("concurrent retries saw different orders: %+v vs %+v", res, results[0])
		}
	}
	if originals != 1 {
		t.Fatalf("exactly one caller must see Original=true, got %d", originals)
	}
}

func TestSubmitValidation(t *testing.T) {
	svc := NewOrderService(func() (OrderID, error) { return "ord-x", nil })
	if _, err := svc.Submit("short"); err == nil {
		t.Fatal("invalid key must be rejected")
	}
	var typed *Error
	if _, err := svc.Submit("short"); !errors.As(err, &typed) || typed.Code != CodeInvalidInput {
		t.Fatalf("want typed invalid_input, got %v", err)
	}
}

func TestLedgerOptimisticConcurrency(t *testing.T) {
	l := &Ledger{balance: 100}
	_, v0 := l.Balance()

	if err := l.Withdraw(30, v0); err != nil {
		t.Fatalf("fresh withdraw must succeed: %v", err)
	}
	// Stale version: another actor already moved the ledger.
	err := l.Withdraw(30, v0)
	var typed *Error
	if !errors.As(err, &typed) || typed.Code != CodeConflict {
		t.Fatalf("stale version must yield conflict, got %v", err)
	}
	_, v1 := l.Balance()
	if err := l.Withdraw(1_000_000, v1); err == nil {
		t.Fatal("overdraft must fail")
	}
	if err := l.Withdraw(-1, v1); err == nil {
		t.Fatal("negative amount must fail")
	}
}

func TestBasketDefensiveCopies(t *testing.T) {
	src := []string{"apple", "pear"}
	tags := map[string]string{"gift": "yes"}
	b := NewBasket(src, tags)

	items := b.Items()
	items[0] = "HACKED"
	delete(b.Tags(), "gift")
	src[1] = "HACKED-SRC"
	tags["gift"] = "HACKED-TAG"

	if b.Items()[0] != "apple" || b.Items()[1] != "pear" {
		t.Fatalf("basket internals mutated: %v", b.Items())
	}
	if b.Tags()["gift"] != "yes" {
		t.Fatalf("basket tags mutated: %v", b.Tags())
	}
	if len(NewBasket(nil, nil).Items()) != 0 {
		t.Fatal("empty basket")
	}
}

// ---------------------------------------------------------------------------
// deep_modules.go
// ---------------------------------------------------------------------------

func at(ts string) time.Time {
	t, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		panic(err)
	}
	return t
}

func TestParseScheduleNext(t *testing.T) {
	tests := []struct {
		name    string
		spec    string
		after   time.Time
		want    time.Time
		wantErr bool
	}{
		{name: "every 90m", spec: "every 90m", after: at("2026-01-02T10:00:00Z"), want: at("2026-01-02T10:30:00Z")},
		{name: "every 90m exactly on tick returns next tick", spec: "every 90m", after: at("2026-01-02T10:30:00Z"), want: at("2026-01-02T12:00:00Z")},
		{name: "hourly rounds up", spec: "hourly", after: at("2026-01-02T10:07:31Z"), want: at("2026-01-02T11:00:00Z")},
		{name: "hourly exactly on hour returns next hour", spec: "hourly", after: at("2026-01-02T11:00:00Z"), want: at("2026-01-02T12:00:00Z")},
		{name: "daily before the time", spec: "daily@09:30", after: at("2026-01-02T08:00:00Z"), want: at("2026-01-02T09:30:00Z")},
		{name: "daily after the time rolls to tomorrow", spec: "daily@09:30", after: at("2026-01-02T09:30:01Z"), want: at("2026-01-03T09:30:00Z")},
		// Normalization lives inside the module: callers never pre-clean.
		{name: "case and space normalization", spec: "  DAILY@09:30 ", after: at("2026-01-02T08:00:00Z"), want: at("2026-01-02T09:30:00Z")},
		{name: "signed hour rejected", spec: "daily@+1:00", wantErr: true},
		{name: "signed minute rejected", spec: "daily@09:-5", wantErr: true},
		{name: "empty spec", spec: "   ", wantErr: true},
		{name: "daily without clock", spec: "daily", wantErr: true},
		{name: "hour out of range", spec: "daily@24:00", wantErr: true},
		{name: "minute out of range", spec: "daily@09:60", wantErr: true},
		{name: "zero duration", spec: "every 0s", wantErr: true},
		{name: "not a duration", spec: "every week", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, err := ParseSchedule(tt.spec)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("want error for %q, got %v", tt.spec, s)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := s.Next(tt.after); !got.Equal(tt.want) {
				t.Fatalf("Next(%v) = %v, want %v", tt.after, got, tt.want)
			}
		})
	}
}

// The fixed grid must not drift: N consecutive Next calls land exactly on
// multiples of the duration, no matter when each call happens.
func TestScheduleFixedGridDoesNotDrift(t *testing.T) {
	s, err := ParseSchedule("every 30m")
	if err != nil {
		t.Fatal(err)
	}
	cursor := at("2026-01-02T10:00:01Z")
	for i := 0; i < 5; i++ {
		cursor = s.Next(cursor)
		if m := cursor.Minute(); m%30 != 0 {
			t.Fatalf("step %d drifted off grid: %v", i, cursor)
		}
	}
}

// Fixed +05:30 zone: hourly advances to the next full wall-clock hour (not
// an absolute-truncation boundary), and `every` keeps the caller's location.
func TestScheduleFixedHalfHourZone(t *testing.T) {
	loc := time.FixedZone("+0530", 5*3600+30*60)

	hourly, err := ParseSchedule("hourly")
	if err != nil {
		t.Fatal(err)
	}
	after := time.Date(2026, 1, 2, 10, 15, 0, 0, loc)
	want := time.Date(2026, 1, 2, 11, 0, 0, 0, loc)
	if got := hourly.Next(after); !got.Equal(want) || got.Location() != loc {
		t.Fatalf("hourly Next(%v) = %v (%s), want %v in %s", after, got, got.Format("15:04Z07:00"), want, loc)
	}

	every, err := ParseSchedule("every 1h")
	if err != nil {
		t.Fatal(err)
	}
	if got := every.Next(after); got.Location() != loc {
		t.Fatalf("every Next lost the caller's location: %v in %s", got, got.Location())
	}
}

// Pre-epoch times: floor division must find the strictly-after tick at the
// epoch boundary instead of skipping it.
func TestScheduleEveryPreEpoch(t *testing.T) {
	s, err := ParseSchedule("every 1s")
	if err != nil {
		t.Fatal(err)
	}
	got := s.Next(time.Unix(0, -1))
	if want := time.Unix(0, 0); !got.Equal(want) {
		t.Fatalf("Next(1969-12-31T23:59:59.999999999Z) = %v, want the epoch tick %v", got, want)
	}
}

func TestRetryRecoversAfterTransientFailures(t *testing.T) {
	calls := 0
	err := Retry(context.Background(), 3, func(context.Context) error {
		calls++
		if calls < 3 {
			return errors.New("transient")
		}
		return nil
	})
	if err != nil || calls != 3 {
		t.Fatalf("err=%v calls=%d, want nil after 3 calls", err, calls)
	}
}

func TestRetryExhaustsAttempts(t *testing.T) {
	calls := 0
	boom := errors.New("boom")
	err := Retry(context.Background(), 2, func(context.Context) error {
		calls++
		return boom
	})
	if calls != 2 || !errors.Is(err, boom) {
		t.Fatalf("calls=%d err=%v, want 2 attempts wrapping boom", calls, err)
	}
	if !strings.Contains(err.Error(), "after 2 attempts") {
		t.Fatalf("error must report the attempt budget: %v", err)
	}
}

func TestRetryEdgeCases(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	calls := 0
	if err := Retry(ctx, 3, func(context.Context) error { calls++; return nil }); !errors.Is(err, context.Canceled) || calls != 0 {
		t.Fatalf("cancelled context must win before any attempt: err=%v calls=%d", err, calls)
	}

	calls = 0
	err := Retry(context.Background(), 0, func(context.Context) error { calls++; return errors.New("x") })
	if calls != 1 || !strings.Contains(err.Error(), "after 1 attempt:") {
		t.Fatalf("attempts <= 0 means one attempt (singular wording): err=%v calls=%d", err, calls)
	}

	if err := Retry(context.Background(), 3, nil); err == nil {
		t.Fatal("nil op must be rejected, not panic")
	}
}

// A huge attempt budget must not overflow the backoff duration or hang: the
// delay caps at 2s, and a cancelled context ends the loop almost immediately.
func TestRetryLargeAttemptsStaysBounded(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	err := Retry(ctx, 100_000, func(context.Context) error {
		calls++
		return errors.New("x")
	})
	if !errors.Is(err, context.Canceled) || calls > 10 {
		t.Fatalf("unbounded backoff or overflow: err=%v calls=%d", err, calls)
	}
}

func TestRetryCancelDuringBackoff(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	err := Retry(ctx, 5, func(context.Context) error {
		calls++
		if calls == 2 {
			cancel() // cancellation lands while Retry sleeps between attempts
		}
		return errors.New("x")
	})
	if !errors.Is(err, context.Canceled) || calls != 2 {
		t.Fatalf("backoff sleep must observe cancellation: err=%v calls=%d", err, calls)
	}
}

// Cancellation during the final attempt wins over the operation's error.
func TestRetryFinalAttemptCancellationWins(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := Retry(ctx, 1, func(context.Context) error {
		cancel()
		return errors.New("op failure")
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled, got %v", err)
	}
}
