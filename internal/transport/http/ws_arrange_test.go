package transport

import (
	"encoding/json"
	"log/slog"
	"math/rand/v2"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"go-rummi-q-server/internal/clock/clocktest"
	"go-rummi-q-server/internal/domain/game"
	"go-rummi-q-server/internal/domain/lobbies"
	"go-rummi-q-server/internal/store"
)

// arrangeGame is a game that has just begun, so the table is empty.
type arrangeGame struct {
	*wsServer
	limit   *clocktest.Fake // of the limit; that of the turns is wsServer.clock
	clients []*wsClient
	tokens  []string
	turn    int
	rack    []string // of the player on turn
}

func startArrangeGame(t *testing.T, names ...string) *arrangeGame {
	t.Helper()
	g := &arrangeGame{limit: clocktest.New(testStart)}
	g.wsServer = newWSServer(t, func(d *Deps) { d.Clock = g.limit })
	for _, name := range names {
		token := g.token(name)
		g.tokens = append(g.tokens, token)
		g.clients = append(g.clients, g.hello(token))
		readStates(g.clients)
	}
	for _, c := range g.clients {
		c.sendText(jsonReady)
		readStates(g.clients)
	}
	g.clients[0].sendText(jsonStart)
	states := readStates(g.clients)
	g.turn = states[0].Game.TurnSeat
	g.rack = states[g.turn].You.Rack
	return g
}

// table returns a table with the first n tiles of the rack.
func (g *arrangeGame) table(n int) [][]string { return [][]string{g.rack[:n]} }

// arrange sends the tables with the first from to to tiles, and waits until the
// server has handled them without an error.
func (g *arrangeGame) arrange(from, to int) {
	g.t.Helper()
	for n := from; n <= to; n++ {
		g.clients[g.turn].send(map[string]any{"type": "arrange", "table": g.table(n)})
	}
	g.clients[g.turn].wantQuiet()
}

// reconnect closes the socket of the seat and opens a new one. It reads the
// states of both changes.
func (g *arrangeGame) reconnect(seat int) {
	g.t.Helper()
	_ = g.clients[seat].socket.Close()
	for i, c := range g.clients {
		if i != seat {
			c.state()
		}
	}
	g.clients[seat] = g.hello(g.tokens[seat])
	readStates(g.clients)
}

func (g *arrangeGame) wantAllQuiet() {
	g.t.Helper()
	for _, c := range g.clients {
		c.wantQuiet()
	}
}

func (c *wsClient) wantArranging(seat int, table [][]string) {
	c.t.Helper()
	var got lobbies.Arranging
	c.next("arranging", &got)
	if got.Seat != seat || !reflect.DeepEqual(got.Table, table) {
		c.t.Errorf("arranging = %+v, want seat %d, %v", got, seat, table)
	}
}

func TestWSArrange(t *testing.T) {
	g := startArrangeGame(t, "Ada", "Linus", "Grace")
	before := g.lobby.View(g.turn)
	pending := g.clock.Pending()
	g.arrange(1, 2)
	for seat, c := range g.clients {
		if seat != g.turn {
			c.wantArranging(g.turn, g.table(1))
			c.wantArranging(g.turn, g.table(2))
		}
	}
	g.wantAllQuiet() // no state for anyone
	if after := g.lobby.View(g.turn); !reflect.DeepEqual(after, before) || g.clock.Pending() != pending {
		t.Errorf("the lobby changed from %+v to %+v", before, after)
	}
}

func TestWSArrangeLimit(t *testing.T) {
	g := startArrangeGame(t, "Ada", "Linus")
	other := g.clients[1-g.turn]
	wantTables := func(from, to int) {
		t.Helper()
		for n := from; n <= to; n++ {
			other.wantArranging(g.turn, g.table(n))
		}
		other.wantQuiet()
	}

	g.arrange(1, 7)
	wantTables(1, 5)
	g.limit.Advance(time.Second - 1)
	g.wantAllQuiet()
	g.limit.Advance(1)
	wantTables(7, 7)

	// That one counts for the next second.
	g.arrange(8, 13)
	wantTables(8, 11)
	g.limit.Advance(time.Second - 1)
	g.wantAllQuiet()
	g.limit.Advance(1)
	wantTables(13, 13)

	// Nothing was held back, so nothing comes later.
	g.limit.Advance(10 * time.Second)
	g.arrange(1, 5)
	wantTables(1, 5)
	g.limit.Advance(10 * time.Second)
	g.wantAllQuiet()
	if got := g.limit.Pending(); got != 0 {
		t.Errorf("%d timers left, want 0", got)
	}
}

func TestWSRefusedArrangeOverTheLimit(t *testing.T) {
	g := startArrangeGame(t, "Ada", "Linus")
	sender, other := g.clients[g.turn], g.clients[1-g.turn]
	refuse := func() {
		t.Helper()
		sender.sendText(`{"type": "arrange", "table": [[]]}`)
		sender.wantError(codeBadRequest, "")
	}
	for range 6 {
		refuse() // these don't count
	}
	g.arrange(1, 6)
	refuse()
	for n := 1; n <= 5; n++ {
		other.wantArranging(g.turn, g.table(n))
	}
	other.wantQuiet()
	g.limit.Advance(time.Second)
	other.wantArranging(g.turn, g.table(6))
	g.wantAllQuiet()
}

func TestWSArrangeLimitSurvivesAReconnect(t *testing.T) {
	g := startArrangeGame(t, "Ada", "Linus")
	other := g.clients[1-g.turn]
	g.arrange(1, 5)
	for n := 1; n <= 5; n++ {
		other.wantArranging(g.turn, g.table(n))
	}
	g.reconnect(g.turn)
	g.wantAllQuiet() // nobody gets their own table

	g.arrange(6, 6)
	other.wantQuiet()
	g.limit.Advance(time.Second)
	other.wantArranging(g.turn, g.table(6))
	g.wantAllQuiet()
}

func TestWSConnectWhileSomeoneArranges(t *testing.T) {
	g := startArrangeGame(t, "Ada", "Linus", "Grace")
	seat, third := (g.turn+1)%3, (g.turn+2)%3
	g.arrange(1, 2)
	for _, i := range []int{seat, third} {
		g.clients[i].wantArranging(g.turn, g.table(1))
		g.clients[i].wantArranging(g.turn, g.table(2))
	}

	g.reconnect(seat) // reads the state first
	g.clients[seat].wantArranging(g.turn, g.table(2))
	g.wantAllQuiet()

	g.clients[g.turn].sendText(jsonDraw)
	readStates(g.clients)
	g.reconnect(seat)
	g.wantAllQuiet() // the turn is over
}

func TestWSNoArrangingAfterTheTurn(t *testing.T) {
	for name, end := range map[string]func(*arrangeGame){
		"draw":    func(g *arrangeGame) { g.clients[g.turn].sendText(jsonDraw) },
		"timeout": func(g *arrangeGame) { g.clock.Advance(60 * time.Second) },
	} {
		t.Run(name, func(t *testing.T) {
			g := startArrangeGame(t, "Ada", "Linus")
			g.arrange(1, 6)
			for n := 1; n <= 5; n++ {
				g.clients[1-g.turn].wantArranging(g.turn, g.table(n))
			}
			if g.limit.Pending() != 1 {
				t.Fatal("nothing was held back")
			}
			end(g)
			readStates(g.clients)
			g.limit.Advance(time.Minute)
			g.wantAllQuiet()
		})
	}
}

func TestWSBotSteps(t *testing.T) {
	clock := clocktest.New(testStart)
	s := newWSServer(t, func(d *Deps) {
		d.Lobbies = lobbies.NewManager(clock, rand.NewChaCha8([32]byte{1}), lobbies.ThinkTime{},
			400*time.Millisecond, store.NewMemory(), slog.New(slog.DiscardHandler))
	})
	c := s.join("Ada")[0]
	c.sendText(`{"type": "add_bot"}`)
	c.state()
	c.sendText(jsonReady)
	c.state()
	c.sendText(jsonStart)
	state := c.state()

	for range 50 {
		if state.Game.TurnSeat == 0 {
			c.sendText(jsonDraw)
			state = c.state()
		}
		clock.Advance(2500 * time.Millisecond) // the whole turn of the bot

		var steps []lobbies.Arranging
		for state.Game.TurnSeat == 1 {
			data, err := c.read()
			if err != nil {
				t.Fatalf("read: %v", err)
			}
			if parseObject(t, string(data))["type"] == "state" {
				if err := json.Unmarshal(data, &state); err != nil {
					t.Fatal(err)
				}
				break
			}
			var step lobbies.Arranging
			if err := json.Unmarshal(data, &step); err != nil || step.Type != "arranging" || step.Seat != 1 {
				t.Fatalf("got %s, error %v; want a step of seat 1", data, err)
			}
			steps = append(steps, step)
		}
		c.wantQuiet()
		if state.Game.Last.Action != game.ActionPlay {
			if len(steps) != 0 {
				t.Errorf("%d steps before a %s", len(steps), state.Game.Last.Action)
			}
			continue
		}
		if len(steps) == 0 || !reflect.DeepEqual(steps[len(steps)-1].Table, state.Game.Table) {
			t.Errorf("the steps %v don't lead to the table %v", steps, state.Game.Table)
		}
		return
	}
	t.Fatal("the bot never played")
}

// TestWSArrangeRacesTheTimeout checks the order of what every client gets.
func TestWSArrangeRacesTheTimeout(t *testing.T) {
	g := startArrangeGame(t, "Ada", "Linus")
	turns := []int{g.turn, g.turn} // as each client knows it
	arranged := 0
	settle := func(seat int) {
		t.Helper()
		c := g.clients[seat]
		c.sendText(`{"type": "ping"}`)
		for {
			data, err := c.read()
			if err != nil {
				t.Fatalf("read: %v", err)
			}
			switch message := parseObject(t, string(data)); message["type"] {
			case "pong":
				return
			case "state":
				var state lobbies.State
				if err := json.Unmarshal(data, &state); err != nil {
					t.Fatal(err)
				}
				turns[seat] = state.Game.TurnSeat
			case "arranging":
				arranged++
				if message["seat"] != float64(turns[seat]) {
					t.Fatalf("seat %d gets %s in the turn of seat %d", seat, data, turns[seat])
				}
			}
		}
	}

	for range 30 {
		turn := g.lobby.View(0).Game.TurnSeat
		rack := g.lobby.View(turn).You.Rack
		var wg sync.WaitGroup
		wg.Go(func() {
			for n := 1; n <= 8; n++ {
				data, err := json.Marshal(map[string]any{"type": "arrange", "table": [][]string{rack[:n]}})
				if err == nil {
					err = g.clients[turn].socket.WriteMessage(websocket.TextMessage, data)
				}
				if err != nil {
					t.Errorf("send: %v", err)
				}
			}
		})
		wg.Go(func() { g.clock.Advance(60 * time.Second) })
		wg.Go(func() { g.limit.Advance(time.Second) })
		wg.Wait()
		settle(turn) // now the server has handled all of them
		settle(1 - turn)
	}
	t.Logf("%d tables were passed on", arranged)
}
