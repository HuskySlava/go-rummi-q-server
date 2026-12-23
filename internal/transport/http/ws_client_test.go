package transport

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"go-rummi-q-server/internal/clock/clocktest"
	"go-rummi-q-server/internal/domain/lobbies"
	"go-rummi-q-server/internal/players"
	"go-rummi-q-server/internal/protocoltest"
)

// readTimeout only ends a test that would hang.
const readTimeout = 5 * time.Second

// wsServer is a real server with one lobby.
type wsServer struct {
	t       *testing.T
	url     string
	players *players.Service
	lobby   *lobbies.Lobby
	clock   *clocktest.Fake // of the lobbies
	wait    func()          // until every handler has returned
}

// newWSServer starts a server without rate limits. Each of configure may change
// its Deps.
func newWSServer(t *testing.T, configure ...func(*Deps)) *wsServer {
	t.Helper()
	manager, clock := newTimedLobbies()
	deps := testDeps(manager)
	deps.Now = quickClock()
	for _, f := range configure {
		f(&deps)
	}
	lobby, err := deps.Lobbies.Create("p_host", 60, true, true)
	if err != nil {
		t.Fatalf("create lobby: %v", err)
	}
	handler, wait := trackHandlers(t, NewRouter(deps))
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return &wsServer{t: t, url: server.URL, players: deps.Players, lobby: lobby, clock: clock, wait: wait}
}

// quickClock returns a time that is a minute later in every call, so that no rate
// limit is ever reached.
func quickClock() func() time.Time {
	var calls atomic.Int64
	return func() time.Time { return testStart.Add(time.Duration(calls.Add(1)) * time.Minute) }
}

// trackHandlers returns next with a function that waits until every call of it
// has returned. A server doesn't wait for WebSockets.
func trackHandlers(t *testing.T, next http.Handler) (http.Handler, func()) {
	var running sync.WaitGroup
	tracked := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		running.Add(1)
		defer running.Done()
		next.ServeHTTP(w, r)
	})
	return tracked, func() {
		t.Helper()
		ended := make(chan struct{})
		go func() {
			running.Wait()
			close(ended)
		}()
		select {
		case <-ended:
		case <-time.After(readTimeout):
			t.Fatal("a handler is still running")
		}
	}
}

// token creates a player and returns the secret token.
func (s *wsServer) token(name string) string {
	s.t.Helper()
	_, token, err := s.players.Create(s.t.Context(), name)
	if err != nil {
		s.t.Fatalf("create player: %v", err)
	}
	return token
}

// open opens a socket and sends nothing.
func (s *wsServer) open() *wsClient {
	s.t.Helper()
	socket, _, err := dial(s.url, s.lobby.Code(), nil)
	if err != nil {
		s.t.Fatalf("dial: %v", err)
	}
	c := &wsClient{t: s.t, socket: socket}
	s.t.Cleanup(func() {
		_ = socket.Close()
		for _, message := range c.received {
			checkServerMessage(s.t, message)
		}
	})
	return c
}

// hello opens a socket and says hello. It reads no answer.
func (s *wsServer) hello(token string) *wsClient {
	s.t.Helper()
	c := s.open()
	c.send(map[string]any{"type": "hello", "token": token})
	return c
}

// join seats a new player per name. All clients have read every state.
func (s *wsServer) join(names ...string) []*wsClient {
	s.t.Helper()
	var clients []*wsClient
	for _, name := range names {
		clients = append(clients, s.hello(s.token(name)))
		readStates(clients)
	}
	return clients
}

// start seats a new player per name and starts a game. It returns the first
// state of every client.
func (s *wsServer) start(names ...string) ([]*wsClient, []lobbies.State) {
	s.t.Helper()
	clients := s.join(names...)
	for _, c := range clients {
		c.sendText(`{"type": "ready", "ready": true}`)
		readStates(clients)
	}
	clients[0].sendText(`{"type": "start"}`)
	return clients, readStates(clients)
}

func dial(url, code string, header http.Header) (*websocket.Conn, *http.Response, error) {
	address := "ws" + strings.TrimPrefix(url, "http") + "/api/lobbies/" + code + "/ws"
	return websocket.DefaultDialer.Dial(address, header)
}

// wsClient is one player's socket. It keeps every message, and the end of the
// test checks them all against the protocol.
type wsClient struct {
	t        *testing.T
	socket   *websocket.Conn
	received [][]byte
}

func (c *wsClient) send(message any) {
	c.t.Helper()
	data, err := json.Marshal(message)
	if err != nil {
		c.t.Fatalf("marshal: %v", err)
	}
	c.sendText(string(data))
}

func (c *wsClient) sendText(message string) {
	c.t.Helper()
	if err := c.socket.WriteMessage(websocket.TextMessage, []byte(message)); err != nil {
		c.t.Fatalf("send: %v", err)
	}
}

func (c *wsClient) read() ([]byte, error) {
	if err := c.socket.SetReadDeadline(time.Now().Add(readTimeout)); err != nil {
		return nil, err
	}
	_, data, err := c.socket.ReadMessage()
	if err == nil {
		c.received = append(c.received, data)
	}
	return data, err
}

// next reads a message of the type into dest.
func (c *wsClient) next(messageType string, dest any) {
	c.t.Helper()
	data, err := c.read()
	if err != nil {
		c.t.Fatalf("read %s: %v", messageType, err)
	}
	if got := parseObject(c.t, string(data))["type"]; got != messageType {
		c.t.Fatalf("got the message %s, want type %q", data, messageType)
	}
	if err := json.Unmarshal(data, dest); err != nil {
		c.t.Fatalf("unmarshal: %v", err)
	}
}

func (c *wsClient) state() lobbies.State {
	c.t.Helper()
	var state lobbies.State
	c.next("state", &state)
	return state
}

func (c *wsClient) wantError(code, detail string) {
	c.t.Helper()
	var m errorMessage
	c.next("error", &m)
	if m.Error.Code != code || m.Error.Detail != detail {
		c.t.Errorf("error code %q, detail %q; want %q, %q", m.Error.Code, m.Error.Detail, code, detail)
	}
	if m.Error.Message == "" {
		c.t.Error("the error has no message")
	}
}

// wantQuiet proves that the server has sent nothing more, and still answers.
func (c *wsClient) wantQuiet() {
	c.t.Helper()
	c.sendText(`{"type": "ping"}`)
	c.next("pong", &struct{}{})
}

// wantClosed checks that the socket ends without another message.
func (c *wsClient) wantClosed() error {
	c.t.Helper()
	data, err := c.read()
	if err == nil {
		c.t.Fatalf("got the message %s, want a closed socket", data)
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		c.t.Fatal("the socket is still open")
	}
	return err
}

func (c *wsClient) wantCloseCode(code int) {
	c.t.Helper()
	if err := c.wantClosed(); !websocket.IsCloseError(err, code) {
		c.t.Errorf("closed with %v, want code %d", err, code)
	}
}

// readStates reads the state of the same change from every client. It checks
// that nobody sees a tile of another rack.
func readStates(clients []*wsClient) []lobbies.State {
	var states []lobbies.State
	for _, c := range clients {
		c.t.Helper()
		states = append(states, c.state())
	}
	for i, c := range clients {
		raw := string(c.received[len(c.received)-1])
		for j, other := range states {
			if other.Version != states[i].Version {
				c.t.Fatalf("versions %d and %d for the same change", states[i].Version, other.Version)
			}
			if i == j {
				continue
			}
			// A tile in a rack is neither on the table nor just played, so it
			// must not be anywhere.
			for _, tile := range other.You.Rack {
				if strings.Contains(raw, `"`+tile+`"`) {
					c.t.Fatalf("seat %d sees tile %s of seat %d", states[i].You.Seat, tile, other.You.Seat)
				}
			}
		}
	}
	return states
}

// checkServerMessage compares the keys of a message with its protocol example.
func checkServerMessage(t *testing.T, data []byte) {
	t.Helper()
	example := func(name string) []byte { return protocoltest.Example(t, protocolPath, name) }

	message := parseObject(t, string(data))
	switch message["type"] {
	case "state":
		lobby, _ := message["lobby"].(map[string]any)
		status, _ := lobby["status"].(string)
		protocoltest.SameKeys(t, example("s_state_"+status), data)
	case "error":
		// The example of the message has no detail, so check that one apart.
		if body, ok := message["error"].(map[string]any); ok && body["detail"] != nil {
			protocoltest.SameKeys(t, example("error"), mustMarshal(t, map[string]any{"error": body}))
			delete(body, "detail")
		}
		protocoltest.SameKeys(t, example("s_error"), mustMarshal(t, message))
	case "pong":
		protocoltest.SameKeys(t, example("s_pong"), data)
	case "arranging":
		protocoltest.SameKeys(t, example("s_arranging"), data)
	default:
		t.Errorf("the protocol has no message like %s", data)
	}
}

func mustMarshal(t *testing.T, v any) []byte {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return data
}
