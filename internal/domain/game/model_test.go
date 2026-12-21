package game

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
)

// modelDepth is how many moves from the deal the model check looks ahead. The
// pool of the tiny game has 4 tiles, so 4 draws and 2 passes reach the end.
const modelDepth = 6

// modelOptions is a game of 20 tiles. Without jokers and with only 2 colours,
// every meld is a run.
func modelOptions() options {
	return options{colors: 2, numbers: 5, jokers: 0, rackSize: 8, minInitialMeld: 9}
}

// TestModel makes every possible move in every state that a tiny game can reach
// within modelDepth moves, and compares the outcome with rules of its own.
func TestModel(t *testing.T) {
	m := model{
		t:       t,
		runs:    allRuns(modelOptions()),
		refused: make(map[Code]int),
		ended:   make(map[Reason]int),
	}
	// Some deals have a hundred times more states than others. These are quick, and
	// together they have every outcome.
	for _, seed := range []uint64{0, 3, 10} {
		g, err := newGame([]int{0, 1}, newRand(seed), modelOptions())
		if err != nil {
			t.Fatalf("newGame() error: %v", err)
		}
		mustCheck(t, g)
		m.seen = make(map[string]int)
		m.explore(g, modelDepth)
	}

	t.Logf("%d states, %d plays, refused %v, ended %v", m.states, m.plays, m.refused, m.ended)
	// Without these the check would prove little.
	if m.plays < 10_000 {
		t.Errorf("only %d accepted plays", m.plays)
	}
	for _, code := range []Code{CodeInitialMeldTouchesTable, CodeInitialMeldTooLow} {
		if m.refused[code] == 0 {
			t.Errorf("no play was refused with %s", code)
		}
	}
	for _, reason := range []Reason{ReasonRackEmpty, ReasonPoolEmpty} {
		if m.ended[reason] == 0 {
			t.Errorf("no game ended with %s", reason)
		}
	}
}

type model struct {
	t    *testing.T
	runs []modelRun
	seen map[string]int // the depth left when the state was explored

	// What the check has met, to show that it proves something.
	states  int
	plays   int // accepted ones
	refused map[Code]int
	ended   map[Reason]int
}

// modelRun is a run of the tiny game.
type modelRun struct {
	tiles []Tile
	set   tileSet
	value int
}

// tileSet has one bit per tile index. The tiny game has none above 63.
type tileSet uint64

func setOf(tiles []Tile) tileSet {
	var s tileSet
	for _, t := range tiles {
		s |= 1 << t.index
	}
	return s
}

// allRuns returns every run there is, with each choice of copies. It must not use
// Classify: that is part of what the test checks.
func allRuns(o options) []modelRun {
	copies := make(map[string][]Tile) // by colour and number
	face := func(color, number int) string { return fmt.Sprint(color, number) }
	for i, t := range o.pool() {
		f := face(i/(o.numbers*copyCount), t.Number())
		copies[f] = append(copies[f], t)
	}

	var runs []modelRun
	var extend func(tiles []Tile, value, color, number int)
	extend = func(tiles []Tile, value, color, number int) {
		if len(tiles) >= 3 {
			runs = append(runs, modelRun{tiles: slices.Clone(tiles), set: setOf(tiles), value: value})
		}
		for _, t := range copies[face(color, number)] {
			extend(append(tiles, t), value+number, color, number+1)
		}
	}
	for color := range o.colors {
		for number := 1; number <= o.numbers; number++ {
			extend(nil, 0, color, number)
		}
	}
	return runs
}

// explore makes every move from a state, and from all states after it.
func (m *model) explore(g *Game, depth int) {
	m.t.Helper()
	key := modelKey(g)
	if left, ok := m.seen[key]; ok && left >= depth {
		return
	}
	m.seen[key] = depth
	m.states++

	if _, over := g.Result(); over {
		m.checkEnd(g)
		return
	}
	if depth == 0 {
		return
	}

	next := clone(g)
	if err := next.Draw(g.TurnSeat()); err != nil {
		m.t.Fatalf("Draw() error: %v", err)
	}
	m.checkMove(g, next)
	m.explore(next, depth-1)

	seat := &g.seats[g.turn]
	before := clone(g)
	for _, runs := range m.tables(g) {
		table := make([][]Tile, len(runs))
		for i, run := range runs {
			table[i] = run.tiles
		}
		want := m.expect(g, runs)
		if want != "" {
			err := g.Play(seat.seat, table)
			if refused, ok := err.(*PlayError); !ok || refused.Code != want {
				m.t.Fatalf("Play(%v) error = %v, want code %s; the game is %+v", table, err, want, before)
			}
			if !reflect.DeepEqual(g, before) {
				m.t.Fatalf("the refused play %v changed the game from %+v to %+v", table, before, g)
			}
			m.refused[want]++
			continue
		}

		next := clone(g)
		if err := next.Play(seat.seat, table); err != nil {
			m.t.Fatalf("Play(%v) error: %v; the game is %+v", table, err, before)
		}
		m.checkMove(g, next)
		m.plays++
		m.explore(next, depth-1)
	}
}

// tables returns every table that the seat can lay: runs of all the tiles on the
// table and at least one from the rack.
func (m *model) tables(g *Game) [][]modelRun {
	must := setOf(slices.Concat(g.table...))
	may := must | setOf(g.seats[g.turn].rack)
	runs := slices.DeleteFunc(slices.Clone(m.runs), func(r modelRun) bool { return r.set&^may != 0 })

	var tables [][]modelRun
	var add func(from int, table []modelRun, used tileSet)
	add = func(from int, table []modelRun, used tileSet) {
		if must&^used == 0 && used != must {
			tables = append(tables, slices.Clone(table))
		}
		for i := from; i < len(runs); i++ {
			if runs[i].set&used == 0 {
				add(i+1, append(table, runs[i]), used|runs[i].set)
			}
		}
	}
	add(0, nil, 0)
	return tables
}

// expect returns the code that must refuse the table, or "" if it is allowed. The
// tables have no other fault than an initial meld against the rules.
func (m *model) expect(g *Game, table []modelRun) Code {
	if g.seats[g.turn].melded {
		return ""
	}
	value := 0
	for _, run := range table {
		value += run.value
	}
	for _, old := range g.table {
		// A run has only one order, so the same tiles are the same meld.
		at := slices.IndexFunc(table, func(r modelRun) bool { return r.set == setOf(old) })
		if at < 0 {
			return CodeInitialMeldTouchesTable
		}
		value -= table[at].value
	}
	if value < g.opts.minInitialMeld {
		return CodeInitialMeldTooLow
	}
	return ""
}

// checkMove checks what must be true after every accepted move.
func (m *model) checkMove(before, after *Game) {
	m.t.Helper()
	mustCheck(m.t, after)
	for _, meld := range after.table {
		if !slices.ContainsFunc(m.runs, func(r modelRun) bool { return slices.Equal(r.tiles, meld) }) {
			m.t.Fatalf("meld %v is not a run", meld)
		}
	}
	for i, s := range before.seats {
		if s.melded && !after.seats[i].melded {
			m.t.Fatalf("seat %d has not melded any more", s.seat)
		}
	}
	want := (before.turn + 1) % len(before.seats)
	if _, over := after.Result(); over {
		want = before.turn
	}
	if after.turn != want {
		m.t.Fatalf("turn of seat %d after seat %d, want seat %d", after.turn, before.turn, want)
	}
}

// checkEnd checks the scores, and that nothing can move any more.
func (m *model) checkEnd(g *Game) {
	m.t.Helper()
	result, _ := g.Result()
	m.ended[result.Reason]++
	sum := 0
	for _, s := range result.Scores {
		sum += s.Score
	}
	if sum != 0 {
		m.t.Fatalf("the scores %v add up to %d, want 0", result.Scores, sum)
	}
	for _, s := range g.seats {
		checkRefused(m.t, g, CodeNotYourTurn, func() error { return g.Draw(s.seat) })
		checkRefused(m.t, g, CodeNotYourTurn, func() error { return g.Play(s.seat, append(g.Table(), s.rack)) })
	}
}

// modelKey is equal for states with the same future. The pool is always dealt in
// the same order, so its size is enough.
func modelKey(g *Game) string {
	melds := make([]tileSet, len(g.table))
	for i, m := range g.table {
		melds[i] = setOf(m)
	}
	slices.Sort(melds) // their order on the table has no meaning
	key := fmt.Sprint(melds, g.turn, g.passes, len(g.pool), g.result != nil)
	for _, s := range g.seats {
		key += fmt.Sprint(" ", setOf(s.rack), s.melded)
	}
	return key
}
