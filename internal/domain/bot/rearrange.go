package bot

import (
	"cmp"
	"slices"

	"go-rummi-q-server/internal/domain/game"
)

// rearrange takes one spare tile from a meld on the table, if it makes a new meld
// with two rack tiles. It does the first such thing it finds. Jokers stay where
// they are, on the table and in the rack.
func (t *turn) rearrange() {
	for i, m := range t.table {
		for _, at := range spareTiles(m) {
			rest := slices.Delete(slices.Clone(m), at, at+1)
			if !rest.Valid() {
				continue
			}
			if made := t.completeWith(m[at]); made != nil {
				t.table[i] = rest
				t.table = append(t.table, made)
				t.drop(made...)
				return
			}
		}
	}
}

// ## helpers ##

// spareTiles returns the positions of the real tiles that the meld may be able to
// do without: the ends of a run of 4 or more, and any tile of a group of 4.
func spareTiles(m game.Meld) []int {
	if len(m) <= game.MinMeldLength {
		return nil
	}
	var spare []int
	kind, _ := game.Classify(m)
	for i, tile := range m {
		isEnd := i == 0 || i == len(m)-1
		if !tile.IsJoker() && (kind == game.Group || isEnd) {
			spare = append(spare, i)
		}
	}
	return spare
}

// completeWith returns a meld of the tile and two real rack tiles, or nil.
func (t *turn) completeWith(tile game.Tile) game.Meld {
	for i, a := range t.rack {
		for _, b := range t.rack[i+1:] {
			if a.IsJoker() || b.IsJoker() {
				continue
			}
			m := game.Meld{tile, a, b}
			slices.SortStableFunc(m, func(x, y game.Tile) int { return cmp.Compare(x.Number(), y.Number()) })
			if m.Valid() {
				return m
			}
		}
	}
	return nil
}
