package transport

import (
	"errors"
	"log/slog"
	"net/http"

	"go-rummi-q-server/internal/players"
)

// Responses are explicit structs, never store.Player: that one has the token's
// hash.

type createPlayerRequest struct {
	Name string `json:"name"`
}

type playerCreatedResponse struct {
	PlayerID string `json:"player_id"`
	Name     string `json:"name"`
	Token    string `json:"token"`
}

type playerResponse struct {
	PlayerID string `json:"player_id"`
	Name     string `json:"name"`
}

type healthResponse struct {
	OK bool `json:"ok"`
}

var errNoPlayer = errors.New("no player in the request context")

func createPlayer(svc *players.Service, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req createPlayerRequest
		if !decodeJSON(w, r, &req) {
			return
		}

		p, token, err := svc.Create(r.Context(), req.Name)
		if errors.Is(err, players.ErrInvalidName) {
			writeError(w, http.StatusBadRequest, codeBadRequest,
				"The name must have 1 to 20 characters and no control characters.")
			return
		}
		if err != nil {
			writeInternal(w, logger, "create player", err)
			return
		}
		writeJSON(w, http.StatusCreated, playerCreatedResponse{PlayerID: p.ID, Name: p.Name, Token: token})
	}
}

// currentPlayer must be wrapped in auth.
func currentPlayer(logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := playerFromContext(r.Context())
		if !ok {
			writeInternal(w, logger, "read current player", errNoPlayer)
			return
		}
		writeJSON(w, http.StatusOK, playerResponse{PlayerID: p.ID, Name: p.Name})
	}
}

func health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, healthResponse{OK: true})
}
