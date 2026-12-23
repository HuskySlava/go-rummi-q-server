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
	lookupsPerMinute  = 60 // of lobby codes, so that nobody finds one by trying
	othersPerMinute   = 300
)

// namedLimiter has the name that a warning gives it.
type namedLimiter struct {
	*ratelimit.Limiter
	name string
}

// limitRate refuses the requests of a client that sends too many. Each of the
// expensive routes has a limit of its own, and all others share one. It also warns
// about clients whose address can't be right.
func limitRate(mux *http.ServeMux, now func() time.Time, trustProxy bool, warnings *warner) http.Handler {
	perMinute := func(limit int, name string) namedLimiter {
		return namedLimiter{ratelimit.NewLimiter(limit, time.Minute, now), name}
	}
	limiters := map[string]namedLimiter{
		routeCreatePlayer: perMinute(playersPerMinute, "create a player"),
		routeCreateLobby:  perMinute(lobbiesPerMinute, "create a lobby"),
		routeWebSocket:    perMinute(upgradesPerMinute, "open a WebSocket"),
		routeLobbyInfo:    perMinute(lookupsPerMinute, "look up a lobby"),
	}
	others := perMinute(othersPerMinute, "other requests")

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Ask the mux and not the path, so that no odd spelling of a path gets
		// around its limit.
		_, pattern := mux.Handler(r)
		limiter, ok := limiters[pattern]
		if !ok {
			limiter = others
		}

		addr, problem := clientIP(r, trustProxy)
		// The health check of the container doesn't come through the proxy.
		ownCheck := problem == addressMissing && pattern == routeHealth && addr.IsLoopback()
		if problem != "" && !ownCheck {
			warnings.address(problem)
		}
		if wait, ok := limiter.Allow(addressKey(addr)); !ok {
			warnings.refused(limiter.name)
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
