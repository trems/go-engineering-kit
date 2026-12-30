package billing

import (
	"context"
	"fmt"
	"time"

	"example.com/renewals/internal/domain"
)

type Gateway struct {
	clock   func() time.Time
	errs    map[string]error
	charges []domain.ChargeRequest
}

func NewGateway(clock func() time.Time) *Gateway {
	if clock == nil {
		clock = time.Now
	}
	return &Gateway{
		clock: clock,
		errs:  map[string]error{},
	}
}

func (g *Gateway) SetError(subscriptionID string, err error) {
	g.errs[subscriptionID] = err
}

func (g *Gateway) Charge(ctx context.Context, req domain.ChargeRequest) (domain.ChargeResult, error) {
	if err := ctx.Err(); err != nil {
		return domain.ChargeResult{}, err
	}
	g.charges = append(g.charges, req)
	if err, ok := g.errs[req.SubscriptionID]; ok {
		return domain.ChargeResult{}, err
	}
	return domain.ChargeResult{
		TransactionID: fmt.Sprintf("tx-%s-%d", req.SubscriptionID, len(g.charges)),
		ChargedAt:     g.clock(),
	}, nil
}

func (g *Gateway) Charges() []domain.ChargeRequest {
	out := make([]domain.ChargeRequest, len(g.charges))
	copy(out, g.charges)
	return out
}
