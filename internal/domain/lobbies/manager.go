package lobbies

import (
	"errors"
	"fmt"
	"io"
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
	clock   clock.Clock
	think   ThinkTime
	results ResultStore

	randomMu sync.Mutex // guards random
	random   io.Reader

	mu      sync.Mutex // guards lobbies and notify
	lobbies map[string]*Lobby
	notify  func(*Lobby) // nil if nobody listens
}

// NewManager returns a Manager without lobbies. Lobby codes and shuffles come
// from random, so it must be crypto/rand outside of tests. It needs no locking
// of its own. Bots wait for a time in the range of think before they move. The
// outcome of every finished game goes to results.
func NewManager(c clock.Clock, random io.Reader, think ThinkTime, results ResultStore) *Manager {
	return &Manager{clock: c, random: random, think: think, results: results, lobbies: make(map[string]*Lobby)}
}

// SetNotify sets the function to call after every change that a lobby's timer
// has made: a timeout, the move of a bot, a freed seat or the removal. It is
// called without any lock held, so it may use the lobby and the manager.
func (m *Manager) SetNotify(fn func(*Lobby)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.notify = fn
}

// Create opens an empty lobby. turnSeconds is 0 for no timer, 30, 60 or 120.
func (m *Manager) Create(turnSeconds int) (*Lobby, error) {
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
			turnSeconds: turnSeconds,
			clock:       m.clock,
			readRandom:  m.readRandom,
			onClosed:    m.forget,
			onTimed:     m.timed,
			think:       m.think,
			move:        bot.Move,
			results:     m.results,
			status:      StatusWaiting,
			host:        noSeat,
			idleSince:   m.clock.Now(),
			version:     1,
		}
		if m.insert(l) {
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
	delete(m.lobbies, code)
	m.mu.Unlock()

	if ok {
		l.close()
	}
}

// ## helpers ##

// insert adds the lobby, unless its code is taken.
func (m *Manager) insert(l *Lobby) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, taken := m.lobbies[l.code]; taken {
		return false
	}
	m.lobbies[l.code] = l
	return true
}

// forget drops a lobby that closed itself. By now its code may belong to a
// newer lobby, which must stay.
func (m *Manager) forget(l *Lobby) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.lobbies[l.code] == l {
		delete(m.lobbies, l.code)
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
