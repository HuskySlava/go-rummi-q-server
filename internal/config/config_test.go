package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// fullFile still has the timeout of older files, which is ignored.
const fullFile = `http_config:
  listen_host: "127.0.0.1"
  listen_port: 4000
  timeout: 10
  allowed_origins: ["https://file.test", "https://file2.test/"]
bot_config:
  step_pause_ms: 250
`

// writeFile returns the path of a config file with the content.
func writeFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

func getenv(env map[string]string) func(string) string {
	return func(key string) string { return env[key] }
}

// TestSafeDefaults also reads the file of the repo.
func TestSafeDefaults(t *testing.T) {
	for _, path := range []string{filepath.Join(t.TempDir(), "config.yaml"), "../../config.yaml"} {
		cfg, err := Load(path, getenv(nil))
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if cfg.Redis.Password != "" {
			t.Errorf("%s: the Redis password has a default", path)
		}
		if cfg.HTTPConfig.TrustProxy {
			t.Errorf("%s: a proxy is trusted by default", path)
		}
	}
}

func TestLoad(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "config.yaml")
	defaultOrigins := []string{"http://localhost:4200"}
	defaultHTTP := HTTPConfig{ListenPort: 3000, AllowedOrigins: defaultOrigins}
	defaultBots := BotConfig{StepPauseMS: 400}

	tests := []struct {
		name string
		path string
		env  map[string]string
		want Config
	}{
		{
			name: "missing file gives defaults",
			path: missing,
			want: Config{HTTPConfig: defaultHTTP, BotConfig: defaultBots},
		},
		{
			name: "empty file gives defaults",
			path: writeFile(t, ""),
			want: Config{HTTPConfig: defaultHTTP, BotConfig: defaultBots},
		},
		{
			name: "full file",
			path: writeFile(t, fullFile),
			want: Config{HTTPConfig: HTTPConfig{
				ListenHost: "127.0.0.1", ListenPort: 4000,
				AllowedOrigins: []string{"https://file.test", "https://file2.test"},
			}, BotConfig: BotConfig{StepPauseMS: 250}},
		},
		{
			name: "partial file keeps the other defaults",
			path: writeFile(t, "http_config:\n  listen_port: 4000\n"),
			want: Config{HTTPConfig: HTTPConfig{ListenPort: 4000, AllowedOrigins: defaultOrigins}, BotConfig: defaultBots},
		},
		{
			name: "origins with spaces, slashes, upper case and empty entries",
			path: missing,
			env:  map[string]string{"RQ_ALLOWED_ORIGINS": " https://A.test/ ,, http://b.test:8080, HTTP://[::1]:80"},
			want: Config{HTTPConfig: HTTPConfig{
				ListenPort:     3000,
				AllowedOrigins: []string{"https://a.test", "http://b.test:8080", "http://[::1]:80"},
			}, BotConfig: defaultBots},
		},
		{
			name: "trusted proxy",
			path: missing,
			env:  map[string]string{"RQ_TRUST_PROXY": "1"},
			want: Config{HTTPConfig: HTTPConfig{ListenPort: 3000, AllowedOrigins: defaultOrigins, TrustProxy: true}, BotConfig: defaultBots},
		},
		{
			name: "no trusted proxy",
			path: missing,
			env:  map[string]string{"RQ_TRUST_PROXY": "0"},
			want: Config{HTTPConfig: defaultHTTP, BotConfig: defaultBots},
		},
		{
			name: "the file can't trust a proxy",
			path: writeFile(t, "http_config:\n  trust_proxy: true\n  trustproxy: true\n"),
			want: Config{HTTPConfig: defaultHTTP, BotConfig: defaultBots},
		},
		{
			name: "environment wins over the file",
			path: writeFile(t, fullFile),
			env: map[string]string{
				"RQ_LISTEN_HOST":       "0.0.0.0",
				"RQ_LISTEN_PORT":       "5000",
				"RQ_ALLOWED_ORIGINS":   "https://env.test",
				"RQ_BOT_STEP_PAUSE_MS": "600",
				"RQ_REDIS_ADDR":        "redis.test:6379",
				"RQ_REDIS_PASSWORD":    "test-password",
				"RQ_REDIS_DB":          "2",
			},
			want: Config{
				HTTPConfig: HTTPConfig{
					ListenHost: "0.0.0.0", ListenPort: 5000,
					AllowedOrigins: []string{"https://env.test"},
				},
				BotConfig: BotConfig{StepPauseMS: 600},
				Redis:     RedisConfig{Addr: "redis.test:6379", Password: "test-password", DB: 2},
			},
		},
		{
			name: "environment without a file",
			path: missing,
			env:  map[string]string{"RQ_LISTEN_PORT": "5000"},
			want: Config{HTTPConfig: HTTPConfig{ListenPort: 5000, AllowedOrigins: defaultOrigins}, BotConfig: defaultBots},
		},
		{
			name: "bots without steps in the file",
			path: writeFile(t, "bot_config:\n  step_pause_ms: 0\n"),
			want: Config{HTTPConfig: defaultHTTP},
		},
		{
			name: "bots without steps in the environment",
			path: writeFile(t, "bot_config:\n  step_pause_ms: 250\n"),
			env:  map[string]string{"RQ_BOT_STEP_PAUSE_MS": "0"},
			want: Config{HTTPConfig: defaultHTTP},
		},
		{
			name: "longest pause",
			path: missing,
			env:  map[string]string{"RQ_BOT_STEP_PAUSE_MS": "2500"},
			want: Config{HTTPConfig: defaultHTTP, BotConfig: BotConfig{StepPauseMS: 2500}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Load(tt.path, getenv(tt.env))
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if !reflect.DeepEqual(*got, tt.want) {
				t.Errorf("Load = %+v, want %+v", *got, tt.want)
			}
		})
	}
}

func TestLoadRefusesOrigins(t *testing.T) {
	for _, origin := range []string{
		"*", "null", "a.test", "ftp://a.test", "https://", "https://a.test/path", "https://a.test//",
		"https://a.test?q", "https://*.a.test", "https://user@a.test", "https://a.test:", "https://a.test:port",
		"https://a.test https://b.test",
	} {
		t.Run(origin, func(t *testing.T) {
			env := map[string]string{"RQ_ALLOWED_ORIGINS": "https://ok.test," + origin}
			_, err := Load(filepath.Join(t.TempDir(), "config.yaml"), getenv(env))
			if err == nil || !strings.Contains(err.Error(), "RQ_ALLOWED_ORIGINS") {
				t.Errorf("Load error = %v, want it to name RQ_ALLOWED_ORIGINS", err)
			}
		})
	}
}

func TestLoadErrors(t *testing.T) {
	tests := []struct {
		name string
		path string
		env  map[string]string
		want string // part of the error
	}{
		{"wildcard origin in file", writeFile(t, "http_config:\n  allowed_origins: ['*']\n"), nil, "allowed_origins"},
		{"trust proxy not 0 or 1", writeFile(t, ""), map[string]string{"RQ_TRUST_PROXY": "true"}, "RQ_TRUST_PROXY"},
		{"unreadable file", t.TempDir(), nil, "read config"},
		{"bad YAML", writeFile(t, "http_config: ["), nil, "parse config"},
		{"port in file out of range", writeFile(t, "http_config:\n  listen_port: 0\n"), nil, "listen_port"},
		{"port not a number", writeFile(t, ""), map[string]string{"RQ_LISTEN_PORT": "http"}, "RQ_LISTEN_PORT"},
		{"port out of range", writeFile(t, ""), map[string]string{"RQ_LISTEN_PORT": "65536"}, "RQ_LISTEN_PORT"},
		{"pause in file negative", writeFile(t, "bot_config:\n  step_pause_ms: -1\n"), nil, "step_pause_ms"},
		{"pause not a number", writeFile(t, ""), map[string]string{"RQ_BOT_STEP_PAUSE_MS": "400ms"}, "RQ_BOT_STEP_PAUSE_MS"},
		{"pause too long", writeFile(t, ""), map[string]string{"RQ_BOT_STEP_PAUSE_MS": "2501"}, "RQ_BOT_STEP_PAUSE_MS"},
		{"db not a number", writeFile(t, ""), map[string]string{"RQ_REDIS_DB": "one"}, "RQ_REDIS_DB"},
		{"db negative", writeFile(t, ""), map[string]string{"RQ_REDIS_DB": "-1"}, "RQ_REDIS_DB"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load(tt.path, getenv(tt.env))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Load error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}
