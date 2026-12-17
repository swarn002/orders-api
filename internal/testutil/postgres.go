// Package testutil provides isolated PostgreSQL databases for integration tests.
package testutil

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/swarn002/orders-api/internal/database"
)

// defaultTestDatabaseURL works with a local PostgreSQL started with Homebrew or
// similar trust authentication. CI and Docker users override it via TEST_DATABASE_URL.
const defaultTestDatabaseURL = "postgres://localhost:5432/postgres?sslmode=disable"

// NewPostgres creates a uniquely named database, applies all migrations and returns a
// pool connected to it. The database is dropped automatically when the test finishes.
//
// TEST_DATABASE_URL must point to a database the test user can connect to in order to
// issue CREATE DATABASE; the referenced database itself is not modified.
func NewPostgres(t *testing.T) *pgxpool.Pool {
	t.Helper()

	baseURL := os.Getenv("TEST_DATABASE_URL")
	if baseURL == "" {
		baseURL = defaultTestDatabaseURL
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	adminPool, err := pgxpool.New(ctx, baseURL)
	if err != nil {
		t.Fatalf("create admin pool for TEST_DATABASE_URL: %v", err)
	}
	if err := adminPool.Ping(ctx); err != nil {
		adminPool.Close()
		t.Fatalf("connect to TEST_DATABASE_URL (%s): %v", baseURL, err)
	}

	databaseName := "orders_test_" + randomHex(t, 8)
	createSQL := "CREATE DATABASE " + pgx.Identifier{databaseName}.Sanitize()
	if _, err := adminPool.Exec(ctx, createSQL); err != nil {
		adminPool.Close()
		t.Fatalf("create test database: %v", err)
	}

	parsedURL, err := url.Parse(baseURL)
	if err != nil {
		adminPool.Close()
		t.Fatalf("parse TEST_DATABASE_URL: %v", err)
	}
	parsedURL.Path = "/" + databaseName

	pool, err := database.Open(ctx, parsedURL.String())
	if err != nil {
		dropDatabase(t, adminPool, databaseName)
		adminPool.Close()
		t.Fatalf("open test database: %v", err)
	}
	if err := database.Migrate(ctx, pool); err != nil {
		pool.Close()
		dropDatabase(t, adminPool, databaseName)
		adminPool.Close()
		t.Fatalf("migrate test database: %v", err)
	}

	t.Cleanup(func() {
		// Close the application pool first so DROP DATABASE ... WITH (FORCE) is clean.
		pool.Close()
		dropDatabase(t, adminPool, databaseName)
		adminPool.Close()
	})
	return pool
}

func dropDatabase(t *testing.T, adminPool *pgxpool.Pool, databaseName string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	dropSQL := "DROP DATABASE IF EXISTS " + pgx.Identifier{databaseName}.Sanitize() + " WITH (FORCE)"
	if _, err := adminPool.Exec(ctx, dropSQL); err != nil {
		t.Logf("warning: could not drop test database %s: %v", databaseName, err)
	}
}

func randomHex(t *testing.T, bytes int) string {
	t.Helper()
	buf := make([]byte, bytes)
	if _, err := rand.Read(buf); err != nil {
		t.Fatalf("generate test database suffix: %v", err)
	}
	return hex.EncodeToString(buf)
}
