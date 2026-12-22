package modeling

import (
	"fmt"
	"time"
)

// OrderState is a sealed sum type: an order is in exactly one of the states
// below, and the gochecksumtype lint gate forces every switch over it to
// handle all variants. Adding a new state makes the gate fail at every
// switch — which is the point.
//
//sumtype:decl
type OrderState interface {
	sealed()
}

// Placed means the order has been accepted but not paid.
type Placed struct{}

// Paid means payment has been captured.
type Paid struct{}

// Shipped means the order left the warehouse.
type Shipped struct{}

// Cancelled means the order is terminal and closed.
type Cancelled struct{}

func (Placed) sealed()    {}
func (Paid) sealed()      {}
func (Shipped) sealed()   {}
func (Cancelled) sealed() {}

// Distinct marker methods: each state carries the question only it can
// answer, instead of callers switching everywhere.
func (Placed) AwaitingPayment() bool    { return true }
func (Paid) AwaitingPayment() bool      { return false }
func (Shipped) AwaitingPayment() bool   { return false }
func (Cancelled) AwaitingPayment() bool { return false }

func (Placed) Terminal() bool    { return false }
func (Paid) Terminal() bool      { return false }
func (Shipped) Terminal() bool   { return true }
func (Cancelled) Terminal() bool { return true }

// OrderEvent is the sealed set of events that drive state transitions.
//
//sumtype:decl
type OrderEvent interface {
	eventName() string
}

// PayEvent is emitted when payment is captured.
type PayEvent struct{ TransactionID string }

// ShipEvent is emitted when the order is handed to the carrier.
type ShipEvent struct{ TrackingNumber string }

// CancelEvent is emitted when the order is cancelled.
type CancelEvent struct{ Reason string }

func (PayEvent) eventName() string    { return "paid" }
func (ShipEvent) eventName() string   { return "shipped" }
func (CancelEvent) eventName() string { return "cancelled" }

// allowedTransitions is the explicit transition table. It is data, not
// scattered ifs: the whole lifecycle is visible in one place.
var allowedTransitions = map[OrderState]map[string]OrderState{ //nolint:gochecknoglobals // the lifecycle table is intentional domain data
	Placed{}: {
		"paid":      Paid{},
		"cancelled": Cancelled{},
	},
	Paid{}: {
		"shipped":   Shipped{},
		"cancelled": Cancelled{},
	},
	Shipped{}:   {}, // shipped orders cannot be cancelled in this domain
	Cancelled{}: {}, // terminal
}

// OrderTransitioned is the domain event emitted after every successful
// transition. Consumers persist it, publish it, or project it — but they
// never recompute the transition themselves.
type OrderTransitioned struct {
	OrderID OrderID
	From    OrderState
	To      OrderState
	Event   OrderEvent
	At      time.Time
}

// Transition applies ev to from and returns the next state. The switch is
// exhaustive over OrderState and deliberately has NO default: a missing
// case must be a compile error (gochecksumtype), not a silent no-op.
func Transition(orderID OrderID, from OrderState, ev OrderEvent, at time.Time) (OrderState, OrderTransitioned, error) {
	var to OrderState
	switch state := from.(type) {
	case Placed:
		to = allowedTransitions[state][ev.eventName()]
	case Paid:
		to = allowedTransitions[state][ev.eventName()]
	case Shipped:
		to = allowedTransitions[state][ev.eventName()]
	case Cancelled:
		to = allowedTransitions[state][ev.eventName()]
	}
	if to == nil {
		return from, OrderTransitioned{}, fmt.Errorf("illegal transition: %s cannot handle event %q", stateName(from), ev.eventName())
	}
	event := OrderTransitioned{OrderID: orderID, From: from, To: to, Event: ev, At: at}
	return to, event, nil
}

// stateName renders a state for messages without a catch-all default.
func stateName(s OrderState) string {
	switch s.(type) {
	case Placed:
		return "placed"
	case Paid:
		return "paid"
	case Shipped:
		return "shipped"
	case Cancelled:
		return "cancelled"
	}
	return "unknown" // unreachable for a sealed type; returned, not panicked
}
