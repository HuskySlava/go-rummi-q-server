package bot

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"sync/atomic"
	"testing"

	"go-rummi-q-server/internal/domain/game"
)

const (
	soakGames = 200
	// soakMaxTurns is far above what a game needs.
	soakMaxTurns = 1000
	// soakMinRackEmpty is 60% of the games.
	soakMinRackEmpty = soakGames * 60 / 100
)

func TestSoak(t *testing.T) {
	var rackEmpty atomic.Int64
	t.Run("games", func(t *testing.T) {
		for seed := range uint64(soakGames) {
			players := 2 + int(seed%3)
			t.Run(fmt.Sprintf("seed %d with %d bots", seed, players), func(t *testing.T) {
				t.Parallel()
				if playGame(t, seed, players, func(View) {}).Reason == game.ReasonRackEmpty {
					rackEmpty.Add(1)
				}
			})
		}
	})

	got := rackEmpty.Load()
	t.Logf("%d of %d games ended with an empty rack", got, soakGames)
	if !t.Failed() && got < soakMinRackEmpty {
		t.Errorf("want at least %d", soakMinRackEmpty)
	}
}

// playGame lets bots play a game to its end, and checks it after every move. It
// calls observe with what the bot sees before each one.
func playGame(t testing.TB, seed uint64, players int, observe func(View)) game.Result {
	t.Helper()
	seats := []int{0, 1, 2, 3}[:players]
	g, err := game.New(seats, newRand(seed))
	if err != nil {
		t.Fatal(err)
	}
	pool := startPool(t, g, seed)
	checkTiles(t, g, pool)

	r := rand.New(rand.NewPCG(seed, 99))
	for move := range soakMaxTurns {
		seat := g.TurnSeat()
		view := View{Rack: g.Rack(seat), Melded: g.Melded(seat)}
		for _, m := range g.Table() {
			view.Table = append(view.Table, m)
		}

		observe(view)
		action := Move(view, r)
		if action.IsDraw() {
			err = g.Draw(seat)
		} else {
			var table [][]game.Tile
			for _, m := range action.Table {
				table = append(table, m)
			}
			err = g.Play(seat, table)
		}
		if err != nil {
			t.Fatalf("move %d: refused: %v", move, err)
		}
		checkTiles(t, g, pool)
		if t.Failed() {
			t.Fatalf("stopped after move %d", move)
		}
		if result, over := g.Result(); over {
			return result
		}
	}
	t.Fatalf("no end after %d moves", soakMaxTurns)
	return game.Result{}
}

// startPool returns the pool after the deal. The game keeps it secret, so this
// deals once more with the same seed.
func startPool(t testing.TB, g *game.Game, seed uint64) []game.Tile {
	t.Helper()
	all := game.NewPool()
	game.Shuffle(all, newRand(seed))
	racks, pool, err := game.Deal(all, len(g.Seats()))
	if err != nil {
		t.Fatal(err)
	}
	for i, seat := range g.Seats() {
		if !slices.Equal(g.Rack(seat), racks[i]) {
			t.Fatal("the game was dealt in another way: its pool is not known")
		}
	}
	return pool
}

// checkTiles checks that racks, table and pool hold each of the 106 tiles once.
// Tiles are drawn from the end of the pool.
func checkTiles(t testing.TB, g *game.Game, pool []game.Tile) {
	t.Helper()
	all := slices.Concat(g.Table()...)
	all = append(all, pool[:g.PoolSize()]...)
	for _, seat := range g.Seats() {
		all = append(all, g.Rack(seat)...)
	}

	count := make(map[game.Tile]int)
	for _, tile := range all {
		count[tile]++
	}
	for _, tile := range game.NewPool() {
		if count[tile] != 1 {
			t.Errorf("tile %v is there %d times", tile, count[tile])
		}
	}
	if len(all) != len(game.NewPool()) {
		t.Errorf("%d tiles, want %d", len(all), len(game.NewPool()))
	}
}
