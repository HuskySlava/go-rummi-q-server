package lobbies

import (
	"bytes"
	"log"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"go-rummi-q-server/internal/domain/bot"
	"go-rummi-q-server/internal/domain/game"
)

// startWithBots starts a game with humans in the first seats and bots in the
// next ones.
func startWithBots(t *testing.T, think ThinkTime, turnSeconds, humans, bots int) *timed {
	t.Helper()
	m, c := newThinkingManager(think)
	g := &timed{Lobby: newLobby(t, m, turnSeconds, humans), t: t, m: m, c: c}
	for range bots {
		g.do(g.AddBot(0))
	}
	readyAll(t, g.Lobby)
	g.do(g.Start(0))
	return g
}

// drawUntil makes humans draw and bots move until it is the seat's turn.
func (g *timed) drawUntil(seat int) {
	g.t.Helper()
	for range 2 * maxSeats {
		view := g.View(0)
		turn := view.Game.TurnSeat
		switch {
		case turn == seat:
			return
		case g.isBot(turn):
			g.advance(DefaultThinkTime().Max)
		default:
			g.do(g.Draw(turn))
		}
	}
	g.t.Fatalf("it is never the turn of seat %d", seat)
}

func (g *timed) isBot(seat int) bool { return g.View(0).Seats[seat].Bot }

func TestBotsMoveAtOnceWithoutThinkTime(t *testing.T) {
	g := startWithBots(t, ThinkTime{}, 60, 1, 3)
	g.drawUntil(0)
	for range 5 {
		version := g.View(0).Version
		g.do(g.Draw(0))
		g.advance(0)
		view := g.View(0)
		if view.Game.TurnSeat != 0 || view.Game.Last.Seat != 3 || view.Version != version+4 {
			t.Fatalf("turn of seat %d, last move %+v, version %d (was %d); want a move of each bot",
				view.Game.TurnSeat, view.Game.Last, view.Version, version)
		}
		if view.Game.Last.Action == game.ActionTimeout {
			t.Error("a bot timed out")
		}
	}
}

func TestBotThinks(t *testing.T) {
	for name, turnSeconds := range map[string]int{"timer": 60, "no timer": 0} {
		t.Run(name, func(t *testing.T) {
			g := startWithBots(t, DefaultThinkTime(), turnSeconds, 1, 1)
			thinkTimes := make(map[time.Duration]bool)
			for range 10 {
				g.drawUntil(0)
				g.do(g.Draw(0))
				thinkTimes[g.botThink] = true
				if turnSeconds > 0 {
					g.wantDeadline(g.c.Now().Add(60 * time.Second))
				}

				version := g.View(0).Version
				g.quiet(700*time.Millisecond - 1)
				g.advance(1100*time.Millisecond + 1)
				view := g.View(0)
				if view.Version != version+1 || view.Game.Last.Seat != 1 || view.Game.TurnSeat != 0 {
					t.Fatalf("version %d (was %d), last move %+v; want one move of the bot",
						view.Version, version, view.Game.Last)
				}
			}
			if len(thinkTimes) < 2 {
				t.Errorf("the think time is always the same: %v", thinkTimes)
			}
		})
	}
}

func TestChangeKeepsTheThinkTime(t *testing.T) {
	g := startWithBots(t, DefaultThinkTime(), 0, 2, 1)
	g.drawUntil(2)
	due := g.nextEvent().at
	g.advance(300 * time.Millisecond)
	g.disconnect(1)

	version := g.View(0).Version
	g.quiet(due.Sub(g.c.Now()) - 1)
	g.advance(1)
	if view := g.View(0); view.Version != version+1 || view.Game.Last.Seat != 2 {
		t.Errorf("version %d (was %d), last move %+v; want one move of the bot",
			view.Version, version, view.Game.Last)
	}
	g.quiet(time.Minute) // seat 0 is connected and has no limit
}

func TestRefusedBotDraws(t *testing.T) {
	var logs bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(previous) })

	g := startWithBots(t, ThinkTime{}, 60, 1, 1)
	var seen bot.View
	g.Lobby.move = func(view bot.View, _ *rand.Rand) bot.Action {
		seen = view
		return bot.Action{Table: []game.Meld{view.Rack[:1]}}
	}
	g.drawUntil(0)
	g.do(g.Draw(0))
	rack := g.View(1).You.Rack
	g.advance(0)

	if !slices.Equal(tileIDs(seen.Rack), rack) || len(seen.Table) != len(g.View(0).Game.Table) {
		t.Errorf("the bot saw %+v, want its own rack %v", seen, rack)
	}
	view := g.View(0)
	if view.Game.TurnSeat != 0 || view.Game.Last.Seat != 1 || view.Game.Last.Action != game.ActionDraw {
		t.Errorf("turn of seat %d, last move %+v; want a draw of the bot", view.Game.TurnSeat, view.Game.Last)
	}
	if got := len(g.View(1).You.Rack); got != len(rack)+1 {
		t.Errorf("the bot has %d tiles, want %d", got, len(rack)+1)
	}

	text := logs.String()
	if !strings.Contains(text, g.Code()) || !strings.Contains(text, string(game.CodeMeldInvalid)) {
		t.Errorf("the log lacks the lobby or the reason: %q", text)
	}
	for _, tile := range rack {
		if strings.Contains(text, tile) {
			t.Errorf("the log names the tile %s: %q", tile, text)
		}
	}
}

func TestFullGameAgainstABot(t *testing.T) {
	g := startWithBots(t, ThinkTime{}, 60, 1, 1)
	plays := 0
	g.m.SetNotify(func(l *Lobby) {
		if l.View(0).Game.Last.Action == game.ActionPlay {
			plays++
		}
	})
	finish := func() {
		t.Helper()
		for range 1000 {
			g.advance(0)
			view := g.View(0)
			if view.Lobby.Status == StatusFinished {
				if view.Result == nil || g.c.Pending() != 0 {
					t.Errorf("result %+v and %d timers after the end", view.Result, g.c.Pending())
				}
				return
			}
			g.do(g.Draw(0))
		}
		t.Fatal("the game never ends")
	}

	finish()
	if plays == 0 {
		t.Error("the bot never played a tile")
	}
	for range 50 {
		g.do(g.Rematch(0))
		botStarts := g.turn() == 1
		finish()
		if botStarts {
			return
		}
	}
	t.Error("the bot never started")
}

func TestLastHumanLeavesTheBots(t *testing.T) {
	g := startWithBots(t, DefaultThinkTime(), 60, 1, 3)
	g.drawUntil(1)
	g.do(g.Leave(0))
	g.wantGone()
	g.quiet(time.Hour)
}
