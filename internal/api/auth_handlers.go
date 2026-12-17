package api

import (
	"errors"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/swarn002/orders-api/internal/auth"
	"github.com/swarn002/orders-api/internal/domain"
	"github.com/swarn002/orders-api/internal/store"
	"golang.org/x/crypto/bcrypt"
)

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type organizationResponse struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}

type userResponse struct {
	ID           string               `json:"id"`
	Email        string               `json:"email"`
	FullName     string               `json:"full_name"`
	Role         domain.Role          `json:"role"`
	Organization organizationResponse `json:"organization"`
}

type loginResponse struct {
	Token     string       `json:"token"`
	TokenType string       `json:"token_type"`
	ExpiresAt time.Time    `json:"expires_at"`
	User      userResponse `json:"user"`
}

func toUserResponse(user store.User) userResponse {
	return userResponse{
		ID:       user.ID,
		Email:    user.Email,
		FullName: user.FullName,
		Role:     user.Role,
		Organization: organizationResponse{
			ID:   user.Organization.ID,
			Name: user.Organization.Name,
			Slug: user.Organization.Slug,
		},
	}
}

func (s *server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := decodeJSON(w, r, &req); err != nil {
		handleDecodeError(w, r, err)
		return
	}

	details := validationErrors{}
	email, err := normalizeEmail(req.Email)
	if err != nil {
		details.add("email", err.Error())
	}
	if req.Password == "" {
		details.add("password", "is required")
	}
	if len(details) > 0 {
		writeError(w, r, http.StatusBadRequest, "validation_error", "Request validation failed.", details)
		return
	}

	limiterKey := clientIP(r) + "|" + email
	if allowed, retryAfter := s.loginLimiter.Allow(limiterKey); !allowed {
		seconds := int(math.Ceil(retryAfter.Seconds()))
		if seconds < 1 {
			seconds = 1
		}
		w.Header().Set("Retry-After", strconv.Itoa(seconds))
		writeError(w, r, http.StatusTooManyRequests, "too_many_attempts",
			"Too many failed login attempts. Try again later.",
			map[string]int{"retry_after_seconds": seconds})
		return
	}

	user, err := s.store.GetUserByEmail(r.Context(), email)
	if errors.Is(err, store.ErrNotFound) {
		// Burn comparable CPU time so unknown emails are not obviously faster.
		_ = bcrypt.CompareHashAndPassword(s.dummyHash, []byte(req.Password))
		s.loginLimiter.RecordFailure(limiterKey)
		writeError(w, r, http.StatusUnauthorized, "invalid_credentials", "Invalid email or password.", nil)
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}

	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(req.Password)); err != nil {
		s.loginLimiter.RecordFailure(limiterKey)
		writeError(w, r, http.StatusUnauthorized, "invalid_credentials", "Invalid email or password.", nil)
		return
	}

	token, tokenHash, err := auth.NewSessionToken()
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	expiresAt := time.Now().UTC().Add(s.sessionTTL)
	if _, err := s.store.CreateSession(r.Context(), user.ID, tokenHash, expiresAt); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.loginLimiter.Reset(limiterKey)

	// Best-effort housekeeping; failure must not block a valid login.
	if err := s.store.DeleteExpiredSessions(r.Context()); err != nil {
		s.logger.Warn("failed to delete expired sessions", "error", err)
	}

	writeJSON(w, http.StatusOK, loginResponse{
		Token:     token,
		TokenType: "Bearer",
		ExpiresAt: expiresAt,
		User:      toUserResponse(user),
	})
}

func (s *server) handleMe(w http.ResponseWriter, r *http.Request) {
	principal, ok := principalFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "unauthorized", "A Bearer token is required.", nil)
		return
	}
	writeJSON(w, http.StatusOK, toUserResponse(principal.User))
}

func (s *server) handleLogout(w http.ResponseWriter, r *http.Request) {
	principal, ok := principalFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "unauthorized", "A Bearer token is required.", nil)
		return
	}
	if err := s.store.DeleteSession(r.Context(), principal.SessionID); err != nil {
		s.internalError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
