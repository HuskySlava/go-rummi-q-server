// Package config loads the server settings: defaults first, then the YAML file,
// then environment variables.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	defaultPort    = 3000
	defaultTimeout = 30
	defaultOrigin  = "http://localhost:4200" // the Angular development server
)

// HTTPConfig holds the settings of the HTTP server. Timeout is in seconds.
// AllowedOrigins are the web pages that may open a WebSocket.
type HTTPConfig struct {
	ListenHost     string   `yaml:"listen_host"`
	ListenPort     int      `yaml:"listen_port"`
	Timeout        int      `yaml:"timeout"`
	AllowedOrigins []string `yaml:"allowed_origins"`
}

// RedisConfig says how to reach Redis. An empty Addr means no Redis.
type RedisConfig struct {
	Addr     string
	Password string
	DB       int
}

// Config holds all settings of the server.
type Config struct {
	HTTPConfig HTTPConfig `yaml:"http_config"`
	// Redis is set by the environment only, so no password ends up in the file.
	Redis RedisConfig `yaml:"-"`
}

// Load reads the file at path and applies the RQ_* variables from getenv over
// it. A missing file is fine. An empty variable counts as unset.
func Load(path string, getenv func(string) string) (*Config, error) {
	cfg := &Config{HTTPConfig: HTTPConfig{
		ListenPort:     defaultPort,
		Timeout:        defaultTimeout,
		AllowedOrigins: []string{defaultOrigin},
	}}

	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("read config: %w", err)
	}
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}

	setString(&cfg.HTTPConfig.ListenHost, getenv, "RQ_LISTEN_HOST")
	setString(&cfg.Redis.Addr, getenv, "RQ_REDIS_ADDR")
	setString(&cfg.Redis.Password, getenv, "RQ_REDIS_PASSWORD")
	if v := getenv("RQ_ALLOWED_ORIGINS"); v != "" {
		cfg.HTTPConfig.AllowedOrigins = strings.Split(v, ",")
	}
	cfg.HTTPConfig.AllowedOrigins = cleanOrigins(cfg.HTTPConfig.AllowedOrigins)
	if err := setInt(&cfg.HTTPConfig.ListenPort, getenv, "RQ_LISTEN_PORT"); err != nil {
		return nil, err
	}
	if err := setInt(&cfg.Redis.DB, getenv, "RQ_REDIS_DB"); err != nil {
		return nil, err
	}

	if p := cfg.HTTPConfig.ListenPort; p < 1 || p > 65535 {
		return nil, fmt.Errorf("listen_port (RQ_LISTEN_PORT) is %d, want 1 to 65535", p)
	}
	if cfg.Redis.DB < 0 {
		return nil, fmt.Errorf("RQ_REDIS_DB is %d, want 0 or more", cfg.Redis.DB)
	}
	return cfg, nil
}

// cleanOrigins brings origins into the form that browsers send, without a slash
// at the end, and drops empty ones.
func cleanOrigins(origins []string) []string {
	var clean []string
	for _, origin := range origins {
		if origin = strings.TrimSuffix(strings.TrimSpace(origin), "/"); origin != "" {
			clean = append(clean, origin)
		}
	}
	return clean
}

func setString(dst *string, getenv func(string) string, key string) {
	if v := getenv(key); v != "" {
		*dst = v
	}
}

func setInt(dst *int, getenv func(string) string, key string) error {
	v := getenv(key)
	if v == "" {
		return nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fmt.Errorf("%s: %w", key, err)
	}
	*dst = n
	return nil
}
