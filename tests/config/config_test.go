package config_test

import (
	"bytes"
	"log/slog"
	"maps"
	"strings"
	"testing"
	"time"

	"nightwatch/internal/config"
)

func TestLoadFromLookup(t *testing.T) {
	mapLookup := func(m map[string]string) func(string) (string, bool) {
		return func(k string) (string, bool) {
			v, ok := m[k]
			return v, ok
		}
	}

	t.Run("defaults", func(t *testing.T) {
		cfg, err := config.LoadFromLookup(mapLookup(nil))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.AppName != "night_watch" || cfg.AppEnv != "production" || cfg.AppDebug {
			t.Fatalf("unexpected app defaults: %+v", cfg)
		}
		if cfg.Port != 8080 || cfg.LogLevel != slog.LevelInfo {
			t.Fatalf("unexpected port/level: %d %v", cfg.Port, cfg.LogLevel)
		}
		if cfg.SessionIdleTTL != 72*time.Hour || cfg.CompileTimeout != 6*time.Second {
			t.Fatalf("unexpected durations: %v %v", cfg.SessionIdleTTL, cfg.CompileTimeout)
		}
		if cfg.LLMEnabled() {
			t.Fatalf("expected LLM disabled by default")
		}
	})

	t.Run("app_debug forces debug log level and PORT never reads APP_PORT", func(t *testing.T) {
		cfg, err := config.LoadFromLookup(mapLookup(map[string]string{
			"APP_ENV":   "local",
			"APP_DEBUG": "true",
			"APP_PORT":  "127.0.0.1:8082",
			"PORT":      "8080",
			"LOG_LEVEL": "info",
		}))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.Port != 8080 || cfg.LogLevel != slog.LevelDebug {
			t.Fatalf("expected port 8080 & DEBUG level, got %d %v", cfg.Port, cfg.LogLevel)
		}
	})

	t.Run("valid anthropic llm and secret redaction", func(t *testing.T) {
		cfg, err := config.LoadFromLookup(mapLookup(map[string]string{
			"PORT":             "9090",
			"LOG_LEVEL":        "warn",
			"SESSION_IDLE_TTL": "24h",
			"COMPILE_TIMEOUT":  "4s",
			"LLM_PROVIDER":     "anthropic",
			"LLM_MODEL":        "claude-haiku-5-5",
			"LLM_API_KEY":      "sk-ant-secret-do-not-log",
		}))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !cfg.LLMEnabled() || cfg.LLMBaseURL != "https://api.anthropic.com" {
			t.Fatalf("unexpected LLM config (must have no /v1 suffix): %+v", cfg)
		}

		var buf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&buf, nil))
		logger.Info("startup", "config", cfg)
		if strings.Contains(buf.String(), "sk-ant-secret-do-not-log") {
			t.Fatalf("API key leaked into log output: %s", buf.String())
		}
	})

	t.Run("postgres and its password in the log", func(t *testing.T) {
		env := map[string]string{"DB_CONNECTION": "postgres", "DB_HOST": "pgsql", "DB_NAME": "n", "DB_USER": "u", "DB_PASSWORD": "db-secret"}
		cfg, err := config.LoadFromLookup(mapLookup(env))
		if err != nil {
			t.Fatal(err)
		}
		if !cfg.DBEnabled() || cfg.DBPort != 5432 {
			t.Fatalf("unexpected database config: enabled %v, port %d", cfg.DBEnabled(), cfg.DBPort)
		}
		var buf bytes.Buffer
		slog.New(slog.NewJSONHandler(&buf, nil)).Info("startup", "config", cfg)
		if strings.Contains(buf.String(), "db-secret") {
			t.Fatal("the database password is in the log")
		}
		for _, key := range []string{"DB_HOST", "DB_NAME", "DB_USER", "DB_PASSWORD"} {
			incomplete := maps.Clone(env)
			delete(incomplete, key)
			if _, err := config.LoadFromLookup(mapLookup(incomplete)); err == nil || !strings.Contains(err.Error(), key) {
				t.Errorf("without %s: error %v", key, err)
			}
		}
	})

	badCases := []struct {
		name string
		env  map[string]string
	}{
		{"bad app env", map[string]string{"APP_ENV": "staging-unknown"}},
		{"bad app debug", map[string]string{"APP_DEBUG": "notabool"}},
		{"bad port string", map[string]string{"PORT": "abc"}},
		{"bad port range", map[string]string{"PORT": "70000"}},
		{"bad log level", map[string]string{"LOG_LEVEL": "trace"}},
		{"bad ttl", map[string]string{"SESSION_IDLE_TTL": "-1h"}},
		{"bad compile timeout zero", map[string]string{"COMPILE_TIMEOUT": "0s"}},
		{"bad compile timeout >8s", map[string]string{"COMPILE_TIMEOUT": "10s"}},
		{"inline comment after empty LLM_PROVIDER", map[string]string{"LLM_PROVIDER": "# comment"}},
		{"unimplemented openai provider rejected", map[string]string{"LLM_PROVIDER": "openai", "LLM_MODEL": "m", "LLM_API_KEY": "k"}},
		{"unimplemented gemini provider rejected", map[string]string{"LLM_PROVIDER": "gemini", "LLM_MODEL": "m", "LLM_API_KEY": "k"}},
		{"provider missing key", map[string]string{"LLM_PROVIDER": "anthropic", "LLM_MODEL": "m"}},
		{"provider missing model", map[string]string{"LLM_PROVIDER": "anthropic", "LLM_API_KEY": "k"}},
		{"unknown database", map[string]string{"DB_CONNECTION": "mysql"}},
		{"bad base url", map[string]string{"LLM_BASE_URL": "ftp://bad"}},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := config.LoadFromLookup(mapLookup(tc.env)); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}
