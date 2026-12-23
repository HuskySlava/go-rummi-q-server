package transport

import (
	"fmt"
	"runtime/debug"
	"time"

	"go-rummi-q-server/internal/clock"
)

// What a player arranges is passed on at most arrangesPerWindow times in any
// arrangeWindow.
const (
	arrangesPerWindow = 5
	arrangeWindow     = time.Second
)

// arrangeLimit is the limit of one seat. A ratelimit.Bucket would not do: right
// after a burst it lets more through within the same second.
type arrangeLimit struct {
	sent  []time.Time // the last ones, at most arrangesPerWindow, oldest first
	timer clock.Timer // sends what was held back; nil if nothing was
}

// wait returns how long the next one has to wait, 0 for not at all.
func (l *arrangeLimit) wait(now time.Time) time.Duration {
	if len(l.sent) < arrangesPerWindow {
		return 0
	}
	return max(l.sent[0].Add(arrangeWindow).Sub(now), 0)
}

func (l *arrangeLimit) record(now time.Time) {
	if len(l.sent) == arrangesPerWindow {
		l.sent = l.sent[1:]
	}
	l.sent = append(l.sent, now)
}

// No arranging may follow the state that ends its turn. That holds because every
// arranging is sent with mu held, and is read from the lobby at that moment and
// not earlier. The lobby forgets it when the turn ends, and the state of that is
// only sent afterwards. So don't pass a table on from anywhere else.

// arrange shows the others the table that the seat is arranging. Over the limit
// it is held back, and only the newest one is sent once there is room.
func (r *room) arrange(seat int, c *wsConn, table [][]string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.conns[seat] != c {
		return errStale
	}
	if err := r.lobby.Arrange(seat, table); err != nil {
		return err
	}

	limit := r.limits[seat]
	if limit == nil {
		limit = &arrangeLimit{}
		r.limits[seat] = limit
	}
	if limit.timer != nil {
		return nil // it will send this one
	}
	if wait := limit.wait(r.clock.Now()); wait > 0 {
		limit.timer = r.clock.AfterFunc(wait, func() { r.sendHeldBack(seat, limit) })
		return nil
	}
	r.sendLimited(seat, limit)
	return nil
}

// arranged shows the others the step of a bot.
func (r *room) arranged(seat int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sendArranging(seat)
}

// sendHeldBack runs when the limit has room again. By then the turn may be over.
func (r *room) sendHeldBack(seat int, limit *arrangeLimit) {
	defer r.recoverTimer() // the first defer, so that it runs after the unlock
	r.mu.Lock()
	defer r.mu.Unlock()
	limit.timer = nil
	r.sendLimited(seat, limit)
}

// recoverTimer logs a panic on the goroutine of a timer, which would end the whole
// server. It must be deferred directly.
func (r *room) recoverTimer() {
	if v := recover(); v != nil {
		r.logger.Error("Panic in the timer of a lobby",
			"lobby", r.lobby.Code(), "panic", fmt.Sprint(v), "stack", string(debug.Stack()))
	}
}

// sendLimited is sendArranging for a human. It needs mu to be held.
func (r *room) sendLimited(seat int, limit *arrangeLimit) {
	if r.sendArranging(seat) {
		limit.record(r.clock.Now())
	}
}

// sendArranging sends what the seat is arranging right now to all others. It
// reports false if that is nothing. It needs mu to be held.
func (r *room) sendArranging(seat int) bool {
	a, ok := r.lobby.Arranging()
	if !ok || a.Seat != seat {
		return false
	}
	data := encode(a)
	for other, c := range r.conns {
		if other != seat {
			c.enqueue(data)
		}
	}
	return true
}
