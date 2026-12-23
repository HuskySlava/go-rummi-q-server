package bot

import (
	"fmt"
	"reflect"
	"slices"
	"testing"

	"go-rummi-q-server/internal/domain/game"
)

func TestSteps(t *testing.T) {
	type table []string
	tests := []struct {
		name     string
		from, to table
		want     []table
	}{
		{"nothing changed", table{"r05a r06a r07a"}, table{"r05a r06a r07a"}, nil},
		{"new meld", table{"r05a r06a r07a"}, table{"r05a r06a r07a", "b01a b02a b03a"},
			[]table{{"r05a r06a r07a", "b01a b02a b03a"}}},
		{"two on an empty table", nil, table{"r05a r06a r07a", "b01a b02a b03a"},
			[]table{{"r05a r06a r07a"}, {"r05a r06a r07a", "b01a b02a b03a"}}},
		{"extended meld", table{"b01a b02a b03a", "r05a r06a r07a"}, table{"b01a b02a b03a", "r05a r06a r07a r08a"},
			[]table{{"b01a b02a b03a", "r05a r06a r07a r08a"}}},
		{"split", table{"r03a r04a r05a r06a r07a", "k01a k02a k03a"},
			table{"r03a r04a r05b", "k01a k02a k03a", "r05a r06a r07a"},
			[]table{
				{"r03a r04a r05b", "k01a k02a k03a", "r05a r06a r07a"},
				{"r03a r04a r05b", "k01a k02a k03a", "r05a r06a r07a"},
			}},
		{"rearranged", table{"r04a r05a r06a r07a", "k01a k02a k03a"},
			table{"r04a r05a r06a", "k01a k02a k03a", "r07a b07a k07a"},
			[]table{
				{"r04a r05a r06a", "k01a k02a k03a", "r07a"},
				{"r04a r05a r06a", "k01a k02a k03a", "r07a b07a k07a"},
			}},
		{"tile out of a later meld", table{"r04a r05a r06a", "r07a b07a k07a p07a"},
			table{"r04a r05a r06a r07a", "b07a k07a p07a"},
			[]table{
				{"r04a r05a r06a r07a", "b07a k07a p07a"},
				{"r04a r05a r06a r07a", "b07a k07a p07a"},
			}},
		{"fewer melds", table{"r04a", "r05a r06a"}, table{"r04a r05a r06a"}, []table{{"r04a r05a r06a"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			from, to := melds(t, tt.from...), melds(t, tt.to...)
			got := Steps(from, to)
			var want [][]game.Meld
			for _, step := range tt.want {
				want = append(want, melds(t, step...))
			}
			if len(got) != len(want) || (len(want) > 0 && !reflect.DeepEqual(got, want)) {
				t.Errorf("Steps() = %v, want %v", got, want)
			}

			for _, step := range got {
				for _, m := range step {
					clear(m)
				}
			}
			if !reflect.DeepEqual(from, melds(t, tt.from...)) || !reflect.DeepEqual(to, melds(t, tt.to...)) {
				t.Error("the steps share memory with the input")
			}
		})
	}
}

// TestStepsOfGames checks every play of real bots.
func TestStepsOfGames(t *testing.T) {
	plays := 0
	for seed := range uint64(20) {
		playGame(t, seed, 2+int(seed%3), func(view View) {
			action := Move(view, newRand(seed))
			if action.IsDraw() {
				return
			}
			plays++
			steps := Steps(view.Table, action.Table)
			if len(steps) == 0 || !reflect.DeepEqual(steps[len(steps)-1], action.Table) {
				t.Fatalf("the steps %v don't end with %v", steps, action.Table)
			}
			for _, step := range steps {
				if err := checkStep(view, step); err != nil {
					t.Fatalf("step %v from %v: %v", step, view.Table, err)
				}
			}
		})
	}
	if plays == 0 {
		t.Error("no bot played")
	}
}

// checkStep checks that the step has every tile of the table once, and else only
// tiles of the rack.
func checkStep(view View, step []game.Meld) error {
	count := make(map[game.Tile]int)
	for _, m := range step {
		if len(m) == 0 {
			return fmt.Errorf("empty meld")
		}
		for _, tile := range m {
			count[tile]++
			if count[tile] > 1 {
				return fmt.Errorf("%v is there twice", tile)
			}
		}
	}
	for _, m := range view.Table {
		for _, tile := range m {
			if count[tile] != 1 {
				return fmt.Errorf("%v is missing", tile)
			}
			delete(count, tile)
		}
	}
	for tile := range count {
		if !slices.Contains(view.Rack, tile) {
			return fmt.Errorf("%v is not in the rack", tile)
		}
	}
	return nil
}
