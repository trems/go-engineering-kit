package scheduler

import (
	"context"
	"errors"
	"fmt"
	"sort"
)

type JobFunc func(context.Context) error

type Runner struct {
	jobs map[string]JobFunc
}

func NewRunner() *Runner {
	return &Runner{jobs: map[string]JobFunc{}}
}

func (r *Runner) Register(name string, fn JobFunc) error {
	if name == "" || fn == nil {
		return errors.New("job name and function are required")
	}
	if _, exists := r.jobs[name]; exists {
		return fmt.Errorf("duplicate job %q", name)
	}
	r.jobs[name] = fn
	return nil
}

func (r *Runner) Jobs() []string {
	names := make([]string, 0, len(r.jobs))
	for name := range r.jobs {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func (r *Runner) RunJob(ctx context.Context, name string) error {
	fn, ok := r.jobs[name]
	if !ok {
		return fmt.Errorf("unknown job %q", name)
	}
	return fn(ctx)
}

func (r *Runner) RunAll(ctx context.Context) error {
	for _, name := range r.Jobs() {
		if err := r.jobs[name](ctx); err != nil {
			return fmt.Errorf("job %s: %w", name, err)
		}
	}
	return nil
}
