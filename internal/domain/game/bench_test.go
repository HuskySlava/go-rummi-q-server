package game

import (
	"slices"
	"testing"
)

func BenchmarkClassify(b *testing.B) {
	b.Run("run", func(b *testing.B) { benchmarkClassify(b, "r03a r04a r05b r06a r07a") })
	b.Run("group", func(b *testing.B) { benchmarkClassify(b, "r07a b07a k07a p07b") })
	b.Run("jokers", func(b *testing.B) { benchmarkClassify(b, "j1 r05a r06a j2") })
	b.Run("invalid", func(b *testing.B) { benchmarkClassify(b, "r07a b07a k07a r07b") })
}

func benchmarkClassify(b *testing.B, ids string) {
	m := mustMeld(b, ids)
	b.ReportAllocs()
	for b.Loop() {
		Classify(m)
	}
}

func BenchmarkPlay(b *testing.B) {
	b.Run("melded", func(b *testing.B) {
		extended := midGameTable()
		extended[1] += " r10b"
		benchmarkPlay(b, true, extended)
	})
	b.Run("initial", func(b *testing.B) {
		benchmarkPlay(b, false, append(midGameTable(), "k11b k12b k13b"))
	})
}

// midGameTable has 60 tiles in 14 melds: the runs of all "a" tiles, and two
// groups.
func midGameTable() []string {
	var table []string
	for _, c := range []string{"r", "b", "k", "p"} {
		table = append(table,
			c+"01a "+c+"02a "+c+"03a "+c+"04a "+c+"05a",
			c+"06a "+c+"07a "+c+"08a "+c+"09a",
			c+"10a "+c+"11a "+c+"12a "+c+"13a",
		)
	}
	return append(table, "r01b b01b k01b p01b", "r02b b02b k02b p02b")
}

// benchmarkPlay plays from the mid-game table, with a rack that is full.
func benchmarkPlay(b *testing.B, melded bool, play []string) {
	g := position{
		racks:  []string{"r10b k11b k12b k13b b04b b09b p05b p08b r12b r04b k06b k08b p12b j1", "r13b"},
		table:  midGameTable(),
		melded: []bool{melded, true},
	}.build(b)
	wanted := mustTable(b, play...)

	// Play leaves the old table alone, but takes the tiles out of the rack in
	// place. So only the rack needs a copy to start again.
	start, tiles := *g, slices.Clone(g.seats[0].rack)
	seat := &g.seats[0]
	b.ReportAllocs()
	for b.Loop() {
		if err := g.Play(0, wanted); err != nil {
			b.Fatal(err)
		}
		*g = start
		seat.rack = append(seat.rack[:0], tiles...)
		seat.melded = melded
	}
}
