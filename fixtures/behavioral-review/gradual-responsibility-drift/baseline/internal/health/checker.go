package health

import (
	"context"
	"errors"
)

type Probe func(context.Context) error

type Checker struct {
	probes map[string]Probe
}

func NewChecker() *Checker {
	return &Checker{probes: map[string]Probe{}}
}

func (c *Checker) Add(name string, p Probe) error {
	if name == "" || p == nil {
		return errors.New("probe name and function are required")
	}
	c.probes[name] = p
	return nil
}

func (c *Checker) CheckAll(ctx context.Context) error {
	for _, p := range c.probes {
		if err := p(ctx); err != nil {
			return err
		}
	}
	return nil
}

func (c *Checker) ProbeCount() int {
	return len(c.probes)
}
