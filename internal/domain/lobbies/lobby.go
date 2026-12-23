package lobbies

import (
	"fmt"
	"log/slog"
	"math/rand/v2"
	"sync"
	"time"

	"go-rummi-q-server/internal/clock"
	"go-rummi-q-server/internal/domain/bot"
	"go-rummi-q-server/internal/domain/game"
	"go-rummi-q-server/internal/store"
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
	creator     string // a player id, for the limit per player
	turnSeconds int
	hints       bool // only passed on to the clients, which work the hints out
	tileCounts  bool // if false, View hides the tile counts of the others during a game
	logger      *slog.Logger
	clock       clock.Clock
	readRandom  func([]byte) error
	onClosed    func(*Lobby)      // called without mu after the lobby closed itself
	onTimed     func(*Lobby)      // called without mu after a change made by the timer
	onArranged  func(*Lobby, int) // called without mu after a bot in the seat made a step
	think       ThinkTime
	stepPause   time.Duration                         // between the steps of a bot; 0 for no steps
	move        func(bot.View, *rand.Rand) bot.Action // bot.Move outside of tests
	results     ResultStore                           // never called with mu held

	mu            sync.Mutex // guards everything below
	status        Status
	seats         [maxSeats]*seat // nil if free
	host          int             // noSeat without a human
	game          *game.Game      // nil while waiting
	turnStartedAt time.Time       // only valid while playing
	botThink      time.Duration   // from turnStartedAt; only valid in a bot's turn
	botRandom     *rand.Rand      // for the bots; nil while waiting
	arranging     *Arranging      // the last one of this turn; nil if there is none
	plan          *botPlan        // nil unless a bot is placing its tiles
	idleSince     time.Time       // zero while a human is connected
	timer         clock.Timer     // for the next event; nil if there is none
	version       int             // only raised by changed
	closed        bool            // for good, and removed from the manager
	pending       []store.Result  // of finished games, until ReportResults
}

// seat is a taken seat.
type seat struct {
	playerID  string // empty for a bot
	name      string
	bot       bool
	ready     bool
	connected bool // a human with an open connection; not used for bots
	left      bool // a human who left during the game

	disconnectedAt time.Time // only valid for a human who is not connected
}

// Code returns the lobby's code.
func (l *Lobby) Code() string { return l.code }

// Info returns the public facts about the lobby.
func (l *Lobby) Info() Info {
	l.mu.Lock()
	defer l.mu.Unlock()
	return Info{Code: l.code, Status: l.status, SeatsTaken: len(l.taken()), SeatsTotal: maxSeats}
}

// Closed reports whether the lobby is gone. It never opens again.
func (l *Lobby) Closed() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.closed
}

// ## Seats ##

// Join gives the player the lowest free seat and returns it. A player who has a
// seat gets the same one again, in every status. It also marks the seat as
// connected: in a separate step, the timer could free it in between.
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
			if s.left || !s.connected {
				s.left = false
				s.connected = true
				l.changed()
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
	l.seats[free] = &seat{playerID: p.ID, name: p.Name, connected: true}
	if l.host == noSeat {
		l.host = free
	}
	l.changed()
	return free, nil
}

// Leave frees the seat of a human while waiting. Later the seat stays theirs and
// they can join again. When the last human leaves, the lobby is removed.
func (l *Lobby) Leave(seat int) error {
	empty, err := l.leave(seat)
	if empty {
		// The manager takes its own lock, so ours must be released by now.
		l.onClosed(l)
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
		if connected {
			s.connected = true
		} else {
			l.disconnect(s)
		}
		l.changed()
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
		l.changed()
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
			l.changed()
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
	l.changed()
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

// Play replaces the table with the one the seat wants, given as tile ids. It may
// end the game: see ReportResults.
func (l *Lobby) Play(seat int, table [][]string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.play(seat, table)
}

// Draw takes a tile for the seat, or passes when the pool is empty. It may end
// the game: see ReportResults.
func (l *Lobby) Draw(seat int) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.draw(seat)
}

// ## helpers ##

// All helpers but leave, open and close need mu to be held.

// play does the work of Play.
func (l *Lobby) play(seat int, table [][]string) error {
	if err := l.checkTurn(seat); err != nil {
		return err
	}
	melds, err := parseTable(table)
	if err != nil {
		return moveError(err)
	}
	if err := l.game.Play(seat, melds); err != nil {
		return moveError(err)
	}
	l.moved()
	return nil
}

// parseTable converts tile ids to tiles. It fails with a *game.PlayError.
func parseTable(table [][]string) ([][]game.Tile, error) {
	melds := make([][]game.Tile, len(table))
	for i, ids := range table {
		melds[i] = make([]game.Tile, len(ids))
		for j, id := range ids {
			t, err := game.ParseTile(id)
			if err != nil {
				// Nobody owns a tile that doesn't exist.
				return nil, &game.PlayError{Code: game.CodeTilesNotOwned}
			}
			melds[i][j] = t
		}
	}
	return melds, nil
}

// draw does the work of Draw.
func (l *Lobby) draw(seat int) error {
	if err := l.checkTurn(seat); err != nil {
		return err
	}
	if err := l.game.Draw(seat); err != nil {
		return moveError(err)
	}
	l.moved()
	return nil
}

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

	if l.status == StatusWaiting {
		l.freeSeat(seat)
	} else {
		s.left = true
		l.disconnect(s)
	}
	l.closed = l.lowestHuman() == noSeat
	l.changed()
	return l.closed, nil
}

// open starts the timer of a new lobby.
func (l *Lobby) open() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.rearm()
}

// close refuses all changes from now on.
func (l *Lobby) close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closed = true
	l.rearm() // stops the timer
}

// disconnect marks a human's seat as not connected. If it already was, the time
// of that stays.
func (l *Lobby) disconnect(s *seat) {
	if s.connected {
		s.connected = false
		s.disconnectedAt = l.clock.Now()
	}
}

// freeSeat empties the seat of a human while waiting. If the host sat there, the
// lowest other human is the new host.
func (l *Lobby) freeSeat(seat int) {
	l.seats[seat] = nil
	if l.host == seat {
		l.host = l.lowestHuman()
	}
}

// lowestHuman returns the lowest seat of a human who has not left, or noSeat.
func (l *Lobby) lowestHuman() int {
	for i, s := range l.seats {
		if s != nil && !s.bot && !s.left {
			return i
		}
	}
	return noSeat
}

// newGame deals a game to the taken seats. If it fails, nothing has changed.
func (l *Lobby) newGame() error {
	// The bots get a seed of their own, so that the shuffle stays out of their
	// reach.
	var gameSeed, botSeed [32]byte
	for _, seed := range [][]byte{gameSeed[:], botSeed[:]} {
		if err := l.readRandom(seed); err != nil {
			return internalError(fmt.Errorf("read game seed: %w", err))
		}
	}
	g, err := game.New(l.taken(), rand.New(rand.NewChaCha8(gameSeed)))
	if err != nil {
		return internalError(err)
	}
	l.game = g
	l.botRandom = rand.New(rand.NewChaCha8(botSeed))
	l.status = StatusPlaying
	l.startTurn()
	l.changed()
	return nil
}

// startTurn sets the times of a new turn, and forgets what was only true for the
// last one. It also runs after the last turn of a game.
func (l *Lobby) startTurn() {
	l.arranging, l.plan = nil, nil
	l.turnStartedAt = l.clock.Now()
	if l.seats[l.game.TurnSeat()].bot {
		l.botThink = l.think.pick(l.botRandom)
	}
}

// moved updates the lobby after an accepted move or a timeout.
func (l *Lobby) moved() {
	l.startTurn()
	if result, over := l.game.Result(); over {
		l.status = StatusFinished
		// Added, not replaced: a quick rematch may end before the last report.
		l.pending = append(l.pending, l.humanResults(result)...)
	}
	l.changed()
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
	taken := make([]int, 0, maxSeats)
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
