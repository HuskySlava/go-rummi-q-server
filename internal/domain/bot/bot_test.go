package bot

import (
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go-rummi-q-server/internal/domain/game"
)

func newRand(seed uint64) *rand.Rand { return rand.New(rand.NewPCG(seed, 13)) }

// tiles parses ids separated by spaces.
func tiles(t *testing.T, ids string) []game.Tile {
	t.Helper()
	var parsed []game.Tile
	for _, id := range strings.Fields(ids) {
		tile, err := game.ParseTile(id)
		if err != nil {
			t.Fatalf("tile %q: %v", id, err)
		}
		parsed = append(parsed, tile)
	}
	return parsed
}

func melds(t *testing.T, ids ...string) []game.Meld {
	t.Helper()
	var parsed []game.Meld
	for _, m := range ids {
		parsed = append(parsed, tiles(t, m))
	}
	return parsed
}

// keys returns the melds as sorted text. The order inside a group has no meaning,
// so its tiles are sorted too.
func keys(table []game.Meld) []string {
	var all []string
	for _, m := range table {
		var ids []string
		for _, tile := range m {
			ids = append(ids, tile.ID())
		}
		if kind, _ := game.Classify(m); kind == game.Group {
			slices.Sort(ids)
		}
		all = append(all, strings.Join(ids, " "))
	}
	slices.Sort(all)
	return all
}

// checkMove runs Move and checks what must be true for every action.
func checkMove(t *testing.T, view View, seed uint64) Action {
	t.Helper()
	before := View{Rack: slices.Clone(view.Rack), Melded: view.Melded}
	for _, m := range view.Table {
		before.Table = append(before.Table, slices.Clone(m))
	}
	action := Move(view, newRand(seed))
	if !reflect.DeepEqual(view, before) {
		t.Errorf("Move changed the view:\nbefore %v\nafter  %v", before, view)
	}
	for _, m := range action.Table {
		if !m.Valid() {
			t.Errorf("invalid meld %v", m)
		}
	}
	return action
}

func TestMove(t *testing.T) {
	type table []string
	tests := []struct {
		name   string
		melded bool
		rack   string
		table  table
		want   table // nil for a draw
	}{
		// The initial meld.
		{"exactly 30", false, "r09a r10a r11a", nil, table{"r09a r10a r11a"}},
		{"30 over two melds", false, "r04a r05a r06a b05a k05a p05a", nil,
			table{"r04a r05a r06a", "b05a k05a p05a"}},
		{"29", false, "r05a r06a r07a r08a b01a k01a p01a", nil, nil},
		{"larger set", false, "r11a r12a r13a b06a b07a b08a b09a k02a", nil,
			table{"r11a r12a r13a", "b06a b07a b08a b09a"}},
		{"run of 4 or group of 3", false, "r09a r10a r11a r12a b11a k11a", nil,
			table{"r09a r10a r11a r12a"}},
		{"table is left alone", false, "r09a r10a r11a b04a", table{"b01a b02a b03a", "r06a r07a r08a"},
			table{"b01a b02a b03a", "r06a r07a r08a", "r09a r10a r11a"}},
		{"only the table would fit", false, "b04a r09a", table{"b01a b02a b03a", "r06a r07a r08a"}, nil},
		{"initial without the joker", false, "r09a r10a r11a j1", nil, table{"r09a r10a r11a"}},
		{"initial with the joker", false, "r10a r11a j1 b02a", nil, table{"r10a r11a j1"}},
		{"initial, joker too low", false, "r08a r09a j1 b02a", nil, nil},
		{"initial, nothing fits", false, "r01a b05a k09a", nil, nil},

		// Melds from the rack.
		{"run and group", true, "r01a r02a r03a b09a k09b p09a k12a", nil,
			table{"r01a r02a r03a", "b09a k09b p09a"}},
		{"both copies", true, "r01a r02a r03a r01b r02b r03b", nil,
			table{"r01a r02a r03a", "r01b r02b r03b"}},

		// Single tiles.
		{"front of a run", true, "r04a b01a", table{"r05a r06a r07a"}, table{"r04a r05a r06a r07a"}},
		{"back of a run", true, "r08a b01a", table{"r05a r06a r07a"}, table{"r05a r06a r07a r08a"}},
		{"two in a chain", true, "r09a r08a b01a", table{"r05a r06a r07a"},
			table{"r05a r06a r07a r08a r09a"}},
		{"fourth colour", true, "p07a b01a", table{"r07a b07a k07a"}, table{"r07a b07a k07a p07a"}},
		{"repeated colour", true, "k07b b01a", table{"r07a b07a k07a"}, nil},
		{"inside a run of 5", true, "r05b b01a", table{"r03a r04a r05a r06a r07a"},
			table{"r03a r04a r05b", "r05a r06a r07a"}},
		{"inside a run of 4", true, "r05b b01a", table{"r04a r05a r06a r07a"}, nil},
		{"inside a run with a joker", true, "r05b b01a", table{"r03a j1 r05a r06a r07a"},
			table{"r03a j1 r05b", "r05a r06a r07a"}},

		// The rearrangement.
		{"last tile of a run", true, "b07a k07a", table{"r04a r05a r06a r07a"},
			table{"r04a r05a r06a", "r07a b07a k07a"}},
		{"first tile of a run", true, "b04a k04a", table{"r04a r05a r06a r07a"},
			table{"r05a r06a r07a", "r04a b04a k04a"}},
		{"tile of a group", true, "k05a k06a", table{"r07a b07a k07a p07a"},
			table{"r07a b07a p07a", "k05a k06a k07a"}},
		{"between two tiles", true, "k06a k08a", table{"r07a b07a k07a p07a"},
			table{"r07a b07a p07a", "k06a k07a k08a"}},
		{"middle of a run", true, "b05a k05a", table{"r04a r05a r06a r07a"}, nil},
		{"run of 3", true, "b07a k07a", table{"r05a r06a r07a"}, nil},
		{"group of 3", true, "k05a k06a", table{"r07a b07a k07a"}, nil},
		{"only one rearrangement", true, "b07a k07a b01a k01a",
			table{"r04a r05a r06a r07a", "r01a r02a r03a r04b"},
			table{"r04a r05a r06a", "r07a b07a k07a", "r01a r02a r03a r04b"}},
		{"joker on the table stays", true, "b04a k04a", table{"j1 r05a r06a r07a"}, nil},

		// Jokers in the rack.
		{"not needed for a run", true, "r05a r06a r07a j1", nil, table{"r05a r06a r07a"}},
		{"not needed for a group", true, "r05a b05a k05a j1", nil, table{"r05a b05a k05a"}},
		{"end of a run", true, "r05a r06a j1 b12a", nil, table{"r05a r06a j1"}},
		{"gap in a run", true, "r05a r07a j1 b12a", nil, table{"r05a j1 r07a"}},
		{"before 12 and 13", true, "r12a r13a j1 b05a", nil, table{"j1 r12a r13a"}},
		{"third of a group", true, "r05a b05a j1 k12a", nil, table{"r05a b05a j1"}},
		{"lone joker", true, "j1 b01a k09a", table{"r05a r06a r07a"}, nil},
		{"joker as the last tile", true, "j1", table{"r05a r06a r07a"}, nil},

		{"nothing fits", true, "b01a k09a p04a", table{"r05a r06a r07a"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			view := View{Rack: tiles(t, tt.rack), Table: melds(t, tt.table...), Melded: tt.melded}
			for seed := range uint64(5) { // chance must not matter here
				action := checkMove(t, view, seed)
				if action.IsDraw() != (tt.want == nil) {
					t.Fatalf("table = %v, want %v", action.Table, tt.want)
				}
				if got, want := keys(action.Table), keys(melds(t, tt.want...)); !slices.Equal(got, want) {
					t.Fatalf("table = %q, want %q", got, want)
				}
			}
		})
	}
}

func TestMoveIsRepeatable(t *testing.T) {
	for seed := range uint64(50) {
		pool := game.NewPool()
		game.Shuffle(pool, newRand(seed))
		view := View{Rack: pool[:30], Melded: seed%2 == 0}
		if a, b := checkMove(t, view, seed), checkMove(t, view, seed); !reflect.DeepEqual(a, b) {
			t.Errorf("seed %d gave two actions:\n%v\n%v", seed, a, b)
		}
	}
}

func TestNeedsJokers(t *testing.T) {
	tests := []struct {
		meld string
		want bool
	}{
		{"r05a r06a r07a", true},
		{"r05a j1 r07a", true},
		{"r05a r06a j1 r08a", true},
		{"r05a j1 j2 r08a", true},
		{"r05a j1 j2", true},
		{"r05a r06a r07a j1", false},
		{"r05a r06a r07a j1 r09a", false},
		{"j1 r05a r06a j2", false},
		{"r05a b05a j1", true},
		{"r05a b05a j1 j2", false},
		{"r05a b05a k05a j1", false},
	}
	for _, tt := range tests {
		m := game.Meld(tiles(t, tt.meld))
		if !m.Valid() {
			t.Fatalf("%s is not a meld", tt.meld)
		}
		if got := needsJokers(m); got != tt.want {
			t.Errorf("needsJokers(%s) = %v, want %v", tt.meld, got, tt.want)
		}
	}
}

func TestSearchStopsAtTheLimit(t *testing.T) {
	rack := game.NewPool()
	for _, want := range []goal{initialMeld, anyMelds} {
		s := newSearch(newHand(rack), want, newRand(1))
		s.visit(0)
		if s.nodes != maxNodes {
			t.Errorf("%d nodes, want the limit of %d", s.nodes, maxNodes)
		}
		if s.best == nil {
			t.Fatal("nothing found")
		}

		used := make(map[game.Tile]bool)
		value := 0
		for _, m := range findMelds(rack, want, true, newRand(1)) {
			kind, v := game.Classify(m)
			if kind == game.Invalid {
				t.Errorf("invalid meld %v", m)
			}
			value += v
			for _, tile := range m {
				if used[tile] {
					t.Errorf("tile %v is used twice", tile)
				}
				used[tile] = true
			}
		}
		if value < minInitialMeld {
			t.Errorf("value = %d, want at least %d", value, minInitialMeld)
		}
	}
}
