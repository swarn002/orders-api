// Package seed inserts a deterministic demo data set. It is safe to run repeatedly:
// reference data is refreshed and existing orders are left untouched.
package seed

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/swarn002/orders-api/internal/domain"
	"golang.org/x/crypto/bcrypt"
)

type organizationSeed struct {
	ID   string
	Name string
	Slug string
}

type userSeed struct {
	ID             string
	OrganizationID string
	Email          string
	FullName       string
	Role           domain.Role
}

type customerSeed struct {
	ID             string
	OrganizationID string
	Name           string
	Email          string
}

type itemSeed struct {
	Product        string
	Quantity       int
	UnitPriceCents int64
}

type orderSeed struct {
	ID             string
	OrganizationID string
	CustomerID     string
	Status         domain.Status
	Items          []itemSeed
}

var organizations = []organizationSeed{
	{ID: "11111111-1111-4111-8111-111111111111", Name: "Northwind Traders", Slug: "northwind-traders"},
	{ID: "22222222-2222-4222-8222-222222222222", Name: "Acme Supplies", Slug: "acme-supplies"},
}

var users = []userSeed{
	{ID: "aaaaaaaa-0000-4000-8000-000000000001", OrganizationID: organizations[0].ID, Email: "admin@northwind.test", FullName: "Priya Nair", Role: domain.RoleAdmin},
	{ID: "aaaaaaaa-0000-4000-8000-000000000002", OrganizationID: organizations[0].ID, Email: "viewer@northwind.test", FullName: "Dev Malhotra", Role: domain.RoleViewer},
	{ID: "bbbbbbbb-0000-4000-8000-000000000001", OrganizationID: organizations[1].ID, Email: "admin@acme.test", FullName: "Sofia Alvarez", Role: domain.RoleAdmin},
	{ID: "bbbbbbbb-0000-4000-8000-000000000002", OrganizationID: organizations[1].ID, Email: "viewer@acme.test", FullName: "Liam Chen", Role: domain.RoleViewer},
}

var customers = []customerSeed{
	{ID: "a1000000-0000-4000-8000-000000000001", OrganizationID: organizations[0].ID, Name: "Bluebird Cafe", Email: "orders@bluebirdcafe.test"},
	{ID: "a1000000-0000-4000-8000-000000000002", OrganizationID: organizations[0].ID, Name: "Harbour Books", Email: "buying@harbourbooks.test"},
	{ID: "a1000000-0000-4000-8000-000000000003", OrganizationID: organizations[0].ID, Name: "Juniper Design Studio", Email: "hello@juniperdesign.test"},
	{ID: "b1000000-0000-4000-8000-000000000001", OrganizationID: organizations[1].ID, Name: "Summit Outdoor Co", Email: "purchasing@summitoutdoor.test"},
	{ID: "b1000000-0000-4000-8000-000000000002", OrganizationID: organizations[1].ID, Name: "Copper Kettle Foods", Email: "orders@copperkettle.test"},
	{ID: "b1000000-0000-4000-8000-000000000003", OrganizationID: organizations[1].ID, Name: "Nova Print Works", Email: "supplies@novaprint.test"},
}

var orders = []orderSeed{
	{
		ID: "a2000000-0000-4000-8000-000000000001", OrganizationID: organizations[0].ID,
		CustomerID: customers[0].ID, Status: domain.StatusPending,
		Items: []itemSeed{
			{Product: "Ceramic Pour-Over Set", Quantity: 2, UnitPriceCents: 4500},
			{Product: "Single-Origin Coffee 1kg", Quantity: 1, UnitPriceCents: 2899},
		},
	},
	{
		ID: "a2000000-0000-4000-8000-000000000002", OrganizationID: organizations[0].ID,
		CustomerID: customers[1].ID, Status: domain.StatusConfirmed,
		Items: []itemSeed{
			{Product: "Hardcover Notebook A5", Quantity: 10, UnitPriceCents: 1250},
			{Product: "Brass Page Marker", Quantity: 4, UnitPriceCents: 650},
		},
	},
	{
		ID: "a2000000-0000-4000-8000-000000000003", OrganizationID: organizations[0].ID,
		CustomerID: customers[2].ID, Status: domain.StatusShipped,
		Items: []itemSeed{
			{Product: "Desk Lamp (Matte Black)", Quantity: 3, UnitPriceCents: 7900},
			{Product: "LED Bulb E27", Quantity: 3, UnitPriceCents: 900},
		},
	},
	{
		ID: "a2000000-0000-4000-8000-000000000004", OrganizationID: organizations[0].ID,
		CustomerID: customers[0].ID, Status: domain.StatusDelivered,
		Items: []itemSeed{
			{Product: "Espresso Blend 500g", Quantity: 6, UnitPriceCents: 1750},
			{Product: "Tamper 58mm", Quantity: 1, UnitPriceCents: 3499},
		},
	},
	{
		ID: "a2000000-0000-4000-8000-000000000005", OrganizationID: organizations[0].ID,
		CustomerID: customers[1].ID, Status: domain.StatusCancelled,
		Items: []itemSeed{
			{Product: "Reading Light Clip", Quantity: 2, UnitPriceCents: 2200},
		},
	},
	{
		ID: "b2000000-0000-4000-8000-000000000001", OrganizationID: organizations[1].ID,
		CustomerID: customers[3].ID, Status: domain.StatusPending,
		Items: []itemSeed{
			{Product: "Trail Socks (3-pack)", Quantity: 5, UnitPriceCents: 2100},
			{Product: "Dry Bag 20L", Quantity: 2, UnitPriceCents: 3200},
		},
	},
	{
		ID: "b2000000-0000-4000-8000-000000000002", OrganizationID: organizations[1].ID,
		CustomerID: customers[4].ID, Status: domain.StatusConfirmed,
		Items: []itemSeed{
			{Product: "Kraft Stand-Up Pouch 1kg", Quantity: 12, UnitPriceCents: 180},
			{Product: "Heat Sealer", Quantity: 1, UnitPriceCents: 18900},
		},
	},
	{
		ID: "b2000000-0000-4000-8000-000000000003", OrganizationID: organizations[1].ID,
		CustomerID: customers[5].ID, Status: domain.StatusShipped,
		Items: []itemSeed{
			{Product: "Recycled Cardstock 250gsm", Quantity: 4, UnitPriceCents: 1450},
			{Product: "Ink Cartridge Cyan", Quantity: 2, UnitPriceCents: 4200},
		},
	},
	{
		ID: "b2000000-0000-4000-8000-000000000004", OrganizationID: organizations[1].ID,
		CustomerID: customers[3].ID, Status: domain.StatusDelivered,
		Items: []itemSeed{
			{Product: "Insulated Bottle 750ml", Quantity: 3, UnitPriceCents: 2800},
		},
	},
}

// Run seeds two organisations, four demo users (admin and viewer in each), six
// customers and nine orders in various workflow states. All demo users share password.
func Run(ctx context.Context, pool *pgxpool.Pool, password string) error {
	if len(password) < 8 {
		return fmt.Errorf("seed password must be at least 8 characters")
	}
	if len(password) > 72 {
		return fmt.Errorf("seed password must be at most 72 bytes (bcrypt limit)")
	}
	passwordHash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("hash seed password: %w", err)
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin seed transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	for _, org := range organizations {
		if _, err := tx.Exec(ctx, `
			INSERT INTO organizations (id, name, slug)
			VALUES ($1, $2, $3)
			ON CONFLICT (id) DO UPDATE
			SET name = EXCLUDED.name, slug = EXCLUDED.slug`, org.ID, org.Name, org.Slug); err != nil {
			return fmt.Errorf("seed organization %s: %w", org.Slug, err)
		}
	}

	for _, user := range users {
		if _, err := tx.Exec(ctx, `
			INSERT INTO users (id, organization_id, email, password_hash, full_name, role)
			VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (id) DO UPDATE
			SET organization_id = EXCLUDED.organization_id,
			    email = EXCLUDED.email,
			    password_hash = EXCLUDED.password_hash,
			    full_name = EXCLUDED.full_name,
			    role = EXCLUDED.role,
			    updated_at = now()`,
			user.ID, user.OrganizationID, user.Email, string(passwordHash), user.FullName, string(user.Role),
		); err != nil {
			return fmt.Errorf("seed user %s: %w", user.Email, err)
		}
	}

	for _, customer := range customers {
		if _, err := tx.Exec(ctx, `
			INSERT INTO customers (id, organization_id, name, email)
			VALUES ($1, $2, $3, $4)
			ON CONFLICT (id) DO UPDATE
			SET organization_id = EXCLUDED.organization_id,
			    name = EXCLUDED.name,
			    email = EXCLUDED.email,
			    updated_at = now()`,
			customer.ID, customer.OrganizationID, customer.Name, customer.Email,
		); err != nil {
			return fmt.Errorf("seed customer %s: %w", customer.Email, err)
		}
	}

	for _, order := range orders {
		if err := seedOrder(ctx, tx, order); err != nil {
			return err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit seed transaction: %w", err)
	}
	return nil
}

func seedOrder(ctx context.Context, tx pgx.Tx, order orderSeed) error {
	var totalCents int64
	for _, item := range order.Items {
		totalCents += int64(item.Quantity) * item.UnitPriceCents
	}

	// Existing orders (and any later API-driven history) are deliberately preserved.
	var insertedID string
	err := tx.QueryRow(ctx, `
		INSERT INTO orders (id, organization_id, customer_id, status, total_cents)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (id) DO NOTHING
		RETURNING id`,
		order.ID, order.OrganizationID, order.CustomerID, string(order.Status), totalCents,
	).Scan(&insertedID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("seed order %s: %w", order.ID, err)
	}

	for position, item := range order.Items {
		if _, err := tx.Exec(ctx, `
			INSERT INTO order_items (order_id, position, product, quantity, unit_price_cents)
			VALUES ($1, $2, $3, $4, $5)`,
			order.ID, position, item.Product, item.Quantity, item.UnitPriceCents,
		); err != nil {
			return fmt.Errorf("seed items for order %s: %w", order.ID, err)
		}
	}

	// Give seeded orders a realistic status history so the audit endpoint is useful.
	actorID := users[0].ID
	if order.OrganizationID == organizations[1].ID {
		actorID = users[2].ID
	}
	path, err := statusPath(order.Status)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO order_audit_logs
			(organization_id, order_id, actor_user_id, action, from_status, to_status)
		VALUES ($1, $2, $3, 'order_created', NULL, $4)`,
		order.OrganizationID, order.ID, actorID, string(path[0]),
	); err != nil {
		return fmt.Errorf("seed creation audit for order %s: %w", order.ID, err)
	}
	for i := 1; i < len(path); i++ {
		if _, err := tx.Exec(ctx, `
			INSERT INTO order_audit_logs
				(organization_id, order_id, actor_user_id, action, from_status, to_status)
			VALUES ($1, $2, $3, 'status_changed', $4, $5)`,
			order.OrganizationID, order.ID, actorID, string(path[i-1]), string(path[i]),
		); err != nil {
			return fmt.Errorf("seed transition audit for order %s: %w", order.ID, err)
		}
	}
	return nil
}

func statusPath(status domain.Status) ([]domain.Status, error) {
	switch status {
	case domain.StatusPending:
		return []domain.Status{domain.StatusPending}, nil
	case domain.StatusConfirmed:
		return []domain.Status{domain.StatusPending, domain.StatusConfirmed}, nil
	case domain.StatusShipped:
		return []domain.Status{domain.StatusPending, domain.StatusConfirmed, domain.StatusShipped}, nil
	case domain.StatusDelivered:
		return []domain.Status{domain.StatusPending, domain.StatusConfirmed, domain.StatusShipped, domain.StatusDelivered}, nil
	case domain.StatusCancelled:
		return []domain.Status{domain.StatusPending, domain.StatusCancelled}, nil
	default:
		return nil, fmt.Errorf("unsupported seed status %q", strings.TrimSpace(string(status)))
	}
}
