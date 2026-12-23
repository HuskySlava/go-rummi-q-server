package transport

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"go-rummi-q-server/internal/players"
	"go-rummi-q-server/internal/store"
)

func TestServerLimits(t *testing.T) {
	srv := newServer(http.NotFoundHandler(), slog.New(slog.DiscardHandler))
	if srv.ReadHeaderTimeout != 5*time.Second || srv.ReadTimeout != 15*time.Second || srv.IdleTimeout != 60*time.Second {
		t.Errorf("timeouts: header %v, read %v, idle %v", srv.ReadHeaderTimeout, srv.ReadTimeout, srv.IdleTimeout)
	}
	if srv.WriteTimeout != 30*time.Second {
		t.Errorf("write timeout = %v, want 30s", srv.WriteTimeout)
	}
	if srv.MaxHeaderBytes != 16384 {
		t.Errorf("max header bytes = %d, want 16384", srv.MaxHeaderBytes)
	}
	if srv.ErrorLog == nil {
		t.Error("the server logs to the default logger")
	}
}

// TestWriteTimeoutSparesSockets has a write timeout that is over at once. It ends
// every HTTP answer, but no WebSocket.
func TestWriteTimeoutSparesSockets(t *testing.T) {
	manager, clock := newTimedLobbies()
	deps := testDeps(manager)
	lobby, err := manager.Create("p_host", 60, true, true)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(nil)
	server.Config = newServer(NewRouter(deps), deps.Logger)
	server.Config.WriteTimeout = 1
	server.Start()
	t.Cleanup(server.Close)

	if resp, err := http.Get(server.URL + "/api/health"); err == nil {
		_ = resp.Body.Close()
		t.Error("the write timeout does nothing")
	}
	s := &wsServer{t: t, url: server.URL, players: deps.Players, lobby: lobby, clock: clock}
	s.join("Ada")[0].wantQuiet()
}

// serving is a running Serve with one lobby.
type serving struct {
	*wsServer
	addr string
	// stop begins the shutdown and returns the result of Serve.
	stop func() error
}

func startServe(t *testing.T, grace time.Duration, configure ...func(*Deps)) *serving {
	t.Helper()
	manager, clock := newTimedLobbies()
	deps := testDeps(manager)
	for _, f := range configure {
		f(&deps)
	}
	lobby, err := manager.Create("p_host", 60, true, true)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	result := make(chan error, 1)
	go func() { result <- Serve(ctx, ln, grace, deps) }()
	addr := ln.Addr().String()
	return &serving{
		wsServer: &wsServer{t: t, url: "http://" + addr, players: deps.Players, lobby: lobby, clock: clock},
		addr:     addr,
		stop: func() error {
			t.Helper()
			cancel()
			select {
			case err := <-result:
				return err
			case <-time.After(readTimeout):
				t.Fatal("Serve is still running")
				return nil
			}
		},
	}
}

func (s *serving) wantNoListener() {
	s.t.Helper()
	if conn, err := net.Dial("tcp", s.addr); err == nil {
		_ = conn.Close()
		s.t.Error("the server still accepts connections")
	}
}

func TestShutdownClosesSockets(t *testing.T) {
	logger, logs := newTestLogger()
	s := startServe(t, time.Minute, func(d *Deps) { d.Logger = logger })
	clients := s.join("Ada", "Linus")
	clients = append(clients, s.open()) // one that has not said hello

	if err := s.stop(); err != nil {
		t.Errorf("Serve = %v, want nil", err)
	}
	for i, c := range clients {
		// The states about the others that go may come first.
		_, err := c.read()
		for err == nil {
			_, err = c.read()
		}
		if !websocket.IsCloseError(err, websocket.CloseGoingAway) {
			t.Errorf("client %d: closed with %v, want code 1001", i, err)
		}
	}
	s.wantNoListener()
	if strings.Contains(logs.String(), "too long") {
		t.Errorf("the shutdown waited in vain:\n%s", logs)
	}
}

// stuckStore answers no token until release is closed.
type stuckStore struct {
	store.Store
	entered, release chan struct{}
}

func (s stuckStore) PlayerByToken(context.Context, string) (store.Player, error) {
	s.entered <- struct{}{}
	<-s.release
	return store.Player{}, store.ErrNotFound
}

func TestShutdownDoesNotWaitForever(t *testing.T) {
	logger, logs := newTestLogger()
	stuck := stuckStore{store.NewMemory(), make(chan struct{}), make(chan struct{})}
	defer close(stuck.release)
	s := startServe(t, time.Millisecond, func(d *Deps) {
		d.Logger = logger
		d.Players = players.NewService(stuck)
	})
	c := s.hello("tok_" + strings.Repeat("0", 32))
	<-stuck.entered

	if err := s.stop(); err != nil {
		t.Errorf("Serve = %v, want nil", err)
	}
	_ = c.wantClosed()
	s.wantNoListener()
	if !strings.Contains(logs.String(), "too long") {
		t.Errorf("the log does not say that something was cut off:\n%s", logs)
	}
}

func TestServeFails(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_ = ln.Close()
	if err := Serve(t.Context(), ln, time.Minute, testDeps(newTestLobbies())); err == nil {
		t.Error("no error for a closed listener")
	}
}

func TestNoSocketsAfterTheShutdownBegan(t *testing.T) {
	s, handler := newTrackedServer(t)
	handler.sockets.closeAll()
	_, resp, err := dial(s.url, s.lobby.Code(), nil)
	if err == nil {
		t.Fatal("the upgrade succeeded")
	}
	checkRefusedUpgrade(t, resp, http.StatusInternalServerError, codeInternal)
}

func TestShutdownDuringAnUpgrade(t *testing.T) {
	sockets := newSockets()
	slot, err := sockets.register("192.0.2.1")
	if err != nil {
		t.Fatal(err)
	}
	sockets.closeAll() // finds no connection yet
	if _, err := sockets.register("192.0.2.1"); !errors.Is(err, errShuttingDown) {
		t.Errorf("register = %v, want errShuttingDown", err)
	}

	socket, client := socketPair(t)
	c := newWSConn(socket, sendBuffer, slog.New(slog.DiscardHandler))
	go c.writeLoop()
	sockets.attach(slot, c)
	(&wsClient{t: t, socket: client}).wantCloseCode(websocket.CloseGoingAway)
	c.wait()
	sockets.unregister(slot)
	if err := sockets.wait(t.Context()); err != nil {
		t.Errorf("wait = %v, want nil", err)
	}
}
