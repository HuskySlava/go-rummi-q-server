// Package store keeps players and leaderboard results behind one interface,
// with an in-memory and a Redis implementation.
package store

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"
)

// ErrNotFound is returned when no player matches the id or token.
var ErrNotFound = errors.New("store: not found")

// Store holds players and leaderboard results. Implementations are safe for
// concurrent use.
type Store interface {
	// PutPlayer inserts the player, or replaces the one with the same ID.
	PutPlayer(ctx context.Context, p Player) error
	// PlayerByToken takes the raw token. It returns ErrNotFound if no player
	// has it.
	PlayerByToken(ctx context.Context, token string) (Player, error)
	// PlayerByID returns ErrNotFound for an unknown id.
	PlayerByID(ctx context.Context, id string) (Player, error)
	// AddResult adds one finished game to the player's standing.
	AddResult(ctx context.Context, r Result) error
	// Top returns up to n standings: the highest score first, then the most
	// wins, then by name and player ID, both ascending. It is empty if n is not
	// positive.
	Top(ctx context.Context, n int) ([]Standing, error)
}

// Player is a registered player. The raw token is never stored.
type Player struct {
	ID        string
	Name      string
	TokenHash string // from HashToken
	CreatedAt time.Time
}

// Result is the outcome of one game for one player. Score may be negative.
type Result struct {
	PlayerID   string
	PlayerName string
	Won        bool
	Score      int
}

// Standing is the sum of all results of one player.
type Standing struct {
	PlayerID   string
	PlayerName string // from the latest result
	Games      int
	Wins       int
	Score      int
}

// compareStandings sorts standings in the order of Top.
func compareStandings(a, b Standing) int {
	return cmp.Or(
		cmp.Compare(b.Score, a.Score),
		cmp.Compare(b.Wins, a.Wins),
		cmp.Compare(a.PlayerName, b.PlayerName),
		cmp.Compare(a.PlayerID, b.PlayerID),
	)
}

// HashToken returns the SHA-256 of the token as lowercase hex.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
