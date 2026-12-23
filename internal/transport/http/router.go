// Package transport serves the HTTP API and the WebSocket of docs/PROTOCOL.md.
package transport

import (
	"log/slog"
	"net/http"
	"time"

	"go-rummi-q-server/internal/clock"
	"go-rummi-q-server/internal/domain/lobbies"
	"go-rummi-q-server/internal/players"
)

// The routes with a rate limit of their own.
const (
	routeCreatePlayer = "POST /api/players"
	routeCreateLobby  = "POST /api/lobbies"
	routeLobbyInfo    = "GET /api/lobbies/{code}"
	routeWebSocket    = "GET /api/lobbies/{code}/ws"
)

// routeHealth has no limit of its own, but it is called without the proxy.
const routeHealth = "GET /api/health"

// Deps are the services and settings that the handlers need.
type Deps struct {
	Players *players.Service
	Lobbies *lobbies.Manager
	// Leaderboard has the results that the lobbies report.
	Leaderboard Leaderboard
	// Logger gets a line per request, and all errors. It never gets a token or a
	// rack.
	Logger *slog.Logger
	// Now is the time for the rate limits and the durations in the log.
	Now func() time.Time
	// Clock runs the timeout of a new socket that doesn't say hello, and the limit
	// for passing on what a player arranges.
	Clock clock.Clock

	// AllowedOrigins are the web pages that may use the API.
	AllowedOrigins []string
	// TrustProxy says that every request comes through a proxy that sets the
	// X-Forwarded headers. Without such a proxy, clients can fake their address.
	TrustProxy bool
	// IdleTimeout is how long a socket may stay silent. Zero means 60 seconds.
	IdleTimeout time.Duration
}

// Router is the handler for all routes.
type Router struct {
	handler http.Handler
	sockets *sockets
}

// ServeHTTP implements http.Handler.
func (rt *Router) ServeHTTP(w http.ResponseWriter, r *http.Request) { rt.handler.ServeHTTP(w, r) }

// NewRouter returns the handler for all routes. From then on, the lobbies report
// the changes of their timers and the steps of their bots to its WebSockets.
func NewRouter(deps Deps) *Router {
	mux := http.NewServeMux()
	allowed := newOrigins(deps.AllowedOrigins)
	warnings := newWarner(deps.Logger, deps.Now)
	ws := newWSHandler(deps, allowed, warnings)
	deps.Lobbies.SetNotify(ws.hub.changed)
	deps.Lobbies.SetNotifyArranging(ws.hub.arranged)

	mux.HandleFunc(routeHealth, health)
	mux.HandleFunc(routeCreatePlayer, createPlayer(deps.Players, deps.Logger))
	mux.HandleFunc("GET /api/players/me", auth(deps.Players, deps.Logger, currentPlayer(deps.Logger)))
	mux.HandleFunc(routeCreateLobby, auth(deps.Players, deps.Logger, createLobby(deps.Lobbies, deps.Logger)))
	mux.HandleFunc(routeLobbyInfo, lobbyInfo(deps.Lobbies))
	mux.Handle(routeWebSocket, ws)
	mux.HandleFunc("GET /api/leaderboard", leaderboard(deps.Leaderboard, deps.Logger))
	mux.HandleFunc("OPTIONS /api/", preflight)

	// Without this, the mux answers unknown paths and methods in plain text.
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, codeNotFound, "There is nothing at this address.")
	})

	// From the inside out. A refused request is logged too, and its answer has all
	// headers, or a browser could not read why it was refused.
	handler := limitRate(mux, deps.Now, deps.TrustProxy, warnings)
	handler = cors(allowed, handler)
	handler = securityHeaders(deps.TrustProxy, handler)
	handler = recoverPanics(deps.Logger, handler)
	handler = logRequests(deps.Logger, deps.Now, handler)
	return &Router{handler: handler, sockets: ws.sockets}
}
