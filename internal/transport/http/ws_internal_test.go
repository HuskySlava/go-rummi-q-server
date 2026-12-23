package transport

import (
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"go-rummi-q-server/internal/clock/clocktest"
	"go-rummi-q-server/internal/domain/lobbies"
	"go-rummi-q-server/internal/protocoltest"
)

func TestDecodeProtocolExamples(t *testing.T) {
	ready, seat := true, 2
	table := [][]string{{"r07a", "r08a", "r09b"}, {"b11a", "k11a", "j1"}}
	arranged := [][]string{{"r07a", "r08a", "r09b", "r10a"}, {"b11a", "k11a", "j1"}}
	for name, want := range map[string]clientMessage{
		"c_hello":      {Type: "hello", Token: "tok_4f9c1f0e2d7a4c6b8a3e5d1c9b7f2a60"},
		"c_ready":      {Type: "ready", Ready: &ready},
		"c_add_bot":    {Type: "add_bot"},
		"c_remove_bot": {Type: "remove_bot", Seat: &seat},
		"c_start":      {Type: "start"},
		"c_play":       {Type: "play", Table: &table},
		"c_draw":       {Type: "draw"},
		"c_arrange":    {Type: "arrange", Table: &arranged},
		"c_rematch":    {Type: "rematch"},
		"c_leave":      {Type: "leave"},
		"c_ping":       {Type: "ping"},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := decodeClientMessage(protocoltest.Example(t, protocolPath, name))
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("got %+v, want %+v", got, want)
			}
		})
	}
}

// socketPair returns both ends of a real WebSocket.
func socketPair(t *testing.T) (server, client *websocket.Conn) {
	t.Helper()
	upgraded := make(chan *websocket.Conn, 1)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var upgrader websocket.Upgrader
		socket, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade: %v", err)
		}
		upgraded <- socket
	}))
	t.Cleanup(s.Close)
	client, _, err := dial(s.URL, "any", nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	server = <-upgraded
	t.Cleanup(func() {
		_ = client.Close()
		_ = server.Close()
	})
	return server, client
}

func isDone(c *wsConn) bool {
	select {
	case <-c.done:
		return true
	default:
		return false
	}
}

func TestSlowClientIsDisconnected(t *testing.T) {
	lobby, err := newTestLobbies().Create("p_1", 0, true, true)
	if err != nil {
		t.Fatal(err)
	}
	r := &room{lobby: lobby, conns: make(map[int]*wsConn)}

	// Nothing takes messages from the slow connection's buffer.
	socket, slowClient := socketPair(t)
	slow := newWSConn(socket, 1, slog.New(slog.DiscardHandler))
	r.conns[0] = slow

	socket, fastClient := socketPair(t)
	fast := newWSConn(socket, sendBuffer, slog.New(slog.DiscardHandler))
	go fast.writeLoop()
	defer fast.wait()
	r.conns[1] = fast

	r.broadcast()
	if isDone(slow) {
		t.Fatal("disconnected before the buffer was full")
	}
	r.broadcast() // must not block

	if !isDone(slow) {
		t.Error("the slow client is still connected")
	}
	slowEnd := &wsClient{t: t, socket: slowClient}
	_ = slowEnd.wantClosed()

	fastEnd := &wsClient{t: t, socket: fastClient}
	for range 2 {
		if got := fastEnd.state().You.Seat; got != 1 {
			t.Errorf("state for seat %d, want 1", got)
		}
	}
}

func TestStaleConnectionCannotAct(t *testing.T) {
	lobby, err := newTestLobbies().Create("p_1", 0, true, true)
	if err != nil {
		t.Fatal(err)
	}
	h := newHub(clocktest.New(testStart), slog.New(slog.DiscardHandler))
	player := lobbies.Player{ID: "p_1", Name: "Ada"}
	join := func() (*room, int, *wsConn) {
		t.Helper()
		socket, _ := socketPair(t)
		c := newWSConn(socket, sendBuffer, slog.New(slog.DiscardHandler))
		r, seat, err := h.join(lobby, player, c)
		if err != nil {
			t.Fatalf("join: %v", err)
		}
		return r, seat, c
	}
	_, _, old := join()
	r, seat, current := join()

	version := lobby.View(seat).Version
	if err := r.act(seat, old, func() error { t.Error("the change ran"); return nil }); !errors.Is(err, errStale) {
		t.Errorf("act: error = %v, want errStale", err)
	}
	if err := r.arrange(seat, old, nil); !errors.Is(err, errStale) {
		t.Errorf("arrange: error = %v, want errStale", err)
	}
	if err := r.leave(seat, old); !errors.Is(err, errStale) {
		t.Errorf("leave: error = %v, want errStale", err)
	}
	h.disconnect(r, seat, old)
	if view := lobby.View(seat); view.Version != version || !view.Seats[0].Connected {
		t.Errorf("a stale connection changed the lobby: %+v", view)
	}
	if len(h.rooms) != 1 {
		t.Errorf("%d rooms, want 1: a connection is left", len(h.rooms))
	}

	h.disconnect(r, seat, current)
	if lobby.View(seat).Seats[0].Connected {
		t.Error("still connected")
	}
	if len(h.rooms) != 0 {
		t.Errorf("%d rooms, want 0", len(h.rooms))
	}
}

// newTrackedServer is newWSServer with access to the handler.
func newTrackedServer(t *testing.T) (*wsServer, *wsHandler) {
	t.Helper()
	manager, clock := newTimedLobbies()
	deps := testDeps(manager)
	deps.Now = quickClock()
	lobby, err := manager.Create("p_host", 60, true, true)
	if err != nil {
		t.Fatal(err)
	}

	handler := newWSHandler(deps, nil, newWarner(deps.Logger, deps.Now))
	manager.SetNotify(handler.hub.changed)
	manager.SetNotifyArranging(handler.hub.arranged)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/lobbies/{code}", lobbyInfo(manager))
	mux.Handle("GET /api/lobbies/{code}/ws", handler)
	tracked, wait := trackHandlers(t, mux)
	server := httptest.NewServer(tracked)
	t.Cleanup(server.Close)
	return &wsServer{t: t, url: server.URL, players: deps.Players, lobby: lobby, clock: clock, wait: wait}, handler
}

func TestHubForgetsRooms(t *testing.T) {
	s, handler := newTrackedServer(t)
	token := s.token("Ada")
	replaced := s.hello(token)
	replaced.state()
	ada := s.hello(token)
	ada.state()
	clients := []*wsClient{ada}
	for _, name := range []string{"Linus", "Grace", "Alan"} {
		clients = append(clients, s.hello(s.token(name)))
		readStates(clients)
	}
	s.hello(s.token("Late")).wantError("lobby_full", "")
	clients[3].sendText(`{"type": "leave"}`)
	readStates(clients[:3])
	for _, c := range clients {
		_ = c.socket.Close()
	}

	s.wait()
	if len(handler.hub.rooms) != 0 {
		t.Errorf("%d rooms, want 0", len(handler.hub.rooms))
	}
	if len(handler.sockets.open) != 0 {
		t.Errorf("%d open sockets, want 0", len(handler.sockets.open))
	}
}

func TestIdleLobbyLeavesNothingBehind(t *testing.T) {
	s, handler := newTrackedServer(t)
	clients, _ := s.start("Ada", "Linus")
	for _, c := range clients {
		_ = c.socket.Close()
	}
	s.wait()

	status := func() int {
		t.Helper()
		resp, err := http.Get(s.url + "/api/lobbies/" + s.lobby.Code())
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	s.clock.Advance(10*time.Minute - 1)
	if got := status(); got != http.StatusOK {
		t.Errorf("status = %d before the 10 minutes are over, want 200", got)
	}
	s.clock.Advance(1)
	if got := status(); got != http.StatusNotFound {
		t.Errorf("status = %d after 10 minutes, want 404", got)
	}
	if got := s.clock.Pending(); got != 0 {
		t.Errorf("%d timers left, want 0", got)
	}
	if len(handler.hub.rooms) != 0 {
		t.Errorf("%d rooms, want 0", len(handler.hub.rooms))
	}
}

func TestClosedLobbyClosesItsConnections(t *testing.T) {
	manager := newTestLobbies()
	lobby, err := manager.Create("p_1", 0, true, true)
	if err != nil {
		t.Fatal(err)
	}
	h := newHub(clocktest.New(testStart), slog.New(slog.DiscardHandler))
	h.changed(lobby) // without a room there is nothing to do
	if len(h.rooms) != 0 {
		t.Errorf("%d rooms, want 0", len(h.rooms))
	}

	socket, client := socketPair(t)
	c := newWSConn(socket, sendBuffer, slog.New(slog.DiscardHandler))
	go c.writeLoop()
	r, seat, err := h.join(lobby, lobbies.Player{ID: "p_1", Name: "Ada"}, c)
	if err != nil {
		t.Fatalf("join: %v", err)
	}
	end := &wsClient{t: t, socket: client}
	end.state()

	manager.Remove(lobby.Code())
	h.changed(lobby)
	end.wantCloseCode(websocket.CloseNormalClosure)
	c.wait()
	if len(r.conns) != 0 {
		t.Errorf("%d connections left in the room, want 0", len(r.conns))
	}
	h.disconnect(r, seat, c)
	if len(h.rooms) != 0 {
		t.Errorf("%d rooms, want 0", len(h.rooms))
	}
}
