package lobbies

import (
	"bytes"
	"context"
	"errors"
	"log"
	"slices"
	"strings"
	"testing"
	"time"

	"go-rummi-q-server/internal/domain/game"
	"go-rummi-q-server/internal/store"
)

// recorder is a ResultStore that keeps what the lobby reports, and checks that
// no lock is held meanwhile.
type recorder struct {
	t        *testing.T
	m        *Manager
	l        *Lobby
	failFor  string // a player id
	onResult func() // may be nil
	results  []store.Result
}

// record makes the lobby report to a new recorder.
func record(t *testing.T, m *Manager, l *Lobby) *recorder {
	r := &recorder{t: t, m: m, l: l}
	l.results = r
	return r
}

func (r *recorder) AddResult(ctx context.Context, result store.Result) error {
	if r.l.mu.TryLock() {
		r.l.mu.Unlock()
	} else {
		r.t.Error("the lobby is locked during a report")
	}
	if r.m.mu.TryLock() {
		r.m.mu.Unlock()
	} else {
		r.t.Error("the manager is locked during a report")
	}
	if _, ok := ctx.Deadline(); !ok {
		r.t.Error("a report has no time limit")
	}
	if r.onResult != nil {
		r.onResult()
	}
	r.results = append(r.results, result)
	if result.PlayerID == r.failFor {
		return errors.New("the store is down")
	}
	return nil
}

// wantReported checks that the finished game was reported once for each of the
// humans, who sit in the first seats.
func (r *recorder) wantReported(humans int) {
	r.t.Helper()
	result := r.l.View(0).Result
	if result == nil {
		r.t.Fatal("the game is not over")
	}
	if len(r.results) != humans {
		r.t.Fatalf("results = %+v, want one for each of %d humans", r.results, humans)
	}
	for seat, got := range r.results {
		p := player(seat)
		won := seat == result.WinnerSeat
		want := store.Result{PlayerID: p.ID, PlayerName: p.Name, Won: won, Score: result.Scores[seat].Score}
		if got != want {
			r.t.Errorf("result of seat %d = %+v, want %+v", seat, got, want)
		}
		if won != (got.Score > 0) || won == (got.Score < 0) {
			r.t.Errorf("score %d has the wrong sign: won = %v", got.Score, won)
		}
	}
}

func TestReportFinishedGame(t *testing.T) {
	g := startTimed(t, 60, 2)
	r := record(t, g.m, g.Lobby)
	playToEnd(t, g.Lobby, func() {
		if len(r.results) != 0 {
			t.Fatal("reported before ReportResults")
		}
		g.ReportResults()
	})
	r.wantReported(2)

	// Nothing that happens after the end reports again.
	checkRefused(t, g.Draw(g.turn()), CodeNotYourTurn, "")
	checkRefused(t, g.Play(g.turn(), nil), CodeNotYourTurn, "")
	g.ReportResults()
	g.do(g.Leave(0))
	g.ReportResults()
	g.disconnect(1)
	g.advance(time.Hour)
	g.wantGone()
	r.wantReported(2)
}

func TestReportEmptyPool(t *testing.T) {
	ends := map[string]func(g *timed){
		"passes": func(g *timed) {
			g.do(g.Draw(g.turn()))
			g.ReportResults()
		},
		"timeouts": func(g *timed) { g.advance(60 * time.Second) }, // reports by itself
	}
	for name, step := range ends {
		t.Run(name, func(t *testing.T) {
			g := startTimed(t, 60, 3)
			r := record(t, g.m, g.Lobby)
			for g.View(0).Lobby.Status == StatusPlaying {
				step(g)
			}
			if got := g.View(0).Result.Reason; got != game.ReasonPoolEmpty {
				t.Fatalf("the game ended with %s", got)
			}
			r.wantReported(3)
		})
	}
}

func TestReportLeavesOutBots(t *testing.T) {
	g := startWithBots(t, ThinkTime{}, 60, 2, 1)
	r := record(t, g.m, g.Lobby)
	// The humans only draw, so the bot wins. Play until its own move ends a game:
	// that is a move of the timer, which reports by itself.
	for range 50 {
		for g.View(0).Lobby.Status == StatusPlaying {
			if g.isBot(g.turn()) {
				g.advance(0)
				continue
			}
			g.do(g.Draw(g.turn()))
			g.ReportResults()
		}
		view := g.View(0)
		if view.Result.WinnerSeat != 2 {
			t.Fatalf("result = %+v, want a win of the bot", view.Result)
		}
		r.wantReported(2)
		if view.Game.Last.Seat == 2 {
			return
		}
		r.results = nil
		g.do(g.Rematch(0))
	}
	t.Error("no game ended with a move of the bot")
}

func TestReportPlayerWhoLeft(t *testing.T) {
	g := startTimed(t, 60, 2)
	r := record(t, g.m, g.Lobby)
	g.do(g.Leave(1))
	for g.View(0).Lobby.Status == StatusPlaying {
		g.advance(60 * time.Second)
	}
	r.wantReported(2)
}

func TestReportRematch(t *testing.T) {
	for name, afterMove := range map[string]func(*Lobby){
		"after each move": (*Lobby).ReportResults,
		"late":            func(*Lobby) {}, // the first game is still pending
	} {
		t.Run(name, func(t *testing.T) {
			m, _ := newTestManager()
			l := newLobby(t, m, 60, 2)
			memory := store.NewMemory()
			l.results = memory
			readyAll(t, l)
			must(t, l.Start(0))

			want := make([]store.Standing, 2)
			for seat := range want {
				p := player(seat)
				want[seat] = store.Standing{PlayerID: p.ID, PlayerName: p.Name, Games: 2}
			}
			for round := range 2 {
				if round > 0 {
					must(t, l.Rematch(0))
				}
				playToEnd(t, l, func() { afterMove(l) })
				result := l.View(0).Result
				want[result.WinnerSeat].Wins++
				for _, s := range result.Scores {
					want[s.Seat].Score += s.Score
				}
			}
			l.ReportResults()

			got, err := memory.Top(t.Context(), 10)
			must(t, err)
			slices.SortFunc(got, func(a, b store.Standing) int { return strings.Compare(a.PlayerID, b.PlayerID) })
			if !slices.Equal(got, want) {
				t.Errorf("standings = %+v, want %+v", got, want)
			}
		})
	}
}

func TestAbandonedGameReportsNothing(t *testing.T) {
	// nearEnd stops one pass before the end: any further move would finish the game.
	nearEnd := func(g *timed) {
		for g.View(0).Game.Pool > 0 {
			g.do(g.Draw(g.turn()))
		}
		g.do(g.Draw(g.turn()))
	}
	for name, abandon := range map[string]func(g *timed){
		"removed": func(g *timed) {
			nearEnd(g)
			g.m.Remove(g.Code())
		},
		"everyone left": func(g *timed) {
			nearEnd(g)
			g.do(g.Leave(0))
			g.do(g.Leave(1))
		},
		"idle": func(g *timed) { // turns time out until the removal
			g.disconnect(0)
			g.disconnect(1)
			g.advance(idleLimit)
		},
	} {
		t.Run(name, func(t *testing.T) {
			g := startTimed(t, 60, 2)
			r := record(t, g.m, g.Lobby)
			abandon(g)
			g.wantGone()
			if got := g.View(0).Lobby.Status; got != StatusPlaying {
				t.Fatalf("status = %s, want a game that is not over", got)
			}

			checkRefused(t, g.Draw(g.turn()), CodeNotFound, "")
			g.advance(time.Hour)
			g.ReportResults()
			if len(r.results) != 0 {
				t.Errorf("results = %+v, want none", r.results)
			}
		})
	}
}

func TestReportFails(t *testing.T) {
	var logs bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(previous) })

	g := startTimed(t, 60, 2)
	r := record(t, g.m, g.Lobby)
	r.failFor = player(0).ID
	told := false // that the game is over
	g.m.SetNotify(func(l *Lobby) { told = l.View(0).Lobby.Status == StatusFinished })
	r.onResult = func() {
		if !told {
			t.Error("reported before the players know the end")
		}
	}
	for g.View(0).Lobby.Status == StatusPlaying {
		g.advance(60 * time.Second)
	}

	r.wantReported(2) // the second one too, and no second try
	if text := logs.String(); !strings.Contains(text, g.Code()) || !strings.Contains(text, "p_0") ||
		!strings.Contains(text, "the store is down") || strings.Contains(text, "p_1") {
		t.Errorf("the log should name the lobby, player p_0 and the cause: %q", text)
	}
	g.do(g.Rematch(0))
	if got := g.View(0).Lobby.Status; got != StatusPlaying {
		t.Errorf("status = %s after a rematch", got)
	}
}
