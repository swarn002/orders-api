package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/swarn002/orders-api/internal/domain"
)

// CustomerRef is the embedded customer summary returned with an order.
type CustomerRef struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

// OrderItem is one line item on an order.
type OrderItem struct {
	ID             string `json:"id"`
	Product        string `json:"product"`
	Quantity       int    `json:"quantity"`
	UnitPriceCents int64  `json:"unit_price_cents"`
	LineTotalCents int64  `json:"line_total_cents"`
}

// Order is an order with its customer summary and line items.
type Order struct {
	ID         string        `json:"id"`
	Customer   CustomerRef   `json:"customer"`
	Status     domain.Status `json:"status"`
	TotalCents int64         `json:"total_cents"`
	Items      []OrderItem   `json:"items"`
	CreatedAt  time.Time     `json:"created_at"`
	UpdatedAt  time.Time     `json:"updated_at"`
}

// NewOrderItem is validated input for creating a line item.
type NewOrderItem struct {
	Product        string
	Quantity       int
	UnitPriceCents int64
}

// OrderFilter controls pagination and optional status filtering for order listings.
type OrderFilter struct {
	Status *domain.Status
	Limit  int
	Offset int
}

// CreateOrder creates a pending order, its items and its first audit entry atomically.
// The caller is responsible for validating item values; the total is always computed here.
func (s *Store) CreateOrder(
	ctx context.Context,
	organizationID, actorUserID, customerID string,
	items []NewOrderItem,
) (Order, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Order{}, fmt.Errorf("begin create order: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	var customer CustomerRef
	err = tx.QueryRow(ctx, `
		SELECT id, name, email
		FROM customers
		WHERE id = $1 AND organization_id = $2`, customerID, organizationID,
	).Scan(&customer.ID, &customer.Name, &customer.Email)
	if isNoRows(err) {
		return Order{}, ErrNotFound
	}
	if err != nil {
		return Order{}, fmt.Errorf("find order customer: %w", err)
	}

	var totalCents int64
	for _, item := range items {
		totalCents += int64(item.Quantity) * item.UnitPriceCents
	}

	order := Order{
		Customer:   customer,
		TotalCents: totalCents,
		Items:      make([]OrderItem, 0, len(items)),
	}
	var status string
	err = tx.QueryRow(ctx, `
		INSERT INTO orders (organization_id, customer_id, status, total_cents)
		VALUES ($1, $2, 'pending', $3)
		RETURNING id, status, created_at, updated_at`, organizationID, customerID, totalCents,
	).Scan(&order.ID, &status, &order.CreatedAt, &order.UpdatedAt)
	order.Status = domain.Status(status)
	if isForeignKeyViolation(err) {
		// The customer could have been deleted between the lookup and the insert.
		return Order{}, ErrNotFound
	}
	if err != nil {
		return Order{}, fmt.Errorf("insert order: %w", err)
	}

	for position, item := range items {
		var itemID string
		if err := tx.QueryRow(ctx, `
			INSERT INTO order_items (order_id, position, product, quantity, unit_price_cents)
			VALUES ($1, $2, $3, $4, $5)
			RETURNING id`, order.ID, position, item.Product, item.Quantity, item.UnitPriceCents,
		).Scan(&itemID); err != nil {
			return Order{}, fmt.Errorf("insert order item: %w", err)
		}
		order.Items = append(order.Items, OrderItem{
			ID:             itemID,
			Product:        item.Product,
			Quantity:       item.Quantity,
			UnitPriceCents: item.UnitPriceCents,
			LineTotalCents: int64(item.Quantity) * item.UnitPriceCents,
		})
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO order_audit_logs
			(organization_id, order_id, actor_user_id, action, from_status, to_status)
		VALUES ($1, $2, $3, 'order_created', NULL, 'pending')`,
		organizationID, order.ID, actorUserID,
	); err != nil {
		return Order{}, fmt.Errorf("insert order audit log: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return Order{}, fmt.Errorf("commit create order: %w", err)
	}
	return order, nil
}

// GetOrder returns one order with its items, scoped to organizationID.
func (s *Store) GetOrder(ctx context.Context, organizationID, orderID string) (Order, error) {
	var order Order
	var status string
	err := s.pool.QueryRow(ctx, `
		SELECT o.id, o.status, o.total_cents, o.created_at, o.updated_at,
		       c.id, c.name, c.email
		FROM orders o
		JOIN customers c ON c.id = o.customer_id AND c.organization_id = o.organization_id
		WHERE o.id = $1 AND o.organization_id = $2`, orderID, organizationID,
	).Scan(
		&order.ID, &status, &order.TotalCents, &order.CreatedAt, &order.UpdatedAt,
		&order.Customer.ID, &order.Customer.Name, &order.Customer.Email,
	)
	if isNoRows(err) {
		return Order{}, ErrNotFound
	}
	if err != nil {
		return Order{}, fmt.Errorf("get order: %w", err)
	}
	order.Status = domain.Status(status)

	items, err := s.loadOrderItems(ctx, order.ID)
	if err != nil {
		return Order{}, err
	}
	order.Items = items
	return order, nil
}

func (s *Store) loadOrderItems(ctx context.Context, orderID string) ([]OrderItem, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, product, quantity, unit_price_cents
		FROM order_items
		WHERE order_id = $1
		ORDER BY position`, orderID)
	if err != nil {
		return nil, fmt.Errorf("list order items: %w", err)
	}
	defer rows.Close()

	items := make([]OrderItem, 0)
	for rows.Next() {
		var item OrderItem
		if err := rows.Scan(&item.ID, &item.Product, &item.Quantity, &item.UnitPriceCents); err != nil {
			return nil, fmt.Errorf("scan order item: %w", err)
		}
		item.LineTotalCents = int64(item.Quantity) * item.UnitPriceCents
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate order items: %w", err)
	}
	return items, nil
}

// ListOrders returns one page of organisation orders with items, plus the total count.
func (s *Store) ListOrders(ctx context.Context, organizationID string, filter OrderFilter) ([]Order, int64, error) {
	where := ` WHERE organization_id = $1`
	countArgs := []any{organizationID}
	if filter.Status != nil {
		where += ` AND status = $2`
		countArgs = append(countArgs, string(*filter.Status))
	}

	var total int64
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM orders`+where, countArgs...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count orders: %w", err)
	}

	listSQL := `
		SELECT o.id, o.status, o.total_cents, o.created_at, o.updated_at,
		       c.id, c.name, c.email
		FROM orders o
		JOIN customers c ON c.id = o.customer_id AND c.organization_id = o.organization_id`
	listArgs := []any{organizationID}
	if filter.Status != nil {
		listSQL += `
		WHERE o.organization_id = $1 AND o.status = $2`
		listArgs = append(listArgs, string(*filter.Status))
	} else {
		listSQL += `
		WHERE o.organization_id = $1`
	}
	listSQL += fmt.Sprintf(`
		ORDER BY o.created_at DESC, o.id DESC
		LIMIT $%d OFFSET $%d`, len(listArgs)+1, len(listArgs)+2)
	listArgs = append(listArgs, filter.Limit, filter.Offset)

	rows, err := s.pool.Query(ctx, listSQL, listArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("list orders: %w", err)
	}
	defer rows.Close()

	orders := make([]Order, 0)
	indexByID := make(map[string]int)
	for rows.Next() {
		var order Order
		var status string
		if err := rows.Scan(
			&order.ID, &status, &order.TotalCents, &order.CreatedAt, &order.UpdatedAt,
			&order.Customer.ID, &order.Customer.Name, &order.Customer.Email,
		); err != nil {
			return nil, 0, fmt.Errorf("scan order: %w", err)
		}
		order.Status = domain.Status(status)
		order.Items = make([]OrderItem, 0)
		indexByID[order.ID] = len(orders)
		orders = append(orders, order)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate orders: %w", err)
	}
	if len(orders) == 0 {
		return orders, total, nil
	}

	// Fetch items for the whole page in one query rather than one query per order.
	placeholders := make([]string, len(orders))
	itemArgs := make([]any, len(orders))
	for i, order := range orders {
		placeholders[i] = fmt.Sprintf("$%d::uuid", i+1)
		itemArgs[i] = order.ID
	}
	itemSQL := `
		SELECT order_id, id, product, quantity, unit_price_cents
		FROM order_items
		WHERE order_id IN (` + strings.Join(placeholders, ", ") + `)
		ORDER BY order_id, position`
	itemRows, err := s.pool.Query(ctx, itemSQL, itemArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("list items for orders: %w", err)
	}
	defer itemRows.Close()

	for itemRows.Next() {
		var orderID string
		var item OrderItem
		if err := itemRows.Scan(&orderID, &item.ID, &item.Product, &item.Quantity, &item.UnitPriceCents); err != nil {
			return nil, 0, fmt.Errorf("scan order item: %w", err)
		}
		item.LineTotalCents = int64(item.Quantity) * item.UnitPriceCents
		if idx, ok := indexByID[orderID]; ok {
			orders[idx].Items = append(orders[idx].Items, item)
		}
	}
	if err := itemRows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate order items: %w", err)
	}
	return orders, total, nil
}

// TransitionOrder locks the order row, validates the workflow edge and role, updates the
// status and records an audit entry in one transaction. Domain errors are returned
// wrapped so handlers can map them to 403 or 409.
func (s *Store) TransitionOrder(
	ctx context.Context,
	organizationID, orderID, actorUserID string,
	role domain.Role,
	next domain.Status,
) (Order, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Order{}, fmt.Errorf("begin transition: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	var currentRaw string
	err = tx.QueryRow(ctx, `
		SELECT status
		FROM orders
		WHERE id = $1 AND organization_id = $2
		FOR UPDATE`, orderID, organizationID,
	).Scan(&currentRaw)
	if isNoRows(err) {
		return Order{}, ErrNotFound
	}
	if err != nil {
		return Order{}, fmt.Errorf("lock order for transition: %w", err)
	}
	current := domain.Status(currentRaw)

	if err := domain.ValidateTransition(role, current, next); err != nil {
		return Order{}, err
	}

	if _, err := tx.Exec(ctx, `
		UPDATE orders
		SET status = $3, updated_at = now()
		WHERE id = $1 AND organization_id = $2`, orderID, organizationID, string(next),
	); err != nil {
		return Order{}, fmt.Errorf("update order status: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO order_audit_logs
			(organization_id, order_id, actor_user_id, action, from_status, to_status)
		VALUES ($1, $2, $3, 'status_changed', $4, $5)`,
		organizationID, orderID, actorUserID, string(current), string(next),
	); err != nil {
		return Order{}, fmt.Errorf("insert status audit log: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return Order{}, fmt.Errorf("commit transition: %w", err)
	}

	order, err := s.GetOrder(ctx, organizationID, orderID)
	if err != nil {
		return Order{}, errors.Join(errors.New("transition committed but order reload failed"), err)
	}
	return order, nil
}
