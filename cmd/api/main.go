// Command api starts the multi-organisation orders HTTP API.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/swarn002/orders-api/internal/api"
	"github.com/swarn002/orders-api/internal/auth"
	"github.com/swarn002/orders-api/internal/config"
	"github.com/swarn002/orders-api/internal/database"
	"github.com/swarn002/orders-api/internal/store"
)

func main() {
	if err := run(); err != nil {
		slog.Error("api stopped with an error", "error", err)
		os.Exit(1)
	}
}

func run() error {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := database.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	if err := database.Migrate(ctx, pool); err != nil {
		return err
	}
	logger.Info("database migrations applied")

	st := store.New(pool)
	handler := api.New(st, api.Options{
		SessionTTL:   cfg.SessionTTL,
		LoginLimiter: auth.NewLoginLimiter(cfg.LoginMaxAttempts, cfg.LoginWindow),
		Logger:       logger,
	})

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	serveErr := make(chan error, 1)
	go func() {
		logger.Info("API listening",
			"addr", srv.Addr,
			"session_ttl", cfg.SessionTTL.String(),
			"login_max_attempts", cfg.LoginMaxAttempts,
			"login_window", cfg.LoginWindow.String(),
		)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
			return
		}
		serveErr <- nil
	}()

	select {
	case err := <-serveErr:
		if err != nil {
			return fmt.Errorf("http server: %w", err)
		}
		return nil
	case <-ctx.Done():
		logger.Info("shutdown signal received")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("shutdown http server: %w", err)
		}
		if err := <-serveErr; err != nil {
			return fmt.Errorf("http server: %w", err)
		}
		logger.Info("API stopped")
		return nil
	}
}
