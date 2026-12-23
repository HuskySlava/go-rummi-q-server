package transport

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"go-rummi-q-server/internal/clock/clocktest"
)

// sendFrom sends an empty request from the address.
func sendFrom(h http.Handler, addr, method, path string, header http.Header) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, nil)
	r.RemoteAddr = addr
	for name, values := range header {
		r.Header[name] = values
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestRateLimits(t *testing.T) {
	const client, other = "192.0.2.1:1000", "192.0.2.2:1000"
	type route struct{ method, path string }
	health := route{"GET", "/api/health"}

	tests := []struct {
		name       string
		route      route
		limit      int
		refill     time.Duration
		retryAfter string
		sameLimit  []route
		otherLimit route
	}{
		{
			name: "players", route: route{"POST", "/api/players"}, limit: 10, refill: 6 * time.Second, retryAfter: "6",
			sameLimit:  []route{{"POST", "/api/%70layers"}, {"POST", "/api//players"}, {"POST", "/api/x/../players?a=b"}},
			otherLimit: route{"POST", "/api/lobbies"},
		},
		{
			name: "lobbies", route: route{"POST", "/api/lobbies"}, limit: 20, refill: 3 * time.Second, retryAfter: "3",
			otherLimit: health,
		},
		{
			name: "upgrades", route: route{"GET", "/api/lobbies/AAAAAA/ws"}, limit: 30, refill: 2 * time.Second,
			retryAfter: "2", sameLimit: []route{{"GET", "/api/lobbies/BBBBBB/ws"}},
			otherLimit: route{"GET", "/api/lobbies/AAAAAA"},
		},
		{
			name: "lobby codes", route: route{"GET", "/api/lobbies/AAAAAA"}, limit: 60, refill: time.Second, retryAfter: "1",
			sameLimit:  []route{{"GET", "/api/lobbies/BBBBBB"}, {"GET", "/api/lobbies/bbbbbb?a=b"}, {"HEAD", "/api/lobbies/AAAAAA"}},
			otherLimit: health,
		},
		{
			name: "everything else", route: health, limit: 300, refill: 200 * time.Millisecond, retryAfter: "1",
			sameLimit: []route{
				{"GET", "/api/players/me"}, {"GET", "/api/leaderboard"},
				{"OPTIONS", "/api/players"}, {"GET", "/nothing"},
			},
			otherLimit: route{"POST", "/api/players"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := clocktest.New(testStart)
			h := newTestRouter(func(d *Deps) { d.Now = c.Now })
			check := func(addr string, r route, allowed bool) {
				t.Helper()
				w := sendFrom(h, addr, r.method, r.path, nil)
				if got := w.Code != http.StatusTooManyRequests; got != allowed {
					t.Fatalf("%s %s from %s: status %d, want allowed: %v", r.method, r.path, addr, w.Code, allowed)
				}
			}

			for range tt.limit {
				check(client, tt.route, true)
			}
			w := sendFrom(h, client, tt.route.method, tt.route.path, nil)
			checkError(t, w, http.StatusTooManyRequests, codeRateLimited)
			if got := w.Header().Get("Retry-After"); got != tt.retryAfter {
				t.Errorf("Retry-After = %q, want %q", got, tt.retryAfter)
			}
			check("192.0.2.1:2000", tt.route, false) // the port is not part of the client
			for _, r := range tt.sameLimit {
				check(client, r, false)
			}
			check(client, tt.otherLimit, true)
			check(other, tt.route, true)

			c.Advance(tt.refill - 1)
			check(client, tt.route, false)
			c.Advance(1)
			check(client, tt.route, true)
			check(client, tt.route, false)
		})
	}
}

func TestRetryAfterIsRoundedUp(t *testing.T) {
	tests := []struct {
		wait time.Duration
		want string
	}{
		{1, "1"},
		{time.Second, "1"},
		{time.Second + 1, "2"},
		{6*time.Second - 1, "6"},
		{6 * time.Second, "6"},
	}
	for _, tt := range tests {
		if got := retryAfter(tt.wait); got != tt.want {
			t.Errorf("retryAfter(%v) = %s, want %s", tt.wait, got, tt.want)
		}
	}
}

func TestClientKey(t *testing.T) {
	const proxy = "10.0.0.1:1000"
	tests := []struct {
		name       string
		remote     string
		forwarded  []string // lines of the header
		trustProxy bool
		want       string
	}{
		{"IPv4", "192.0.2.1:1000", nil, false, "192.0.2.1"},
		{"IPv4 in IPv6", "[::ffff:192.0.2.1]:1000", nil, false, "192.0.2.1"},
		{"IPv6", "[2001:db8:1:2:3:4:5:6]:1000", nil, false, "2001:db8:1:2::/64"},
		{"same network", "[2001:db8:1:2::1]:1000", nil, false, "2001:db8:1:2::/64"},
		{"other network", "[2001:db8:1:3::1]:1000", nil, false, "2001:db8:1:3::/64"},
		{"zone", "[fe80::1%en0]:1000", nil, false, "fe80::/64"},
		{"not trusted", proxy, []string{"192.0.2.1"}, false, "10.0.0.1"},
		{"trusted", proxy, []string{"192.0.2.1"}, true, "192.0.2.1"},
		{"last entry", proxy, []string{"192.0.2.9, 192.0.2.8 ,192.0.2.1 "}, true, "192.0.2.1"},
		{"last line", proxy, []string{"192.0.2.9", "192.0.2.8, 192.0.2.1"}, true, "192.0.2.1"},
		{"trusted IPv6", proxy, []string{"2001:db8:1:2::1"}, true, "2001:db8:1:2::/64"},
		{"trusted IPv4 in IPv6", proxy, []string{"::ffff:192.0.2.1"}, true, "192.0.2.1"},
		{"no header", proxy, nil, true, "10.0.0.1"},
		{"empty header", proxy, []string{""}, true, "10.0.0.1"},
		{"invalid last entry", proxy, []string{"192.0.2.1, unknown"}, true, "10.0.0.1"},
		{"empty last entry", proxy, []string{"192.0.2.1,"}, true, "10.0.0.1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/", nil)
			r.RemoteAddr = tt.remote
			r.Header["X-Forwarded-For"] = tt.forwarded
			if got := clientKey(r, tt.trustProxy); got != tt.want {
				t.Errorf("key = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestRateLimitBehindAProxy checks that the setting reaches the limits.
func TestRateLimitBehindAProxy(t *testing.T) {
	for name, trust := range map[string]bool{"trusted": true, "not trusted": false} {
		t.Run(name, func(t *testing.T) {
			h := newTestRouter(func(d *Deps) { d.TrustProxy = trust })
			from := func(client string) int {
				return sendFrom(h, "10.0.0.1:1000", "POST", "/api/players",
					http.Header{"X-Forwarded-For": {client}}).Code
			}
			for range 10 {
				from("192.0.2.1")
			}
			if got := from("192.0.2.1"); got != http.StatusTooManyRequests {
				t.Errorf("same client: status = %d, want 429", got)
			}
			if got := from("192.0.2.2") != http.StatusTooManyRequests; got != trust {
				t.Errorf("other client allowed: %v, want %v", got, trust)
			}
		})
	}
}
