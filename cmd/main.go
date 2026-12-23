// Command cmd runs the Rummi Q server.
package main

import (
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"io"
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

// version is set at build time with -ldflags "-X main.version=...", which only
// works on a package variable. Nothing writes to it at runtime.
var version = "dev"

func main() {
	os.Exit(run(os.Args[1:], os.Getenv, os.Stdout, os.Stderr))
}

// run does what the flags in args ask for and returns the exit code. Without a
// flag it serves until a signal ends it.
func run(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("rummi-q", flag.ContinueOnError)
	flags.SetOutput(stderr)
	showVersion := flags.Bool("version", false, "print the version and exit")
	healthcheck := flags.Bool("healthcheck", false, "check that the server on the configured port is up, and exit with 0 or 1")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	if *showVersion {
		fmt.Fprintln(stdout, version)
		return 0
	}

	logger := slog.New(slog.NewJSONHandler(stderr, nil))
	cfg, err := config.Load(configPath(), getenv)
	if err != nil {
		logger.Error("Can't load the config", "error", err)
		return 1
	}

	if *healthcheck {
		if err := checkHealth(context.Background(), cfg.HTTPConfig); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		return 0
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// After the first signal, a second one ends the process at once.
	context.AfterFunc(ctx, stop)

	if err := serve(ctx, cfg, logger); err != nil {
		logger.Error("Server failed", "error", err)
		return 1
	}
	return 0
}

// serve runs the server until ctx ends. It returns an error only if the server
// can't start or fails.
func serve(ctx context.Context, cfg *config.Config, logger *slog.Logger) error {
	st, err := openStore(ctx, cfg.Redis, logger)
	if err != nil {
		return fmt.Errorf("open store: %w", err)
	}

	realClock := clock.Real()
	stepPause := time.Duration(cfg.BotConfig.StepPauseMS) * time.Millisecond
	deps := transport.Deps{
		Players:        players.NewService(st),
		Lobbies:        lobbies.NewManager(realClock, rand.Reader, lobbies.DefaultThinkTime(), stepPause, st, logger),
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
	logger.Info("Server started", "version", version, "address", ln.Addr().String())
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
