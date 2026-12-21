package transport

import (
	"net/http"
	"net/url"
	"strings"
)

// origins is the set of web pages that may use the API, in lower case.
type origins map[string]bool

func newOrigins(allowed []string) origins {
	o := make(origins, len(allowed))
	for _, origin := range allowed {
		o[strings.ToLower(origin)] = true
	}
	return o
}

func (o origins) allow(origin string) bool { return o[strings.ToLower(origin)] }

// allowSocket reports whether the request may open a WebSocket. Browsers don't
// apply CORS to those, so the server must refuse a foreign page itself. Clients
// that are no browsers send no Origin header.
func (o origins) allowSocket(r *http.Request) bool {
	values := r.Header.Values("Origin")
	if len(values) == 0 || o.allow(values[0]) {
		return true
	}
	u, err := url.Parse(values[0])
	return err == nil && u.Host != "" && strings.EqualFold(u.Host, r.Host)
}

// cors tells browsers which pages may read the answers. A page that is not
// allowed gets no CORS headers, and then its browser refuses it. There is no
// Access-Control-Allow-Credentials: the API uses tokens and no cookies.
func cors(allowed origins, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Add("Vary", "Origin")
		if origin := r.Header.Get("Origin"); allowed.allow(origin) {
			h.Set("Access-Control-Allow-Origin", origin)
			h.Set("Access-Control-Expose-Headers", "Retry-After")
			if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
				h.Set("Access-Control-Allow-Methods", "GET, POST")
				h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
				h.Set("Access-Control-Max-Age", "600")
			}
		}
		next.ServeHTTP(w, r)
	})
}

// preflight answers every OPTIONS request. What it allows is in the headers that
// cors has set.
func preflight(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }
