// Command cmd runs the Rummi Q server.
package main

import (
	"context"
	"crypto/rand"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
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
	shutdownGrace    = 10 * time.Second
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	// After the first signal, a second one ends the process at once.
	context.AfterFunc(ctx, stop)

	if err := run(ctx, logger); err != nil {
		logger.Error("Server failed", "error", err)
		os.Exit(1)
	}
}

// run serves until ctx ends. It returns an error only if the server can't start
// or fails.
func run(ctx context.Context, logger *slog.Logger) error {
	cfg, err := config.Load(configPath(), os.Getenv)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	st, err := openStore(ctx, cfg.Redis, logger)
	if err != nil {
		return fmt.Errorf("open store: %w", err)
	}

	realClock := clock.Real()
	deps := transport.Deps{
		Players:        players.NewService(st),
		Lobbies:        lobbies.NewManager(realClock, rand.Reader, lobbies.DefaultThinkTime(), st, logger),
		Leaderboard:    st,
		Logger:         logger,
		Now:            realClock.Now,
		Clock:          realClock,
		AllowedOrigins: cfg.HTTPConfig.AllowedOrigins,
		TrustProxy:     cfg.HTTPConfig.TrustProxy,
	}

	ln, err := net.Listen("tcp", cfg.HTTPConfig.ListenHost+":"+strconv.Itoa(cfg.HTTPConfig.ListenPort))
	if err != nil {
		return err
	}
	logger.Info("Server started", "address", ln.Addr().String())
	if err := transport.Serve(ctx, ln, shutdownGrace, deps); err != nil {
		return err
	}
	logger.Info("Server stopped")
	return nil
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
func openStore(ctx context.Context, cfg config.RedisConfig, logger *slog.Logger) (store.Store, error) {
	if cfg.Addr == "" {
		logger.Warn("RQ_REDIS_ADDR is not set: data is kept in memory and lost on restart")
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
