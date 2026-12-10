package config

import (
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds all runtime settings loaded from environment variables.
// internal/config is the sole package that reads process environment variables.
type Config struct {
	AppName        string
	AppEnv         string
	AppDebug       bool
	Port           int
	LogLevel       slog.Level
	SessionIdleTTL time.Duration
	CompileTimeout time.Duration

	LLMProvider string
	LLMBaseURL  string
	LLMModel    string
	LLMAPIKey   string
}

// LogValue implements slog.LogValuer so LLMAPIKey is never written to logs.
func (c Config) LogValue() slog.Value {
	hasKey := c.LLMAPIKey != ""
	return slog.GroupValue(
		slog.String("app_name", c.AppName),
		slog.String("app_env", c.AppEnv),
		slog.Bool("app_debug", c.AppDebug),
		slog.Int("port", c.Port),
		slog.String("log_level", c.LogLevel.String()),
		slog.Duration("session_idle_ttl", c.SessionIdleTTL),
		slog.Duration("compile_timeout", c.CompileTimeout),
		slog.String("llm_provider", c.LLMProvider),
		slog.String("llm_base_url", c.LLMBaseURL),
		slog.String("llm_model", c.LLMModel),
		slog.Bool("llm_api_key_set", hasKey),
	)
}

// Load reads and validates configuration from the process environment.
func Load() (Config, error) {
	return LoadFromLookup(os.LookupEnv)
}

// LoadFromLookup reads and validates configuration using a custom lookup function (for testing).
func LoadFromLookup(lookup func(string) (string, bool)) (Config, error) {
	get := func(key string) string {
		v, ok := lookup(key)
		if !ok {
			return ""
		}
		return strings.TrimSpace(v)
	}

	cfg := Config{
		AppName:        "night-watch",
		AppEnv:         "production",
		AppDebug:       false,
		Port:           8080,
		LogLevel:       slog.LevelInfo,
		SessionIdleTTL: 72 * time.Hour,
		CompileTimeout: 5 * time.Second,
	}

	if v := get("APP_NAME"); v != "" {
		cfg.AppName = v
	}

	if v := get("APP_ENV"); v != "" {
		low := strings.ToLower(v)
		switch low {
		case "local", "production", "development", "test":
			cfg.AppEnv = low
		default:
			return Config{}, fmt.Errorf("invalid APP_ENV %q: must be local or production", v)
		}
	}

	if v := get("APP_DEBUG"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return Config{}, fmt.Errorf("invalid APP_DEBUG %q: must be true or false", v)
		}
		cfg.AppDebug = b
	}

	portRaw := get("PORT")
	if portRaw == "" {
		portRaw = get("APP_INTERNAL_PORT")
	}
	if portRaw != "" {
		p, err := strconv.Atoi(portRaw)
		if err != nil || p < 1 || p > 65535 {
			return Config{}, fmt.Errorf("invalid PORT %q: must be an integer between 1 and 65535", portRaw)
		}
		cfg.Port = p
	}

	if v := get("LOG_LEVEL"); v != "" {
		lvl, err := parseLogLevel(v)
		if err != nil {
			return Config{}, err
		}
		cfg.LogLevel = lvl
	}
	if cfg.AppDebug {
		cfg.LogLevel = slog.LevelDebug
	}

	if v := get("SESSION_IDLE_TTL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			return Config{}, fmt.Errorf("invalid SESSION_IDLE_TTL %q: must be a positive Go duration (e.g. 72h)", v)
		}
		cfg.SessionIdleTTL = d
	}

	if v := get("COMPILE_TIMEOUT"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 || d > 8*time.Second {
			return Config{}, fmt.Errorf("invalid COMPILE_TIMEOUT %q: must be > 0s and <= 8s (e.g. 5s)", v)
		}
		cfg.CompileTimeout = d
	}

	cfg.LLMProvider = strings.ToLower(get("LLM_PROVIDER"))
	cfg.LLMBaseURL = get("LLM_BASE_URL")
	cfg.LLMModel = get("LLM_MODEL")
	cfg.LLMAPIKey = get("LLM_API_KEY")

	if cfg.LLMProvider != "" {
		switch cfg.LLMProvider {
		case "openai":
			if cfg.LLMBaseURL == "" {
				cfg.LLMBaseURL = "https://api.openai.com/v1"
			}
		case "anthropic":
			if cfg.LLMBaseURL == "" {
				cfg.LLMBaseURL = "https://api.anthropic.com/v1"
			}
		case "gemini":
			if cfg.LLMBaseURL == "" {
				cfg.LLMBaseURL = "https://generativelanguage.googleapis.com/v1beta"
			}
		default:
			return Config{}, fmt.Errorf("invalid LLM_PROVIDER %q: must be empty or one of openai, anthropic, gemini", cfg.LLMProvider)
		}

		if cfg.LLMModel == "" {
			return Config{}, fmt.Errorf("LLM_MODEL is required when LLM_PROVIDER=%q", cfg.LLMProvider)
		}
		if cfg.LLMAPIKey == "" {
			return Config{}, fmt.Errorf("LLM_API_KEY is required when LLM_PROVIDER=%q", cfg.LLMProvider)
		}
	}

	if cfg.LLMBaseURL != "" {
		u, err := url.Parse(cfg.LLMBaseURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return Config{}, fmt.Errorf("invalid LLM_BASE_URL %q: must be a valid http or https URL", cfg.LLMBaseURL)
		}
	}

	return cfg, nil
}

// LLMEnabled reports whether optional Stage B LLM compilation is active.
func (c Config) LLMEnabled() bool {
	return c.LLMProvider != "" && c.LLMAPIKey != "" && c.LLMModel != ""
}

func parseLogLevel(raw string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "debug":
		return slog.LevelDebug, nil
	case "info":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return slog.LevelInfo, fmt.Errorf("invalid LOG_LEVEL %q: must be one of debug, info, warn, error", raw)
	}
}
