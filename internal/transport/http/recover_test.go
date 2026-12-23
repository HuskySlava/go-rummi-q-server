package transport

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/websocket"

	"go-rummi-q-server/internal/clock/clocktest"
	"go-rummi-q-server/internal/domain/lobbies"
	"go-rummi-q-server/internal/store"
)

const testPanic = "test panic"

// panicking panics when a game is reported or the leaderboard is read.
type panicking struct{}

func (panicking) AddResult(context.Context, store.Result) error { panic(testPanic) }

func (panicking) Top(context.Context, int) ([]store.Standing, error) { panic(testPanic) }

// checkPanicLogged checks that the log has the one panic, with the stack of this
// file.
func checkPanicLogged(t *testing.T, logs *lockedBuffer, message string) {
	t.Helper()
	lines := logs.lines(t, message)
	if len(lines) != 1 {
		t.Fatalf("%d lines %q in the log, want 1:\n%s", len(lines), message, logs)
	}
	stack, _ := lines[0]["stack"].(string)
	if lines[0]["panic"] != testPanic || !strings.Contains(stack, "recover_test.go") {
		t.Errorf("the log lacks the panic or its stack: %v", lines[0])
	}
}

func TestHandlerPanics(t *testing.T) {
	logger, logs := newTestLogger()
	h := newTestRouter(func(d *Deps) {
		d.Logger = logger
		d.Leaderboard = panicking{}
	})
	w := send(h, "GET", "/api/leaderboard", "", nil)
	checkError(t, w, http.StatusInternalServerError, codeInternal)
	if strings.Contains(w.Body.String(), testPanic) {
		t.Errorf("the response exposes the cause: %s", w.Body)
	}
	checkHeaders(t, w.Header(), map[string]string{"X-Content-Type-Options": "nosniff"})
	checkPanicLogged(t, logs, "Panic in a handler")
	if lines := logs.lines(t, "request"); len(lines) != 1 || lines[0]["status"] != 500.0 {
		t.Errorf("request lines = %v, want one with status 500", lines)
	}

	if w := send(h, "GET", "/api/health", "", nil); w.Code != http.StatusOK {
		t.Errorf("the next request: status = %d, want 200", w.Code)
	}
}

func TestPanicAfterTheResponseStarted(t *testing.T) {
	logger, logs := newTestLogger()
	h := recoverPanics(logger, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "half")
		_ = http.NewResponseController(w).Flush()
		panic(testPanic)
	}))
	s := httptest.NewServer(h)
	defer s.Close()

	resp, err := http.Get(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if body, err := io.ReadAll(resp.Body); err == nil {
		t.Errorf("the client takes %q for a whole response", body)
	}
	checkPanicLogged(t, logs, "Panic in a handler")
}

func TestAbortIsPassedOn(t *testing.T) {
	logger, logs := newTestLogger()
	h := recoverPanics(logger, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic(http.ErrAbortHandler)
	}))
	defer func() {
		if v := recover(); v != http.ErrAbortHandler {
			t.Errorf("recovered %v, want ErrAbortHandler", v)
		}
		if logs.String() != "" {
			t.Errorf("logged %s", logs)
		}
	}()
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil))
}

func TestPanicClosesOnlyItsSocket(t *testing.T) {
	logger, logs := newTestLogger()
	s := newWSServer(t, func(d *Deps) {
		d.Logger = logger
		d.Lobbies, _ = newReportingLobbies(panicking{}, logger)
	})
	clients, states := s.start("Ada", "Linus")
	states = playToEnd(t, clients, states) // the last move is reported, which panics

	last := states[0].Game.Last.Seat
	clients[last].wantCloseCode(websocket.CloseInternalServerErr)
	other := clients[1-last]
	if other.state().Seats[last].Connected {
		t.Error("the seat of the closed socket is still connected")
	}
	other.wantQuiet()
	checkPanicLogged(t, logs, "Panic in a WebSocket")
}

func TestWriterPanicClosesTheSocket(t *testing.T) {
	logger, logs := newTestLogger()
	socket, client := socketPair(t)
	c := newWSConn(socket, sendBuffer, logger)
	func() {
		defer c.recoverWriter()
		panic(testPanic)
	}()
	(&wsClient{t: t, socket: client}).wantCloseCode(websocket.CloseInternalServerErr)
	checkPanicLogged(t, logs, "Panic in a WebSocket")
}

func TestPanicDuringAJoinLeavesNothingBehind(t *testing.T) {
	lobby, err := newTestLobbies().Create("p_1", 0, true, true)
	if err != nil {
		t.Fatal(err)
	}
	h := newHub(clocktest.New(testStart))
	r := h.acquire(lobby)
	r.conns[3] = nil // sending to it panics
	func() {
		defer func() {
			if recover() == nil {
				t.Error("no panic")
			}
		}()
		logger, _ := newTestLogger()
		_, _, _ = h.join(lobby, lobbies.Player{ID: "p_1", Name: "Ada"}, newWSConn(nil, sendBuffer, logger))
	}()

	if lobby.View(0).Seats[0].Connected {
		t.Error("the seat is still connected")
	}
	if _, ok := r.conns[0]; ok || r.refs != 1 {
		t.Errorf("connection left: %v, %d uses of the room, want 1", ok, r.refs)
	}
}
