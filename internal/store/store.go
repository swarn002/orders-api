// Package store contains all PostgreSQL access. Every tenant-owned query takes an
// organisation ID supplied by the authenticated session, never by the request body.
package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	// ErrNotFound is returned when a row does not exist inside the caller's organisation.
	ErrNotFound = errors.New("not found")
	// ErrConflict is returned for uniqueness violations such as a duplicate customer email.
	ErrConflict = errors.New("conflict")
	// ErrInUse is returned when a row cannot be deleted because other rows still reference it.
	ErrInUse = errors.New("in use")
)

// Store wraps the PostgreSQL connection pool.
type Store struct {
	pool *pgxpool.Pool
}

// New creates a Store backed by pool.
func New(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

// Ping verifies database connectivity for the health endpoint.
func (s *Store) Ping(ctx context.Context) error {
	return s.pool.Ping(ctx)
}

func isPgErrorCode(err error, code string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == code
}

func isUniqueViolation(err error) bool {
	return isPgErrorCode(err, "23505")
}

func isForeignKeyViolation(err error) bool {
	return isPgErrorCode(err, "23503")
}

func isNoRows(err error) bool {
	return errors.Is(err, pgx.ErrNoRows)
}
