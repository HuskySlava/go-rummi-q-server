package transport

import (
	"errors"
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

func createPlayer(svc *players.Service) http.HandlerFunc {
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
			writeInternal(w, "create player", err)
			return
		}
		writeJSON(w, http.StatusCreated, playerCreatedResponse{PlayerID: p.ID, Name: p.Name, Token: token})
	}
}

// currentPlayer must be wrapped in auth.
func currentPlayer(w http.ResponseWriter, r *http.Request) {
	p, ok := playerFromContext(r.Context())
	if !ok {
		writeInternal(w, "read current player", errors.New("no player in the request context"))
		return
	}
	writeJSON(w, http.StatusOK, playerResponse{PlayerID: p.ID, Name: p.Name})
}

func health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, healthResponse{OK: true})
}
