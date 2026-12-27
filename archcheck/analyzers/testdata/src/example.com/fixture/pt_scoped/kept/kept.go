package kept

type client struct{}

func (client) fetch(id string) string { return id }

type Svc struct{ c client }

// Ignored by ignore_funcs.
func AllowedFunc(id string) string            { return client{}.fetch(id) }
func (s *Svc) AllowedMethod(id string) string { return s.c.fetch(id) }

// Kept: must still fire.
func (s *Svc) KeptMethod(id string) string { return s.c.fetch(id) } // want `\[ARCH005\] \[audit\] passthrough:`
