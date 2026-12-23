package transport

import (
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go-rummi-q-server/internal/domain/game"
	"go-rummi-q-server/internal/store"
)

var anyTile = regexp.MustCompile(`\b([rbkp]\d\d[ab]|j[12])\b`)

func TestLeakRackDuringGame(t *testing.T) {
	t.Parallel()
	l := newSecurityGame(t, anySeed)
	a, plays := l.clients[0], 0
	check := func() {
		t.Helper()
		rack := l.states[1].You.Rack
		for _, tile := range anyTile.FindAllString(string(a.received[len(a.received)-1]), -1) {
			if slices.Contains(rack, tile) {
				t.Fatalf("seat 0 sees %s, which is in the rack of seat 1", tile)
			}
		}
	}

	check()
	for l.states[0].Result == nil {
		l.takeTurn()
		check()
		if last := l.states[0].Game.Last; last.Seat == 1 && last.Action == game.ActionPlay {
			plays++
		}
	}
	if plays < 3 {
		t.Errorf("seat 1 played %d times, want at least 3: choose another seed", plays)
	}

	// Whatever is still in the rack was never on the table.
	seen := anyTile.FindAllString(a.bytes.String(), -1)
	if len(seen) == 0 {
		t.Fatal("no tiles in the recorded bytes")
	}
	rack := l.states[1].You.Rack
	if len(rack) == 0 {
		t.Error("seat 1 has no tiles left to look for: choose another seed")
	}
	for _, tile := range rack {
		if slices.Contains(seen, tile) {
			t.Errorf("the bytes to seat 0 have %s, which seat 1 never played", tile)
		}
	}
}

// TestLeakArranging checks that the others see the tiles that a player has put on
// the table and taken back, but no other tile of the rack.
func TestLeakArranging(t *testing.T) {
	t.Parallel()
	l := newSecurityGame(t, anySeed)
	turn := l.turn()
	rack, other := l.states[turn].You.Rack, l.clients[1-turn]
	for _, table := range [][][]string{{rack[:2]}, {}} {
		l.clients[turn].sendText(arrangeMessage(t, table))
		other.wantArranging(turn, table)
	}
	l.act(turn, jsonDraw)
	seen := anyTile.FindAllString(other.bytes.String(), -1)
	for i, tile := range rack {
		if got := slices.Contains(seen, tile); got != (i < 2) {
			t.Errorf("the other player has seen tile %d of the rack: %v", i, got)
		}
	}
}

// TestLeakToken makes the server say all it can. The end of newSecurityEnv looks
// for the tokens.
func TestLeakToken(t *testing.T) {
	t.Parallel()
	l := newSecurityLobby(t, anySeed, "Ada", "Linus")
	ada := l.clients[0].player
	bearer := "Bearer " + ada.token

	for _, r := range []struct {
		method, path, authorization, body string
		status                            int
	}{
		{"GET", "/api/health", bearer, "", http.StatusOK},
		{"GET", "/api/health?token=" + ada.token, "", "", http.StatusOK},
		{"GET", "/api/players/me", bearer, "", http.StatusOK},
		{"GET", "/api/players/me", ada.token, "", http.StatusUnauthorized},
		{"GET", "/api/players/me", bearer + "0", "", http.StatusUnauthorized},
		{"POST", "/api/lobbies", bearer, `{}`, http.StatusCreated},
		{"POST", "/api/lobbies", bearer, `{"turn_seconds": "` + ada.token + `"}`, http.StatusBadRequest},
		{"GET", "/api/lobbies/" + l.code, bearer, "", http.StatusOK},
		{"GET", "/api/lobbies/" + ada.token, bearer, "", http.StatusNotFound},
		{"GET", "/api/lobbies/" + l.code + "/ws", bearer, "", http.StatusBadRequest},
		{"GET", "/api/leaderboard", bearer, "", http.StatusOK},
		{"OPTIONS", "/api/players", bearer, "", http.StatusNoContent},
		{"GET", "/api/" + ada.token, bearer, "", http.StatusNotFound},
	} {
		if got := l.request(ada.address, r.method, r.path, r.authorization, r.body).status; got != r.status {
			t.Errorf("%s %s: status = %d, want %d", r.method, r.path, got, r.status)
		}
	}
	// A refused name must not come back either.
	resp := l.request(ada.address, "POST", "/api/players", "", `{"name": "`+ada.token+`"}`)
	if resp.status != http.StatusBadRequest || countLeaks(l.tokens, []string{resp.body}) != 0 {
		t.Errorf("status = %d for a token as a name, want 400 without the token", resp.status)
	}

	refused := l.open()
	refused.send(map[string]any{"type": ada.token, "token": ada.token})
	refused.wantUnauthorized()

	a := l.clients[0]
	a.send(map[string]any{"type": "hello", "token": ada.token})
	a.wantError(codeBadRequest, "")
	a.send(map[string]any{"type": ada.token})
	a.wantError(codeBadRequest, "")
	a.wantQuiet()
	l.act(0, `{"type": "add_bot"}`)
	l.act(0, `{"type": "remove_bot", "seat": 2}`)
	l.act(0, jsonReady)
	l.act(1, jsonReady)
	l.act(0, jsonStart)
	l.clients[l.turn()].send(map[string]any{"type": "play", "table": [][]string{{ada.token}}})
	l.clients[l.turn()].wantError("invalid_play", "tiles_not_owned")
	l.playToEnd()
	l.act(0, `{"type": "rematch"}`)
	a.sendText(`{"type": "leave"}`)
	l.clients[1].state()
	_ = a.wantClosed()

	again := l.hello(ada) // a reconnect
	again.state()
	again.wantQuiet()
}

func TestLeakTokenIsNoticed(t *testing.T) {
	token := "tok_" + strings.Repeat("ab", 16)
	for name, tt := range map[string]struct {
		text string
		want int
	}{
		"token":       {`{"token": "` + token + `"}`, 1},
		"secret part": {strings.Repeat("ab", 16), 1},
		"hash":        {store.HashToken(token), 1},
		"nothing":     {`{"token": "tok_"}`, 0},
	} {
		if got := countLeaks([]string{token}, []string{tt.text}); got != tt.want {
			t.Errorf("%s: %d leaks, want %d", name, got, tt.want)
		}
	}
}

func TestLeakLobbyInfo(t *testing.T) {
	t.Parallel()
	l := newSecurityLobby(t, anySeed, "Secret Ada", "Secret Linus")
	check := func(status string) {
		t.Helper()
		resp := l.request(l.address(), "GET", "/api/lobbies/"+l.code, "", "")
		if resp.status != http.StatusOK {
			t.Fatalf("status = %d, want 200", resp.status)
		}
		info := parseObject(t, resp.body)
		checkKeys(t, info, "code", "status", "seats_taken", "seats_total")
		if info["status"] != status {
			t.Errorf("status = %v, want %s", info["status"], status)
		}
		for _, c := range l.clients {
			if strings.Contains(resp.body, c.player.name) || strings.Contains(resp.body, c.player.id) {
				t.Errorf("the answer names a player: %s", resp.body)
			}
		}
	}

	check("waiting")
	l.act(0, jsonReady)
	l.act(1, jsonReady)
	l.act(0, jsonStart)
	check("playing")
	l.playToEnd()
	check("finished")
}
