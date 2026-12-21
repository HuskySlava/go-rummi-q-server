package transport

import (
	"bufio"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"time"
)

// tokenInPath finds a token that a client has put in the path by mistake.
var tokenInPath = regexp.MustCompile(`tok_[^/]*`)

// logRequests logs a line per request, when it ends. For a WebSocket that is when
// the socket closes. It never logs the query, a header or a body.
func logRequests(logger *slog.Logger, now func() time.Time, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := record(w)
		start := now()
		defer func() {
			status := rec.status
			if status == 0 {
				status = http.StatusOK // what net/http sends for an empty answer
			}
			logger.Info("request",
				"method", r.Method,
				"path", loggedPath(r),
				"status", status,
				"duration_ms", float64(now().Sub(start))/float64(time.Millisecond))
		}()
		next.ServeHTTP(rec, r)
	})
}

func loggedPath(r *http.Request) string {
	return tokenInPath.ReplaceAllLiteralString(r.URL.Path, "tok_REDACTED")
}

// responseRecorder remembers what happened to a response.
type responseRecorder struct {
	http.ResponseWriter
	status   int  // 0 until the response has started
	hijacked bool // the connection is no longer HTTP
}

// record returns w itself if it already is a recorder.
func record(w http.ResponseWriter) *responseRecorder {
	if rec, ok := w.(*responseRecorder); ok {
		return rec
	}
	return &responseRecorder{ResponseWriter: w}
}

// WriteHeader implements http.ResponseWriter.
func (rec *responseRecorder) WriteHeader(status int) {
	// The 1xx codes only announce the response, except for 101.
	if rec.status == 0 && (status >= 200 || status == http.StatusSwitchingProtocols) {
		rec.status = status
	}
	rec.ResponseWriter.WriteHeader(status)
}

// Write implements http.ResponseWriter.
func (rec *responseRecorder) Write(data []byte) (int, error) {
	if rec.status == 0 {
		rec.status = http.StatusOK
	}
	return rec.ResponseWriter.Write(data)
}

// Unwrap lets http.ResponseController find the methods of the real writer.
func (rec *responseRecorder) Unwrap() http.ResponseWriter { return rec.ResponseWriter }

// Hijack implements http.Hijacker, which the WebSocket upgrade needs.
func (rec *responseRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := http.NewResponseController(rec.ResponseWriter).Hijack()
	if err == nil {
		rec.hijacked = true
		if rec.status == 0 {
			rec.status = http.StatusSwitchingProtocols
		}
	}
	return conn, rw, err
}
