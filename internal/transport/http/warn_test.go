package transport

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"go-rummi-q-server/internal/clock/clocktest"
)

const (
	addressWarning = "The address of a client is unknown or doubtful"
	limitWarning   = "A limit per address refuses a client"
)

// checkNoAddress checks that the log has none of the addresses and header values.
func checkNoAddress(t *testing.T, logs *lockedBuffer, values ...string) {
	t.Helper()
	for _, value := range values {
		if strings.Contains(logs.String(), value) {
			t.Errorf("the log has %q:\n%s", value, logs)
		}
	}
}

func TestAddressWarnings(t *testing.T) {
	const proxy, local, health = "198.51.100.7:1000", "127.0.0.1:1000", "/api/health"
	tests := []struct {
		name       string
		remote     string
		path       string
		forwarded  []string // lines of the header
		trustProxy bool
		want       string // the reason; empty for no warning
	}{
		{"one address", proxy, health, []string{"192.0.2.1"}, true, ""},
		{"missing", proxy, health, nil, true, addressMissing},
		{"empty", proxy, health, []string{""}, true, addressInvalid},
		{"not an address", proxy, health, []string{"nonsense-7"}, true, addressInvalid},
		{"two entries", proxy, health, []string{"192.0.2.2, 192.0.2.1"}, true, addressNotAlone},
		{"two lines", proxy, health, []string{"192.0.2.2", "192.0.2.1"}, true, addressNotAlone},
		{"private", proxy, health, []string{"10.1.2.3"}, true, addressNotPublic},
		{"private IPv6", proxy, health, []string{"fd00::1"}, true, addressNotPublic},
		{"loopback", proxy, health, []string{"127.0.0.1"}, true, addressNotPublic},

		{"own health check", local, health, nil, true, ""},
		{"own health check with a header", local, health, []string{"nonsense-7"}, true, addressInvalid},
		{"other request from the same machine", local, "/api/leaderboard/", nil, true, addressMissing},

		{"no proxy", proxy, health, nil, false, ""},
		{"forgotten setting", proxy, health, []string{"192.0.2.1"}, false, addressIgnored},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logger, logs := newTestLogger()
			c := clocktest.New(testStart)
			h := newTestRouter(func(d *Deps) {
				d.Logger, d.Now, d.TrustProxy = logger, c.Now, tt.trustProxy
			})
			for minute := 1; minute <= 2; minute++ {
				for range 3 {
					header := http.Header{}
					if tt.forwarded != nil {
						header["X-Forwarded-For"] = tt.forwarded
					}
					sendFrom(h, tt.remote, "GET", tt.path, header)
				}
				lines := logs.lines(t, addressWarning)
				if tt.want == "" {
					if len(lines) != 0 {
						t.Fatalf("warnings = %v, want none", lines)
					}
					continue
				}
				if len(lines) != minute {
					t.Fatalf("%d warnings in minute %d, want one per minute", len(lines), minute)
				}
				if lines[0]["reason"] != tt.want || lines[0]["level"] != "WARN" {
					t.Errorf("warning = %v, want the reason %q", lines[0], tt.want)
				}
				c.Advance(time.Minute)
			}
			checkNoAddress(t, logs, "192.0.2.", "198.51.100.7", "127.0.0.1", "10.1.2.3", "fd00::1", "nonsense-7")
		})
	}
}

func TestLimitWarnings(t *testing.T) {
	logger, logs := newTestLogger()
	c := clocktest.New(testStart)
	h := newTestRouter(func(d *Deps) { d.Logger, d.Now = logger, c.Now })
	wantWarnings := func(limits ...string) {
		t.Helper()
		lines := logs.lines(t, limitWarning)
		if len(lines) != len(limits) {
			t.Fatalf("%d warnings, want %d: %v", len(lines), len(limits), lines)
		}
		for i, limit := range limits {
			if lines[i]["limit"] != limit || lines[i]["level"] != "WARN" {
				t.Errorf("warning %d = %v, want the limit %q", i, lines[i], limit)
			}
			checkKeys(t, lines[i], "time", "level", "msg", "limit")
		}
	}
	exceed := func(addr, method, path string, limit int) {
		for range limit + 3 {
			sendFrom(h, addr, method, path, nil)
		}
	}

	for range playersPerMinute {
		sendFrom(h, "192.0.2.1:1000", "POST", "/api/players", nil)
	}
	wantWarnings()
	exceed("192.0.2.1:1000", "POST", "/api/players", playersPerMinute)
	exceed("192.0.2.2:1000", "POST", "/api/players", playersPerMinute)
	wantWarnings("create a player")
	exceed("192.0.2.1:1000", "GET", "/api/lobbies/AAAAAA", lookupsPerMinute)
	wantWarnings("create a player", "look up a lobby")

	c.Advance(time.Minute)
	exceed("192.0.2.1:1000", "POST", "/api/players", playersPerMinute)
	wantWarnings("create a player", "look up a lobby", "create a player")
	checkNoAddress(t, logs, "192.0.2.")
}
