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

	// DBConnection is "postgres", or empty to keep nights in memory only.
	DBConnection string
	DBHost       string
	DBPort       int
	DBName       string
	DBUser       string
	DBPassword   string
	DBSSLMode    string

	LLMProvider string
	LLMBaseURL  string
	LLMModel    string
	LLMAPIKey   string
}

// LogValue implements slog.LogValuer so DBPassword and LLMAPIKey are never written to logs.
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
		slog.String("db_connection", c.DBConnection),
		slog.String("db_host", c.DBHost),
		slog.Bool("db_password_set", c.DBPassword != ""),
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
		AppName:        "night_watch",
		AppEnv:         "production",
		AppDebug:       false,
		Port:           8080,
		LogLevel:       slog.LevelInfo,
		SessionIdleTTL: 72 * time.Hour,
		CompileTimeout: 6 * time.Second,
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

	if v := get("PORT"); v != "" {
		p, err := strconv.Atoi(v)
		if err != nil || p < 1 || p > 65535 {
			return Config{}, fmt.Errorf("invalid PORT %q: must be an integer between 1 and 65535", v)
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

	if err := loadDB(&cfg, get); err != nil {
		return Config{}, err
	}

	cfg.LLMProvider = strings.ToLower(get("LLM_PROVIDER"))
	cfg.LLMBaseURL = get("LLM_BASE_URL")
	cfg.LLMModel = get("LLM_MODEL")
	cfg.LLMAPIKey = get("LLM_API_KEY")

	if cfg.LLMProvider != "" {
		switch cfg.LLMProvider {
		case "anthropic":
			// anthropic-sdk-go/v2 appends /v1/messages itself, so default base URL has no /v1 suffix.
			if cfg.LLMBaseURL == "" {
				cfg.LLMBaseURL = "https://api.anthropic.com"
			}
		default:
			return Config{}, fmt.Errorf("invalid LLM_PROVIDER %q: must be empty or anthropic", cfg.LLMProvider)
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

func loadDB(cfg *Config, get func(string) string) error {
	cfg.DBConnection = strings.ToLower(get("DB_CONNECTION"))
	if cfg.DBConnection == "" {
		return nil
	}
	if cfg.DBConnection != "postgres" {
		return fmt.Errorf("invalid DB_CONNECTION %q: must be empty or postgres", cfg.DBConnection)
	}
	required := []struct {
		key string
		dst *string
	}{
		{"DB_HOST", &cfg.DBHost}, {"DB_NAME", &cfg.DBName}, {"DB_USER", &cfg.DBUser}, {"DB_PASSWORD", &cfg.DBPassword},
	}
	for _, r := range required {
		if *r.dst = get(r.key); *r.dst == "" {
			return fmt.Errorf("%s is required when DB_CONNECTION=postgres", r.key)
		}
	}
	cfg.DBPort = 5432
	if v := get("DB_PORT"); v != "" {
		p, err := strconv.Atoi(v)
		if err != nil || p < 1 || p > 65535 {
			return fmt.Errorf("invalid DB_PORT %q: must be an integer between 1 and 65535", v)
		}
		cfg.DBPort = p
	}
	cfg.DBSSLMode = "disable"
	if v := get("DB_SSLMODE"); v != "" {
		switch v {
		case "disable", "allow", "prefer", "require", "verify-ca", "verify-full":
			cfg.DBSSLMode = v
		default:
			return fmt.Errorf("invalid DB_SSLMODE %q", v)
		}
	}
	return nil
}

// DBEnabled reports whether processed events are saved in PostgreSQL.
func (c Config) DBEnabled() bool {
	return c.DBConnection == "postgres"
}

// LLMEnabled reports whether optional Stage B LLM compilation is active.
func (c Config) LLMEnabled() bool {
	return c.LLMProvider == "anthropic" && c.LLMAPIKey != "" && c.LLMModel != ""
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
