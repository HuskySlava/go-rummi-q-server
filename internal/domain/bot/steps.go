package bot

import (
	"slices"

	"go-rummi-q-server/internal/domain/game"
)

// Steps returns how the table looks while a player turns from into to, one meld
// at a time: a full table for every meld of to that is new or changed. A meld is
// changed if it differs from the one at the same place in from. The melds in
// between need not be valid, but every step holds all tiles of from once, and the
// last one equals to. It shares no memory with its arguments. All tiles of from
// must be in to.
func Steps(from, to []game.Meld) [][]game.Meld {
	placed := make([]bool, len(to))
	used := make(map[game.Tile]bool) // the tiles of the placed melds
	place := func(i int) {
		placed[i] = true
		for _, t := range to[i] {
			used[t] = true
		}
	}

	var changed []int
	for i, m := range to {
		if i < len(from) && slices.Equal(from[i], m) {
			place(i)
		} else {
			changed = append(changed, i)
		}
	}

	steps := make([][]game.Meld, 0, len(changed))
	for _, i := range changed {
		place(i)
		steps = append(steps, step(from, to, placed, used))
	}
	return steps
}

// ## helpers ##

// step returns the table with the placed melds of to. The other tiles of from
// stay in their old melds.
func step(from, to []game.Meld, placed []bool, used map[game.Tile]bool) []game.Meld {
	var table, left []game.Meld
	for i := range max(len(from), len(to)) {
		var rest game.Meld
		if i < len(from) {
			rest = slices.DeleteFunc(slices.Clone(from[i]), func(t game.Tile) bool { return used[t] })
		}
		if i < len(to) && placed[i] {
			table = append(table, slices.Clone(to[i]))
			if len(rest) > 0 {
				left = append(left, rest) // its place is taken
			}
		} else if len(rest) > 0 {
			table = append(table, rest)
		}
	}
	return append(table, left...)
}
