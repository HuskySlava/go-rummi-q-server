package transport

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"testing"
)

const goodOrigin, badOrigin = "https://play.test", "https://other.test"

func newOriginRouter() http.Handler {
	return newTestRouter(func(d *Deps) { d.AllowedOrigins = []string{"http://localhost:4200", goodOrigin} })
}

// checkHeaders compares the headers. An empty value means that there is none.
func checkHeaders(t *testing.T, got http.Header, want map[string]string) {
	t.Helper()
	for name, value := range want {
		if values := got.Values(name); value == "" && len(values) != 0 {
			t.Errorf("%s = %q, want no such header", name, values)
		} else if value != "" && (len(values) != 1 || values[0] != value) {
			t.Errorf("%s = %q, want %q", name, values, value)
		}
	}
}

// ## CORS ##

func TestCORS(t *testing.T) {
	const allowMethods, allowHeaders = "GET, POST", "Authorization, Content-Type"
	tests := []struct {
		name      string
		origin    string // empty for no header
		preflight bool
		allowed   bool
	}{
		{"allowed", goodOrigin, false, true},
		{"refused", badOrigin, false, false},
		{"null", "null", false, false},
		{"missing", "", false, false},
		{"preflight allowed", goodOrigin, true, true},
		{"preflight refused", badOrigin, true, false},
		{"preflight without origin", "", true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			method, status, header := "GET", http.StatusOK, map[string]string{}
			if tt.origin != "" {
				header["Origin"] = tt.origin
			}
			if tt.preflight {
				method, status = "OPTIONS", http.StatusNoContent
				header["Access-Control-Request-Method"] = "POST"
				header["Access-Control-Request-Headers"] = "authorization,content-type"
			}
			w := send(newOriginRouter(), method, "/api/health", "", header)
			if w.Code != status {
				t.Errorf("status = %d, want %d", w.Code, status)
			}

			want := map[string]string{
				"Vary":                             "Origin",
				"Access-Control-Allow-Origin":      "",
				"Access-Control-Expose-Headers":    "",
				"Access-Control-Allow-Methods":     "",
				"Access-Control-Allow-Headers":     "",
				"Access-Control-Max-Age":           "",
				"Access-Control-Allow-Credentials": "",
			}
			if tt.allowed {
				want["Access-Control-Allow-Origin"] = tt.origin
				want["Access-Control-Expose-Headers"] = "Retry-After"
				if tt.preflight {
					want["Access-Control-Allow-Methods"] = allowMethods
					want["Access-Control-Allow-Headers"] = allowHeaders
					want["Access-Control-Max-Age"] = "600"
				}
			}
			checkHeaders(t, w.Header(), want)
		})
	}
}

func TestPreflightForEveryRoute(t *testing.T) {
	h := newOriginRouter()
	for _, path := range []string{"/api/players", "/api/players/me", "/api/lobbies", "/api/lobbies/K7QM2P", "/api/leaderboard"} {
		w := send(h, "OPTIONS", path, "", map[string]string{
			"Origin": goodOrigin, "Access-Control-Request-Method": "GET",
		})
		if w.Code != http.StatusNoContent || w.Header().Get("Access-Control-Allow-Origin") != goodOrigin {
			t.Errorf("%s: status %d, headers %v", path, w.Code, w.Header())
		}
	}
}

func TestCORSOnRefusedRequests(t *testing.T) {
	h := newOriginRouter()
	var w *httptest.ResponseRecorder
	for range 11 {
		w = send(h, "POST", "/api/players", "", map[string]string{"Origin": goodOrigin})
	}
	checkError(t, w, http.StatusTooManyRequests, codeRateLimited)
	checkHeaders(t, w.Header(), map[string]string{
		"Access-Control-Allow-Origin":   goodOrigin,
		"Access-Control-Expose-Headers": "Retry-After",
	})
}

// ## Security headers ##

func TestSecurityHeaders(t *testing.T) {
	for _, path := range []string{"/api/health", "/nothing", "/api/players/me"} {
		w := send(newTestRouter(), "GET", path, "", nil)
		checkHeaders(t, w.Header(), map[string]string{
			"X-Content-Type-Options":    "nosniff",
			"X-Frame-Options":           "DENY",
			"Referrer-Policy":           "no-referrer",
			"Content-Security-Policy":   "default-src 'none'; frame-ancestors 'none'",
			"X-XSS-Protection":          "",
			"Strict-Transport-Security": "",
		})
	}
}

func TestStrictTransportSecurity(t *testing.T) {
	tests := []struct {
		name       string
		tls        bool
		forwarded  []string // lines of X-Forwarded-Proto
		trustProxy bool
		want       bool
	}{
		{"plain", false, nil, false, false},
		{"TLS", true, nil, false, true},
		{"proxy not trusted", false, []string{"https"}, false, false},
		{"proxy with TLS", false, []string{"https"}, true, true},
		{"proxy with TLS last", false, []string{"http", "http, HTTPS"}, true, true},
		{"proxy without TLS", false, []string{"http"}, true, false},
		{"client claims TLS", false, []string{"https, http"}, true, false},
		{"proxy says nothing", false, nil, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newTestRouter(func(d *Deps) { d.TrustProxy = tt.trustProxy })
			r := httptest.NewRequest("GET", "/api/health", nil)
			r.Header["X-Forwarded-Proto"] = tt.forwarded
			if tt.tls {
				r.TLS = &tls.ConnectionState{}
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			want := ""
			if tt.want {
				want = "max-age=63072000; includeSubDomains"
			}
			checkHeaders(t, w.Header(), map[string]string{"Strict-Transport-Security": want})
		})
	}
}
