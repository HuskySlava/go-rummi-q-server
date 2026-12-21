package transport

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"go-rummi-q-server/internal/domain/lobbies"
	"go-rummi-q-server/internal/players"
	"go-rummi-q-server/internal/store"
)

const (
	maxMessageBytes = 16 << 10

	defaultHelloTimeout = 5 * time.Second
	defaultIdleTimeout  = 60 * time.Second
)

// wsHandler serves the WebSocket of a lobby. It has no auth middleware: the
// token comes in the first message.
type wsHandler struct {
	players      *players.Service
	lobbies      *lobbies.Manager
	hub          *hub
	upgrader     websocket.Upgrader
	helloTimeout time.Duration
	idleTimeout  time.Duration
}

func newWSHandler(deps Deps) *wsHandler {
	h := &wsHandler{
		players: deps.Players,
		lobbies: deps.Lobbies,
		hub:     newHub(),
		upgrader: websocket.Upgrader{
			CheckOrigin: checkOrigin(deps.AllowedOrigins),
			Error:       writeUpgradeError,
		},
		helloTimeout: deps.HelloTimeout,
		idleTimeout:  deps.IdleTimeout,
	}
	if h.helloTimeout == 0 {
		h.helloTimeout = defaultHelloTimeout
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
	socket, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return // the upgrader has answered
	}
	socket.SetReadLimit(maxMessageBytes)

	c := newWSConn(socket, sendBuffer)
	go c.writeLoop()
	defer c.wait()

	player, ok := h.hello(r.Context(), c)
	if !ok {
		return
	}
	room, seat, err := h.hub.join(lobby, lobbies.Player{ID: player.ID, Name: player.Name}, c)
	if err != nil {
		c.finish(encodeError(err), websocket.ClosePolicyViolation)
		return
	}
	defer h.hub.disconnect(room, seat, c)

	log.Printf("WebSocket: seat %d of lobby %s connected", seat, lobby.Code())
	defer log.Printf("WebSocket: seat %d of lobby %s disconnected", seat, lobby.Code())
	h.serve(room, seat, c)
}

// hello waits for the first message and returns the player it names. If it
// reports false, the connection is over.
func (h *wsHandler) hello(ctx context.Context, c *wsConn) (store.Player, bool) {
	unauthorized := func() (store.Player, bool) {
		// One message for every case: don't say what is wrong with a token.
		c.finish(encodeErrorBody(errorBody{
			Code:    codeUnauthorized,
			Message: "The first message must be a hello with a valid token.",
		}), websocket.ClosePolicyViolation)
		return store.Player{}, false
	}

	data, err := c.read(h.helloTimeout)
	if err != nil {
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() {
			return unauthorized()
		}
		return store.Player{}, false // the client is gone or sent too much
	}
	m, err := decodeClientMessage(data)
	if err != nil || m.Type != typeHello {
		return unauthorized()
	}

	ctx, cancel := context.WithTimeout(ctx, h.helloTimeout)
	defer cancel()
	player, err := h.players.Authenticate(ctx, m.Token)
	if errors.Is(err, players.ErrUnauthorized) {
		return unauthorized()
	}
	if err != nil {
		c.finish(encodeError(err), websocket.CloseInternalServerErr)
		return store.Player{}, false
	}
	return player, true
}

// serve handles the messages of a seated player until the connection ends.
func (h *wsHandler) serve(r *room, seat int, c *wsConn) {
	for {
		data, err := c.read(h.idleTimeout)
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
			c.enqueue(encodeError(err))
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

// read returns the next message. It fails if none arrives within the timeout,
// and after any error the socket can't be read again.
func (c *wsConn) read(timeout time.Duration) ([]byte, error) {
	if err := c.socket.SetReadDeadline(time.Now().Add(timeout)); err != nil {
		return nil, err
	}
	_, data, err := c.socket.ReadMessage()
	return data, err
}

// checkOrigin allows the listed origins, and clients that are no browsers: those
// send no Origin header.
func checkOrigin(allowed []string) func(*http.Request) bool {
	return func(r *http.Request) bool {
		origins := r.Header.Values("Origin")
		if len(origins) == 0 {
			return true
		}
		return slices.ContainsFunc(allowed, func(a string) bool { return strings.EqualFold(a, origins[0]) })
	}
}

// writeUpgradeError answers a request that can't become a WebSocket. The
// protocol has no code of its own for a refused origin.
func writeUpgradeError(w http.ResponseWriter, _ *http.Request, status int, reason error) {
	switch {
	case status >= http.StatusInternalServerError:
		writeInternal(w, "upgrade to a WebSocket", reason)
	case status == http.StatusForbidden:
		writeError(w, status, codeBadRequest, "This origin is not allowed.")
	default:
		writeError(w, status, codeBadRequest, "This address needs a WebSocket request.")
	}
}
