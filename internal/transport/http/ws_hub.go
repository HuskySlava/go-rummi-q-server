package transport

import (
	"errors"
	"log/slog"
	"sync"

	"github.com/gorilla/websocket"

	"go-rummi-q-server/internal/clock"
	"go-rummi-q-server/internal/domain/lobbies"
)

// errStale means that the connection no longer has its seat: another one
// replaced it, or the player left.
var errStale = errors.New("the connection has no seat")

// hub knows the connections of every lobby.
//
// Lock order: a room's lock, then the lobby's own. The hub's lock is never held
// together with either.
type hub struct {
	clock  clock.Clock
	logger *slog.Logger

	mu    sync.Mutex // guards rooms and every room.refs
	rooms map[*lobbies.Lobby]*room
}

// room is the connected side of one lobby. Every change of the lobby must go
// through it, or the clients don't hear of it.
type room struct {
	lobby  *lobbies.Lobby
	clock  clock.Clock
	logger *slog.Logger
	refs   int // connections and calls that use the room

	// mu covers a whole step: the change and queueing the new states. So every
	// client gets its states in order.
	mu     sync.Mutex
	conns  map[int]*wsConn       // by seat
	limits map[int]*arrangeLimit // by seat, so a new socket doesn't get around it
}

func newHub(c clock.Clock, logger *slog.Logger) *hub {
	return &hub{clock: c, logger: logger, rooms: make(map[*lobbies.Lobby]*room)}
}

// join gives the player a seat and connects it to c. After a success, the caller
// must call disconnect once when the connection ends.
func (h *hub) join(lobby *lobbies.Lobby, p lobbies.Player, c *wsConn) (*room, int, error) {
	r := h.acquire(lobby)
	joined := false
	defer func() {
		if !joined { // also after a panic
			h.release(r)
		}
	}()
	seat, err := r.join(p, c)
	if err != nil {
		return nil, 0, err
	}
	joined = true
	return r, seat, nil
}

// disconnect ends what join began.
func (h *hub) disconnect(r *room, seat int, c *wsConn) {
	defer h.release(r)
	r.disconnect(seat, c)
}

// changed tells the clients about a change that came from no connection. The
// caller must hold no lock.
func (h *hub) changed(lobby *lobbies.Lobby) {
	if r, ok := h.find(lobby); ok {
		defer h.release(r)
		r.changed()
	}
}

// arranged tells the other clients about a step of the bot in the seat. The caller
// must hold no lock.
func (h *hub) arranged(lobby *lobbies.Lobby, seat int) {
	if r, ok := h.find(lobby); ok {
		defer h.release(r)
		r.arranged(seat)
	}
}

// find is acquire, but only for a room that is already there.
func (h *hub) find(lobby *lobbies.Lobby) (*room, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	r, ok := h.rooms[lobby]
	if ok {
		r.refs++
	}
	return r, ok
}

func (h *hub) acquire(lobby *lobbies.Lobby) *room {
	h.mu.Lock()
	defer h.mu.Unlock()
	r, ok := h.rooms[lobby]
	if !ok {
		r = &room{
			lobby:  lobby,
			clock:  h.clock,
			logger: h.logger,
			conns:  make(map[int]*wsConn),
			limits: make(map[int]*arrangeLimit),
		}
		h.rooms[lobby] = r
	}
	r.refs++
	return r
}

func (h *hub) release(r *room) {
	h.mu.Lock()
	defer h.mu.Unlock()
	r.refs--
	if r.refs == 0 {
		delete(h.rooms, r.lobby)
	}
}

// ## Steps ##

func (r *room) join(p lobbies.Player, c *wsConn) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	seat, err := r.lobby.Join(p)
	if err != nil {
		return 0, err
	}
	if old := r.conns[seat]; old != nil {
		old.finish(nil, websocket.CloseNormalClosure)
	}
	r.conns[seat] = c
	told := false
	defer func() {
		if !told {
			// After a panic nobody will call disconnect, and a seat that stays
			// connected would keep the lobby forever.
			delete(r.conns, seat)
			_ = r.lobby.SetConnected(seat, false)
		}
	}()
	r.broadcast()
	if a, ok := r.lobby.Arranging(); ok && a.Seat != seat {
		c.enqueue(encode(a))
	}
	told = true
	return seat, nil
}

// act runs one change of the lobby for the seat. If that ends the game, it also
// reports the results: after the step, so that a slow store holds up only c.
func (r *room) act(seat int, c *wsConn, change func() error) error {
	if err := r.change(seat, c, change); err != nil {
		return err
	}
	r.lobby.ReportResults()
	return nil
}

// change does the step of act. A stale connection must not act, because the seat
// may have a new owner.
func (r *room) change(seat int, c *wsConn, change func() error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.conns[seat] != c {
		return errStale
	}
	if err := change(); err != nil {
		return err
	}
	r.broadcast()
	return nil
}

// leave gives up the seat and closes the connection.
func (r *room) leave(seat int, c *wsConn) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.conns[seat] != c {
		return errStale
	}
	if err := r.lobby.Leave(seat); err != nil {
		return err
	}
	delete(r.conns, seat)
	r.broadcast()
	c.finish(nil, websocket.CloseNormalClosure)
	return nil
}

func (r *room) disconnect(seat int, c *wsConn) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.conns[seat] != c {
		return
	}
	delete(r.conns, seat)
	// This only fails if the lobby is gone, and then there is nothing to tell.
	if err := r.lobby.SetConnected(seat, false); err == nil {
		r.broadcast()
	}
}

// changed sends the new states, or closes all connections if the lobby is gone.
func (r *room) changed() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.lobby.Closed() {
		r.broadcast()
		return
	}
	for _, c := range r.conns {
		c.finish(nil, websocket.CloseNormalClosure)
	}
	clear(r.conns)
}

// broadcast sends every connected seat its own view. It needs mu to be held.
func (r *room) broadcast() {
	for seat, c := range r.conns {
		c.enqueue(encode(r.lobby.View(seat)))
	}
}
