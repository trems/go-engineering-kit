package scheduler

import (
	"context"
	"testing"
)

func TestRunnerExecutesRegisteredJobs(t *testing.T) {
	r := NewRunner()
	var ran []string
	if err := r.Register("b", func(context.Context) error {
		ran = append(ran, "b")
		return nil
	}); err != nil {
		t.Fatalf("register b: %v", err)
	}
	if err := r.Register("a", func(context.Context) error {
		ran = append(ran, "a")
		return nil
	}); err != nil {
		t.Fatalf("register a: %v", err)
	}
	if err := r.RunAll(context.Background()); err != nil {
		t.Fatalf("run all: %v", err)
	}
	if len(ran) != 2 || ran[0] != "a" || ran[1] != "b" {
		t.Fatalf("unexpected run order: %v", ran)
	}
}
