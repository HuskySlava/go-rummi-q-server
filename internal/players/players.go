// Package players creates players and checks their tokens.
package players

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/big"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"go-rummi-q-server/internal/store"
)

const (
	idPrefix   = "p_"
	idLength   = 8
	idAlphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

	tokenPrefix = "tok_"
	tokenBytes  = 16 // 32 hex characters

	maxNameLength = 20
)

var (
	// ErrInvalidName is returned for a name that breaks the protocol's rules.
	ErrInvalidName = errors.New("players: invalid name")
	// ErrUnauthorized is returned for a token that belongs to no player.
	ErrUnauthorized = errors.New("players: unauthorized")
)

var tokenPattern = regexp.MustCompile(`^tok_[0-9a-f]{32}$`)

// Service creates and authenticates players. It is safe for concurrent use.
type Service struct {
	store  store.Store
	random io.Reader
	now    func() time.Time
}

// NewService returns a Service that keeps its players in s.
func NewService(s store.Store) *Service {
	return &Service{store: s, random: rand.Reader, now: time.Now}
}

// Create stores a new player and returns it with its raw token. The token can't
// be read again later: only its hash is stored. It returns ErrInvalidName if
// the name is not allowed.
func (s *Service) Create(ctx context.Context, name string) (store.Player, string, error) {
	name, err := cleanName(name)
	if err != nil {
		return store.Player{}, "", err
	}
	id, err := s.newID()
	if err != nil {
		return store.Player{}, "", err
	}
	token, err := s.newToken()
	if err != nil {
		return store.Player{}, "", err
	}

	p := store.Player{
		ID:        id,
		Name:      name,
		TokenHash: store.HashToken(token),
		CreatedAt: s.now().UTC(),
	}
	if err := s.store.PutPlayer(ctx, p); err != nil {
		return store.Player{}, "", fmt.Errorf("store player: %w", err)
	}
	return p, token, nil
}

// Authenticate returns the player who owns the raw token. It returns
// ErrUnauthorized if there is none, and another error if the store fails.
func (s *Service) Authenticate(ctx context.Context, token string) (store.Player, error) {
	if !tokenPattern.MatchString(token) {
		return store.Player{}, ErrUnauthorized
	}

	p, err := s.store.PlayerByToken(ctx, token)
	if errors.Is(err, store.ErrNotFound) {
		return store.Player{}, ErrUnauthorized
	}
	if err != nil {
		return store.Player{}, fmt.Errorf("load player: %w", err)
	}

	// Don't rely on how the store looks tokens up.
	if subtle.ConstantTimeCompare([]byte(store.HashToken(token)), []byte(p.TokenHash)) != 1 {
		return store.Player{}, ErrUnauthorized
	}
	return p, nil
}

// ## helpers ##

// cleanName trims the name and checks it.
func cleanName(name string) (string, error) {
	if !utf8.ValidString(name) {
		return "", ErrInvalidName
	}
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n < 1 || n > maxNameLength {
		return "", ErrInvalidName
	}
	if strings.ContainsFunc(name, isForbidden) || !strings.ContainsFunc(name, isVisible) {
		return "", ErrInvalidName
	}
	return name, nil
}

// isForbidden reports whether the character could break or reorder the text around
// the name. The joiners of emoji and of some scripts are fine.
func isForbidden(r rune) bool {
	return unicode.IsControl(r) || unicode.In(r, unicode.Bidi_Control, unicode.Zl, unicode.Zp)
}

// isVisible is false for spaces, and for marks and joiners that need another
// character to be seen.
func isVisible(r rune) bool {
	return unicode.In(r, unicode.L, unicode.N, unicode.P, unicode.S)
}

func (s *Service) newID() (string, error) {
	size := big.NewInt(int64(len(idAlphabet)))
	id := make([]byte, idLength)
	for i := range id {
		// rand.Int is uniform; a random byte modulo the size is not.
		n, err := rand.Int(s.random, size)
		if err != nil {
			return "", fmt.Errorf("generate player id: %w", err)
		}
		id[i] = idAlphabet[n.Int64()]
	}
	return idPrefix + string(id), nil
}

func (s *Service) newToken() (string, error) {
	b := make([]byte, tokenBytes)
	if _, err := io.ReadFull(s.random, b); err != nil {
		return "", fmt.Errorf("generate token: %w", err)
	}
	return tokenPrefix + hex.EncodeToString(b), nil
}
