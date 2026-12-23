package lobbies

import (
	"context"
	"fmt"
	"math/rand/v2"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"go-rummi-q-server/internal/clock"
	"go-rummi-q-server/internal/clock/clocktest"
)

const (
	soakLobbies = 50
	// soakGuard is real time. The test needs a few seconds.
	soakGuard = 60 * time.Second

	// soakRounds is more than a game can have turns: 50 draws, at most one play
	// per tile, and at most 3 passes before each play and 4 at the end.
	soakRounds = 500
)

// TestSoak runs many games to the end at the same time. Each timer has its own
// goroutine, as with the real clock.
func TestSoak(t *testing.T) {
	goroutines := runtime.NumGoroutine()

	// At least one move per second, so that no lobby gets to the 10 minutes after
	// which it is removed for want of a human.
	think := ThinkTime{Min: time.Second / 2, Max: time.Second}
	var timers sync.WaitGroup
	c := parallelClock{Fake: newClock(), running: &timers}
	m := newManager(c, rand.NewChaCha8([32]byte{1}), think)
	m.SetNotify(func(l *Lobby) {
		// What the hub does after a change, while other lobbies move.
		if _, ok := m.Get(l.Code()); !ok {
			t.Errorf("lobby %s is gone", l.Code())
		}
		for seat := range maxSeats {
			l.View(seat)
		}
	})

	lobbies := make([]*Lobby, soakLobbies)
	// A deadlock can hold any lock, so nothing but a panic is sure to end the test.
	guard := time.AfterFunc(soakGuard, func() { panic(describeSoak(lobbies)) })
	defer guard.Stop()

	for i := range lobbies {
		lobbies[i] = fillWithBots(t, m, i)
	}
	var starts sync.WaitGroup
	for _, l := range lobbies {
		starts.Go(func() {
			if err := l.Start(0); err != nil {
				t.Errorf("start: %v", err)
			}
		})
	}
	starts.Wait()

	for round := 0; unfinished(lobbies) > 0; round++ {
		if t.Failed() || round == soakRounds {
			t.Fatalf("stopped in round %d\n%s", round, describeSoak(lobbies))
		}
		// Every lobby has exactly one timer, even after its game. Without the wait,
		// the clock could run ahead of a bot that is still busy.
		if err := c.WaitPending(context.Background(), len(lobbies)); err != nil {
			t.Fatal(err)
		}
		c.Advance(think.Max)
	}
	// A lobby is finished before its timer has told the listener, which needs the
	// lobby to be there.
	timers.Wait()

	for _, l := range lobbies {
		m.Remove(l.Code())
	}
	if got := c.Pending(); got != 0 {
		t.Errorf("%d timers left, want 0", got)
	}
	for runtime.NumGoroutine() > goroutines { // the guard ends this too
		runtime.Gosched()
	}
}

// parallelClock runs every timer on a goroutine of its own.
type parallelClock struct {
	*clocktest.Fake
	running *sync.WaitGroup // the goroutines of timers that have fired
}

func (c parallelClock) AfterFunc(d time.Duration, f func()) clock.Timer {
	return c.Fake.AfterFunc(d, func() { c.running.Go(f) })
}

// startBots returns a lobby where 4 bots play. Such a lobby isn't possible in
// real life, where a human must be the host.
func startBots(t testing.TB, m *Manager, i int) *Lobby {
	t.Helper()
	l := fillWithBots(t, m, i)
	must(t, l.Start(0))
	return l
}

// fillWithBots returns a waiting lobby with 4 bots. Seat 0 is still the host.
func fillWithBots(t testing.TB, m *Manager, i int) *Lobby {
	t.Helper()
	l, err := m.Create(player(i).ID, 30, true, true)
	must(t, err)
	mustJoin(t, l, i, 0)
	for range maxSeats - 1 {
		must(t, l.AddBot(0))
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	l.seats[0] = &seat{name: l.unusedBotName(), bot: true, ready: true}
	l.changed()
	return l
}

func unfinished(lobbies []*Lobby) int {
	count := 0
	for _, l := range lobbies {
		if l.Info().Status != StatusFinished {
			count++
		}
	}
	return count
}

// describeSoak returns the lobbies that are not finished and the stacks of all
// goroutines. It must not wait for a lock.
func describeSoak(lobbies []*Lobby) string {
	var text strings.Builder
	for i, l := range lobbies {
		switch {
		case l == nil:
			fmt.Fprintf(&text, "lobby %d: not created\n", i)
		case !l.mu.TryLock():
			fmt.Fprintf(&text, "lobby %d: locked\n", i)
		default:
			if l.status != StatusFinished || l.closed {
				fmt.Fprintf(&text, "lobby %d: %s, closed %v, version %d\n", i, l.status, l.closed, l.version)
			}
			l.mu.Unlock()
		}
	}
	stacks := make([]byte, 1<<20)
	return text.String() + string(stacks[:runtime.Stack(stacks, true)])
}
