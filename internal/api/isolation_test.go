package api_test

import (
	"net/http"
	"testing"
)

// TestCrossOrganisationIsolation is the central tenant-isolation test. Northwind's
// admin knows Acme's real customer and order IDs, and tries every read/write path.
func TestCrossOrganisationIsolation(t *testing.T) {
	app := newTestApp(t)

	acmeCustomers := app.listCustomers(userAdminAcme)
	acmeOrders := app.listOrders(userAdminAcme, "?per_page=100")
	if acmeCustomers.Pagination.Total != 3 || acmeOrders.Pagination.Total != 4 {
		t.Fatalf("unexpected Acme seed counts: customers=%d orders=%d",
			acmeCustomers.Pagination.Total, acmeOrders.Pagination.Total)
	}
	acmeCustomer := acmeCustomers.Data[0]
	var acmePendingOrder orderDTO
	for _, order := range acmeOrders.Data {
		if order.Status == "pending" {
			acmePendingOrder = order
			break
		}
	}
	if acmePendingOrder.ID == "" {
		t.Fatal("seed data has no pending Acme order")
	}

	northCustomers := app.listCustomers(userAdminNorthwind)
	northOrders := app.listOrders(userAdminNorthwind, "?per_page=100")
	if northCustomers.Pagination.Total != 3 || northOrders.Pagination.Total != 5 {
		t.Fatalf("unexpected Northwind seed counts: customers=%d orders=%d",
			northCustomers.Pagination.Total, northOrders.Pagination.Total)
	}

	// Listings are already scoped: no Acme ID may appear in Northwind's lists.
	acmeCustomerIDs := make(map[string]bool, len(acmeCustomers.Data))
	for _, customer := range acmeCustomers.Data {
		acmeCustomerIDs[customer.ID] = true
	}
	for _, customer := range northCustomers.Data {
		if acmeCustomerIDs[customer.ID] {
			t.Fatalf("Northwind customer listing leaked Acme customer %s", customer.ID)
		}
	}
	acmeOrderIDs := make(map[string]bool, len(acmeOrders.Data))
	for _, order := range acmeOrders.Data {
		acmeOrderIDs[order.ID] = true
	}
	for _, order := range northOrders.Data {
		if acmeOrderIDs[order.ID] {
			t.Fatalf("Northwind order listing leaked Acme order %s", order.ID)
		}
	}

	northAdminToken := app.token(userAdminNorthwind)

	// Reading another organisation's customer by its real ID looks exactly like a
	// missing customer: 404, no data.
	resp := app.request(http.MethodGet, "/api/v1/customers/"+acmeCustomer.ID, northAdminToken, nil)
	foreignCustomerError := requireAPIError(t, resp, http.StatusNotFound, "not_found")
	if foreignCustomerError.Message != "Customer not found." {
		t.Fatalf("foreign customer error message = %q", foreignCustomerError.Message)
	}

	// Updating or deleting the foreign customer is blocked and changes nothing.
	resp = app.request(http.MethodPatch, "/api/v1/customers/"+acmeCustomer.ID, northAdminToken, map[string]string{
		"name": "Hijacked By Northwind",
	})
	requireAPIError(t, resp, http.StatusNotFound, "not_found")

	resp = app.request(http.MethodDelete, "/api/v1/customers/"+acmeCustomer.ID, northAdminToken, nil)
	requireAPIError(t, resp, http.StatusNotFound, "not_found")

	// Reading the foreign order, its audit trail, or changing its status is blocked.
	resp = app.request(http.MethodGet, "/api/v1/orders/"+acmePendingOrder.ID, northAdminToken, nil)
	foreignOrderError := requireAPIError(t, resp, http.StatusNotFound, "not_found")
	if foreignOrderError.Message != "Order not found." {
		t.Fatalf("foreign order error message = %q", foreignOrderError.Message)
	}

	resp = app.request(http.MethodGet, "/api/v1/orders/"+acmePendingOrder.ID+"/audit-logs", northAdminToken, nil)
	requireAPIError(t, resp, http.StatusNotFound, "not_found")

	resp = app.request(http.MethodPatch, "/api/v1/orders/"+acmePendingOrder.ID+"/status", northAdminToken, map[string]string{
		"status": "confirmed",
	})
	requireAPIError(t, resp, http.StatusNotFound, "not_found")

	// A viewer from Northwind receives the same 404 rather than a 403 that would
	// confirm the Acme order exists.
	resp = app.request(http.MethodGet, "/api/v1/orders/"+acmePendingOrder.ID, app.token(userViewerNorthwind), nil)
	requireAPIError(t, resp, http.StatusNotFound, "not_found")
	resp = app.request(http.MethodGet, "/api/v1/customers/"+acmeCustomer.ID, app.token(userViewerNorthwind), nil)
	requireAPIError(t, resp, http.StatusNotFound, "not_found")

	// Creating an order for a foreign customer is rejected and inserts nothing.
	resp = app.request(http.MethodPost, "/api/v1/orders", northAdminToken, createOrderInput{
		CustomerID: acmeCustomer.ID,
		Items:      []itemInput{{Product: "Cross-tenant order", Quantity: 1, UnitPriceCents: 100}},
	})
	requireAPIError(t, resp, http.StatusNotFound, "customer_not_found")

	// Symmetric check: Acme cannot read or alter Northwind data either.
	var northPendingOrder orderDTO
	for _, order := range northOrders.Data {
		if order.Status == "pending" {
			northPendingOrder = order
			break
		}
	}
	if northPendingOrder.ID == "" {
		t.Fatal("seed data has no pending Northwind order")
	}
	acmeAdminToken := app.token(userAdminAcme)
	resp = app.request(http.MethodGet, "/api/v1/orders/"+northPendingOrder.ID, acmeAdminToken, nil)
	requireAPIError(t, resp, http.StatusNotFound, "not_found")
	resp = app.request(http.MethodPatch, "/api/v1/orders/"+northPendingOrder.ID+"/status", acmeAdminToken, map[string]string{
		"status": "confirmed",
	})
	requireAPIError(t, resp, http.StatusNotFound, "not_found")
	resp = app.request(http.MethodPost, "/api/v1/orders", acmeAdminToken, createOrderInput{
		CustomerID: northCustomers.Data[0].ID,
		Items:      []itemInput{{Product: "Cross-tenant order", Quantity: 1, UnitPriceCents: 100}},
	})
	requireAPIError(t, resp, http.StatusNotFound, "customer_not_found")

	// A guessed, non-existent UUID produces the same 404 shape as a foreign ID.
	resp = app.request(http.MethodGet, "/api/v1/orders/00000000-0000-4000-8000-000000000099", northAdminToken, nil)
	guessedError := requireAPIError(t, resp, http.StatusNotFound, "not_found")
	if guessedError.Message != foreignOrderError.Message {
		t.Fatalf("guessed ID message = %q, foreign ID message = %q", guessedError.Message, foreignOrderError.Message)
	}

	// All of the attempted cross-tenant writes were no-ops: verify from Acme's side.
	acmeCustomerAfter := app.request(http.MethodGet, "/api/v1/customers/"+acmeCustomer.ID, acmeAdminToken, nil)
	requireStatus(t, acmeCustomerAfter, http.StatusOK)
	var customerAfter customerDTO
	acmeCustomerAfter.decode(t, &customerAfter)
	if customerAfter.Name != acmeCustomer.Name || customerAfter.Email != acmeCustomer.Email {
		t.Fatalf("Acme customer was modified: before=%+v after=%+v", acmeCustomer, customerAfter)
	}

	orderAfter := app.getOrder(userAdminAcme, acmePendingOrder.ID)
	if orderAfter.Status != "pending" {
		t.Fatalf("Acme order status changed to %q", orderAfter.Status)
	}
	if audit := app.auditEntries(userAdminAcme, acmePendingOrder.ID); len(audit) != 1 || audit[0].Action != "order_created" {
		t.Fatalf("Acme order audit changed: %+v", audit)
	}
	if count := app.listOrders(userAdminAcme, "?per_page=100").Pagination.Total; count != 4 {
		t.Fatalf("Acme order count changed to %d", count)
	}
	if count := app.listOrders(userAdminNorthwind, "?per_page=100").Pagination.Total; count != 5 {
		t.Fatalf("Northwind order count changed to %d", count)
	}
	if count := app.listCustomers(userAdminAcme).Pagination.Total; count != 3 {
		t.Fatalf("Acme customer count changed to %d", count)
	}

	northOrderAfter := app.getOrder(userAdminNorthwind, northPendingOrder.ID)
	if northOrderAfter.Status != "pending" {
		t.Fatalf("Northwind order status changed to %q", northOrderAfter.Status)
	}
}
