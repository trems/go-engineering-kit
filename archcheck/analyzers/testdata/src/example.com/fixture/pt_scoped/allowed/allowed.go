package allowed

type client struct{}

func (client) fetch(id string) string { return id }

type svc struct{ c client }

// Excluded by allow_in_paths.
func (s svc) Fetch(id string) string { return s.c.fetch(id) }
