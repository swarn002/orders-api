package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/swarn002/orders-api/internal/domain"
)

// AuditActor is the user who performed an audited action.
type AuditActor struct {
	ID       string `json:"id"`
	Email    string `json:"email"`
	FullName string `json:"full_name"`
}

// AuditEntry is one immutable change to an order.
type AuditEntry struct {
	ID         int64          `json:"id"`
	Action     string         `json:"action"`
	FromStatus *domain.Status `json:"from_status"`
	ToStatus   domain.Status  `json:"to_status"`
	Actor      AuditActor     `json:"actor"`
	CreatedAt  time.Time      `json:"created_at"`
}

// ListOrderAuditLogs returns the audit trail for one organisation-scoped order.
func (s *Store) ListOrderAuditLogs(ctx context.Context, organizationID, orderID string) ([]AuditEntry, error) {
	var exists bool
	if err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM orders WHERE id = $1 AND organization_id = $2
		)`, orderID, organizationID,
	).Scan(&exists); err != nil {
		return nil, fmt.Errorf("check order for audit log: %w", err)
	}
	if !exists {
		return nil, ErrNotFound
	}

	rows, err := s.pool.Query(ctx, `
		SELECT a.id, a.action, a.from_status, a.to_status, a.created_at,
		       u.id, u.email, u.full_name
		FROM order_audit_logs a
		JOIN users u ON u.id = a.actor_user_id
		WHERE a.organization_id = $1 AND a.order_id = $2
		ORDER BY a.created_at, a.id`, organizationID, orderID)
	if err != nil {
		return nil, fmt.Errorf("list order audit logs: %w", err)
	}
	defer rows.Close()

	entries := make([]AuditEntry, 0)
	for rows.Next() {
		var entry AuditEntry
		var fromStatus pgtype.Text
		var toStatus string
		if err := rows.Scan(
			&entry.ID, &entry.Action, &fromStatus, &toStatus, &entry.CreatedAt,
			&entry.Actor.ID, &entry.Actor.Email, &entry.Actor.FullName,
		); err != nil {
			return nil, fmt.Errorf("scan audit log: %w", err)
		}
		if fromStatus.Valid {
			status := domain.Status(fromStatus.String)
			entry.FromStatus = &status
		}
		entry.ToStatus = domain.Status(toStatus)
		entries = append(entries, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate audit logs: %w", err)
	}
	return entries, nil
}
