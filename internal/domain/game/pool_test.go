package game

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
)

// checkFullSet fails unless tiles holds each of the 106 tiles exactly once.
func checkFullSet(t *testing.T, tiles []Tile) {
	t.Helper()
	if len(tiles) != 106 {
		t.Errorf("got %d tiles, want 106", len(tiles))
	}
	count := make(map[Tile]int)
	for _, tile := range tiles {
		count[tile]++
	}
	for _, tile := range NewPool() {
		if count[tile] != 1 {
			t.Errorf("tile %v is there %d times, want 1", tile, count[tile])
		}
	}
}

func TestNewPool(t *testing.T) {
	type face struct {
		color  Color
		number int
	}
	pool := NewPool()
	ids := make(map[string]bool)
	colors := make(map[Color]int)
	numbers := make(map[int]int)
	faces := make(map[face]int)
	for _, tile := range pool {
		ids[tile.ID()] = true
		colors[tile.Color()]++
		numbers[tile.Number()]++
		faces[face{tile.Color(), tile.Number()}]++
	}

	if len(pool) != 106 || len(ids) != 106 {
		t.Errorf("got %d tiles with %d unique ids, want 106 of both", len(pool), len(ids))
	}
	if colors[ColorJoker] != 2 {
		t.Errorf("got %d jokers, want 2", colors[ColorJoker])
	}
	for number := 1; number <= 13; number++ {
		if numbers[number] != 8 {
			t.Errorf("number %d: got %d tiles, want 8", number, numbers[number])
		}
	}
	for _, color := range []Color{ColorRed, ColorBlue, ColorBlack, ColorPurple} {
		if colors[color] != 26 {
			t.Errorf("%s: got %d tiles, want 26", color, colors[color])
		}
		for number := 1; number <= 13; number++ {
			if got := faces[face{color, number}]; got != 2 {
				t.Errorf("%s %d: got %d tiles, want 2", color, number, got)
			}
		}
	}

	if !slices.Equal(pool, NewPool()) {
		t.Error("two calls gave a different order")
	}
}

func TestShuffle(t *testing.T) {
	shuffled := func(seed uint64) []Tile {
		tiles := NewPool()
		Shuffle(tiles, rand.New(rand.NewPCG(seed, 0)))
		return tiles
	}

	first := shuffled(1)
	checkFullSet(t, first)
	if slices.Equal(first, NewPool()) {
		t.Error("the order did not change")
	}
	if !slices.Equal(first, shuffled(1)) {
		t.Error("the same seed gave a different order")
	}
	if slices.Equal(first, shuffled(2)) {
		t.Error("different seeds gave the same order")
	}
}

func TestDeal(t *testing.T) {
	tests := []struct {
		players int
		rest    int
	}{
		{2, 78},
		{3, 64},
		{4, 50},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%d players", tt.players), func(t *testing.T) {
			pool := NewPool()
			racks, rest, err := Deal(pool, tt.players)
			if err != nil {
				t.Fatalf("Deal() error: %v", err)
			}
			if len(racks) != tt.players {
				t.Errorf("got %d racks, want %d", len(racks), tt.players)
			}
			if len(rest) != tt.rest {
				t.Errorf("got %d tiles left, want %d", len(rest), tt.rest)
			}
			all := slices.Clone(rest)
			for i, rack := range racks {
				if len(rack) != 14 {
					t.Errorf("rack %d has %d tiles, want 14", i, len(rack))
				}
				all = append(all, rack...)
			}
			checkFullSet(t, all)
			if !slices.Equal(pool, NewPool()) {
				t.Error("Deal() changed the pool")
			}
		})
	}
}

func TestDealErrors(t *testing.T) {
	tests := []struct {
		name    string
		pool    []Tile
		players int
	}{
		{"1 player", NewPool(), 1},
		{"5 players", NewPool(), 5},
		{"negative players", NewPool(), -1},
		{"pool too small", NewPool()[:27], 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			racks, rest, err := Deal(tt.pool, tt.players)
			if err == nil {
				t.Fatal("Deal() returned no error")
			}
			if racks != nil || rest != nil {
				t.Errorf("Deal() = %v, %v with an error, want nil slices", racks, rest)
			}
		})
	}
}

func TestDealDoesNotAlias(t *testing.T) {
	joker := mustParse(t, "j1")
	deal := func(t *testing.T) (pool []Tile, racks [][]Tile, rest []Tile) {
		t.Helper()
		pool = NewPool()
		racks, rest, err := Deal(pool, 2)
		if err != nil {
			t.Fatalf("Deal() error: %v", err)
		}
		return pool, racks, rest
	}

	t.Run("changing a rack", func(t *testing.T) {
		pool, racks, rest := deal(t)
		// Append first: with shared memory it would write into the next rack.
		_ = append(racks[0], joker)
		for i := range racks[0] {
			racks[0][i] = joker
		}
		want := NewPool()
		if !slices.Equal(pool, want) {
			t.Error("the pool changed")
		}
		if !slices.Equal(racks[1], want[14:28]) {
			t.Error("the other rack changed")
		}
		if !slices.Equal(rest, want[28:]) {
			t.Error("the rest changed")
		}
	})

	t.Run("changing the pool", func(t *testing.T) {
		pool, racks, rest := deal(t)
		for i := range pool {
			pool[i] = joker
		}
		want := NewPool()
		if !slices.Equal(racks[0], want[:14]) || !slices.Equal(racks[1], want[14:28]) {
			t.Error("a rack changed")
		}
		if !slices.Equal(rest, want[28:]) {
			t.Error("the rest changed")
		}
	})
}
