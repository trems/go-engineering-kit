package app

import (
	"context"

	"example.com/renewals/internal/domain"
	"example.com/renewals/internal/notify"
	"example.com/renewals/internal/renewal"
	"example.com/renewals/internal/scheduler"
	"example.com/renewals/internal/storage"
)

func (r *Runtime) RegisterJobs(sched *scheduler.Runner) error {
	if err := sched.Register("dunning", func(ctx context.Context) error {
		_, err := r.dunning.ProcessOverdue(ctx)
		return err
	}); err != nil {
		return err
	}
	return sched.Register("renewal", func(ctx context.Context) error {
		return runRenewalPass(ctx, r.store, r.renewal, r.mailer)
	})
}

func runRenewalPass(ctx context.Context, store *storage.MemoryStore, svc *renewal.Service, mailer *notify.Mailer) error {
	subs, err := store.ListSubscriptions(ctx)
	if err != nil {
		return err
	}
	for _, sub := range subs {
		if sub.Status == domain.StatusCanceled {
			continue
		}
		updated, err := svc.ChargeSubscription(ctx, sub)
		if err != nil {
			return err
		}
		if err := mailer.SendRenewalNotice(ctx, updated); err != nil {
			return err
		}
	}
	return nil
}
