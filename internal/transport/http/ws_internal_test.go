package transport

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"go-rummi-q-server/internal/domain/lobbies"
	"go-rummi-q-server/internal/players"
	"go-rummi-q-server/internal/protocoltest"
	"go-rummi-q-server/internal/store"
)

func TestDecodeProtocolExamples(t *testing.T) {
	ready, seat := true, 2
	table := [][]string{{"r07a", "r08a", "r09b"}, {"b11a", "k11a", "j1"}}
	for name, want := range map[string]clientMessage{
		"c_hello":      {Type: "hello", Token: "tok_4f9c1f0e2d7a4c6b8a3e5d1c9b7f2a60"},
		"c_ready":      {Type: "ready", Ready: &ready},
		"c_add_bot":    {Type: "add_bot"},
		"c_remove_bot": {Type: "remove_bot", Seat: &seat},
		"c_start":      {Type: "start"},
		"c_play":       {Type: "play", Table: &table},
		"c_draw":       {Type: "draw"},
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
	lobby, err := newTestLobbies().Create(0)
	if err != nil {
		t.Fatal(err)
	}
	r := &room{lobby: lobby, conns: make(map[int]*wsConn)}

	// Nothing takes messages from the slow connection's buffer.
	socket, slowClient := socketPair(t)
	slow := newWSConn(socket, 1)
	r.conns[0] = slow

	socket, fastClient := socketPair(t)
	fast := newWSConn(socket, sendBuffer)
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
	lobby, err := newTestLobbies().Create(0)
	if err != nil {
		t.Fatal(err)
	}
	h := newHub()
	player := lobbies.Player{ID: "p_1", Name: "Ada"}
	join := func() (*room, int, *wsConn) {
		t.Helper()
		socket, _ := socketPair(t)
		c := newWSConn(socket, sendBuffer)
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

func TestHubForgetsRooms(t *testing.T) {
	deps := Deps{Players: players.NewService(store.NewMemory()), Lobbies: newTestLobbies()}
	lobby, err := deps.Lobbies.Create(60)
	if err != nil {
		t.Fatal(err)
	}

	// The handler tells when it has returned, so the test needs no waiting time.
	handler := newWSHandler(deps)
	var running sync.WaitGroup
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/lobbies/{code}/ws", func(w http.ResponseWriter, r *http.Request) {
		running.Add(1)
		defer running.Done()
		handler.ServeHTTP(w, r)
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	s := &wsServer{t: t, url: server.URL, players: deps.Players, lobby: lobby}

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
	if len(handler.hub.rooms) != 0 {
		t.Errorf("%d rooms, want 0", len(handler.hub.rooms))
	}
}
