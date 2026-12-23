package transport

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"testing"

	"go-rummi-q-server/internal/store"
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
		{"look-alike", "https://play.test.other.test", false, false},
		{"name before it", "https://evil-play.test", false, false},
		{"other port", "https://play.test:8443", false, false},
		{"other scheme", "http://play.test", false, false},
		{"preflight other scheme", "http://play.test", true, false},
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

func TestCORSWithTwoOrigins(t *testing.T) {
	for _, origins := range [][]string{{goodOrigin, badOrigin}, {badOrigin, goodOrigin}} {
		w := sendFrom(newOriginRouter(), "192.0.2.1:1000", "GET", "/api/health", http.Header{"Origin": origins})
		checkHeaders(t, w.Header(), map[string]string{"Vary": "Origin", "Access-Control-Allow-Origin": ""})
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

func TestCacheControl(t *testing.T) {
	st := store.NewMemory()
	h := newTestRouter(func(d *Deps) { d.Leaderboard = st })
	created := postPlayer(h, `{"name": "Ada"}`)
	token, _ := parseObject(t, created.Body.String())["token"].(string)
	authorized := map[string]string{"Authorization": "Bearer " + token, "Content-Type": jsonType}

	for _, tt := range []struct {
		name   string
		got    *httptest.ResponseRecorder
		status int
		want   string
	}{
		{"new player", created, http.StatusCreated, "no-store"},
		{"own player", send(h, "GET", "/api/players/me", "", authorized), http.StatusOK, "no-store"},
		{"new lobby", send(h, "POST", "/api/lobbies", `{}`, authorized), http.StatusCreated, "no-store"},
		{"bad request", postPlayer(h, `{}`), http.StatusBadRequest, "no-store"},
		{"unauthorized", getMe(h, ""), http.StatusUnauthorized, "no-store"},
		{"not found", send(h, "GET", "/nothing", "", nil), http.StatusNotFound, "no-store"},
		{"leaderboard", send(h, "GET", "/api/leaderboard", "", nil), http.StatusOK, "max-age=10"},
	} {
		if tt.got.Code != tt.status {
			t.Errorf("%s: status = %d, want %d", tt.name, tt.got.Code, tt.status)
		}
		checkHeaders(t, tt.got.Header(), map[string]string{"Cache-Control": tt.want})
	}

	failing := newTestRouter(func(d *Deps) { d.Leaderboard = failingStore{} })
	w := send(failing, "GET", "/api/leaderboard", "", nil)
	checkHeaders(t, w.Header(), map[string]string{"Cache-Control": "no-store"})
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
