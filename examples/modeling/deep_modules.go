package modeling

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// This file demonstrates Ousterhout's "deep module" shape in idiomatic Go:
// a narrow consumer-side interface on the outside, substantial behavior on
// the inside. All format knowledge, normalization, and edge-case policy in
// this file lives in exactly one place; callers never see it.
//
// The paired bad example is antipatterns/shallow_modules.go (build tag
// `antipattern`): pass-through layers, an 11-method interface, temporal
// decomposition, and boolean flag parameters.

// ---------------------------------------------------------------------------
// ParseSchedule: single owner of the schedule format
// ---------------------------------------------------------------------------

// Schedule is the consumer-side interface: one method. Consumers never learn
// how a schedule is represented — that knowledge has exactly one owner.
type Schedule interface {
	// Next returns the first tick strictly after after.
	Next(after time.Time) time.Time
}

// Accepted specs (case- and space-insensitive):
//
//	every <duration>   fixed grid aligned to the duration ("every 90m")
//	hourly             next full hour
//	daily@HH:MM        next occurrence of the wall-clock time
func ParseSchedule(spec string) (Schedule, error) {
	s := strings.ToLower(strings.TrimSpace(spec))
	switch {
	case s == "hourly":
		return schedule{kind: scheduleHourly}, nil
	case strings.HasPrefix(s, "daily@"):
		at, err := parseClock(strings.TrimPrefix(s, "daily@"))
		if err != nil {
			return nil, fmt.Errorf("schedule %q: %w", spec, err)
		}
		return schedule{kind: scheduleDaily, at: at}, nil
	case strings.HasPrefix(s, "every "):
		d, err := time.ParseDuration(strings.TrimSpace(strings.TrimPrefix(s, "every ")))
		if err != nil || d <= 0 {
			return nil, fmt.Errorf("schedule %q: want a positive duration, e.g. \"every 90m\"", spec)
		}
		return schedule{kind: scheduleEvery, every: d}, nil
	default:
		return nil, fmt.Errorf("schedule %q: want \"hourly\", \"daily@HH:MM\", or \"every <duration>\"", spec)
	}
}

type scheduleKind int

const (
	scheduleEvery scheduleKind = iota
	scheduleHourly
	scheduleDaily
)

type schedule struct {
	kind  scheduleKind
	every time.Duration
	at    clockTime
}

// Next pulls the complexity of "what is the next tick" downward: alignment,
// exact-boundary, and location handling are decided here once, so callers
// never special-case them. A call exactly on a tick yields the following
// tick — a benign edge case defined out of existence, not an error. Results
// carry after's location; for `every`, ticks form a fixed absolute grid
// (floor division, correct for pre-epoch times too) and for `hourly`/
// `daily` the next local wall-clock boundary in that location.
func (s schedule) Next(after time.Time) time.Time {
	switch s.kind {
	case scheduleEvery:
		n := floorDiv(after.UnixNano(), int64(s.every)) + 1
		return time.Unix(0, n*int64(s.every)).In(after.Location())
	case scheduleHourly:
		// Wall-clock hour, not absolute truncation: in half-hour zones
		// (+05:30) 10:15 must advance to 11:00 local, and time.Date
		// normalizes hour 24 into the next day.
		return time.Date(after.Year(), after.Month(), after.Day(), after.Hour()+1, 0, 0, 0, after.Location())
	case scheduleDaily:
		// DST: time.Date resolves gap/repeated local times to the nearest
		// representable instant, so the contract stays "next calendar day
		// at HH:MM in after's location" even across transitions.
		next := time.Date(after.Year(), after.Month(), after.Day(), s.at.hour, s.at.min, 0, 0, after.Location())
		if !next.After(after) {
			next = next.AddDate(0, 0, 1)
		}
		return next
	}
	panic(fmt.Sprintf("modeling: unknown schedule kind %d", s.kind)) // unreachable: constructor owns kind
}

// floorDiv rounds toward negative infinity so the tick grid is correct for
// pre-epoch times (plain int64 division truncates toward zero).
func floorDiv(a, b int64) int64 {
	q := a / b
	if a%b != 0 && a < 0 {
		q--
	}
	return q
}

type clockTime struct{ hour, min int }

func parseClock(s string) (clockTime, error) {
	h, m, ok := strings.Cut(strings.TrimSpace(s), ":")
	if !ok {
		return clockTime{}, fmt.Errorf("want HH:MM, got %q", s)
	}
	hh, err1 := parseClockField(strings.TrimSpace(h), 23)
	mm, err2 := parseClockField(strings.TrimSpace(m), 59)
	if err1 != nil {
		return clockTime{}, err1
	}
	if err2 != nil {
		return clockTime{}, err2
	}
	return clockTime{hour: hh, min: mm}, nil
}

// parseClockField accepts bare digits only: strconv.Atoi would let "+1"/"-1"
// through, and a wall clock has no signed fields.
func parseClockField(s string, maxVal int) (int, error) {
	if s == "" || s[0] < '0' || s[0] > '9' {
		return 0, fmt.Errorf("want digits, got %q", s)
	}
	n, err := strconv.Atoi(s)
	if err != nil || n > maxVal {
		return 0, fmt.Errorf("want 00..%02d, got %q", maxVal, s)
	}
	return n, nil
}

// ---------------------------------------------------------------------------
// Retry: single owner of the retry policy
// ---------------------------------------------------------------------------

// Retry calls op until it returns nil, ctx is done, or attempts run out,
// backing off exponentially between attempts (capped at 2s). It hides the
// whole policy: callers pass a context and an operation and never see
// backoff, attempt counting, or cancellation plumbing. attempts <= 0 means
// a single attempt — a benign edge case, not an error.
func Retry(ctx context.Context, attempts int, op func(context.Context) error) error {
	if op == nil {
		return errors.New("retry: nil op")
	}
	if attempts < 1 {
		attempts = 1
	}
	var lastErr error
	for i := 0; i < attempts; i++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		if lastErr = op(ctx); lastErr == nil {
			return nil
		}
		if i == attempts-1 {
			break
		}
		// Cap the shift so a huge attempt budget cannot overflow the
		// duration (negative durations make NewTimer fire immediately);
		// the cap keeps waits sane too.
		delay := 10 * time.Millisecond << uint(min(i, 8))
		if delay > retryMaxBackoff {
			delay = retryMaxBackoff
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	// A cancellation during the final attempt must win over the op error.
	if err := ctx.Err(); err != nil {
		return err
	}
	if attempts == 1 {
		return fmt.Errorf("after 1 attempt: %w", lastErr)
	}
	return fmt.Errorf("after %d attempts: %w", attempts, lastErr)
}

const retryMaxBackoff = 2 * time.Second
