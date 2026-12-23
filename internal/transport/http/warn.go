package transport

import (
	"log/slog"
	"time"

	"go-rummi-q-server/internal/ratelimit"
)

// warner logs warnings that clients can cause, each at most once a minute, so
// that nobody can fill the log with them. A warning never has an address or the
// value of a header.
type warner struct {
	logger  *slog.Logger
	limiter *ratelimit.Limiter // by what the warning is about
}

func newWarner(logger *slog.Logger, now func() time.Time) *warner {
	return &warner{logger: logger, limiter: ratelimit.NewLimiter(1, time.Minute, now)}
}

// address warns that the address of a client can't be right.
func (w *warner) address(reason string) {
	if _, ok := w.limiter.Allow("address: " + reason); ok {
		w.logger.Warn("The address of a client is unknown or doubtful", "reason", reason)
	}
}

// refused warns that a limit per address was reached. If that happens to many
// players at once, they probably all have the address of a proxy.
func (w *warner) refused(limit string) {
	if _, ok := w.limiter.Allow("limit: " + limit); ok {
		w.logger.Warn("A limit per address refuses a client", "limit", limit)
	}
}
