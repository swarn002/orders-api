package store

import (
	"context"
	"fmt"
	"time"
)

// Customer is a customer belonging to one organisation.
type Customer struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Email     string    `json:"email"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ListCustomers returns one page of customers in the organisation plus the total count.
func (s *Store) ListCustomers(ctx context.Context, organizationID string, limit, offset int) ([]Customer, int64, error) {
	var total int64
	if err := s.pool.QueryRow(ctx,
		`SELECT count(*) FROM customers WHERE organization_id = $1`, organizationID,
	).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count customers: %w", err)
	}

	rows, err := s.pool.Query(ctx, `
		SELECT id, name, email, created_at, updated_at
		FROM customers
		WHERE organization_id = $1
		ORDER BY created_at DESC, id DESC
		LIMIT $2 OFFSET $3`, organizationID, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("list customers: %w", err)
	}
	defer rows.Close()

	customers := make([]Customer, 0)
	for rows.Next() {
		var customer Customer
		if err := rows.Scan(&customer.ID, &customer.Name, &customer.Email, &customer.CreatedAt, &customer.UpdatedAt); err != nil {
			return nil, 0, fmt.Errorf("scan customer: %w", err)
		}
		customers = append(customers, customer)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate customers: %w", err)
	}
	return customers, total, nil
}

// GetCustomer returns one customer scoped to organizationID.
func (s *Store) GetCustomer(ctx context.Context, organizationID, customerID string) (Customer, error) {
	var customer Customer
	err := s.pool.QueryRow(ctx, `
		SELECT id, name, email, created_at, updated_at
		FROM customers
		WHERE id = $1 AND organization_id = $2`, customerID, organizationID,
	).Scan(&customer.ID, &customer.Name, &customer.Email, &customer.CreatedAt, &customer.UpdatedAt)
	if isNoRows(err) {
		return Customer{}, ErrNotFound
	}
	if err != nil {
		return Customer{}, fmt.Errorf("get customer: %w", err)
	}
	return customer, nil
}

// CreateCustomer inserts a customer into organizationID.
func (s *Store) CreateCustomer(ctx context.Context, organizationID, name, email string) (Customer, error) {
	var customer Customer
	err := s.pool.QueryRow(ctx, `
		INSERT INTO customers (organization_id, name, email)
		VALUES ($1, $2, $3)
		RETURNING id, name, email, created_at, updated_at`, organizationID, name, email,
	).Scan(&customer.ID, &customer.Name, &customer.Email, &customer.CreatedAt, &customer.UpdatedAt)
	if isUniqueViolation(err) {
		return Customer{}, ErrConflict
	}
	if err != nil {
		return Customer{}, fmt.Errorf("create customer: %w", err)
	}
	return customer, nil
}

// UpdateCustomer applies a partial update to a customer scoped to organizationID.
// Nil fields are left unchanged.
func (s *Store) UpdateCustomer(ctx context.Context, organizationID, customerID string, name, email *string) (Customer, error) {
	var nameArg, emailArg any
	if name != nil {
		nameArg = *name
	}
	if email != nil {
		emailArg = *email
	}

	var customer Customer
	err := s.pool.QueryRow(ctx, `
		UPDATE customers
		SET name = COALESCE($3::text, name),
		    email = COALESCE($4::text, email),
		    updated_at = now()
		WHERE id = $1 AND organization_id = $2
		RETURNING id, name, email, created_at, updated_at`, customerID, organizationID, nameArg, emailArg,
	).Scan(&customer.ID, &customer.Name, &customer.Email, &customer.CreatedAt, &customer.UpdatedAt)
	if isNoRows(err) {
		return Customer{}, ErrNotFound
	}
	if isUniqueViolation(err) {
		return Customer{}, ErrConflict
	}
	if err != nil {
		return Customer{}, fmt.Errorf("update customer: %w", err)
	}
	return customer, nil
}

// DeleteCustomer removes an unused customer scoped to organizationID.
func (s *Store) DeleteCustomer(ctx context.Context, organizationID, customerID string) error {
	tag, err := s.pool.Exec(ctx,
		`DELETE FROM customers WHERE id = $1 AND organization_id = $2`, customerID, organizationID)
	if isForeignKeyViolation(err) {
		return ErrInUse
	}
	if err != nil {
		return fmt.Errorf("delete customer: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
