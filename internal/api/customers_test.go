package api_test

import (
	"net/http"
	"testing"
)

func TestCustomerLifecycle(t *testing.T) {
	app := newTestApp(t)
	adminToken := app.token(userAdminNorthwind)

	resp := app.request(http.MethodPost, "/api/v1/customers", adminToken, map[string]string{
		"name":  "  New Customer  ",
		"email": "  Sales@NewCustomer.TEST ",
	})
	requireStatus(t, resp, http.StatusCreated)
	var created customerDTO
	resp.decode(t, &created)
	if created.Name != "New Customer" || created.Email != "sales@newcustomer.test" {
		t.Fatalf("created customer was not normalised: %+v", created)
	}
	if created.CreatedAt.IsZero() || created.UpdatedAt.IsZero() {
		t.Fatalf("created customer has zero timestamps: %+v", created)
	}
	if location := resp.Header.Get("Location"); location != "/api/v1/customers/"+created.ID {
		t.Fatalf("Location = %q", location)
	}

	// Duplicate emails are compared case-insensitively inside one organisation.
	resp = app.request(http.MethodPost, "/api/v1/customers", adminToken, map[string]string{
		"name":  "Another Name",
		"email": "SALES@newcustomer.test",
	})
	requireAPIError(t, resp, http.StatusConflict, "customer_email_exists")

	// The same email is allowed in a different organisation.
	acmeCustomer := app.createCustomer(userAdminAcme, "Acme Namesake", "sales@newcustomer.test")
	if acmeCustomer.ID == created.ID {
		t.Fatal("customers in different organisations must not share an ID")
	}

	resp = app.request(http.MethodGet, "/api/v1/customers/"+created.ID, adminToken, nil)
	requireStatus(t, resp, http.StatusOK)
	var fetched customerDTO
	resp.decode(t, &fetched)
	if fetched != created {
		t.Fatalf("fetched customer = %+v, want %+v", fetched, created)
	}

	// Partial update: changing only the name keeps the normalised email.
	resp = app.request(http.MethodPatch, "/api/v1/customers/"+created.ID, adminToken, map[string]any{
		"name": "  Renamed Customer ",
	})
	requireStatus(t, resp, http.StatusOK)
	var updated customerDTO
	resp.decode(t, &updated)
	if updated.Name != "Renamed Customer" || updated.Email != "sales@newcustomer.test" {
		t.Fatalf("updated customer = %+v", updated)
	}
	if updated.UpdatedAt.Before(created.UpdatedAt) {
		t.Fatalf("updated_at went backwards: %v -> %v", created.UpdatedAt, updated.UpdatedAt)
	}

	resp = app.request(http.MethodPatch, "/api/v1/customers/"+created.ID, adminToken, map[string]any{
		"email": "orders@bluebirdcafe.test",
	})
	requireAPIError(t, resp, http.StatusConflict, "customer_email_exists")

	resp = app.request(http.MethodPatch, "/api/v1/customers/"+created.ID, adminToken, map[string]any{
		"email": "Billing@NewCustomer.TEST",
	})
	requireStatus(t, resp, http.StatusOK)
	var reEmailed customerDTO
	resp.decode(t, &reEmailed)
	if reEmailed.Email != "billing@newcustomer.test" || reEmailed.Name != "Renamed Customer" {
		t.Fatalf("customer after email update = %+v", reEmailed)
	}

	// A customer with orders cannot be deleted; the foreign key protects history.
	bluebird := app.findCustomer(userAdminNorthwind, "orders@bluebirdcafe.test")
	resp = app.request(http.MethodDelete, "/api/v1/customers/"+bluebird.ID, adminToken, nil)
	requireAPIError(t, resp, http.StatusConflict, "customer_in_use")
	resp = app.request(http.MethodGet, "/api/v1/customers/"+bluebird.ID, adminToken, nil)
	requireStatus(t, resp, http.StatusOK)

	// An unused customer can be deleted.
	resp = app.request(http.MethodDelete, "/api/v1/customers/"+created.ID, adminToken, nil)
	requireStatus(t, resp, http.StatusNoContent)
	resp = app.request(http.MethodGet, "/api/v1/customers/"+created.ID, adminToken, nil)
	requireAPIError(t, resp, http.StatusNotFound, "not_found")
	resp = app.request(http.MethodDelete, "/api/v1/customers/"+created.ID, adminToken, nil)
	requireAPIError(t, resp, http.StatusNotFound, "not_found")
}

func TestCustomerValidation(t *testing.T) {
	app := newTestApp(t)
	adminToken := app.token(userAdminNorthwind)

	cases := []struct {
		name       string
		body       any
		wantFields []string
	}{
		{
			name:       "missing fields",
			body:       map[string]any{},
			wantFields: []string{"name", "email"},
		},
		{
			name:       "blank name and malformed email",
			body:       map[string]string{"name": "   ", "email": "not-an-email"},
			wantFields: []string{"name", "email"},
		},
		{
			name:       "email without a dotted domain",
			body:       map[string]string{"name": "Valid Name", "email": "person@localhost"},
			wantFields: []string{"email"},
		},
		{
			name:       "display name email is rejected",
			body:       map[string]string{"name": "Valid Name", "email": "Person <person@example.test>"},
			wantFields: []string{"email"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := app.request(http.MethodPost, "/api/v1/customers", adminToken, tc.body)
			errorBody := requireAPIError(t, resp, http.StatusBadRequest, "validation_error")
			details := decodeErrorDetails[map[string]string](t, errorBody)
			for _, field := range tc.wantFields {
				if details[field] == "" {
					t.Errorf("details[%q] missing; details = %v", field, details)
				}
			}
		})
	}

	customer := app.findCustomer(userAdminNorthwind, "orders@bluebirdcafe.test")

	resp := app.request(http.MethodPatch, "/api/v1/customers/"+customer.ID, adminToken, map[string]any{})
	errorBody := requireAPIError(t, resp, http.StatusBadRequest, "validation_error")
	if details := decodeErrorDetails[map[string]string](t, errorBody); details["body"] == "" {
		t.Fatalf("expected a body-level validation message, got %v", details)
	}

	resp = app.request(http.MethodPatch, "/api/v1/customers/"+customer.ID, adminToken, map[string]any{
		"email": "bad-email",
	})
	errorBody = requireAPIError(t, resp, http.StatusBadRequest, "validation_error")
	if details := decodeErrorDetails[map[string]string](t, errorBody); details["email"] == "" {
		t.Fatalf("expected an email validation message, got %v", details)
	}

	resp = app.request(http.MethodGet, "/api/v1/customers/not-a-uuid", adminToken, nil)
	requireAPIError(t, resp, http.StatusBadRequest, "invalid_id")

	resp = app.request(http.MethodPost, "/api/v1/customers", adminToken, map[string]string{
		"name":        "Unexpected Total",
		"email":       "unexpected@example.test",
		"total_cents": "100",
	})
	requireAPIError(t, resp, http.StatusBadRequest, "invalid_json")
}
