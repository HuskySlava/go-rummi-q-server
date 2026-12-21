package lobbies

import (
	cryptorand "crypto/rand"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"go-rummi-q-server/internal/domain/game"
	"math/rand/v2"
	"sync"
	"time"
)

// maxSeats is the most players a game can have.
const maxSeats = 4

var (
	lobbies   = make(map[uuid.UUID]*Lobby)
	lobbiesMu sync.RWMutex
)

type LobbyStatus int

const (
	AwaitingPlayers LobbyStatus = iota + 1
	ReadyToStart
	GameInProgress
	GameEnded
)

type Lobby struct {
	mu           sync.RWMutex
	ID           uuid.UUID
	StartTime    time.Time
	LastActive   time.Time
	Status       LobbyStatus
	Players      []game.Player
	Game         *game.Game
	NextPlayerID int
}

// ## Constructors ##

func NewLobby() *Lobby {
	// Ensure only one routine updates lobby in-memory map at a time

	lobbiesMu.Lock()
	defer lobbiesMu.Unlock()

	lobby := &Lobby{
		ID:           uuid.New(),
		StartTime:    time.Now(),
		LastActive:   time.Now(),
		Players:      make([]game.Player, 0),
		NextPlayerID: 1,
		Status:       AwaitingPlayers,
	}

	lobbies[lobby.ID] = lobby

	return lobby
}

// ## Methods ##

func (l *Lobby) join(playerName string, rawPlayerID string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if len(l.Players) >= maxSeats {
		return errors.New("lobby is full")
	}

	playerId, err := game.ConvertRawPlayerID(rawPlayerID)
	if err != nil {
		return err
	}

	player, err := game.GetPlayer(playerId)
	if err != nil {
		player = game.AddPlayer(playerId, playerName)
	}

	l.Players = append(l.Players, *player)
	l.NextPlayerID++

	// More than 1 player joined, game is ready to start
	if len(l.Players) > 1 {
		r, err := newRand()
		if err != nil {
			return err
		}
		seats := make([]int, len(l.Players))
		for i := range seats {
			seats[i] = i
		}
		l.Game, err = game.New(seats, r)
		if err != nil {
			return err
		}
		l.Status = ReadyToStart
	}
	l.LastActive = time.Now()

	return nil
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

func LobbyExists(id uuid.UUID) bool {
	// Block writing to lobbies while you read from it
	lobbiesMu.RLock()
	defer lobbiesMu.RUnlock()

	_, ok := lobbies[id]
	return ok
}

func JoinLobby(lobbyId uuid.UUID, playerID string, playerName string) error {
	lobbiesMu.RLock() // Protect lobbies map
	lobby, ok := lobbies[lobbyId]
	lobbiesMu.RUnlock()

	if !ok {
		return fmt.Errorf("failed to join lobby")
	}

	err := lobby.join(playerName, playerID)
	if err != nil {
		return err
	}

	return nil
}

func TerminateLobby(id uuid.UUID) error {
	lobbiesMu.Lock()
	defer lobbiesMu.Unlock()

	_, ok := lobbies[id]
	if !ok {
		return fmt.Errorf("lobby not found")
	}

	delete(lobbies, id)
	return nil
}
