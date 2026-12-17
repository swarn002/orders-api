package api_test

import (
	"net/http"
	"testing"
)

func TestViewerIsReadOnly(t *testing.T) {
	app := newTestApp(t)
	viewerToken := app.token(userViewerNorthwind)

	customers := app.listCustomers(userViewerNorthwind)
	if customers.Pagination.Total != 3 || len(customers.Data) != 3 {
		t.Fatalf("viewer sees %d customers (total %d), want 3", len(customers.Data), customers.Pagination.Total)
	}
	orders := app.listOrders(userViewerNorthwind, "?per_page=100")
	if orders.Pagination.Total != 5 || len(orders.Data) != 5 {
		t.Fatalf("viewer sees %d orders (total %d), want 5", len(orders.Data), orders.Pagination.Total)
	}

	var pendingOrder orderDTO
	for _, order := range orders.Data {
		if order.Status == "pending" {
			pendingOrder = order
			break
		}
	}
	if pendingOrder.ID == "" {
		t.Fatal("seed data has no pending Northwind order")
	}
	customer := customers.Data[0]

	// Viewers can read every resource in their own organisation.
	t.Run("read access", func(t *testing.T) {
		resp := app.request(http.MethodGet, "/api/v1/customers/"+customer.ID, viewerToken, nil)
		requireStatus(t, resp, http.StatusOK)

		resp = app.request(http.MethodGet, "/api/v1/orders/"+pendingOrder.ID, viewerToken, nil)
		requireStatus(t, resp, http.StatusOK)

		resp = app.request(http.MethodGet, "/api/v1/orders/"+pendingOrder.ID+"/audit-logs", viewerToken, nil)
		requireStatus(t, resp, http.StatusOK)
	})

	// Every mutation is rejected before the handler runs.
	t.Run("customer mutations forbidden", func(t *testing.T) {
		resp := app.request(http.MethodPost, "/api/v1/customers", viewerToken, map[string]string{
			"name":  "Viewer Attempt",
			"email": "viewer-attempt@example.test",
		})
		requireAPIError(t, resp, http.StatusForbidden, "forbidden")

		resp = app.request(http.MethodPatch, "/api/v1/customers/"+customer.ID, viewerToken, map[string]string{
			"name": "Viewer Rename",
		})
		requireAPIError(t, resp, http.StatusForbidden, "forbidden")

		resp = app.request(http.MethodDelete, "/api/v1/customers/"+customer.ID, viewerToken, nil)
		requireAPIError(t, resp, http.StatusForbidden, "forbidden")
	})

	t.Run("order mutations forbidden", func(t *testing.T) {
		resp := app.request(http.MethodPost, "/api/v1/orders", viewerToken, createOrderInput{
			CustomerID: customer.ID,
			Items:      []itemInput{{Product: "Viewer Item", Quantity: 1, UnitPriceCents: 100}},
		})
		requireAPIError(t, resp, http.StatusForbidden, "forbidden")

		resp = app.request(http.MethodPatch, "/api/v1/orders/"+pendingOrder.ID+"/status", viewerToken, map[string]string{
			"status": "confirmed",
		})
		requireAPIError(t, resp, http.StatusForbidden, "forbidden")
	})

	// Nothing the viewer attempted was persisted.
	if got := app.getOrder(userViewerNorthwind, pendingOrder.ID); got.Status != "pending" {
		t.Fatalf("viewer attempt changed order status to %q", got.Status)
	}
	if got := app.listCustomers(userViewerNorthwind); got.Pagination.Total != 3 {
		t.Fatalf("viewer attempt changed customer count to %d", got.Pagination.Total)
	}
	if got := app.listOrders(userViewerNorthwind, "?per_page=100"); got.Pagination.Total != 5 {
		t.Fatalf("viewer attempt changed order count to %d", got.Pagination.Total)
	}
	if audit := app.auditEntries(userViewerNorthwind, pendingOrder.ID); len(audit) != 1 {
		t.Fatalf("viewer attempt added audit entries: %d", len(audit))
	}
}
