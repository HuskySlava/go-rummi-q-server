package transport

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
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
)

// ## Before the upgrade ##

func TestWSUnknownLobby(t *testing.T) {
	s := newWSServer(t)
	_, resp, err := dial(s.url, "AAAAAA", nil)
	if err == nil {
		t.Fatal("the upgrade succeeded")
	}
	checkRefusedUpgrade(t, resp, http.StatusNotFound, codeNotFound)
}

func TestWSLowerCaseCode(t *testing.T) {
	s := newWSServer(t)
	socket, _, err := dial(s.url, strings.ToLower(s.lobby.Code()), nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	_ = socket.Close()
}

func TestWSOrigin(t *testing.T) {
	s := newWSServer(t, func(d *Deps) {
		d.AllowedOrigins = []string{"http://localhost:4200", "https://play.test"}
	})
	tests := []struct {
		name   string
		header http.Header
		ok     bool
	}{
		{"missing", nil, true},
		{"first of the list", http.Header{"Origin": {"http://localhost:4200"}}, true},
		{"other case", http.Header{"Origin": {"https://PLAY.test"}}, true},
		{"not in the list", http.Header{"Origin": {"https://other.test"}}, false},
		{"longer", http.Header{"Origin": {"https://play.test.other.test"}}, false},
		{"other scheme", http.Header{"Origin": {"http://play.test"}}, false},
		{"the server itself", http.Header{"Origin": {s.url}}, true},
		{"other port of the server", http.Header{"Origin": {"http://127.0.0.1:1"}}, false},
		{"empty", http.Header{"Origin": {""}}, false},
		{"null", http.Header{"Origin": {"null"}}, false},
		{"look-alike", http.Header{"Origin": {"https://play-test"}}, false},
		{"name before it", http.Header{"Origin": {"https://evil-play.test"}}, false},
		{"other port of the list", http.Header{"Origin": {"https://play.test:8443"}}, false},
		{"other scheme of the server", http.Header{"Origin": {strings.Replace(s.url, "http:", "https:", 1)}}, false},
		{"longer than the server", http.Header{"Origin": {s.url + ".other.test"}}, false},
		{"path after the server", http.Header{"Origin": {s.url + "/"}}, false},
		{"two headers", http.Header{"Origin": {"https://play.test", "https://other.test"}}, false},
		{"two good headers", http.Header{"Origin": {"https://play.test", "https://play.test"}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			socket, resp, err := dial(s.url, s.lobby.Code(), tt.header)
			if err == nil {
				_ = socket.Close()
			}
			if (err == nil) != tt.ok {
				t.Fatalf("dial error = %v, want success: %v", err, tt.ok)
			}
			if !tt.ok {
				checkRefusedUpgrade(t, resp, http.StatusBadRequest, codeBadRequest)
			}
		})
	}
}

// TestWSSameHostBehindTLS has pages on the host of the server, which is not in the
// list. Their scheme must be the one that the browser used.
func TestWSSameHostBehindTLS(t *testing.T) {
	for _, tt := range []struct {
		name         string
		trustProxy   bool
		forwarded    string // empty for no header
		http, secure bool   // which page is allowed
	}{
		{"trusted, TLS", true, "https", false, true},
		{"trusted, no TLS", true, "http", true, false},
		{"trusted, no header", true, "", true, false},
		{"not trusted", false, "https", true, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newWSServer(t, func(d *Deps) { d.TrustProxy = tt.trustProxy })
			for origin, ok := range map[string]bool{
				s.url: tt.http,
				strings.Replace(s.url, "http:", "https:", 1): tt.secure,
			} {
				header := http.Header{"Origin": {origin}}
				if tt.forwarded != "" {
					header.Set("X-Forwarded-Proto", tt.forwarded)
				}
				socket, resp, err := dial(s.url, s.lobby.Code(), header)
				if err == nil {
					_ = socket.Close()
				}
				if (err == nil) != ok {
					t.Errorf("%s: dial error = %v, want success: %v", origin, err, ok)
				} else if !ok {
					checkRefusedUpgrade(t, resp, http.StatusBadRequest, codeBadRequest)
				}
			}
		})
	}
}

func TestWSPlainRequest(t *testing.T) {
	s := newWSServer(t)
	resp, err := http.Get(s.url + "/api/lobbies/" + s.lobby.Code() + "/ws")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	checkRefusedUpgrade(t, resp, http.StatusBadRequest, codeBadRequest)
}

func checkRefusedUpgrade(t *testing.T, resp *http.Response, status int, code string) {
	t.Helper()
	if resp == nil {
		t.Fatal("no HTTP response")
	}
	if resp.StatusCode != status {
		t.Errorf("status = %d, want %d", resp.StatusCode, status)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	inner, _ := parseObject(t, string(body))["error"].(map[string]any)
	if inner["code"] != code {
		t.Errorf("body = %s, want code %q", body, code)
	}
}

// ## Hello ##

func TestWSNoHelloInTime(t *testing.T) {
	clock := clocktest.New(testStart)
	s := newWSServer(t, func(d *Deps) { d.Clock = clock })
	c := s.open()
	ctx, cancel := context.WithTimeout(t.Context(), readTimeout)
	defer cancel()
	if err := clock.WaitPending(ctx, 1); err != nil {
		t.Fatal(err)
	}
	clock.Advance(5*time.Second - 1)
	if clock.Pending() != 1 {
		t.Error("the timeout is less than 5 seconds")
	}
	clock.Advance(1)
	c.wantError(codeUnauthorized, "")
	c.wantCloseCode(websocket.ClosePolicyViolation)
}

func TestWSHelloStopsItsTimeout(t *testing.T) {
	clock := clocktest.New(testStart)
	s := newWSServer(t, func(d *Deps) { d.Clock = clock })
	c := s.join("Ada")[0]
	if got := clock.Pending(); got != 0 {
		t.Errorf("%d timers left after the hello, want 0", got)
	}
	clock.Advance(time.Minute)
	c.wantQuiet()
}

func TestWSBadHello(t *testing.T) {
	s := newWSServer(t)
	unknown := "tok_" + strings.Repeat("0", 32)
	for name, message := range map[string]string{
		"unknown token":   `{"type": "hello", "token": "` + unknown + `"}`,
		"malformed token": `{"type": "hello", "token": "nonsense"}`,
		"no token":        `{"type": "hello"}`,
		"other type":      `{"type": "ping"}`,
		"malformed JSON":  `{"type": `,
	} {
		t.Run(name, func(t *testing.T) {
			c := s.open()
			c.sendText(message)
			c.wantError(codeUnauthorized, "")
			c.wantCloseCode(websocket.ClosePolicyViolation)
		})
	}
	if got := s.lobby.Info().SeatsTaken; got != 0 {
		t.Errorf("%d seats taken, want 0", got)
	}
}

func TestWSStoreFails(t *testing.T) {
	s := newWSServer(t, func(d *Deps) { d.Players = players.NewService(failingStore{}) })
	c := s.hello("tok_" + strings.Repeat("0", 32))
	c.wantError(codeInternal, "")
	c.wantCloseCode(websocket.CloseInternalServerErr)
	if bytes.Contains(c.received[0], []byte("secret-host")) {
		t.Errorf("the message exposes the cause: %s", c.received[0])
	}
}

func TestWSRefusedJoin(t *testing.T) {
	t.Run("full", func(t *testing.T) {
		s := newWSServer(t)
		clients := s.join("Ada", "Linus", "Grace", "Alan")
		late := s.hello(s.token("Late"))
		late.wantError("lobby_full", "")
		late.wantCloseCode(websocket.ClosePolicyViolation)
		for _, c := range clients {
			c.wantQuiet()
		}
	})
	t.Run("playing", func(t *testing.T) {
		s := newWSServer(t)
		clients, _ := s.start("Ada", "Linus")
		late := s.hello(s.token("Late"))
		late.wantError("game_in_progress", "")
		late.wantCloseCode(websocket.ClosePolicyViolation)
		for _, c := range clients {
			c.wantQuiet()
		}
	})
}

// ## Seats ##

func TestWSJoin(t *testing.T) {
	s := newWSServer(t)
	a := s.hello(s.token("Ada"))
	if got := a.state(); got.You.Seat != 0 || got.Lobby.HostSeat != 0 || len(got.Seats) != 1 {
		t.Errorf("first state = %+v", got)
	}
	b := s.hello(s.token("Linus"))
	for i, state := range readStates([]*wsClient{a, b}) {
		if state.You.Seat != i {
			t.Errorf("client %d has seat %d", i, state.You.Seat)
		}
		if len(state.Seats) != 2 || state.Seats[0].Name != "Ada" || state.Seats[1].Name != "Linus" ||
			!state.Seats[0].Connected || !state.Seats[1].Connected {
			t.Errorf("client %d sees the seats %+v", i, state.Seats)
		}
	}
}

func TestWSReconnect(t *testing.T) {
	s := newWSServer(t)
	a := s.hello(s.token("Ada"))
	a.state()
	token := s.token("Linus")
	b := s.hello(token)
	clients := []*wsClient{a, b}
	readStates(clients)

	reconnect := func() lobbies.State {
		t.Helper()
		_ = clients[1].socket.Close()
		if state := a.state(); state.Seats[1].Connected || !state.Seats[0].Connected {
			t.Errorf("after a disconnect: seats = %+v", state.Seats)
		}
		clients[1] = s.hello(token)
		states := readStates(clients)
		if !states[0].Seats[1].Connected || states[1].You.Seat != 1 || len(states[1].Seats) != 2 {
			t.Errorf("after a reconnect: %+v", states[1])
		}
		return states[1]
	}

	reconnect()
	for _, c := range clients {
		c.sendText(`{"type": "ready", "ready": true}`)
		readStates(clients)
	}
	a.sendText(`{"type": "start"}`)
	rack := readStates(clients)[1].You.Rack
	if got := reconnect().You.Rack; len(got) != 14 || !slices.Equal(got, rack) {
		t.Errorf("rack = %v after a reconnect, want %v", got, rack)
	}
}

func TestWSHints(t *testing.T) {
	for _, hints := range []bool{true, false} {
		t.Run(fmt.Sprint(hints), func(t *testing.T) {
			var manager *lobbies.Manager
			s := newWSServer(t, func(d *Deps) { manager = d.Lobbies })
			lobby, err := manager.Create("p_host", 60, hints, true)
			if err != nil {
				t.Fatal(err)
			}
			s.lobby = lobby
			check := func(states []lobbies.State) {
				t.Helper()
				for i, state := range states {
					if state.Lobby.Hints != hints {
						t.Errorf("client %d: hints = %v, want %v", i, state.Lobby.Hints, hints)
					}
				}
			}

			token := s.token("Linus")
			clients := s.join("Ada")
			clients = append(clients, s.hello(token))
			check(readStates(clients))
			for _, c := range clients {
				c.sendText(`{"type": "ready", "ready": true}`)
				check(readStates(clients))
			}
			clients[0].sendText(`{"type": "start"}`)
			check(readStates(clients))

			_ = clients[1].socket.Close()
			check([]lobbies.State{clients[0].state()})
			clients[1] = s.hello(token)
			check(readStates(clients))
		})
	}
}

func TestWSTileCounts(t *testing.T) {
	for _, tileCounts := range []bool{true, false} {
		t.Run(fmt.Sprint(tileCounts), func(t *testing.T) {
			var manager *lobbies.Manager
			s := newWSServer(t, func(d *Deps) { manager = d.Lobbies })
			lobby, err := manager.Create("p_host", 60, true, tileCounts)
			if err != nil {
				t.Fatal(err)
			}
			s.lobby = lobby
			// Nobody moves, so everyone has as many tiles as the receiver.
			check := func(states []lobbies.State, status lobbies.Status) {
				t.Helper()
				for _, state := range states {
					if state.Lobby.Status != status || state.Lobby.TileCounts != tileCounts {
						t.Errorf("lobby = %+v, want %s, tile counts %v", state.Lobby, status, tileCounts)
					}
					for _, seat := range state.Seats {
						hidden := !tileCounts && status == lobbies.StatusPlaying && seat.Seat != state.You.Seat
						if (seat.Tiles == nil) != hidden {
							t.Errorf("%s: seat %d sees the count of seat %d: %v, want %v",
								status, state.You.Seat, seat.Seat, seat.Tiles != nil, !hidden)
						}
						if seat.Tiles != nil && *seat.Tiles != len(state.You.Rack) {
							t.Errorf("%s: seat %d has %d tiles, want %d", status, seat.Seat, *seat.Tiles, len(state.You.Rack))
						}
					}
				}
			}

			token := s.token("Linus")
			clients := s.join("Ada")
			clients = append(clients, s.hello(token))
			check(readStates(clients), lobbies.StatusWaiting)
			for _, c := range clients {
				c.sendText(`{"type": "ready", "ready": true}`)
				check(readStates(clients), lobbies.StatusWaiting)
			}
			clients[0].sendText(`{"type": "start"}`)
			check(readStates(clients), lobbies.StatusPlaying)

			_ = clients[1].socket.Close()
			check([]lobbies.State{clients[0].state()}, lobbies.StatusPlaying)
			clients[1] = s.hello(token)
			check(readStates(clients), lobbies.StatusPlaying)
		})
	}
}

func TestWSReplacement(t *testing.T) {
	s := newWSServer(t)
	a := s.hello(s.token("Ada"))
	a.state()
	token := s.token("Linus")
	old := s.hello(token)
	readStates([]*wsClient{a, old})

	clients := []*wsClient{a, s.hello(token)}
	states := readStates(clients)
	if !states[0].Seats[1].Connected || states[1].You.Seat != 1 {
		t.Errorf("states after a replacement: %+v", states)
	}
	old.wantCloseCode(websocket.CloseNormalClosure)

	clients[1].sendText(`{"type": "ready", "ready": true}`)
	for _, state := range readStates(clients) { // for a, the very next state
		if !state.Seats[1].Connected || !state.Seats[1].Ready {
			t.Errorf("seat = %+v, want connected and ready", state.Seats[1])
		}
	}
	a.wantQuiet()
}

func TestWSLeave(t *testing.T) {
	s := newWSServer(t)
	clients := s.join("Ada", "Linus")
	clients[0].sendText(`{"type": "leave"}`)
	if got := clients[1].state(); len(got.Seats) != 1 || got.Lobby.HostSeat != 1 {
		t.Errorf("after the host left: %+v", got)
	}
	clients[0].wantCloseCode(websocket.CloseNormalClosure)

	c := s.hello(s.token("Grace"))
	if got := readStates([]*wsClient{c, clients[1]})[0]; got.You.Seat != 0 || got.Seats[0].Name != "Grace" {
		t.Errorf("the new player sees %+v, want seat 0", got)
	}
}

func TestWSLeaveDuringAGame(t *testing.T) {
	s := newWSServer(t)
	clients, _ := s.start("Ada", "Linus")
	clients[1].sendText(`{"type": "leave"}`)
	if got := clients[0].state(); len(got.Seats) != 2 || got.Seats[1].Connected {
		t.Errorf("seats = %+v, want seat 1 disconnected", got.Seats)
	}
	clients[1].wantCloseCode(websocket.CloseNormalClosure)
	clients[0].wantQuiet()
}

func TestWSBots(t *testing.T) {
	s := newWSServer(t)
	clients := s.join("Ada", "Linus")
	clients[0].sendText(`{"type": "add_bot"}`)
	if got := readStates(clients)[1].Seats; len(got) != 3 || !got[2].Bot || !got[2].Connected {
		t.Errorf("seats = %+v, want a bot in seat 2", got)
	}
	clients[0].sendText(`{"type": "remove_bot", "seat": 2}`)
	if got := readStates(clients)[1].Seats; len(got) != 2 {
		t.Errorf("seats = %+v, want no bot", got)
	}
}

// ## Game ##

// playToEnd plays the game that states show and returns the last states.
func playToEnd(t *testing.T, clients []*wsClient, states []lobbies.State) []lobbies.State {
	t.Helper()
	plays := 0
	for range gametest.MaxMoves {
		turn := states[0].Game.TurnSeat
		you, version := states[turn].You, states[turn].Version
		action := game.ActionPlay
		if table, ok := gametest.NextPlay(t, you.Rack, states[turn].Game.Table, you.Melded); ok {
			clients[turn].send(map[string]any{"type": "play", "table": table})
			plays++
		} else {
			clients[turn].sendText(`{"type": "draw"}`)
			action = game.ActionDraw
			if states[turn].Game.Pool == 0 {
				action = game.ActionPass
			}
		}

		states = readStates(clients)
		for _, state := range states {
			last := state.Game.Last
			if state.Version <= version || last == nil || last.Seat != turn || last.Action != action {
				t.Fatalf("version %d, last move %+v; want over %d, seat %d, %s",
					state.Version, last, version, turn, action)
			}
			if (action == game.ActionPlay) != (len(last.Tiles) > 0) {
				t.Fatalf("a %s shows the tiles %v", action, last.Tiles)
			}
		}
		if states[0].Lobby.Status == lobbies.StatusFinished {
			if plays == 0 {
				t.Error("nobody played a tile")
			}
			return states
		}
	}
	t.Fatalf("no end after %d moves", gametest.MaxMoves)
	return nil
}

func TestWSWholeGame(t *testing.T) {
	s := newWSServer(t)
	clients, states := s.start("Ada", "Linus")
	for _, state := range states {
		if state.Lobby.Status != lobbies.StatusPlaying || len(state.You.Rack) != 14 || state.Game.TurnEndsAt == nil {
			t.Fatalf("first state of the game: %+v", state)
		}
	}
	for _, state := range playToEnd(t, clients, states) {
		if state.Result == nil || len(state.Result.Scores) != 2 {
			t.Errorf("result = %+v", state.Result)
		}
	}

	clients[1].sendText(`{"type": "rematch"}`)
	clients[1].wantError("not_host", "")
	clients[0].sendText(`{"type": "rematch"}`)
	states = readStates(clients)
	for i, state := range states {
		if state.Lobby.Status != lobbies.StatusPlaying || state.Result != nil ||
			state.You.Seat != i || len(state.You.Rack) != 14 {
			t.Errorf("state after a rematch: %+v", state)
		}
	}
	playToEnd(t, clients, states)
}

func TestWSRefusedMoves(t *testing.T) {
	s := newWSServer(t)
	clients, states := s.start("Ada", "Linus")
	turn := states[0].Game.TurnSeat
	own, foreign := states[turn].You.Rack[0], states[1-turn].You.Rack[0]
	play := func(table [][]string) map[string]any {
		return map[string]any{"type": "play", "table": table}
	}
	draw := map[string]any{"type": "draw"}

	tests := []struct {
		name         string
		seat         int
		message      any
		code, detail string
	}{
		{"tile of another player", turn, play([][]string{{foreign}}), "invalid_play", "tiles_not_owned"},
		{"unknown tile", turn, play([][]string{{"x99z"}}), "invalid_play", "tiles_not_owned"},
		{"nothing", turn, play([][]string{}), "invalid_play", "no_tile_played"},
		{"not a meld", turn, play([][]string{{own}}), "invalid_play", "meld_invalid"},
		{"same tile twice", turn, play([][]string{{own, own}}), "invalid_play", "duplicate_tile"},
		{"play out of turn", 1 - turn, play([][]string{{foreign}}), "not_your_turn", ""},
		{"draw out of turn", 1 - turn, draw, "not_your_turn", ""},
	}
	version := s.lobby.View(0).Version
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clients[tt.seat].send(tt.message)
			clients[tt.seat].wantError(tt.code, tt.detail)
			for _, c := range clients {
				c.wantQuiet()
			}
			if got := s.lobby.View(0).Version; got != version {
				t.Errorf("version went from %d to %d", version, got)
			}
		})
	}
}

func TestWSHostOnly(t *testing.T) {
	s := newWSServer(t)
	clients := s.join("Ada", "Linus")
	for _, message := range []string{
		`{"type": "add_bot"}`,
		`{"type": "remove_bot", "seat": 0}`,
		`{"type": "start"}`,
	} {
		clients[1].sendText(message)
		clients[1].wantError("not_host", "")
	}
	for _, c := range clients {
		c.wantQuiet()
	}
	// TestWSWholeGame covers rematch: it needs a finished game.
}

func TestWSStartNotReady(t *testing.T) {
	s := newWSServer(t)
	clients := s.join("Ada", "Linus")
	clients[0].sendText(`{"type": "start"}`)
	clients[0].wantError("not_ready", "")
	clients[1].wantQuiet()
}

// ## Time ##

func TestWSTurnTimeout(t *testing.T) {
	s := newWSServer(t)
	clients, states := s.start("Ada", "Linus")
	turn := states[0].Game.TurnSeat
	checkDeadline := func(states []lobbies.State, want time.Time) {
		t.Helper()
		for i, state := range states {
			if got := state.Game.TurnEndsAt; got == nil || !got.Equal(want) {
				t.Errorf("client %d: the turn ends at %v, want %v", i, got, want)
			}
		}
	}
	checkDeadline(states, testStart.Add(60*time.Second))

	s.clock.Advance(60 * time.Second)
	after := readStates(clients) // checks that nobody sees the other's drawn tile
	checkDeadline(after, testStart.Add(120*time.Second))
	for i, state := range after {
		last := state.Game.Last
		if last == nil || last.Action != game.ActionTimeout || last.Seat != turn || len(last.Tiles) != 0 {
			t.Errorf("client %d: last move = %+v, want a timeout of seat %d", i, last, turn)
		}
		if state.Game.TurnSeat != 1-turn {
			t.Errorf("client %d: the turn did not move", i)
		}
	}
	if got := len(after[turn].You.Rack); got != 15 {
		t.Errorf("%d tiles after the timeout, want 15", got)
	}
	if got := len(after[1-turn].You.Rack); got != 14 {
		t.Errorf("the other player has %d tiles, want 14", got)
	}
}

func TestWSSeatRelease(t *testing.T) {
	s := newWSServer(t)
	clients := s.join("Ada", "Linus")
	_ = clients[1].socket.Close()
	if got := clients[0].state().Seats; len(got) != 2 || got[1].Connected {
		t.Errorf("seats = %+v, want seat 1 disconnected", got)
	}
	s.clock.Advance(30*time.Second - 1)
	clients[0].wantQuiet()
	s.clock.Advance(1)
	if got := clients[0].state().Seats; len(got) != 1 || got[0].Name != "Ada" {
		t.Errorf("seats = %+v, want only Ada", got)
	}
}

func TestWSLeaverTimesOutAtOnce(t *testing.T) {
	s := newWSServer(t)
	clients, states := s.start("Ada", "Linus")
	clients[1].sendText(`{"type": "leave"}`)
	clients[0].state()
	if states[0].Game.TurnSeat == 0 {
		clients[0].sendText(`{"type": "draw"}`)
		clients[0].state()
	}
	s.clock.Advance(0)
	got := clients[0].state().Game
	if got.Last == nil || got.Last.Seat != 1 || got.Last.Action != game.ActionTimeout || got.TurnSeat != 0 {
		t.Errorf("game = %+v, last move %+v; want a timeout of seat 1", got, got.Last)
	}
}

// ## Bad input and silence ##

func TestWSBadMessages(t *testing.T) {
	s := newWSServer(t)
	clients := s.join("Ada", "Linus")
	for name, message := range map[string]string{
		"malformed JSON":     `{"type": "ping"`,
		"empty":              ``,
		"null":               `null`,
		"not an object":      `["ping"]`,
		"invalid UTF-8":      "{\"type\": \"ping\", \"x\": \"\xff\"}",
		"no type":            `{}`,
		"unknown type":       `{"type": "secret-type"}`,
		"ready without flag": `{"type": "ready"}`,
		"ready with null":    `{"type": "ready", "ready": null}`,
		"no seat":            `{"type": "remove_bot"}`,
		"no table":           `{"type": "play"}`,
		"arrange, no table":  `{"type": "arrange"}`,
		"arrange, null":      `{"type": "arrange", "table": null}`,
		"table of numbers":   `{"type": "play", "table": [[1]]}`,
		"second hello":       `{"type": "hello", "token": "secret-type"}`,
		"seat -1":            `{"type": "remove_bot", "seat": -1}`,
		"seat 99":            `{"type": "remove_bot", "seat": 99}`,
	} {
		t.Run(name, func(t *testing.T) {
			clients[0].sendText(message)
			clients[0].wantError(codeBadRequest, "")
			if last := clients[0].received[len(clients[0].received)-1]; bytes.Contains(last, []byte("secret-type")) {
				t.Errorf("the error repeats the input: %s", last)
			}
			for _, c := range clients {
				c.wantQuiet()
			}
		})
	}
}

func TestWSBinaryFrame(t *testing.T) {
	s := newWSServer(t)
	c := s.join("Ada")[0]
	message := []byte(`{"type": "ready", "ready": true}`)
	if err := c.socket.WriteMessage(websocket.BinaryMessage, message); err != nil {
		t.Fatal(err)
	}
	c.wantError(codeBadRequest, "")
	c.wantQuiet()
}

func TestWSMessageSize(t *testing.T) {
	s := newWSServer(t)
	clients := s.join("Ada", "Linus")
	padded := func(size int) string {
		const ping = `{"type": "ping"}`
		return ping + strings.Repeat(" ", size-len(ping))
	}
	clients[0].sendText(padded(16384))
	clients[0].next("pong", &struct{}{})
	clients[0].sendText(padded(16385))
	_ = clients[0].wantClosed() // the close frame may be lost, so any error will do
	if clients[1].state().Seats[0].Connected {
		t.Error("seat 0 is still connected")
	}
}

func TestWSIdle(t *testing.T) {
	s := newWSServer(t, func(d *Deps) { d.IdleTimeout = 50 * time.Millisecond })
	c := s.hello(s.token("Ada"))
	c.state()
	_ = c.wantClosed()
}

// ## Too many messages ##

func TestWSMessageLimit(t *testing.T) {
	newServer := func(t *testing.T) (*wsServer, *clocktest.Fake) {
		c := clocktest.New(testStart)
		return newWSServer(t, func(d *Deps) { d.Now = c.Now }), c
	}
	wantRefused := func(c *wsClient) {
		t.Helper()
		c.wantError(codeRateLimited, "")
		c.wantCloseCode(websocket.ClosePolicyViolation)
	}

	t.Run("message 21", func(t *testing.T) {
		s, _ := newServer(t)
		clients := s.join("Ada", "Linus") // the hello counts
		for i := range 19 {
			if i%2 == 0 {
				clients[0].sendText(`{"type": `)
				clients[0].wantError(codeBadRequest, "")
			} else {
				clients[0].wantQuiet()
			}
		}
		clients[0].sendText(`{"type": "ping"}`)
		wantRefused(clients[0])
		if clients[1].state().Seats[0].Connected {
			t.Error("seat 0 is still connected")
		}
		clients[1].wantQuiet() // a limit per socket, not per server
	})

	t.Run("refill", func(t *testing.T) {
		s, clock := newServer(t)
		c := s.join("Ada")[0]
		for range 19 {
			c.wantQuiet()
		}
		for range 50 {
			clock.Advance(50 * time.Millisecond)
			c.wantQuiet()
		}
		clock.Advance(50*time.Millisecond - 1)
		c.sendText(`{"type": "ping"}`)
		wantRefused(c)
	})

	for name, kind := range map[string]int{"ping frames": websocket.PingMessage, "pong frames": websocket.PongMessage} {
		t.Run(name, func(t *testing.T) {
			s, _ := newServer(t)
			c := s.join("Ada")[0]
			for range 20 {
				if err := c.socket.WriteControl(kind, nil, time.Now().Add(readTimeout)); err != nil {
					t.Fatalf("send: %v", err)
				}
			}
			wantRefused(c)
		})
	}
}
