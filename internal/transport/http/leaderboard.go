package transport

import (
	"context"
	"log/slog"
	"net/http"

	"go-rummi-q-server/internal/store"
)

const leaderboardSize = 50

// Leaderboard reads the standings of the best players, in order.
type Leaderboard interface {
	Top(ctx context.Context, n int) ([]store.Standing, error)
}

type leaderboardResponse struct {
	Entries []leaderboardEntry `json:"entries"`
}

// leaderboardEntry leaves out the player id: the protocol doesn't have it.
type leaderboardEntry struct {
	Name  string `json:"name"`
	Games int    `json:"games"`
	Wins  int    `json:"wins"`
	Score int    `json:"score"`
}

func leaderboard(board Leaderboard, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		top, err := board.Top(r.Context(), leaderboardSize)
		if err != nil {
			writeInternal(w, logger, "read leaderboard", err)
			return
		}
		entries := make([]leaderboardEntry, len(top)) // never nil, which would marshal to null
		for i, s := range top {
			entries[i] = leaderboardEntry{Name: s.PlayerName, Games: s.Games, Wins: s.Wins, Score: s.Score}
		}
		w.Header().Set("Cache-Control", "max-age=10")
		writeJSON(w, http.StatusOK, leaderboardResponse{Entries: entries})
	}
}
