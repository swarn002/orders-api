// Package api wires HTTP routes, authentication middleware and handlers.
package api

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/swarn002/orders-api/internal/auth"
	"github.com/swarn002/orders-api/internal/store"
	"golang.org/x/crypto/bcrypt"
)

// Options configures optional server behaviour.
type Options struct {
	SessionTTL   time.Duration
	LoginLimiter *auth.LoginLimiter
	Logger       *slog.Logger
}

type server struct {
	store        *store.Store
	sessionTTL   time.Duration
	loginLimiter *auth.LoginLimiter
	logger       *slog.Logger
	dummyHash    []byte
}

// New builds the API HTTP handler around a store.
func New(st *store.Store, opts Options) http.Handler {
	if opts.SessionTTL <= 0 {
		opts.SessionTTL = 24 * time.Hour
	}
	if opts.LoginLimiter == nil {
		opts.LoginLimiter = auth.NewLoginLimiter(5, 15*time.Minute)
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}

	// Compared against when an email does not exist so that unknown and known emails
	// take roughly the same time during login.
	dummyHash, err := bcrypt.GenerateFromPassword([]byte("timing-equalisation-placeholder"), bcrypt.DefaultCost)
	if err != nil {
		panic("generate dummy password hash: " + err.Error())
	}

	s := &server{
		store:        st,
		sessionTTL:   opts.SessionTTL,
		loginLimiter: opts.LoginLimiter,
		logger:       opts.Logger,
		dummyHash:    dummyHash,
	}
	return s.routes()
}

func (s *server) routes() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(s.requestLogger)
	r.Use(s.recoverer)
	r.Use(s.secureHeaders)

	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, r, http.StatusNotFound, "route_not_found", "Route not found.", nil)
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed for this route.", nil)
	})

	r.Get("/healthz", s.handleHealth)

	r.Route("/api/v1", func(r chi.Router) {
		r.Post("/auth/login", s.handleLogin)

		r.Group(func(r chi.Router) {
			r.Use(s.authenticate)

			r.Get("/auth/me", s.handleMe)
			r.Post("/auth/logout", s.handleLogout)

			// Read endpoints are available to both admin and viewer roles.
			r.Get("/customers", s.handleListCustomers)
			r.Get("/customers/{customerID}", s.handleGetCustomer)
			r.Get("/orders", s.handleListOrders)
			r.Get("/orders/{orderID}", s.handleGetOrder)
			r.Get("/orders/{orderID}/audit-logs", s.handleListOrderAuditLogs)

			// Every mutation is restricted to admins.
			r.Group(func(r chi.Router) {
				r.Use(s.requireAdmin)

				r.Post("/customers", s.handleCreateCustomer)
				r.Patch("/customers/{customerID}", s.handleUpdateCustomer)
				r.Delete("/customers/{customerID}", s.handleDeleteCustomer)

				r.Post("/orders", s.handleCreateOrder)
				r.Patch("/orders/{orderID}/status", s.handleTransitionOrder)
			})
		})
	})

	return r
}

func (s *server) handleHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.store.Ping(ctx); err != nil {
		s.logger.Warn("health check failed", "error", err)
		writeError(w, r, http.StatusServiceUnavailable, "unavailable", "Database is unavailable.", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
