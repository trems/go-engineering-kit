//go:build antipattern

package antipatterns

import (
	"fmt"
	"strings"
)

// Paired with modeling/deep_modules.go: same jobs, shallow shape. Each block
// below adds structure while hiding nothing.

// BAD: bloated producer interface — 11 methods nobody consumes wholesale.
// Every implementation must stub the methods it does not care about, and
// consumers depend on far more than they use. interfacebloat (strict profile,
// max: 10) flags this shape; the fixed version keeps one narrow
// consumer-side interface per consumer.
type OrderStore interface {
	Get()
	GetAll()
	GetByID()
	GetByCustomer()
	GetByStatus()
	Save()
	SaveAll()
	Delete()
	DeleteAll()
	Count()
	Exists()
}

// BAD: shallow pass-through wrappers. Three layers, zero decisions: each
// method forwards unchanged to the next. The deep version hides fetch+parse
// behind one interface; here every future concern (caching, retries,
// validation) must thread through all three layers.
type client struct{}

func (client) fetch(id string) (string, error) { return "raw:" + id, nil }

type service struct{ c client }

func (s service) Fetch(id string) (string, error) { return s.c.fetch(id) }

type handler struct{ s service }

func (h handler) Handle(id string) (string, error) { return h.s.Fetch(id) }

// BAD: temporal decomposition. The module boundary follows usage order
// (parse → validate → save) instead of knowledge. Each step leaks raw
// intermediate state, and callers must call the steps in order; nothing
// enforces it.
type pipeline struct {
	raw string
}

func (p *pipeline) Step1Parse(raw string) { p.raw = raw }

func (p *pipeline) Step2Validate() error {
	if p.raw == "" {
		return fmt.Errorf("empty input")
	}
	return nil
}

func (p *pipeline) Step3Save() []string { return strings.Split(p.raw, ",") }

// BAD: boolean flag parameter — one function pretending to be two. Callers
// read `Render(name, true)` with no idea what `true` means, and adding a
// third mode means another bool.
func Render(name string, uppercase bool) string {
	if uppercase {
		return strings.ToUpper(name)
	}
	return name
}

var (
	_ OrderStore
	_ = Render
	_ = (&handler{}).Handle
	_ = (&pipeline{}).Step3Save
)
