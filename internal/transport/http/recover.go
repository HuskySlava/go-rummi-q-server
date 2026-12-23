package transport

import (
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
)

// recoverPanics answers with an internal error if a handler panics, and logs the
// stack. A WebSocket recovers its own panics: see wsConn.
func recoverPanics(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := record(w)
		defer func() {
			v := recover()
			if v == nil {
				return
			}
			if v == http.ErrAbortHandler {
				panic(v) // not a bug: net/http closes the connection
			}
			logger.Error("Panic in a handler", "method", loggedMethod(r), "path", loggedPath(r),
				"panic", fmt.Sprint(v), "stack", string(debug.Stack()))
			switch {
			case rec.hijacked: // there is no response any more
			case rec.status != 0:
				// The client must not take half a response for a whole one.
				panic(http.ErrAbortHandler)
			default:
				writeSomethingWrong(rec)
			}
		}()
		next.ServeHTTP(rec, r)
	})
}
