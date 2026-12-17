package seed_test

import (
	"context"
	"testing"
	"time"

	"github.com/swarn002/orders-api/internal/database"
	"github.com/swarn002/orders-api/internal/seed"
	"github.com/swarn002/orders-api/internal/testutil"
	"golang.org/x/crypto/bcrypt"
)

func TestSeedIsIdempotentAndConsistent(t *testing.T) {
	pool := testutil.NewPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := seed.Run(ctx, pool, "short"); err == nil {
		t.Fatal("seed.Run accepted a password shorter than 8 characters")
	}

	const password = "seed-test-password-123"
	for run := 1; run <= 2; run++ {
		if err := seed.Run(ctx, pool, password); err != nil {
			t.Fatalf("seed run %d: %v", run, err)
		}
	}

	// Re-running the embedded migrations must also be a no-op.
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatalf("second migration run: %v", err)
	}
	var migrationCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM schema_migrations`).Scan(&migrationCount); err != nil {
		t.Fatalf("count migrations: %v", err)
	}
	if migrationCount != 1 {
		t.Fatalf("schema_migrations count = %d, want 1", migrationCount)
	}

	var organizations, users, customers, orders, items, audits int
	if err := pool.QueryRow(ctx, `
		SELECT
			(SELECT count(*) FROM organizations),
			(SELECT count(*) FROM users),
			(SELECT count(*) FROM customers),
			(SELECT count(*) FROM orders),
			(SELECT count(*) FROM order_items),
			(SELECT count(*) FROM order_audit_logs)`,
	).Scan(&organizations, &users, &customers, &orders, &items, &audits); err != nil {
		t.Fatalf("count seeded rows: %v", err)
	}
	if organizations != 2 || users != 4 || customers != 6 || orders != 9 || items != 16 || audits != 22 {
		t.Fatalf("seeded counts = orgs:%d users:%d customers:%d orders:%d items:%d audits:%d, want 2/4/6/9/16/22",
			organizations, users, customers, orders, items, audits)
	}

	// Each organisation has exactly one admin and one viewer.
	rows, err := pool.Query(ctx, `
		SELECT o.slug, u.email, u.role
		FROM users u
		JOIN organizations o ON o.id = u.organization_id
		ORDER BY o.slug, u.role`)
	if err != nil {
		t.Fatalf("query seeded users: %v", err)
	}
	defer rows.Close()
	got := make(map[string]string)
	for rows.Next() {
		var slug, email, role string
		if err := rows.Scan(&slug, &email, &role); err != nil {
			t.Fatalf("scan seeded user: %v", err)
		}
		got[slug+"|"+role] = email
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate seeded users: %v", err)
	}
	want := map[string]string{
		"acme-supplies|admin":      "admin@acme.test",
		"acme-supplies|viewer":     "viewer@acme.test",
		"northwind-traders|admin":  "admin@northwind.test",
		"northwind-traders|viewer": "viewer@northwind.test",
	}
	if len(got) != len(want) {
		t.Fatalf("seeded role map = %v, want %v", got, want)
	}
	for key, wantEmail := range want {
		if got[key] != wantEmail {
			t.Errorf("%s = %q, want %q", key, got[key], wantEmail)
		}
	}

	// Stored totals must equal the sum of line items.
	var badTotals int
	if err := pool.QueryRow(ctx, `
		SELECT count(*)
		FROM orders o
		WHERE o.total_cents <> (
			SELECT COALESCE(sum(i.quantity * i.unit_price_cents), 0)
			FROM order_items i WHERE i.order_id = o.id
		)`).Scan(&badTotals); err != nil {
		t.Fatalf("check order totals: %v", err)
	}
	if badTotals != 0 {
		t.Fatalf("%d seeded orders have totals that do not match their items", badTotals)
	}

	// Every seeded order has an audit trail matching its status history.
	// pending=1 entry, confirmed=2, shipped=3, delivered=4, cancelled=2.
	var badAudits int
	if err := pool.QueryRow(ctx, `
		SELECT count(*)
		FROM orders o
		WHERE (
			SELECT count(*) FROM order_audit_logs a WHERE a.order_id = o.id
		) <> CASE o.status
			WHEN 'pending' THEN 1
			WHEN 'confirmed' THEN 2
			WHEN 'shipped' THEN 3
			WHEN 'delivered' THEN 4
			WHEN 'cancelled' THEN 2
		END`).Scan(&badAudits); err != nil {
		t.Fatalf("check seeded audit trails: %v", err)
	}
	if badAudits != 0 {
		t.Fatalf("%d seeded orders have an unexpected audit trail length", badAudits)
	}

	// All four accounts use the configured seed password.
	userRows, err := pool.Query(ctx, `SELECT email, password_hash FROM users ORDER BY email`)
	if err != nil {
		t.Fatalf("query password hashes: %v", err)
	}
	defer userRows.Close()
	for userRows.Next() {
		var email, hash string
		if err := userRows.Scan(&email, &hash); err != nil {
			t.Fatalf("scan password hash: %v", err)
		}
		if hash == password {
			t.Fatalf("user %s stores a plaintext password", email)
		}
		if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)); err != nil {
			t.Fatalf("user %s password hash does not match seed password: %v", email, err)
		}
	}
	if err := userRows.Err(); err != nil {
		t.Fatalf("iterate password hashes: %v", err)
	}
}
