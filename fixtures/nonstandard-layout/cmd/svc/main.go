// Command svc runs the nonstandard-layout invoice service.
package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"time"

	"example.com/fixtures/nonstandard-layout/adapters/pg"
	kithttp "example.com/fixtures/nonstandard-layout/api/http"
	"example.com/fixtures/nonstandard-layout/pkg/core"
)

func main() {
	addr := ":8090"
	if v := os.Getenv("LISTEN_ADDR"); v != "" {
		addr = v
	}

	db := pg.New()
	defer func() { _ = db.Close() }()

	seed := mustInvoice("inv-2026-0001", "cus-8899")
	if err := db.Upsert(context.Background(), pg.Row{
		ID:          seed.ID(),
		Customer:    seed.Customer(),
		AmountCents: seed.AmountCents(),
		Currency:    seed.Currency(),
		IssuedAt:    seed.IssuedAt().Unix(),
	}); err != nil {
		log.Fatalf("seed: %v", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /invoices", func(w http.ResponseWriter, r *http.Request) {
		invoices, err := db.Find(r.Context(), core.InvoiceFilter{Currency: "EUR", Limit: 50})
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		kithttp.ServeJSON(w, invoices)
	})

	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	log.Printf("svc listening on %s", addr)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("server: %v", err)
	}
}

func mustInvoice(idRaw, customerRaw string) core.Invoice {
	id, err := core.NewInvoiceID(idRaw)
	if err != nil {
		log.Fatalf("seed id: %v", err)
	}
	customer, err := core.NewCustomerRef(customerRaw)
	if err != nil {
		log.Fatalf("seed customer: %v", err)
	}
	inv, err := core.NewInvoice(id, customer, 4900, "EUR", time.Now())
	if err != nil {
		log.Fatalf("seed invoice: %v", err)
	}
	return inv
}
