package domain

import "time"

type AccountStatus string

const (
	StatusActive   AccountStatus = "active"
	StatusPaused   AccountStatus = "paused"
	StatusPastDue  AccountStatus = "past_due"
	StatusCanceled AccountStatus = "canceled"
)

type Subscription struct {
	ID            string
	CustomerID    string
	PlanCode      string
	AmountCents   int64
	Status        AccountStatus
	NextBillingAt time.Time
	LastChargedAt time.Time
	Attempts      int
	NextRetryAt   time.Time
}

type Invoice struct {
	ID          string
	CustomerID  string
	AmountCents int64
	Status      AccountStatus
	DueAt       time.Time
	Attempts    int
	NextRetryAt time.Time
}

type ChargeRequest struct {
	SubscriptionID string
	CustomerID     string
	AmountCents    int64
}

type ChargeResult struct {
	TransactionID string
	ChargedAt     time.Time
}

type RenewalReport struct {
	Charged int
	Retried int
	PastDue int
	Skipped int
}

type DunningReport struct {
	Notified int
	PastDue  int
	Skipped  int
}

type Event struct {
	Kind      string
	SubjectID string
	At        time.Time
}

// TransientError signals a temporary upstream charge failure that may be retried.
type TransientError struct {
	Cause error
}

func (e *TransientError) Error() string {
	if e.Cause == nil {
		return "transient charge error"
	}
	return "transient charge error: " + e.Cause.Error()
}

func (e *TransientError) Unwrap() error {
	return e.Cause
}
