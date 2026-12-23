package lobbies

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"go-rummi-q-server/internal/clock/clocktest"
	"go-rummi-q-server/internal/domain/bot"
	"go-rummi-q-server/internal/domain/game"
	"go-rummi-q-server/internal/gametest"
)

// timed is a lobby on its own, with the clock it runs on.
type timed struct {
	*Lobby
	t *testing.T
	m *Manager
	c *clocktest.Fake
}

func newTimed(t *testing.T, turnSeconds, humans int) *timed {
	t.Helper()
	m, c := newTestManager()
	g := &timed{Lobby: newLobby(t, m, turnSeconds, humans), t: t, m: m, c: c}
	g.checkTimers()
	return g
}

func startTimed(t *testing.T, turnSeconds, humans int) *timed {
	t.Helper()
	g := newTimed(t, turnSeconds, humans)
	readyAll(t, g.Lobby)
	g.do(g.Start(0))
	return g
}

// do takes the result of a step that must succeed.
func (g *timed) do(err error) {
	g.t.Helper()
	must(g.t, err)
	g.checkTimers()
}

func (g *timed) advance(d time.Duration) {
	g.t.Helper()
	g.c.Advance(d)
	g.checkTimers()
}

func (g *timed) checkTimers() {
	g.t.Helper()
	if got := g.c.Pending(); got > 1 {
		g.t.Fatalf("%d timers for one lobby", got)
	}
}

func (g *timed) disconnect(seat int) { g.t.Helper(); g.do(g.SetConnected(seat, false)) }

// rejoin only works for players in their first seat.
func (g *timed) rejoin(seat int) {
	g.t.Helper()
	mustJoin(g.t, g.Lobby, seat, seat)
	g.checkTimers()
}

func (g *timed) turn() int { return g.View(0).Game.TurnSeat }

// quiet checks that nothing happens in the time.
func (g *timed) quiet(d time.Duration) {
	g.t.Helper()
	checkUnchanged(g.t, g.Lobby, func() { g.advance(d) })
}

// wantTimeout checks that the last move was a timeout of the seat, and that it
// is the next seat's turn.
func (g *timed) wantTimeout(seat int) {
	g.t.Helper()
	view := g.View(0).Game
	if view.Last == nil || view.Last.Seat != seat || view.Last.Action != game.ActionTimeout || len(view.Last.Tiles) != 0 {
		g.t.Fatalf("last move = %+v, want a timeout of seat %d", view.Last, seat)
	}
	if want := (seat + 1) % len(g.View(0).Seats); view.TurnSeat != want {
		g.t.Errorf("turn of seat %d, want %d", view.TurnSeat, want)
	}
}

func (g *timed) wantDeadline(want time.Time) {
	g.t.Helper()
	got := g.View(0).Game.TurnEndsAt
	if got == nil || !got.Equal(want) || got.Location() != time.UTC {
		g.t.Errorf("turn ends at %v, want %v in UTC", got, want)
	}
}

func (g *timed) wantNoDeadline() {
	g.t.Helper()
	if got := g.View(0).Game.TurnEndsAt; got != nil {
		g.t.Errorf("turn ends at %v, want none", got)
	}
}

func (g *timed) wantSeats(want ...int) {
	g.t.Helper()
	var got []int
	for _, s := range g.View(0).Seats {
		got = append(got, s.Seat)
	}
	if !slices.Equal(got, want) {
		g.t.Errorf("taken seats = %v, want %v", got, want)
	}
}

func (g *timed) wantOpen() {
	g.t.Helper()
	if _, ok := g.m.Get(g.Code()); !ok || g.Closed() {
		g.t.Fatal("the lobby is gone")
	}
}

func (g *timed) wantGone() {
	g.t.Helper()
	if _, ok := g.m.Get(g.Code()); ok || !g.Closed() {
		g.t.Error("the lobby is still there")
	}
	if got := g.c.Pending(); got != 0 {
		g.t.Errorf("%d timers left, want 0", got)
	}
}

func (g *timed) racks() (racks [][]string) {
	for _, s := range g.View(0).Seats {
		racks = append(racks, g.View(s.Seat).You.Rack)
	}
	return racks
}

// ## Turns ##

func TestDeadline(t *testing.T) {
	g := startTimed(t, 60, 2)
	start := g.c.Now()
	g.wantDeadline(start.Add(60 * time.Second))

	g.advance(10 * time.Second)
	turn := g.turn()
	checkRefused(t, g.Draw(1-turn), CodeNotYourTurn, "")
	g.wantDeadline(start.Add(60 * time.Second)) // a refused move gives no extra time
	g.do(g.Draw(turn))
	g.wantDeadline(start.Add(70 * time.Second))

	playToEnd(t, g.Lobby, func() {
		g.checkTimers()
		if g.View(0).Lobby.Status == StatusFinished {
			return
		}
		g.wantDeadline(g.c.Now().Add(60 * time.Second))
		g.advance(time.Second)
	})
	g.wantNoDeadline()
	if got := g.c.Pending(); got != 0 {
		t.Errorf("%d timers after the end, want 0", got)
	}

	g.do(g.Rematch(0))
	g.wantDeadline(g.c.Now().Add(60 * time.Second))
}

func TestNoDeadlineWithoutTimer(t *testing.T) {
	g := startTimed(t, 0, 2)
	g.wantNoDeadline()
	g.do(g.Draw(g.turn()))
	g.wantNoDeadline()
	g.disconnect(g.turn())
	g.wantNoDeadline() // though the 60 seconds are running
}

func TestTimeoutDraws(t *testing.T) {
	g := startTimed(t, 30, 3)
	turn := g.turn()
	g.quiet(30*time.Second - 1)

	before, racks := g.View(0), g.racks()
	g.advance(1)
	g.wantTimeout(turn)
	after := g.View(0)
	if after.Version <= before.Version || after.Game.Pool != before.Game.Pool-1 {
		t.Errorf("version %d, pool %d; were %d, %d",
			after.Version, after.Game.Pool, before.Version, before.Game.Pool)
	}
	for seat, rack := range g.racks() {
		want := len(racks[seat])
		if seat == turn {
			want++
		}
		if len(rack) != want {
			t.Errorf("seat %d has %d tiles, want %d", seat, len(rack), want)
		}
	}
	g.wantDeadline(g.c.Now().Add(30 * time.Second))
}

func TestTimeoutWithEmptyPoolPasses(t *testing.T) {
	g := startTimed(t, 60, 2)
	for g.View(0).Game.Pool > 0 {
		g.advance(60 * time.Second)
	}

	turn, racks := g.turn(), g.racks()
	g.advance(60 * time.Second)
	g.wantTimeout(turn)
	if got := g.racks(); !slices.EqualFunc(got, racks, slices.Equal) {
		t.Errorf("racks = %v, were %v", got, racks)
	}
	if got := g.View(0).Lobby.Status; got != StatusPlaying {
		t.Fatalf("status = %s after one pass", got)
	}

	g.advance(60 * time.Second)
	view := g.View(0)
	if view.Lobby.Status != StatusFinished || view.Result == nil || view.Result.Reason != game.ReasonPoolEmpty {
		t.Errorf("status %s, result %+v; want an end by an empty pool", view.Lobby.Status, view.Result)
	}
	g.wantNoDeadline()
	g.quiet(time.Hour)
}

func TestPlayJustBeforeTheDeadline(t *testing.T) {
	g := startTimed(t, 60, 2)
	// Draw until the player whose turn it is can play.
	var table [][]string
	for {
		view := g.View(g.turn())
		var ok bool
		if table, ok = gametest.NextPlay(t, view.You.Rack, view.Game.Table, view.You.Melded); ok {
			break
		}
		g.do(g.Draw(g.turn()))
	}

	turn := g.turn()
	g.advance(60*time.Second - 1)
	g.do(g.Play(turn, table))
	g.wantDeadline(g.c.Now().Add(60 * time.Second))
	g.quiet(1) // the old deadline
	if last := g.View(0).Game.Last; last.Seat != turn || last.Action != game.ActionPlay {
		t.Errorf("last move = %+v, want the play of seat %d", last, turn)
	}
	g.quiet(60*time.Second - 2)
	g.advance(1)
	g.wantTimeout(1 - turn)
}

func TestMoveRacesTheDeadline(t *testing.T) {
	g := startTimed(t, 60, 2)
	for g.View(0).Lobby.Status == StatusPlaying {
		before := g.View(0)
		turn := before.Game.TurnSeat
		view := g.View(turn)
		table, canPlay := gametest.NextPlay(t, view.You.Rack, view.Game.Table, view.You.Melded)
		g.c.Advance(before.Game.TurnEndsAt.Sub(g.c.Now()) - 1)

		var wg sync.WaitGroup
		var moveErr error
		wg.Go(func() {
			if canPlay {
				moveErr = g.Play(turn, table)
			} else {
				moveErr = g.Draw(turn)
			}
		})
		wg.Go(func() { g.c.Advance(1) })
		wg.Wait()
		g.checkTimers()

		after := g.View(0)
		if after.Version != before.Version+1 || after.Game.Last.Seat != turn {
			t.Fatalf("version %d, last move %+v; want one move of seat %d after version %d",
				after.Version, after.Game.Last, turn, before.Version)
		}
		if timedOut := after.Game.Last.Action == game.ActionTimeout; timedOut {
			checkRefused(t, moveErr, CodeNotYourTurn, "")
		} else if moveErr != nil {
			t.Fatalf("the move failed without a timeout: %v", moveErr)
		}
	}
}

// ## Disconnected players ##

func TestDisconnectedPlayerWithoutTimer(t *testing.T) {
	t.Run("during the turn", func(t *testing.T) {
		g := startTimed(t, 0, 2)
		turn := g.turn()
		g.quiet(time.Hour) // a connected player has no limit
		g.disconnect(turn)
		g.quiet(60*time.Second - 1)
		g.advance(1)
		g.wantTimeout(turn)
		g.quiet(time.Hour)

		// Disconnected before the turn: the time counts from its start.
		g.do(g.Draw(1 - turn))
		g.quiet(60*time.Second - 1)
		g.advance(1)
		g.wantTimeout(turn)
	})
	t.Run("just before the turn", func(t *testing.T) {
		g := startTimed(t, 0, 2)
		turn := g.turn()
		g.disconnect(1 - turn)
		g.advance(20 * time.Second)
		g.do(g.Draw(turn))
		g.quiet(60*time.Second - 1)
		g.advance(1)
		g.wantTimeout(1 - turn)
	})
	t.Run("reconnected in time", func(t *testing.T) {
		g := startTimed(t, 0, 2)
		turn := g.turn()
		g.disconnect(turn)
		g.quiet(59 * time.Second)
		g.rejoin(turn)
		g.quiet(time.Hour)

		g.disconnect(turn) // the 60 seconds start again
		g.quiet(60*time.Second - 1)
		g.advance(1)
		g.wantTimeout(turn)
	})
}

func TestDisconnectKeepsTheDeadline(t *testing.T) {
	g := startTimed(t, 120, 2)
	turn, deadline := g.turn(), g.c.Now().Add(120*time.Second)
	g.advance(10 * time.Second)
	g.disconnect(turn)
	g.wantDeadline(deadline)
	g.quiet(110*time.Second - 1)
	g.advance(1)
	g.wantTimeout(turn)
}

// ## Seats ##

func TestSeatRelease(t *testing.T) {
	g := newTimed(t, 60, 3)
	g.disconnect(0)
	g.quiet(30*time.Second - 1)
	version := g.View(0).Version
	g.advance(1)
	g.wantSeats(1, 2)
	if got := g.View(1); got.Lobby.HostSeat != 1 || got.Version <= version {
		t.Errorf("host %d, version %d; want host 1 and a version over %d", got.Lobby.HostSeat, got.Version, version)
	}
	g.quiet(time.Hour)
}

func TestSeatReleaseIsCancelled(t *testing.T) {
	g := newTimed(t, 60, 2)
	g.disconnect(1)
	g.quiet(29 * time.Second)
	g.rejoin(1)
	g.quiet(time.Hour)
	g.wantSeats(0, 1)
}

func TestSeatReleaseOfTwo(t *testing.T) {
	g := newTimed(t, 60, 3)
	g.disconnect(2)
	g.advance(10 * time.Second)
	g.disconnect(0)
	g.quiet(20*time.Second - 1)
	g.advance(1)
	g.wantSeats(0, 1)
	g.quiet(10*time.Second - 1)
	g.advance(1)
	g.wantSeats(1)
}

func TestSeatReleaseOnlyWhileWaiting(t *testing.T) {
	g := startTimed(t, 0, 2)
	other := 1 - g.turn()
	g.disconnect(other)
	g.quiet(time.Hour) // the connected player thinks for long
	g.rejoin(other)

	playToEnd(t, g.Lobby, g.checkTimers)
	g.disconnect(1)
	g.quiet(time.Hour)
	g.wantSeats(0, 1)
}

func TestSeatReleaseOfTheLastHuman(t *testing.T) {
	g := newTimed(t, 60, 1)
	g.do(g.AddBot(0))
	g.disconnect(0)
	g.advance(30 * time.Second)
	g.wantOpen()
	g.wantSeats()

	seat, err := g.Join(player(7))
	g.do(err)
	if host := g.View(seat).Lobby.HostSeat; seat != 0 || host != 0 {
		t.Errorf("seat %d, host %d; want 0, 0", seat, host)
	}
	g.quiet(time.Hour)

	// Nobody comes back: the time counts from the disconnect, not the release.
	g.disconnect(0)
	g.advance(30 * time.Second)
	g.quiet(idleLimit - 30*time.Second - 1)
	g.wantOpen()
	g.advance(1)
	g.wantGone()
}

// ## Leaving ##

func TestLeaverTimesOutAtOnce(t *testing.T) {
	for _, turnSeconds := range []int{0, 60} {
		t.Run(fmt.Sprintf("%d seconds", turnSeconds), func(t *testing.T) {
			g := startTimed(t, turnSeconds, 2)
			turn := g.turn()
			g.do(g.Leave(turn))
			if got := g.View(0).Game; got.Last != nil {
				t.Fatalf("Leave itself made the move %+v", got.Last)
			}
			if turnSeconds > 0 {
				g.wantDeadline(g.c.Now().Add(60 * time.Second))
			}
			g.advance(0)
			g.wantTimeout(turn)
			g.quiet(0)

			// The next time, as soon as the turn arrives.
			g.do(g.Draw(1 - turn))
			g.advance(0)
			g.wantTimeout(turn)

			g.rejoin(turn)
			g.do(g.Draw(1 - turn))
			g.quiet(59 * time.Second)
			g.do(g.Draw(turn))
		})
	}
}

func TestTwoLeaversInARow(t *testing.T) {
	g := startTimed(t, 0, 3)
	turn := g.turn()
	g.do(g.Leave((turn + 1) % 3))
	g.do(g.Leave((turn + 2) % 3))
	g.quiet(0)
	g.do(g.Draw(turn))
	version := g.View(0).Version
	g.advance(0)
	g.wantTimeout((turn + 2) % 3)
	if got := g.View(0).Version; got != version+2 {
		t.Errorf("version = %d, want %d: a change per timeout", got, version+2)
	}
}

func TestEveryoneLeaves(t *testing.T) {
	g := startTimed(t, 60, 3)
	for seat := range 3 {
		g.do(g.Leave(seat))
	}
	g.wantGone()
	g.quiet(time.Hour)
}

// ## Removal ##

func TestIdleLobbyIsRemoved(t *testing.T) {
	disconnectAll := func(g *timed) {
		for seat := range 2 {
			g.disconnect(seat)
		}
	}
	tests := []struct {
		name string
		make func(t *testing.T) *timed // returns when the 10 minutes begin
	}{
		{"nobody joined", func(t *testing.T) *timed { return newTimed(t, 60, 0) }},
		{"turns time out", func(t *testing.T) *timed {
			g := startTimed(t, 60, 2)
			disconnectAll(g)
			return g
		}},
		{"no timer", func(t *testing.T) *timed {
			g := startTimed(t, 0, 2)
			disconnectAll(g)
			return g
		}},
		{"one left", func(t *testing.T) *timed {
			g := startTimed(t, 30, 2)
			g.do(g.Leave(0))
			g.disconnect(1)
			return g
		}},
		{"with a bot", func(t *testing.T) *timed {
			g := newTimed(t, 0, 2)
			g.do(g.AddBot(0))
			readyAll(t, g.Lobby)
			g.do(g.Start(0))
			disconnectAll(g)
			return g
		}},
		{"finished", func(t *testing.T) *timed {
			g := startTimed(t, 60, 2)
			playToEnd(t, g.Lobby, g.checkTimers)
			disconnectAll(g)
			return g
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := tt.make(t)
			var notified []bool // whether the lobby was closed
			g.m.SetNotify(func(l *Lobby) {
				l.View(0) // would hang if a lock was held
				g.m.Get(l.Code())
				notified = append(notified, l.Closed())
			})

			g.advance(idleLimit - 1)
			g.wantOpen()
			if slices.Contains(notified, true) {
				t.Error("told about the removal too early")
			}
			notified = nil
			g.advance(1)
			g.wantGone()
			if !slices.Equal(notified, []bool{true}) {
				t.Errorf("notified = %v, want one call for the closed lobby", notified)
			}
		})
	}
}

func TestReconnectCancelsTheRemoval(t *testing.T) {
	g := startTimed(t, 60, 2)
	g.disconnect(0)
	g.advance(5 * time.Minute) // not idle yet
	g.disconnect(1)
	g.advance(9 * time.Minute)
	g.rejoin(0)
	g.advance(20 * time.Minute)
	g.wantOpen()

	g.disconnect(0) // the 10 minutes start again
	g.advance(idleLimit - 1)
	g.wantOpen()
	g.advance(1)
	g.wantGone()
}

func TestRefusedCodeLeavesNoTimer(t *testing.T) {
	c := newClock()
	m := newManager(c, zeroReader{}, ThinkTime{}) // every code is the same
	if _, err := m.Create("p_0", 0, true, true); err != nil {
		t.Fatal(err)
	}
	_, err := m.Create("p_0", 0, true, true)
	checkRefused(t, err, CodeInternal, "")
	if got := c.Pending(); got != 1 {
		t.Errorf("%d timers for one lobby", got)
	}
}

// ## Panics ##

func TestPanicInATimerRemovesTheLobby(t *testing.T) {
	g := startWithBots(t, ThinkTime{}, 60, 1, 1)
	logs := captureLogs(g.Lobby)
	other := newLobby(t, g.m, 0, 1)
	var notified []*Lobby
	g.m.SetNotify(func(l *Lobby) { notified = append(notified, l) })

	g.drawUntil(0)
	notified = nil
	g.Lobby.move = func(bot.View, *rand.Rand) bot.Action { panic("test panic") }
	g.do(g.Draw(0))
	g.c.Advance(0)

	if _, ok := g.m.Get(g.Code()); ok || !g.Closed() {
		t.Error("the broken lobby is still there")
	}
	if !slices.Equal(notified, []*Lobby{g.Lobby}) {
		t.Errorf("%d calls of notify, want one for the broken lobby", len(notified))
	}
	if text := logs.String(); !strings.Contains(text, "test panic") || !strings.Contains(text, "timer_test.go") {
		t.Errorf("the log lacks the panic or its stack: %q", text)
	}
	if _, ok := g.m.Get(other.Code()); !ok || other.Closed() {
		t.Error("another lobby is gone")
	}
}

func TestPanicAfterATimeoutKeepsTheLobby(t *testing.T) {
	g := startTimed(t, 60, 2)
	logs := captureLogs(g.Lobby)
	g.m.SetNotify(func(*Lobby) { panic("test panic") })
	turn := g.turn()
	g.advance(60 * time.Second)
	g.wantTimeout(turn)
	g.advance(60 * time.Second) // the next timer still works
	g.wantTimeout(1 - turn)
	g.wantOpen()
	if got := strings.Count(logs.String(), `"panic":"test panic"`); got != 2 {
		t.Errorf("%d panics in the log, want 2", got)
	}
}

// ## Stale timers ##

func TestStaleTimerDoesNothing(t *testing.T) {
	g := startTimed(t, 60, 2)
	g.m.SetNotify(func(*Lobby) { t.Error("notified") })
	fire := func(version int, e event) {
		t.Helper()
		timer := g.timer
		checkUnchanged(t, g.Lobby, func() { g.onTimer(version, e) })
		if g.timer != timer {
			t.Error("the timer was replaced")
		}
		g.checkTimers()
	}

	version, turnEnd := g.version, g.nextEvent()
	if turnEnd.kind != eventTurn {
		t.Fatalf("next event = %+v, want the end of the turn", turnEnd)
	}
	g.do(g.Draw(g.turn()))
	for _, kind := range []eventKind{eventTurn, eventBot, eventRelease, eventRemove} {
		fire(version, event{kind: kind, at: turnEnd.at})
	}
	g.wantOpen()

	g.m.Remove(g.Code())
	fire(g.version, turnEnd)
	g.wantGone()
}
