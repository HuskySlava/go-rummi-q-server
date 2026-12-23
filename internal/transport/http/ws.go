package transport

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/gorilla/websocket"

	"go-rummi-q-server/internal/clock"
	"go-rummi-q-server/internal/domain/lobbies"
	"go-rummi-q-server/internal/players"
	"go-rummi-q-server/internal/store"
)

const (
	maxMessageBytes = 16 << 10

	helloTimeout       = 5 * time.Second
	defaultIdleTimeout = 60 * time.Second
)

var errTooManyMessages = errors.New("the client sends too many messages")

// wsHandler serves the WebSocket of a lobby. It has no auth middleware: the
// token comes in the first message.
type wsHandler struct {
	players     *players.Service
	lobbies     *lobbies.Manager
	hub         *hub
	sockets     *sockets
	logger      *slog.Logger
	now         func() time.Time
	clock       clock.Clock
	upgrader    websocket.Upgrader
	idleTimeout time.Duration
	trustProxy  bool
	warnings    *warner
}

func newWSHandler(deps Deps, allowed origins, warnings *warner) *wsHandler {
	h := &wsHandler{
		players:    deps.Players,
		lobbies:    deps.Lobbies,
		hub:        newHub(deps.Clock, deps.Logger),
		sockets:    newSockets(),
		logger:     deps.Logger,
		now:        deps.Now,
		clock:      deps.Clock,
		trustProxy: deps.TrustProxy,
		warnings:   warnings,
		upgrader: websocket.Upgrader{
			HandshakeTimeout: writeTimeout, // it only limits writing the answer
			CheckOrigin:      func(r *http.Request) bool { return allowed.allowSocket(r, deps.TrustProxy) },
			Error:            upgradeError(deps.Logger),
		},
		idleTimeout: deps.IdleTimeout,
	}
	if h.idleTimeout == 0 {
		h.idleTimeout = defaultIdleTimeout
	}
	return h
}

// ServeHTTP runs for as long as the socket is open.
func (h *wsHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	lobby, ok := h.lobbies.Get(r.PathValue("code"))
	if !ok {
		writeError(w, http.StatusNotFound, codeNotFound, "There is no lobby with this code.")
		return
	}
	slot, err := h.sockets.register(clientKey(r, h.trustProxy))
	if errors.Is(err, errTooManySockets) {
		h.warnings.refused("open WebSockets")
		// Without Retry-After: nobody knows when a socket will end.
		writeError(w, http.StatusTooManyRequests, codeRateLimited, "Too many open connections. Try again later.")
		return
	}
	if err != nil {
		writeInternal(w, h.logger, "open a WebSocket", err)
		return
	}
	defer h.sockets.unregister(slot)
	socket, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return // the upgrader has answered
	}
	socket.SetReadLimit(maxMessageBytes)

	c := newWSConn(socket, sendBuffer, h.logger)
	go c.writeLoop()
	defer c.wait()
	defer c.recoverReader()
	h.sockets.attach(slot, c)
	h.limitControlFrames(c)

	player, ok := h.hello(r.Context(), c)
	if !ok {
		return
	}
	if !h.sockets.claim(slot, player.ID) {
		c.finish(encodeErrorBody(errorBody{
			Code:    codeRateLimited,
			Message: "Too many open connections. Try again later.",
		}), websocket.ClosePolicyViolation)
		return
	}
	room, seat, err := h.hub.join(lobby, lobbies.Player{ID: player.ID, Name: player.Name}, c)
	if err != nil {
		c.finish(encodeError(h.logger, err), websocket.ClosePolicyViolation)
		return
	}
	defer h.hub.disconnect(room, seat, c)

	h.logger.Info("WebSocket connected", "lobby", lobby.Code(), "seat", seat)
	defer h.logger.Info("WebSocket disconnected", "lobby", lobby.Code(), "seat", seat)
	h.serve(room, seat, c)
}

// hello waits for the first message and returns the player it names. If it
// reports false, the connection is over.
func (h *wsHandler) hello(ctx context.Context, c *wsConn) (store.Player, bool) {
	refuse := func() {
		// One message for every case: don't say what is wrong with a token.
		c.finish(encodeErrorBody(errorBody{
			Code:    codeUnauthorized,
			Message: "The first message must be a hello with a valid token.",
		}), websocket.ClosePolicyViolation)
	}
	unauthorized := func() (store.Player, bool) {
		refuse()
		return store.Player{}, false
	}

	timer := h.clock.AfterFunc(helloTimeout, refuse) // closing the socket ends next
	data, err := h.next(c, h.idleTimeout)
	if !timer.Stop() || err != nil {
		// Too late, or the client is gone or sent too much. A hello that arrives
		// together with the timeout must not take a seat on a closing socket.
		return store.Player{}, false
	}
	m, err := decodeClientMessage(data)
	if err != nil || m.Type != typeHello {
		return unauthorized()
	}

	ctx, cancel := context.WithTimeout(ctx, helloTimeout)
	defer cancel()
	player, err := h.players.Authenticate(ctx, m.Token)
	if errors.Is(err, players.ErrUnauthorized) {
		return unauthorized()
	}
	if err != nil {
		c.finish(encodeError(h.logger, err), websocket.CloseInternalServerErr)
		return store.Player{}, false
	}
	return player, true
}

// serve handles the messages of a seated player until the connection ends.
func (h *wsHandler) serve(r *room, seat int, c *wsConn) {
	for {
		data, err := h.next(c, h.idleTimeout)
		if err != nil {
			return
		}
		m, err := decodeClientMessage(data)
		if err == nil {
			err = handleMessage(r, seat, c, m)
		}
		if errors.Is(err, errStale) {
			return
		}
		if err != nil {
			c.enqueue(encodeError(h.logger, err))
			continue
		}
		if m.Type == typeLeave {
			return
		}
	}
}

// handleMessage maps each message type to one method of the lobby.
func handleMessage(r *room, seat int, c *wsConn, m clientMessage) error {
	var change func() error
	switch m.Type {
	case typePing:
		c.enqueue(encodePong())
		return nil
	case typeLeave:
		return r.leave(seat, c)
	case typeArrange: // not through act: it is no change, so no state may follow
		return r.arrange(seat, c, *m.Table)
	case typeReady:
		change = func() error { return r.lobby.SetReady(seat, *m.Ready) }
	case typeAddBot:
		change = func() error { return r.lobby.AddBot(seat) }
	case typeRemoveBot:
		change = func() error { return r.lobby.RemoveBot(seat, *m.Seat) }
	case typeStart:
		change = func() error { return r.lobby.Start(seat) }
	case typePlay:
		change = func() error { return r.lobby.Play(seat, *m.Table) }
	case typeDraw:
		change = func() error { return r.lobby.Draw(seat) }
	case typeRematch:
		change = func() error { return r.lobby.Rematch(seat) }
	default: // the decoder lets nothing else through but a second hello
		return badMessage("This is only possible as the first message.")
	}
	return r.act(seat, c, change)
}

// ## helpers ##

// next returns the next message, of any kind and not parsed yet. If the client
// sends too many, it ends the connection and fails.
func (h *wsHandler) next(c *wsConn, timeout time.Duration) ([]byte, error) {
	data, err := c.read(timeout)
	if err != nil {
		return nil, err
	}
	if err := h.countMessage(c); err != nil {
		return nil, err
	}
	return data, nil
}

func (h *wsHandler) countMessage(c *wsConn) error {
	if _, ok := c.incoming.Take(h.now()); ok {
		return nil
	}
	c.finish(encodeErrorBody(errorBody{
		Code:    codeRateLimited,
		Message: "Too many messages.",
	}), websocket.ClosePolicyViolation)
	return errTooManyMessages
}

// limitControlFrames makes the pings and pongs of the WebSocket protocol count as
// messages: the server answers each ping, and it never asks for a pong. The
// goroutine that reads handles them.
func (h *wsHandler) limitControlFrames(c *wsConn) {
	c.socket.SetPongHandler(func(string) error { return h.countMessage(c) })
	answer := c.socket.PingHandler()
	c.socket.SetPingHandler(func(data string) error {
		if err := h.countMessage(c); err != nil {
			return err
		}
		return answer(data)
	})
}

// read returns the next message. It fails if none arrives within the timeout,
// and after any error the socket can't be read again.
func (c *wsConn) read(timeout time.Duration) ([]byte, error) {
	if err := c.socket.SetReadDeadline(time.Now().Add(timeout)); err != nil {
		return nil, err
	}
	kind, data, err := c.socket.ReadMessage()
	if kind == websocket.BinaryMessage {
		// The protocol is JSON text only. Nothing is no valid JSON, so the decoder
		// refuses it.
		data = nil
	}
	return data, err
}

// upgradeError answers a request that can't become a WebSocket. The protocol has
// no code of its own for a refused origin, and ties bad_request to the status 400.
func upgradeError(logger *slog.Logger) func(http.ResponseWriter, *http.Request, int, error) {
	return func(w http.ResponseWriter, _ *http.Request, status int, reason error) {
		switch {
		case status >= http.StatusInternalServerError:
			writeInternal(w, logger, "upgrade to a WebSocket", reason)
		case status == http.StatusForbidden:
			writeError(w, http.StatusBadRequest, codeBadRequest, "This origin is not allowed.")
		default:
			writeError(w, http.StatusBadRequest, codeBadRequest, "This address needs a WebSocket request.")
		}
	}
}
