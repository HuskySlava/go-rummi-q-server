package transport

import (
	"errors"
	"log/slog"
	"net/http"

	"go-rummi-q-server/internal/domain/lobbies"
)

const defaultTurnSeconds = 60

type createLobbyRequest struct {
	TurnSeconds *int `json:"turn_seconds"` // a pointer, because 0 is not the default
}

type lobbyCreatedResponse struct {
	Code string `json:"code"`
}

// createLobby must be wrapped in auth. It seats nobody: the first player to join
// is the host.
func createLobby(manager *lobbies.Manager, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		player, ok := playerFromContext(r.Context())
		if !ok {
			writeInternal(w, logger, "create lobby", errNoPlayer)
			return
		}
		var req createLobbyRequest
		if !decodeJSON(w, r, &req) {
			return
		}
		turnSeconds := defaultTurnSeconds
		if req.TurnSeconds != nil {
			turnSeconds = *req.TurnSeconds
		}

		lobby, err := manager.Create(player.ID, turnSeconds)
		if err != nil {
			writeLobbyError(w, logger, "create lobby", err)
			return
		}
		writeJSON(w, http.StatusCreated, lobbyCreatedResponse{Code: lobby.Code()})
	}
}

func lobbyInfo(manager *lobbies.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		lobby, ok := manager.Get(r.PathValue("code"))
		if !ok {
			writeError(w, http.StatusNotFound, codeNotFound, "There is no lobby with this code.")
			return
		}
		writeJSON(w, http.StatusOK, lobby.Info())
	}
}

// writeLobbyError answers with the protocol's status for the error. An internal
// error, or one without an HTTP status, is logged and not explained.
func writeLobbyError(w http.ResponseWriter, logger *slog.Logger, action string, err error) {
	var refused *lobbies.Error
	if !errors.As(err, &refused) {
		writeInternal(w, logger, action, err)
		return
	}

	var status int
	switch refused.Code {
	case lobbies.CodeBadRequest:
		status = http.StatusBadRequest
	case lobbies.CodeNotFound:
		status = http.StatusNotFound
	case lobbies.CodeLobbyFull, lobbies.CodeGameInProgress:
		status = http.StatusConflict
	case lobbies.CodeRateLimited:
		// Without Retry-After: nobody knows when a lobby will end.
		status = http.StatusTooManyRequests
	default:
		writeInternal(w, logger, action, err)
		return
	}
	writeError(w, status, string(refused.Code), refused.Message)
}
