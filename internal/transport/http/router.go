// Package transport serves the HTTP API of docs/PROTOCOL.md.
package transport

import (
	"net/http"

	"go-rummi-q-server/internal/players"
)

// Deps are the services that the handlers need.
type Deps struct {
	Players *players.Service
}

// NewRouter returns the handler for all routes.
func NewRouter(deps Deps) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/health", health)
	mux.HandleFunc("POST /api/players", createPlayer(deps.Players))
	mux.HandleFunc("GET /api/players/me", auth(deps.Players, currentPlayer))

	// Without this, the mux answers unknown paths and methods in plain text.
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, codeNotFound, "There is nothing at this address.")
	})

	return mux
}
