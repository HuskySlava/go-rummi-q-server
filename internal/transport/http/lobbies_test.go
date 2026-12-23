package transport

import (
	"errors"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"go-rummi-q-server/internal/clock/clocktest"
	"go-rummi-q-server/internal/domain/lobbies"
	"go-rummi-q-server/internal/protocoltest"
	"go-rummi-q-server/internal/store"
)

// testStart is what the clock of the lobbies shows until a test moves it.
var testStart = time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)

func newTimedLobbies() (*lobbies.Manager, *clocktest.Fake) {
	return newReportingLobbies(store.NewMemory(), slog.New(slog.DiscardHandler))
}

// newReportingLobbies returns a manager that reports to results.
func newReportingLobbies(results lobbies.ResultStore, logger *slog.Logger) (*lobbies.Manager, *clocktest.Fake) {
	c := clocktest.New(testStart)
	return lobbies.NewManager(c, rand.NewChaCha8([32]byte{1}), lobbies.ThinkTime{}, 0, results, logger), c
}

func newTestLobbies() *lobbies.Manager {
	manager, _ := newTimedLobbies()
	return manager
}

// newLobbyRouter returns a router over the manager, and the token of a player.
func newLobbyRouter(t *testing.T, manager *lobbies.Manager) (http.Handler, string) {
	t.Helper()
	h := NewRouter(testDeps(manager))
	return h, newToken(t, h)
}

// newToken creates a player through the API.
func newToken(t *testing.T, h http.Handler) string {
	t.Helper()
	token, _ := parseObject(t, postPlayer(h, `{"name": "Ada"}`).Body.String())["token"].(string)
	if token == "" {
		t.Fatal("player not created")
	}
	return token
}

func postLobby(h http.Handler, token, body string) *httptest.ResponseRecorder {
	return send(h, "POST", "/api/lobbies", body, map[string]string{
		"Content-Type":  jsonType,
		"Authorization": "Bearer " + token,
	})
}

func TestCreateLobby(t *testing.T) {
	manager := newTestLobbies()
	h, token := newLobbyRouter(t, manager)
	tests := []struct {
		body string
		want int // turn seconds, -1 if refused
	}{
		{`{"turn_seconds": 0}`, 0},
		{`{"turn_seconds": 30}`, 30},
		{`{"turn_seconds": 60}`, 60},
		{`{"turn_seconds": 120}`, 120},
		{`{}`, 60},
		{`{"turn_seconds": 45}`, -1},
		{`{"turn_seconds": -1}`, -1},
		{`{"turn_seconds": "60"}`, -1},
	}
	for _, tt := range tests {
		t.Run(tt.body, func(t *testing.T) {
			w := postLobby(h, token, tt.body)
			if tt.want < 0 {
				checkError(t, w, http.StatusBadRequest, codeBadRequest)
				return
			}
			if w.Code != http.StatusCreated {
				t.Fatalf("status = %d, want 201, body %s", w.Code, w.Body)
			}
			protocoltest.SameShape(t, protocoltest.Example(t, protocolPath, "lobby_created"), w.Body.Bytes())

			code, _ := parseObject(t, w.Body.String())["code"].(string)
			lobby, ok := manager.Get(code)
			if !ok {
				t.Fatalf("no lobby with the code %q", code)
			}
			if got := lobby.View(0).Lobby.TurnSeconds; got != tt.want {
				t.Errorf("turn seconds = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestCreateLobbyHints(t *testing.T) {
	manager := newTestLobbies()
	h, token := newLobbyRouter(t, manager)
	tests := []struct {
		body        string
		ok          bool
		hints       bool
		turnSeconds int
	}{
		{`{"hints": true}`, true, true, 60},
		{`{"hints": false}`, true, false, 60},
		{`{}`, true, true, 60},
		{`{"turn_seconds": 30, "hints": false}`, true, false, 30},
		{body: `{"hints": "true"}`},
		{body: `{"hints": 1}`},
		{body: `{"hints": null}`},
		{body: `{"hints": []}`},
		{body: `{"hints": {}}`},
	}
	for _, tt := range tests {
		t.Run(tt.body, func(t *testing.T) {
			w := postLobby(h, token, tt.body)
			if !tt.ok {
				checkError(t, w, http.StatusBadRequest, codeBadRequest)
				inner, _ := parseObject(t, w.Body.String())["error"].(map[string]any)
				if got := inner["message"]; got != "Hints must be true or false." {
					t.Errorf("message = %q", got)
				}
				return
			}
			if w.Code != http.StatusCreated {
				t.Fatalf("status = %d, want 201, body %s", w.Code, w.Body)
			}
			code, _ := parseObject(t, w.Body.String())["code"].(string)
			lobby, ok := manager.Get(code)
			if !ok {
				t.Fatalf("no lobby with the code %q", code)
			}
			if got := lobby.View(0).Lobby; got.Hints != tt.hints || got.TurnSeconds != tt.turnSeconds {
				t.Errorf("hints %v, turn seconds %d; want %v, %d", got.Hints, got.TurnSeconds, tt.hints, tt.turnSeconds)
			}
		})
	}
}

func TestCreateLobbyTileCounts(t *testing.T) {
	tests := []struct {
		body       string
		ok         bool
		tileCounts bool
		hints      bool
	}{
		{`{"tile_counts": true}`, true, true, true},
		{`{"tile_counts": false}`, true, false, true},
		{`{}`, true, true, true},
		{`{"hints": false}`, true, true, false},
		{`{"hints": false, "tile_counts": true}`, true, true, false},
		{`{"hints": true, "tile_counts": false}`, true, false, true},
		{`{"hints": false, "tile_counts": false}`, true, false, false},
		{body: `{"tile_counts": "true"}`},
		{body: `{"tile_counts": 1}`},
		{body: `{"tile_counts": null}`},
		{body: `{"tile_counts": []}`},
		{body: `{"tile_counts": {}}`},
	}
	for _, tt := range tests {
		t.Run(tt.body, func(t *testing.T) {
			manager := newTestLobbies() // a new one, because of the limit per player
			h, token := newLobbyRouter(t, manager)
			w := postLobby(h, token, tt.body)
			if !tt.ok {
				checkError(t, w, http.StatusBadRequest, codeBadRequest)
				inner, _ := parseObject(t, w.Body.String())["error"].(map[string]any)
				if got := inner["message"]; got != "Tile counts must be true or false." {
					t.Errorf("message = %q", got)
				}
				return
			}
			if w.Code != http.StatusCreated {
				t.Fatalf("status = %d, want 201, body %s", w.Code, w.Body)
			}
			code, _ := parseObject(t, w.Body.String())["code"].(string)
			lobby, ok := manager.Get(code)
			if !ok {
				t.Fatalf("no lobby with the code %q", code)
			}
			if got := lobby.View(0).Lobby; got.TileCounts != tt.tileCounts || got.Hints != tt.hints {
				t.Errorf("tile counts %v, hints %v; want %v, %v", got.TileCounts, got.Hints, tt.tileCounts, tt.hints)
			}
		})
	}
}

func TestCreateLobbyUnauthorized(t *testing.T) {
	h, _ := newLobbyRouter(t, newTestLobbies())
	checkError(t, postLobby(h, "", `{}`), http.StatusUnauthorized, codeUnauthorized)
}

func TestCreateLobbyFails(t *testing.T) {
	broken := iotest.ErrReader(errors.New("secret cause"))
	manager := lobbies.NewManager(clocktest.New(testStart), broken, lobbies.ThinkTime{}, 0, store.NewMemory(),
		slog.New(slog.DiscardHandler))
	h, token := newLobbyRouter(t, manager)
	w := postLobby(h, token, `{}`)
	checkError(t, w, http.StatusInternalServerError, codeInternal)
	if strings.Contains(w.Body.String(), "secret") {
		t.Errorf("the response exposes the cause: %s", w.Body)
	}
}

func TestTooManyLobbies(t *testing.T) {
	manager := newTestLobbies()
	h, token := newLobbyRouter(t, manager)
	var code string
	for i := range 5 {
		w := postLobby(h, token, `{}`)
		if w.Code != http.StatusCreated {
			t.Fatalf("lobby %d: status = %d, body %s", i+1, w.Code, w.Body)
		}
		code, _ = parseObject(t, w.Body.String())["code"].(string)
	}
	w := postLobby(h, token, `{}`)
	checkError(t, w, http.StatusTooManyRequests, codeRateLimited)
	if got := w.Header().Get("Retry-After"); got != "" {
		t.Errorf("Retry-After = %q, but nobody knows when a lobby ends", got)
	}

	manager.Remove(code)
	if w := postLobby(h, token, `{}`); w.Code != http.StatusCreated {
		t.Errorf("after a removal: status = %d, want 201", w.Code)
	}
}

func TestLobbyInfo(t *testing.T) {
	manager := newTestLobbies()
	h, _ := newLobbyRouter(t, manager)
	lobby, err := manager.Create("p_1", 60, true, true)
	if err != nil {
		t.Fatal(err)
	}
	get := func(code string) *httptest.ResponseRecorder {
		return send(h, "GET", "/api/lobbies/"+code, "", nil)
	}

	for taken, id := range []string{"", "p_1", "p_2"} {
		if id != "" {
			if _, err := lobby.Join(lobbies.Player{ID: id, Name: id}); err != nil {
				t.Fatal(err)
			}
		}
		for _, code := range []string{lobby.Code(), strings.ToLower(lobby.Code())} {
			w := get(code)
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, body %s", w.Code, w.Body)
			}
			protocoltest.SameShape(t, protocoltest.Example(t, protocolPath, "lobby_info"), w.Body.Bytes())
			info := parseObject(t, w.Body.String())
			if info["code"] != lobby.Code() || info["status"] != "waiting" ||
				info["seats_taken"] != float64(taken) || info["seats_total"] != 4.0 {
				t.Errorf("info = %v, want %d of 4 seats taken", info, taken)
			}
		}
	}

	checkError(t, get("AAAAAA"), http.StatusNotFound, codeNotFound)
}

func TestWriteLobbyError(t *testing.T) {
	tests := []struct {
		err    error
		status int
		code   string
	}{
		{&lobbies.Error{Code: lobbies.CodeBadRequest, Message: "No."}, 400, "bad_request"},
		{&lobbies.Error{Code: lobbies.CodeNotFound, Message: "No."}, 404, "not_found"},
		{&lobbies.Error{Code: lobbies.CodeLobbyFull, Message: "No."}, 409, "lobby_full"},
		{&lobbies.Error{Code: lobbies.CodeGameInProgress, Message: "No."}, 409, "game_in_progress"},
		{lobbies.ErrTooManyLobbies, 429, "rate_limited"},
		{&lobbies.Error{Code: lobbies.CodeInternal, Message: "No."}, 500, "internal"},
		{&lobbies.Error{Code: lobbies.CodeNotHost, Message: "No."}, 500, "internal"}, // WebSocket only
		{errors.New("other"), 500, "internal"},
	}
	for _, tt := range tests {
		w := httptest.NewRecorder()
		writeLobbyError(w, slog.New(slog.DiscardHandler), "test", tt.err)
		checkError(t, w, tt.status, tt.code)
	}
}
