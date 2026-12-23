package transport

import (
	"errors"
	"fmt"
	"net/http"
	"runtime"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"go-rummi-q-server/internal/clock/clocktest"
	"go-rummi-q-server/internal/domain/lobbies"
)

func TestSocketCounts(t *testing.T) {
	s := newSockets()
	register := func(address string) *socketSlot {
		t.Helper()
		slot, err := s.register(address)
		if err != nil {
			t.Fatalf("register: %v", err)
		}
		return slot
	}
	var slots []*socketSlot
	for range maxSocketsPerAddress {
		slots = append(slots, register("a"))
	}
	if _, err := s.register("a"); !errors.Is(err, errTooManySockets) {
		t.Errorf("one more: error = %v, want errTooManySockets", err)
	}
	slots = append(slots, register("b"))

	for i, slot := range slots[:maxSocketsPerPlayer+1] {
		if got, want := s.claim(slot, "p_1"), i < maxSocketsPerPlayer; got != want {
			t.Errorf("socket %d of the player: %v, want %v", i+1, got, want)
		}
	}
	if !s.claim(slots[maxSocketsPerPlayer], "p_2") {
		t.Error("another player is refused")
	}

	s.unregister(slots[0])
	slots[0] = register("a")
	if !s.claim(slots[0], "p_1") {
		t.Error("a closed socket still counts for its player")
	}
	for _, slot := range slots {
		s.unregister(slot)
	}
	if len(s.open)+len(s.byAddress)+len(s.byPlayer) != 0 {
		t.Errorf("left: %d sockets, addresses %v, players %v", len(s.open), s.byAddress, s.byPlayer)
	}
}

func TestWSLimitPerAddress(t *testing.T) {
	logger, logs := newTestLogger()
	// Not the clock of the hello timeout, which would end the silent sockets.
	now := clocktest.New(testStart)
	s := newWSServer(t, func(d *Deps) {
		d.Logger, d.Now, d.TrustProxy = logger, now.Now, true
	})
	dialFrom := func(address string) (*http.Response, error) {
		socket, resp, err := dial(s.url, s.lobby.Code(), http.Header{"X-Forwarded-For": {address}})
		if err == nil {
			t.Cleanup(func() { _ = socket.Close() })
		}
		return resp, err
	}
	wantRefused := func(warnings int) {
		t.Helper()
		resp, err := dialFrom("192.0.2.1")
		if err == nil {
			t.Fatal("the upgrade succeeded")
		}
		checkRefusedUpgrade(t, resp, http.StatusTooManyRequests, codeRateLimited)
		lines := logs.lines(t, limitWarning)
		if len(lines) != warnings {
			t.Fatalf("%d warnings, want %d", len(lines), warnings)
		}
		if last := lines[len(lines)-1]; last["limit"] != "open WebSockets" {
			t.Errorf("warning = %v, want the limit of open WebSockets", last)
		}
	}

	for i := range maxSocketsPerAddress {
		if i == upgradesPerMinute-5 { // leaves room for the refused ones
			now.Advance(time.Minute)
		}
		if _, err := dialFrom("192.0.2.1"); err != nil {
			t.Fatalf("socket %d: %v", i+1, err)
		}
	}
	wantRefused(1)
	wantRefused(1)
	if _, err := dialFrom("192.0.2.2"); err != nil {
		t.Errorf("another address: %v", err)
	}
	now.Advance(time.Minute)
	wantRefused(2)
	checkNoAddress(t, logs, "192.0.2.")
}

func TestWSLimitPerPlayer(t *testing.T) {
	s, handler := newTrackedServer(t)
	token := s.token("Ada")
	var clients []*wsClient
	next := func() *wsClient {
		t.Helper()
		var err error
		// Not two in one lobby: the newer socket would end the older one.
		s.lobby, err = handler.lobbies.Create(fmt.Sprintf("p_host%d", len(clients)), 0, true, true)
		if err != nil {
			t.Fatal(err)
		}
		c := s.hello(token)
		clients = append(clients, c)
		return c
	}

	for range maxSocketsPerPlayer {
		next().state()
	}
	refused := next()
	refused.wantError(codeRateLimited, "")
	refused.wantCloseCode(websocket.ClosePolicyViolation)
	if got := s.lobby.Info().SeatsTaken; got != 0 {
		t.Errorf("the refused socket took %d seats", got)
	}
	s.hello(s.token("Linus")).state() // the limit is for one player only

	_ = clients[0].socket.Close()
	id := clients[1].playerID(handler)
	for deadline := time.Now().Add(readTimeout); handler.sockets.ofPlayer(id) == maxSocketsPerPlayer; runtime.Gosched() {
		if time.Now().After(deadline) {
			t.Fatal("the closed socket still counts")
		}
	}
	next().state()
}

// playerID returns the id of the only player with more than one socket.
func (c *wsClient) playerID(h *wsHandler) string {
	c.t.Helper()
	h.sockets.mu.Lock()
	defer h.sockets.mu.Unlock()
	for id, n := range h.sockets.byPlayer {
		if n > 1 {
			return id
		}
	}
	c.t.Fatal("no player has two sockets")
	return ""
}

func (s *sockets) ofPlayer(id string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.byPlayer[id]
}

// TestWSManyReconnects replaces the socket more often than a player may have some
// at the same time.
func TestWSManyReconnects(t *testing.T) {
	s := newWSServer(t)
	token := s.token("Ada")
	c := s.hello(token)
	c.state()
	for range 2 * maxSocketsPerPlayer {
		old := c
		c = s.hello(token)
		if got := c.state(); got.Lobby.Status != lobbies.StatusWaiting || got.You.Seat != 0 {
			t.Errorf("state after a reconnect = %+v", got)
		}
		old.wantCloseCode(websocket.CloseNormalClosure)
	}
	c.wantQuiet()
}
