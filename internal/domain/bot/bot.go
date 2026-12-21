// Package bot decides the moves of a computer player. It is pure, and honest: a
// View holds only what a human in the same seat would see. The rules themselves
// stay in package game, which checks a bot's play like any other.
package bot

import (
	"math/rand/v2"
	"slices"

	"go-rummi-q-server/internal/domain/game"
)

// View is what the player may know.
type View struct {
	Rack   []game.Tile
	Table  []game.Meld
	Melded bool // whether this player has made the initial meld
}

// Action is what the player does in a turn: play the whole new table, or draw if
// Table is nil.
type Action struct {
	Table []game.Meld
}

// IsDraw reports whether the action is a draw, or a pass if the pool is empty.
func (a Action) IsDraw() bool { return a.Table == nil }

// Move picks the action for a turn. It doesn't change the view, and the result
// shares no memory with it. The same view and an equally seeded r give the same
// action.
func Move(view View, r *rand.Rand) Action {
	t := &turn{rack: slices.Clone(view.Rack)}
	for _, m := range view.Table {
		t.table = append(t.table, slices.Clone(m))
	}

	if !view.Melded {
		// Jokers only if it takes them to reach the minimum.
		if !t.layMelds(initialMeld, false, r) {
			t.layMelds(initialMeld, true, r)
		}
	} else {
		t.layMelds(anyMelds, false, r)
		t.layMelds(anyMelds, true, r)
		t.addTiles()
		t.rearrange()
		t.addTiles() // the new meld may have room for more
	}

	if len(t.rack) == len(view.Rack) {
		return Action{}
	}
	return Action{Table: t.table}
}

// ## helpers ##

// turn is a move in the making. It owns its slices.
type turn struct {
	rack  []game.Tile
	table []game.Meld
}

// layMelds puts the best set of melds from the rack alone on the table. It
// reports false if there is none.
func (t *turn) layMelds(want goal, jokers bool, r *rand.Rand) bool {
	melds := findMelds(t.rack, want, jokers, r)
	for _, m := range melds {
		t.table = append(t.table, m)
		t.drop(m...)
	}
	return len(melds) > 0
}

// addTiles adds single tiles to melds on the table until none fits. A joker is
// kept: on its own it completes nothing.
func (t *turn) addTiles() {
	for added := true; added; {
		added = false
		for _, tile := range slices.Clone(t.rack) {
			if !tile.IsJoker() && (t.extendWith(tile) || t.splitWith(tile)) {
				t.drop(tile)
				added = true
			}
		}
	}
}

// extendWith adds the tile to the first meld it fits.
func (t *turn) extendWith(tile game.Tile) bool {
	for i, m := range t.table {
		for _, longer := range []game.Meld{
			slices.Concat(m, game.Meld{tile}),
			slices.Concat(game.Meld{tile}, m),
		} {
			if longer.Valid() {
				t.table[i] = longer
				return true
			}
		}
	}
	return false
}

// splitWith cuts the first run in two that the tile fits inside: 3 4 5 6 7 and
// another 5 make 3 4 5 and 5 6 7. Without it, most games end with full runs on
// the table and racks that nobody can empty.
func (t *turn) splitWith(tile game.Tile) bool {
	for i, m := range t.table {
		for cut := game.MinMeldLength - 1; cut <= len(m)-game.MinMeldLength; cut++ {
			left, right := slices.Concat(m[:cut], game.Meld{tile}), slices.Clone(m[cut:])
			if left.Valid() && right.Valid() {
				t.table[i] = left
				t.table = append(t.table, right)
				return true
			}
		}
	}
	return false
}

// drop takes the tiles out of the rack.
func (t *turn) drop(tiles ...game.Tile) {
	t.rack = slices.DeleteFunc(t.rack, func(have game.Tile) bool { return slices.Contains(tiles, have) })
}
