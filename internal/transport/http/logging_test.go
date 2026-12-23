package transport

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"go-rummi-q-server/internal/store"
)

// lockedBuffer is a log output that can be read while handlers still log.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func newTestLogger() (*slog.Logger, *lockedBuffer) {
	logs := &lockedBuffer{}
	return slog.New(slog.NewJSONHandler(logs, nil)), logs
}

// lines returns the lines with the message. All lines must be JSON.
func (b *lockedBuffer) lines(t *testing.T, message string) []map[string]any {
	t.Helper()
	var found []map[string]any
	for line := range strings.Lines(b.String()) {
		if v := parseObject(t, line); v["msg"] == message {
			found = append(found, v)
		}
	}
	return found
}

func TestLoggedRequestIsShort(t *testing.T) {
	secret := strings.Repeat("ab", 16)
	token := "tok_" + secret
	long := strings.Repeat("a", 1000)
	for _, tt := range []struct{ name, method, path, wantMethod, wantPath string }{
		{"short", "GET", "/api/x", "GET", "/api/x"},
		{"long path", "GET", "/" + long, "GET", "/" + long[:199]},
		{"inside a character", "GET", "/" + strings.Repeat("é", 500), "GET", "/" + strings.Repeat("é", 99)},
		{"token at the cut", "GET", "/" + long[:190] + token, "GET", "/" + long[:190] + "tok_REDAC"},
		{"token after the cut", "GET", "/" + long + token, "GET", "/" + long[:199]},
		{"token with much after it", "GET", "/" + token + long + "/x", "GET", "/tok_REDACTED/x"},
		{"long method", long, "/", long[:200], "/"},
		{"token as the method", token, "/", "tok_REDACTED", "/"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			logger, logs := newTestLogger()
			h := newTestRouter(func(d *Deps) { d.Logger = logger })
			r := httptest.NewRequest("GET", "/", nil)
			r.Method, r.URL.Path = tt.method, tt.path
			h.ServeHTTP(httptest.NewRecorder(), r)
			lines := logs.lines(t, "request")
			if len(lines) != 1 || lines[0]["method"] != tt.wantMethod || lines[0]["path"] != tt.wantPath {
				t.Errorf("logged %v, want method %q and path %q", lines, tt.wantMethod, tt.wantPath)
			}
			if strings.Contains(logs.String(), secret[:4]) {
				t.Error("the log has a part of the token")
			}
		})
	}
}

// TestLogsOfAFullCycle plays a whole game through the API and checks what the log
// says about it.
func TestLogsOfAFullCycle(t *testing.T) {
	logger, logs := newTestLogger()
	manager, _ := newReportingLobbies(store.NewMemory(), logger)
	s := newWSServer(t, func(d *Deps) {
		d.Logger = logger
		d.Lobbies = manager
		d.Leaderboard = failingStore{}
	})

	var want []string // method, path and status of every request
	request := func(method, path, token, body string, status int) map[string]any {
		t.Helper()
		r, err := http.NewRequestWithContext(t.Context(), method, s.url+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Content-Type", jsonType)
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		data, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != status {
			t.Fatalf("%s %s: status = %d, want %d", method, path, resp.StatusCode, status)
		}
		path, _, _ = strings.Cut(path, "?")
		want = append(want, fmt.Sprintf("%s %s %d", method, path, status))
		return parseObject(t, string(data))
	}

	tokens := []string{"tok_" + strings.Repeat("0", 32)} // of nobody
	for _, name := range []string{"Ada", "Linus"} {
		token, _ := request("POST", "/api/players", "", `{"name": "`+name+`"}`, 201)["token"].(string)
		tokens = append(tokens, token)
		request("GET", "/api/players/me", token, "", 200)
	}
	request("GET", "/api/players/me", tokens[0], "", 401)
	code, _ := request("POST", "/api/lobbies", tokens[1], `{}`, 201)["code"].(string)
	request("GET", "/api/lobbies/"+code, "", "", 200)
	request("GET", "/api/leaderboard", "", "", 500)
	request("GET", "/api/health?token="+tokens[1], "", "", 200)
	request("GET", "/api/"+tokens[1]+"/x", "", "", 404)
	want[len(want)-1] = "GET /api/tok_REDACTED/x 404"

	s.lobby, _ = manager.Get(code)
	s.hello(tokens[0]).wantError(codeUnauthorized, "")
	var clients []*wsClient
	for _, token := range tokens[1:] {
		clients = append(clients, s.hello(token))
		readStates(clients)
	}
	clients[0].sendText(`{"type": "hello", "token": "` + tokens[1] + `"}`)
	clients[0].wantError(codeBadRequest, "")
	for _, c := range clients {
		c.sendText(`{"type": "ready", "ready": true}`)
		readStates(clients)
	}
	clients[0].sendText(`{"type": "start"}`)
	playToEnd(t, clients, readStates(clients))
	for _, c := range clients {
		_ = c.socket.Close()
	}
	for range 3 {
		want = append(want, "GET /api/lobbies/"+code+"/ws 101")
	}
	s.wait()

	var got []string
	for _, line := range logs.lines(t, "request") {
		got = append(got, fmt.Sprintf("%v %v %v", line["method"], line["path"], line["status"]))
		if d, ok := line["duration_ms"].(float64); !ok || d <= 0 {
			t.Errorf("duration = %v, want a positive number", line["duration_ms"])
		}
		checkKeys(t, line, "time", "level", "msg", "method", "path", "status", "duration_ms")
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("requests in the log:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if len(logs.lines(t, "Failed to read leaderboard")) != 1 {
		t.Error("the log lacks the cause of the internal error")
	}

	secrets := []string{"Bearer", "Authorization"}
	for _, token := range tokens {
		secrets = append(secrets, token, strings.TrimPrefix(token, "tok_"), store.HashToken(token))
	}
	tiles := 0
	for _, c := range clients {
		for _, data := range c.received {
			var state struct{ You struct{ Rack []string } }
			if err := json.Unmarshal(data, &state); err != nil {
				t.Fatal(err)
			}
			tiles += len(state.You.Rack)
			secrets = append(secrets, state.You.Rack...)
		}
	}
	if tiles == 0 {
		t.Fatal("no racks to look for")
	}
	slices.Sort(secrets)
	text := logs.String()
	for _, secret := range slices.Compact(secrets) {
		if strings.Contains(text, secret) {
			t.Errorf("the log contains %q", secret)
		}
	}
}
