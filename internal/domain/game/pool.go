package game

import (
	"fmt"
	"math/rand/v2"
	"slices"
)

const (
	minPlayers = 2
	maxPlayers = 4
	rackSize   = 14

	maxNumber = 13
	poolSize  = 106
)

// NewPool returns the 106 tiles in a fixed order: by colour, number and copy,
// then the jokers. Every call returns a new slice.
func NewPool() []Tile {
	colors := []struct {
		letter string
		color  Color
	}{
		{"r", ColorRed},
		{"b", ColorBlue},
		{"k", ColorBlack},
		{"p", ColorPurple},
	}

	tiles := make([]Tile, 0, poolSize)
	for _, c := range colors {
		for number := 1; number <= maxNumber; number++ {
			for _, letter := range []string{"a", "b"} {
				id := fmt.Sprintf("%s%02d%s", c.letter, number, letter)
				tiles = append(tiles, Tile{id: id, color: c.color, number: number})
			}
		}
	}
	return append(tiles,
		Tile{id: "j1", color: ColorJoker},
		Tile{id: "j2", color: ColorJoker},
	)
}

// Shuffle shuffles tiles in place. The caller brings the random source, so a
// seeded one gives a repeatable order.
func Shuffle(tiles []Tile, r *rand.Rand) {
	r.Shuffle(len(tiles), func(i, j int) {
		tiles[i], tiles[j] = tiles[j], tiles[i]
	})
}

// Deal gives each of 2 to 4 players 14 tiles from the front of the pool, and
// returns the racks in player order and the tiles that are left. The pool is
// not changed, and the results share no memory with it or with each other.
func Deal(pool []Tile, players int) (racks [][]Tile, rest []Tile, err error) {
	if players < minPlayers || players > maxPlayers {
		return nil, nil, fmt.Errorf("cannot deal to %d players, need %d to %d", players, minPlayers, maxPlayers)
	}
	dealt := players * rackSize
	if len(pool) < dealt {
		return nil, nil, fmt.Errorf("cannot deal %d tiles from a pool of %d", dealt, len(pool))
	}

	racks = make([][]Tile, players)
	for i := range racks {
		racks[i] = slices.Clone(pool[i*rackSize : (i+1)*rackSize])
	}
	return racks, slices.Clone(pool[dealt:]), nil
}
