package game

import (
	"fmt"
	"slices"
	"testing"
)

func TestNewGame(t *testing.T) {
	g, err := NewGame(make([]Player, 2))
	if err != nil {
		t.Fatalf("NewGame() error: %v", err)
	}
	if len(g.TilePool) != 78 {
		t.Errorf("the pool has %d tiles, want 78", len(g.TilePool))
	}
	all := slices.Clone(g.TilePool)
	for i, p := range g.Players {
		if len(p.Hand) != 14 {
			t.Errorf("player %d has %d tiles, want 14", i, len(p.Hand))
		}
		all = append(all, p.Hand...)
	}
	checkFullSet(t, all)
	if g.PlayerTurnIndex < 0 || g.PlayerTurnIndex >= 2 {
		t.Errorf("PlayerTurnIndex = %d, want 0 or 1", g.PlayerTurnIndex)
	}
}

func TestNewGameErrors(t *testing.T) {
	for _, count := range []int{0, 1, 5} {
		t.Run(fmt.Sprintf("%d players", count), func(t *testing.T) {
			hand := []Tile{mustParse(t, "r07a")}
			players := make([]Player, count)
			for i := range players {
				players[i].Hand = slices.Clone(hand)
			}

			if g, err := NewGame(players); err == nil || g != nil {
				t.Errorf("NewGame() = %v, %v, want nil and an error", g, err)
			}
			for i, p := range players {
				if !slices.Equal(p.Hand, hand) {
					t.Errorf("the hand of player %d changed to %v", i, p.Hand)
				}
			}
		})
	}
}
