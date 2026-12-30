package notify

import (
	"context"

	"example.com/renewals/internal/domain"
)

type Notice struct {
	Kind       string
	CustomerID string
	SubjectID  string
	Status     domain.AccountStatus
}

type Mailer struct {
	sent []Notice
}

func NewMailer() *Mailer {
	return &Mailer{}
}

func (m *Mailer) SendRenewalNotice(ctx context.Context, sub domain.Subscription) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.sent = append(m.sent, Notice{
		Kind:       "renewal",
		CustomerID: sub.CustomerID,
		SubjectID:  sub.ID,
		Status:     sub.Status,
	})
	return nil
}

func (m *Mailer) SendDunningNotice(ctx context.Context, inv domain.Invoice) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.sent = append(m.sent, Notice{
		Kind:       "dunning",
		CustomerID: inv.CustomerID,
		SubjectID:  inv.ID,
		Status:     inv.Status,
	})
	return nil
}

func (m *Mailer) Sent() []Notice {
	out := make([]Notice, len(m.sent))
	copy(out, m.sent)
	return out
}
