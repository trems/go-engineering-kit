package dunning

import (
	"context"
	"time"

	"example.com/renewals/internal/domain"
)

const (
	defaultGracePeriod = 48 * time.Hour
	defaultMaxAttempts = 3
	retryStep          = 24 * time.Hour
)

type InvoiceStore interface {
	ListOverdueInvoices(ctx context.Context) ([]domain.Invoice, error)
	SaveInvoice(ctx context.Context, inv domain.Invoice) error
}

type Notifier interface {
	SendDunningNotice(ctx context.Context, inv domain.Invoice) error
}

type Service struct {
	store       InvoiceStore
	notifier    Notifier
	clock       func() time.Time
	gracePeriod time.Duration
	maxAttempts int
}

func NewService(store InvoiceStore, notifier Notifier, clock func() time.Time) *Service {
	if clock == nil {
		clock = time.Now
	}
	return &Service{
		store:       store,
		notifier:    notifier,
		clock:       clock,
		gracePeriod: defaultGracePeriod,
		maxAttempts: defaultMaxAttempts,
	}
}

func (s *Service) ProcessOverdue(ctx context.Context) (domain.DunningReport, error) {
	invoices, err := s.store.ListOverdueInvoices(ctx)
	if err != nil {
		return domain.DunningReport{}, err
	}
	now := s.clock()
	var report domain.DunningReport
	for _, inv := range invoices {
		if !s.isEligible(inv, now) {
			report.Skipped++
			continue
		}
		inv.Attempts++
		if inv.Attempts >= s.maxAttempts {
			inv.Status = domain.StatusPastDue
			inv.NextRetryAt = time.Time{}
			report.PastDue++
		} else {
			inv.NextRetryAt = now.Add(time.Duration(inv.Attempts) * retryStep)
			report.Notified++
		}
		if err := s.store.SaveInvoice(ctx, inv); err != nil {
			return report, err
		}
		if err := s.notifier.SendDunningNotice(ctx, inv); err != nil {
			return report, err
		}
	}
	return report, nil
}

func (s *Service) isEligible(inv domain.Invoice, now time.Time) bool {
	if inv.Status != domain.StatusActive {
		return false
	}
	if inv.AmountCents <= 0 {
		return false
	}
	if now.Sub(inv.DueAt) < s.gracePeriod {
		return false
	}
	if inv.Attempts >= s.maxAttempts {
		return false
	}
	if !inv.NextRetryAt.IsZero() && now.Before(inv.NextRetryAt) {
		return false
	}
	return true
}
