//go:build antipattern

package antipatterns

import (
	"errors"
	"io"
)

// Status is an enum without discipline: a new state ("refunded") can be
// added and every switch below keeps compiling because of the catch-all
// default. The compiler will never tell you where behavior is missing.
type Status string

// Known statuses.
const (
	StatusPending Status = "pending"
	StatusPaid    Status = "paid"
	StatusFailed  Status = "failed"
)

// BAD: catch-all default hides the missing case. Add StatusRefunded and
// this function silently treats it as pending — no compile error, no lint
// finding if `exhaustive`/`gochecksumtype` are disabled. The fixed version
// (modeling/lifecycle.go) has no default at all.
func handle(s Status) string {
	switch s {
	case StatusPaid:
		return "captured"
	default:
		// swallows StatusFailed AND every future status
		return "still pending"
	}
}

// BAD: over-engineered getter/interface ceremony. One implementation, one
// caller, an interface nobody can swap, and getters that just forward to
// fields. modeling keeps aggregates honest with private fields plus real
// projections; this is pure noise.
type OrderProviderInterface interface {
	GetOrderID() string
	GetOrderTotal() int64
	HasOrderID() bool
	IsOrderTotalPositive() bool
}

type orderFacade struct {
	id    string
	total int64
}

func (f *orderFacade) GetOrderID() string         { return f.id }
func (f *orderFacade) GetOrderTotal() int64       { return f.total }
func (f *orderFacade) HasOrderID() bool           { return f.id != "" }
func (f *orderFacade) IsOrderTotalPositive() bool { return f.total > 0 }

func newOrderFacade(id string, total int64) OrderProviderInterface {
	return &orderFacade{id: id, total: total}
}

// BAD: unchecked Close. The write may have failed at flush time and the
// error is gone — the classic historical debt the kit's errcheck profile
// exists to catch. The fixed version is modeling.Use (errors.Join).
func writeFile(w io.Writer, data []byte) (err error) {
	f, err := tmpFile()
	if err != nil {
		return err
	}
	_, werr := w.Write(data)
	if cerr := f.Close(); cerr != nil {
		return cerr // write error dropped entirely
	}
	return werr
}

func tmpFile() (io.Closer, error) { return nopCloser{}, nil }

type nopCloser struct{}

func (nopCloser) Close() error { return errors.New("close: disk full") }

var (
	_ = handle
	_ = newOrderFacade
	_ = writeFile
)
