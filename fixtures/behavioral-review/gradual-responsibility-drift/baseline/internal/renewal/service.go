package renewal

import (
	"context"
	"time"

	"example.com/renewals/internal/domain"
)

const billingCycle = 30 * 24 * time.Hour

type SubscriptionStore interface {
	ListSubscriptions(ctx context.Context) ([]domain.Subscription, error)
	SaveSubscription(ctx context.Context, sub domain.Subscription) error
}

type Charger interface {
	Charge(ctx context.Context, req domain.ChargeRequest) (domain.ChargeResult, error)
}

type Service struct {
	store   SubscriptionStore
	charger Charger
	clock   func() time.Time
}

func NewService(store SubscriptionStore, charger Charger, clock func() time.Time) *Service {
	if clock == nil {
		clock = time.Now
	}
	return &Service{
		store:   store,
		charger: charger,
		clock:   clock,
	}
}

func (s *Service) ChargeSubscription(ctx context.Context, sub domain.Subscription) (domain.Subscription, error) {
	res, err := s.charger.Charge(ctx, domain.ChargeRequest{
		SubscriptionID: sub.ID,
		CustomerID:     sub.CustomerID,
		AmountCents:    sub.AmountCents,
	})
	if err != nil {
		return sub, err
	}
	chargedAt := res.ChargedAt
	if chargedAt.IsZero() {
		chargedAt = s.clock()
	}
	sub.LastChargedAt = chargedAt
	sub.NextBillingAt = chargedAt.Add(billingCycle)
	sub.Attempts = 0
	sub.NextRetryAt = time.Time{}
	if err := s.store.SaveSubscription(ctx, sub); err != nil {
		return sub, err
	}
	return sub, nil
}
