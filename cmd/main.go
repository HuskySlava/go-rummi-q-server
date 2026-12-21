// Command cmd runs the Rummi Q server.
package main

import (
	"context"
	"crypto/rand"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/redis/go-redis/v9"

	"go-rummi-q-server/internal/clock"
	"go-rummi-q-server/internal/config"
	"go-rummi-q-server/internal/domain/lobbies"
	"go-rummi-q-server/internal/players"
	"go-rummi-q-server/internal/store"
	transport "go-rummi-q-server/internal/transport/http"
)

const (
	configFile       = "config.yaml"
	redisPingTimeout = 5 * time.Second
)

func main() {
	cfg, err := config.Load(configPath(), os.Getenv)
	if err != nil {
		log.Fatalf("Failed loading config: %v", err)
	}

	st, err := openStore(context.Background(), cfg.Redis)
	if err != nil {
		log.Fatalf("Failed opening store: %v", err)
	}
	deps := transport.Deps{
		Players:        players.NewService(st),
		Lobbies:        lobbies.NewManager(clock.Real(), rand.Reader, lobbies.DefaultThinkTime(), st),
		Leaderboard:    st,
		AllowedOrigins: cfg.HTTPConfig.AllowedOrigins,
	}

	log.Printf("Starting server at %s:%d", cfg.HTTPConfig.ListenHost, cfg.HTTPConfig.ListenPort)
	err = transport.StartServer(cfg.HTTPConfig, deps)
	if err != nil {
		log.Fatalf("Server start error: %v", err)
	}
}

// configPath prefers the file next to the binary. The working directory is for
// development with "go run".
func configPath() string {
	if exe, err := os.Executable(); err == nil {
		path := filepath.Join(filepath.Dir(exe), configFile)
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	return configFile
}

// openStore returns a Redis store if an address is set, and a memory store
// otherwise. It fails if Redis can't be reached.
func openStore(ctx context.Context, cfg config.RedisConfig) (store.Store, error) {
	if cfg.Addr == "" {
		log.Print("RQ_REDIS_ADDR is not set: data is kept in memory and lost on restart")
		return store.NewMemory(), nil
	}

	client := redis.NewClient(&redis.Options{
		Addr:     cfg.Addr,
		Password: cfg.Password,
		DB:       cfg.DB,
	})

	ctx, cancel := context.WithTimeout(ctx, redisPingTimeout)
	defer cancel()
	if err := client.Ping(ctx).Err(); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("connect to redis at %s: %w", cfg.Addr, err)
	}
	return store.NewRedis(client), nil
}
