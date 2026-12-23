package transport

import (
	"testing"
	"time"

	"go-rummi-q-server/internal/domain/lobbies"
)

// TestPermissions sends every type of message in every status, as the host and as
// another player. What is allowed is left out here: other tests show that it works.
func TestPermissions(t *testing.T) {
	t.Parallel()
	const (
		allowed = ""

		bad     = codeBadRequest
		started = "game_in_progress"
		notHost = "not_host"
		notTurn = "not_your_turn"
	)
	type codes struct{ host, other string }
	both := func(code string) codes { return codes{code, code} }
	messages := []struct {
		data              string
		waiting, finished codes
		onTurn, offTurn   string // while playing, also for the host
	}{
		{`{"type": "hello", "token": "tok_00000000000000000000000000000000"}`, both(bad), both(bad), bad, bad},
		{jsonReady, both(allowed), both(started), started, started},
		{`{"type": "add_bot"}`, codes{allowed, notHost}, both(started), started, started},
		{`{"type": "remove_bot", "seat": 2}`, codes{allowed, notHost}, both(started), started, started},
		{jsonStart, codes{allowed, notHost}, both(started), started, started},
		{`{"type": "play", "table": []}`, both(notTurn), both(notTurn), "invalid_play", notTurn},
		{jsonDraw, both(notTurn), both(notTurn), allowed, notTurn},
		{`{"type": "arrange", "table": []}`, both(notTurn), both(notTurn), allowed, notTurn},
		{`{"type": "rematch"}`, both(bad), codes{allowed, notHost}, started, started},
		{`{"type": "leave"}`, both(allowed), both(allowed), allowed, allowed},
		{`{"type": "ping"}`, both(allowed), both(allowed), allowed, allowed},
	}
	check := func(l *securityLobby, seat int, data, code string) {
		l.t.Helper()
		if code == allowed {
			return
		}
		detail := ""
		if code == "invalid_play" {
			detail = "no_tile_played"
		}
		l.clock.Advance(time.Second) // for the message limit
		before := l.views()
		l.clients[seat].sendText(data)
		l.clients[seat].wantError(code, detail)
		l.checkUnchanged(before)
		if l.t.Failed() {
			l.t.Fatalf("seat %d sent %s", seat, data)
		}
	}

	t.Run("waiting", func(t *testing.T) {
		t.Parallel()
		l := newSecurityLobby(t, anySeed, "Ada", "Linus")
		l.act(0, jsonReady)
		l.act(1, jsonReady)
		l.act(0, `{"type": "add_bot"}`)
		for _, m := range messages {
			check(l, 0, m.data, m.waiting.host)
			check(l, 1, m.data, m.waiting.other)
		}
	})
	t.Run("playing", func(t *testing.T) {
		t.Parallel()
		l := newSecurityGame(t, anySeed)
		for range 2 { // so that the host is on turn once, and the other player too
			for _, m := range messages {
				check(l, l.turn(), m.data, m.onTurn)
				check(l, 1-l.turn(), m.data, m.offTurn)
			}
			l.act(l.turn(), jsonDraw)
		}
	})
	t.Run("finished", func(t *testing.T) {
		t.Parallel()
		l := newSecurityGame(t, anySeed)
		l.playToEnd()
		if got := l.states[0].Lobby; got.Status != lobbies.StatusFinished || got.HostSeat != 0 {
			t.Fatalf("lobby = %+v, want finished with the host in seat 0", got)
		}
		for _, m := range messages {
			check(l, 0, m.data, m.finished.host)
			check(l, 1, m.data, m.finished.other)
		}
	})
}
