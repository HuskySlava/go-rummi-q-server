package lobbies

import (
	"time"

	"go-rummi-q-server/internal/domain/game"
)

// State is the protocol's state message for one seat. It shares no memory with
// the lobby.
type State struct {
	Type    string       `json:"type"`
	Version int          `json:"version"`
	Lobby   LobbyState   `json:"lobby"`
	You     YouState     `json:"you"`
	Seats   []SeatState  `json:"seats"`
	Game    *GameState   `json:"game"`   // nil while waiting
	Result  *ResultState `json:"result"` // nil until finished
}

// LobbyState is the lobby itself.
type LobbyState struct {
	Code        string `json:"code"`
	Status      Status `json:"status"`
	HostSeat    int    `json:"host_seat"`
	TurnSeconds int    `json:"turn_seconds"`
	Hints       bool   `json:"hints"`
	TileCounts  bool   `json:"tile_counts"`
}

// YouState is what only the receiver of the message may see.
type YouState struct {
	Seat   int      `json:"seat"`
	Rack   []string `json:"rack"`
	Melded bool     `json:"melded"`
}

// SeatState is what everyone may see of a taken seat. Tiles is only a count.
type SeatState struct {
	Seat      int    `json:"seat"`
	Name      string `json:"name"`
	Bot       bool   `json:"bot"`
	Ready     bool   `json:"ready"`
	Connected bool   `json:"connected"`
	Tiles     *int   `json:"tiles"` // nil when hidden from the receiver
	Melded    bool   `json:"melded"`
}

// GameState is the public side of the game.
type GameState struct {
	Table      [][]string `json:"table"`
	Pool       int        `json:"pool"`
	TurnSeat   int        `json:"turn_seat"`
	TurnEndsAt *time.Time `json:"turn_ends_at"` // nil without a timer and after the end
	Last       *LastState `json:"last"`         // nil before the first move
}

// LastState is the previous move.
type LastState struct {
	Seat   int         `json:"seat"`
	Action game.Action `json:"action"`
	Tiles  []string    `json:"tiles"`
}

// ResultState is the outcome of a finished game.
type ResultState struct {
	WinnerSeat int          `json:"winner_seat"`
	Reason     game.Reason  `json:"reason"`
	Scores     []ScoreState `json:"scores"`
}

// ScoreState is the final score of one seat.
type ScoreState struct {
	Seat  int `json:"seat"`
	Score int `json:"score"`
}

// View returns the state message for the seat. The rack in it is that seat's
// own, and empty for a seat that is not in the game. Without tile counts, only the
// seat's own count is in it during a game.
func (l *Lobby) View(seat int) State {
	l.mu.Lock()
	defer l.mu.Unlock()

	state := State{
		Type:    "state",
		Version: l.version,
		Lobby: LobbyState{
			Code:        l.code,
			Status:      l.status,
			HostSeat:    l.host,
			TurnSeconds: l.turnSeconds,
			Hints:       l.hints,
			TileCounts:  l.tileCounts,
		},
		You:   YouState{Seat: seat, Rack: []string{}},
		Seats: make([]SeatState, 0, maxSeats),
	}
	for i, s := range l.seats {
		if s != nil {
			state.Seats = append(state.Seats, SeatState{
				Seat:      i,
				Name:      s.name,
				Bot:       s.bot,
				Ready:     s.ready,
				Connected: s.bot || s.connected,
				Tiles:     new(int), // 0 without a game, not null
			})
		}
	}
	if l.game == nil {
		return state
	}

	state.You.Rack = l.game.RackIDs(seat)
	state.You.Melded = l.game.Melded(seat)
	for i := range state.Seats {
		s := &state.Seats[i]
		if !l.tileCounts && l.status == StatusPlaying && s.Seat != seat {
			s.Tiles = nil
		} else {
			*s.Tiles = l.game.TileCount(s.Seat)
		}
		s.Melded = l.game.Melded(s.Seat)
	}
	state.Game = l.gameState()
	if result, over := l.game.Result(); over {
		state.Result = resultState(result)
	}
	return state
}

// ## helpers ##

// gameState needs mu to be held and a game.
func (l *Lobby) gameState() *GameState {
	state := &GameState{
		Table:    l.game.TableIDs(),
		Pool:     l.game.PoolSize(),
		TurnSeat: l.game.TurnSeat(),
	}
	if endsAt, ok := l.deadline(); ok {
		state.TurnEndsAt = &endsAt
	}
	if last, ok := l.game.Last(); ok {
		state.Last = &LastState{Seat: last.Seat, Action: last.Action, Tiles: tileIDs(last.Tiles)}
	}
	return state
}

func resultState(r game.Result) *ResultState {
	scores := make([]ScoreState, len(r.Scores))
	for i, s := range r.Scores {
		scores[i] = ScoreState{Seat: s.Seat, Score: s.Score}
	}
	return &ResultState{WinnerSeat: r.Winner, Reason: r.Reason, Scores: scores}
}

// meldIDs never returns nil either.
func meldIDs(melds []game.Meld) [][]string {
	ids := make([][]string, len(melds))
	for i, m := range melds {
		ids[i] = tileIDs(m)
	}
	return ids
}

// tileIDs never returns nil, which would marshal to null.
func tileIDs(tiles []game.Tile) []string {
	ids := make([]string, len(tiles))
	for i, t := range tiles {
		ids[i] = t.ID()
	}
	return ids
}
