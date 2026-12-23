package main

import (
	"bytes"
	"go/parser"
	"go/token"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"go-rummi-q-server/internal/config"
	"go-rummi-q-server/internal/store"
)

// fakeEnv returns a getenv that knows only the variables in env.
func fakeEnv(env map[string]string) func(string) string {
	return func(key string) string { return env[key] }
}

// TestSecureRandom looks at the imports, because the lobby codes and the shuffles
// don't show where they come from.
func TestSecureRandom(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "main.go", nil, parser.ImportsOnly)
	if err != nil {
		t.Fatal(err)
	}
	secure := false
	for _, spec := range file.Imports {
		switch path, _ := strconv.Unquote(spec.Path.Value); path {
		case "crypto/rand":
			secure = true
		case "math/rand", "math/rand/v2":
			t.Errorf("main.go imports %s", path)
		}
	}
	if !secure {
		t.Error("main.go doesn't import crypto/rand")
	}
}

func TestRunVersion(t *testing.T) {
	// The invalid port proves that the config isn't loaded.
	getenv := fakeEnv(map[string]string{"RQ_LISTEN_PORT": "invalid"})
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-version"}, getenv, &stdout, &stderr); code != 0 {
		t.Errorf("exit code = %d, want 0", code)
	}
	if got, want := stdout.String(), version+"\n"; got != want {
		t.Errorf("stdout = %q, want %q", got, want)
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr = %q, want nothing", stderr.String())
	}
}

func TestRunHealthcheck(t *testing.T) {
	healthy := func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/health" {
			w.WriteHeader(http.StatusNotFound)
		}
	}
	unavailable := func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}
	redirect := func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/health" {
			http.Redirect(w, r, "/elsewhere", http.StatusFound)
		}
	}

	tests := []struct {
		name    string
		handler http.HandlerFunc
		closed  bool
		want    int
	}{
		{name: "healthy", handler: healthy, want: 0},
		{name: "unavailable", handler: unavailable, want: 1},
		{name: "redirect", handler: redirect, want: 1},
		{name: "closed", handler: healthy, closed: true, want: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(tt.handler)
			defer srv.Close()
			host, port, err := net.SplitHostPort(srv.Listener.Addr().String())
			if err != nil {
				t.Fatalf("SplitHostPort: %v", err)
			}
			if tt.closed {
				srv.Close()
			}

			getenv := fakeEnv(map[string]string{"RQ_LISTEN_HOST": host, "RQ_LISTEN_PORT": port})
			var stdout, stderr bytes.Buffer
			if code := run([]string{"-healthcheck"}, getenv, &stdout, &stderr); code != tt.want {
				t.Errorf("exit code = %d, want %d (stderr %q)", code, tt.want, stderr.String())
			}
			if failed := tt.want != 0; (stderr.Len() > 0) != failed {
				t.Errorf("stderr = %q, want a message: %t", stderr.String(), failed)
			}
		})
	}
}

func TestHealthURL(t *testing.T) {
	tests := []struct {
		host string
		want string
	}{
		{"", "http://127.0.0.1:3000/api/health"},
		{"0.0.0.0", "http://127.0.0.1:3000/api/health"},
		{"::", "http://127.0.0.1:3000/api/health"},
		{"[::]", "http://127.0.0.1:3000/api/health"},
		{"192.0.2.7", "http://192.0.2.7:3000/api/health"},
		{"::1", "http://[::1]:3000/api/health"},
		{"[::1]", "http://[::1]:3000/api/health"},
	}
	for _, tt := range tests {
		t.Run(tt.host, func(t *testing.T) {
			cfg := config.HTTPConfig{ListenHost: tt.host, ListenPort: 3000}
			if got := healthURL(cfg); got != tt.want {
				t.Errorf("healthURL = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRunBadFlag(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-nope"}, fakeEnv(nil), &stdout, &stderr); code != 2 {
		t.Errorf("exit code = %d, want 2", code)
	}
	if !strings.Contains(stderr.String(), "-nope") {
		t.Errorf("stderr %q doesn't name the flag", stderr.String())
	}
}

func TestOpenStoreMemory(t *testing.T) {
	s, err := openStore(t.Context(), config.RedisConfig{}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("openStore: %v", err)
	}
	if err := s.PutPlayer(t.Context(), store.Player{ID: "p_1", Name: "Ada"}); err != nil {
		t.Fatalf("PutPlayer: %v", err)
	}
	if p, err := s.PlayerByID(t.Context(), "p_1"); err != nil || p.Name != "Ada" {
		t.Errorf("PlayerByID = %+v, %v, want Ada", p, err)
	}
}

func TestOpenStoreRedisUnreachable(t *testing.T) {
	// Nothing listens on port 1, so the connection is refused at once.
	const addr = "127.0.0.1:1"
	cfg := config.RedisConfig{Addr: addr, Password: "test-password"}
	_, err := openStore(t.Context(), cfg, slog.New(slog.DiscardHandler))
	if err == nil {
		t.Fatal("openStore succeeded, want an error")
	}
	if !strings.Contains(err.Error(), addr) {
		t.Errorf("error %q doesn't name the address", err)
	}
	if strings.Contains(err.Error(), "test-password") {
		t.Errorf("error %q contains the password", err)
	}
}
