package lobbies

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"go-rummi-q-server/internal/domain/game"
	"go-rummi-q-server/internal/protocoltest"
)

const (
	protocolPath = "../../../docs/PROTOCOL.md"

	// maxMoves is far above what a game needs.
	maxMoves = 1000
)

// playToEnd plays the game with what each player sees in their own view. It
// calls afterMove after every move and returns the number of plays.
func playToEnd(t *testing.T, l *Lobby, afterMove func()) int {
	t.Helper()
	plays := 0
	for range maxMoves {
		seat := l.View(0).Game.TurnSeat
		view := l.View(seat)
		melds, value := findMelds(t, view.You.Rack)
		if len(melds) > 0 && (view.You.Melded || value >= 30) {
			must(t, l.Play(seat, append(view.Game.Table, melds...)))
			plays++
		} else {
			must(t, l.Draw(seat))
		}
		afterMove()
		if l.View(0).Lobby.Status == StatusFinished {
			return plays
		}
	}
	t.Fatalf("no end after %d moves", maxMoves)
	return 0
}

// findMelds returns groups and runs without jokers that can be laid from the
// rack together, and their total value. It misses some.
func findMelds(t *testing.T, rack []string) (melds [][]string, value int) {
	t.Helper()
	type face struct {
		color  game.Color
		number int
	}
	colors := []game.Color{game.ColorRed, game.ColorBlue, game.ColorBlack, game.ColorPurple}
	have := make(map[face]string)
	for _, id := range rack {
		tile, err := game.ParseTile(id)
		if err != nil {
			t.Fatalf("tile %q in a rack: %v", id, err)
		}
		if !tile.IsJoker() {
			have[face{tile.Color(), tile.Number()}] = id
		}
	}
	take := func(faces []face) {
		if len(faces) < 3 {
			return
		}
		var meld []string
		for _, f := range faces {
			meld = append(meld, have[f])
			value += f.number
			delete(have, f)
		}
		melds = append(melds, meld)
	}

	for number := 1; number <= 13; number++ {
		var group []face
		for _, color := range colors {
			if f := (face{color, number}); have[f] != "" {
				group = append(group, f)
			}
		}
		take(group)
	}
	for _, color := range colors {
		var run []face
		for number := 1; number <= 14; number++ { // 14 is never there and ends the run
			if f := (face{color, number}); have[f] != "" {
				run = append(run, f)
				continue
			}
			take(run)
			run = nil
		}
	}
	return melds, value
}

func marshal(t *testing.T, v any) []byte {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return data
}

// jsonStrings returns every string value in the JSON.
func jsonStrings(t *testing.T, data []byte) []string {
	t.Helper()
	var root any
	if err := json.Unmarshal(data, &root); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	var found []string
	var walk func(any)
	walk = func(v any) {
		switch v := v.(type) {
		case string:
			found = append(found, v)
		case []any:
			for _, e := range v {
				walk(e)
			}
		case map[string]any:
			for _, e := range v {
				walk(e)
			}
		}
	}
	walk(root)
	return found
}

// checkSecrets checks that no seat sees a tile of another seat's rack.
func checkSecrets(t *testing.T, l *Lobby) {
	t.Helper()
	seats := l.View(0).Seats
	for _, a := range seats {
		seen := jsonStrings(t, marshal(t, l.View(a.Seat)))
		for _, b := range seats {
			if a.Seat == b.Seat {
				continue
			}
			for _, tile := range l.View(b.Seat).You.Rack {
				if slices.Contains(seen, tile) {
					t.Fatalf("seat %d sees tile %s of seat %d", a.Seat, tile, b.Seat)
				}
			}
		}
	}
}

func TestFullGame(t *testing.T) {
	m, _ := newTestManager()
	for humans := 2; humans <= 4; humans++ {
		l := newGame(t, m, 60, humans)
		checkSecrets(t, l)
		if got := l.View(9).You.Rack; len(got) != 0 {
			t.Errorf("an unknown seat sees the rack %v", got)
		}

		version := l.View(0).Version
		plays := playToEnd(t, l, func() {
			next := l.View(0).Version
			if next <= version {
				t.Fatalf("version went from %d to %d", version, next)
			}
			version = next
			checkSecrets(t, l)
		})
		if plays == 0 {
			t.Errorf("%d players: nobody played a tile", humans)
		}

		view := l.View(0)
		if view.Result == nil || len(view.Result.Scores) != humans {
			t.Fatalf("%d players: result = %+v", humans, view.Result)
		}
		turn := view.Game.TurnSeat
		checkUnchanged(t, l, func() {
			checkRefused(t, l.Draw(turn), CodeNotYourTurn, "")
			checkRefused(t, l.Play(turn, nil), CodeNotYourTurn, "")
			checkRefused(t, l.Start(0), CodeGameInProgress, "")
			_, err := l.Join(player(9))
			checkRefused(t, err, CodeGameInProgress, "")
		})
	}
}

func TestRematch(t *testing.T) {
	m, _ := newTestManager()
	l := newLobby(t, m, 60, 2)
	checkRefused(t, l.Rematch(0), CodeBadRequest, "")
	readyAll(t, l)
	must(t, l.Start(0))
	checkRefused(t, l.Rematch(0), CodeGameInProgress, "")
	playToEnd(t, l, func() {})
	checkUnchanged(t, l, func() { checkRefused(t, l.Rematch(1), CodeNotHost, "") })

	before := l.View(0)
	must(t, l.Rematch(0))
	after := l.View(0)
	if after.Lobby.Status != StatusPlaying || after.Result != nil || after.Version <= before.Version {
		t.Errorf("after a rematch: status %s, result %v, version %d (was %d)",
			after.Lobby.Status, after.Result, after.Version, before.Version)
	}
	if after.Game.Last != nil || len(after.Game.Table) != 0 || after.Game.TurnEndsAt == nil {
		t.Errorf("not a new game: %+v", after.Game)
	}
	if len(after.Seats) != len(before.Seats) {
		t.Fatalf("%d seats, want %d", len(after.Seats), len(before.Seats))
	}
	for i, s := range after.Seats {
		if s.Seat != before.Seats[i].Seat || s.Name != before.Seats[i].Name || s.Tiles != 14 || s.Melded {
			t.Errorf("seat = %+v, was %+v", s, before.Seats[i])
		}
	}
}

func TestRefusedPlay(t *testing.T) {
	m, _ := newTestManager()
	l := newLobby(t, m, 60, 2)
	checkRefused(t, l.Play(0, nil), CodeNotYourTurn, "")
	checkRefused(t, l.Draw(0), CodeNotYourTurn, "")
	readyAll(t, l)
	must(t, l.Start(0))

	turn := l.View(0).Game.TurnSeat
	other := 1 - turn
	own, foreign := l.View(turn).You.Rack[0], l.View(other).You.Rack[0]
	tests := []struct {
		name   string
		seat   int
		table  [][]string
		code   Code
		detail string
	}{
		{"wrong turn", other, [][]string{{foreign}}, CodeNotYourTurn, ""},
		{"wrong turn and unknown tile", other, [][]string{{"x99z"}}, CodeNotYourTurn, ""},
		{"no such seat", 7, nil, CodeNotYourTurn, ""},
		{"unknown tile", turn, [][]string{{own, "x99z"}}, CodeInvalidPlay, "tiles_not_owned"},
		{"tile of another player", turn, [][]string{{foreign}}, CodeInvalidPlay, "tiles_not_owned"},
		{"not a meld", turn, [][]string{{own}}, CodeInvalidPlay, "meld_invalid"},
		{"empty meld", turn, [][]string{{own}, {}}, CodeInvalidPlay, "meld_invalid"},
		{"nothing", turn, nil, CodeInvalidPlay, "no_tile_played"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			checkUnchanged(t, l, func() {
				err := l.Play(tt.seat, tt.table)
				checkRefused(t, err, tt.code, tt.detail)
				if strings.Contains(err.Error(), foreign) || strings.Contains(err.Error(), own) {
					t.Errorf("the message names a tile: %v", err)
				}
			})
		})
	}
	checkUnchanged(t, l, func() { checkRefused(t, l.Draw(other), CodeNotYourTurn, "") })
}

func TestDeadline(t *testing.T) {
	m, c := newTestManager()
	start := c.now
	l := newGame(t, m, 60, 2)
	check := func(want time.Time) {
		t.Helper()
		got := l.View(0).Game.TurnEndsAt
		if got == nil || !got.Equal(want) || got.Location() != time.UTC {
			t.Errorf("turn ends at %v, want %v in UTC", got, want)
		}
	}
	check(start.Add(60 * time.Second))

	c.now = start.Add(10 * time.Second)
	turn := l.View(0).Game.TurnSeat
	checkRefused(t, l.Draw(1-turn), CodeNotYourTurn, "")
	check(start.Add(60 * time.Second)) // a refused move gives no extra time
	must(t, l.Draw(turn))
	check(start.Add(70 * time.Second))

	l = newGame(t, m, 0, 2)
	must(t, l.Draw(l.View(0).Game.TurnSeat))
	if got := l.View(0).Game.TurnEndsAt; got != nil {
		t.Errorf("turn ends at %v without a timer", got)
	}
}

func TestViewShape(t *testing.T) {
	m, _ := newTestManager()
	check := func(l *Lobby, example string) {
		t.Helper()
		want := protocoltest.Example(t, protocolPath, example)
		for seat := range 2 {
			protocoltest.SameShape(t, want, marshal(t, l.View(seat)))
		}
	}

	l := newLobby(t, m, 60, 2)
	check(l, "s_state_waiting")
	readyAll(t, l)
	must(t, l.Start(0))
	must(t, l.Draw(l.View(0).Game.TurnSeat))
	check(l, "s_state_playing")
	playToEnd(t, l, func() {
		if l.View(0).Lobby.Status == StatusPlaying {
			check(l, "s_state_playing")
		}
	})
	check(l, "s_state_finished")
}

func TestViewSharesNoMemory(t *testing.T) {
	m, _ := newTestManager()
	l := newGame(t, m, 60, 2)
	checkUnchanged(t, l, func() {
		view := l.View(0)
		view.You.Rack[0] = "changed"
		view.Seats[0].Name = "changed"
		*view.Game.TurnEndsAt = time.Time{}
	})
}
