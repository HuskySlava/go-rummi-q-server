package lobbies

import (
	"errors"
	"fmt"
	"runtime/debug"
	"time"

	"go-rummi-q-server/internal/domain/bot"
)

const (
	// disconnectedTurn is what a disconnected player gets in a lobby without a
	// turn time.
	disconnectedTurn = 60 * time.Second
	// seatRelease is how long a disconnected player keeps a seat while waiting.
	seatRelease = 30 * time.Second
	// idleLimit is how long a lobby stays without a connected human.
	idleLimit = 10 * time.Minute
)

type eventKind int

const (
	eventNone    eventKind = iota
	eventRemove            // close the lobby
	eventRelease           // free a seat
	eventTurn              // end the current turn
	eventBot               // let the bot whose turn it is move
)

// event is something that happens unless the lobby changes first.
type event struct {
	kind eventKind
	at   time.Time
	seat int // only for eventRelease
}

// ## helpers ##

// All helpers but onTimer, survives and apply need mu to be held.

// changed must be called after every change, before mu is released. A change
// without it would leave a timer that no longer does anything.
func (l *Lobby) changed() {
	l.version++
	switch {
	case l.anyoneConnected():
		l.idleSince = time.Time{}
	case l.idleSince.IsZero():
		l.idleSince = l.clock.Now()
	}
	l.rearm()
}

// rearm replaces the lobby's only timer with one for the next event.
func (l *Lobby) rearm() {
	if l.timer != nil {
		l.timer.Stop() // if it's too late for that, the version stops it
		l.timer = nil
	}
	if l.closed {
		return
	}
	e := l.nextEvent()
	if e.kind == eventNone {
		return
	}
	version := l.version
	delay := max(e.at.Sub(l.clock.Now()), 0)
	l.timer = l.clock.AfterFunc(delay, func() { l.onTimer(version, e) })
}

// nextEvent returns the earliest event, or one of kind eventNone. On a tie,
// removal goes before release, and release before the turn or the bot.
func (l *Lobby) nextEvent() event {
	var next event
	consider := func(e event) {
		if next.kind == eventNone || e.at.Before(next.at) {
			next = e
		}
	}

	if !l.idleSince.IsZero() {
		consider(event{kind: eventRemove, at: l.idleSince.Add(idleLimit)})
	}
	switch l.status {
	case StatusWaiting:
		for i, s := range l.seats {
			if s != nil && !s.bot && !s.connected {
				consider(event{kind: eventRelease, at: s.disconnectedAt.Add(seatRelease), seat: i})
			}
		}
	case StatusPlaying:
		if l.seats[l.game.TurnSeat()].bot {
			consider(event{kind: eventBot, at: l.turnStartedAt.Add(l.botThink)})
		} else if at, ok := l.turnTimeout(); ok {
			consider(event{kind: eventTurn, at: at})
		}
	}
	return next
}

// turnTimeout returns when the current turn of a human ends by itself, and false
// if it doesn't. It needs a running game.
func (l *Lobby) turnTimeout() (time.Time, bool) {
	s := l.seats[l.game.TurnSeat()]
	if s.left {
		return l.clock.Now(), true
	}
	if at, ok := l.deadline(); ok {
		return at, true
	}
	if s.connected {
		return time.Time{}, false
	}
	from := l.turnStartedAt
	if s.disconnectedAt.After(from) {
		from = s.disconnectedAt
	}
	return from.Add(disconnectedTurn), true
}

// deadline returns the end of the current turn that everyone may see, and false
// without a timer or a running game.
func (l *Lobby) deadline() (time.Time, bool) {
	if l.status != StatusPlaying || l.turnSeconds == 0 {
		return time.Time{}, false
	}
	return l.turnStartedAt.Add(time.Duration(l.turnSeconds) * time.Second).UTC(), true
}

// onTimer runs when the timer for e fires. The version is that of the lobby when
// the timer was started.
func (l *Lobby) onTimer(version int, e event) {
	var applied bool
	if !l.survives(func() { applied = l.apply(version, e) }) {
		// The lobby has no timer now, so nothing would ever go on or remove it.
		l.close()
		applied, e.kind = true, eventRemove
	}
	if !applied {
		return
	}
	l.survives(func() {
		// These take other locks or wait, so ours must be released by now.
		if e.kind == eventRemove {
			l.onClosed(l)
		}
		l.onTimed(l)
		l.ReportResults() // last, because the store may be slow
	})
}

// survives runs f and logs a panic in it. Without that, a panic on a timer's
// goroutine would end the whole server. It reports whether f returned normally.
func (l *Lobby) survives(f func()) (ok bool) {
	defer func() {
		if v := recover(); v != nil {
			l.logger.Error("Panic in the timer of a lobby",
				"lobby", l.code, "panic", fmt.Sprint(v), "stack", string(debug.Stack()))
		}
	}()
	f()
	return true
}

// apply makes the event happen. It reports false if the lobby has changed since
// the timer was started: then the event is no longer true.
func (l *Lobby) apply(version int, e event) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed || l.version != version {
		return false
	}
	switch e.kind {
	case eventRemove:
		l.closed = true
		l.changed()
	case eventRelease:
		l.freeSeat(e.seat)
		if l.lowestHuman() == noSeat {
			// Bots alone have no host. The lobby waits for a new one.
			l.seats = [maxSeats]*seat{}
		}
		l.changed()
	case eventTurn:
		l.game.Timeout()
		l.moved()
	case eventBot:
		l.moveBot()
	}
	return true
}

// moveBot makes the move of the bot whose turn it is, through the same checks as
// a human's. The turn always ends, or the timer would fire again at once.
func (l *Lobby) moveBot() {
	seat := l.game.TurnSeat()
	action := l.move(l.botView(seat), l.botRandom)
	if !action.IsDraw() {
		table := make([][]string, len(action.Table))
		for i, m := range action.Table {
			table[i] = tileIDs(m)
		}
		err := l.play(seat, table)
		if err == nil {
			return
		}
		l.logRefusedBot("play", err)
	}
	if err := l.draw(seat); err != nil {
		l.logRefusedBot("draw", err)
		l.game.Timeout()
		l.moved()
	}
}

// botView returns what the bot in the seat may know, and nothing about the other
// racks or the pool.
func (l *Lobby) botView(seat int) bot.View {
	view := bot.View{Rack: l.game.Rack(seat), Melded: l.game.Melded(seat)}
	for _, m := range l.game.Table() {
		view.Table = append(view.Table, m)
	}
	return view
}

// logRefusedBot reports a bug in the bot. It logs no tiles.
func (l *Lobby) logRefusedBot(move string, err error) {
	var refused *Error
	if errors.As(err, &refused) {
		l.logger.Error("Refused the move of a bot",
			"lobby", l.code, "move", move, "code", refused.Code, "detail", refused.Detail)
	}
}

func (l *Lobby) anyoneConnected() bool {
	for _, s := range l.seats {
		if s != nil && !s.bot && s.connected {
			return true
		}
	}
	return false
}
