package transport

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"go-rummi-q-server/internal/clock/clocktest"
	"go-rummi-q-server/internal/domain/lobbies"
	"go-rummi-q-server/internal/players"
	"go-rummi-q-server/internal/store"
)

const (
	protocolPath = "../../../docs/PROTOCOL.md"
	jsonType     = "application/json"
)

// testDeps returns what every router needs: a new store, no logs, and a time that
// stands still.
func testDeps(manager *lobbies.Manager) Deps {
	c := clocktest.New(testStart)
	return Deps{
		Players: players.NewService(store.NewMemory()),
		Lobbies: manager,
		Logger:  slog.New(slog.DiscardHandler),
		Now:     c.Now,
		Clock:   c,
	}
}

// newTestRouter returns a new router. Each of configure may change its Deps.
func newTestRouter(configure ...func(*Deps)) http.Handler {
	deps := testDeps(newTestLobbies())
	for _, f := range configure {
		f(&deps)
	}
	return NewRouter(deps)
}

func send(h http.Handler, method, path, body string, header map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	for k, v := range header {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func postPlayer(h http.Handler, body string) *httptest.ResponseRecorder {
	return send(h, "POST", "/api/players", body, map[string]string{"Content-Type": jsonType})
}

func getMe(h http.Handler, authorization string) *httptest.ResponseRecorder {
	return send(h, "GET", "/api/players/me", "", map[string]string{"Authorization": authorization})
}

func parseObject(t *testing.T, data string) map[string]any {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal([]byte(data), &v); err != nil {
		t.Fatalf("not a JSON object: %v\n%s", err, data)
	}
	return v
}

func checkKeys(t *testing.T, got map[string]any, want ...string) {
	t.Helper()
	keys := slices.Sorted(maps.Keys(got))
	slices.Sort(want)
	if !slices.Equal(keys, want) {
		t.Errorf("keys = %v, want %v", keys, want)
	}
}

// checkError checks the status, the code and the protocol's error shape.
func checkError(t *testing.T, w *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if w.Code != status {
		t.Errorf("status = %d, want %d", w.Code, status)
	}
	if got := w.Header().Get("Content-Type"); got != jsonType {
		t.Errorf("content type = %q, want %q", got, jsonType)
	}
	body := parseObject(t, w.Body.String())
	checkKeys(t, body, "error")
	inner, ok := body["error"].(map[string]any)
	if !ok {
		t.Fatalf("error is not an object: %s", w.Body)
	}
	checkKeys(t, inner, "code", "message")
	if inner["code"] != code {
		t.Errorf("code = %v, want %q", inner["code"], code)
	}
	if inner["message"] == "" {
		t.Error("message is empty")
	}
}

// protocolExample returns a named JSON example from docs/PROTOCOL.md.
func protocolExample(t *testing.T, name string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(protocolPath)
	if err != nil {
		t.Fatalf("read protocol: %v", err)
	}
	_, rest, ok := strings.Cut(string(data), "<!-- example: "+name+" -->\n```json\n")
	if !ok {
		t.Fatalf("example %q not found", name)
	}
	block, _, ok := strings.Cut(rest, "\n```")
	if !ok {
		t.Fatalf("example %q is not closed", name)
	}
	return parseObject(t, block)
}

func TestCreateAndReadPlayer(t *testing.T) {
	h := newTestRouter()

	w := postPlayer(h, `{"name": "  Ada ", "unknown": 1}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("create: status = %d, body %s", w.Code, w.Body)
	}
	if got := w.Header().Get("Content-Type"); got != jsonType {
		t.Errorf("content type = %q, want %q", got, jsonType)
	}
	created := parseObject(t, w.Body.String())
	checkKeys(t, created, slices.Collect(maps.Keys(protocolExample(t, "player_created")))...)
	if created["name"] != "Ada" {
		t.Errorf("name = %v, want Ada", created["name"])
	}
	token, _ := created["token"].(string)
	if token == "" {
		t.Fatal("no token in the response")
	}

	for _, scheme := range []string{"Bearer ", "bearer "} {
		w = getMe(h, scheme+token)
		if w.Code != http.StatusOK {
			t.Fatalf("me with %q: status = %d, body %s", scheme, w.Code, w.Body)
		}
		raw := w.Body.String()
		me := parseObject(t, raw)
		checkKeys(t, me, "player_id", "name")
		if me["player_id"] != created["player_id"] || me["name"] != "Ada" {
			t.Errorf("me = %v, want the created player %v", me, created["player_id"])
		}
		if strings.Contains(raw, token) {
			t.Error("the response contains the token")
		}
		if strings.Contains(raw, store.HashToken(token)) {
			t.Error("the response contains the token's hash")
		}
	}
}

func TestCreatePlayerNames(t *testing.T) {
	tests := []struct {
		name string
		body string
		ok   bool
	}{
		{"0 characters", `{"name": ""}`, false},
		{"1 character", `{"name": "A"}`, true},
		{"20 characters", `{"name": "` + strings.Repeat("a", 20) + `"}`, true},
		{"21 characters", `{"name": "` + strings.Repeat("a", 21) + `"}`, false},
		{"20 multi-byte characters", `{"name": "` + strings.Repeat("é", 20) + `"}`, true},
		{"only spaces", `{"name": "    "}`, false},
		{"control character", `{"name": "A\u0007da"}`, false},
		{"invalid UTF-8", "{\"name\": \"A\xffda\"}", false},
		{"missing", `{}`, false},
		{"null body", `null`, false},
		{"not a string", `{"name": 7}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := postPlayer(newTestRouter(), tt.body)
			if !tt.ok {
				checkError(t, w, http.StatusBadRequest, codeBadRequest)
				return
			}
			if w.Code != http.StatusCreated {
				t.Errorf("status = %d, want 201, body %s", w.Code, w.Body)
			}
		})
	}
}

func TestCreatePlayerBody(t *testing.T) {
	const valid = `{"name": "Ada"}`
	padded := func(size int) string { return valid + strings.Repeat(" ", size-len(valid)) }

	tests := []struct {
		name        string
		contentType string
		body        string
		ok          bool
	}{
		{"at the limit", jsonType, padded(4096), true},
		{"over the limit", jsonType, padded(4097), false},
		{"charset", "application/json; charset=utf-8", valid, true},
		{"wrong content type", "text/plain", valid, false},
		{"no content type", "", valid, false},
		{"malformed JSON", jsonType, `{"name": `, false},
		{"empty body", jsonType, "", false},
		{"trailing data", jsonType, valid + valid, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			header := map[string]string{}
			if tt.contentType != "" {
				header["Content-Type"] = tt.contentType
			}
			w := send(newTestRouter(), "POST", "/api/players", tt.body, header)
			if !tt.ok {
				checkError(t, w, http.StatusBadRequest, codeBadRequest)
				return
			}
			if w.Code != http.StatusCreated {
				t.Errorf("status = %d, want 201, body %s", w.Code, w.Body)
			}
		})
	}
}

func TestCurrentPlayerUnauthorized(t *testing.T) {
	h := newTestRouter()
	created := parseObject(t, postPlayer(h, `{"name": "Ada"}`).Body.String())
	token, _ := created["token"].(string)
	id, _ := created["player_id"].(string)
	if token == "" || id == "" {
		t.Fatalf("player not created: keys %v", slices.Collect(maps.Keys(created)))
	}

	tests := map[string]string{
		"missing":         "",
		"scheme only":     "Bearer",
		"no scheme":       token,
		"wrong scheme":    "Basic " + token,
		"wrong token":     "Bearer tok_" + strings.Repeat("0", 32),
		"malformed token": "Bearer nonsense",
		"player id":       "Bearer " + id,
	}
	for name, authorization := range tests {
		t.Run(name, func(t *testing.T) {
			checkError(t, getMe(h, authorization), http.StatusUnauthorized, codeUnauthorized)
		})
	}
}

func TestHealth(t *testing.T) {
	w := send(newTestRouter(), "GET", "/api/health", "", nil)
	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", w.Code)
	}
	if got, want := strings.TrimSpace(w.Body.String()), `{"ok":true}`; got != want {
		t.Errorf("body = %s, want %s", got, want)
	}
}

func TestNotFound(t *testing.T) {
	tests := []struct{ method, path string }{
		{"GET", "/"},
		{"GET", "/players"},
		{"POST", "/player"},
		{"POST", "/lobbies"},
		{"POST", "/lobbies/1/join"},
		{"GET", "/api/players"},
		{"DELETE", "/api/players/me"},
	}
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			checkError(t, send(newTestRouter(), tt.method, tt.path, "", nil), http.StatusNotFound, codeNotFound)
		})
	}
}

// failingStore fails for players and the leaderboard. Other methods panic.
type failingStore struct {
	store.Store
}

var errStore = errors.New("secret-host is down")

func (failingStore) PutPlayer(context.Context, store.Player) error { return errStore }

func (failingStore) PlayerByToken(context.Context, string) (store.Player, error) {
	return store.Player{}, errStore
}

func (failingStore) Top(context.Context, int) ([]store.Standing, error) { return nil, errStore }

func TestStoreFails(t *testing.T) {
	h := newTestRouter(func(d *Deps) { d.Players = players.NewService(failingStore{}) })
	responses := map[string]*httptest.ResponseRecorder{
		"create": postPlayer(h, `{"name": "Ada"}`),
		"me":     getMe(h, "Bearer tok_"+strings.Repeat("0", 32)),
	}
	for name, w := range responses {
		t.Run(name, func(t *testing.T) {
			checkError(t, w, http.StatusInternalServerError, codeInternal)
			if strings.Contains(w.Body.String(), "secret-host") {
				t.Errorf("the response exposes the cause: %s", w.Body)
			}
		})
	}
}
