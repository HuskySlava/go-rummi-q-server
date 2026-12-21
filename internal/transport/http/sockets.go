package transport

import (
	"context"
	"errors"
	"sync"

	"github.com/gorilla/websocket"
)

var errShuttingDown = errors.New("the server is shutting down")

// sockets knows all open WebSockets. http.Server forgets a connection when it
// becomes a WebSocket, so a shutdown has to close those by itself.
type sockets struct {
	mu      sync.Mutex // guards everything below
	open    map[*socketSlot]struct{}
	closing bool
	empty   chan struct{} // closed when the last socket ends; nil if nobody waits
}

// socketSlot is the place of one WebSocket handler.
type socketSlot struct {
	conn *wsConn // nil until the upgrade is done
}

func newSockets() *sockets { return &sockets{open: make(map[*socketSlot]struct{})} }

// register must be called before the upgrade: until then http.Server waits for
// the request, so no socket is ever unknown to both. It reports false once the
// shutdown has begun. After a success, the caller must call unregister.
func (s *sockets) register() (*socketSlot, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return nil, false
	}
	slot := &socketSlot{}
	s.open[slot] = struct{}{}
	return slot, true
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
	if len(s.open) == 0 && s.empty != nil {
		close(s.empty)
		s.empty = nil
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
