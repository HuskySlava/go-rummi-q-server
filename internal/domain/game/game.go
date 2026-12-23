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
	opts   options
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
	return newGame(seats, r, standardOptions())
}

// newGame is New for a game of any size.
func newGame(seats []int, r *rand.Rand, opts options) (*Game, error) {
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

	pool := opts.pool()
	Shuffle(pool, r)
	racks, rest, err := deal(pool, len(order), opts.rackSize)
	if err != nil {
		return nil, fmt.Errorf("start game: %w", err)
	}

	g := &Game{opts: opts, pool: rest, turn: r.IntN(len(order))}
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
	if len(played) == 0 {
		return &PlayError{CodeNoTilePlayed}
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
	var gone [poolSize + 1]bool
	for _, t := range played {
		gone[t.index] = true
	}
	s.rack = slices.DeleteFunc(s.rack, func(t Tile) bool { return gone[t.index] })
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

// CheckArrangement checks a table that the player on turn is still arranging. It
// must hold every tile of the table once, and else only tiles of the seat's rack.
// Its melds need not be valid, but none may be empty. A refused table returns a
// *PlayError. The game never changes.
func (g *Game) CheckArrangement(seat int, table [][]Tile) error {
	if !g.isTurn(seat) {
		return &PlayError{CodeNotYourTurn}
	}
	for _, m := range table {
		if len(m) == 0 {
			return &PlayError{CodeMeldInvalid}
		}
	}
	_, err := g.playedTiles(g.seats[g.turn].rack, table)
	return err
}

// ## Views ##

// Table returns a copy of the melds on the table.
func (g *Game) Table() [][]Tile { return cloneTable(g.table) }

// TableIDs returns the melds on the table as tile ids. It is never nil.
func (g *Game) TableIDs() [][]string { return convertTable(g.table, Tile.ID) }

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

// RackIDs returns the seat's rack as tile ids. It is never nil, and empty for an
// unknown seat. Only the owner may see it.
func (g *Game) RackIDs(seat int) []string {
	s := g.find(seat)
	if s == nil {
		return []string{}
	}
	ids := make([]string, len(s.rack))
	for i, t := range s.rack {
		ids[i] = t.id
	}
	return ids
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
	// By tile index. The zero Tile has index 0, and is in no rack.
	var wanted, old, owned [poolSize + 1]bool
	count := 0 // of the tiles that are new on the table
	for _, m := range table {
		for _, t := range m {
			if wanted[t.index] {
				return nil, &PlayError{CodeDuplicateTile}
			}
			wanted[t.index] = true
			count++
		}
	}

	for _, m := range g.table {
		for _, t := range m {
			if !wanted[t.index] {
				return nil, &PlayError{CodeTableTilesMissing}
			}
			old[t.index] = true
			count--
		}
	}

	for _, t := range rack {
		owned[t.index] = true
	}
	played := make([]Tile, 0, count)
	for _, m := range table {
		for _, t := range m {
			if old[t.index] {
				continue
			}
			if !owned[t.index] {
				return nil, &PlayError{CodeTilesNotOwned}
			}
			played = append(played, t)
		}
	}
	return played, nil
}

// checkInitialMeld applies the extra rules for a seat that has not melded. The
// wanted melds must be valid and hold no tile twice.
func (g *Game) checkInitialMeld(table [][]Tile) error {
	// No tile is there twice, so its first tile identifies a meld. This holds the
	// place of the meld in table plus 1, by the index of that tile.
	var place [poolSize + 1]int
	for i, m := range table {
		place[m[0].index] = i + 1
	}
	for _, m := range g.table {
		at := &place[m[0].index]
		if *at == 0 || !slices.Equal(table[*at-1], m) {
			return &PlayError{CodeInitialMeldTouchesTable}
		}
		*at = 0 // what is left at the end is new
	}

	total := 0
	for _, m := range table {
		if place[m[0].index] != 0 {
			_, value := Classify(m)
			total += value
		}
	}
	if total < g.opts.minInitialMeld {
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

// check returns an error unless table, pool and racks together are the tiles of
// the game, 106 in a standard one, each once. It is there for tests.
func (g *Game) check() error {
	all := slices.Concat(g.table...)
	all = append(all, g.pool...)
	for _, s := range g.seats {
		all = append(all, s.rack...)
	}

	var seen [poolSize + 1]bool
	for _, t := range all {
		if known, ok := tilesByID[t.id]; !ok || known != t || !g.opts.has(t) {
			return fmt.Errorf("unknown tile %q", t.id)
		}
		if seen[t.index] {
			return fmt.Errorf("tile %v is there twice", t)
		}
		seen[t.index] = true
	}
	// All known and none twice, so the count alone shows that none is missing.
	if want := g.opts.size(); len(all) != want {
		return fmt.Errorf("got %d tiles, want %d", len(all), want)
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
	return convertTable(table, func(t Tile) Tile { return t })
}

// convertTable returns the melds with every tile converted. The melds share one
// array, but none has room to grow into the next.
func convertTable[T any](table [][]Tile, convert func(Tile) T) [][]T {
	count := 0
	for _, m := range table {
		count += len(m)
	}
	all := make([]T, 0, count)
	melds := make([][]T, len(table))
	for i, m := range table {
		start := len(all)
		for _, t := range m {
			all = append(all, convert(t))
		}
		melds[i] = all[start:len(all):len(all)]
	}
	return melds
}
