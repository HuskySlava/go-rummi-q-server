package lobbies

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"strings"
	"sync"
	"time"

	"go-rummi-q-server/internal/clock"
	"go-rummi-q-server/internal/domain/bot"
)

const (
	codeLength   = 6
	codeAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"

	// codeByteLimit is the largest multiple of the alphabet's size that fits in
	// a byte. Bytes from there on would make the first letters more likely.
	codeByteLimit = 256 - 256%len(codeAlphabet)

	// maxCodeAttempts is only reached if the random source is broken: there are
	// almost 900 million codes.
	maxCodeAttempts = 10

	// The most live lobbies, in total and created by one player.
	maxLobbies          = 5000
	maxLobbiesPerPlayer = 5
)

// ThinkTime is the range of time that a bot waits before it moves. The zero
// ThinkTime means that it moves at once.
type ThinkTime struct {
	Min, Max time.Duration
}

// DefaultThinkTime returns the range for real games: long enough to follow what
// the bots do.
func DefaultThinkTime() ThinkTime {
	return ThinkTime{Min: 700 * time.Millisecond, Max: 1800 * time.Millisecond}
}

// pick returns a random time in the range, both ends included.
func (t ThinkTime) pick(r *rand.Rand) time.Duration {
	if t.Max <= t.Min {
		return t.Min
	}
	return t.Min + time.Duration(r.Int64N(int64(t.Max-t.Min)+1))
}

// Manager creates lobbies and finds them by code. It is safe for concurrent use.
type Manager struct {
	clock     clock.Clock
	think     ThinkTime
	stepPause time.Duration
	results   ResultStore
	logger    *slog.Logger

	randomMu sync.Mutex // guards random
	random   io.Reader

	mu              sync.Mutex // guards everything below
	lobbies         map[string]*Lobby
	created         map[string]int    // live lobbies by the id of their creator, never 0
	notify          func(*Lobby)      // nil if nobody listens
	notifyArranging func(*Lobby, int) // the same
}

// NewManager returns a Manager without lobbies. Lobby codes and shuffles come
// from random, so it must be crypto/rand outside of tests. It needs no locking
// of its own. Bots wait for a time in the range of think before they move, and
// then stepPause after each meld that they place; with 0 they play at once. The
// outcome of every finished game goes to results.
func NewManager(
	c clock.Clock, random io.Reader, think ThinkTime, stepPause time.Duration, results ResultStore, logger *slog.Logger,
) *Manager {
	return &Manager{
		clock:     c,
		random:    random,
		think:     think,
		stepPause: stepPause,
		results:   results,
		logger:    logger,
		lobbies:   make(map[string]*Lobby),
		created:   make(map[string]int),
	}
}

// SetNotify sets the function to call after every change that a lobby's timer
// has made: a timeout, the move of a bot, a freed seat or the removal. It is
// called without any lock held, so it may use the lobby and the manager.
func (m *Manager) SetNotify(fn func(*Lobby)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.notify = fn
}

// SetNotifyArranging sets the function to call after every step of a bot that
// places its tiles, with the bot's seat. The table is in Lobby.Arranging. Like
// that of SetNotify, it is called without any lock held.
func (m *Manager) SetNotifyArranging(fn func(l *Lobby, seat int)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.notifyArranging = fn
}

// Create opens an empty lobby for the player with the id, who gets no seat yet.
// turnSeconds is 0 for no timer, 30, 60 or 120. hints says whether the clients
// offer hints; the lobby only passes it on. tileCounts says whether the players
// see during a game how many tiles the others hold. Create returns
// ErrTooManyLobbies while a limit is reached.
func (m *Manager) Create(playerID string, turnSeconds int, hints, tileCounts bool) (*Lobby, error) {
	switch turnSeconds {
	case 0, 30, 60, 120:
	default:
		return nil, refuse(CodeBadRequest, "The turn time must be 0, 30, 60 or 120 seconds.")
	}

	for range maxCodeAttempts {
		code, err := m.newCode()
		if err != nil {
			return nil, internalError(err)
		}
		l := &Lobby{
			code:        code,
			creator:     playerID,
			turnSeconds: turnSeconds,
			hints:       hints,
			tileCounts:  tileCounts,
			logger:      m.logger,
			clock:       m.clock,
			readRandom:  m.readRandom,
			onClosed:    m.forget,
			onTimed:     m.timed,
			onArranged:  m.arranged,
			think:       m.think,
			stepPause:   m.stepPause,
			move:        bot.Move,
			results:     m.results,
			status:      StatusWaiting,
			host:        noSeat,
			idleSince:   m.clock.Now(),
			version:     1,
		}
		inserted, err := m.insert(l)
		if err != nil {
			return nil, err
		}
		if inserted {
			// Not earlier, so that a taken code leaves no timer behind.
			l.open()
			return l, nil
		}
	}
	return nil, internalError(errors.New("no free lobby code found"))
}

// Get returns the lobby with the code, in upper or lower case.
func (m *Manager) Get(code string) (*Lobby, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, ok := m.lobbies[strings.ToUpper(code)]
	return l, ok
}

// Remove closes the lobby with the code, if there is one. Whoever still holds
// the lobby can't change it any more.
func (m *Manager) Remove(code string) {
	code = strings.ToUpper(code)
	m.mu.Lock()
	l, ok := m.lobbies[code]
	if ok {
		m.drop(l)
	}
	m.mu.Unlock()

	if ok {
		l.close()
	}
}

// ## helpers ##

// insert adds the lobby. It reports false if the code is taken, and fails if a
// limit is reached. Both limits are checked under the same lock as the insert, so
// that parallel calls can't get past them.
func (m *Manager) insert(l *Lobby) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.lobbies) >= maxLobbies || m.created[l.creator] >= maxLobbiesPerPlayer {
		return false, ErrTooManyLobbies
	}
	if _, taken := m.lobbies[l.code]; taken {
		return false, nil
	}
	m.lobbies[l.code] = l
	m.created[l.creator]++
	return true, nil
}

// drop is the opposite of insert. It needs mu to be held and the lobby to be in
// the map.
func (m *Manager) drop(l *Lobby) {
	delete(m.lobbies, l.code)
	m.created[l.creator]--
	if m.created[l.creator] == 0 {
		delete(m.created, l.creator)
	}
}

// forget drops a lobby that closed itself. By now its code may belong to a
// newer lobby, which must stay.
func (m *Manager) forget(l *Lobby) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.lobbies[l.code] == l {
		m.drop(l)
	}
}

// timed tells the listener about a change made by the lobby's timer.
func (m *Manager) timed(l *Lobby) {
	m.mu.Lock()
	notify := m.notify
	m.mu.Unlock()
	if notify != nil {
		notify(l)
	}
}

// arranged tells the listener about a step of the bot in the seat.
func (m *Manager) arranged(l *Lobby, seat int) {
	m.mu.Lock()
	notify := m.notifyArranging
	m.mu.Unlock()
	if notify != nil {
		notify(l, seat)
	}
}

func (m *Manager) newCode() (string, error) {
	code := make([]byte, 0, codeLength)
	buf := make([]byte, codeLength)
	for {
		if err := m.readRandom(buf); err != nil {
			return "", fmt.Errorf("generate lobby code: %w", err)
		}
		for _, b := range buf {
			if int(b) >= codeByteLimit {
				continue
			}
			code = append(code, codeAlphabet[int(b)%len(codeAlphabet)])
			if len(code) == codeLength {
				return string(code), nil
			}
		}
	}
}

// readRandom fills buf from the random source.
func (m *Manager) readRandom(buf []byte) error {
	m.randomMu.Lock()
	defer m.randomMu.Unlock()
	_, err := io.ReadFull(m.random, buf)
	return err
}
