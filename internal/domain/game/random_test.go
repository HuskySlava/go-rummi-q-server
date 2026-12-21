package game

import (
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"
)

// maxRandomMoves is far above what a random game needs.
const maxRandomMoves = 2000

func TestRandomGames(t *testing.T) {
	plays := 0
	refused := make(map[Code]int)
	for seed := range uint64(300) {
		playRandomGame(t, seed, func(g *Game, code Code) {
			if code != "" {
				refused[code]++
			} else if last, _ := g.Last(); last.Action == ActionPlay {
				plays++
			}
		})
		if t.Failed() {
			t.Fatalf("stopped at seed %d", seed)
		}
	}

	// Without these the games would prove little.
	if plays < 300 {
		t.Errorf("only %d accepted plays", plays)
	}
	for _, code := range allCodes {
		if refused[code] == 0 {
			t.Errorf("no move was refused with %s", code)
		}
	}
}

func TestSeededGameIsRepeatable(t *testing.T) {
	record := func(seed uint64) []*Game {
		var states []*Game
		playRandomGame(t, seed, func(g *Game, _ Code) { states = append(states, clone(g)) })
		return states
	}
	for seed := range uint64(5) {
		if !reflect.DeepEqual(record(seed), record(seed)) {
			t.Errorf("seed %d gave two different games", seed)
		}
	}
}

// playRandomGame plays one game to its end and checks it after every move. It
// calls observe with the code of a refused move, or "" for an accepted one.
func playRandomGame(t *testing.T, seed uint64, observe func(*Game, Code)) {
	t.Helper()
	r := rand.New(rand.NewPCG(seed, 7))
	seats := r.Perm(4)[:2+r.IntN(3)]
	g := mustNew(t, seats, seed)

	for range maxRandomMoves {
		if r.IntN(4) == 0 {
			move, code := illegalMove(g, r)
			checkRefused(t, g, code, move)
			observe(g, code)
			continue
		}

		if err := legalMove(g, r)(); err != nil {
			t.Fatalf("seed %d: a legal move was refused: %v", seed, err)
		}
		mustCheck(t, g)
		observe(g, "")
		if result, ok := g.Result(); ok {
			sum := 0
			for _, s := range result.Scores {
				sum += s.Score
			}
			if sum != 0 {
				t.Errorf("seed %d: the scores add up to %d, want 0", seed, sum)
			}
			return
		}
	}
	t.Fatalf("seed %d: no end after %d moves", seed, maxRandomMoves)
}

// legalMove picks a play most of the time there is one, else a draw or timeout.
func legalMove(g *Game, r *rand.Rand) func() error {
	seat := g.TurnSeat()
	table, rack := g.Table(), g.Rack(seat)
	melds := rackMelds(rack, r)

	var tables [][][]Tile
	if !g.Melded(seat) {
		if meldsValue(melds) >= 30 {
			tables = append(tables, slices.Concat(table, melds))
		}
	} else {
		if len(melds) > 0 {
			some := melds[:1+r.IntN(len(melds))]
			tables = append(tables, slices.Concat(table, some))
		}
		if extended, ok := extendMeld(table, rack); ok {
			tables = append(tables, extended)
		}
		if split, ok := splitRun(table, rack); ok {
			tables = append(tables, split)
		}
	}

	if len(tables) > 0 && r.IntN(10) > 0 {
		wanted := tables[r.IntN(len(tables))]
		return func() error { return g.Play(seat, wanted) }
	}
	if r.IntN(4) == 0 {
		return func() error { g.Timeout(); return nil }
	}
	return func() error { return g.Draw(seat) }
}

// illegalMove picks a move that must be refused, and the code to expect.
func illegalMove(g *Game, r *rand.Rand) (func() error, Code) {
	seat := g.TurnSeat()
	seats := g.Seats()
	other := seats[(slices.Index(seats, seat)+1)%len(seats)]
	table, rack := g.Table(), g.Rack(seat)
	tile := rack[r.IntN(len(rack))]
	play := func(wanted [][]Tile) func() error {
		return func() error { return g.Play(seat, wanted) }
	}

	switch r.IntN(8) {
	case 0:
		return play(append(table, []Tile{tile, tile})), CodeDuplicateTile
	case 1:
		if len(table) > 0 {
			i := r.IntN(len(table))
			j := r.IntN(len(table[i]))
			table[i] = slices.Delete(table[i], j, j+1)
			return play(table), CodeTableTilesMissing
		}
	case 2:
		return play(append(table, g.Rack(other)[:1])), CodeTilesNotOwned
	case 3:
		return play(table), CodeNoTilePlayed
	case 4:
		return play(append(table, []Tile{tile})), CodeMeldInvalid
	case 5:
		melds := rackMelds(rack, r)
		if !g.Melded(seat) && len(melds) > 0 && meldsValue(melds) < 30 {
			return play(append(table, melds...)), CodeInitialMeldTooLow
		}
	case 6:
		if extended, ok := extendMeld(table, rack); ok && !g.Melded(seat) {
			return play(extended), CodeInitialMeldTouchesTable
		}
	case 7:
		return func() error { return g.Draw(other) }, CodeNotYourTurn
	}
	// The picked fault is not possible right now.
	return func() error { return g.Play(other, table) }, CodeNotYourTurn
}

func meldsValue(melds [][]Tile) int {
	total := 0
	for _, m := range melds {
		_, value := Classify(m)
		total += value
	}
	return total
}

// rackMelds returns melds that can be laid from the rack together, in random
// order. It is simple and misses some. It must not range over a map, or the
// games would not be repeatable.
func rackMelds(rack []Tile, r *rand.Rand) [][]Tile {
	colors := []Color{ColorRed, ColorBlue, ColorBlack, ColorPurple}
	var have [4][maxNumber + 2]*Tile // one copy of each, with a gap at both ends
	var joker *Tile
	for i, t := range rack {
		if t.IsJoker() {
			joker = &rack[i]
		} else {
			have[slices.Index(colors, t.Color())][t.Number()] = &rack[i]
		}
	}

	var found [][]Tile
	add := func(m []Tile) {
		if len(m) == 2 && joker != nil {
			m = append(m, *joker)
			if !Meld(m).Valid() { // 12 13 joker
				m = []Tile{m[2], m[0], m[1]}
			}
		}
		if len(m) >= 3 {
			found = append(found, m)
		}
	}
	for color := range colors {
		var run []Tile
		for number := 1; number <= maxNumber+1; number++ {
			if t := have[color][number]; t != nil {
				run = append(run, *t)
				continue
			}
			add(run)
			run = nil
		}
	}
	for number := 1; number <= maxNumber; number++ {
		var group []Tile
		for color := range colors {
			if t := have[color][number]; t != nil {
				group = append(group, *t)
			}
		}
		add(group)
	}

	r.Shuffle(len(found), func(i, j int) { found[i], found[j] = found[j], found[i] })
	var melds [][]Tile
	used := make(map[Tile]bool)
	for _, m := range found {
		if slices.ContainsFunc(m, func(t Tile) bool { return used[t] }) {
			continue
		}
		for _, t := range m {
			used[t] = true
		}
		melds = append(melds, m)
	}
	return melds
}

// extendMeld returns the table with one rack tile added to an end of a meld.
func extendMeld(table [][]Tile, rack []Tile) ([][]Tile, bool) {
	for i, m := range table {
		for _, t := range rack {
			for _, longer := range [][]Tile{slices.Concat(m, []Tile{t}), slices.Concat([]Tile{t}, m)} {
				if Meld(longer).Valid() {
					wanted := slices.Clone(table)
					wanted[i] = longer
					return wanted, true
				}
			}
		}
	}
	return nil, false
}

// splitRun returns the table with a long run cut in two by a rack tile, such as
// 3 4 5 and 5 6 7.
func splitRun(table [][]Tile, rack []Tile) ([][]Tile, bool) {
	for i, m := range table {
		for cut := 2; cut <= len(m)-3; cut++ {
			for _, t := range rack {
				left := slices.Concat(m[:cut], []Tile{t})
				if Meld(left).Valid() && Meld(m[cut:]).Valid() {
					wanted := slices.Clone(table)
					wanted[i] = left
					return append(wanted, m[cut:]), true
				}
			}
		}
	}
	return nil, false
}
