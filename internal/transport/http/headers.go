package transport

import (
	"net/http"
	"strings"
)

func securityHeaders(trustProxy bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		// Some answers have a token. The default is for all of them, so that no new
		// route can forget it. The leaderboard sets its own.
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		// The server only sends JSON, so a page made of it needs nothing.
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		if overTLS(r, trustProxy) {
			h.Set("Strict-Transport-Security", "max-age=63072000; includeSubDomains")
		}
		next.ServeHTTP(w, r)
	})
}

// overTLS reports whether the client used HTTPS, to this server or to a trusted
// proxy.
func overTLS(r *http.Request, trustProxy bool) bool {
	return r.TLS != nil || trustProxy && strings.EqualFold(lastForwarded(r, "X-Forwarded-Proto"), "https")
}
