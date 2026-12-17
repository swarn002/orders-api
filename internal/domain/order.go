// Package domain contains the business rules that do not depend on HTTP or a database.
package domain

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Role is the permission level a user has inside their organisation.
type Role string

const (
	RoleAdmin  Role = "admin"
	RoleViewer Role = "viewer"
)

// Valid reports whether r is a supported role.
func (r Role) Valid() bool {
	return r == RoleAdmin || r == RoleViewer
}

// Status is an order's position in the fulfilment workflow.
type Status string

const (
	StatusPending   Status = "pending"
	StatusConfirmed Status = "confirmed"
	StatusShipped   Status = "shipped"
	StatusDelivered Status = "delivered"
	StatusCancelled Status = "cancelled"
)

var allStatuses = []Status{
	StatusPending,
	StatusConfirmed,
	StatusShipped,
	StatusDelivered,
	StatusCancelled,
}

var (
	ErrInvalidStatus     = errors.New("invalid order status")
	ErrInvalidTransition = errors.New("invalid order status transition")
	ErrForbidden         = errors.New("role is not allowed to make this transition")
)

// AllStatuses returns every supported status in workflow order.
func AllStatuses() []Status {
	return slices.Clone(allStatuses)
}

// TransitionError describes why a requested transition was rejected. It unwraps to
// ErrInvalidTransition or ErrForbidden so callers can branch with errors.Is while
// still having the source and target statuses for error responses.
type TransitionError struct {
	From   Status
	To     Status
	Reason error
}

func (e *TransitionError) Error() string {
	if e.Reason == ErrForbidden {
		return fmt.Sprintf("%s: %s -> %s", e.Reason, e.From, e.To)
	}
	return fmt.Sprintf("%s: %s -> %s", e.Reason, e.From, e.To)
}

func (e *TransitionError) Unwrap() error {
	return e.Reason
}

// ParseStatus validates and normalises a status supplied by a client.
func ParseStatus(raw string) (Status, error) {
	status := Status(strings.ToLower(strings.TrimSpace(raw)))
	if !status.Valid() {
		return "", fmt.Errorf("%w: %q", ErrInvalidStatus, raw)
	}
	return status, nil
}

// Valid reports whether s is a supported status.
func (s Status) Valid() bool {
	return slices.Contains(allStatuses, s)
}

// Transition describes one edge in the order workflow and who may traverse it.
type Transition struct {
	To    Status
	Roles []Role
}

// workflow is deliberately data-driven so a future role (for example a
// dispatcher who may ship orders but not cancel them) only needs a new entry.
var workflow = map[Status][]Transition{
	StatusPending: {
		{To: StatusConfirmed, Roles: []Role{RoleAdmin}},
		{To: StatusCancelled, Roles: []Role{RoleAdmin}},
	},
	StatusConfirmed: {
		{To: StatusShipped, Roles: []Role{RoleAdmin}},
		{To: StatusCancelled, Roles: []Role{RoleAdmin}},
	},
	StatusShipped: {
		{To: StatusDelivered, Roles: []Role{RoleAdmin}},
	},
	StatusDelivered: {},
	StatusCancelled: {},
}

// AllowedTransitions returns a copy of the transitions available from a status.
func AllowedTransitions(from Status) []Transition {
	transitions := workflow[from]
	out := make([]Transition, len(transitions))
	for i, transition := range transitions {
		out[i] = Transition{
			To:    transition.To,
			Roles: slices.Clone(transition.Roles),
		}
	}
	return out
}

// NextStatuses returns the statuses reachable from from, ignoring roles.
func NextStatuses(from Status) []Status {
	transitions := workflow[from]
	out := make([]Status, len(transitions))
	for i, transition := range transitions {
		out[i] = transition.To
	}
	return out
}

// CanTransition reports whether role may move an order from one status to another.
func CanTransition(role Role, from, to Status) bool {
	return ValidateTransition(role, from, to) == nil
}

// ValidateTransition checks both the workflow edge and the role permitted to use it.
func ValidateTransition(role Role, from, to Status) error {
	if !to.Valid() {
		return fmt.Errorf("%w: %q", ErrInvalidStatus, to)
	}
	for _, transition := range workflow[from] {
		if transition.To != to {
			continue
		}
		if slices.Contains(transition.Roles, role) {
			return nil
		}
		return &TransitionError{From: from, To: to, Reason: ErrForbidden}
	}
	return &TransitionError{From: from, To: to, Reason: ErrInvalidTransition}
}
