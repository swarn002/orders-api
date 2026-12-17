package api_test

import (
	"fmt"
	"net/http"
	"slices"
	"sync"
	"testing"
)

func TestOrderCreationComputesTotalServerSide(t *testing.T) {
	app := newTestApp(t)
	adminToken := app.token(userAdminNorthwind)
	customer := app.findCustomer(userAdminNorthwind, "orders@bluebirdcafe.test")

	// The server rejects attempts to supply a total or initial status.
	raw := fmt.Sprintf(`{"customer_id":%q,"items":[{"product":"Widget","quantity":2,"unit_price_cents":500}],"total_cents":1}`, customer.ID)
	resp := app.request(http.MethodPost, "/api/v1/orders", adminToken, raw)
	requireAPIError(t, resp, http.StatusBadRequest, "invalid_json")

	raw = fmt.Sprintf(`{"customer_id":%q,"items":[{"product":"Widget","quantity":2,"unit_price_cents":500}],"status":"delivered"}`, customer.ID)
	resp = app.request(http.MethodPost, "/api/v1/orders", adminToken, raw)
	requireAPIError(t, resp, http.StatusBadRequest, "invalid_json")

	resp = app.request(http.MethodPost, "/api/v1/orders", adminToken, createOrderInput{
		CustomerID: customer.ID,
		Items: []itemInput{
			{Product: "Widget A", Quantity: 3, UnitPriceCents: 1999},
			{Product: "Widget B", Quantity: 2, UnitPriceCents: 0},
			{Product: "Widget A", Quantity: 1, UnitPriceCents: 1999},
		},
	})
	requireStatus(t, resp, http.StatusCreated)
	var created orderDTO
	resp.decode(t, &created)

	if created.ID == "" || created.Status != "pending" {
		t.Fatalf("unexpected created order header: %+v", created)
	}
	// 3 * 1999 + 2 * 0 + 1 * 1999 = 7996
	if created.TotalCents != 7996 {
		t.Fatalf("total_cents = %d, want 7996", created.TotalCents)
	}
	if location := resp.Header.Get("Location"); location != "/api/v1/orders/"+created.ID {
		t.Fatalf("Location = %q", location)
	}
	if created.Customer != (customerRefDTO{ID: customer.ID, Name: "Bluebird Cafe", Email: "orders@bluebirdcafe.test"}) {
		t.Fatalf("customer = %+v", created.Customer)
	}

	wantItems := []struct {
		product   string
		quantity  int
		unitPrice int64
		lineTotal int64
	}{
		{"Widget A", 3, 1999, 5997},
		{"Widget B", 2, 0, 0},
		{"Widget A", 1, 1999, 1999},
	}
	if len(created.Items) != len(wantItems) {
		t.Fatalf("items count = %d, want %d", len(created.Items), len(wantItems))
	}
	var sum int64
	for i, want := range wantItems {
		got := created.Items[i]
		if got.ID == "" || got.Product != want.product || got.Quantity != want.quantity ||
			got.UnitPriceCents != want.unitPrice || got.LineTotalCents != want.lineTotal {
			t.Fatalf("item[%d] = %+v, want %+v", i, got, want)
		}
		sum += got.LineTotalCents
	}
	if sum != created.TotalCents {
		t.Fatalf("sum of line totals = %d, order total = %d", sum, created.TotalCents)
	}

	// The persisted order has the same server-computed total and item order.
	fetched := app.getOrder(userAdminNorthwind, created.ID)
	if fetched.TotalCents != 7996 || fetched.Status != "pending" || len(fetched.Items) != 3 {
		t.Fatalf("fetched order = %+v", fetched)
	}
	for i := range wantItems {
		if fetched.Items[i].Product != wantItems[i].product || fetched.Items[i].LineTotalCents != wantItems[i].lineTotal {
			t.Fatalf("fetched item[%d] = %+v", i, fetched.Items[i])
		}
	}
}

func TestOrderCreationValidation(t *testing.T) {
	app := newTestApp(t)
	adminToken := app.token(userAdminNorthwind)
	customer := app.findCustomer(userAdminNorthwind, "orders@bluebirdcafe.test")

	tooManyItems := make([]map[string]any, 101)
	for i := range tooManyItems {
		tooManyItems[i] = map[string]any{"product": "Item", "quantity": 1, "unit_price_cents": 100}
	}

	cases := []struct {
		name      string
		body      any
		wantField string
	}{
		{
			name:      "missing customer",
			body:      map[string]any{"items": []any{map[string]any{"product": "Item", "quantity": 1, "unit_price_cents": 100}}},
			wantField: "customer_id",
		},
		{
			name:      "malformed customer UUID",
			body:      map[string]any{"customer_id": "not-a-uuid", "items": []any{map[string]any{"product": "Item", "quantity": 1, "unit_price_cents": 100}}},
			wantField: "customer_id",
		},
		{
			name:      "empty items",
			body:      map[string]any{"customer_id": customer.ID, "items": []any{}},
			wantField: "items",
		},
		{
			name:      "too many items",
			body:      map[string]any{"customer_id": customer.ID, "items": tooManyItems},
			wantField: "items",
		},
		{
			name:      "missing quantity",
			body:      map[string]any{"customer_id": customer.ID, "items": []any{map[string]any{"product": "Item", "unit_price_cents": 100}}},
			wantField: "items[0].quantity",
		},
		{
			name:      "zero quantity",
			body:      map[string]any{"customer_id": customer.ID, "items": []any{map[string]any{"product": "Item", "quantity": 0, "unit_price_cents": 100}}},
			wantField: "items[0].quantity",
		},
		{
			name:      "missing unit price",
			body:      map[string]any{"customer_id": customer.ID, "items": []any{map[string]any{"product": "Item", "quantity": 1}}},
			wantField: "items[0].unit_price_cents",
		},
		{
			name:      "negative unit price",
			body:      map[string]any{"customer_id": customer.ID, "items": []any{map[string]any{"product": "Item", "quantity": 1, "unit_price_cents": -1}}},
			wantField: "items[0].unit_price_cents",
		},
		{
			name:      "blank product",
			body:      map[string]any{"customer_id": customer.ID, "items": []any{map[string]any{"product": "   ", "quantity": 1, "unit_price_cents": 100}}},
			wantField: "items[0].product",
		},
		{
			name: "second item invalid",
			body: map[string]any{"customer_id": customer.ID, "items": []any{
				map[string]any{"product": "Valid", "quantity": 1, "unit_price_cents": 100},
				map[string]any{"product": "Invalid", "quantity": 0, "unit_price_cents": 100},
			}},
			wantField: "items[1].quantity",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := app.request(http.MethodPost, "/api/v1/orders", adminToken, tc.body)
			errorBody := requireAPIError(t, resp, http.StatusBadRequest, "validation_error")
			details := decodeErrorDetails[map[string]string](t, errorBody)
			if details[tc.wantField] == "" {
				t.Fatalf("details[%q] missing; details = %v", tc.wantField, details)
			}
		})
	}

	resp := app.request(http.MethodPost, "/api/v1/orders", adminToken, createOrderInput{
		CustomerID: "00000000-0000-4000-8000-000000000099",
		Items:      []itemInput{{Product: "Item", Quantity: 1, UnitPriceCents: 100}},
	})
	requireAPIError(t, resp, http.StatusNotFound, "customer_not_found")
}

type transitionDetailsDTO struct {
	CurrentStatus   string   `json:"current_status"`
	RequestedStatus string   `json:"requested_status"`
	AllowedNext     []string `json:"allowed_next"`
}

func TestOrderStatusWorkflowAndAudit(t *testing.T) {
	app := newTestApp(t)
	customer := app.findCustomer(userAdminNorthwind, "orders@bluebirdcafe.test")
	order := app.createOrder(userAdminNorthwind, customer.ID, itemInput{Product: "Workflow Item", Quantity: 1, UnitPriceCents: 1000})

	initialAudit := app.auditEntries(userAdminNorthwind, order.ID)
	if len(initialAudit) != 1 {
		t.Fatalf("initial audit entries = %d, want 1", len(initialAudit))
	}
	if initialAudit[0].Action != "order_created" || initialAudit[0].FromStatus != nil ||
		initialAudit[0].ToStatus != "pending" || initialAudit[0].Actor.Email != userAdminNorthwind {
		t.Fatalf("unexpected creation audit entry: %+v", initialAudit[0])
	}

	// Unknown target statuses are a 400, not a workflow conflict.
	resp := app.transition(userAdminNorthwind, order.ID, "teleported")
	errorBody := requireAPIError(t, resp, http.StatusBadRequest, "invalid_status")
	statusDetails := decodeErrorDetails[struct {
		AllowedStatuses []string `json:"allowed_statuses"`
	}](t, errorBody)
	if !slices.Equal(statusDetails.AllowedStatuses, []string{"pending", "confirmed", "shipped", "delivered", "cancelled"}) {
		t.Fatalf("allowed_statuses = %v", statusDetails.AllowedStatuses)
	}

	// Skipping a step is rejected and tells the client what is allowed next.
	resp = app.transition(userAdminNorthwind, order.ID, "shipped")
	errorBody = requireAPIError(t, resp, http.StatusConflict, "invalid_transition")
	details := decodeErrorDetails[transitionDetailsDTO](t, errorBody)
	if details.CurrentStatus != "pending" || details.RequestedStatus != "shipped" ||
		!slices.Equal(details.AllowedNext, []string{"confirmed", "cancelled"}) {
		t.Fatalf("transition details = %+v", details)
	}

	// Transitioning to the current status is invalid too.
	resp = app.transition(userAdminNorthwind, order.ID, "pending")
	errorBody = requireAPIError(t, resp, http.StatusConflict, "invalid_transition")
	details = decodeErrorDetails[transitionDetailsDTO](t, errorBody)
	if details.CurrentStatus != "pending" || details.RequestedStatus != "pending" ||
		!slices.Equal(details.AllowedNext, []string{"confirmed", "cancelled"}) {
		t.Fatalf("same-status transition details = %+v", details)
	}

	if entries := app.auditEntries(userAdminNorthwind, order.ID); len(entries) != 1 {
		t.Fatalf("rejected transitions added audit entries: %d", len(entries))
	}

	// Walk the happy path: pending -> confirmed -> shipped -> delivered.
	for _, next := range []string{"confirmed", "shipped", "delivered"} {
		resp = app.transition(userAdminNorthwind, order.ID, next)
		requireStatus(t, resp, http.StatusOK)
		var updated orderDTO
		resp.decode(t, &updated)
		if updated.Status != next || updated.ID != order.ID {
			t.Fatalf("transition to %s returned %+v", next, updated)
		}
		if updated.TotalCents != order.TotalCents || len(updated.Items) != 1 {
			t.Fatalf("transition changed order contents: %+v", updated)
		}
	}

	// Terminal states reject every further move, and allowed_next is an empty array.
	for _, target := range []string{"cancelled", "delivered"} {
		resp = app.transition(userAdminNorthwind, order.ID, target)
		errorBody = requireAPIError(t, resp, http.StatusConflict, "invalid_transition")
		details = decodeErrorDetails[transitionDetailsDTO](t, errorBody)
		if details.CurrentStatus != "delivered" || details.RequestedStatus != target || len(details.AllowedNext) != 0 {
			t.Fatalf("terminal transition details for %s = %+v", target, details)
		}
	}

	audit := app.auditEntries(userAdminNorthwind, order.ID)
	if len(audit) != 4 {
		t.Fatalf("audit entries = %d, want 4: %+v", len(audit), audit)
	}
	wantActions := []string{"order_created", "status_changed", "status_changed", "status_changed"}
	wantFrom := []string{"", "pending", "confirmed", "shipped"}
	wantTo := []string{"pending", "confirmed", "shipped", "delivered"}
	for i, entry := range audit {
		if entry.Action != wantActions[i] || entry.ToStatus != wantTo[i] {
			t.Errorf("audit[%d] = %+v, want action=%s to=%s", i, entry, wantActions[i], wantTo[i])
		}
		if i == 0 {
			if entry.FromStatus != nil {
				t.Errorf("audit[0].from_status = %q, want null", *entry.FromStatus)
			}
		} else if entry.FromStatus == nil || *entry.FromStatus != wantFrom[i] {
			t.Errorf("audit[%d].from_status = %v, want %s", i, entry.FromStatus, wantFrom[i])
		}
		if entry.Actor.Email != userAdminNorthwind || entry.Actor.FullName != "Priya Nair" || entry.Actor.ID == "" {
			t.Errorf("audit[%d].actor = %+v", i, entry.Actor)
		}
		if i > 0 && entry.ID <= audit[i-1].ID {
			t.Errorf("audit IDs are not increasing: %d then %d", audit[i-1].ID, entry.ID)
		}
	}

	// pending -> cancelled is valid and then terminal.
	cancelled := app.createOrder(userAdminNorthwind, customer.ID, itemInput{Product: "Cancel Me", Quantity: 1, UnitPriceCents: 500})
	resp = app.transition(userAdminNorthwind, cancelled.ID, "cancelled")
	requireStatus(t, resp, http.StatusOK)
	var cancelledOrder orderDTO
	resp.decode(t, &cancelledOrder)
	if cancelledOrder.Status != "cancelled" {
		t.Fatalf("cancelled order status = %q", cancelledOrder.Status)
	}
	resp = app.transition(userAdminNorthwind, cancelled.ID, "confirmed")
	errorBody = requireAPIError(t, resp, http.StatusConflict, "invalid_transition")
	details = decodeErrorDetails[transitionDetailsDTO](t, errorBody)
	if details.CurrentStatus != "cancelled" || len(details.AllowedNext) != 0 {
		t.Fatalf("cancelled terminal details = %+v", details)
	}
	cancelAudit := app.auditEntries(userAdminNorthwind, cancelled.ID)
	if len(cancelAudit) != 2 || cancelAudit[1].FromStatus == nil || *cancelAudit[1].FromStatus != "pending" || cancelAudit[1].ToStatus != "cancelled" {
		t.Fatalf("cancel audit = %+v", cancelAudit)
	}

	// confirmed -> cancelled is the other cancellation path.
	confirmedThenCancelled := app.createOrder(userAdminNorthwind, customer.ID, itemInput{Product: "Confirm Then Cancel", Quantity: 1, UnitPriceCents: 500})
	requireStatus(t, app.transition(userAdminNorthwind, confirmedThenCancelled.ID, "confirmed"), http.StatusOK)
	requireStatus(t, app.transition(userAdminNorthwind, confirmedThenCancelled.ID, "cancelled"), http.StatusOK)
	if got := app.getOrder(userAdminNorthwind, confirmedThenCancelled.ID); got.Status != "cancelled" {
		t.Fatalf("confirmed-then-cancelled status = %q", got.Status)
	}
}

func TestConcurrentTransitionsOnlyOneWins(t *testing.T) {
	app := newTestApp(t)
	customer := app.findCustomer(userAdminNorthwind, "orders@bluebirdcafe.test")
	order := app.createOrder(userAdminNorthwind, customer.ID, itemInput{Product: "Race Item", Quantity: 1, UnitPriceCents: 100})
	adminToken := app.token(userAdminNorthwind)

	start := make(chan struct{})
	results := make(chan apiResponse, 2)
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			resp, err := app.do(http.MethodPatch, "/api/v1/orders/"+order.ID+"/status", adminToken, map[string]string{
				"status": "confirmed",
			})
			if err != nil {
				errs <- err
				return
			}
			results <- resp
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	close(errs)

	for err := range errs {
		t.Fatalf("concurrent request failed: %v", err)
	}
	var responses []apiResponse
	for resp := range results {
		responses = append(responses, resp)
	}
	if len(responses) != 2 {
		t.Fatalf("got %d responses, want 2", len(responses))
	}

	counts := map[int]int{}
	for _, resp := range responses {
		counts[resp.Status]++
	}
	if counts[http.StatusOK] != 1 || counts[http.StatusConflict] != 1 {
		t.Fatalf("status counts = %v, want one 200 and one 409; responses: %v", counts, responses)
	}
	for _, resp := range responses {
		if resp.Status == http.StatusConflict {
			var envelope apiErrorEnvelope
			resp.decode(t, &envelope)
			if envelope.Error.Code != "invalid_transition" {
				t.Fatalf("conflict code = %q, want invalid_transition", envelope.Error.Code)
			}
		}
	}

	final := app.getOrder(userAdminNorthwind, order.ID)
	if final.Status != "confirmed" {
		t.Fatalf("final status = %q, want confirmed", final.Status)
	}
	audit := app.auditEntries(userAdminNorthwind, order.ID)
	if len(audit) != 2 {
		t.Fatalf("audit entries = %d, want 2 (creation + exactly one transition)", len(audit))
	}
}

func TestOrderListingPaginationAndStatusFilter(t *testing.T) {
	app := newTestApp(t)
	adminToken := app.token(userAdminNorthwind)
	customer := app.findCustomer(userAdminNorthwind, "orders@bluebirdcafe.test")

	initial := app.listOrders(userAdminNorthwind, "?per_page=100")
	if initial.Pagination.Total != 5 || len(initial.Data) != 5 {
		t.Fatalf("seeded Northwind orders = %d (total %d), want 5", len(initial.Data), initial.Pagination.Total)
	}

	created := make([]orderDTO, 0, 5)
	for i := 0; i < 5; i++ {
		created = append(created, app.createOrder(userAdminNorthwind, customer.ID,
			itemInput{Product: fmt.Sprintf("Pagination Item %d", i), Quantity: 1, UnitPriceCents: int64(1000 + i)}))
	}

	all := app.listOrders(userAdminNorthwind, "?per_page=100")
	if all.Pagination.Total != 10 || len(all.Data) != 10 {
		t.Fatalf("orders after creating 5 = %d (total %d), want 10", len(all.Data), all.Pagination.Total)
	}
	// Newest orders come first.
	for i := 0; i < 5; i++ {
		if all.Data[i].ID != created[len(created)-1-i].ID {
			t.Fatalf("order at index %d = %s, want newest-created order %s", i, all.Data[i].ID, created[len(created)-1-i].ID)
		}
	}

	// Walk every page and ensure pages are disjoint and complete.
	seen := make(map[string]bool)
	wantPageSizes := []int{3, 3, 3, 1}
	for page := 1; page <= 4; page++ {
		got := app.listOrders(userAdminNorthwind, fmt.Sprintf("?per_page=3&page=%d", page))
		if got.Pagination.Page != page || got.Pagination.PerPage != 3 || got.Pagination.Total != 10 || got.Pagination.TotalPages != 4 {
			t.Fatalf("page %d pagination = %+v", page, got.Pagination)
		}
		if len(got.Data) != wantPageSizes[page-1] {
			t.Fatalf("page %d size = %d, want %d", page, len(got.Data), wantPageSizes[page-1])
		}
		for _, order := range got.Data {
			if seen[order.ID] {
				t.Fatalf("order %s appeared on more than one page", order.ID)
			}
			seen[order.ID] = true
			if len(order.Items) == 0 || order.TotalCents <= 0 || order.Customer.ID == "" {
				t.Fatalf("listing returned an incomplete order: %+v", order)
			}
		}
	}
	if len(seen) != 10 {
		t.Fatalf("collected %d unique orders across pages, want 10", len(seen))
	}

	beyond := app.listOrders(userAdminNorthwind, "?per_page=3&page=5")
	if beyond.Data == nil || len(beyond.Data) != 0 {
		t.Fatalf("page beyond the end = %#v, want an empty non-null array", beyond.Data)
	}
	if beyond.Pagination.Total != 10 || beyond.Pagination.TotalPages != 4 {
		t.Fatalf("page-beyond pagination = %+v", beyond.Pagination)
	}

	// Move one new order to confirmed and another to shipped.
	requireStatus(t, app.transition(userAdminNorthwind, created[0].ID, "confirmed"), http.StatusOK)
	requireStatus(t, app.transition(userAdminNorthwind, created[1].ID, "confirmed"), http.StatusOK)
	requireStatus(t, app.transition(userAdminNorthwind, created[1].ID, "shipped"), http.StatusOK)

	// Seed has one shipped order; plus the newly shipped order = 2.
	shipped := app.listOrders(userAdminNorthwind, "?status=shipped")
	if shipped.Pagination.Total != 2 || len(shipped.Data) != 2 {
		t.Fatalf("shipped total = %d len = %d, want 2", shipped.Pagination.Total, len(shipped.Data))
	}
	foundNewShipped := false
	for _, order := range shipped.Data {
		if order.Status != "shipped" {
			t.Fatalf("status filter returned %q", order.Status)
		}
		if order.ID == created[1].ID {
			foundNewShipped = true
		}
	}
	if !foundNewShipped {
		t.Fatalf("shipped filter did not include newly shipped order %s", created[1].ID)
	}

	// Status matching is case-insensitive and trimmed.
	upper := app.listOrders(userAdminNorthwind, "?status=SHIPPED")
	if upper.Pagination.Total != 2 {
		t.Fatalf("uppercase status filter total = %d, want 2", upper.Pagination.Total)
	}

	// Seed pending (1) + three untouched new orders = 4 pending; page 2 holds two.
	pending := app.listOrders(userAdminNorthwind, "?status=pending&per_page=2&page=2")
	if pending.Pagination.Total != 4 || pending.Pagination.TotalPages != 2 || pending.Pagination.Page != 2 || len(pending.Data) != 2 {
		t.Fatalf("pending page 2 = %+v (len %d)", pending.Pagination, len(pending.Data))
	}
	for _, order := range pending.Data {
		if order.Status != "pending" {
			t.Fatalf("pending filter returned %q", order.Status)
		}
	}

	resp := app.request(http.MethodGet, "/api/v1/orders?status=lost", adminToken, nil)
	errorBody := requireAPIError(t, resp, http.StatusBadRequest, "invalid_status")
	statusDetails := decodeErrorDetails[struct {
		AllowedStatuses []string `json:"allowed_statuses"`
	}](t, errorBody)
	if len(statusDetails.AllowedStatuses) != 5 {
		t.Fatalf("allowed_statuses = %v", statusDetails.AllowedStatuses)
	}

	for _, query := range []string{
		"?page=0", "?page=abc", "?page=1000001",
		"?per_page=0", "?per_page=101", "?per_page=abc",
	} {
		resp = app.request(http.MethodGet, "/api/v1/orders"+query, adminToken, nil)
		requireAPIError(t, resp, http.StatusBadRequest, "invalid_pagination")
	}

	resp = app.request(http.MethodGet, "/api/v1/orders?per_page=100", adminToken, nil)
	requireStatus(t, resp, http.StatusOK)
}

func TestOrderNotFoundAndInvalidIDs(t *testing.T) {
	app := newTestApp(t)
	adminToken := app.token(userAdminNorthwind)
	missingID := "00000000-0000-4000-8000-000000000099"

	resp := app.request(http.MethodGet, "/api/v1/orders/"+missingID, adminToken, nil)
	requireAPIError(t, resp, http.StatusNotFound, "not_found")
	resp = app.request(http.MethodGet, "/api/v1/orders/not-a-uuid", adminToken, nil)
	requireAPIError(t, resp, http.StatusBadRequest, "invalid_id")

	resp = app.request(http.MethodPatch, "/api/v1/orders/"+missingID+"/status", adminToken, map[string]string{"status": "confirmed"})
	requireAPIError(t, resp, http.StatusNotFound, "not_found")
	resp = app.request(http.MethodPatch, "/api/v1/orders/not-a-uuid/status", adminToken, map[string]string{"status": "confirmed"})
	requireAPIError(t, resp, http.StatusBadRequest, "invalid_id")

	resp = app.request(http.MethodGet, "/api/v1/orders/"+missingID+"/audit-logs", adminToken, nil)
	requireAPIError(t, resp, http.StatusNotFound, "not_found")
	resp = app.request(http.MethodGet, "/api/v1/orders/not-a-uuid/audit-logs", adminToken, nil)
	requireAPIError(t, resp, http.StatusBadRequest, "invalid_id")
}
