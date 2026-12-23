package transport

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"go-rummi-q-server/internal/domain/game"
	"go-rummi-q-server/internal/domain/lobbies"
)

// answer is what the server does with a message.
type answer struct {
	code, detail string // of the error
	pong         bool   // a pong instead
	closed       bool   // no message, and the socket ends
}

type abusiveMessage struct {
	name             string
	data             string
	binary           bool
	waiting, playing answer // before the hello it is always unauthorized, or closed
}

func abusiveMessages(t *testing.T) []abusiveMessage {
	t.Helper()
	const limit = 16 << 10
	padded := func(size int) string {
		const ping = `{"type": "ping"}`
		return ping + strings.Repeat(" ", size-len(ping))
	}
	play := func(table string) string { return `{"type": "play", "table": ` + table + `}` }
	arrange := func(table string) string { return `{"type": "arrange", "table": ` + table + `}` }
	list := func(item string, n int) string {
		return "[" + strings.TrimSuffix(strings.Repeat(item+",", n), ",") + "]"
	}
	var allTiles []string
	for _, tile := range game.NewPool() {
		allTiles = append(allTiles, tile.ID())
	}

	bad := answer{code: codeBadRequest}
	closed := answer{closed: true}
	pong := answer{pong: true}
	noTurn := answer{code: "not_your_turn"} // there is no game yet
	started := answer{code: "game_in_progress"}
	invalid := func(detail string) answer { return answer{code: "invalid_play", detail: detail} }

	messages := []abusiveMessage{
		{name: "16 KB", data: padded(limit), waiting: pong, playing: pong},
		{name: "16 KB and 1 byte", data: padded(limit + 1), waiting: closed, playing: closed},

		{name: "8,000 levels", data: `{"type": "ping", "x": ` + strings.Repeat("[", 8000) + strings.Repeat("]", 8000) + `}`,
			waiting: pong, playing: pong}, // in an unknown field, which the protocol ignores
		{name: "8,000 levels of table", data: play(strings.Repeat("[", 8000) + strings.Repeat("]", 8000)),
			waiting: bad, playing: bad},
		{name: "15,000 open brackets", data: `{"type": "ping", "x": ` + strings.Repeat("[", 15_000), waiting: bad, playing: bad},

		{name: "10,000 melds", data: play(list(`["r01a"]`, 10_000)), waiting: closed, playing: closed},
		{name: "5,000 empty melds", data: play(list(`[]`, 5000)), waiting: noTurn, playing: invalid("no_tile_played")},
		{name: "meld of 10,000 tiles", data: play(list(`"r01a"`, 10_000)), waiting: closed, playing: closed},
		{name: "meld of 2,300 tiles", data: play("[" + list(`"r01a"`, 2300) + "]"),
			waiting: noTurn, playing: invalid("duplicate_tile")},
		{name: "meld of all tiles", data: playMessage(t, [][]string{allTiles}),
			waiting: noTurn, playing: invalid("tiles_not_owned")},
		{name: "tile id of 10,000 characters", data: play(`[["` + strings.Repeat("r", 10_000) + `"]]`),
			waiting: noTurn, playing: invalid("tiles_not_owned")},

		{name: "arrange 10,000 melds", data: arrange(list(`["r01a"]`, 10_000)), waiting: closed, playing: closed},
		{name: "arrange 5,000 empty melds", data: arrange(list(`[]`, 5000)), waiting: noTurn, playing: bad},
		{name: "arrange a meld of 2,300 tiles", data: arrange("[" + list(`"r01a"`, 2300) + "]"), waiting: noTurn, playing: bad},
		{name: "arrange all tiles", data: arrangeMessage(t, [][]string{allTiles}), waiting: noTurn, playing: bad},
		{name: "arrange null", data: arrange(`null`), waiting: bad, playing: bad},
		{name: "arrange null as meld", data: arrange(`[null]`), waiting: noTurn, playing: bad},

		{name: "number as type", data: `{"type": 5}`, waiting: bad, playing: bad},
		{name: "number as token", data: `{"type": "hello", "token": 5}`, waiting: bad, playing: bad},
		{name: "number as tile", data: play(`[[5]]`), waiting: bad, playing: bad},
		{name: "number as meld", data: play(`[5]`), waiting: bad, playing: bad},
		{name: "number as table", data: play(`5`), waiting: bad, playing: bad},
		{name: "number as ready", data: `{"type": "ready", "ready": 1}`, waiting: bad, playing: bad},
		{name: "string as seat", data: `{"type": "remove_bot", "seat": "0"}`, waiting: bad, playing: bad},
		{name: "negative seat", data: `{"type": "remove_bot", "seat": -1}`, waiting: bad, playing: started},
		{name: "huge seat", data: `{"type": "remove_bot", "seat": 1` + strings.Repeat("0", 100) + `}`, waiting: bad, playing: bad},

		{name: "null", data: `null`, waiting: bad, playing: bad},
		{name: "null as type", data: `{"type": null}`, waiting: bad, playing: bad},
		{name: "null as token", data: `{"type": "hello", "token": null}`, waiting: bad, playing: bad},
		{name: "null as ready", data: `{"type": "ready", "ready": null}`, waiting: bad, playing: bad},
		{name: "null as seat", data: `{"type": "remove_bot", "seat": null}`, waiting: bad, playing: bad},
		{name: "null as table", data: play(`null`), waiting: bad, playing: bad},
		{name: "null as meld", data: play(`[null]`), waiting: noTurn, playing: invalid("no_tile_played")},
		{name: "null as tile", data: play(`[[null]]`), waiting: noTurn, playing: invalid("tiles_not_owned")},

		{name: "invalid UTF-8", data: "{\"type\": \"draw\", \"x\": \"\xff\"}", waiting: bad, playing: bad},
		{name: "binary frame", data: jsonDraw, binary: true, waiting: bad, playing: bad},
	}
	for _, m := range messages {
		if fits := len(m.data) <= limit; fits == m.waiting.closed {
			t.Fatalf("%s: %d bytes is on the wrong side of the limit", m.name, len(m.data))
		}
	}
	return messages
}

// attack sends the message. The server may close the socket before it has read
// everything, so an error says nothing.
func (m abusiveMessage) attack(c *securityClient) {
	kind := websocket.TextMessage
	if m.binary {
		kind = websocket.BinaryMessage
	}
	_ = c.socket.WriteMessage(kind, []byte(m.data))
}

func (a answer) check(c *securityClient) {
	c.t.Helper()
	switch {
	case a.closed:
		_ = c.wantClosed() // the close frame may be lost, so any error will do
	case a.pong:
		c.next("pong", &struct{}{})
	default:
		c.wantError(a.code, a.detail)
	}
}

func TestAbuseMessages(t *testing.T) {
	t.Parallel()
	for _, m := range abusiveMessages(t) {
		t.Run("before hello/"+m.name, func(t *testing.T) {
			t.Parallel()
			l := newSecurityLobby(t, anySeed, "Ada", "Linus")
			before := l.views()
			c := l.open()
			m.attack(c)
			if m.waiting.closed {
				m.waiting.check(c)
			} else {
				c.wantUnauthorized()
			}
			l.checkUnchanged(before)
			l.act(1, jsonReady)
		})

		t.Run("waiting/"+m.name, func(t *testing.T) {
			t.Parallel()
			l := newSecurityLobby(t, anySeed, "Ada", "Linus")
			before := l.views()
			m.attack(l.clients[0])
			m.waiting.check(l.clients[0])
			if !m.waiting.closed {
				l.checkUnchanged(before)
				l.act(1, jsonReady)
				return
			}
			other := l.clients[1]
			if other.state().Seats[0].Connected {
				t.Error("seat 0 is still connected")
			}
			other.sendText(jsonReady)
			if !other.state().Seats[1].Ready {
				t.Error("the other player is not ready")
			}
		})

		t.Run("playing/"+m.name, func(t *testing.T) {
			t.Parallel()
			l := newSecurityGame(t, anySeed)
			before, turn := l.views(), l.turn()
			m.attack(l.clients[turn])
			m.playing.check(l.clients[turn])
			if !m.playing.closed {
				l.checkUnchanged(before)
				l.checkDraw() // the attacker
				l.checkDraw() // the other player
				return
			}
			other := l.clients[1-turn]
			if other.state().Seats[turn].Connected {
				t.Error("the attacker is still connected")
			}
			l.clock.Advance(time.Minute)
			if got := other.state().Game; got.Last.Action != game.ActionTimeout || got.TurnSeat != 1-turn {
				t.Errorf("last move %+v, turn of seat %d; want a timeout", got.Last, got.TurnSeat)
			}
			other.sendText(jsonDraw)
			if got := other.state().Game.Last; got.Action != game.ActionDraw || got.Seat != 1-turn {
				t.Errorf("last move = %+v, want a draw of the other player", got)
			}
		})
	}
}

func TestAbuseTooManyArranges(t *testing.T) {
	t.Parallel()
	l := newSecurityGame(t, anySeed)
	l.clock.Advance(time.Second) // for the message limit
	turn, before := l.turn(), l.views()
	rack := l.states[turn].You.Rack
	for n := 1; n <= 12; n++ {
		l.clients[turn].sendText(arrangeMessage(t, [][]string{rack[:n]}))
	}
	l.clients[turn].wantQuiet() // no error, and the socket is open
	other := l.clients[1-turn]
	for n := 1; n <= 5; n++ {
		other.wantArranging(turn, [][]string{rack[:n]})
	}
	l.checkUnchanged(before)
	l.clock.Advance(time.Second)
	other.wantArranging(turn, [][]string{rack[:12]})
	l.checkUnchanged(before)
	l.checkDraw()
}

// TestAbuseMissingSeat has a bot in seat 0, which is what a missing number would
// turn into.
func TestAbuseMissingSeat(t *testing.T) {
	t.Parallel()
	l := newSecurityLobby(t, anySeed, "Ada", "Linus")
	l.clients[0].sendText(`{"type": "leave"}`)
	host := l.clients[1]
	host.state()
	host.sendText(`{"type": "add_bot"}`)
	if seats := host.state().Seats; !seats[0].Bot {
		t.Fatalf("seats = %+v, want a bot in seat 0", seats)
	}
	for _, message := range []string{`{"type": "remove_bot"}`, `{"type": "remove_bot", "seat": null}`} {
		before := l.views()
		host.sendText(message)
		host.wantError(codeBadRequest, "")
		host.wantQuiet()
		if !reflect.DeepEqual(l.views(), before) {
			t.Errorf("%s changed the lobby", message)
		}
	}
}

func TestAbuseHTTPBodies(t *testing.T) {
	t.Parallel()
	nested := func(levels int) string { return strings.Repeat("[", levels) + strings.Repeat("]", levels) }
	const bad, created = http.StatusBadRequest, http.StatusCreated
	for _, tt := range []struct {
		name, path, body string
		status           int
	}{
		{"nested name", "/api/players", `{"name": ` + nested(2000) + `}`, bad},
		{"nested unknown field", "/api/players", `{"name": "Eve", "x": ` + nested(2000) + `}`, created},
		{"4,000 open brackets", "/api/players", strings.Repeat("[", 4000), bad},
		{"number as name", "/api/players", `{"name": 5}`, bad},
		{"null as name", "/api/players", `{"name": null}`, bad},
		{"null", "/api/players", `null`, bad},
		{"list", "/api/players", `[]`, bad},
		{"invalid UTF-8", "/api/players", "{\"name\": \"\xff\"}", bad},

		{"nested turn_seconds", "/api/lobbies", `{"turn_seconds": ` + nested(2000) + `}`, bad},
		{"nested unknown field", "/api/lobbies", `{"x": ` + nested(2000) + `}`, created},
		{"4,000 open brackets", "/api/lobbies", strings.Repeat("[", 4000), bad},
		{"string as turn_seconds", "/api/lobbies", `{"turn_seconds": "60"}`, bad},
		{"huge turn_seconds", "/api/lobbies", `{"turn_seconds": 1` + strings.Repeat("0", 100) + `}`, bad},
		{"null as turn_seconds", "/api/lobbies", `{"turn_seconds": null}`, created}, // the default
		{"nested hints", "/api/lobbies", `{"hints": ` + nested(2000) + `}`, bad},
		{"string as hints", "/api/lobbies", `{"hints": "true"}`, bad},
		{"null as hints", "/api/lobbies", `{"hints": null}`, bad},
		{"nested tile_counts", "/api/lobbies", `{"tile_counts": ` + nested(2000) + `}`, bad},
		{"string as tile_counts", "/api/lobbies", `{"tile_counts": "true"}`, bad},
		{"null as tile_counts", "/api/lobbies", `{"tile_counts": null}`, bad},
		{"null", "/api/lobbies", `null`, created}, // the same as {}
		{"list", "/api/lobbies", `[]`, bad},
		{"invalid UTF-8", "/api/lobbies", "{\"x\": \"\xff\"}", bad},
	} {
		t.Run(strings.TrimPrefix(tt.path, "/api/")+"/"+tt.name, func(t *testing.T) {
			t.Parallel()
			e := newSecurityEnv(t, anySeed)
			p := e.player("Ada")
			resp := e.request(p.address, "POST", tt.path, "Bearer "+p.token, tt.body)
			if resp.status != tt.status {
				t.Fatalf("status = %d, body %s; want %d", resp.status, resp.body, tt.status)
			}
			if inner, _ := parseObject(t, resp.body)["error"].(map[string]any); tt.status == bad && inner["code"] != codeBadRequest {
				t.Errorf("body = %s, want bad_request", resp.body)
			}
		})
	}
}

func TestAbuseSilentSockets(t *testing.T) {
	t.Parallel()
	const silentSockets = 50
	l := newSecurityLobby(t, anySeed, "Ada")
	var silent []*securityClient
	for range silentSockets {
		silent = append(silent, l.open())
	}
	ctx, cancel := context.WithTimeout(t.Context(), readTimeout)
	defer cancel()
	if err := l.clock.WaitPending(ctx, silentSockets); err != nil {
		t.Fatal(err)
	}

	l.clients = append(l.clients, l.hello(l.player("Linus")))
	l.read()
	l.act(1, jsonReady)
	before := l.views()

	l.clock.Advance(5 * time.Second)
	for _, c := range silent {
		c.wantUnauthorized()
	}
	l.waitForSockets(2)
	l.checkUnchanged(before)
	if got := l.clock.Pending(); got != 0 {
		t.Errorf("%d timers left, want 0", got)
	}
}

// TestAbuseConcurrentPlay sends the same play from two sockets of one player. The
// second one replaces the first when it says hello, so that is part of the race.
func TestAbuseConcurrentPlay(t *testing.T) {
	t.Parallel()
	for i := range 20 {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			l := newSecurityGame(t, seedWorth30)
			turn := l.turn()
			melds, ok := meldsWorth(l.states[turn].You.Rack, 30)
			if !ok {
				t.Fatal("seedWorth30 no longer gives melds worth 30")
			}
			start := l.states
			old, other := l.clients[turn], l.clients[1-turn]
			second := l.open()
			play := playMessage(t, melds)
			hello := string(mustMarshal(t, map[string]any{"type": "hello", "token": old.player.token}))

			release, sent := make(chan struct{}), make(chan struct{}, 2)
			race := func(c *securityClient, messages ...string) {
				<-release
				for _, m := range messages {
					// The old socket may be closed by now.
					_ = c.socket.WriteMessage(websocket.TextMessage, []byte(m))
				}
				sent <- struct{}{}
			}
			go race(old, play)
			go race(second, hello, play)
			close(release)
			<-sent
			<-sent

			// The old socket ends once it is replaced, whatever it has sent.
			for _, err := old.read(); err == nil; {
				_, err = old.read()
			}
			mine, theirs := second.settle(), other.settle()

			states := []lobbies.State{mine, theirs}
			for _, state := range states {
				if state.Version != start[0].Version+1 || state.Game.TurnSeat != 1-turn {
					t.Errorf("version %d, turn of seat %d; want one move after version %d",
						state.Version, state.Game.TurnSeat, start[0].Version)
				}
				if !reflect.DeepEqual(state.Game.Table, melds) {
					t.Errorf("table = %v, want %v", state.Game.Table, melds)
				}
			}
			if want := without(start[turn].You.Rack, melds); !slices.Equal(mine.You.Rack, want) {
				t.Errorf("rack = %v, want %v", mine.You.Rack, want)
			}
			checkConserved(t, states)
		})
	}
}
