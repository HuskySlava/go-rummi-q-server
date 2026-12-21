package store

import (
	"cmp"
	"context"
	"slices"
	"sync"
)

var _ Store = (*Memory)(nil)

// Memory is a Store that lives in the process. Its data is lost on restart.
type Memory struct {
	mu        sync.RWMutex
	players   map[string]Player   // by player ID
	tokens    map[string]string   // token hash to player ID
	standings map[string]Standing // by player ID
}

// NewMemory returns an empty in-memory store.
func NewMemory() *Memory {
	return &Memory{
		players:   make(map[string]Player),
		tokens:    make(map[string]string),
		standings: make(map[string]Standing),
	}
}

// PutPlayer implements Store.
func (m *Memory) PutPlayer(_ context.Context, p Player) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	// A replaced token must stop working.
	if old, ok := m.players[p.ID]; ok && m.tokens[old.TokenHash] == p.ID {
		delete(m.tokens, old.TokenHash)
	}
	m.players[p.ID] = p
	m.tokens[p.TokenHash] = p.ID
	return nil
}

// PlayerByToken implements Store.
func (m *Memory) PlayerByToken(_ context.Context, token string) (Player, error) {
	hash := HashToken(token)

	m.mu.RLock()
	defer m.mu.RUnlock()

	id, ok := m.tokens[hash]
	if !ok {
		return Player{}, ErrNotFound
	}
	return m.players[id], nil
}

// PlayerByID implements Store.
func (m *Memory) PlayerByID(_ context.Context, id string) (Player, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	p, ok := m.players[id]
	if !ok {
		return Player{}, ErrNotFound
	}
	return p, nil
}

// AddResult implements Store.
func (m *Memory) AddResult(_ context.Context, r Result) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	s := m.standings[r.PlayerID]
	s.PlayerID = r.PlayerID
	s.PlayerName = r.PlayerName
	s.Games++
	if r.Won {
		s.Wins++
	}
	s.Score += r.Score
	m.standings[r.PlayerID] = s
	return nil
}

// Top implements Store.
func (m *Memory) Top(_ context.Context, n int) ([]Standing, error) {
	if n <= 0 {
		return []Standing{}, nil
	}

	m.mu.RLock()
	all := make([]Standing, 0, len(m.standings))
	for _, s := range m.standings {
		all = append(all, s)
	}
	m.mu.RUnlock()

	slices.SortFunc(all, func(a, b Standing) int {
		return cmp.Or(
			cmp.Compare(b.Score, a.Score),
			cmp.Compare(b.Wins, a.Wins),
			cmp.Compare(b.PlayerID, a.PlayerID),
		)
	})
	return all[:min(n, len(all))], nil
}
