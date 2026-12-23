package game

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"
)

// position describes a game in progress. Tiles are ids separated by spaces.
type position struct {
	seats  []int // 0, 1, ... if nil
	racks  []string
	table  []string
	melded []bool // all false if nil
	turn   int    // index in seats

	// emptyPool puts the unused tiles on the table as one list, which is no
	// valid meld. Without it they are the pool.
	emptyPool bool
}

func (p position) build(t testing.TB) *Game {
	t.Helper()
	g := &Game{opts: standardOptions(), turn: p.turn, table: mustTable(t, p.table...)}
	for i, ids := range p.racks {
		s := seatState{seat: i, rack: mustMeld(t, ids)}
		if p.seats != nil {
			s.seat = p.seats[i]
		}
		if p.melded != nil {
			s.melded = p.melded[i]
		}
		g.seats = append(g.seats, s)
	}

	used := slices.Concat(g.table...)
	for _, s := range g.seats {
		used = append(used, s.rack...)
	}
	rest := slices.DeleteFunc(NewPool(), func(t Tile) bool { return slices.Contains(used, t) })
	if p.emptyPool {
		g.table = append(g.table, rest)
	} else {
		g.pool = rest
	}
	mustCheck(t, g)
	return g
}

func mustTable(t testing.TB, melds ...string) [][]Tile {
	t.Helper()
	table := make([][]Tile, len(melds))
	for i, ids := range melds {
		table[i] = mustMeld(t, ids)
	}
	return table
}

func mustCheck(t testing.TB, g *Game) {
	t.Helper()
	if err := g.check(); err != nil {
		t.Fatalf("check() error: %v", err)
	}
}

func mustPlay(t *testing.T, g *Game, seat int, melds ...string) {
	t.Helper()
	if err := g.Play(seat, mustTable(t, melds...)); err != nil {
		t.Fatalf("Play(%d, %v) error: %v", seat, melds, err)
	}
	mustCheck(t, g)
}

func mustDraw(t *testing.T, g *Game, seat int) {
	t.Helper()
	if err := g.Draw(seat); err != nil {
		t.Fatalf("Draw(%d) error: %v", seat, err)
	}
	mustCheck(t, g)
}

// clone returns a deep copy. slices.Clone keeps nil and empty apart.
func clone(g *Game) *Game {
	c := *g
	c.pool = slices.Clone(g.pool)
	c.table = slices.Clone(g.table)
	for i, m := range c.table {
		c.table[i] = slices.Clone(m)
	}
	c.seats = slices.Clone(g.seats)
	for i, s := range c.seats {
		c.seats[i].rack = slices.Clone(s.rack)
	}
	if g.last != nil {
		last := *g.last
		last.Tiles = slices.Clone(last.Tiles)
		c.last = &last
	}
	if g.result != nil {
		result := *g.result
		result.Scores = slices.Clone(result.Scores)
		c.result = &result
	}
	return &c
}

// checkRefused fails unless move returns the code and leaves the game alone.
func checkRefused(t *testing.T, g *Game, want Code, move func() error) {
	t.Helper()
	before := clone(g)
	err := move()
	var refused *PlayError
	if !errors.As(err, &refused) {
		t.Fatalf("got error %v, want a *PlayError with code %s", err, want)
	}
	if refused.Code != want {
		t.Errorf("got code %s, want %s", refused.Code, want)
	}
	if !reflect.DeepEqual(g, before) {
		t.Errorf("the refused move changed the game from %+v to %+v", before, g)
	}
	mustCheck(t, g)
}

func checkLast(t *testing.T, g *Game, seat int, action Action, tiles string) {
	t.Helper()
	last, ok := g.Last()
	if !ok || last.Seat != seat || last.Action != action || !slices.Equal(last.Tiles, mustMeld(t, tiles)) {
		t.Errorf("Last() = %+v, %v, want seat %d, %s, tiles [%s]", last, ok, seat, action, tiles)
	}
}

func checkResult(t *testing.T, g *Game, want Result) {
	t.Helper()
	got, ok := g.Result()
	if !ok || !reflect.DeepEqual(got, want) {
		t.Errorf("Result() = %+v, %v, want %+v", got, ok, want)
	}
}

func newRand(seed uint64) *rand.Rand { return rand.New(rand.NewPCG(seed, 0)) }

func mustNew(t *testing.T, seats []int, seed uint64) *Game {
	t.Helper()
	g, err := New(seats, newRand(seed))
	if err != nil {
		t.Fatalf("New(%v) error: %v", seats, err)
	}
	mustCheck(t, g)
	return g
}

func TestNew(t *testing.T) {
	for _, seats := range [][]int{{0, 1}, {0, 2, 3}, {0, 1, 2, 3}} {
		t.Run(fmt.Sprint(seats), func(t *testing.T) {
			g := mustNew(t, seats, 1)
			if got := g.Seats(); !slices.Equal(got, seats) {
				t.Errorf("Seats() = %v, want %v", got, seats)
			}
			for _, seat := range seats {
				if len(g.Rack(seat)) != 14 || g.TileCount(seat) != 14 {
					t.Errorf("seat %d has %d tiles and count %d, want 14", seat, len(g.Rack(seat)), g.TileCount(seat))
				}
				if g.Melded(seat) {
					t.Errorf("seat %d has melded", seat)
				}
			}
			if got, want := g.PoolSize(), 106-14*len(seats); got != want {
				t.Errorf("PoolSize() = %d, want %d", got, want)
			}
			if len(g.Table()) != 0 {
				t.Errorf("Table() = %v, want none", g.Table())
			}
			if last, ok := g.Last(); ok {
				t.Errorf("Last() = %+v before the first move", last)
			}
			if result, ok := g.Result(); ok {
				t.Errorf("Result() = %+v before the end", result)
			}
		})
	}
}

func TestNewPicksEverySeatToStart(t *testing.T) {
	first := make(map[int]int)
	for seed := range uint64(100) {
		first[mustNew(t, []int{0, 2, 3}, seed).TurnSeat()]++
	}
	if len(first) != 3 || first[0] == 0 || first[2] == 0 || first[3] == 0 {
		t.Errorf("first seats = %v, want each of 0, 2 and 3", first)
	}
}

func TestNewErrors(t *testing.T) {
	tests := []struct {
		name  string
		seats []int
		r     *rand.Rand
	}{
		{"no seats", nil, newRand(1)},
		{"1 seat", []int{0}, newRand(1)},
		{"5 seats", []int{0, 1, 2, 3, 4}, newRand(1)},
		{"repeated seat", []int{2, 0, 2}, newRand(1)},
		{"negative seat", []int{0, -1}, newRand(1)},
		{"no random source", []int{0, 1}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if g, err := New(tt.seats, tt.r); err == nil || g != nil {
				t.Errorf("New() = %v, %v, want nil and an error", g, err)
			}
		})
	}
}

func TestPlayRefused(t *testing.T) {
	// Seat 0 is to move and has not melded, unless the case says so.
	const group = "r07a b07a k07a"
	racks := []string{"p07a r01a r02a r03a r10a r11a r12a k05a", "p13a p12a"}
	tests := []struct {
		name   string
		seat   int
		melded bool
		play   []string
		want   Code
	}{
		{"out of turn", 1, true, []string{group, "p13a"}, CodeNotYourTurn},
		{"unknown seat", 7, true, []string{group, "r10a r11a r12a"}, CodeNotYourTurn},
		{"negative seat", -1, true, []string{group}, CodeNotYourTurn},
		{"tile twice in a meld", 0, true, []string{group, "r10a r10a r11a"}, CodeDuplicateTile},
		{"tile twice across melds", 0, true, []string{group + " p07a", "p07a r10a r11a"}, CodeDuplicateTile},
		{"table tile twice", 0, true, []string{group, group}, CodeDuplicateTile},
		{"table tile taken", 0, true, []string{"r07a b07a p07a"}, CodeTableTilesMissing},
		{"table meld taken", 0, true, []string{"r10a r11a r12a"}, CodeTableTilesMissing},
		{"nothing at all", 0, true, nil, CodeTableTilesMissing},
		{"tile of another player", 0, true, []string{group, "p13a r12a r11a"}, CodeTilesNotOwned},
		{"tile from the pool", 0, true, []string{group + " p07b"}, CodeTilesNotOwned},
		{"unchanged table", 0, true, []string{group}, CodeNoTilePlayed},
		{"only rearranged", 0, true, []string{"k07a b07a r07a"}, CodeNoTilePlayed},
		{"invalid new meld", 0, true, []string{group, "r10a r11a"}, CodeMeldInvalid},
		{"invalid old meld", 0, true, []string{group + " r10a"}, CodeMeldInvalid},
		{"empty meld", 0, true, []string{group + " p07a", ""}, CodeMeldInvalid},
		{"initial meld on the table", 0, false, []string{group + " p07a", "r10a r11a r12a"}, CodeInitialMeldTouchesTable},
		{"initial meld too low", 0, false, []string{group, "r01a r02a r03a"}, CodeInitialMeldTooLow},

		// Two faults at once: the first check wins.
		{"wrong turn, duplicate", 1, true, []string{group, "p13a p13a"}, CodeNotYourTurn},
		{"duplicate, missing", 0, true, []string{"r07a r07a b07a"}, CodeDuplicateTile},
		{"missing, not owned", 0, true, []string{"r07a b07a", "p13a"}, CodeTableTilesMissing},
		{"not owned, invalid", 0, true, []string{group, "p13a"}, CodeTilesNotOwned},
		{"no new tile, invalid", 0, true, []string{"r07a b07a", "k07a"}, CodeNoTilePlayed},
		{"invalid, touched table", 0, false, []string{"r07a b07a", "k07a r10a"}, CodeMeldInvalid},
		{"touched table, too low", 0, false, []string{group + " p07a"}, CodeInitialMeldTouchesTable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := position{racks: racks, table: []string{group}, melded: []bool{tt.melded, true}}.build(t)
			table := mustTable(t, tt.play...)
			checkRefused(t, g, tt.want, func() error { return g.Play(tt.seat, table) })
		})
	}

	t.Run("zero tile", func(t *testing.T) {
		g := position{racks: racks}.build(t)
		checkRefused(t, g, CodeTilesNotOwned, func() error { return g.Play(0, [][]Tile{{Tile{}}}) })
	})
	t.Run("draw out of turn", func(t *testing.T) {
		g := position{racks: racks}.build(t)
		checkRefused(t, g, CodeNotYourTurn, func() error { return g.Draw(1) })
		checkRefused(t, g, CodeNotYourTurn, func() error { return g.Draw(7) })
	})
}

func TestCheckArrangement(t *testing.T) {
	const group = "r07a b07a k07a"
	racks := []string{"p07a r01a r02a j1", "p13a p12a"}
	tests := []struct {
		name  string
		seat  int
		table []string
		want  Code // empty if accepted
	}{
		{"unchanged table", 0, []string{group}, ""},
		{"own tiles added", 0, []string{group + " p07a", "r01a r02a"}, ""},
		{"only rearranged", 0, []string{"k07a r07a", "b07a"}, ""},
		{"invalid melds", 0, []string{"r07a r01a j1", "k07a b07a"}, ""},
		{"meld of 1 tile", 0, []string{group, "r01a"}, ""},
		{"whole rack", 0, []string{group, racks[0]}, ""},

		{"out of turn", 1, []string{group, "p13a"}, CodeNotYourTurn},
		{"unknown seat", 7, []string{group}, CodeNotYourTurn},
		{"own tile twice", 0, []string{group, "r01a", "r01a"}, CodeDuplicateTile},
		{"table tile twice", 0, []string{group + " r07a"}, CodeDuplicateTile},
		{"table tile missing", 0, []string{"r07a b07a"}, CodeTableTilesMissing},
		{"nothing at all", 0, nil, CodeTableTilesMissing},
		{"tile of another player", 0, []string{group, "p13a"}, CodeTilesNotOwned},
		{"tile from the pool", 0, []string{group, "k01a"}, CodeTilesNotOwned},
		{"empty meld", 0, []string{group, ""}, CodeMeldInvalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := position{racks: racks, table: []string{group}}.build(t)
			table := mustTable(t, tt.table...)
			if tt.want != "" {
				checkRefused(t, g, tt.want, func() error { return g.CheckArrangement(tt.seat, table) })
				return
			}
			before := clone(g)
			if err := g.CheckArrangement(tt.seat, table); err != nil {
				t.Errorf("CheckArrangement() error: %v", err)
			}
			if !reflect.DeepEqual(g, before) {
				t.Errorf("the check changed the game from %+v to %+v", before, g)
			}
		})
	}

	t.Run("empty table", func(t *testing.T) {
		g := position{racks: racks}.build(t)
		if err := g.CheckArrangement(0, nil); err != nil {
			t.Errorf("CheckArrangement() error: %v", err)
		}
	})
	t.Run("zero tile", func(t *testing.T) {
		g := position{racks: racks}.build(t)
		checkRefused(t, g, CodeTilesNotOwned, func() error { return g.CheckArrangement(0, [][]Tile{{Tile{}}}) })
	})
	t.Run("after the end", func(t *testing.T) {
		g := position{racks: []string{"r09a r10a r11a", "k02b"}}.build(t)
		mustPlay(t, g, 0, "r09a r10a r11a")
		checkRefused(t, g, CodeNotYourTurn, func() error { return g.CheckArrangement(0, g.Table()) })
	})
}

func TestPlayErrorMessages(t *testing.T) {
	seen := make(map[string]Code)
	for _, code := range allCodes {
		message := (&PlayError{Code: code}).Error()
		if other, ok := seen[message]; ok || message == (&PlayError{}).Error() {
			t.Errorf("%s has no message of its own: %q (%s)", code, message, other)
		}
		seen[message] = code
	}
}

var allCodes = []Code{
	CodeNotYourTurn, CodeDuplicateTile, CodeTableTilesMissing, CodeTilesNotOwned,
	CodeNoTilePlayed, CodeMeldInvalid, CodeInitialMeldTouchesTable, CodeInitialMeldTooLow,
}

func TestInitialMeld(t *testing.T) {
	const (
		kings = "r13a b13a k13a"
		low   = "p01a p02a p03a"
		tens  = "r10a b10a k10a"
	)
	tests := []struct {
		name  string
		table []string
		rack  string
		play  []string
		want  Code // empty if accepted
	}{
		{"29", nil, "r03a b03a k03a r05a b05a k05a p05a", []string{"r03a b03a k03a", "r05a b05a k05a p05a"}, CodeInitialMeldTooLow},
		{"29 next to a high meld", []string{kings}, "r03a b03a k03a r05a b05a k05a p05a", []string{kings, "r03a b03a k03a", "r05a b05a k05a p05a"}, CodeInitialMeldTooLow},
		{"30", nil, "r03a b03a k03a r06a r07a r08a", []string{"r03a b03a k03a", "r06a r07a r08a"}, ""},
		{"30 with a joker", nil, "r09a j1 r11a", []string{"r09a j1 r11a"}, ""},
		{"27 with a joker", nil, "r08a j1 r10a", []string{"r08a j1 r10a"}, CodeInitialMeldTooLow},
		{"old melds in another order", []string{kings, low}, tens, []string{low, tens, kings}, ""},
		{"old group reordered", []string{kings}, tens, []string{"b13a r13a k13a", tens}, CodeInitialMeldTouchesTable},
		{"old group reordered after the first tile", []string{kings}, tens, []string{"r13a k13a b13a", tens}, CodeInitialMeldTouchesTable},
		{"old run extended", []string{low}, tens + " p04a", []string{low + " p04a", tens}, CodeInitialMeldTouchesTable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// The k01b stays in the rack, so the game goes on.
			g := position{racks: []string{tt.rack + " k01b", "k02b"}, table: tt.table}.build(t)
			table := mustTable(t, tt.play...)
			if tt.want != "" {
				checkRefused(t, g, tt.want, func() error { return g.Play(0, table) })
				return
			}
			mustPlay(t, g, 0, tt.play...)
			if !g.Melded(0) || g.Melded(1) {
				t.Errorf("Melded() = %v, %v, want true, false", g.Melded(0), g.Melded(1))
			}
			if !reflect.DeepEqual(g.Table(), table) {
				t.Errorf("Table() = %v, want %v", g.Table(), table)
			}
			if got := g.Rack(0); !slices.Equal(got, mustMeld(t, "k01b")) {
				t.Errorf("Rack(0) = %v, want k01b", got)
			}
			if g.TurnSeat() != 1 {
				t.Errorf("TurnSeat() = %d, want 1", g.TurnSeat())
			}
		})
	}
}

func TestPlayAfterTheInitialMeld(t *testing.T) {
	g := position{racks: []string{"b01a r09a r10a k05a r11a r12a b02a b03a", "k02b"}}.build(t)
	mustPlay(t, g, 0, "r09a r10a r11a")
	checkLast(t, g, 0, ActionPlay, "r09a r10a r11a")
	if got := g.Rack(0); !slices.Equal(got, mustMeld(t, "b01a k05a r12a b02a b03a")) {
		t.Errorf("Rack(0) = %v, want the order kept", got)
	}
	mustDraw(t, g, 1)
	mustPlay(t, g, 0, "b01a b02a b03a", "r09a r10a r11a r12a")
	checkLast(t, g, 0, ActionPlay, "b01a b02a b03a r12a")
}

func TestPlayFreesAJoker(t *testing.T) {
	play := []string{"r05a r06a r07a", "b10a b11a j1"}
	build := func(melded bool) *Game {
		return position{
			racks:  []string{"r06a b10a b11a k01a", "k02b"},
			table:  []string{"r05a j1 r07a"},
			melded: []bool{melded, false},
		}.build(t)
	}

	g := build(true)
	mustPlay(t, g, 0, play...)
	checkLast(t, g, 0, ActionPlay, "r06a b10a b11a")

	g = build(false)
	checkRefused(t, g, CodeInitialMeldTouchesTable, func() error { return g.Play(0, mustTable(t, play...)) })
}

func TestEmptyRackWins(t *testing.T) {
	g := position{
		seats: []int{0, 2, 3},
		racks: []string{"j1 r05a", "r09a r10a r11a", "k01a k02a"},
		turn:  1,
	}.build(t)
	mustPlay(t, g, 2, "r09a r10a r11a")

	checkResult(t, g, Result{Winner: 2, Reason: ReasonRackEmpty, Scores: []Score{{0, -35}, {2, 38}, {3, -3}}})
	checkLast(t, g, 2, ActionPlay, "r09a r10a r11a")
	if g.TurnSeat() != 2 || g.TileCount(2) != 0 {
		t.Errorf("TurnSeat() = %d with %d tiles, want 2 with 0", g.TurnSeat(), g.TileCount(2))
	}

	for _, seat := range g.Seats() {
		checkRefused(t, g, CodeNotYourTurn, func() error { return g.Draw(seat) })
		checkRefused(t, g, CodeNotYourTurn, func() error { return g.Play(seat, g.Table()) })
	}
	before := clone(g)
	g.Timeout()
	if !reflect.DeepEqual(g, before) {
		t.Error("Timeout() after the end changed the game")
	}
}

func TestPoolRunsDry(t *testing.T) {
	g := mustNew(t, []int{0, 1}, 1)
	for left := 77; left >= 0; left-- {
		seat := g.TurnSeat()
		count := g.TileCount(seat)
		mustDraw(t, g, seat)
		if g.PoolSize() != left || g.TileCount(seat) != count+1 {
			t.Fatalf("pool %d, rack %d, want %d and %d", g.PoolSize(), g.TileCount(seat), left, count+1)
		}
		checkLast(t, g, seat, ActionDraw, "")
	}

	seat := g.TurnSeat()
	mustDraw(t, g, seat)
	checkLast(t, g, seat, ActionPass, "")
	if _, ok := g.Result(); ok {
		t.Fatal("the game ended after one pass")
	}
	seat = g.TurnSeat()
	mustDraw(t, g, seat)
	checkLast(t, g, seat, ActionPass, "")
	if result, ok := g.Result(); !ok || result.Reason != ReasonPoolEmpty {
		t.Errorf("Result() = %+v, %v, want %s", result, ok, ReasonPoolEmpty)
	}
	if g.TurnSeat() != seat {
		t.Errorf("TurnSeat() = %d, want the last to move, %d", g.TurnSeat(), seat)
	}
}

func TestAllPassWinner(t *testing.T) {
	tests := []struct {
		name   string
		seats  []int
		racks  []string
		winner int
		scores []Score
	}{
		{"lowest sum", []int{0, 1}, []string{"j1", "r10a r10b b09a"}, 1, []Score{{0, -30}, {1, 30}}},
		{"tie, fewer tiles", []int{0, 1}, []string{"r05a r06a", "b11a"}, 1, []Score{{0, -11}, {1, 11}}},
		{"tie, lower seat", []int{0, 1}, []string{"r05a", "b05a"}, 0, []Score{{0, 5}, {1, -5}}},
		{"tie between the higher seats", []int{0, 2, 3}, []string{"j1", "r05a", "b05a"}, 2, []Score{{0, -30}, {2, 35}, {3, -5}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := position{seats: tt.seats, racks: tt.racks, emptyPool: true}.build(t)
			for _, seat := range tt.seats {
				if _, ok := g.Result(); ok {
					t.Fatalf("the game ended before seat %d passed", seat)
				}
				mustDraw(t, g, seat)
			}
			checkResult(t, g, Result{Winner: tt.winner, Reason: ReasonPoolEmpty, Scores: tt.scores})
		})
	}
}

func TestPlayResetsThePasses(t *testing.T) {
	// All 104 numbered tiles are in eight runs, but for two 13s in the racks.
	var table, after []string
	for _, color := range []string{"r", "b", "k", "p"} {
		for _, letter := range []string{"a", "b"} {
			run := ""
			for number := 1; number <= 12; number++ {
				run += fmt.Sprintf("%s%02d%s ", color, number, letter)
			}
			last := color + "13" + letter
			switch last {
			case "r13a":
				table, after = append(table, run), append(after, run)
			case "b13a":
				table, after = append(table, run), append(after, run+last)
			default:
				table, after = append(table, run+last), append(after, run+last)
			}
		}
	}
	g := position{racks: []string{"r13a j1", "b13a j2"}, table: table, melded: []bool{true, true}}.build(t)
	if g.PoolSize() != 0 {
		t.Fatalf("PoolSize() = %d, want 0", g.PoolSize())
	}

	mustDraw(t, g, 0)
	mustPlay(t, g, 1, after...)
	mustDraw(t, g, 0)
	if _, ok := g.Result(); ok {
		t.Fatal("the play did not reset the passes")
	}
	mustDraw(t, g, 1)
	checkResult(t, g, Result{Winner: 1, Reason: ReasonPoolEmpty, Scores: []Score{{0, -43}, {1, 43}}})
}

func TestTurnOrder(t *testing.T) {
	for _, seats := range [][]int{{0, 1}, {0, 2, 3}, {3, 0, 2}, {0, 1, 2, 3}} {
		t.Run(fmt.Sprint(seats), func(t *testing.T) {
			g := mustNew(t, seats, 1)
			order := slices.Sorted(slices.Values(seats))
			first := slices.Index(order, g.TurnSeat())
			if first < 0 {
				t.Fatalf("TurnSeat() = %d, not one of %v", g.TurnSeat(), seats)
			}
			for i := range 2 * len(order) {
				want := order[(first+i)%len(order)]
				if got := g.TurnSeat(); got != want {
					t.Fatalf("turn %d: TurnSeat() = %d, want %d", i, got, want)
				}
				mustDraw(t, g, want)
			}
		})
	}
}

func TestTimeout(t *testing.T) {
	t.Run("draws", func(t *testing.T) {
		g := position{racks: []string{"r01a", "r02a"}}.build(t)
		pool := g.PoolSize()
		g.Timeout()
		mustCheck(t, g)
		checkLast(t, g, 0, ActionTimeout, "")
		if g.TileCount(0) != 2 || g.PoolSize() != pool-1 || g.TurnSeat() != 1 {
			t.Errorf("rack %d, pool %d, turn %d, want 2, %d, 1", g.TileCount(0), g.PoolSize(), g.TurnSeat(), pool-1)
		}
	})
	t.Run("passes and ends the game", func(t *testing.T) {
		g := position{racks: []string{"r01a", "r02a"}, emptyPool: true}.build(t)
		g.Timeout()
		checkLast(t, g, 0, ActionTimeout, "")
		if g.TileCount(0) != 1 || g.TurnSeat() != 1 {
			t.Errorf("rack %d, turn %d, want 1, 1", g.TileCount(0), g.TurnSeat())
		}
		if _, ok := g.Result(); ok {
			t.Fatal("the game ended after one pass")
		}
		g.Timeout()
		mustCheck(t, g)
		checkLast(t, g, 1, ActionTimeout, "")
		checkResult(t, g, Result{Winner: 0, Reason: ReasonPoolEmpty, Scores: []Score{{0, 2}, {1, -2}}})
	})
}

func TestViewsOfAnUnknownSeat(t *testing.T) {
	g := mustNew(t, []int{0, 2}, 1)
	if g.Rack(1) != nil || g.TileCount(1) != 0 || g.Melded(1) {
		t.Errorf("seat 1 has rack %v, count %d, melded %v", g.Rack(1), g.TileCount(1), g.Melded(1))
	}
}

func TestIDViews(t *testing.T) {
	g := mustNew(t, []int{0, 2}, 1)
	if got := g.TableIDs(); got == nil || len(got) != 0 {
		t.Errorf("TableIDs() = %#v of an empty table, want an empty slice", got)
	}
	if got := g.RackIDs(1); got == nil || len(got) != 0 {
		t.Errorf("RackIDs(1) = %#v of an unknown seat, want an empty slice", got)
	}

	g = position{
		racks: []string{"r09a j1", ""},
		table: []string{"r05a r06a r07a", "k13a b13b p13a r13a", "b01a j2 b03b"},
	}.build(t)
	if got := g.RackIDs(1); got == nil || len(got) != 0 {
		t.Errorf("RackIDs(1) = %#v of an empty rack, want an empty slice", got)
	}
	ids := func(tiles []Tile) []string {
		var ids []string
		for _, tile := range tiles {
			ids = append(ids, tile.ID())
		}
		return ids
	}
	var table [][]string
	for _, m := range g.Table() {
		table = append(table, ids(m))
	}
	if got := g.TableIDs(); !reflect.DeepEqual(got, table) {
		t.Errorf("TableIDs() = %v, want %v", got, table)
	}
	if got, want := g.RackIDs(0), ids(g.Rack(0)); !slices.Equal(got, want) {
		t.Errorf("RackIDs(0) = %v, want %v", got, want)
	}

	before := clone(g)
	g.TableIDs()[0][0] = "changed"
	g.RackIDs(0)[0] = "changed"
	if !reflect.DeepEqual(g, before) || g.TableIDs()[0][0] != "r05a" || g.RackIDs(0)[0] != "r09a" {
		t.Error("changing the ids changed the game")
	}
}

// The melds of a view may share an array, but a longer one must not write into
// the next.
func TestTableMeldsAreApart(t *testing.T) {
	g := position{racks: []string{"r08a", "b01a"}, table: []string{"r05a r06a r07a", "k13a b13b p13a"}}.build(t)

	table, want := g.Table(), g.Table()
	_ = append(table[0], mustParse(t, "r08a"))
	if !reflect.DeepEqual(table, want) {
		t.Errorf("the table is %v after an append to the first meld, want %v", table, want)
	}

	ids, wantIDs := g.TableIDs(), g.TableIDs()
	_ = append(ids[0], "r08a")
	if !reflect.DeepEqual(ids, wantIDs) {
		t.Errorf("the ids are %v after an append to the first meld, want %v", ids, wantIDs)
	}
}

func TestGameSharesNoMemory(t *testing.T) {
	joker := mustParse(t, "j2")

	seats := []int{3, 0, 2}
	g := mustNew(t, seats, 1)
	if !slices.Equal(seats, []int{3, 0, 2}) {
		t.Errorf("New() changed its input to %v", seats)
	}
	before := clone(g)
	seats[0] = 9
	if !reflect.DeepEqual(g, before) {
		t.Error("changing the seats changed the game")
	}

	g = position{racks: []string{"r09a r10a r11a", "k02b"}}.build(t)
	table := mustTable(t, "r09a r10a r11a")
	if err := g.Play(0, table); err != nil {
		t.Fatalf("Play() error: %v", err)
	}
	before = clone(g)
	table[0][0] = joker
	table[0] = nil
	g.Table()[0][0] = joker
	g.Table()[0] = nil
	g.Rack(1)[0] = joker
	g.Seats()[0] = 9
	last, _ := g.Last()
	last.Tiles[0] = joker
	result, ok := g.Result()
	if !ok {
		t.Fatal("the game is not over")
	}
	result.Scores[0].Score = 999
	if !reflect.DeepEqual(g, before) {
		t.Errorf("changing the input or a view changed the game from %+v to %+v", before, g)
	}
}
