package main

import (
	"log/slog"
	"strings"
	"testing"

	"go-rummi-q-server/internal/config"
	"go-rummi-q-server/internal/store"
)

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
