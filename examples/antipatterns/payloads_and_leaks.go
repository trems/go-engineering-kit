//go:build antipattern

package antipatterns

import (
	"context"
	"encoding/json"

	"example.com/go-kit-examples/modeling"
)

// BAD: map[string]any as a domain payload. Fields are misspelled at
// runtime, every consumer needs a type assertion, and no compiler or
// linter can protect the structure. Use typed structs with constructors.
func buildPayload(orderID, customer string) map[string]any {
	return map[string]any{
		"order_id":    orderID,
		"customer_id": customer,
		"total_cents": 1999,
		"total_cur":   "USD",
		"totalAmount": "19.99", // a second, differently-shaped copy of the same data
	}
}

// BAD: silently turning an infrastructure error into an empty slice (S38).
// The caller cannot distinguish "customer has no orders" from "the
// database is down", retries stop, and dashboards show a healthy zero.
func listOrdersSwallowingError(ctx context.Context, repo Repo) []string {
	rows, err := repo.List(ctx)
	if err != nil {
		return []string{} // infra failure disguised as a clean, empty result
	}
	return rows
}

// Repo is a stand-in repository boundary for the exhibits above.
type Repo interface {
	List(ctx context.Context) ([]string, error)
}

// BAD: leaking private domain data by serializing the aggregate directly.
// modeling.CustomerAccount keeps email and payment token private — the
// projection types (PublicProfile) exist precisely for this. A "clever"
// reflection-based marshaller or an exported-field copy reintroduces the
// leak. Here the aggregate is flattened into a serializable shadow struct,
// shipping the secret to every client.
type accountJSON struct {
	ID           modeling.CustomerID `json:"id"`
	Email        string              `json:"email"`
	PaymentToken string              `json:"payment_token"` // secret on the wire
}

func leakAccount(acc modeling.CustomerAccount, email, token string) ([]byte, error) {
	shadow := accountJSON{ID: acc.ID(), Email: email, PaymentToken: token}
	return json.Marshal(shadow)
}

var (
	_ = buildPayload
	_ = listOrdersSwallowingError
	_ = leakAccount
)
