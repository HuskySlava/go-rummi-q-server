package transport

import (
	"context"
	"errors"
	"sync"

	"github.com/gorilla/websocket"
)

// The most open WebSockets at the same time.
const (
	maxSocketsPerAddress = 50
	// More than one, so that a player can reconnect while the old sockets are
	// still closing.
	maxSocketsPerPlayer = 5
)

var (
	errShuttingDown   = errors.New("the server is shutting down")
	errTooManySockets = errors.New("the address has too many open sockets")
)

// sockets knows all open WebSockets. http.Server forgets a connection when it
// becomes a WebSocket, so a shutdown has to close those by itself.
type sockets struct {
	mu        sync.Mutex // guards everything below
	open      map[*socketSlot]struct{}
	byAddress map[string]int // open sockets, never 0
	byPlayer  map[string]int // the same, by player id
	closing   bool
	empty     chan struct{} // closed when the last socket ends; nil if nobody waits
}

// socketSlot is the place of one WebSocket handler. The lock of sockets guards it.
type socketSlot struct {
	conn    *wsConn // nil until the upgrade is done
	address string  // from clientKey
	player  string  // the id, empty until claim
}

func newSockets() *sockets {
	return &sockets{
		open:      make(map[*socketSlot]struct{}),
		byAddress: make(map[string]int),
		byPlayer:  make(map[string]int),
	}
}

// register must be called before the upgrade: until then http.Server waits for
// the request, so no socket is ever unknown to both. It fails with errShuttingDown
// once the shutdown has begun, and with errTooManySockets if the address has too
// many. After a success, the caller must call unregister.
func (s *sockets) register(address string) (*socketSlot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return nil, errShuttingDown
	}
	if s.byAddress[address] >= maxSocketsPerAddress {
		return nil, errTooManySockets
	}
	slot := &socketSlot{address: address}
	s.open[slot] = struct{}{}
	s.byAddress[address]++
	return slot, nil
}

// claim counts the socket for the player, once. It reports false if the player has
// too many already.
func (s *sockets) claim(slot *socketSlot, playerID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.byPlayer[playerID] >= maxSocketsPerPlayer {
		return false
	}
	slot.player = playerID
	s.byPlayer[playerID]++
	return true
}

// attach sets the connection of the slot after the upgrade.
func (s *sockets) attach(slot *socketSlot, c *wsConn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	slot.conn = c
	if s.closing {
		c.finish(nil, websocket.CloseGoingAway)
	}
}

func (s *sockets) unregister(slot *socketSlot) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.open, slot)
	countDown(s.byAddress, slot.address)
	if slot.player != "" {
		countDown(s.byPlayer, slot.player)
	}
	if len(s.open) == 0 && s.empty != nil {
		close(s.empty)
		s.empty = nil
	}
}

// countDown drops a key that reaches 0, so that the map doesn't grow forever.
func countDown(counts map[string]int, key string) {
	counts[key]--
	if counts[key] <= 0 {
		delete(counts, key)
	}
}

// closeAll refuses new sockets and tells the clients of all others that the
// server goes away. It waits for nobody: every socket has its own writer.
func (s *sockets) closeAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closing = true
	for slot := range s.open {
		if slot.conn != nil {
			slot.conn.finish(nil, websocket.CloseGoingAway)
		}
	}
}

// wait returns when all sockets have ended. When ctx ends first, it closes the
// others at once and returns the error of ctx. Only one call may wait at a time.
func (s *sockets) wait(ctx context.Context) error {
	s.mu.Lock()
	if len(s.open) == 0 {
		s.mu.Unlock()
		return nil
	}
	empty := make(chan struct{})
	s.empty = empty
	s.mu.Unlock()

	select {
	case <-empty:
		return nil
	case <-ctx.Done():
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	for slot := range s.open {
		if slot.conn != nil {
			slot.conn.abort()
		}
	}
	return ctx.Err()
}
