package lobbies

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestCreateAndGet(t *testing.T) {
	m, _ := newTestManager()
	seen := make(map[string]bool)
	for _, turnSeconds := range []int{0, 30, 60, 120} {
		l, err := m.Create("p_0", turnSeconds, true, true)
		if err != nil {
			t.Fatalf("Create(%d): %v", turnSeconds, err)
		}
		code := l.Code()
		if len(code) != 6 || strings.Trim(code, "ABCDEFGHJKMNPQRSTUVWXYZ23456789") != "" {
			t.Errorf("code %q breaks the protocol", code)
		}
		if seen[code] {
			t.Errorf("code %q is used twice", code)
		}
		seen[code] = true

		for _, c := range []string{code, strings.ToLower(code)} {
			if got, ok := m.Get(c); !ok || got != l {
				t.Errorf("Get(%q) did not find the lobby", c)
			}
		}
		if got := l.View(0).Lobby.TurnSeconds; got != turnSeconds {
			t.Errorf("turn seconds = %d, want %d", got, turnSeconds)
		}
	}
	if _, ok := m.Get("AAAAAA"); ok {
		t.Error("Get found a lobby that does not exist")
	}
}

func TestCreateRefusesTurnSeconds(t *testing.T) {
	m, _ := newTestManager()
	for _, turnSeconds := range []int{-1, 1, 45, 90, 121} {
		_, err := m.Create("p_0", turnSeconds, true, true)
		checkRefused(t, err, CodeBadRequest, "")
	}
}

func TestCreateKeepsHints(t *testing.T) {
	for _, hints := range []bool{true, false} {
		t.Run(fmt.Sprint(hints), func(t *testing.T) {
			m, _ := newTestManager()
			l, err := m.Create("p_0", 0, hints, true)
			must(t, err)
			check := func(status Status) {
				t.Helper()
				for seat := range 2 {
					got := l.View(seat).Lobby
					if got.Status != status || got.Hints != hints {
						t.Errorf("seat %d: status %s, hints %v; want %s, %v", seat, got.Status, got.Hints, status, hints)
					}
				}
			}

			mustJoin(t, l, 0, 0)
			mustJoin(t, l, 1, 1)
			check(StatusWaiting)
			readyAll(t, l)
			must(t, l.Start(0))
			check(StatusPlaying)
			playToEnd(t, l, func() {})
			check(StatusFinished)
			must(t, l.Rematch(0))
			check(StatusPlaying)
		})
	}
}

func TestCreateKeepsTileCounts(t *testing.T) {
	for _, tileCounts := range []bool{true, false} {
		t.Run(fmt.Sprint(tileCounts), func(t *testing.T) {
			m, _ := newTestManager()
			l, err := m.Create("p_0", 0, true, tileCounts)
			must(t, err)
			check := func(status Status) {
				t.Helper()
				for _, seat := range []int{0, 1, 9} { // nobody has seat 9
					view := l.View(seat)
					if view.Lobby.Status != status || view.Lobby.TileCounts != tileCounts {
						t.Errorf("seat %d: status %s, tile counts %v; want %s, %v",
							seat, view.Lobby.Status, view.Lobby.TileCounts, status, tileCounts)
					}
					for _, s := range view.Seats {
						hidden := !tileCounts && status == StatusPlaying && s.Seat != seat
						want := len(l.View(s.Seat).You.Rack)
						switch {
						case hidden && s.Tiles != nil:
							t.Errorf("%s: seat %d sees that seat %d has %d tiles", status, seat, s.Seat, *s.Tiles)
						case !hidden && s.Tiles == nil:
							t.Errorf("%s: seat %d doesn't see the tile count of seat %d", status, seat, s.Seat)
						case !hidden && *s.Tiles != want:
							t.Errorf("%s: seat %d sees %d tiles of seat %d, want %d", status, seat, *s.Tiles, s.Seat, want)
						}
					}
				}
			}

			mustJoin(t, l, 0, 0)
			mustJoin(t, l, 1, 1)
			check(StatusWaiting)
			readyAll(t, l)
			must(t, l.Start(0))
			check(StatusPlaying)
			other := string(marshal(t, l.View(0).Seats[1]))
			if got := strings.Contains(other, `"tiles":null`); got == tileCounts {
				t.Errorf("the other seat is sent as %s", other)
			}
			playToEnd(t, l, func() {
				if l.View(0).Lobby.Status == StatusPlaying {
					check(StatusPlaying)
				}
			})
			check(StatusFinished)
			must(t, l.Rematch(0))
			check(StatusPlaying)
		})
	}
}

func TestCreateCodes(t *testing.T) {
	first := []byte{0, 1, 2, 3, 4, 5}
	script := slices.Concat(
		first,
		first, // taken: must be dropped
		[]byte{255, 248, 247, 31, 30, 0},
		[]byte{1, 2, 3, 4, 5, 6},
	)
	m := newManager(newClock(), bytes.NewReader(script), ThinkTime{})
	for _, want := range []string{"ABCDEF", "9A9ABC"} {
		l, err := m.Create("p_0", 0, true, true)
		if err != nil {
			t.Fatal(err)
		}
		if l.Code() != want {
			t.Errorf("code = %q, want %q", l.Code(), want)
		}
	}

	// The script is over.
	_, err := m.Create("p_0", 0, true, true)
	checkRefused(t, err, CodeInternal, "")
	if !errors.Is(err, io.EOF) {
		t.Errorf("error %v does not wrap the cause", err)
	}
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

func TestCreateGivesUp(t *testing.T) {
	m := newManager(newClock(), zeroReader{}, ThinkTime{})
	if _, err := m.Create("p_0", 0, true, true); err != nil {
		t.Fatal(err)
	}
	_, err := m.Create("p_0", 0, true, true)
	checkRefused(t, err, CodeInternal, "")
}

func wantTooMany(t *testing.T, m *Manager, playerID string) {
	t.Helper()
	if _, err := m.Create(playerID, 0, true, true); !errors.Is(err, ErrTooManyLobbies) {
		t.Errorf("create a lobby for %s: error = %v, want ErrTooManyLobbies", playerID, err)
	}
}

func TestLobbiesPerPlayer(t *testing.T) {
	m, c := newTestManager()
	create := func(playerID string) *Lobby {
		t.Helper()
		l, err := m.Create(playerID, 0, true, true)
		must(t, err)
		return l
	}
	var open []*Lobby
	for range 5 {
		open = append(open, create("p_0"))
	}
	wantTooMany(t, m, "p_0")
	create("p_1") // others are not affected

	// Every way to end a lobby frees one place, and only one.
	m.Remove(open[0].Code())
	m.Remove(open[0].Code())
	m.forget(open[0])
	create("p_0")
	wantTooMany(t, m, "p_0")

	mustJoin(t, open[1], 7, 0)
	must(t, open[1].Leave(0))
	create("p_0")
	wantTooMany(t, m, "p_0")

	c.Advance(idleLimit) // nobody ever joined the others
	if len(m.lobbies) != 0 || len(m.created) != 0 {
		t.Errorf("%d lobbies and %d creators left, want none", len(m.lobbies), len(m.created))
	}
	create("p_0")
}

func TestLobbiesPerPlayerInParallel(t *testing.T) {
	m, _ := newTestManager()
	var created atomic.Int32
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if _, err := m.Create("p_0", 0, true, true); err == nil {
				created.Add(1)
			}
		})
	}
	wg.Wait()
	if got := created.Load(); got != 5 {
		t.Errorf("%d lobbies created, want 5", got)
	}
}

func TestLobbiesInTotal(t *testing.T) {
	m, _ := newTestManager()
	var last *Lobby
	for i := range 5000 {
		l, err := m.Create(player(i/5).ID, 0, true, true)
		if err != nil {
			t.Fatalf("lobby %d: %v", i+1, err)
		}
		last = l
	}
	wantTooMany(t, m, "p_new")
	m.Remove(last.Code())
	if _, err := m.Create("p_new", 0, true, true); err != nil {
		t.Errorf("create after a removal: %v", err)
	}
	wantTooMany(t, m, "p_new")
}

func TestRemove(t *testing.T) {
	m, _ := newTestManager()
	l := newLobby(t, m, 0, 1)
	m.Remove(strings.ToLower(l.Code()))
	m.Remove(l.Code()) // nothing left to remove
	if _, ok := m.Get(l.Code()); ok {
		t.Error("the lobby is still there")
	}

	_, joinErr := l.Join(player(0))
	for name, err := range map[string]error{
		"Join":         joinErr,
		"Leave":        l.Leave(0),
		"SetConnected": l.SetConnected(0, true),
		"SetReady":     l.SetReady(0, true),
		"AddBot":       l.AddBot(0),
		"RemoveBot":    l.RemoveBot(0, 1),
		"Start":        l.Start(0),
		"Play":         l.Play(0, nil),
		"Draw":         l.Draw(0),
		"Rematch":      l.Rematch(0),
	} {
		t.Run(name, func(t *testing.T) { checkRefused(t, err, CodeNotFound, "") })
	}
}

func TestClosedLobbyLeavesANewerOneAlone(t *testing.T) {
	m := newManager(newClock(), zeroReader{}, ThinkTime{}) // every code is the same
	old := newLobby(t, m, 0, 1)
	m.Remove(old.Code())
	newer := newLobby(t, m, 0, 1)

	m.forget(old)
	if got, ok := m.Get(newer.Code()); !ok || got != newer {
		t.Error("the newer lobby with the same code was removed")
	}
}

func TestConcurrentUse(t *testing.T) {
	m, _ := newTestManager()
	l := newLobby(t, m, 60, 1) // seat 0 stays, so the lobby does too
	var wg sync.WaitGroup
	for i := 1; i <= 8; i++ {
		wg.Go(func() {
			for range 100 {
				seat, err := l.Join(player(i))
				if err == nil {
					l.View(seat)
					if err := l.Leave(seat); err != nil {
						t.Errorf("leave: %v", err)
					}
				} else if code := err.(*Error).Code; code != CodeLobbyFull {
					t.Errorf("join: %v", err)
				}
				if _, ok := m.Get(l.Code()); !ok {
					t.Error("the lobby is gone")
				}
				l.Info()
			}
		})
		wg.Go(func() {
			// Lobbies that close themselves while others are created.
			for range 20 {
				other, err := m.Create(player(i).ID, 0, true, true)
				if err != nil {
					t.Errorf("create: %v", err)
					return
				}
				seat, err := other.Join(player(i))
				if err != nil {
					t.Errorf("join: %v", err)
					return
				}
				if err := other.Leave(seat); err != nil {
					t.Errorf("leave: %v", err)
				}
			}
		})
	}
	wg.Wait()
	if got := l.Info().SeatsTaken; got != 1 {
		t.Errorf("%d seats taken, want 1", got)
	}
}
