// Package transport serves the HTTP API and the WebSocket of docs/PROTOCOL.md.
package transport

import (
	"net/http"
	"time"

	"go-rummi-q-server/internal/domain/lobbies"
	"go-rummi-q-server/internal/players"
)

// Deps are the services and settings that the handlers need.
type Deps struct {
	Players *players.Service
	Lobbies *lobbies.Manager
	// Leaderboard has the results that the lobbies report.
	Leaderboard Leaderboard

	// AllowedOrigins are the web pages that may open a WebSocket.
	AllowedOrigins []string
	// HelloTimeout is how long a new socket may take to say hello. Zero means 5
	// seconds.
	HelloTimeout time.Duration
	// IdleTimeout is how long a socket may stay silent. Zero means 60 seconds.
	IdleTimeout time.Duration
}

// NewRouter returns the handler for all routes. From then on, the lobbies report
// the changes of their timers to its WebSockets.
func NewRouter(deps Deps) http.Handler {
	mux := http.NewServeMux()
	ws := newWSHandler(deps)
	deps.Lobbies.SetNotify(ws.hub.changed)

	mux.HandleFunc("GET /api/health", health)
	mux.HandleFunc("POST /api/players", createPlayer(deps.Players))
	mux.HandleFunc("GET /api/players/me", auth(deps.Players, currentPlayer))
	mux.HandleFunc("POST /api/lobbies", auth(deps.Players, createLobby(deps.Lobbies)))
	mux.HandleFunc("GET /api/lobbies/{code}", lobbyInfo(deps.Lobbies))
	mux.Handle("GET /api/lobbies/{code}/ws", ws)
	mux.HandleFunc("GET /api/leaderboard", leaderboard(deps.Leaderboard))

	// Without this, the mux answers unknown paths and methods in plain text.
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, codeNotFound, "There is nothing at this address.")
	})

	return mux
}
