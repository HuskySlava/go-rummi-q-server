package clocktest

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

var start = time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)

// recorder notes which timer ran at which time after start.
type recorder struct {
	clock *Fake
	got   []string
}

func (r *recorder) note(name string) func() {
	return func() { r.got = append(r.got, name+" "+r.clock.Now().Sub(start).String()) }
}

func (r *recorder) check(t *testing.T, pending int, want ...string) {
	t.Helper()
	if !slices.Equal(r.got, want) {
		t.Errorf("ran %q, want %q", r.got, want)
	}
	if got := r.clock.Pending(); got != pending {
		t.Errorf("%d timers pending, want %d", got, pending)
	}
}

func TestAdvanceRunsTimersInOrder(t *testing.T) {
	c := New(start)
	r := &recorder{clock: c}
	c.AfterFunc(3*time.Second, r.note("c"))
	c.AfterFunc(time.Second, r.note("a"))
	c.AfterFunc(time.Second, r.note("b"))
	c.AfterFunc(5*time.Second, r.note("late"))

	c.Advance(time.Second - 1)
	r.check(t, 4)
	c.Advance(1)
	r.check(t, 2, "a 1s", "b 1s")
	c.Advance(3 * time.Second)
	r.check(t, 1, "a 1s", "b 1s", "c 3s")
	if got := c.Now().Sub(start); got != 4*time.Second {
		t.Errorf("the clock moved %v, want 4s", got)
	}
}

func TestStop(t *testing.T) {
	c := New(start)
	r := &recorder{clock: c}
	stopped := c.AfterFunc(time.Second, r.note("stopped"))
	ran := c.AfterFunc(time.Second, r.note("ran"))
	if !stopped.Stop() {
		t.Error("Stop = false for a waiting timer")
	}
	if stopped.Stop() {
		t.Error("the second Stop = true")
	}
	c.Advance(time.Minute)
	r.check(t, 0, "ran 1s")
	if ran.Stop() {
		t.Error("Stop = true for a timer that has run")
	}
}

func TestTimersStartedByTimers(t *testing.T) {
	c := New(start)
	r := &recorder{clock: c}
	c.AfterFunc(time.Second, func() {
		r.note("first")()
		c.AfterFunc(0, func() {
			r.note("second")()
			c.AfterFunc(time.Second, r.note("third"))
			c.AfterFunc(time.Hour, r.note("late"))
		})
	})
	c.Advance(2 * time.Second)
	r.check(t, 1, "first 1s", "second 1s", "third 2s")
}

func TestWaitPending(t *testing.T) {
	c := New(start)
	go func() {
		for range 3 {
			c.AfterFunc(time.Second, func() {})
		}
	}()
	if err := c.WaitPending(t.Context(), 3); err != nil {
		t.Errorf("WaitPending = %v, want nil", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := c.WaitPending(ctx, 4); !errors.Is(err, context.Canceled) {
		t.Errorf("WaitPending = %v, want context.Canceled", err)
	}
}

func TestAdvanceZero(t *testing.T) {
	c := New(start)
	r := &recorder{clock: c}
	c.AfterFunc(0, r.note("zero"))
	c.AfterFunc(-time.Second, r.note("negative"))
	c.AfterFunc(1, r.note("later"))
	r.check(t, 3) // nothing runs by itself
	c.Advance(0)
	r.check(t, 1, "zero 0s", "negative 0s")
}
