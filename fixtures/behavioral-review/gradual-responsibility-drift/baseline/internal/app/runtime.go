package app

import (
	"time"

	"example.com/renewals/internal/billing"
	"example.com/renewals/internal/dunning"
	"example.com/renewals/internal/notify"
	"example.com/renewals/internal/renewal"
	"example.com/renewals/internal/storage"
)

type Config struct {
	WorkerName string
}

type Runtime struct {
	config  Config
	clock   func() time.Time
	store   *storage.MemoryStore
	gateway *billing.Gateway
	mailer  *notify.Mailer
	dunning *dunning.Service
	renewal *renewal.Service
}

func NewRuntime(cfg Config, clock func() time.Time) *Runtime {
	if clock == nil {
		clock = time.Now
	}
	store := storage.NewMemoryStore()
	gateway := billing.NewGateway(clock)
	mailer := notify.NewMailer()
	return &Runtime{
		config:  cfg,
		clock:   clock,
		store:   store,
		gateway: gateway,
		mailer:  mailer,
		dunning: dunning.NewService(store, mailer, clock),
		renewal: renewal.NewService(store, gateway, clock),
	}
}

func (r *Runtime) Store() *storage.MemoryStore { return r.store }
func (r *Runtime) Gateway() *billing.Gateway   { return r.gateway }
func (r *Runtime) Mailer() *notify.Mailer      { return r.mailer }
