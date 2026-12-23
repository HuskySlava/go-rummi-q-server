package transport

import (
	"slices"
	"testing"
	"time"

	"go-rummi-q-server/internal/domain/game"
	"go-rummi-q-server/internal/domain/lobbies"
	"go-rummi-q-server/internal/gametest"
)

// These seeds deal the racks that the tests need. If one stops working because
// the random source is used differently, look for a new one: any seed will do for
// which the function after it reports true.
const (
	seedMidGame     = 2330 // newMidGame
	seedWorth29     = 2423 // meldsWorth 29 for the first player
	seedWorth30     = 15   // meldsWorth 30 for the first player
	seedSecondMelds = 1    // newSecondMeld
)

// mover makes a move, a draw if the table is nil, and returns the new states.
type mover func(seat int, table [][]string) []lobbies.State

// midGame is a position where both players have melded. Its plays are legal but
// for the one thing that each is named after.
type midGame struct {
	turn             int
	legal            [][]string // extends a meld with ownTile
	ownTile          string
	ownMeld          int        // the index of the longer meld in legal
	foreign, pool    [][]string // the tile is from the other rack or the pool
	unknown          [][]string
	dropped, swapped [][]string
}

// newMidGame plays three moves from the start of a game.
func newMidGame(t *testing.T, states []lobbies.State, move mover) (midGame, bool) {
	t.Helper()
	first := states[0].Game.TurnSeat
	p := midGame{turn: 1 - first}
	for _, seat := range []int{first, p.turn} {
		table, ok := gametest.NextPlay(t, states[seat].You.Rack, states[seat].Game.Table, false)
		if !ok {
			return p, false
		}
		states = move(seat, table)
	}
	if states[0].Result != nil {
		return p, false
	}
	states = move(first, nil)

	table, own, other := states[0].Game.Table, states[p.turn].You.Rack, states[first].You.Rack
	var hidden []string
	for _, tile := range game.NewPool() {
		hidden = append(hidden, tile.ID())
	}
	hidden = without(hidden, append(slices.Clone(table), own, other))

	var ok, okForeign, okPool bool
	p.legal, p.ownTile, p.ownMeld, ok = extend(table, own)
	p.foreign, _, _, okForeign = extend(table, other)
	p.pool, _, _, okPool = extend(table, hidden)
	if !ok || !okForeign || !okPool || p.ownTile[0] == 'j' {
		return p, false
	}

	p.unknown = slices.Clone(p.legal)
	last := len(p.unknown[p.ownMeld]) - 1
	p.unknown[p.ownMeld] = append(slices.Clone(p.unknown[p.ownMeld][:last]), p.ownTile[:3]+"c")

	for i, m := range table {
		if shorter := m[:len(m)-1]; p.dropped == nil && i != p.ownMeld && validMeld(shorter) {
			p.dropped = slices.Clone(p.legal)
			p.dropped[i] = shorter
		}
		for j, tile := range m {
			if twin := twinOf(tile); p.swapped == nil && slices.Contains(own, twin) {
				p.swapped = slices.Clone(table)
				p.swapped[i] = slices.Clone(m)
				p.swapped[i][j] = twin
			}
		}
	}
	return p, p.dropped != nil && p.swapped != nil
}

// twinOf returns the other tile with the same face.
func twinOf(tile string) string {
	last := len(tile) - 1
	return tile[:last] + map[byte]string{'a': "b", 'b': "a", '1': "2", '2': "1"}[tile[last]]
}

func startMidGame(t *testing.T) (*securityLobby, midGame) {
	t.Helper()
	l := newSecurityGame(t, seedMidGame)
	p, ok := newMidGame(t, l.states, l.move)
	if !ok {
		t.Fatal("seedMidGame no longer gives the position that this test needs")
	}
	return l, p
}

func TestCheatTiles(t *testing.T) {
	t.Parallel()
	t.Run("own tile", func(t *testing.T) { // shows that nothing else is wrong with the others
		t.Parallel()
		l, p := startMidGame(t)
		l.move(p.turn, p.legal)
		checkConserved(t, l.states)
	})

	tests := []struct {
		name   string
		table  func(midGame) [][]string
		detail string
	}{
		{"tile in another rack", func(p midGame) [][]string { return p.foreign }, "tiles_not_owned"},
		{"tile in the pool", func(p midGame) [][]string { return p.pool }, "tiles_not_owned"},
		{"tile that does not exist", func(p midGame) [][]string { return p.unknown }, "tiles_not_owned"},
		{"same tile twice in one meld", func(p midGame) [][]string {
			table := slices.Clone(p.legal)
			table[p.ownMeld] = append(slices.Clone(table[p.ownMeld]), p.ownTile)
			return table
		}, "duplicate_tile"},
		{"same tile in two melds", func(p midGame) [][]string {
			return append(slices.Clone(p.legal), p.legal[p.ownMeld])
		}, "duplicate_tile"},
		{"dropped table tile", func(p midGame) [][]string { return p.dropped }, "table_tiles_missing"},
		{"swapped for the same face", func(p midGame) [][]string { return p.swapped }, "table_tiles_missing"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			l, p := startMidGame(t)
			l.checkRefused(p.turn, playMessage(t, tt.table(p)), "invalid_play", tt.detail)
		})
	}

	t.Run("the answer does not tell where a tile is", func(t *testing.T) {
		t.Parallel()
		l, p := startMidGame(t)
		c := l.clients[p.turn]
		var answers []string
		for _, table := range [][][]string{p.foreign, p.pool, p.unknown} {
			c.sendText(playMessage(t, table))
			c.wantError("invalid_play", "tiles_not_owned")
			answers = append(answers, string(c.received[len(c.received)-1]))
		}
		if answers[0] != answers[1] || answers[0] != answers[2] {
			t.Errorf("the answers differ: %q", answers)
		}
	})
}

func TestCheatTurn(t *testing.T) {
	t.Parallel()
	t.Run("play out of turn", func(t *testing.T) {
		t.Parallel()
		l, p := startMidGame(t)
		l.checkRefused(1-p.turn, playMessage(t, p.foreign), "not_your_turn", "") // it's their own tile
	})
	t.Run("draw out of turn", func(t *testing.T) {
		t.Parallel()
		l, p := startMidGame(t)
		l.checkRefused(1-p.turn, jsonDraw, "not_your_turn", "")
	})
	t.Run("after the game finished", func(t *testing.T) {
		t.Parallel()
		l := newSecurityGame(t, anySeed)
		l.playToEnd()
		for seat, state := range l.states {
			l.clock.Advance(time.Second) // for the message limit
			table := append(slices.Clone(state.Game.Table), state.You.Rack)
			l.checkRefused(seat, playMessage(t, table), "not_your_turn", "")
			l.checkRefused(seat, jsonDraw, "not_your_turn", "")
		}
	})
}

func TestCheatArrange(t *testing.T) {
	t.Parallel()
	t.Run("own tile", func(t *testing.T) { // shows that nothing else is wrong with the others
		t.Parallel()
		l, p := startMidGame(t)
		before := l.views()
		l.clients[p.turn].sendText(arrangeMessage(t, p.legal))
		l.clients[1-p.turn].wantArranging(p.turn, p.legal)
		l.checkUnchanged(before)
		l.checkDraw()
	})

	tests := []struct {
		name  string
		table func(midGame) [][]string
	}{
		{"tile in another rack", func(p midGame) [][]string { return p.foreign }},
		{"tile in the pool", func(p midGame) [][]string { return p.pool }},
		{"tile that does not exist", func(p midGame) [][]string { return p.unknown }},
		{"same tile twice", func(p midGame) [][]string {
			return append(slices.Clone(p.legal), []string{p.ownTile})
		}},
		{"dropped table tile", func(p midGame) [][]string { return p.dropped }},
		{"swapped for the same face", func(p midGame) [][]string { return p.swapped }},
		{"empty meld", func(p midGame) [][]string { return append(slices.Clone(p.legal), []string{}) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			l, p := startMidGame(t)
			l.checkRefused(p.turn, arrangeMessage(t, tt.table(p)), codeBadRequest, "")
		})
	}
	t.Run("out of turn", func(t *testing.T) {
		t.Parallel()
		l, p := startMidGame(t)
		l.checkRefused(1-p.turn, arrangeMessage(t, p.foreign), "not_your_turn", "") // it's their own tile
	})
	t.Run("after the game finished", func(t *testing.T) {
		t.Parallel()
		l := newSecurityGame(t, anySeed)
		l.playToEnd()
		l.clock.Advance(time.Second) // for the message limit
		for seat, state := range l.states {
			l.checkRefused(seat, arrangeMessage(t, state.Game.Table), "not_your_turn", "")
		}
	})
	t.Run("the answer does not tell where a tile is", func(t *testing.T) {
		t.Parallel()
		l, p := startMidGame(t)
		c := l.clients[p.turn]
		var answers []string
		for _, table := range [][][]string{p.foreign, p.pool, p.unknown} {
			c.sendText(arrangeMessage(t, table))
			c.wantError(codeBadRequest, "")
			answers = append(answers, string(c.received[len(c.received)-1]))
		}
		if answers[0] != answers[1] || answers[0] != answers[2] {
			t.Errorf("the answers differ: %q", answers)
		}
	})
}

func TestCheatHost(t *testing.T) {
	t.Parallel()
	for name, message := range map[string]string{
		"start":      jsonStart,
		"add_bot":    `{"type": "add_bot"}`,
		"remove_bot": `{"type": "remove_bot", "seat": 2}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := newSecurityLobby(t, anySeed, "Ada", "Linus")
			l.act(0, jsonReady)
			l.act(1, jsonReady)
			l.act(0, `{"type": "add_bot"}`)
			l.checkRefused(1, message, "not_host", "")
			l.act(0, message) // the host may
		})
	}
	t.Run("rematch", func(t *testing.T) {
		t.Parallel()
		l := newSecurityGame(t, anySeed)
		l.playToEnd()
		l.clock.Advance(time.Second)
		l.checkRefused(1, `{"type": "rematch"}`, "not_host", "")
		l.act(0, `{"type": "rematch"}`)
	})
}

func TestCheatBeforeHello(t *testing.T) {
	t.Parallel()
	check := func(t *testing.T, l *securityLobby, message string) {
		t.Helper()
		l.clock.Advance(time.Second)
		before := l.views()
		c := l.open()
		c.sendText(message)
		c.wantUnauthorized()
		l.checkUnchanged(before)
	}
	for name, message := range map[string]string{
		"start":      jsonStart,
		"add_bot":    `{"type": "add_bot"}`,
		"remove_bot": `{"type": "remove_bot", "seat": 2}`,
		"ready":      `{"type": "ready", "ready": false}`,
		"leave":      `{"type": "leave"}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := newSecurityLobby(t, anySeed, "Ada", "Linus")
			l.act(0, jsonReady)
			l.act(1, jsonReady)
			l.act(0, `{"type": "add_bot"}`)
			check(t, l, message)
		})
	}
	t.Run("play", func(t *testing.T) {
		t.Parallel()
		l, p := startMidGame(t)
		check(t, l, playMessage(t, p.legal))
	})
	t.Run("arrange", func(t *testing.T) {
		t.Parallel()
		l, p := startMidGame(t)
		check(t, l, arrangeMessage(t, p.legal))
	})
	t.Run("draw", func(t *testing.T) {
		t.Parallel()
		check(t, newSecurityGame(t, anySeed), jsonDraw)
	})
	t.Run("rematch", func(t *testing.T) {
		t.Parallel()
		l := newSecurityGame(t, anySeed)
		l.playToEnd()
		check(t, l, `{"type": "rematch"}`)
	})
}

// meldsWorth returns one or two melds of the rack with exactly the total value.
func meldsWorth(rack []string, total int) ([][]string, bool) {
	type valued struct {
		ids   []string
		value int
	}
	var all []valued
	var grow func(ids []string, m game.Meld)
	grow = func(ids []string, m game.Meld) {
		if kind, value := game.Classify(m); kind != game.Invalid {
			all = append(all, valued{ids, value})
		}
		for _, id := range rack {
			tile, err := game.ParseTile(id)
			if err != nil || tile.IsJoker() || len(m) == game.MinMeldLength+1 {
				continue
			}
			if len(m) > 0 {
				last := m[len(m)-1]
				run := tile.Color() == last.Color() && tile.Number() == last.Number()+1
				group := tile.Color() > last.Color() && tile.Number() == last.Number()
				if !run && !group {
					continue
				}
			}
			grow(append(slices.Clone(ids), id), append(slices.Clone(m), tile))
		}
	}
	grow(nil, nil)

	for i, a := range all {
		if a.value == total {
			return [][]string{a.ids}, true
		}
		for _, b := range all[i+1:] {
			if a.value+b.value == total && len(without(a.ids, [][]string{b.ids})) == len(a.ids) {
				return [][]string{a.ids, b.ids}, true
			}
		}
	}
	return nil, false
}

// secondMeld is a position where the table has melds and the player whose turn
// it is could make the initial meld. The plays also touch the table.
type secondMeld struct {
	turn                                 int
	legal, extended, onlyExtended, moved [][]string
}

func newSecondMeld(t *testing.T, states []lobbies.State, move mover) (secondMeld, bool) {
	t.Helper()
	first := states[0].Game.TurnSeat
	p := secondMeld{turn: 1 - first}
	table, ok := gametest.NextPlay(t, states[first].You.Rack, nil, false)
	if !ok {
		return p, false
	}
	states = move(first, table)

	rack := states[p.turn].You.Rack
	if p.legal, ok = gametest.NextPlay(t, rack, table, false); !ok {
		return p, false
	}
	added := p.legal[len(table):]
	if p.onlyExtended, _, _, ok = extend(table, without(rack, added)); !ok {
		return p, false
	}
	p.extended = slices.Concat(p.onlyExtended, added)
	for i, m := range table {
		other := slices.Clone(m)
		slices.Reverse(other)
		if validMeld(other) { // a group
			p.moved = slices.Clone(p.legal)
			p.moved[i] = other
			return p, true
		}
	}
	return p, false
}

func TestCheatInitialMeld(t *testing.T) {
	t.Parallel()
	first := func(t *testing.T, seed uint64, total int) (*securityLobby, [][]string) {
		t.Helper()
		l := newSecurityGame(t, seed)
		melds, ok := meldsWorth(l.states[l.turn()].You.Rack, total)
		if !ok {
			t.Fatalf("the seed no longer gives melds worth %d", total)
		}
		return l, melds
	}
	t.Run("worth 29", func(t *testing.T) {
		t.Parallel()
		l, melds := first(t, seedWorth29, 29)
		l.checkRefused(l.turn(), playMessage(t, melds), "invalid_play", "initial_meld_too_low")
	})
	t.Run("worth 30", func(t *testing.T) {
		t.Parallel()
		l, melds := first(t, seedWorth30, 30)
		turn := l.turn()
		l.move(turn, melds)
		if !l.states[turn].You.Melded {
			t.Error("the player has not melded")
		}
		checkConserved(t, l.states)
	})

	second := func(t *testing.T) (*securityLobby, secondMeld) {
		t.Helper()
		l := newSecurityGame(t, seedSecondMelds)
		p, ok := newSecondMeld(t, l.states, l.move)
		if !ok {
			t.Fatal("seedSecondMelds no longer gives the position that this test needs")
		}
		return l, p
	}
	t.Run("table untouched", func(t *testing.T) {
		t.Parallel()
		l, p := second(t)
		l.move(p.turn, p.legal)
		checkConserved(t, l.states)
	})
	for name, table := range map[string]func(secondMeld) [][]string{
		"extends the table":         func(p secondMeld) [][]string { return p.onlyExtended },
		"new melds and extends":     func(p secondMeld) [][]string { return p.extended },
		"new melds and other order": func(p secondMeld) [][]string { return p.moved },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l, p := second(t)
			l.checkRefused(p.turn, playMessage(t, table(p)), "invalid_play", "initial_meld_touches_table")
		})
	}
}
