package lobbies

import (
	"context"
	"time"

	"go-rummi-q-server/internal/domain/game"
	"go-rummi-q-server/internal/store"
)

// reportTimeout is how long the store may take for all results of a report.
const reportTimeout = 5 * time.Second

// ResultStore keeps the results of finished games.
type ResultStore interface {
	AddResult(ctx context.Context, r store.Result) error
}

// ReportResults sends the results of finished games to the store, each once. It
// does nothing if there are none. Whoever calls Play or Draw must call it
// afterwards, once the players know the new state: it waits for the store. The
// moves made by the timer are reported without it.
//
// A result that the store refuses is logged and lost: a second try could count
// the game twice.
func (l *Lobby) ReportResults() {
	results := l.takePending()
	if len(results) == 0 {
		return
	}
	// Not the context of a request: the player who made the last move may be gone.
	ctx, cancel := context.WithTimeout(context.Background(), reportTimeout)
	defer cancel()
	for _, r := range results {
		if err := l.results.AddResult(ctx, r); err != nil {
			l.logger.Error("Failed to add the result of a player", "lobby", l.code, "player", r.PlayerID, "error", err)
		}
	}
}

// ## helpers ##

// takePending returns the results that are not reported yet, and forgets them.
func (l *Lobby) takePending() []store.Result {
	l.mu.Lock()
	defer l.mu.Unlock()
	results := l.pending
	l.pending = nil
	return results
}

// humanResults returns the result of every human, also of those who left. It
// needs mu to be held.
func (l *Lobby) humanResults(r game.Result) []store.Result {
	var results []store.Result
	for _, score := range r.Scores {
		if s := l.seats[score.Seat]; !s.bot {
			results = append(results, store.Result{
				PlayerID:   s.playerID,
				PlayerName: s.name,
				Won:        score.Seat == r.Winner,
				Score:      score.Score,
			})
		}
	}
	return results
}
