package game

import (
	"cmp"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
)

// minInitialMeld is what the first melds of a player must be worth in total.
const minInitialMeld = 30

// Action is what a player did in a turn.
type Action string

// The actions. ActionTimeout covers both a draw and a pass.
const (
	ActionPlay    Action = "play"
	ActionDraw    Action = "draw"
	ActionPass    Action = "pass"
	ActionTimeout Action = "timeout"
)

// Move is one finished turn. Tiles are the tiles put on the table, in table
// order. It is empty unless the action is ActionPlay: a drawn tile is secret.
type Move struct {
	Seat   int
	Action Action
	Tiles  []Tile
}

// Reason says how a game ended.
type Reason string

// The ways a game ends.
const (
	ReasonRackEmpty Reason = "rack_empty"
	ReasonPoolEmpty Reason = "pool_empty"
)

// Score is the final score of one seat.
type Score struct {
	Seat  int
	Score int
}

// Result is the outcome of a finished game. Scores are ordered by seat.
type Result struct {
	Winner int
	Reason Reason
	Scores []Score
}

// Game is one game between 2 to 4 seats. Use New to make one.
type Game struct {
	seats  []seatState // ascending by seat number
	table  [][]Tile
	pool   []Tile
	turn   int // index in seats; after the end, the seat that moved last
	passes int // passes in a row
	last   *Move
	result *Result // nil until the game is over
}

// seatState is what the game knows about one seat.
type seatState struct {
	seat   int
	rack   []Tile
	melded bool
}

// New shuffles the tiles, deals to the given seats and picks the one to start.
// The seats are 2 to 4 different seat numbers, in any order. The same seats and
// an equally seeded r give the same game; r is not kept.
func New(seats []int, r *rand.Rand) (*Game, error) {
	if r == nil {
		return nil, errors.New("start game: no random source")
	}
	order := slices.Sorted(slices.Values(seats))
	for i, seat := range order {
		if seat < 0 {
			return nil, fmt.Errorf("start game: negative seat %d", seat)
		}
		if i > 0 && seat == order[i-1] {
			return nil, fmt.Errorf("start game: seat %d is there twice", seat)
		}
	}

	pool := NewPool()
	Shuffle(pool, r)
	racks, rest, err := Deal(pool, len(order))
	if err != nil {
		return nil, fmt.Errorf("start game: %w", err)
	}

	g := &Game{pool: rest, turn: r.IntN(len(order))}
	for i, seat := range order {
		g.seats = append(g.seats, seatState{seat: seat, rack: racks[i]})
	}
	return g, nil
}

// ## Moves ##

// Play replaces the table with the one the player wants. A refused play returns
// a *PlayError and changes nothing.
func (g *Game) Play(seat int, table [][]Tile) error {
	if !g.isTurn(seat) {
		return &PlayError{CodeNotYourTurn}
	}
	s := &g.seats[g.turn]
	played, err := g.playedTiles(s.rack, table)
	if err != nil {
		return err
	}
	for _, m := range table {
		if !Meld(m).Valid() {
			return &PlayError{CodeMeldInvalid}
		}
	}
	if !s.melded {
		if err := g.checkInitialMeld(table); err != nil {
			return err
		}
	}

	g.table = cloneTable(table)
	s.rack = slices.DeleteFunc(s.rack, func(t Tile) bool { return slices.Contains(played, t) })
	s.melded = true
	g.passes = 0
	g.last = &Move{Seat: seat, Action: ActionPlay, Tiles: played}
	if len(s.rack) == 0 {
		g.finish(g.turn, ReasonRackEmpty)
		return nil
	}
	g.nextTurn()
	return nil
}

// Draw takes a tile from the pool, or passes when the pool is empty. A refused
// draw returns a *PlayError and changes nothing.
func (g *Game) Draw(seat int) error {
	if !g.isTurn(seat) {
		return &PlayError{CodeNotYourTurn}
	}
	action := ActionDraw
	if len(g.pool) == 0 {
		action = ActionPass
	}
	g.drawOrPass(action)
	return nil
}

// Timeout ends the current turn like Draw does. After the end of the game it
// does nothing.
func (g *Game) Timeout() {
	if g.result != nil {
		return
	}
	g.drawOrPass(ActionTimeout)
}

// ## Views ##

// Table returns a copy of the melds on the table.
func (g *Game) Table() [][]Tile { return cloneTable(g.table) }

// PoolSize returns how many tiles are left to draw.
func (g *Game) PoolSize() int { return len(g.pool) }

// Seats returns the seat numbers, ascending.
func (g *Game) Seats() []int {
	seats := make([]int, len(g.seats))
	for i, s := range g.seats {
		seats[i] = s.seat
	}
	return seats
}

// Rack returns a copy of the seat's rack, nil for an unknown seat. Only the
// owner may see it.
func (g *Game) Rack(seat int) []Tile {
	if s := g.find(seat); s != nil {
		return slices.Clone(s.rack)
	}
	return nil
}

// TileCount returns how many tiles the seat has in its rack.
func (g *Game) TileCount(seat int) int {
	if s := g.find(seat); s != nil {
		return len(s.rack)
	}
	return 0
}

// TurnSeat returns the seat whose turn it is. After the end of the game it is
// the seat that made the last move.
func (g *Game) TurnSeat() int { return g.seats[g.turn].seat }

// Melded reports whether the seat has made its initial meld.
func (g *Game) Melded(seat int) bool {
	s := g.find(seat)
	return s != nil && s.melded
}

// Last returns the previous move, and false before the first one.
func (g *Game) Last() (Move, bool) {
	if g.last == nil {
		return Move{}, false
	}
	move := *g.last
	move.Tiles = slices.Clone(move.Tiles)
	return move, true
}

// Result returns the outcome, and false while the game is still going.
func (g *Game) Result() (Result, bool) {
	if g.result == nil {
		return Result{}, false
	}
	result := *g.result
	result.Scores = slices.Clone(result.Scores)
	return result, true
}

// ## helpers ##

// isTurn reports whether the seat may move. After the end nobody may.
func (g *Game) isTurn(seat int) bool {
	return g.result == nil && g.seats[g.turn].seat == seat
}

// find returns the state of a seat, or nil if it is not in the game.
func (g *Game) find(seat int) *seatState {
	for i := range g.seats {
		if g.seats[i].seat == seat {
			return &g.seats[i]
		}
	}
	return nil
}

// playedTiles returns the tiles of the wanted table that come from the rack, in
// table order. It refuses a table that does not add up.
func (g *Game) playedTiles(rack []Tile, table [][]Tile) ([]Tile, error) {
	wanted := make(map[Tile]bool)
	for _, m := range table {
		for _, t := range m {
			if wanted[t] {
				return nil, &PlayError{CodeDuplicateTile}
			}
			wanted[t] = true
		}
	}

	old := make(map[Tile]bool)
	for _, m := range g.table {
		for _, t := range m {
			if !wanted[t] {
				return nil, &PlayError{CodeTableTilesMissing}
			}
			old[t] = true
		}
	}

	var played []Tile
	for _, m := range table {
		for _, t := range m {
			if old[t] {
				continue
			}
			if !slices.Contains(rack, t) {
				return nil, &PlayError{CodeTilesNotOwned}
			}
			played = append(played, t)
		}
	}
	if len(played) == 0 {
		return nil, &PlayError{CodeNoTilePlayed}
	}
	return played, nil
}

// checkInitialMeld applies the extra rules for a seat that has not melded. The
// wanted melds must be valid and hold no tile twice.
func (g *Game) checkInitialMeld(table [][]Tile) error {
	// No tile is there twice, so its first tile identifies a meld.
	added := make(map[Tile][]Tile, len(table))
	for _, m := range table {
		added[m[0]] = m
	}
	for _, m := range g.table {
		if !slices.Equal(added[m[0]], m) {
			return &PlayError{CodeInitialMeldTouchesTable}
		}
		delete(added, m[0])
	}

	total := 0
	for _, m := range added {
		_, value := Classify(m)
		total += value
	}
	if total < minInitialMeld {
		return &PlayError{CodeInitialMeldTooLow}
	}
	return nil
}

// drawOrPass ends the turn without a play and records it as the given action.
func (g *Game) drawOrPass(action Action) {
	s := &g.seats[g.turn]
	g.last = &Move{Seat: s.seat, Action: action}

	if top := len(g.pool) - 1; top >= 0 {
		s.rack = append(s.rack, g.pool[top])
		g.pool = g.pool[:top]
	} else {
		g.passes++
		if g.passes == len(g.seats) {
			g.finish(g.lowestRack(), ReasonPoolEmpty)
			return
		}
	}
	g.nextTurn()
}

// nextTurn passes the turn to the next seat, and from the highest to the lowest.
func (g *Game) nextTurn() {
	g.turn = (g.turn + 1) % len(g.seats)
}

// lowestRack returns the index of the seat with the lowest rack sum. A tie goes
// to fewer tiles, then to the lower seat.
func (g *Game) lowestRack() int {
	best := 0
	for i := range g.seats {
		a, b := g.seats[i].rack, g.seats[best].rack
		// The seats are ascending, so a full tie keeps the lower one.
		if cmp.Or(cmp.Compare(rackSum(a), rackSum(b)), cmp.Compare(len(a), len(b))) < 0 {
			best = i
		}
	}
	return best
}

// finish ends the game and scores it. winner is an index in seats.
func (g *Game) finish(winner int, reason Reason) {
	scores := make([]Score, len(g.seats))
	total := 0
	for i, s := range g.seats {
		scores[i].Seat = s.seat
		if i != winner {
			sum := rackSum(s.rack)
			scores[i].Score = -sum
			total += sum
		}
	}
	scores[winner].Score = total
	g.result = &Result{Winner: g.seats[winner].seat, Reason: reason, Scores: scores}
}

// check returns an error unless table, pool and racks together are the 106
// tiles, each once. It is there for tests.
func (g *Game) check() error {
	all := slices.Concat(g.table...)
	all = append(all, g.pool...)
	for _, s := range g.seats {
		all = append(all, s.rack...)
	}

	seen := make(map[Tile]bool, poolSize)
	for _, t := range all {
		if known, ok := tilesByID[t.id]; !ok || known != t {
			return fmt.Errorf("unknown tile %q", t.id)
		}
		if seen[t] {
			return fmt.Errorf("tile %v is there twice", t)
		}
		seen[t] = true
	}
	// All known and none twice, so the count alone shows that none is missing.
	if len(all) != poolSize {
		return fmt.Errorf("got %d tiles, want %d", len(all), poolSize)
	}
	return nil
}

func rackSum(rack []Tile) int {
	sum := 0
	for _, t := range rack {
		sum += t.Points()
	}
	return sum
}

func cloneTable(table [][]Tile) [][]Tile {
	clone := make([][]Tile, len(table))
	for i, m := range table {
		clone[i] = slices.Clone(m)
	}
	return clone
}
