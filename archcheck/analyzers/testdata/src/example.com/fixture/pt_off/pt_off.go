package pt_off

type client struct{}

func (client) fetch(id string) (string, error) { return id, nil }

type service struct{ c client }

// Omitted passthrough config means ARCH005 is disabled (off).
func (s service) Fetch(id string) (string, error) { return s.c.fetch(id) }
