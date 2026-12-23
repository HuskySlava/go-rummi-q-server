package lobbies

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"
	"time"

	"go-rummi-q-server/internal/clock"
	"go-rummi-q-server/internal/clock/clocktest"
	"go-rummi-q-server/internal/store"
)

// newClock is not in UTC, so that a missing conversion shows.
func newClock() *clocktest.Fake {
	return clocktest.New(time.Date(2030, 1, 1, 14, 0, 0, 0, time.FixedZone("", 2*60*60)))
}

func newTestManager() (*Manager, *clocktest.Fake) {
	return newThinkingManager(ThinkTime{})
}

func newThinkingManager(think ThinkTime) (*Manager, *clocktest.Fake) {
	c := newClock()
	return newManager(c, rand.NewChaCha8([32]byte{1}), think), c
}

// newManager returns a manager with a store of its own that logs nothing. Its bots
// play without steps.
func newManager(c clock.Clock, random io.Reader, think ThinkTime) *Manager {
	return NewManager(c, random, think, 0, store.NewMemory(), slog.New(slog.DiscardHandler))
}

// captureLogs returns what the lobby logs from now on.
func captureLogs(l *Lobby) *bytes.Buffer {
	var logs bytes.Buffer
	l.logger = slog.New(slog.NewJSONHandler(&logs, nil))
	return &logs
}

func player(i int) Player {
	return Player{ID: fmt.Sprintf("p_%d", i), Name: fmt.Sprintf("Player %d", i)}
}

// newLobby returns a lobby with humans in its first seats.
func newLobby(t *testing.T, m *Manager, turnSeconds, humans int) *Lobby {
	t.Helper()
	l, err := m.Create(player(0).ID, turnSeconds, true, true)
	if err != nil {
		t.Fatalf("create lobby: %v", err)
	}
	for i := range humans {
		mustJoin(t, l, i, i)
	}
	return l
}

// newGame returns a lobby where the humans have started a game.
func newGame(t *testing.T, m *Manager, turnSeconds, humans int) *Lobby {
	t.Helper()
	l := newLobby(t, m, turnSeconds, humans)
	readyAll(t, l)
	must(t, l.Start(0))
	return l
}

func readyAll(t *testing.T, l *Lobby) {
	t.Helper()
	for _, s := range l.View(0).Seats {
		if !s.Bot {
			must(t, l.SetReady(s.Seat, true))
		}
	}
}

func mustJoin(t testing.TB, l *Lobby, i, want int) {
	t.Helper()
	seat, err := l.Join(player(i))
	if err != nil || seat != want {
		t.Fatalf("player %d joins: seat %d, error %v; want seat %d", i, seat, err, want)
	}
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func checkRefused(t *testing.T, err error, code Code, detail string) {
	t.Helper()
	var refused *Error
	if !errors.As(err, &refused) {
		t.Errorf("error = %v, want code %s", err, code)
		return
	}
	if refused.Code != code || refused.Detail != detail {
		t.Errorf("code %q, detail %q; want %q, %q", refused.Code, refused.Detail, code, detail)
	}
	if refused.Message == "" {
		t.Error("the message is empty")
	}
}

// checkUnchanged runs a call that must be refused or do nothing, and checks that
// seat 0 sees the same as before.
func checkUnchanged(t *testing.T, l *Lobby, call func()) {
	t.Helper()
	before := l.View(0)
	call()
	if after := l.View(0); !reflect.DeepEqual(before, after) {
		t.Errorf("the lobby changed:\nbefore %+v\nafter  %+v", before, after)
	}
}

func names(l *Lobby) []string {
	var names []string
	for _, s := range l.View(0).Seats {
		names = append(names, s.Name)
	}
	return names
}

func TestJoin(t *testing.T) {
	m, _ := newTestManager()
	l := newLobby(t, m, 0, 0)
	if got := l.View(0).Lobby.HostSeat; got != noSeat {
		t.Errorf("host of an empty lobby = %d", got)
	}
	checkRefused(t, l.AddBot(noSeat), CodeNotHost, "")

	for i := range 4 {
		mustJoin(t, l, i, i)
	}
	if got := l.View(0).Lobby.HostSeat; got != 0 {
		t.Errorf("host = %d, want 0", got)
	}
	if got, want := l.Info(), (Info{l.Code(), StatusWaiting, 4, 4}); got != want {
		t.Errorf("info = %+v, want %+v", got, want)
	}

	checkUnchanged(t, l, func() {
		_, err := l.Join(player(4))
		checkRefused(t, err, CodeLobbyFull, "")
		mustJoin(t, l, 2, 2) // rejoin, though the lobby is full
	})

	must(t, l.Leave(1))
	must(t, l.Leave(3))
	mustJoin(t, l, 4, 1)
}

func TestJoinDuringAGame(t *testing.T) {
	m, _ := newTestManager()
	l := newGame(t, m, 0, 2)
	checkUnchanged(t, l, func() {
		_, err := l.Join(player(9))
		checkRefused(t, err, CodeGameInProgress, "")
		mustJoin(t, l, 1, 1)
	})
}

func TestLeaveMovesTheHost(t *testing.T) {
	m, _ := newTestManager()
	l := newLobby(t, m, 0, 1)
	must(t, l.AddBot(0)) // seat 1
	mustJoin(t, l, 2, 2)
	mustJoin(t, l, 3, 3)

	must(t, l.Leave(3))
	if got := l.View(0).Lobby.HostSeat; got != 0 {
		t.Errorf("host = %d after another player left, want 0", got)
	}
	mustJoin(t, l, 3, 3)
	must(t, l.Leave(0))
	if got := l.View(0).Lobby.HostSeat; got != 2 {
		t.Errorf("host = %d, want 2: seat 1 is a bot", got)
	}
	mustJoin(t, l, 0, 0)
	if got := l.View(0).Lobby.HostSeat; got != 2 {
		t.Errorf("host = %d after the old host came back, want 2", got)
	}
}

func TestLastHumanRemovesTheLobby(t *testing.T) {
	m, _ := newTestManager()
	l := newLobby(t, m, 0, 1)
	must(t, l.AddBot(0))
	must(t, l.Leave(0))
	if _, ok := m.Get(l.Code()); ok {
		t.Error("a lobby without humans is still there")
	}
	_, err := l.Join(player(1))
	checkRefused(t, err, CodeNotFound, "")
}

func TestLeaveDuringAGame(t *testing.T) {
	m, _ := newTestManager()
	l := newGame(t, m, 0, 2)
	connected := func() (got []bool) {
		for _, s := range l.View(0).Seats {
			got = append(got, s.Connected)
		}
		return got
	}

	must(t, l.Leave(0))
	view := l.View(1)
	if want := []bool{false, true}; !slices.Equal(connected(), want) {
		t.Errorf("connected = %v, want %v", connected(), want)
	}
	if view.Lobby.HostSeat != 0 || view.Lobby.Status != StatusPlaying {
		t.Errorf("lobby = %+v, want the same host and game", view.Lobby)
	}
	checkUnchanged(t, l, func() { must(t, l.Leave(0)) })

	version := l.View(0).Version
	mustJoin(t, l, 0, 0)
	if want := []bool{true, true}; !slices.Equal(connected(), want) {
		t.Errorf("connected = %v right after Join, want %v", connected(), want)
	}
	if got := l.View(0).Version; got != version+1 {
		t.Errorf("version = %d after coming back, want %d", got, version+1)
	}

	must(t, l.Leave(0))
	must(t, l.Leave(1))
	if _, ok := m.Get(l.Code()); ok {
		t.Error("a game without humans is still there")
	}
}

func TestSetConnected(t *testing.T) {
	m, _ := newTestManager()
	l := newLobby(t, m, 0, 1)
	must(t, l.AddBot(0))
	if !l.View(0).Seats[0].Connected {
		t.Error("not connected right after Join")
	}

	for _, connected := range []bool{false, true, false} {
		version := l.View(0).Version
		must(t, l.SetConnected(0, connected))
		if got := l.View(0); got.Seats[0].Connected != connected || got.Version != version+1 {
			t.Errorf("connected = %v, version = %d; want %v, %d",
				got.Seats[0].Connected, got.Version, connected, version+1)
		}
		checkUnchanged(t, l, func() { must(t, l.SetConnected(0, connected)) })
	}

	version := l.View(0).Version
	mustJoin(t, l, 0, 0)
	if got := l.View(0); !got.Seats[0].Connected || got.Version != version+1 {
		t.Errorf("after joining again: connected = %v, version = %d; want true, %d",
			got.Seats[0].Connected, got.Version, version+1)
	}

	checkUnchanged(t, l, func() {
		for _, seat := range []int{-1, 1, 2, 4} { // 1 is a bot
			checkRefused(t, l.SetConnected(seat, false), CodeBadRequest, "")
		}
	})
}

func TestSetReady(t *testing.T) {
	m, _ := newTestManager()
	l := newLobby(t, m, 0, 1)
	must(t, l.AddBot(0))
	version := l.View(0).Version

	must(t, l.SetReady(0, true))
	if got := l.View(0); !got.Seats[0].Ready || got.Version != version+1 {
		t.Errorf("ready = %v, version = %d; want true, %d", got.Seats[0].Ready, got.Version, version+1)
	}
	checkUnchanged(t, l, func() {
		must(t, l.SetReady(0, true))
		for _, seat := range []int{-1, 1, 2, 4} { // 1 is a bot
			checkRefused(t, l.SetReady(seat, false), CodeBadRequest, "")
			checkRefused(t, l.Leave(seat), CodeBadRequest, "")
		}
	})
	must(t, l.SetReady(0, false))
	if l.View(0).Seats[0].Ready {
		t.Error("still ready")
	}
}

func TestStart(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, l *Lobby) // the host is in seat 0
		by    int
		code  Code // empty if the game starts
	}{
		{"one player", readyAll, 0, CodeNotReady},
		{"a human not ready", func(t *testing.T, l *Lobby) {
			mustJoin(t, l, 1, 1)
			must(t, l.SetReady(0, true))
		}, 0, CodeNotReady},
		{"the host not ready", func(t *testing.T, l *Lobby) {
			mustJoin(t, l, 1, 1)
			must(t, l.SetReady(1, true))
		}, 0, CodeNotReady},
		{"not the host", func(t *testing.T, l *Lobby) {
			mustJoin(t, l, 1, 1)
			readyAll(t, l)
		}, 1, CodeNotHost},
		{"already playing", func(t *testing.T, l *Lobby) {
			mustJoin(t, l, 1, 1)
			readyAll(t, l)
			must(t, l.Start(0))
		}, 0, CodeGameInProgress},
		{"two humans", func(t *testing.T, l *Lobby) {
			mustJoin(t, l, 1, 1)
			readyAll(t, l)
		}, 0, ""},
		{"a human and a bot", func(t *testing.T, l *Lobby) {
			must(t, l.AddBot(0))
			readyAll(t, l)
		}, 0, ""},
		{"seats with a gap", func(t *testing.T, l *Lobby) {
			mustJoin(t, l, 1, 1)
			mustJoin(t, l, 2, 2)
			must(t, l.Leave(1))
			readyAll(t, l)
		}, 0, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, _ := newTestManager()
			l := newLobby(t, m, 0, 1)
			tt.setup(t, l)

			if tt.code != "" {
				checkUnchanged(t, l, func() { checkRefused(t, l.Start(tt.by), tt.code, "") })
				return
			}
			must(t, l.Start(tt.by))
			view := l.View(0)
			if view.Lobby.Status != StatusPlaying || view.Game == nil || len(view.You.Rack) != 14 {
				t.Errorf("no game was dealt: %+v", view)
			}
			for _, s := range view.Seats {
				if s.Tiles == nil {
					t.Errorf("seat %d has no tile count", s.Seat)
				} else if *s.Tiles != 14 {
					t.Errorf("seat %d has %d tiles, want 14", s.Seat, *s.Tiles)
				}
			}
		})
	}
}

func TestStartWithoutRandom(t *testing.T) {
	// Enough for the code, not for the seed of the game.
	m := newManager(newClock(), bytes.NewReader(make([]byte, codeLength)), ThinkTime{})
	l := newLobby(t, m, 60, 2)
	readyAll(t, l)
	checkUnchanged(t, l, func() {
		err := l.Start(0)
		checkRefused(t, err, CodeInternal, "")
		if !errors.Is(err, io.EOF) {
			t.Errorf("error %v does not wrap the cause", err)
		}
	})
}

func TestBots(t *testing.T) {
	m, _ := newTestManager()
	l := newLobby(t, m, 0, 2)
	checkUnchanged(t, l, func() { checkRefused(t, l.AddBot(1), CodeNotHost, "") })
	must(t, l.AddBot(0))
	must(t, l.AddBot(0))
	if got, want := names(l), []string{"Player 0", "Player 1", "Bot Juno", "Bot Milo"}; !slices.Equal(got, want) {
		t.Errorf("names = %v, want %v", got, want)
	}
	if s := l.View(0).Seats[2]; !s.Bot || !s.Ready || !s.Connected {
		t.Errorf("bot seat = %+v, want ready and connected", s)
	}

	checkUnchanged(t, l, func() {
		checkRefused(t, l.AddBot(0), CodeLobbyFull, "")
		checkRefused(t, l.RemoveBot(1, 2), CodeNotHost, "")
		for _, seat := range []int{-1, 1, 4} { // 1 is a human
			checkRefused(t, l.RemoveBot(0, seat), CodeBadRequest, "")
		}
	})

	must(t, l.RemoveBot(0, 2))
	checkUnchanged(t, l, func() { checkRefused(t, l.RemoveBot(0, 2), CodeBadRequest, "") })
	must(t, l.AddBot(0)) // the freed name comes first again
	if got, want := names(l), []string{"Player 0", "Player 1", "Bot Juno", "Bot Milo"}; !slices.Equal(got, want) {
		t.Errorf("names = %v, want %v", got, want)
	}

	readyAll(t, l)
	must(t, l.Start(0))
	checkUnchanged(t, l, func() {
		checkRefused(t, l.AddBot(0), CodeGameInProgress, "")
		checkRefused(t, l.RemoveBot(0, 2), CodeGameInProgress, "")
		checkRefused(t, l.SetReady(0, false), CodeGameInProgress, "")
	})
}

func TestBotNameSkipsAHumanWithIt(t *testing.T) {
	m, _ := newTestManager()
	l := newLobby(t, m, 0, 0)
	if _, err := l.Join(Player{ID: "p_x", Name: "Bot Juno"}); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		must(t, l.AddBot(0))
	}
	if got, want := names(l), []string{"Bot Juno", "Bot Milo", "Bot Iris", "Bot Otto"}; !slices.Equal(got, want) {
		t.Errorf("names = %v, want %v", got, want)
	}
}
