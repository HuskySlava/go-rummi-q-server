package lobbies

import (
	"fmt"
	"math/rand/v2"
	"sync"
	"time"

	"go-rummi-q-server/internal/domain/game"
)

const (
	maxSeats = 4
	minSeats = 2 // to start a game

	noSeat = -1
)

// botNames has a name for every seat, so there is always an unused one.
var botNames = [maxSeats]string{"Bot Juno", "Bot Milo", "Bot Iris", "Bot Otto"}

// Status says what a lobby is doing.
type Status string

// The statuses of a lobby.
const (
	StatusWaiting  Status = "waiting"
	StatusPlaying  Status = "playing"
	StatusFinished Status = "finished"
)

// Player is a human who joins a lobby.
type Player struct {
	ID   string
	Name string
}

// Info is what anyone may know about a lobby. It marshals to the protocol's
// answer for the join screen.
type Info struct {
	Code       string `json:"code"`
	Status     Status `json:"status"`
	SeatsTaken int    `json:"seats_taken"`
	SeatsTotal int    `json:"seats_total"`
}

// Lobby is a table with 4 seats, and the game played at it. Use Manager.Create
// to make one. It is safe for concurrent use. A method that returns an error
// returns an *Error and has changed nothing.
type Lobby struct {
	// These never change.
	code        string
	turnSeconds int
	now         func() time.Time
	readRandom  func([]byte) error
	onEmpty     func(*Lobby) // called without mu when the last human has left

	mu         sync.Mutex // guards everything below
	status     Status
	seats      [maxSeats]*seat // nil if free
	host       int             // noSeat until the first human joins
	game       *game.Game      // nil while waiting
	turnEndsAt time.Time       // zero without a timer and after the end
	version    int
	closed     bool // removed from the manager
}

// seat is a taken seat.
type seat struct {
	playerID  string // empty for a bot
	name      string
	bot       bool
	ready     bool
	connected bool // a human with an open connection; not used for bots
	left      bool // a human who left during the game
}

// Code returns the lobby's code.
func (l *Lobby) Code() string { return l.code }

// Info returns the public facts about the lobby.
func (l *Lobby) Info() Info {
	l.mu.Lock()
	defer l.mu.Unlock()
	return Info{Code: l.code, Status: l.status, SeatsTaken: len(l.taken()), SeatsTotal: maxSeats}
}

// ## Seats ##

// Join gives the player the lowest free seat and returns it. A player who has a
// seat gets the same one again, in every status. It doesn't mark the seat as
// connected: see SetConnected.
func (l *Lobby) Join(p Player) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.checkOpen(); err != nil {
		return noSeat, err
	}

	free := noSeat
	for i, s := range l.seats {
		if s == nil {
			if free == noSeat {
				free = i
			}
			continue
		}
		if !s.bot && s.playerID == p.ID {
			if s.left {
				s.left = false
				l.version++
			}
			return i, nil
		}
	}

	if l.status != StatusWaiting {
		return noSeat, refuse(CodeGameInProgress, "The game has already started.")
	}
	if free == noSeat {
		return noSeat, errLobbyFull()
	}
	l.seats[free] = &seat{playerID: p.ID, name: p.Name}
	if l.host == noSeat {
		l.host = free
	}
	l.version++
	return free, nil
}

// Leave frees the seat of a human while waiting. Later the seat stays theirs and
// they can join again. When the last human leaves, the lobby is removed.
func (l *Lobby) Leave(seat int) error {
	empty, err := l.leave(seat)
	if empty {
		// The manager takes its own lock, so ours must be released by now.
		l.onEmpty(l)
	}
	return err
}

// SetConnected says whether the human in the seat has an open connection. It
// works in every status.
func (l *Lobby) SetConnected(seat int, connected bool) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.checkOpen(); err != nil {
		return err
	}
	s, err := l.human(seat)
	if err != nil {
		return err
	}
	if s.connected != connected {
		s.connected = connected
		l.version++
	}
	return nil
}

// SetReady says whether the human in the seat is ready to start.
func (l *Lobby) SetReady(seat int, ready bool) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.checkWaiting(); err != nil {
		return err
	}
	s, err := l.human(seat)
	if err != nil {
		return err
	}
	if s.ready != ready {
		s.ready = ready
		l.version++
	}
	return nil
}

// AddBot puts a bot in the lowest free seat. Only the host may do it.
func (l *Lobby) AddBot(by int) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.checkWaiting(); err != nil {
		return err
	}
	if err := l.checkHost(by); err != nil {
		return err
	}
	for i, s := range l.seats {
		if s == nil {
			l.seats[i] = &seat{name: l.unusedBotName(), bot: true, ready: true}
			l.version++
			return nil
		}
	}
	return errLobbyFull()
}

// RemoveBot frees the seat of a bot. Only the host may do it.
func (l *Lobby) RemoveBot(by, seat int) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.checkWaiting(); err != nil {
		return err
	}
	if err := l.checkHost(by); err != nil {
		return err
	}
	if s := l.seatAt(seat); s == nil || !s.bot {
		return refuse(CodeBadRequest, "There is no bot in this seat.")
	}
	l.seats[seat] = nil
	l.version++
	return nil
}

// ## Game ##

// Start begins the first game. Only the host may do it, with at least 2 seats
// taken and every human ready.
func (l *Lobby) Start(by int) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.checkWaiting(); err != nil {
		return err
	}
	if err := l.checkHost(by); err != nil {
		return err
	}
	if len(l.taken()) < minSeats {
		return refuse(CodeNotReady, "The game needs at least 2 players.")
	}
	for _, s := range l.seats {
		if s != nil && !s.ready {
			return refuse(CodeNotReady, "Not every player is ready.")
		}
	}
	return l.newGame()
}

// Rematch begins a new game with the same seats after the end of the last one.
// Only the host may do it.
func (l *Lobby) Rematch(by int) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.checkOpen(); err != nil {
		return err
	}
	switch l.status {
	case StatusWaiting:
		return refuse(CodeBadRequest, "There was no game yet.")
	case StatusPlaying:
		return refuse(CodeGameInProgress, "The game is not over yet.")
	}
	if err := l.checkHost(by); err != nil {
		return err
	}
	return l.newGame()
}

// Play replaces the table with the one the seat wants, given as tile ids.
func (l *Lobby) Play(seat int, table [][]string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.checkTurn(seat); err != nil {
		return err
	}
	melds := make([][]game.Tile, len(table))
	for i, ids := range table {
		melds[i] = make([]game.Tile, len(ids))
		for j, id := range ids {
			t, err := game.ParseTile(id)
			if err != nil {
				// Nobody owns a tile that doesn't exist.
				return moveError(&game.PlayError{Code: game.CodeTilesNotOwned})
			}
			melds[i][j] = t
		}
	}
	if err := l.game.Play(seat, melds); err != nil {
		return moveError(err)
	}
	l.moved()
	return nil
}

// Draw takes a tile for the seat, or passes when the pool is empty.
func (l *Lobby) Draw(seat int) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.checkTurn(seat); err != nil {
		return err
	}
	if err := l.game.Draw(seat); err != nil {
		return moveError(err)
	}
	l.moved()
	return nil
}

// ## helpers ##

// All helpers but leave and close need mu to be held.

// leave does the work of Leave, and reports whether no human is left.
func (l *Lobby) leave(seat int) (empty bool, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.checkOpen(); err != nil {
		return false, err
	}
	s, err := l.human(seat)
	if err != nil {
		return false, err
	}
	if s.left {
		return false, nil
	}

	s.left = true
	s.connected = false
	if l.status == StatusWaiting {
		l.seats[seat] = nil
	}
	l.version++

	next := noSeat // the lowest human still here
	for i, other := range l.seats {
		if other != nil && !other.bot && !other.left {
			next = i
			break
		}
	}
	if next == noSeat {
		l.closed = true
		return true, nil
	}
	if l.status == StatusWaiting && l.host == seat {
		l.host = next
	}
	return false, nil
}

// close refuses all changes from now on.
func (l *Lobby) close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closed = true
}

// newGame deals a game to the taken seats. If it fails, nothing has changed.
func (l *Lobby) newGame() error {
	var seed [32]byte
	if err := l.readRandom(seed[:]); err != nil {
		return internalError(fmt.Errorf("read game seed: %w", err))
	}
	g, err := game.New(l.taken(), rand.New(rand.NewChaCha8(seed)))
	if err != nil {
		return internalError(err)
	}
	l.game = g
	l.status = StatusPlaying
	l.version++
	l.resetDeadline()
	return nil
}

// moved updates the lobby after an accepted move.
func (l *Lobby) moved() {
	l.version++
	if _, over := l.game.Result(); over {
		l.status = StatusFinished
		l.turnEndsAt = time.Time{}
		return
	}
	l.resetDeadline()
}

// resetDeadline gives the current turn its full time.
func (l *Lobby) resetDeadline() {
	l.turnEndsAt = time.Time{}
	if l.turnSeconds > 0 {
		l.turnEndsAt = l.now().Add(time.Duration(l.turnSeconds) * time.Second).UTC()
	}
}

func (l *Lobby) checkOpen() error {
	if l.closed {
		return refuse(CodeNotFound, "This lobby no longer exists.")
	}
	return nil
}

func (l *Lobby) checkWaiting() error {
	if err := l.checkOpen(); err != nil {
		return err
	}
	if l.status != StatusWaiting {
		return refuse(CodeGameInProgress, "This is only possible before the game.")
	}
	return nil
}

func (l *Lobby) checkHost(seat int) error {
	// Without a host, noSeat must not pass for one.
	if seat == noSeat || seat != l.host {
		return refuse(CodeNotHost, "Only the host can do this.")
	}
	return nil
}

func (l *Lobby) checkTurn(seat int) error {
	if err := l.checkOpen(); err != nil {
		return err
	}
	if l.status != StatusPlaying || l.game.TurnSeat() != seat {
		return moveError(&game.PlayError{Code: game.CodeNotYourTurn})
	}
	return nil
}

// seatAt returns nil for a free seat and for a number out of range.
func (l *Lobby) seatAt(i int) *seat {
	if i < 0 || i >= maxSeats {
		return nil
	}
	return l.seats[i]
}

func (l *Lobby) human(i int) (*seat, error) {
	s := l.seatAt(i)
	if s == nil || s.bot {
		return nil, refuse(CodeBadRequest, "There is no player in this seat.")
	}
	return s, nil
}

// taken returns the numbers of the taken seats, ascending.
func (l *Lobby) taken() []int {
	var taken []int
	for i, s := range l.seats {
		if s != nil {
			taken = append(taken, i)
		}
	}
	return taken
}

// unusedBotName returns the first name that no seat has, human or bot.
func (l *Lobby) unusedBotName() string {
	used := make(map[string]bool, maxSeats)
	for _, s := range l.seats {
		if s != nil {
			used[s.name] = true
		}
	}
	for _, name := range botNames {
		if !used[name] {
			return name
		}
	}
	return botNames[0] // not reached: a bot needs a free seat, so a name is free
}

func errLobbyFull() error { return refuse(CodeLobbyFull, "The lobby is full.") }
