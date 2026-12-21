// Package clocktest has a clock that tests move by hand.
package clocktest

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"go-rummi-q-server/internal/clock"
)

// Fake is a clock.Clock that stands still until Advance. It is safe for
// concurrent use.
type Fake struct {
	mu     sync.Mutex
	now    time.Time
	timers []*timer // waiting, in the order they were started

	started chan struct{} // closed and replaced when a timer starts
}

type timer struct {
	clock *Fake
	due   time.Time
	f     func()
}

// New returns a clock that shows start.
func New(start time.Time) *Fake { return &Fake{now: start, started: make(chan struct{})} }

// Now returns the time of the clock. While a timer's function runs, that is the
// time the timer was due.
func (c *Fake) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// AfterFunc starts a timer. Only Advance calls f, even if d is 0 or less.
func (c *Fake) AfterFunc(d time.Duration, f func()) clock.Timer {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &timer{clock: c, due: c.now.Add(max(d, 0)), f: f}
	c.timers = append(c.timers, t)
	close(c.started)
	c.started = make(chan struct{})
	return t
}

// Advance moves the clock and runs all timers that are due by then, including
// those that the timers themselves start. They run one by one on the caller's
// goroutine, in the order of their times. Advance(0) runs what is due now.
func (c *Fake) Advance(d time.Duration) {
	end := c.Now().Add(d)
	for {
		f := c.next(end)
		if f == nil {
			return
		}
		f() // without the lock, because f may use the clock
	}
}

// Pending returns how many timers are waiting.
func (c *Fake) Pending() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.timers)
}

// WaitPending returns when at least n timers are waiting. A test needs it before
// Advance if another goroutine starts the timers. It fails when ctx ends.
func (c *Fake) WaitPending(ctx context.Context, n int) error {
	for {
		c.mu.Lock()
		pending, started := len(c.timers), c.started
		c.mu.Unlock()
		if pending >= n {
			return nil
		}
		select {
		case <-started:
		case <-ctx.Done():
			return fmt.Errorf("%d timers pending, want %d: %w", pending, n, ctx.Err())
		}
	}
}

// Stop implements clock.Timer.
func (t *timer) Stop() bool {
	t.clock.mu.Lock()
	defer t.clock.mu.Unlock()
	return t.clock.remove(t)
}

// ## helpers ##

// next takes the first timer due by end and moves the clock to its time. Without
// one it moves the clock to end and returns nil.
func (c *Fake) next(end time.Time) func() {
	c.mu.Lock()
	defer c.mu.Unlock()
	var first *timer
	for _, t := range c.timers {
		// On a tie the timer that was started first wins.
		if !t.due.After(end) && (first == nil || t.due.Before(first.due)) {
			first = t
		}
	}
	if first == nil {
		c.moveTo(end)
		return nil
	}
	c.remove(first)
	c.moveTo(first.due)
	return first.f
}

// moveTo never moves the clock back. It needs mu to be held.
func (c *Fake) moveTo(t time.Time) {
	if t.After(c.now) {
		c.now = t
	}
}

// remove needs mu to be held. It reports whether the timer was still waiting.
func (c *Fake) remove(t *timer) bool {
	i := slices.Index(c.timers, t)
	if i < 0 {
		return false
	}
	c.timers = slices.Delete(c.timers, i, i+1)
	return true
}
