package modeling

import (
	"fmt"
	"strings"
)

// CustomerAccount is the domain aggregate. Its PII and secrets are private:
// the only way out is through explicit projections, so no accidental JSON
// marshal or log line can leak a payment token ([ARCH003] additionally
// blocks adding exported fields to constructor-backed domain structs).
type CustomerAccount struct {
	id            CustomerID
	displayName   string
	email         string // PII
	paymentToken  string // secret, must never leave the domain layer
	loyaltyPoints int
}

// NewCustomerAccount creates a validated account.
func NewCustomerAccount(id, displayName, email string) (CustomerAccount, error) {
	cid, err := NewCustomerID(id)
	if err != nil {
		return CustomerAccount{}, err
	}
	displayName = strings.TrimSpace(displayName)
	if displayName == "" {
		return CustomerAccount{}, fmt.Errorf("display name must not be empty")
	}
	if !strings.Contains(email, "@") {
		return CustomerAccount{}, fmt.Errorf("invalid email %q", email)
	}
	return CustomerAccount{
		id:            cid,
		displayName:   displayName,
		email:         strings.ToLower(email),
		loyaltyPoints: 0,
	}, nil
}

// AttachPaymentToken stores a secret inside the aggregate. There is no
// getter on purpose: secrets go in, they never come back out as data.
func (a *CustomerAccount) AttachPaymentToken(token string) error {
	if token == "" {
		return fmt.Errorf("payment token must not be empty")
	}
	a.paymentToken = token
	return nil
}

// AddLoyaltyPoints awards points for a purchase.
func (a *CustomerAccount) AddLoyaltyPoints(n int) error {
	if n < 0 {
		return fmt.Errorf("cannot add negative loyalty points: %d", n)
	}
	a.loyaltyPoints += n
	return nil
}

// ID reports the account identifier (safe, not PII).
func (a CustomerAccount) ID() CustomerID { return a.id }

// PublicProfile is the explicit projection for public HTTP responses.
// It is a separate type on purpose: the aggregate and its projection
// evolve independently, and adding a field to the aggregate cannot
// silently add it to the API.
//
// archcheck:dto public HTTP response projection; contains only non-PII display data
type PublicProfile struct {
	ID            CustomerID `json:"id"`
	DisplayName   string     `json:"display_name"`
	LoyaltyPoints int        `json:"loyalty_points"`
}

// PublicProfile projects the account onto its public shape.
func (a CustomerAccount) PublicProfile() PublicProfile {
	return PublicProfile{
		ID:            a.id,
		DisplayName:   a.displayName,
		LoyaltyPoints: a.loyaltyPoints,
	}
}

// AccountRow is the explicit projection onto the persistence schema.
// Storage layers see exactly the columns that exist — nothing more.
//
// archcheck:dto database persistence projection; mirrors the accounts table columns
type AccountRow struct {
	ID            CustomerID `db:"id"`
	Email         string     `db:"email"`
	DisplayName   string     `db:"display_name"`
	PaymentToken  string     `db:"payment_token"`
	LoyaltyPoints int        `db:"loyalty_points"`
}

// ToRow projects the aggregate onto its persistence shape. Storage code
// calls this; it never touches private fields via reflection or export.
func (a CustomerAccount) ToRow() AccountRow {
	return AccountRow{
		ID:            a.id,
		Email:         a.email,
		DisplayName:   a.displayName,
		PaymentToken:  a.paymentToken,
		LoyaltyPoints: a.loyaltyPoints,
	}
}

// FromRow rehydrates the aggregate from persistence. It lives next to the
// aggregate so the round-trip aggregate → row → aggregate stays honest.
func FromRow(row AccountRow) (CustomerAccount, error) {
	acc := CustomerAccount{
		id:            row.ID,
		displayName:   row.DisplayName,
		email:         row.Email,
		paymentToken:  row.PaymentToken,
		loyaltyPoints: row.LoyaltyPoints,
	}
	if !acc.id.Valid() {
		return CustomerAccount{}, fmt.Errorf("invalid account row: bad id %q", row.ID)
	}
	return acc, nil
}
