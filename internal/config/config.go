// Package config loads runtime settings from environment variables.
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config contains the settings required by the API process.
type Config struct {
	Port             string
	DatabaseURL      string
	SessionTTL       time.Duration
	LoginMaxAttempts int
	LoginWindow      time.Duration
}

// Load reads configuration from the environment and applies safe local defaults.
func Load() (Config, error) {
	cfg := Config{
		Port:        envOrDefault("PORT", "8080"),
		DatabaseURL: strings.TrimSpace(os.Getenv("DATABASE_URL")),
	}
	if cfg.DatabaseURL == "" {
		return Config{}, fmt.Errorf("DATABASE_URL is required")
	}

	port, err := strconv.Atoi(cfg.Port)
	if err != nil || port < 1 || port > 65535 {
		return Config{}, fmt.Errorf("PORT must be a number between 1 and 65535")
	}

	if cfg.SessionTTL, err = durationFromEnv("SESSION_TTL", 24*time.Hour); err != nil {
		return Config{}, err
	}
	if cfg.SessionTTL <= 0 {
		return Config{}, fmt.Errorf("SESSION_TTL must be positive")
	}

	attempts, err := strconv.Atoi(envOrDefault("LOGIN_MAX_ATTEMPTS", "5"))
	if err != nil || attempts < 1 {
		return Config{}, fmt.Errorf("LOGIN_MAX_ATTEMPTS must be a positive integer")
	}
	cfg.LoginMaxAttempts = attempts

	if cfg.LoginWindow, err = durationFromEnv("LOGIN_WINDOW", 15*time.Minute); err != nil {
		return Config{}, err
	}
	if cfg.LoginWindow <= 0 {
		return Config{}, fmt.Errorf("LOGIN_WINDOW must be positive")
	}

	return cfg, nil
}

func envOrDefault(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func durationFromEnv(key string, fallback time.Duration) (time.Duration, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("%s must be a duration such as 15m or 24h: %w", key, err)
	}
	return d, nil
}
