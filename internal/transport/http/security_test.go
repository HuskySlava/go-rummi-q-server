package transport

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"go-rummi-q-server/internal/clock/clocktest"
	"go-rummi-q-server/internal/domain/game"
	"go-rummi-q-server/internal/domain/lobbies"
	"go-rummi-q-server/internal/gametest"
	"go-rummi-q-server/internal/players"
	"go-rummi-q-server/internal/store"
)

// The security tests attack a server that is set up like the real one, over real
// connections. This file has what they share.

const (
	anySeed = 1

	jsonDraw  = `{"type": "draw"}`
	jsonReady = `{"type": "ready", "ready": true}`
	jsonStart = `{"type": "start"}`
)

// securityEnv is a server with all its limits, and everything it has said. When
// the test ends, it checks that no token got out and that nothing panicked.
type securityEnv struct {
	t         *testing.T
	server    *httptest.Server
	router    *Router
	clock     *clocktest.Fake // of everything
	lobbies   *lobbies.Manager
	logs      *lockedBuffer
	code      string // of the lobby, once there is one
	addresses int
	tokens    []string
	said      []func() string // every response and socket
}

// securityRandom is the random source of the lobbies for the seed.
func securityRandom(seed uint64) io.Reader {
	var key [32]byte
	binary.LittleEndian.PutUint64(key[:], seed)
	return rand.NewChaCha8(key)
}

func newSecurityEnv(t *testing.T, seed uint64) *securityEnv {
	t.Helper()
	logger, logs := newTestLogger()
	c := clocktest.New(testStart)
	st := store.NewMemory()
	manager := lobbies.NewManager(c, securityRandom(seed), lobbies.ThinkTime{}, 0, st, logger)
	router := NewRouter(Deps{
		Players:     players.NewService(st),
		Lobbies:     manager,
		Leaderboard: st,
		Logger:      logger,
		Now:         c.Now,
		Clock:       c,
		TrustProxy:  true, // so that every client can have its own address
	})
	handler, wait := trackHandlers(t, router)
	server := httptest.NewUnstartedServer(nil)
	server.Config = newServer(handler, logger)
	server.Start()

	e := &securityEnv{t: t, server: server, router: router, clock: c, lobbies: manager, logs: logs}
	t.Cleanup(func() { // after the sockets are closed
		server.Close()
		wait()
		said := []string{logs.String()}
		for _, f := range e.said {
			said = append(said, f())
		}
		if n := countLeaks(e.tokens, said); n != 0 {
			t.Errorf("a token or its hash got out %d times", n)
		}
		if strings.Contains(logs.String(), "Panic") {
			t.Errorf("the server panicked:\n%s", logs)
		}
	})
	return e
}

// countLeaks returns how many of the texts have a token, its secret part or its
// hash. It doesn't return the tokens, so that a failure doesn't log them.
func countLeaks(tokens, texts []string) int {
	n := 0
	for _, token := range tokens {
		for _, text := range texts {
			if strings.Contains(text, strings.TrimPrefix(token, "tok_")) ||
				strings.Contains(text, store.HashToken(token)) {
				n++
			}
		}
	}
	return n
}

// address returns an address that no other client has.
func (e *securityEnv) address() string {
	e.addresses++
	return fmt.Sprintf("10.0.%d.%d", e.addresses/256, e.addresses%256)
}

// ## HTTP ##

type securityResponse struct {
	status int
	header http.Header
	body   string
}

// request sends a request from the address. The authorization may be empty.
func (e *securityEnv) request(address, method, path, authorization, body string) securityResponse {
	e.t.Helper()
	r, err := http.NewRequestWithContext(e.t.Context(), method, e.server.URL+path, strings.NewReader(body))
	if err != nil {
		e.t.Fatal(err)
	}
	r.Header.Set("X-Forwarded-For", address)
	r.Header.Set("Content-Type", jsonType)
	if authorization != "" {
		r.Header.Set("Authorization", authorization)
	}
	resp, err := e.server.Client().Do(r)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		e.t.Fatal(err)
	}

	said := fmt.Sprint(resp.Header)
	if method != "POST" || path != "/api/players" { // the only answer with a token
		said += string(data)
	}
	e.said = append(e.said, func() string { return said })
	return securityResponse{resp.StatusCode, resp.Header, string(data)}
}

type securityPlayer struct{ id, name, token, address string }

func (e *securityEnv) player(name string) securityPlayer {
	e.t.Helper()
	p := securityPlayer{name: name, address: e.address()}
	resp := e.request(p.address, "POST", "/api/players", "", `{"name": "`+name+`"}`)
	created := parseObject(e.t, resp.body)
	p.id, _ = created["player_id"].(string)
	p.token, _ = created["token"].(string)
	if p.id == "" || p.token == "" {
		e.t.Fatalf("player not created: status %d", resp.status)
	}
	e.tokens = append(e.tokens, p.token)
	return p
}

// ## Sockets ##

// recordingConn keeps every byte that arrives.
type recordingConn struct {
	net.Conn
	bytes *lockedBuffer
}

func (c recordingConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	_, _ = c.bytes.Write(p[:n])
	return n, err
}

// securityClient is a socket. The player is empty until it has one.
type securityClient struct {
	*wsClient
	player securityPlayer
	bytes  *lockedBuffer
}

func (e *securityEnv) dial(address, code string) (*securityClient, *http.Response, error) {
	e.t.Helper()
	received := &lockedBuffer{}
	e.said = append(e.said, received.String)
	dialer := websocket.Dialer{
		NetDialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			conn, err := (&net.Dialer{}).DialContext(ctx, network, addr)
			return recordingConn{conn, received}, err
		},
	}
	url := "ws" + strings.TrimPrefix(e.server.URL, "http") + "/api/lobbies/" + code + "/ws"
	socket, resp, err := dialer.Dial(url, http.Header{"X-Forwarded-For": {address}})
	if err != nil {
		return nil, resp, err
	}
	c := &securityClient{wsClient: &wsClient{t: e.t, socket: socket}, bytes: received}
	e.t.Cleanup(func() {
		_ = socket.Close()
		for _, message := range c.received {
			checkServerMessage(e.t, message)
		}
	})
	return c, resp, nil
}

// open opens a socket to the lobby and sends nothing.
func (e *securityEnv) open() *securityClient {
	e.t.Helper()
	c, _, err := e.dial(e.address(), e.code)
	if err != nil {
		e.t.Fatalf("dial: %v", err)
	}
	return c
}

// hello says hello as the player. It reads no answer.
func (e *securityEnv) hello(p securityPlayer) *securityClient {
	e.t.Helper()
	c := e.open()
	c.player = p
	c.send(map[string]any{"type": "hello", "token": p.token})
	return c
}

// wantUnauthorized checks that the server refuses the client and closes.
func (c *securityClient) wantUnauthorized() {
	c.t.Helper()
	c.wantError(codeUnauthorized, "")
	c.wantCloseCode(websocket.ClosePolicyViolation)
}

// settle reads all that the server has sent, and returns the last state.
func (c *securityClient) settle() lobbies.State {
	c.t.Helper()
	c.sendText(`{"type": "ping"}`)
	var last []byte
	for {
		data, err := c.read()
		if err != nil {
			c.t.Fatalf("read: %v", err)
		}
		switch parseObject(c.t, string(data))["type"] {
		case "state":
			last = data
		case "pong":
			if last == nil {
				c.t.Fatal("no state to settle on")
			}
			var state lobbies.State
			if err := json.Unmarshal(last, &state); err != nil {
				c.t.Fatalf("unmarshal: %v", err)
			}
			return state
		}
	}
}

// ## Lobbies and games ##

// securityLobby is a lobby with its players in the seats 0, 1 and so on.
type securityLobby struct {
	*securityEnv
	clients []*securityClient
	states  []lobbies.State // the last one of every client
}

// anyLobby is the body that creates a lobby without a turn time.
const anyLobby = `{"turn_seconds": 0}`

// newSecurityLobby seats new players in a new lobby without a turn time.
func newSecurityLobby(t *testing.T, seed uint64, names ...string) *securityLobby {
	t.Helper()
	return newSecurityLobbyWith(t, seed, anyLobby, names...)
}

// newSecurityLobbyWith is newSecurityLobby with the body that creates the lobby.
func newSecurityLobbyWith(t *testing.T, seed uint64, body string, names ...string) *securityLobby {
	t.Helper()
	l := &securityLobby{securityEnv: newSecurityEnv(t, seed)}
	for i, name := range names {
		p := l.player(name)
		if i == 0 {
			resp := l.request(p.address, "POST", "/api/lobbies", "Bearer "+p.token, body)
			l.code, _ = parseObject(t, resp.body)["code"].(string)
			if l.code == "" {
				t.Fatalf("lobby not created: %s", resp.body)
			}
		}
		l.clients = append(l.clients, l.hello(p))
		l.read()
	}
	return l
}

// newSecurityGame starts a game of two.
func newSecurityGame(t *testing.T, seed uint64) *securityLobby {
	t.Helper()
	return newSecurityGameWith(t, seed, anyLobby)
}

// newSecurityGameWith is newSecurityGame with the body that creates the lobby.
func newSecurityGameWith(t *testing.T, seed uint64, body string) *securityLobby {
	t.Helper()
	l := newSecurityLobbyWith(t, seed, body, "Ada", "Linus")
	l.act(0, jsonReady)
	l.act(1, jsonReady)
	l.act(0, jsonStart)
	return l
}

// read reads the state of the same change from every client.
func (l *securityLobby) read() {
	l.t.Helper()
	var clients []*wsClient
	for _, c := range l.clients {
		clients = append(clients, c.wsClient)
	}
	l.states = readStates(clients)
}

// act sends a message that changes the lobby. The clock moves a bit, so that no
// client sends too many messages.
func (l *securityLobby) act(seat int, message string) {
	l.t.Helper()
	l.clock.Advance(100 * time.Millisecond)
	l.clients[seat].sendText(message)
	l.read()
}

// move plays the table, or draws if it is nil.
func (l *securityLobby) move(seat int, table [][]string) []lobbies.State {
	l.t.Helper()
	if table == nil {
		l.act(seat, jsonDraw)
	} else {
		l.act(seat, playMessage(l.t, table))
	}
	return l.states
}

func (l *securityLobby) turn() int { return l.states[0].Game.TurnSeat }

// takeTurn makes a sensible move for the seat whose turn it is.
func (l *securityLobby) takeTurn() {
	l.t.Helper()
	turn := l.turn()
	table, _ := gametest.NextPlay(l.t, l.states[turn].You.Rack, l.states[turn].Game.Table, l.states[turn].You.Melded)
	l.move(turn, table)
}

func (l *securityLobby) playToEnd() {
	l.t.Helper()
	for range gametest.MaxMoves {
		if l.states[0].Lobby.Status == lobbies.StatusFinished {
			return
		}
		l.takeTurn()
	}
	l.t.Fatalf("no end after %d moves", gametest.MaxMoves)
}

// views returns what the lobby would show each seat.
func (l *securityLobby) views() []lobbies.State {
	l.t.Helper()
	lobby, ok := l.lobbies.Get(l.code)
	if !ok {
		l.t.Fatal("the lobby is gone")
	}
	var views []lobbies.State
	for seat := range 4 {
		views = append(views, lobby.View(seat))
	}
	return views
}

// checkRefused sends a message that must change nothing. In a game, the player
// whose turn it is can still draw, and that is all that happens.
func (l *securityLobby) checkRefused(seat int, message, code, detail string) {
	l.t.Helper()
	before := l.views()
	l.clients[seat].sendText(message)
	l.clients[seat].wantError(code, detail)
	l.checkUnchanged(before)
	if l.states[0].Lobby.Status == lobbies.StatusPlaying {
		l.checkDraw()
	}
}

func (l *securityLobby) checkUnchanged(before []lobbies.State) {
	l.t.Helper()
	for _, c := range l.clients {
		c.wantQuiet()
	}
	if !reflect.DeepEqual(l.views(), before) {
		l.t.Error("the lobby has changed")
	}
}

// checkDraw draws, and compares the new states with the old ones.
func (l *securityLobby) checkDraw() {
	l.t.Helper()
	turn, old := l.turn(), l.states
	l.move(turn, nil)
	for i, state := range l.states {
		want := old[i]
		want.Version++
		want.Seats = slices.Clone(want.Seats)
		if old := want.Seats[turn].Tiles; old != nil { // else hidden, and it stays so
			n := *old + 1 // a new int, because the clone shares the old one
			want.Seats[turn].Tiles = &n
		}
		g := *want.Game
		g.Pool--
		g.TurnSeat = 1 - turn
		g.Last = &lobbies.LastState{Seat: turn, Action: game.ActionDraw, Tiles: []string{}}
		want.Game = &g
		if i == turn {
			if n := len(want.You.Rack); len(state.You.Rack) != n+1 {
				l.t.Fatalf("%d tiles after a draw, want %d", len(state.You.Rack), n+1)
			}
			want.You.Rack = append(slices.Clone(want.You.Rack), state.You.Rack[len(state.You.Rack)-1])
		}
		if !reflect.DeepEqual(state, want) {
			l.t.Errorf("seat %d: after a draw the state is\n%+v, want\n%+v", i, state, want)
		}
	}
	checkConserved(l.t, l.states)
}

// checkConserved needs the state of every seat. All tiles must be there once.
func checkConserved(t *testing.T, states []lobbies.State) {
	t.Helper()
	all := slices.Concat(states[0].Game.Table...)
	for _, state := range states {
		all = append(all, state.You.Rack...)
	}
	if got := len(all) + states[0].Game.Pool; got != 106 {
		t.Errorf("there are %d tiles, want 106", got)
	}
	slices.Sort(all)
	if len(slices.Compact(slices.Clone(all))) != len(all) {
		t.Errorf("a tile is there twice: %v", all)
	}
}

// openSockets returns how many sockets the server knows.
func (e *securityEnv) openSockets() int {
	e.router.sockets.mu.Lock()
	defer e.router.sockets.mu.Unlock()
	return len(e.router.sockets.open)
}

// waitForSockets waits until the server has let go of all but want sockets.
func (e *securityEnv) waitForSockets(want int) {
	e.t.Helper()
	for deadline := time.Now().Add(readTimeout); e.openSockets() != want; runtime.Gosched() {
		if time.Now().After(deadline) {
			e.t.Fatalf("%d open sockets, want %d", e.openSockets(), want)
		}
	}
}

// ## Tiles ##

func playMessage(t *testing.T, table [][]string) string {
	t.Helper()
	return string(mustMarshal(t, map[string]any{"type": "play", "table": table}))
}

func arrangeMessage(t *testing.T, table [][]string) string {
	t.Helper()
	return string(mustMarshal(t, map[string]any{"type": "arrange", "table": table}))
}

func validMeld(ids []string) bool {
	var m game.Meld
	for _, id := range ids {
		tile, err := game.ParseTile(id)
		if err != nil {
			return false
		}
		m = append(m, tile)
	}
	return m.Valid()
}

// extend adds the first tile that fits at the end of a meld, and returns the new
// table, the tile and the index of the meld.
func extend(table [][]string, tiles []string) (extended [][]string, tile string, meld int, ok bool) {
	for _, tile := range tiles {
		for i, m := range table {
			if longer := append(slices.Clone(m), tile); validMeld(longer) {
				extended := slices.Clone(table)
				extended[i] = longer
				return extended, tile, i, true
			}
		}
	}
	return nil, "", 0, false
}

// without returns the tiles that are in none of the melds.
func without(tiles []string, melds [][]string) []string {
	used := slices.Concat(melds...)
	return slices.DeleteFunc(slices.Clone(tiles), func(id string) bool { return slices.Contains(used, id) })
}
