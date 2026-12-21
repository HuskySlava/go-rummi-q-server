package lobbies

import (
	"fmt"
	"slices"
	"testing"

	"go-rummi-q-server/internal/domain/game"
)

func TestJoinStartsAGameForUpToFourPlayers(t *testing.T) {
	l := &Lobby{Status: AwaitingPlayers}
	for i := range 4 {
		if err := l.join("Ada", fmt.Sprintf("LOBBYP0%d", i)); err != nil {
			t.Fatalf("join %d error: %v", i+1, err)
		}
		if i == 0 {
			if l.Game != nil {
				t.Error("one player got a game")
			}
			continue
		}
		if l.Game == nil {
			t.Fatalf("%d players have no game", i+1)
		}
		if got, want := l.Game.Seats(), []int{0, 1, 2, 3}[:i+1]; !slices.Equal(got, want) {
			t.Errorf("Seats() = %v, want %v", got, want)
		}
	}

	players, started := slices.Clone(l.Players), l.Game
	if err := l.join("Eve", "LOBBYP04"); err == nil {
		t.Error("the fifth join returned no error")
	}
	if !slices.Equal(l.Players, players) {
		t.Errorf("the fifth join changed the players to %v", l.Players)
	}
	if l.Game != started {
		t.Error("the fifth join changed the game")
	}
	id, err := game.ConvertRawPlayerID("LOBBYP04")
	if err != nil {
		t.Fatalf("ConvertRawPlayerID() error: %v", err)
	}
	if _, err := game.GetPlayer(id); err == nil {
		t.Error("the fifth join registered the player")
	}
}
