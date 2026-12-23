package players

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"go-rummi-q-server/internal/store"
)

func TestNewServiceUsesSecureRandom(t *testing.T) {
	if NewService(store.NewMemory()).random != rand.Reader {
		t.Error("ids and tokens don't come from crypto/rand")
	}
}

func TestCreateName(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string // empty if the name is refused
	}{
		{"0 characters", "", ""},
		{"1 character", "A", "A"},
		{"20 characters", strings.Repeat("a", 20), strings.Repeat("a", 20)},
		{"21 characters", strings.Repeat("a", 21), ""},
		{"20 multi-byte characters", strings.Repeat("é", 20), strings.Repeat("é", 20)},
		{"21 multi-byte characters", strings.Repeat("é", 21), ""},
		{"only spaces", "     ", ""},
		{"surrounding spaces", "  Ada L  ", "Ada L"},
		{"20 characters after trimming", " " + strings.Repeat("a", 20) + " ", strings.Repeat("a", 20)},
		{"control character", "A\x07da", ""},
		{"newline inside", "A\nda", ""},
		{"invalid UTF-8", "A\xffda", ""},
		{"markup is kept", "<b>Ada</b>", "<b>Ada</b>"},
		{"line separator", "A\u2028da", ""},
		{"paragraph separator", "A\u2029da", ""},
		{"only a zero-width space", "\u200b", ""},
		{"only zero-width joiners", "\u200d\u200c\u2060", ""},
		{"only a combining mark", "\u0301", ""},
		{"emoji with a joiner", "\U0001F469\u200d\U0001F4BB", "\U0001F469\u200d\U0001F4BB"},
		{"only punctuation", "!?", "!?"},
		{"right-to-left letters", "\u05e2\u05d3\u05d4", "\u05e2\u05d3\u05d4"},
	}
	// Written as numbers: in the source they would reorder these lines.
	for _, r := range []rune{
		0x061C, 0x200E, 0x200F, 0x202A, 0x202B, 0x202C, 0x202D, 0x202E, 0x2066, 0x2067, 0x2068, 0x2069,
	} {
		tests = append(tests, struct{ name, input, want string }{
			fmt.Sprintf("bidi control %U", r), "Ada" + string(r) + "L", "",
		})
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, token, err := NewService(store.NewMemory()).Create(t.Context(), tt.input)
			if tt.want == "" {
				if !errors.Is(err, ErrInvalidName) {
					t.Fatalf("Create(%q) error = %v, want ErrInvalidName", tt.input, err)
				}
				if token != "" {
					t.Error("a refused name returned a token")
				}
				return
			}
			if err != nil {
				t.Fatalf("Create(%q) error: %v", tt.input, err)
			}
			if p.Name != tt.want {
				t.Errorf("name = %q, want %q", p.Name, tt.want)
			}
		})
	}
}

func TestCreateIDAndToken(t *testing.T) {
	st := store.NewMemory()
	svc := NewService(st)

	p1, token1, err := svc.Create(t.Context(), "Ada")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	p2, token2, err := svc.Create(t.Context(), "Ada")
	if err != nil {
		t.Fatalf("second Create: %v", err)
	}

	if !regexp.MustCompile(`^p_[0-9A-Za-z]{8}$`).MatchString(p1.ID) {
		t.Errorf("id = %q, wrong format", p1.ID)
	}
	if !regexp.MustCompile(`^tok_[0-9a-f]{32}$`).MatchString(token1) {
		t.Errorf("token = %q, wrong format", token1)
	}
	if p1.ID == p2.ID {
		t.Errorf("two players got the same id %q", p1.ID)
	}
	if token1 == token2 {
		t.Error("two players got the same token")
	}

	stored, err := st.PlayerByID(t.Context(), p1.ID)
	if err != nil {
		t.Fatalf("PlayerByID: %v", err)
	}
	if stored.TokenHash != store.HashToken(token1) {
		t.Errorf("stored hash = %q, want the hash of the token", stored.TokenHash)
	}
}

func TestCreateExact(t *testing.T) {
	// 0x3f is 63, outside the alphabet of 62: it must be skipped, not wrapped.
	random := []byte{0x3f, 0, 1, 2, 3, 4, 5, 6, 61}
	random = append(random, 0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15)
	now := time.Date(2030, 1, 1, 14, 0, 0, 0, time.FixedZone("", 2*60*60))

	svc := NewService(store.NewMemory())
	svc.random = bytes.NewReader(random)
	svc.now = func() time.Time { return now }

	p, token, err := svc.Create(t.Context(), "Ada")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if want := "p_0123456z"; p.ID != want {
		t.Errorf("id = %q, want %q", p.ID, want)
	}
	if want := "tok_000102030405060708090a0b0c0d0e0f"; token != want {
		t.Errorf("token = %q, want %q", token, want)
	}
	if want := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC); p.CreatedAt != want {
		t.Errorf("created at %v, want %v", p.CreatedAt, want)
	}
}

func TestCreateRandomFails(t *testing.T) {
	for _, size := range []int{0, idLength} { // fails in the id, then in the token
		svc := NewService(store.NewMemory())
		svc.random = bytes.NewReader(make([]byte, size))
		if _, token, err := svc.Create(t.Context(), "Ada"); err == nil || token != "" {
			t.Errorf("with %d random bytes: token %q, error %v, want only an error", size, token, err)
		}
	}
}

func TestAuthenticate(t *testing.T) {
	svc := NewService(store.NewMemory())
	want, token, err := svc.Create(t.Context(), "Ada")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	got, err := svc.Authenticate(t.Context(), token)
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}
	if got != want {
		t.Errorf("Authenticate = %+v, want %+v", got, want)
	}

	refused := map[string]string{
		"empty":        "",
		"unknown":      "tok_" + strings.Repeat("0", 32),
		"player id":    want.ID,
		"token hash":   store.HashToken(token),
		"no prefix":    strings.TrimPrefix(token, "tok_"),
		"too short":    token[:len(token)-1],
		"too long":     token + "0",
		"newline":      token + "\n",
		"not hex":      "tok_" + strings.Repeat("g", 32),
		"upper prefix": "TOK_" + strings.TrimPrefix(token, "tok_"),
	}
	for name, token := range refused {
		t.Run(name, func(t *testing.T) {
			if _, err := svc.Authenticate(t.Context(), token); !errors.Is(err, ErrUnauthorized) {
				t.Errorf("error = %v, want ErrUnauthorized", err)
			}
		})
	}
}

// fakeStore returns fixed answers. Other methods panic.
type fakeStore struct {
	store.Store
	player store.Player
	err    error
}

func (f fakeStore) PutPlayer(context.Context, store.Player) error { return f.err }

func (f fakeStore) PlayerByToken(context.Context, string) (store.Player, error) {
	return f.player, f.err
}

func TestStoreFails(t *testing.T) {
	errStore := errors.New("store is down")
	svc := NewService(fakeStore{err: errStore})

	if _, token, err := svc.Create(t.Context(), "Ada"); !errors.Is(err, errStore) || token != "" {
		t.Errorf("Create = token %q, error %v, want only the store's error", token, err)
	}

	_, err := svc.Authenticate(t.Context(), "tok_"+strings.Repeat("0", 32))
	if !errors.Is(err, errStore) || errors.Is(err, ErrUnauthorized) {
		t.Errorf("Authenticate error = %v, want the store's error", err)
	}
}

func TestAuthenticateChecksHash(t *testing.T) {
	// A store that returns the wrong player must not log anyone in.
	svc := NewService(fakeStore{player: store.Player{ID: "p_1", TokenHash: store.HashToken("other")}})
	if _, err := svc.Authenticate(t.Context(), "tok_"+strings.Repeat("0", 32)); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("error = %v, want ErrUnauthorized", err)
	}
}
