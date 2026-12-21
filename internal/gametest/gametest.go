// Package gametest has a simple player for tests that play whole games. It works
// on tile ids, so it knows no more than a client does.
package gametest

import (
	"slices"
	"testing"

	"go-rummi-q-server/internal/domain/game"
)

// MaxMoves is far above what a game between such players needs.
const MaxMoves = 1000

// minInitialMeld is what the first melds of a player must be worth in total.
const minInitialMeld = 30

// NextPlay returns the table the player wants after their turn. It reports false
// if the player should draw. The arguments are what the player sees in their
// own state.
func NextPlay(t testing.TB, rack []string, table [][]string, melded bool) ([][]string, bool) {
	t.Helper()
	melds, value := findMelds(t, rack)
	if len(melds) == 0 || (!melded && value < minInitialMeld) {
		return nil, false
	}
	return slices.Concat(table, melds), true
}

// findMelds returns groups and runs without jokers that can be laid from the
// rack together, and their total value. It misses some.
func findMelds(t testing.TB, rack []string) (melds [][]string, value int) {
	t.Helper()
	type face struct {
		color  game.Color
		number int
	}
	colors := []game.Color{game.ColorRed, game.ColorBlue, game.ColorBlack, game.ColorPurple}
	have := make(map[face]string)
	for _, id := range rack {
		tile, err := game.ParseTile(id)
		if err != nil {
			t.Fatalf("tile %q in a rack: %v", id, err)
		}
		if !tile.IsJoker() {
			have[face{tile.Color(), tile.Number()}] = id
		}
	}
	take := func(faces []face) {
		if len(faces) < 3 {
			return
		}
		var meld []string
		for _, f := range faces {
			meld = append(meld, have[f])
			value += f.number
			delete(have, f)
		}
		melds = append(melds, meld)
	}

	for number := 1; number <= 13; number++ {
		var group []face
		for _, color := range colors {
			if f := (face{color, number}); have[f] != "" {
				group = append(group, f)
			}
		}
		take(group)
	}
	for _, color := range colors {
		var run []face
		for number := 1; number <= 14; number++ { // 14 is never there and ends the run
			if f := (face{color, number}); have[f] != "" {
				run = append(run, f)
				continue
			}
			take(run)
			run = nil
		}
	}
	return melds, value
}
