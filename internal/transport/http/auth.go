package transport

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"go-rummi-q-server/internal/players"
	"go-rummi-q-server/internal/store"
)

type playerKey struct{}

// auth lets a request through only with a valid token, and puts its player in
// the request context.
func auth(svc *players.Service, logger *slog.Logger, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, err := svc.Authenticate(r.Context(), bearerToken(r))
		if errors.Is(err, players.ErrUnauthorized) {
			// One message for every case: don't say what is wrong with a token.
			writeError(w, http.StatusUnauthorized, codeUnauthorized, "A valid player token is required.")
			return
		}
		if err != nil {
			writeInternal(w, logger, "authenticate player", err)
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), playerKey{}, p)))
	}
}

// playerFromContext returns the player that auth stored.
func playerFromContext(ctx context.Context) (store.Player, bool) {
	p, ok := ctx.Value(playerKey{}).(store.Player)
	return p, ok
}

// bearerToken returns the token of the Authorization header, or an empty string.
func bearerToken(r *http.Request) string {
	scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	if !strings.EqualFold(scheme, "Bearer") {
		return ""
	}
	return strings.TrimSpace(token)
}
