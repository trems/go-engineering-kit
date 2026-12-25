package pt_pos

// Mirrors examples/antipatterns/shallow_modules.go pass-through chain.
type client struct{}

func (client) fetch(id string) (string, error) { return "raw:" + id, nil }
func (client) ping()                           {}
func (client) Run()                            {}
func (client) save(a, b string) error          { return nil }
func (client) log(vals ...string)              {}

type service struct{ c client }

func (s service) Fetch(id string) (string, error) { return s.c.fetch(id) } // want `\[ARCH005\] \[audit\] passthrough:`

type handler struct{ s service }

func (h handler) Handle(id string) (string, error) { return h.s.Fetch(id) } // want `\[ARCH005\] \[audit\] passthrough:`

// Void forwarding with parameters.
func (s service) Ping(id string) { _ = id; return } // ok: 2 statements (not single statement)
func (s service) Save(a, b string) error { // want `\[ARCH005\] \[audit\] passthrough:`
	return s.c.save(a, b)
}
func (s service) Log(vals ...string) { // want `\[ARCH005\] \[audit\] passthrough:`
	s.c.log(vals...)
}

// 0-arg method forwarding to same-named method on receiver field.
func (s service) Run() { s.c.Run() } // want `\[ARCH005\] \[audit\] passthrough:`

// Top-level forwarding function with parameters.
func helper(id string) (string, error) { return client{}.fetch(id) } // want `\[ARCH005\] \[audit\] passthrough:`
