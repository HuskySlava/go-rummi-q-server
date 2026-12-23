// Package config loads the server settings: defaults first, then the YAML file,
// then environment variables.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	defaultPort   = 3000
	defaultOrigin = "http://localhost:4200" // the Angular development server

	defaultStepPauseMS = 400
	maxStepPauseMS     = 2500 // all steps of a turn together never take longer
)

// originPattern matches what browsers send: no path, and only ASCII hosts. It
// allows no wildcard.
var originPattern = regexp.MustCompile(`^https?://([a-z0-9._-]+|\[[0-9a-f:.]+\])(:[0-9]{1,5})?$`)

// HTTPConfig holds the settings of the HTTP server.
type HTTPConfig struct {
	ListenHost string `yaml:"listen_host"`
	ListenPort int    `yaml:"listen_port"`
	// AllowedOrigins are the web pages that may use the API, in lower case.
	AllowedOrigins []string `yaml:"allowed_origins"`
	// TrustProxy says that every request comes through a proxy that sets the
	// X-Forwarded headers. Only the environment sets it, because it depends on
	// where the server runs.
	TrustProxy bool `yaml:"-"`
}

// RedisConfig says how to reach Redis. An empty Addr means no Redis.
type RedisConfig struct {
	Addr     string
	Password string
	DB       int
}

// BotConfig holds the settings of the bots.
type BotConfig struct {
	// StepPauseMS is the pause after each meld that a bot places, in
	// milliseconds. With 0 it plays all of them at once.
	StepPauseMS int `yaml:"step_pause_ms"`
}

// Config holds all settings of the server.
type Config struct {
	HTTPConfig HTTPConfig `yaml:"http_config"`
	BotConfig  BotConfig  `yaml:"bot_config"`
	// Redis is set by the environment only, so no password ends up in the file.
	Redis RedisConfig `yaml:"-"`
}

// Load reads the file at path and applies the RQ_* variables from getenv over
// it. A missing file is fine. An empty variable counts as unset.
func Load(path string, getenv func(string) string) (*Config, error) {
	cfg := &Config{
		HTTPConfig: HTTPConfig{
			ListenPort:     defaultPort,
			AllowedOrigins: []string{defaultOrigin},
		},
		BotConfig: BotConfig{StepPauseMS: defaultStepPauseMS},
	}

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
	if cfg.HTTPConfig.AllowedOrigins, err = cleanOrigins(cfg.HTTPConfig.AllowedOrigins); err != nil {
		return nil, err
	}
	if err := setBool(&cfg.HTTPConfig.TrustProxy, getenv, "RQ_TRUST_PROXY"); err != nil {
		return nil, err
	}
	if err := setInt(&cfg.HTTPConfig.ListenPort, getenv, "RQ_LISTEN_PORT"); err != nil {
		return nil, err
	}
	if err := setInt(&cfg.Redis.DB, getenv, "RQ_REDIS_DB"); err != nil {
		return nil, err
	}

	if err := setInt(&cfg.BotConfig.StepPauseMS, getenv, "RQ_BOT_STEP_PAUSE_MS"); err != nil {
		return nil, err
	}

	if p := cfg.BotConfig.StepPauseMS; p < 0 || p > maxStepPauseMS {
		return nil, fmt.Errorf("step_pause_ms (RQ_BOT_STEP_PAUSE_MS) is %d, want 0 to %d", p, maxStepPauseMS)
	}
	if p := cfg.HTTPConfig.ListenPort; p < 1 || p > 65535 {
		return nil, fmt.Errorf("listen_port (RQ_LISTEN_PORT) is %d, want 1 to 65535", p)
	}
	if cfg.Redis.DB < 0 {
		return nil, fmt.Errorf("RQ_REDIS_DB is %d, want 0 or more", cfg.Redis.DB)
	}
	return cfg, nil
}

// cleanOrigins brings origins into the form that browsers send, in lower case and
// without a slash at the end, and drops empty ones. It refuses what no browser
// sends, because that would silently allow nothing.
func cleanOrigins(origins []string) ([]string, error) {
	var clean []string
	for _, origin := range origins {
		origin = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(origin), "/"))
		if origin == "" {
			continue
		}
		if !originPattern.MatchString(origin) {
			return nil, fmt.Errorf("allowed_origins (RQ_ALLOWED_ORIGINS): %q is not like https://example.com", origin)
		}
		clean = append(clean, origin)
	}
	return clean, nil
}

func setBool(dst *bool, getenv func(string) string, key string) error {
	switch v := getenv(key); v {
	case "":
	case "0":
		*dst = false
	case "1":
		*dst = true
	default:
		return fmt.Errorf("%s is %q, want 0 or 1", key, v)
	}
	return nil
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
