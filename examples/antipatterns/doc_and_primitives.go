//go:build antipattern

// This package is a compilable museum of anti-patterns. Every file here is
// real Go that builds — under the `antipattern` build tag only — so reviews
// and docs can point at concrete bad code, not pseudo-code.
//
// Nothing in here runs in default builds, tests or archcheck runs:
//
//	go build -tags antipattern ./...
package antipatterns

import "example.com/go-kit-examples/modeling"

// BAD: raw interchangeable primitives. CustomerID, OrderID and a random
// label are all `string`, so every call site type-checks by accident and
// nothing stops `string(id)` round-trips that erase the domain type.
type RawOrder struct {
	ID       string
	Customer string
	Status   string // free-form string instead of a sealed state
	Total    int64  // cents in *some* currency; the currency is in a sibling field nobody keeps in sync
	Currency string
}

// BAD: bypassing the constructor with a literal. modeling.Order has a
// validated constructor; this literal skips every invariant check and
// archcheck would flag it as [ARCH001] in any real package.
func bypassConstructor(raw string) modeling.CustomerAccount {
	// Zero-value aggregate handed out as if it were valid: no validation,
	// no email check, no constructor.
	return modeling.CustomerAccount{}
}

// BAD: raw conversion that erases the domain type. In real packages
// archcheck flags this as [ARCH002]; here it is the anti-exhibit.
func eraseID(id modeling.OrderID) string {
	return string(id)
}

var _ = bypassConstructor
var _ = eraseID
