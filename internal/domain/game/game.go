// Package game holds the tiles, the melds and the game itself. The rules are in
// docs/RULES.md.
package game

import (
	cryptorand "crypto/rand"
	"fmt"
	"math/rand/v2"

	"github.com/google/uuid"
)

// Game is one game between 2 to 4 players.
type Game struct {
	GameID          uuid.UUID
	TilePool        []Tile
	Board           []Meld
	Players         []Player
	PlayerTurnIndex int
	PlayerWon       *Player
}

// NewGame shuffles the tiles, deals a hand to each player and picks a random
// player to start. On an error the players are left as they were.
func NewGame(players []Player) (*Game, error) {
	r, err := newRand()
	if err != nil {
		return nil, err
	}

	pool := NewPool()
	Shuffle(pool, r)
	racks, rest, err := Deal(pool, len(players))
	if err != nil {
		return nil, fmt.Errorf("start game: %w", err)
	}
	for i := range players {
		players[i].Hand = racks[i]
	}

	return &Game{
		GameID:          uuid.New(),
		TilePool:        rest,
		Board:           make([]Meld, 0),
		Players:         players,
		PlayerTurnIndex: r.IntN(len(players)),
	}, nil
}

// NextTurn passes the turn to the next player, and from the last to the first.
func (g *Game) NextTurn() {
	if len(g.Players) == 0 {
		return
	}
	if g.PlayerTurnIndex+1 >= len(g.Players) {
		g.PlayerTurnIndex = 0
	} else {
		g.PlayerTurnIndex++
	}
}

// ## helpers ##

// newRand returns a random source that players cannot predict.
func newRand() (*rand.Rand, error) {
	var seed [32]byte
	if _, err := cryptorand.Read(seed[:]); err != nil {
		return nil, fmt.Errorf("seed random source: %w", err)
	}
	return rand.New(rand.NewChaCha8(seed)), nil
}
