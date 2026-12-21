// Package storetest holds the test suite that every store.Store must pass.
package storetest

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"go-rummi-q-server/internal/store"
)

var created = time.Date(2030, 1, 1, 12, 0, 0, 123456789, time.UTC)

// Run runs the suite. newStore must return a new, empty store on every call.
func Run(t *testing.T, newStore func(t *testing.T) store.Store) {
	tests := []struct {
		name string
		run  func(t *testing.T, s store.Store)
	}{
		{"put and get", testPutGet},
		{"unknown player", testUnknown},
		{"replaced token", testReplacedToken},
		{"same name", testSameName},
		{"results add up", testResultsAddUp},
		{"top order", testTopOrder},
		{"top of empty store", testTopEmpty},
		{"concurrent use", testConcurrent},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { tt.run(t, newStore(t)) })
	}
}

func newPlayer(id, name, token string) store.Player {
	return store.Player{ID: id, Name: name, TokenHash: store.HashToken(token), CreatedAt: created}
}

func samePlayer(a, b store.Player) bool {
	return a.ID == b.ID && a.Name == b.Name && a.TokenHash == b.TokenHash && a.CreatedAt.Equal(b.CreatedAt)
}

func put(t *testing.T, s store.Store, p store.Player) {
	t.Helper()
	if err := s.PutPlayer(t.Context(), p); err != nil {
		t.Fatalf("PutPlayer(%s): %v", p.ID, err)
	}
}

func add(t *testing.T, s store.Store, results ...store.Result) {
	t.Helper()
	for _, r := range results {
		if err := s.AddResult(t.Context(), r); err != nil {
			t.Fatalf("AddResult(%+v): %v", r, err)
		}
	}
}

func wantByID(t *testing.T, s store.Store, want store.Player) {
	t.Helper()
	got, err := s.PlayerByID(t.Context(), want.ID)
	if err != nil {
		t.Fatalf("PlayerByID(%s): %v", want.ID, err)
	}
	if !samePlayer(got, want) {
		t.Errorf("PlayerByID(%s) = %+v, want %+v", want.ID, got, want)
	}
}

func wantByToken(t *testing.T, s store.Store, token string, want store.Player) {
	t.Helper()
	got, err := s.PlayerByToken(t.Context(), token)
	if err != nil {
		t.Fatalf("PlayerByToken(%s): %v", token, err)
	}
	if !samePlayer(got, want) {
		t.Errorf("PlayerByToken(%s) = %+v, want %+v", token, got, want)
	}
}

func wantTop(t *testing.T, s store.Store, n int, want ...store.Standing) {
	t.Helper()
	got, err := s.Top(t.Context(), n)
	if err != nil {
		t.Fatalf("Top(%d): %v", n, err)
	}
	if !slices.Equal(got, want) {
		t.Errorf("Top(%d) = %+v, want %+v", n, got, want)
	}
}

func testPutGet(t *testing.T, s store.Store) {
	p := newPlayer("p_1", "Ada", "tok_1")
	put(t, s, p)

	wantByID(t, s, p)
	wantByToken(t, s, "tok_1", p)

	got, err := s.PlayerByID(t.Context(), "p_1")
	if err != nil {
		t.Fatalf("PlayerByID: %v", err)
	}
	// SHA-256 of "tok_1" is 64 hex characters, never the token itself.
	if got.TokenHash == "tok_1" || len(got.TokenHash) != 64 {
		t.Errorf("TokenHash = %q, want a SHA-256 in hex", got.TokenHash)
	}
}

func testUnknown(t *testing.T, s store.Store) {
	p := newPlayer("p_1", "Ada", "tok_1")
	put(t, s, p)

	// The hash is not a credential: only the raw token finds a player.
	for _, token := range []string{"tok_2", "", p.TokenHash} {
		if _, err := s.PlayerByToken(t.Context(), token); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("PlayerByToken(%q) error = %v, want ErrNotFound", token, err)
		}
	}
	if _, err := s.PlayerByID(t.Context(), "p_2"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("PlayerByID error = %v, want ErrNotFound", err)
	}
}

func testReplacedToken(t *testing.T, s store.Store) {
	put(t, s, newPlayer("p_1", "Ada", "tok_old"))
	p := newPlayer("p_1", "Ada L", "tok_new")
	put(t, s, p)

	wantByID(t, s, p)
	wantByToken(t, s, "tok_new", p)
	if _, err := s.PlayerByToken(t.Context(), "tok_old"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("PlayerByToken(old) error = %v, want ErrNotFound", err)
	}
}

func testSameName(t *testing.T, s store.Store) {
	p1 := newPlayer("p_1", "Ada", "tok_1")
	p2 := newPlayer("p_2", "Ada", "tok_2")
	put(t, s, p1)
	put(t, s, p2)

	wantByID(t, s, p1)
	wantByID(t, s, p2)
	wantByToken(t, s, "tok_1", p1)
	wantByToken(t, s, "tok_2", p2)

	add(t, s,
		store.Result{PlayerID: "p_1", PlayerName: "Ada", Won: true, Score: 20},
		store.Result{PlayerID: "p_2", PlayerName: "Ada", Score: -20},
	)
	wantTop(t, s, 10,
		store.Standing{PlayerID: "p_1", PlayerName: "Ada", Games: 1, Wins: 1, Score: 20},
		store.Standing{PlayerID: "p_2", PlayerName: "Ada", Games: 1, Score: -20},
	)
}

func testResultsAddUp(t *testing.T, s store.Store) {
	add(t, s,
		store.Result{PlayerID: "p_1", PlayerName: "Ada", Won: true, Score: 58},
		store.Result{PlayerID: "p_1", PlayerName: "Ada", Score: -21},
		store.Result{PlayerID: "p_1", PlayerName: "Ada L", Won: true, Score: 5},
	)
	wantTop(t, s, 10, store.Standing{PlayerID: "p_1", PlayerName: "Ada L", Games: 3, Wins: 2, Score: 42})
}

func testTopOrder(t *testing.T, s store.Store) {
	add(t, s,
		// Same score and wins: by name, and then the lower ID comes first.
		store.Result{PlayerID: "p_b", PlayerName: "Linus", Score: 10},
		store.Result{PlayerID: "p_h", PlayerName: "Grace", Score: 10},
		store.Result{PlayerID: "p_g", PlayerName: "Grace", Score: 10},
		store.Result{PlayerID: "p_c", PlayerName: "Ada", Score: 10},
		// Same score, more wins.
		store.Result{PlayerID: "p_a", PlayerName: "Zoe", Won: true, Score: 10},
		// Many wins never beat a higher score, also below zero.
		store.Result{PlayerID: "p_e", PlayerName: "E", Won: true, Score: -3},
		store.Result{PlayerID: "p_e", PlayerName: "E", Won: true, Score: -3},
		store.Result{PlayerID: "p_f", PlayerName: "F", Score: -5},
		store.Result{PlayerID: "p_d", PlayerName: "D", Score: 11},
	)
	want := []store.Standing{
		{PlayerID: "p_d", PlayerName: "D", Games: 1, Score: 11},
		{PlayerID: "p_a", PlayerName: "Zoe", Games: 1, Wins: 1, Score: 10},
		{PlayerID: "p_c", PlayerName: "Ada", Games: 1, Score: 10},
		{PlayerID: "p_g", PlayerName: "Grace", Games: 1, Score: 10},
		{PlayerID: "p_h", PlayerName: "Grace", Games: 1, Score: 10},
		{PlayerID: "p_b", PlayerName: "Linus", Games: 1, Score: 10},
		{PlayerID: "p_f", PlayerName: "F", Games: 1, Score: -5},
		{PlayerID: "p_e", PlayerName: "E", Games: 2, Wins: 2, Score: -6},
	}
	// Some of these cut through the tie: the first names stay.
	for n := 1; n <= len(want); n++ {
		wantTop(t, s, n, want[:n]...)
	}
	wantTop(t, s, 100, want...)
	wantTop(t, s, 0)
	wantTop(t, s, -1)
}

func testTopEmpty(t *testing.T, s store.Store) {
	wantTop(t, s, 10)
}

func testConcurrent(t *testing.T, s store.Store) {
	const (
		workers = 8
		rounds  = 25
	)
	ctx := t.Context()

	var wg sync.WaitGroup
	for w := range workers {
		wg.Go(func() {
			token := fmt.Sprintf("tok_%d", w)
			p := newPlayer(fmt.Sprintf("p_%d", w), "Ada", token)
			for i := range rounds {
				if err := s.PutPlayer(ctx, p); err != nil {
					t.Errorf("PutPlayer: %v", err)
				}
				// Everyone adds to the same standing, so a lost update shows.
				r := store.Result{PlayerID: "p_shared", PlayerName: "Shared", Won: i%5 == 0, Score: 2}
				if err := s.AddResult(ctx, r); err != nil {
					t.Errorf("AddResult: %v", err)
				}
				if got, err := s.PlayerByToken(ctx, token); err != nil || !samePlayer(got, p) {
					t.Errorf("PlayerByToken = %+v, %v, want %+v", got, err, p)
				}
				if got, err := s.PlayerByID(ctx, p.ID); err != nil || !samePlayer(got, p) {
					t.Errorf("PlayerByID = %+v, %v, want %+v", got, err, p)
				}
				if _, err := s.Top(ctx, 10); err != nil {
					t.Errorf("Top: %v", err)
				}
			}
		})
	}
	wg.Wait()

	wantTop(t, s, 10, store.Standing{
		PlayerID:   "p_shared",
		PlayerName: "Shared",
		Games:      workers * rounds,
		Wins:       workers * rounds / 5,
		Score:      workers * rounds * 2,
	})
}
