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

	colorCount = 4
	copyCount  = 2
	jokerCount = 2
	maxNumber  = 13
	poolSize   = colorCount*maxNumber*copyCount + jokerCount // 106
)

// options is the size of a game. Only tests play with other than the standard
// ones: a tiny game can be explored completely.
type options struct {
	colors, numbers, jokers int // the first ones of each are in the game
	rackSize                int
	minInitialMeld          int
}

func standardOptions() options {
	return options{
		colors:         colorCount,
		numbers:        maxNumber,
		jokers:         jokerCount,
		rackSize:       rackSize,
		minInitialMeld: minInitialMeld,
	}
}

// pool returns the tiles of the game, in the order of NewPool.
func (o options) pool() []Tile {
	return slices.DeleteFunc(NewPool(), func(t Tile) bool { return !o.has(t) })
}

// has reports whether the tile is in the game. The zero Tile never is.
func (o options) has(t Tile) bool {
	if t.index == 0 {
		return false
	}
	at := int(t.index) - 1
	if t.IsJoker() {
		return at-(poolSize-jokerCount) < o.jokers
	}
	return at/(maxNumber*copyCount) < o.colors && t.Number() <= o.numbers
}

// size returns how many tiles are in the game.
func (o options) size() int { return o.colors*o.numbers*copyCount + o.jokers }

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
	add := func(id string, color Color, number int) {
		tiles = append(tiles, Tile{id: id, color: color, number: uint8(number), index: uint8(len(tiles) + 1)})
	}
	for _, c := range colors {
		for number := 1; number <= maxNumber; number++ {
			for _, letter := range []string{"a", "b"} {
				add(fmt.Sprintf("%s%02d%s", c.letter, number, letter), c.color, number)
			}
		}
	}
	add("j1", ColorJoker, 0)
	add("j2", ColorJoker, 0)
	return tiles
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
	return deal(pool, players, rackSize)
}

// deal is Deal with racks of any size.
func deal(pool []Tile, players, rackSize int) (racks [][]Tile, rest []Tile, err error) {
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
