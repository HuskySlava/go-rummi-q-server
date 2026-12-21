package game

import (
	"errors"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The bytes that FuzzPlay reads after the header. Lower ones are the pool in its
// fixed order. All higher ones are tiles from the rack of the player, because
// others alone would rarely make a play that is accepted.
const (
	fuzzZeroTile = poolSize + iota
	fuzzNextMeld
	fuzzRackTile
)

// The bits of the third byte.
const (
	fuzzEmptyTable = 1 << iota // start from nothing, not from the current table
	fuzzWrongSeat
)

// fuzzPlay is a game in progress and a play to try.
type fuzzPlay struct {
	game  *Game
	seat  int
	table [][]Tile
}

// decodePlay makes a play of any bytes: a seed, the number of legal moves before
// the play, the options above, and then the tiles. Those go to the end of the
// last meld, until fuzzNextMeld starts a new one.
func decodePlay(t testing.TB, data []byte) fuzzPlay {
	t.Helper()
	var header [3]byte
	data = data[copy(header[:], data):]
	seed, moves, flags := uint64(header[0]), header[1], header[2]

	g, err := New([]int{0, 1, 2, 3}[:2+seed%3], newRand(seed))
	if err != nil {
		t.Fatalf("New() error: %v", err)
	}
	r := rand.New(rand.NewPCG(seed, 7))
	for range moves {
		if _, over := g.Result(); over {
			break
		}
		if err := legalMove(g, r)(); err != nil {
			t.Fatalf("a legal move was refused: %v", err)
		}
	}

	p := fuzzPlay{game: g, seat: g.TurnSeat()}
	rack := g.Rack(p.seat)
	if flags&fuzzWrongSeat != 0 {
		p.seat++
	}
	if flags&fuzzEmptyTable == 0 {
		p.table = g.Table()
	}
	pool := NewPool()
	for _, b := range data {
		if b == fuzzNextMeld || len(p.table) == 0 {
			p.table = append(p.table, nil)
		}
		last := &p.table[len(p.table)-1]
		switch {
		case b < fuzzZeroTile:
			*last = append(*last, pool[b])
		case b == fuzzZeroTile:
			*last = append(*last, Tile{})
		case b >= fuzzRackTile && len(rack) > 0:
			*last = append(*last, rack[int(b-fuzzRackTile)%len(rack)])
		}
	}
	return p
}

func FuzzPlay(f *testing.F) { f.Fuzz(checkFuzzPlay) }

// checkFuzzPlay makes the play and checks what must be true for any play.
func checkFuzzPlay(t *testing.T, data []byte) {
	p := decodePlay(t, data)
	g := p.game
	before := clone(g)
	err := g.Play(p.seat, p.table)
	mustCheck(t, g)

	if err != nil {
		var refused *PlayError
		if !errors.As(err, &refused) || !slices.Contains(allCodes, refused.Code) {
			t.Errorf("Play() error = %v, want a *PlayError with a known code", err)
		}
		if !reflect.DeepEqual(g, before) {
			t.Errorf("the refused play changed the game from %+v to %+v", before, g)
		}
		return
	}

	if !reflect.DeepEqual(g.Table(), p.table) {
		t.Errorf("Table() = %v, want %v", g.Table(), p.table)
	}
	for _, m := range g.Table() {
		if !Meld(m).Valid() {
			t.Errorf("meld %v is not valid", m)
		}
	}
	table, old := slices.Concat(g.Table()...), slices.Concat(before.Table()...)
	for _, tile := range old {
		if !slices.Contains(table, tile) {
			t.Errorf("tile %v is gone from the table", tile)
		}
	}
	played := slices.DeleteFunc(table, func(t Tile) bool { return slices.Contains(old, t) })
	if len(played) == 0 {
		t.Error("accepted without a new tile")
	}
	oldRack := before.Rack(p.seat)
	for _, tile := range played {
		if !slices.Contains(oldRack, tile) {
			t.Errorf("tile %v was not in the rack", tile)
		}
	}
	rack := slices.DeleteFunc(oldRack, func(t Tile) bool { return slices.Contains(played, t) })
	if !slices.Equal(g.Rack(p.seat), rack) {
		t.Errorf("rack = %v after playing %v, want %v", g.Rack(p.seat), played, rack)
	}
}

// TestFuzzPlaySeeds checks that the seeds of FuzzPlay reach every outcome of a
// play. Each file has the name of its outcome.
func TestFuzzPlaySeeds(t *testing.T) {
	play := func(t *testing.T, name string) error {
		t.Helper()
		p := decodePlay(t, readSeed(t, "FuzzPlay", name))
		return p.game.Play(p.seat, p.table)
	}
	for _, name := range []string{"accepted", "accepted_mid_game"} {
		t.Run(name, func(t *testing.T) {
			if err := play(t, name); err != nil {
				t.Errorf("Play() error: %v", err)
			}
		})
	}
	for _, code := range allCodes {
		t.Run(string(code), func(t *testing.T) {
			var refused *PlayError
			if err := play(t, string(code)); !errors.As(err, &refused) || refused.Code != code {
				t.Errorf("Play() error = %v, want code %s", err, code)
			}
		})
	}
}

// readSeed returns the bytes in a seed file of a fuzz test that takes []byte.
func readSeed(t *testing.T, fuzz, name string) []byte {
	t.Helper()
	file, err := os.ReadFile(filepath.Join("testdata", "fuzz", fuzz, name))
	if err != nil {
		t.Fatal(err)
	}
	value, ok := strings.CutPrefix(strings.TrimSpace(string(file)), "go test fuzz v1\n[]byte(")
	if !ok {
		t.Fatalf("seed %s is not a []byte", name)
	}
	data, err := strconv.Unquote(strings.TrimSuffix(value, ")"))
	if err != nil {
		t.Fatalf("seed %s: %v", name, err)
	}
	return []byte(data)
}
