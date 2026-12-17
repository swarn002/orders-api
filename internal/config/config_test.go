package config

import (
	"testing"
	"time"
)

func TestLoadDefaults(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://localhost/orders")
	t.Setenv("PORT", "")
	t.Setenv("SESSION_TTL", "")
	t.Setenv("LOGIN_MAX_ATTEMPTS", "")
	t.Setenv("LOGIN_WINDOW", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Port != "8080" || cfg.SessionTTL != 24*time.Hour || cfg.LoginMaxAttempts != 5 || cfg.LoginWindow != 15*time.Minute {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
}

func TestLoadRejectsInvalidValues(t *testing.T) {
	cases := map[string]map[string]string{
		"missing database url": {"DATABASE_URL": ""},
		"invalid port":         {"DATABASE_URL": "postgres://localhost/orders", "PORT": "not-a-port"},
		"invalid session ttl":  {"DATABASE_URL": "postgres://localhost/orders", "SESSION_TTL": "forever"},
		"zero login attempts":  {"DATABASE_URL": "postgres://localhost/orders", "LOGIN_MAX_ATTEMPTS": "0"},
		"invalid login window": {"DATABASE_URL": "postgres://localhost/orders", "LOGIN_WINDOW": "soon"},
	}
	for name, env := range cases {
		t.Run(name, func(t *testing.T) {
			for key, value := range env {
				t.Setenv(key, value)
			}
			if _, err := Load(); err == nil {
				t.Fatal("Load() succeeded, want an error")
			}
		})
	}
}
