package audit

import (
	"context"

	"example.com/renewals/internal/domain"
)

type Recorder struct {
	events []domain.Event
}

func NewRecorder() *Recorder {
	return &Recorder{}
}

func (r *Recorder) Record(ctx context.Context, ev domain.Event) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.events = append(r.events, ev)
	return nil
}

func (r *Recorder) Events() []domain.Event {
	out := make([]domain.Event, len(r.events))
	copy(out, r.events)
	return out
}
