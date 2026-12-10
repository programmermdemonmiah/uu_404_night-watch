package config

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestLoadFromLookup(t *testing.T) {
	mapLookup := func(m map[string]string) func(string) (string, bool) {
		return func(k string) (string, bool) {
			v, ok := m[k]
			return v, ok
		}
	}

	t.Run("defaults", func(t *testing.T) {
		cfg, err := LoadFromLookup(mapLookup(nil))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.AppName != "night-watch" || cfg.AppEnv != "production" || cfg.AppDebug {
			t.Fatalf("unexpected app defaults: %+v", cfg)
		}
		if cfg.Port != 8080 || cfg.LogLevel != slog.LevelInfo {
			t.Fatalf("unexpected port/level: %d %v", cfg.Port, cfg.LogLevel)
		}
		if cfg.SessionIdleTTL != 72*time.Hour || cfg.CompileTimeout != 5*time.Second {
			t.Fatalf("unexpected durations: %v %v", cfg.SessionIdleTTL, cfg.CompileTimeout)
		}
		if cfg.LLMEnabled() {
			t.Fatalf("expected LLM disabled by default")
		}
	})

	t.Run("app_debug forces debug log level and APP_INTERNAL_PORT fallback", func(t *testing.T) {
		cfg, err := LoadFromLookup(mapLookup(map[string]string{
			"APP_ENV":           "local",
			"APP_DEBUG":         "true",
			"APP_INTERNAL_PORT": "9000",
			"LOG_LEVEL":         "info",
		}))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.Port != 9000 || cfg.LogLevel != slog.LevelDebug {
			t.Fatalf("expected port 9000 & DEBUG level, got %d %v", cfg.Port, cfg.LogLevel)
		}
	})

	t.Run("valid llm and secret redaction", func(t *testing.T) {
		cfg, err := LoadFromLookup(mapLookup(map[string]string{
			"PORT":             "9090",
			"LOG_LEVEL":        "warn",
			"SESSION_IDLE_TTL": "24h",
			"COMPILE_TIMEOUT":  "4s",
			"LLM_PROVIDER":     "openai",
			"LLM_MODEL":        "gpt-4o-mini",
			"LLM_API_KEY":      "sk-secret-do-not-log",
		}))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !cfg.LLMEnabled() || cfg.LLMBaseURL != "https://api.openai.com/v1" {
			t.Fatalf("unexpected LLM config: %+v", cfg)
		}

		var buf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&buf, nil))
		logger.Info("startup", "config", cfg)
		if strings.Contains(buf.String(), "sk-secret-do-not-log") {
			t.Fatalf("API key leaked into log output: %s", buf.String())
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
		{"unknown provider", map[string]string{"LLM_PROVIDER": "foo", "LLM_MODEL": "m", "LLM_API_KEY": "k"}},
		{"provider missing key", map[string]string{"LLM_PROVIDER": "openai", "LLM_MODEL": "m"}},
		{"provider missing model", map[string]string{"LLM_PROVIDER": "gemini", "LLM_API_KEY": "k"}},
		{"bad base url", map[string]string{"LLM_BASE_URL": "ftp://bad"}},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := LoadFromLookup(mapLookup(tc.env)); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}
