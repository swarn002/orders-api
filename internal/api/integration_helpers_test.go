package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/swarn002/orders-api/internal/api"
	"github.com/swarn002/orders-api/internal/auth"
	"github.com/swarn002/orders-api/internal/seed"
	"github.com/swarn002/orders-api/internal/store"
	"github.com/swarn002/orders-api/internal/testutil"
)

const (
	userAdminNorthwind  = "admin@northwind.test"
	userViewerNorthwind = "viewer@northwind.test"
	userAdminAcme       = "admin@acme.test"
	userViewerAcme      = "viewer@acme.test"
	testSeedPassword    = "test-seed-password-123"
)

type testApp struct {
	t      *testing.T
	pool   *pgxpool.Pool
	server *httptest.Server
	client *http.Client
	tokens map[string]string
}

type apiResponse struct {
	Status int
	Header http.Header
	Body   []byte
}

func (r apiResponse) String() string {
	return fmt.Sprintf("status=%d body=%s", r.Status, strings.TrimSpace(string(r.Body)))
}

func (r apiResponse) decode(t *testing.T, dst any) {
	t.Helper()
	if err := json.Unmarshal(r.Body, dst); err != nil {
		t.Fatalf("decode response: %v; %s", err, r)
	}
}

func newTestApp(t *testing.T) *testApp {
	t.Helper()

	pool := testutil.NewPostgres(t)
	seedCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := seed.Run(seedCtx, pool, testSeedPassword); err != nil {
		t.Fatalf("seed test database: %v", err)
	}

	handler := api.New(store.New(pool), api.Options{
		SessionTTL:   time.Hour,
		LoginLimiter: auth.NewLoginLimiter(5, 15*time.Minute),
		Logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	app := &testApp{
		t:      t,
		pool:   pool,
		server: server,
		client: &http.Client{Timeout: 10 * time.Second},
		tokens: make(map[string]string),
	}
	for _, email := range []string{userAdminNorthwind, userViewerNorthwind, userAdminAcme, userViewerAcme} {
		resp := app.request(http.MethodPost, "/api/v1/auth/login", "", map[string]string{
			"email":    email,
			"password": testSeedPassword,
		})
		requireStatus(t, resp, http.StatusOK)
		var login loginDTO
		resp.decode(t, &login)
		if login.Token == "" {
			t.Fatalf("login for %s returned an empty token", email)
		}
		app.tokens[email] = login.Token
	}
	return app
}

// do performs an HTTP request without touching testing.T, so it is safe to call from
// goroutines (used by the concurrent transition test).
func (a *testApp) do(method, path, token string, body any) (apiResponse, error) {
	var reader io.Reader
	switch value := body.(type) {
	case nil:
	case string:
		reader = strings.NewReader(value)
	case []byte:
		reader = bytes.NewReader(value)
	default:
		encoded, err := json.Marshal(value)
		if err != nil {
			return apiResponse{}, fmt.Errorf("encode request body: %w", err)
		}
		reader = bytes.NewReader(encoded)
	}

	req, err := http.NewRequestWithContext(context.Background(), method, a.server.URL+path, reader)
	if err != nil {
		return apiResponse{}, fmt.Errorf("create request: %w", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := a.client.Do(req)
	if err != nil {
		return apiResponse{}, fmt.Errorf("perform request: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return apiResponse{}, fmt.Errorf("read response: %w", err)
	}
	return apiResponse{Status: resp.StatusCode, Header: resp.Header.Clone(), Body: data}, nil
}

func (a *testApp) request(method, path, token string, body any) apiResponse {
	a.t.Helper()
	resp, err := a.do(method, path, token, body)
	if err != nil {
		a.t.Fatalf("%s %s: %v", method, path, err)
	}
	return resp
}

func (a *testApp) token(email string) string {
	a.t.Helper()
	token, ok := a.tokens[email]
	if !ok {
		a.t.Fatalf("no token stored for %s", email)
	}
	return token
}

func requireStatus(t *testing.T, resp apiResponse, want int) {
	t.Helper()
	if resp.Status != want {
		t.Fatalf("status = %d, want %d; %s", resp.Status, want, resp)
	}
}

type apiErrorBody struct {
	Code      string          `json:"code"`
	Message   string          `json:"message"`
	Details   json.RawMessage `json:"details"`
	RequestID string          `json:"request_id"`
}

type apiErrorEnvelope struct {
	Error apiErrorBody `json:"error"`
}

func requireAPIError(t *testing.T, resp apiResponse, wantStatus int, wantCode string) apiErrorBody {
	t.Helper()
	requireStatus(t, resp, wantStatus)
	var envelope apiErrorEnvelope
	resp.decode(t, &envelope)
	if envelope.Error.Code != wantCode {
		t.Fatalf("error code = %q, want %q; %s", envelope.Error.Code, wantCode, resp)
	}
	if envelope.Error.Message == "" {
		t.Fatalf("error message is empty; %s", resp)
	}
	if envelope.Error.RequestID == "" {
		t.Fatalf("error request_id is empty; %s", resp)
	}
	return envelope.Error
}

func decodeErrorDetails[T any](t *testing.T, body apiErrorBody) T {
	t.Helper()
	var details T
	if err := json.Unmarshal(body.Details, &details); err != nil {
		t.Fatalf("decode error details: %v; raw: %s", err, body.Details)
	}
	return details
}

// --- Response DTOs used by tests ---

type organizationDTO struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}

type userDTO struct {
	ID           string          `json:"id"`
	Email        string          `json:"email"`
	FullName     string          `json:"full_name"`
	Role         string          `json:"role"`
	Organization organizationDTO `json:"organization"`
}

type loginDTO struct {
	Token     string    `json:"token"`
	TokenType string    `json:"token_type"`
	ExpiresAt time.Time `json:"expires_at"`
	User      userDTO   `json:"user"`
}

type customerDTO struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Email     string    `json:"email"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type orderItemDTO struct {
	ID             string `json:"id"`
	Product        string `json:"product"`
	Quantity       int    `json:"quantity"`
	UnitPriceCents int64  `json:"unit_price_cents"`
	LineTotalCents int64  `json:"line_total_cents"`
}

type customerRefDTO struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

type orderDTO struct {
	ID         string         `json:"id"`
	Customer   customerRefDTO `json:"customer"`
	Status     string         `json:"status"`
	TotalCents int64          `json:"total_cents"`
	Items      []orderItemDTO `json:"items"`
	CreatedAt  time.Time      `json:"created_at"`
	UpdatedAt  time.Time      `json:"updated_at"`
}

type paginationDTO struct {
	Page       int   `json:"page"`
	PerPage    int   `json:"per_page"`
	Total      int64 `json:"total"`
	TotalPages int   `json:"total_pages"`
}

type customerPageDTO struct {
	Data       []customerDTO `json:"data"`
	Pagination paginationDTO `json:"pagination"`
}

type orderPageDTO struct {
	Data       []orderDTO    `json:"data"`
	Pagination paginationDTO `json:"pagination"`
}

type auditActorDTO struct {
	ID       string `json:"id"`
	Email    string `json:"email"`
	FullName string `json:"full_name"`
}

type auditEntryDTO struct {
	ID         int64         `json:"id"`
	Action     string        `json:"action"`
	FromStatus *string       `json:"from_status"`
	ToStatus   string        `json:"to_status"`
	Actor      auditActorDTO `json:"actor"`
	CreatedAt  time.Time     `json:"created_at"`
}

type auditPageDTO struct {
	Data []auditEntryDTO `json:"data"`
}

type itemInput struct {
	Product        string `json:"product"`
	Quantity       int    `json:"quantity"`
	UnitPriceCents int64  `json:"unit_price_cents"`
}

type createOrderInput struct {
	CustomerID string      `json:"customer_id"`
	Items      []itemInput `json:"items"`
}

// --- Convenience helpers built on the public HTTP API ---

func (a *testApp) listCustomers(email string) customerPageDTO {
	a.t.Helper()
	resp := a.request(http.MethodGet, "/api/v1/customers?per_page=100", a.token(email), nil)
	requireStatus(a.t, resp, http.StatusOK)
	var page customerPageDTO
	resp.decode(a.t, &page)
	return page
}

func (a *testApp) findCustomer(email, customerEmail string) customerDTO {
	a.t.Helper()
	for _, customer := range a.listCustomers(email).Data {
		if customer.Email == customerEmail {
			return customer
		}
	}
	a.t.Fatalf("customer %s not found in %s's organisation", customerEmail, email)
	return customerDTO{}
}

func (a *testApp) createCustomer(email, name, customerEmail string) customerDTO {
	a.t.Helper()
	resp := a.request(http.MethodPost, "/api/v1/customers", a.token(email), map[string]string{
		"name":  name,
		"email": customerEmail,
	})
	requireStatus(a.t, resp, http.StatusCreated)
	var customer customerDTO
	resp.decode(a.t, &customer)
	return customer
}

func (a *testApp) listOrders(email, query string) orderPageDTO {
	a.t.Helper()
	resp := a.request(http.MethodGet, "/api/v1/orders"+query, a.token(email), nil)
	requireStatus(a.t, resp, http.StatusOK)
	var page orderPageDTO
	resp.decode(a.t, &page)
	return page
}

func (a *testApp) createOrder(email, customerID string, items ...itemInput) orderDTO {
	a.t.Helper()
	resp := a.request(http.MethodPost, "/api/v1/orders", a.token(email), createOrderInput{
		CustomerID: customerID,
		Items:      items,
	})
	requireStatus(a.t, resp, http.StatusCreated)
	var order orderDTO
	resp.decode(a.t, &order)
	return order
}

func (a *testApp) getOrder(email, orderID string) orderDTO {
	a.t.Helper()
	resp := a.request(http.MethodGet, "/api/v1/orders/"+orderID, a.token(email), nil)
	requireStatus(a.t, resp, http.StatusOK)
	var order orderDTO
	resp.decode(a.t, &order)
	return order
}

func (a *testApp) transition(email, orderID, status string) apiResponse {
	a.t.Helper()
	return a.request(http.MethodPatch, "/api/v1/orders/"+orderID+"/status", a.token(email), map[string]string{
		"status": status,
	})
}

func (a *testApp) auditEntries(email, orderID string) []auditEntryDTO {
	a.t.Helper()
	resp := a.request(http.MethodGet, "/api/v1/orders/"+orderID+"/audit-logs", a.token(email), nil)
	requireStatus(a.t, resp, http.StatusOK)
	var page auditPageDTO
	resp.decode(a.t, &page)
	return page.Data
}
