package game

import (
	"slices"
	"strings"
	"testing"
)

// mustMeld builds a meld from tile ids separated by spaces.
func mustMeld(t *testing.T, ids string) Meld {
	t.Helper()
	var m Meld
	for _, id := range strings.Fields(ids) {
		m = append(m, mustParse(t, id))
	}
	return m
}

func TestClassify(t *testing.T) {
	const (
		red2to12 = "r02a r03a r04a r05a r06a r07a r08a r09a r10a r11a r12a"
		red1to13 = "r01a " + red2to12 + " r13a"
	)
	tests := []struct {
		name  string
		ids   string
		kind  Kind
		value int
	}{
		{"run 1 2 3", "r01a r02a r03a", Run, 6},
		{"run of 4", "b07a b08a b09a b10a", Run, 34},
		{"run 11 12 13", "k11a k12a k13a", Run, 36},
		{"run of 13", red1to13, Run, 91},
		{"run with mixed copies", "p03a p04b p05a", Run, 12},

		{"run, joker as 1", "j1 r02a r03a", Run, 6},
		{"run, joker at the start", "j1 r08a r09a", Run, 24},
		{"run, joker in the middle", "r07a j1 r09a", Run, 24},
		{"run, joker at the end", "r07a r08a j1", Run, 24},
		{"run, joker as 13", "r11a r12a j1", Run, 36},

		{"run, two jokers at the start", "j1 j2 r03a r04a", Run, 10},
		{"run, two jokers in the middle", "r04a j1 j2 r07a", Run, 22},
		{"run, two jokers at the end", "r05a r06a j1 j2", Run, 26},
		{"run, jokers at both ends", "j1 r05a r06a j2", Run, 22},
		{"run, jokers apart", "r01a j1 r03a j2 r05a", Run, 15},
		{"run of 13 with two jokers", "j1 " + red2to12 + " j2", Run, 91},

		{"joker as 0", "j1 r01a r02a", Invalid, 0},
		{"joker as 14", "r12a r13a j1", Invalid, 0},
		{"two jokers, first as 0", "j1 j2 r02a r03a", Invalid, 0},
		{"two jokers, last as 14", "r11a r12a j1 j2", Invalid, 0},
		{"12 13 1", "r12a r13a r01a", Invalid, 0},
		{"13 1 2", "r13a r01a r02a", Invalid, 0},
		{"run of 14, joker at the end", red1to13 + " j1", Invalid, 0},
		{"run of 14, joker at the start", "j1 " + red1to13, Invalid, 0},

		{"descending run", "r09a r08a r07a", Invalid, 0},
		{"descending run with a joker", "r09a j1 r07a", Invalid, 0},
		{"run out of order", "r05a r07a r06a", Invalid, 0},
		{"run with a gap", "r05a r06a r08a", Invalid, 0},
		{"joker with no gap to fill", "r05a j1 r06a", Invalid, 0},
		{"repeated number in a run", "r05a r05b r06a", Invalid, 0},
		{"mixed colours in a run", "r05a b06a r07a", Invalid, 0},
		{"mixed colours around a joker", "r05a j1 b07a", Invalid, 0},

		{"group of 3", "r07a b07a k07a", Group, 21},
		{"group of 4", "r07a b07a k07a p07a", Group, 28},
		{"group of 1s", "r01a b01a k01a", Group, 3},
		{"group of 13s", "r13a b13a k13a p13a", Group, 52},
		{"group, joker at the end", "r07a b07a j1", Group, 21},
		{"group, joker at the start", "j1 r07a b07a", Group, 21},
		{"group, joker in the middle", "r07a j1 b07a", Group, 21},
		{"group of 4 with a joker", "r07a b07a k07a j1", Group, 28},
		{"group of 4 with two jokers", "r07a b07a j1 j2", Group, 28},

		{"repeated colour in a group", "r07a r07b b07a", Invalid, 0},
		{"repeated colour with a joker", "r07a r07b j1", Invalid, 0},
		{"mixed numbers in a group", "r07a b07a k08a", Invalid, 0},
		{"group of 5 with a joker", "r07a b07a k07a p07a j1", Invalid, 0},
		{"group of 5 with two jokers", "r07a b07a k07a j1 j2", Invalid, 0},

		{"7 joker joker", "r07a j1 j2", Run, 24},
		{"joker 7 joker, a tie", "j1 r07a j2", Run, 21},
		{"1 joker joker", "r01a j1 j2", Run, 6},
		{"11 joker joker", "r11a j1 j2", Run, 36},
		{"joker joker 7", "j1 j2 r07a", Group, 21},
		{"joker joker 3", "j1 j2 r03a", Group, 9},
		{"joker joker 2", "j1 j2 r02a", Group, 6},
		{"joker 1 joker", "j1 r01a j2", Group, 3},
		{"12 joker joker", "r12a j1 j2", Group, 36},
		{"13 joker joker", "r13a j1 j2", Group, 39},
		{"joker 13 joker", "j1 r13a j2", Group, 39},

		// There are only two jokers, but more must not panic.
		{"5 and three jokers", "r05a j1 j2 j1", Run, 26},
		{"three jokers and 5", "j1 j2 j1 r05a", Group, 20},
		{"7 and four jokers", "r07a j1 j2 j1 j2", Run, 45},
		{"three jokers", "j1 j2 j1", Invalid, 0},
		{"four jokers", "j1 j2 j1 j2", Invalid, 0},

		{"empty", "", Invalid, 0},
		{"one tile", "r05a", Invalid, 0},
		{"one joker", "j1", Invalid, 0},
		{"run of 2", "r05a r06a", Invalid, 0},
		{"group of 2", "r05a b05a", Invalid, 0},
		{"one tile and a joker", "r05a j1", Invalid, 0},
		{"two jokers", "j1 j2", Invalid, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := mustMeld(t, tt.ids)
			kind, value := Classify(m)
			if kind != tt.kind || value != tt.value {
				t.Errorf("Classify(%v) = %d, %d, want %d, %d", m, kind, value, tt.kind, tt.value)
			}
			if got, want := m.Valid(), tt.kind != Invalid; got != want {
				t.Errorf("Valid(%v) = %v, want %v", m, got, want)
			}
		})
	}
}

func TestClassifyZeroValues(t *testing.T) {
	tests := []struct {
		name string
		meld Meld
	}{
		{"nil meld", nil},
		{"zero tile with jokers", Meld{Tile{}, mustParse(t, "j1"), mustParse(t, "j2")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if kind, value := Classify(tt.meld); kind != Invalid || value != 0 {
				t.Errorf("Classify() = %d, %d, want %d, 0", kind, value, Invalid)
			}
			if tt.meld.Valid() {
				t.Error("Valid() = true, want false")
			}
		})
	}
}

func TestClassifyKeepsTheOrder(t *testing.T) {
	for _, ids := range []string{"r09a j1 r07a", "j1 r05a r06a j2", "p07a r07a j1"} {
		m := mustMeld(t, ids)
		before := slices.Clone(m)
		Classify(m)
		if !slices.Equal(m, before) {
			t.Errorf("Classify() changed %v to %v", before, m)
		}
	}
}

func FuzzClassify(f *testing.F) {
	// Bytes 0 to 105 are the pool in its fixed order, 106 is the zero tile.
	tiles := append(NewPool(), Tile{})

	f.Add([]byte{})
	f.Add([]byte{0, 2, 4})         // r01a r02a r03a
	f.Add([]byte{0, 26, 52})       // r01a b01a k01a
	f.Add([]byte{104, 105, 104})   // all jokers
	f.Add([]byte{12, 104, 105})    // r07a j1 j2
	f.Add([]byte{106, 104, 105})   // zero tile and jokers
	f.Add([]byte{104, 2, 4, 105})  // j1 r02a r03a j2
	f.Add(make([]byte, 1000))      // r01a, many times
	f.Add([]byte{0, 26, 52, 78})   // the four 1s
	f.Add([]byte{22, 24, 104})     // r12a r13a j1
	f.Add([]byte{104, 105, 4, 30}) // j1 j2 r03a b03a

	f.Fuzz(func(t *testing.T, data []byte) {
		m := make(Meld, len(data))
		for i, b := range data {
			m[i] = tiles[int(b)%len(tiles)]
		}

		kind, value := Classify(m)
		if m.Valid() != (kind != Invalid) {
			t.Errorf("Valid(%v) = %v, but the kind is %d", m, m.Valid(), kind)
		}
		switch kind {
		case Invalid:
			if value != 0 {
				t.Errorf("Classify(%v): invalid with value %d, want 0", m, value)
			}
		case Run, Group:
			if value <= 0 {
				t.Errorf("Classify(%v): valid with value %d", m, value)
			}
			if len(m) < 3 || len(m) > 13 || (kind == Group && len(m) > 4) {
				t.Errorf("Classify(%v): kind %d with %d tiles", m, kind, len(m))
			}
		default:
			t.Errorf("Classify(%v): unknown kind %d", m, kind)
		}
	})
}
