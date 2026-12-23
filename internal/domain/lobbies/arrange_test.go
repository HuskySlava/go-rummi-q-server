package lobbies

import (
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"go-rummi-q-server/internal/domain/bot"
	"go-rummi-q-server/internal/domain/game"
	"go-rummi-q-server/internal/gametest"
	"go-rummi-q-server/internal/protocoltest"
)

// startWithTable starts a game of two and plays until there are melds on the
// table.
func startWithTable(t *testing.T) *timed {
	t.Helper()
	g := startTimed(t, 60, 2)
	for len(g.View(0).Game.Table) == 0 {
		turn := g.turn()
		view := g.View(turn)
		if table, ok := gametest.NextPlay(t, view.You.Rack, nil, view.You.Melded); ok {
			g.do(g.Play(turn, table))
		} else {
			g.do(g.Draw(turn))
		}
	}
	g.advance(10 * time.Second) // so that a new deadline would show
	return g
}

// untouched checks that the call changes neither what a player sees nor the timer.
func (g *timed) untouched(call func()) {
	g.t.Helper()
	racks, timer, next := g.racks(), g.timer, g.nextEvent()
	checkUnchanged(g.t, g.Lobby, call)
	if !reflect.DeepEqual(g.racks(), racks) {
		g.t.Error("a rack changed")
	}
	if g.timer != timer || g.nextEvent() != next {
		g.t.Error("the timer changed")
	}
}

func (g *timed) wantArranging(seat int, table [][]string) {
	g.t.Helper()
	got, ok := g.Arranging()
	if want := (Arranging{Type: "arranging", Seat: seat, Table: table}); !ok || !reflect.DeepEqual(got, want) {
		g.t.Errorf("Arranging() = %+v, %v; want %+v", got, ok, want)
	}
}

func (g *timed) wantNoArranging() {
	g.t.Helper()
	if got, ok := g.Arranging(); ok {
		g.t.Errorf("Arranging() = %+v, want none", got)
	}
}

func TestArrange(t *testing.T) {
	g := startWithTable(t)
	turn := g.turn()
	table, rack := g.View(turn).Game.Table, g.View(turn).You.Rack
	g.wantNoArranging()

	var singles [][]string
	for _, tile := range slices.Concat(table...) {
		singles = append(singles, []string{tile})
	}
	for name, want := range map[string][][]string{
		"unchanged":     table,
		"own tile":      append(slices.Clone(table), rack[:1]),
		"whole rack":    append(slices.Clone(table), rack),
		"melds of 1":    singles,
		"one long meld": {slices.Concat(slices.Concat(table...), rack[:2])},
	} {
		t.Run(name, func(t *testing.T) {
			g.untouched(func() { must(t, g.Arrange(turn, want)) })
			g.wantArranging(turn, want)
			a, _ := g.Arranging()
			protocoltest.SameShape(t, protocoltest.Example(t, protocolPath, "s_arranging"), marshal(t, a))
		})
	}

	input := [][]string{slices.Concat(table...)}
	must(t, g.Arrange(turn, input))
	first := input[0][0]
	input[0][0] = "changed"
	if a, _ := g.Arranging(); a.Table[0][0] != first {
		t.Error("the lobby shares memory with the caller")
	}
}

func TestArrangeEmptyTable(t *testing.T) {
	g := startTimed(t, 60, 2)
	g.untouched(func() { must(t, g.Arrange(g.turn(), nil)) })
	g.wantArranging(g.turn(), [][]string{}) // not nil, which would be null
}

func TestArrangeRefused(t *testing.T) {
	g := startWithTable(t)
	turn := g.turn()
	other := 1 - turn
	table, own, foreign := g.View(turn).Game.Table, g.View(turn).You.Rack[0], g.View(other).You.Rack[0]
	seen := slices.Concat(slices.Concat(table...), g.View(0).You.Rack, g.View(1).You.Rack)
	pool := ""
	for _, tile := range game.NewPool() {
		if !slices.Contains(seen, tile.ID()) {
			pool = tile.ID()
		}
	}
	with := func(melds ...[]string) [][]string { return append(slices.Clone(table), melds...) }
	shorter := with()
	shorter[0] = shorter[0][1:]

	tests := []struct {
		name  string
		seat  int
		table [][]string
		code  Code
	}{
		{"wrong turn", other, with([]string{foreign}), CodeNotYourTurn},
		{"wrong turn and unknown tile", other, with([]string{"x99z"}), CodeNotYourTurn},
		{"no such seat", 7, table, CodeNotYourTurn},
		{"unknown tile", turn, with([]string{"x99z"}), CodeBadRequest},
		{"tile of another player", turn, with([]string{foreign}), CodeBadRequest},
		{"tile from the pool", turn, with([]string{pool}), CodeBadRequest},
		{"own tile twice", turn, with([]string{own}, []string{own}), CodeBadRequest},
		{"table tile twice", turn, with(table[0][:1]), CodeBadRequest},
		{"table tile missing", turn, shorter, CodeBadRequest},
		{"nothing", turn, nil, CodeBadRequest},
		{"empty meld", turn, with([]string{}), CodeBadRequest},
		{"nil meld", turn, with(nil), CodeBadRequest},
	}
	message := ""
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var err error
			g.untouched(func() { err = g.Arrange(tt.seat, tt.table) })
			checkRefused(t, err, tt.code, "")
			g.wantNoArranging()
			if err == nil || tt.code != CodeBadRequest {
				return
			}
			if message == "" {
				message = err.Error()
			}
			if err.Error() != message {
				t.Errorf("message %q tells it apart from %q", err, message)
			}
		})
	}

	// A refused one leaves the last one alone.
	must(t, g.Arrange(turn, table))
	checkRefused(t, g.Arrange(turn, nil), CodeBadRequest, "")
	g.wantArranging(turn, table)
}

func TestArrangeOutsideOfAGame(t *testing.T) {
	g := newTimed(t, 60, 2)
	g.untouched(func() { checkRefused(t, g.Arrange(0, nil), CodeNotYourTurn, "") })
	readyAll(t, g.Lobby)
	g.do(g.Start(0))
	playToEnd(t, g.Lobby, func() {})
	for seat := range 2 {
		g.untouched(func() {
			checkRefused(t, g.Arrange(seat, g.View(0).Game.Table), CodeNotYourTurn, "")
		})
	}
	g.wantNoArranging()

	g.do(g.Rematch(0))
	turn := g.turn()
	must(t, g.Arrange(turn, nil))
	g.m.Remove(g.Code())
	checkRefused(t, g.Arrange(turn, nil), CodeNotFound, "")
	g.wantNoArranging()
}

func TestArrangingEndsWithTheTurn(t *testing.T) {
	g := startTimed(t, 60, 2)
	arrange := func() {
		t.Helper()
		turn, table := g.turn(), g.View(0).Game.Table
		must(t, g.Arrange(turn, table))
		g.wantArranging(turn, table)
	}

	arrange()
	g.disconnect(1 - g.turn()) // the turn goes on
	if _, ok := g.Arranging(); !ok {
		t.Error("a disconnect has ended it")
	}
	g.advance(60 * time.Second)
	g.wantNoArranging()

	// Plays, draws and the end of the game.
	arrange()
	playToEnd(t, g.Lobby, func() {
		g.wantNoArranging()
		if g.View(0).Lobby.Status == StatusPlaying {
			arrange()
		}
	})
	g.wantNoArranging()
	g.do(g.Rematch(0))
	g.wantNoArranging()
}

// ## Bots ##

// singleTiles returns a move that puts n tiles of the rack on the table, each as
// a meld of its own. The steps are fine, but the play is refused, and the bot
// draws. So a test can choose the number of steps.
func singleTiles(n int, moves *int) func(bot.View, *rand.Rand) bot.Action {
	return func(view bot.View, _ *rand.Rand) bot.Action {
		*moves++
		if n == 0 {
			return bot.Action{}
		}
		table := view.Table
		for i := range n {
			table = append(table, view.Rack[i:i+1])
		}
		return bot.Action{Table: table}
	}
}

func TestBotStepTimes(t *testing.T) {
	const ms = time.Millisecond
	tests := []struct {
		name        string
		pause       time.Duration
		turnSeconds int
		think       time.Duration
		melds       int
		want        time.Duration // the real pause; 0 for no steps
	}{
		{"3 steps", 400 * ms, 60, time.Second, 3, 400 * ms},
		{"no turn time", 400 * ms, 0, time.Second, 3, 400 * ms},
		{"no think time", 400 * ms, 60, 0, 1, 400 * ms},
		{"long pause", 2 * time.Second, 60, time.Second, 2, 1250 * ms},
		{"many melds", 400 * ms, 60, time.Second, 10, 250 * ms},
		{"little time left", 400 * ms, 30, 29 * time.Second, 5, 200 * ms},
		{"no time left", 400 * ms, 30, 30 * time.Second, 3, 0},
		{"switched off", 0, 60, time.Second, 3, 0},
		{"draw", 400 * ms, 60, time.Second, 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := startWithBots(t, ThinkTime{Min: tt.think, Max: tt.think}, tt.turnSeconds, 1, 1)
			moves := 0
			g.Lobby.move = singleTiles(0, &moves) // keeps its rack full
			if g.turn() == 1 {
				g.advance(tt.think)
			}
			moves = 0
			g.Lobby.stepPause = tt.pause
			g.Lobby.move = singleTiles(tt.melds, &moves)
			g.do(g.Draw(0))
			before, start := g.View(0), g.c.Now()

			var steps []time.Duration
			g.m.SetNotifyArranging(func(l *Lobby, seat int) {
				steps = append(steps, g.c.Now().Sub(start))
				g.checkTimers()
				if view := l.View(0); !reflect.DeepEqual(view, before) { // would hang if a lock was held
					t.Errorf("a step changed the state to %+v", view)
				}
				a, ok := l.Arranging()
				if want := len(before.Game.Table) + len(steps); !ok || a.Seat != 1 || seat != 1 || len(a.Table) != want {
					t.Errorf("step %d: %+v, seat %d; want %d melds of seat 1", len(steps), a, seat, want)
				}
			})
			var moved []time.Duration
			g.m.SetNotify(func(*Lobby) { moved = append(moved, g.c.Now().Sub(start)) })
			g.advance(tt.think + maxBotSteps)

			var want []time.Duration
			end := tt.think
			if tt.want > 0 {
				for range tt.melds {
					want = append(want, end)
					end += tt.want
				}
			}
			if !slices.Equal(steps, want) {
				t.Errorf("steps at %v, want %v", steps, want)
			}
			if !slices.Equal(moved, []time.Duration{end}) {
				t.Errorf("moved at %v, want once at %v", moved, end)
			}
			if after := g.View(0); after.Version != before.Version+1 || after.Game.Last.Action != game.ActionDraw {
				t.Errorf("version %d (was %d), last move %+v; want one draw", after.Version, before.Version, after.Game.Last)
			}
			if moves != 1 {
				t.Errorf("the bot decided %d times, want once", moves)
			}
			g.wantNoArranging()
		})
	}
}

func TestChangeKeepsTheBotSteps(t *testing.T) {
	g := startWithBots(t, ThinkTime{Min: time.Second, Max: time.Second}, 0, 2, 1)
	g.drawUntil(2)
	moves, steps := 0, 0
	g.Lobby.stepPause = 400 * time.Millisecond
	g.Lobby.move = singleTiles(3, &moves)
	g.m.SetNotifyArranging(func(*Lobby, int) { steps++ })
	wantSteps := func(want int) {
		t.Helper()
		if steps != want || g.turn() != 2 {
			t.Fatalf("%d steps, turn of seat %d; want %d, 2", steps, g.turn(), want)
		}
	}

	g.advance(1100 * time.Millisecond)
	wantSteps(1)
	g.disconnect(1)
	g.advance(300*time.Millisecond - 1)
	wantSteps(1)
	g.advance(1)
	wantSteps(2)
	g.rejoin(1)
	g.advance(400 * time.Millisecond)
	wantSteps(3)
	g.quiet(400*time.Millisecond - 1)
	g.advance(1)
	if g.turn() != 0 || moves != 1 || steps != 3 {
		t.Errorf("turn of seat %d, %d decisions, %d steps; want 0, 1, 3", g.turn(), moves, steps)
	}
}

func TestBotStepsLeadToThePlay(t *testing.T) {
	g := startWithBots(t, ThinkTime{}, 60, 1, 1)
	g.Lobby.stepPause = 400 * time.Millisecond
	logs := captureLogs(g.Lobby)
	var last [][]string
	g.m.SetNotifyArranging(func(l *Lobby, _ int) {
		a, _ := l.Arranging()
		last = a.Table
	})
	plays := 0
	g.m.SetNotify(func(l *Lobby) {
		view := l.View(0).Game
		if view.Last.Action == game.ActionPlay {
			plays++
			if !reflect.DeepEqual(last, view.Table) {
				t.Errorf("the last step shows %v, but the bot played %v", last, view.Table)
			}
		} else if last != nil {
			t.Errorf("steps before a %s", view.Last.Action)
		}
		last = nil
	})
	for g.View(0).Lobby.Status == StatusPlaying {
		if g.turn() == 0 {
			g.do(g.Draw(0))
		}
		g.advance(maxBotSteps)
	}
	if plays == 0 {
		t.Error("the bot never played")
	}
	if logs.Len() != 0 {
		t.Errorf("logged %s", logs)
	}
}

func TestRefusedBotStep(t *testing.T) {
	g := startWithBots(t, ThinkTime{}, 60, 1, 1)
	g.drawUntil(0)
	logs := captureLogs(g.Lobby)
	g.Lobby.stepPause = 400 * time.Millisecond
	g.do(g.Draw(0))
	foreign, err := game.ParseTile(g.View(0).You.Rack[0])
	must(t, err)
	g.Lobby.move = func(view bot.View, _ *rand.Rand) bot.Action {
		return bot.Action{Table: append(view.Table, game.Meld{foreign})}
	}
	g.m.SetNotifyArranging(func(*Lobby, int) { t.Error("the refused step was passed on") })
	g.advance(0)

	if view := g.View(0).Game; view.TurnSeat != 0 || view.Last.Action != game.ActionDraw {
		t.Errorf("turn of seat %d, last move %+v; want a draw of the bot", view.TurnSeat, view.Last)
	}
	if text := logs.String(); !strings.Contains(text, `"move":"arrange"`) || strings.Contains(text, foreign.ID()) {
		t.Errorf("the log lacks the step or names the tile: %s", text)
	}
}

func TestPanicAfterABotStepKeepsTheLobby(t *testing.T) {
	g := startWithBots(t, ThinkTime{}, 60, 1, 1)
	g.drawUntil(0)
	logs := captureLogs(g.Lobby)
	moves := 0
	g.Lobby.stepPause = 400 * time.Millisecond
	g.Lobby.move = singleTiles(2, &moves)
	g.m.SetNotifyArranging(func(*Lobby, int) { panic("test panic") })
	g.do(g.Draw(0))
	g.advance(800 * time.Millisecond)
	g.wantOpen()
	if g.turn() != 0 {
		t.Error("the bot has not moved")
	}
	if got := strings.Count(logs.String(), `"panic":"test panic"`); got != 2 {
		t.Errorf("%d panics in the log, want 2", got)
	}
}
