package transport

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"go-rummi-q-server/internal/domain/lobbies"
	"go-rummi-q-server/internal/players"
	"go-rummi-q-server/internal/protocoltest"
	"go-rummi-q-server/internal/store"
)

// getLeaderboard sends no token.
func getLeaderboard(board Leaderboard) *httptest.ResponseRecorder {
	h := NewRouter(Deps{
		Players:     players.NewService(store.NewMemory()),
		Lobbies:     newTestLobbies(),
		Leaderboard: board,
	})
	return send(h, "GET", "/api/leaderboard", "", nil)
}

func boardOf(t *testing.T, results ...store.Result) *store.Memory {
	t.Helper()
	board := store.NewMemory()
	for _, r := range results {
		if err := board.AddResult(t.Context(), r); err != nil {
			t.Fatal(err)
		}
	}
	return board
}

func readEntries(t *testing.T, w *httptest.ResponseRecorder) []leaderboardEntry {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body)
	}
	if got := w.Header().Get("Cache-Control"); got != "max-age=10" {
		t.Errorf("cache control = %q, want max-age=10", got)
	}
	var body leaderboardResponse
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return body.Entries
}

func TestLeaderboardEmpty(t *testing.T) {
	w := getLeaderboard(store.NewMemory())
	readEntries(t, w)
	if got, want := strings.TrimSpace(w.Body.String()), `{"entries":[]}`; got != want {
		t.Errorf("body = %s, want %s", got, want)
	}
}

func TestLeaderboardOrder(t *testing.T) {
	w := getLeaderboard(boardOf(t,
		store.Result{PlayerID: "p_1", PlayerName: "Linus", Score: 10},
		store.Result{PlayerID: "p_2", PlayerName: "Old name", Score: 4},
		store.Result{PlayerID: "p_2", PlayerName: "Ada", Score: 6},
		store.Result{PlayerID: "p_3", PlayerName: "Zoe", Won: true, Score: 10},
		store.Result{PlayerID: "p_4", PlayerName: "Alan", Won: true, Score: -5},
		store.Result{PlayerID: "p_5", PlayerName: "Grace", Score: 11},
	))
	want := []leaderboardEntry{
		{Name: "Grace", Games: 1, Score: 11},
		{Name: "Zoe", Games: 1, Wins: 1, Score: 10},
		{Name: "Ada", Games: 2, Score: 10},
		{Name: "Linus", Games: 1, Score: 10},
		{Name: "Alan", Games: 1, Wins: 1, Score: -5},
	}
	if got := readEntries(t, w); !slices.Equal(got, want) {
		t.Errorf("entries = %+v, want %+v", got, want)
	}
	protocoltest.SameShape(t, protocoltest.Example(t, protocolPath, "leaderboard"), w.Body.Bytes())
	if strings.Contains(w.Body.String(), "p_") {
		t.Errorf("the response has a player id: %s", w.Body)
	}
}

func TestLeaderboardSize(t *testing.T) {
	var results []store.Result
	for i := range 51 {
		results = append(results, store.Result{PlayerID: fmt.Sprintf("p_%d", i), PlayerName: "Ada", Score: i})
	}
	entries := readEntries(t, getLeaderboard(boardOf(t, results...)))
	if len(entries) != 50 || entries[0].Score != 50 || entries[49].Score != 1 {
		t.Errorf("%d entries, want the best 50: %+v", len(entries), entries)
	}
}

func TestLeaderboardFails(t *testing.T) {
	w := getLeaderboard(failingStore{})
	checkError(t, w, http.StatusInternalServerError, codeInternal)
	if strings.Contains(w.Body.String(), "secret-host") {
		t.Errorf("the response exposes the cause: %s", w.Body)
	}
	if got := w.Header().Get("Cache-Control"); got != "" {
		t.Errorf("an error may be cached: %q", got)
	}
}

// slowResults adds nothing until release is closed. It sends to added after
// every result.
type slowResults struct {
	*store.Memory
	release chan struct{}
	added   chan struct{}
}

func (s *slowResults) AddResult(ctx context.Context, r store.Result) error {
	<-s.release
	err := s.Memory.AddResult(ctx, r)
	s.added <- struct{}{}
	return err
}

func TestWSGameReachesTheLeaderboard(t *testing.T) {
	results := &slowResults{Memory: store.NewMemory(), release: make(chan struct{}), added: make(chan struct{}, 2)}
	s := newWSServer(t, func(d *Deps) {
		d.Lobbies, _ = newReportingLobbies(results)
		d.Leaderboard = results
	})
	// Reads the final states while the store still hangs.
	clients, states := s.start("Ada", "Linus")
	states = playToEnd(t, clients, states)

	// The store holds up only the player who made the last move.
	other := clients[1-states[0].Game.Last.Seat]
	other.sendText(`{"type": "draw"}`)
	other.wantError("not_your_turn", "")

	close(results.release)
	for range 2 {
		select {
		case <-results.added:
		case <-time.After(readTimeout):
			t.Fatal("the game was not reported")
		}
	}

	resp, err := http.Get(s.url + "/api/leaderboard")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var body leaderboardResponse
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if want := entriesOf(states[0]); !slices.Equal(body.Entries, want) {
		t.Errorf("entries = %+v, want %+v", body.Entries, want)
	}
}

// entriesOf returns the leaderboard after one game of two players: the winner
// has the only positive score.
func entriesOf(state lobbies.State) []leaderboardEntry {
	winner := state.Result.WinnerSeat
	entry := func(seat, wins int) leaderboardEntry {
		return leaderboardEntry{
			Name:  state.Seats[seat].Name,
			Games: 1,
			Wins:  wins,
			Score: state.Result.Scores[seat].Score,
		}
	}
	return []leaderboardEntry{entry(winner, 1), entry(1-winner, 0)}
}
