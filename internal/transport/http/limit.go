package transport

import (
	"net/http"
	"strconv"
	"time"

	"go-rummi-q-server/internal/ratelimit"
)

// Requests per minute and client.
const (
	playersPerMinute  = 10
	lobbiesPerMinute  = 20
	upgradesPerMinute = 30
	othersPerMinute   = 300
)

// limitRate refuses the requests of a client that sends too many. Each of the
// expensive routes has a limit of its own, and all others share one.
func limitRate(mux *http.ServeMux, now func() time.Time, trustProxy bool) http.Handler {
	perMinute := func(limit int) *ratelimit.Limiter { return ratelimit.NewLimiter(limit, time.Minute, now) }
	limiters := map[string]*ratelimit.Limiter{
		routeCreatePlayer: perMinute(playersPerMinute),
		routeCreateLobby:  perMinute(lobbiesPerMinute),
		routeWebSocket:    perMinute(upgradesPerMinute),
	}
	others := perMinute(othersPerMinute)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Ask the mux and not the path, so that no odd spelling of a path gets
		// around its limit.
		_, pattern := mux.Handler(r)
		limiter, ok := limiters[pattern]
		if !ok {
			limiter = others
		}
		if wait, ok := limiter.Allow(clientKey(r, trustProxy)); !ok {
			w.Header().Set("Retry-After", retryAfter(wait))
			writeError(w, http.StatusTooManyRequests, codeRateLimited, "Too many requests. Try again later.")
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// retryAfter returns whole seconds, rounded up: a client that waits that long
// must not be refused again.
func retryAfter(wait time.Duration) string {
	return strconv.FormatInt(max(1, int64((wait+time.Second-1)/time.Second)), 10)
}
