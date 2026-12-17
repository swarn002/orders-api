package store

import (
	"context"
	"fmt"
	"time"

	"github.com/swarn002/orders-api/internal/domain"
)

// Organization is the tenant a user and all their data belong to.
type Organization struct {
	ID   string
	Name string
	Slug string
}

// User is an account row. PasswordHash must never be serialised to a client.
type User struct {
	ID             string
	OrganizationID string
	Organization   Organization
	Email          string
	FullName       string
	Role           domain.Role
	PasswordHash   string
}

// Principal is the authenticated caller resolved from a session token.
type Principal struct {
	SessionID string
	ExpiresAt time.Time
	User
}

// GetUserByEmail looks up a user for login. Email comparison is case-insensitive.
func (s *Store) GetUserByEmail(ctx context.Context, email string) (User, error) {
	var user User
	var role string
	err := s.pool.QueryRow(ctx, `
		SELECT u.id, u.organization_id, o.id, o.name, o.slug, u.email, u.full_name, u.role, u.password_hash
		FROM users u
		JOIN organizations o ON o.id = u.organization_id
		WHERE lower(u.email) = lower($1)`, email,
	).Scan(
		&user.ID, &user.OrganizationID, &user.Organization.ID, &user.Organization.Name,
		&user.Organization.Slug, &user.Email, &user.FullName, &role, &user.PasswordHash,
	)
	if isNoRows(err) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("get user by email: %w", err)
	}
	user.Role = domain.Role(role)
	return user, nil
}

// CreateSession stores the hash of a newly issued opaque session token.
func (s *Store) CreateSession(ctx context.Context, userID string, tokenHash []byte, expiresAt time.Time) (string, error) {
	var sessionID string
	err := s.pool.QueryRow(ctx, `
		INSERT INTO sessions (user_id, token_hash, expires_at)
		VALUES ($1, $2, $3)
		RETURNING id`, userID, tokenHash, expiresAt,
	).Scan(&sessionID)
	if err != nil {
		return "", fmt.Errorf("create session: %w", err)
	}
	return sessionID, nil
}

// GetPrincipalBySessionHash resolves a non-expired session and its user and organisation.
func (s *Store) GetPrincipalBySessionHash(ctx context.Context, tokenHash []byte) (Principal, error) {
	var principal Principal
	var role string
	err := s.pool.QueryRow(ctx, `
		SELECT s.id, s.expires_at,
		       u.id, u.organization_id, o.id, o.name, o.slug,
		       u.email, u.full_name, u.role
		FROM sessions s
		JOIN users u ON u.id = s.user_id
		JOIN organizations o ON o.id = u.organization_id
		WHERE s.token_hash = $1 AND s.expires_at > now()`, tokenHash,
	).Scan(
		&principal.SessionID, &principal.ExpiresAt,
		&principal.ID, &principal.OrganizationID,
		&principal.Organization.ID, &principal.Organization.Name, &principal.Organization.Slug,
		&principal.Email, &principal.FullName, &role,
	)
	if isNoRows(err) {
		return Principal{}, ErrNotFound
	}
	if err != nil {
		return Principal{}, fmt.Errorf("get principal by session: %w", err)
	}
	principal.Role = domain.Role(role)
	return principal, nil
}

// DeleteSession revokes one session. It is a no-op if the session is already gone.
func (s *Store) DeleteSession(ctx context.Context, sessionID string) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE id = $1`, sessionID); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

// DeleteExpiredSessions opportunistically removes sessions past their expiry.
func (s *Store) DeleteExpiredSessions(ctx context.Context) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE expires_at <= now()`); err != nil {
		return fmt.Errorf("delete expired sessions: %w", err)
	}
	return nil
}
