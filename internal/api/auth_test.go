package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestAuthLifecycle(t *testing.T) {
	app := newTestApp(t)

	wrongPassword := map[string]string{"email": userAdminNorthwind, "password": "definitely-wrong"}
	resp := app.request(http.MethodPost, "/api/v1/auth/login", "", wrongPassword)
	requireAPIError(t, resp, http.StatusUnauthorized, "invalid_credentials")

	unknownEmail := map[string]string{"email": "nobody@northwind.test", "password": "whatever-password"}
	resp = app.request(http.MethodPost, "/api/v1/auth/login", "", unknownEmail)
	requireAPIError(t, resp, http.StatusUnauthorized, "invalid_credentials")

	resp = app.request(http.MethodPost, "/api/v1/auth/login", "", map[string]string{
		"email":    userAdminNorthwind,
		"password": testSeedPassword,
	})
	requireStatus(t, resp, http.StatusOK)
	if strings.Contains(string(resp.Body), "password") {
		t.Fatalf("login response leaks a password field: %s", resp.Body)
	}
	var login loginDTO
	resp.decode(t, &login)
	if login.Token == "" || login.TokenType != "Bearer" {
		t.Fatalf("unexpected token fields: %+v", login)
	}
	if !login.ExpiresAt.After(time.Now().Add(50 * time.Minute)) {
		t.Fatalf("expires_at = %v, expected roughly one hour from now", login.ExpiresAt)
	}
	if login.User.Email != userAdminNorthwind || login.User.Role != "admin" ||
		login.User.Organization.Name != "Northwind Traders" || login.User.Organization.Slug != "northwind-traders" {
		t.Fatalf("unexpected login user: %+v", login.User)
	}

	resp = app.request(http.MethodGet, "/api/v1/auth/me", login.Token, nil)
	requireStatus(t, resp, http.StatusOK)
	var me userDTO
	resp.decode(t, &me)
	if me.ID != login.User.ID || me.Email != login.User.Email || me.Role != "admin" ||
		me.Organization.ID != login.User.Organization.ID {
		t.Fatalf("me = %+v, want %+v", me, login.User)
	}

	resp = app.request(http.MethodGet, "/api/v1/auth/me", "", nil)
	requireAPIError(t, resp, http.StatusUnauthorized, "unauthorized")
	resp = app.request(http.MethodGet, "/api/v1/auth/me", "not-a-real-token", nil)
	requireAPIError(t, resp, http.StatusUnauthorized, "invalid_token")
	resp = app.request(http.MethodPost, "/api/v1/auth/logout", "", nil)
	requireAPIError(t, resp, http.StatusUnauthorized, "unauthorized")

	// Logout revokes the session, so the same token cannot be used again.
	viewerToken := app.token(userViewerNorthwind)
	resp = app.request(http.MethodPost, "/api/v1/auth/logout", viewerToken, nil)
	requireStatus(t, resp, http.StatusNoContent)
	if len(resp.Body) != 0 {
		t.Fatalf("logout returned a body: %s", resp.Body)
	}
	resp = app.request(http.MethodGet, "/api/v1/auth/me", viewerToken, nil)
	requireAPIError(t, resp, http.StatusUnauthorized, "invalid_token")
	resp = app.request(http.MethodPost, "/api/v1/auth/logout", viewerToken, nil)
	requireAPIError(t, resp, http.StatusUnauthorized, "invalid_token")

	// Expired sessions are rejected even though the row still exists.
	if _, err := app.pool.Exec(context.Background(),
		`UPDATE sessions SET expires_at = now() - interval '1 minute'`); err != nil {
		t.Fatalf("expire sessions: %v", err)
	}
	resp = app.request(http.MethodGet, "/api/v1/auth/me", login.Token, nil)
	requireAPIError(t, resp, http.StatusUnauthorized, "invalid_token")
}

func TestLoginRateLimiting(t *testing.T) {
	app := newTestApp(t)

	wrong := map[string]string{"email": userViewerAcme, "password": "definitely-wrong"}
	for attempt := 1; attempt <= 5; attempt++ {
		resp := app.request(http.MethodPost, "/api/v1/auth/login", "", wrong)
		requireAPIError(t, resp, http.StatusUnauthorized, "invalid_credentials")
	}

	resp := app.request(http.MethodPost, "/api/v1/auth/login", "", wrong)
	errorBody := requireAPIError(t, resp, http.StatusTooManyRequests, "too_many_attempts")

	retryAfter := resp.Header.Get("Retry-After")
	seconds, err := strconv.Atoi(retryAfter)
	if err != nil || seconds < 1 {
		t.Fatalf("Retry-After = %q, want a positive integer number of seconds", retryAfter)
	}
	var details struct {
		RetryAfterSeconds int `json:"retry_after_seconds"`
	}
	if err := json.Unmarshal(errorBody.Details, &details); err != nil {
		t.Fatalf("decode rate limit details: %v (%s)", err, errorBody.Details)
	}
	if details.RetryAfterSeconds < 1 {
		t.Fatalf("retry_after_seconds = %d, want >= 1", details.RetryAfterSeconds)
	}

	// The block is per IP + account, and applies even to the right password.
	resp = app.request(http.MethodPost, "/api/v1/auth/login", "", map[string]string{
		"email":    userViewerAcme,
		"password": testSeedPassword,
	})
	requireAPIError(t, resp, http.StatusTooManyRequests, "too_many_attempts")

	// A different account from the same client is unaffected.
	resp = app.request(http.MethodPost, "/api/v1/auth/login", "", map[string]string{
		"email":    userAdminAcme,
		"password": testSeedPassword,
	})
	requireStatus(t, resp, http.StatusOK)
}

func TestRequestValidationAndRouting(t *testing.T) {
	app := newTestApp(t)

	resp := app.request(http.MethodGet, "/healthz", "", nil)
	requireStatus(t, resp, http.StatusOK)
	var health map[string]string
	resp.decode(t, &health)
	if health["status"] != "ok" {
		t.Fatalf("health = %v", health)
	}

	resp = app.request(http.MethodGet, "/api/v1/orders", "", nil)
	requireAPIError(t, resp, http.StatusUnauthorized, "unauthorized")

	adminToken := app.token(userAdminNorthwind)
	resp = app.request(http.MethodGet, "/api/v1/does-not-exist", adminToken, nil)
	requireAPIError(t, resp, http.StatusNotFound, "route_not_found")

	resp = app.request(http.MethodPut, "/api/v1/orders", adminToken, nil)
	requireAPIError(t, resp, http.StatusMethodNotAllowed, "method_not_allowed")

	invalidJSON := []string{
		`{"email":`,
		`{"email":"admin@northwind.test","password":"x","unknown":"field"}`,
		`{"email":"admin@northwind.test","password":"x"}{"email":"other@northwind.test","password":"y"}`,
	}
	for _, body := range invalidJSON {
		resp = app.request(http.MethodPost, "/api/v1/auth/login", "", body)
		requireAPIError(t, resp, http.StatusBadRequest, "invalid_json")
	}

	resp = app.request(http.MethodPost, "/api/v1/auth/login", "", map[string]string{})
	errorBody := requireAPIError(t, resp, http.StatusBadRequest, "validation_error")
	var details map[string]string
	if err := json.Unmarshal(errorBody.Details, &details); err != nil {
		t.Fatalf("decode validation details: %v", err)
	}
	if details["email"] == "" || details["password"] == "" {
		t.Fatalf("validation details = %v, want email and password messages", details)
	}

	oversized := `{"name":"` + strings.Repeat("a", 1<<20) + `","email":"large@example.test"}`
	resp = app.request(http.MethodPost, "/api/v1/customers", adminToken, oversized)
	requireAPIError(t, resp, http.StatusRequestEntityTooLarge, "payload_too_large")
}
