package domain

import (
	"errors"
	"testing"
)

func TestValidTransitions(t *testing.T) {
	t.Parallel()

	valid := [][2]Status{
		{StatusPending, StatusConfirmed},
		{StatusPending, StatusCancelled},
		{StatusConfirmed, StatusShipped},
		{StatusConfirmed, StatusCancelled},
		{StatusShipped, StatusDelivered},
	}
	for _, pair := range valid {
		if err := ValidateTransition(RoleAdmin, pair[0], pair[1]); err != nil {
			t.Errorf("admin %s -> %s: unexpected error: %v", pair[0], pair[1], err)
		}
	}
}

func TestInvalidTransitions(t *testing.T) {
	t.Parallel()

	invalid := [][2]Status{
		{StatusPending, StatusShipped},
		{StatusPending, StatusDelivered},
		{StatusPending, StatusPending},
		{StatusConfirmed, StatusPending},
		{StatusConfirmed, StatusDelivered},
		{StatusShipped, StatusConfirmed},
		{StatusShipped, StatusCancelled},
		{StatusDelivered, StatusCancelled},
		{StatusCancelled, StatusConfirmed},
		{Status("unknown"), StatusConfirmed},
	}
	for _, pair := range invalid {
		err := ValidateTransition(RoleAdmin, pair[0], pair[1])
		if !errors.Is(err, ErrInvalidTransition) {
			t.Errorf("admin %s -> %s: got %v, want ErrInvalidTransition", pair[0], pair[1], err)
		}
	}
}

func TestViewerCannotTransition(t *testing.T) {
	t.Parallel()

	for _, from := range AllStatuses() {
		for _, to := range AllStatuses() {
			if err := ValidateTransition(RoleViewer, from, to); err == nil {
				t.Errorf("viewer %s -> %s: expected an error", from, to)
			}
		}
	}
	// A viewer attempting a valid edge must get the role error, not a generic one.
	if err := ValidateTransition(RoleViewer, StatusPending, StatusConfirmed); !errors.Is(err, ErrForbidden) {
		t.Fatalf("viewer pending -> confirmed: got %v, want ErrForbidden", err)
	}
}

func TestParseStatus(t *testing.T) {
	t.Parallel()

	status, err := ParseStatus("  Confirmed ")
	if err != nil || status != StatusConfirmed {
		t.Fatalf("ParseStatus(Confirmed) = %q, %v", status, err)
	}
	if _, err := ParseStatus("teleported"); !errors.Is(err, ErrInvalidStatus) {
		t.Fatalf("ParseStatus(teleported) error = %v, want ErrInvalidStatus", err)
	}
}

func TestAllowedTransitionsReturnsCopy(t *testing.T) {
	t.Parallel()

	transitions := AllowedTransitions(StatusPending)
	transitions[0].Roles[0] = RoleViewer
	if !CanTransition(RoleAdmin, StatusPending, StatusConfirmed) {
		t.Fatal("mutating a returned transition changed the workflow")
	}
	if CanTransition(RoleViewer, StatusPending, StatusConfirmed) {
		t.Fatal("mutating a returned transition granted a viewer access")
	}
}
