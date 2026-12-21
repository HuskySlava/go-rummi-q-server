package lobbies

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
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

// Manager creates lobbies and finds them by code. It is safe for concurrent use.
type Manager struct {
	now func() time.Time

	randomMu sync.Mutex // guards random
	random   io.Reader

	mu      sync.Mutex // guards lobbies
	lobbies map[string]*Lobby
}

// NewManager returns a Manager without lobbies. Lobby codes and shuffles come
// from random, so it must be crypto/rand outside of tests. It needs no locking
// of its own.
func NewManager(now func() time.Time, random io.Reader) *Manager {
	return &Manager{now: now, random: random, lobbies: make(map[string]*Lobby)}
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
			now:         m.now,
			readRandom:  m.readRandom,
			onEmpty:     m.forget,
			status:      StatusWaiting,
			host:        noSeat,
			version:     1,
		}
		if m.insert(l) {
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
