package pt_block

type client struct{}

func (client) fetch(id string) string { return id }

type svc struct{ c client }

func (s svc) Fetch(id string) string { return s.c.fetch(id) } // want `\[ARCH005\] passthrough:`
