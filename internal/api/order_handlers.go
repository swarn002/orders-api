package api

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/swarn002/orders-api/internal/domain"
	"github.com/swarn002/orders-api/internal/store"
)

type createOrderRequest struct {
	CustomerID string                   `json:"customer_id"`
	Items      []createOrderItemRequest `json:"items"`
}

type createOrderItemRequest struct {
	Product        string `json:"product"`
	Quantity       *int   `json:"quantity"`
	UnitPriceCents *int64 `json:"unit_price_cents"`
}

type transitionOrderRequest struct {
	Status string `json:"status"`
}

func (s *server) handleCreateOrder(w http.ResponseWriter, r *http.Request) {
	principal, _ := principalFromContext(r.Context())

	var req createOrderRequest
	if err := decodeJSON(w, r, &req); err != nil {
		handleDecodeError(w, r, err)
		return
	}

	details := validationErrors{}
	customerID := strings.TrimSpace(req.CustomerID)
	switch {
	case customerID == "":
		details.add("customer_id", "is required")
	case !validUUID(customerID):
		details.add("customer_id", "must be a valid UUID")
	}

	if len(req.Items) == 0 {
		details.add("items", "at least one line item is required")
	} else if len(req.Items) > maxOrderItems {
		details.add("items", fmt.Sprintf("must contain at most %d line items", maxOrderItems))
	}

	items := make([]store.NewOrderItem, 0, len(req.Items))
	for i, item := range req.Items {
		prefix := fmt.Sprintf("items[%d]", i)

		product := strings.TrimSpace(item.Product)
		switch {
		case product == "":
			details.add(prefix+".product", "is required")
		case utf8.RuneCountInString(product) > maxProductLength:
			details.add(prefix+".product", fmt.Sprintf("must be at most %d characters", maxProductLength))
		}

		var quantity int
		switch {
		case item.Quantity == nil:
			details.add(prefix+".quantity", "is required")
		case *item.Quantity < 1 || *item.Quantity > maxItemQuantity:
			details.add(prefix+".quantity", fmt.Sprintf("must be between 1 and %d", maxItemQuantity))
		default:
			quantity = *item.Quantity
		}

		var unitPrice int64
		switch {
		case item.UnitPriceCents == nil:
			details.add(prefix+".unit_price_cents", "is required")
		case *item.UnitPriceCents < 0 || *item.UnitPriceCents > maxUnitPriceCents:
			details.add(prefix+".unit_price_cents", fmt.Sprintf("must be between 0 and %d", maxUnitPriceCents))
		default:
			unitPrice = *item.UnitPriceCents
		}

		items = append(items, store.NewOrderItem{
			Product:        product,
			Quantity:       quantity,
			UnitPriceCents: unitPrice,
		})
	}
	if len(details) > 0 {
		writeError(w, r, http.StatusBadRequest, "validation_error", "Request validation failed.", details)
		return
	}

	order, err := s.store.CreateOrder(r.Context(), principal.OrganizationID, principal.ID, customerID, items)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, r, http.StatusNotFound, "customer_not_found", "Customer not found.", nil)
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}

	w.Header().Set("Location", "/api/v1/orders/"+order.ID)
	writeJSON(w, http.StatusCreated, order)
}

func (s *server) handleListOrders(w http.ResponseWriter, r *http.Request) {
	principal, _ := principalFromContext(r.Context())
	page, perPage, offset, err := parsePagination(r)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_pagination", err.Error(), nil)
		return
	}

	filter := store.OrderFilter{Limit: perPage, Offset: offset}
	if raw := strings.TrimSpace(r.URL.Query().Get("status")); raw != "" {
		status, err := domain.ParseStatus(raw)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "invalid_status", "Invalid status filter.",
				map[string]any{"allowed_statuses": domain.AllStatuses()})
			return
		}
		filter.Status = &status
	}

	orders, total, err := s.store.ListOrders(r.Context(), principal.OrganizationID, filter)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"data":       orders,
		"pagination": newPagination(page, perPage, total),
	})
}

func (s *server) handleGetOrder(w http.ResponseWriter, r *http.Request) {
	principal, _ := principalFromContext(r.Context())
	orderID := chi.URLParam(r, "orderID")
	if !validUUID(orderID) {
		writeError(w, r, http.StatusBadRequest, "invalid_id", "Order ID must be a valid UUID.", nil)
		return
	}

	order, err := s.store.GetOrder(r.Context(), principal.OrganizationID, orderID)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, r, http.StatusNotFound, "not_found", "Order not found.", nil)
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, order)
}

func (s *server) handleTransitionOrder(w http.ResponseWriter, r *http.Request) {
	principal, _ := principalFromContext(r.Context())
	orderID := chi.URLParam(r, "orderID")
	if !validUUID(orderID) {
		writeError(w, r, http.StatusBadRequest, "invalid_id", "Order ID must be a valid UUID.", nil)
		return
	}

	var req transitionOrderRequest
	if err := decodeJSON(w, r, &req); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	next, err := domain.ParseStatus(req.Status)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_status", "Invalid order status.",
			map[string]any{"allowed_statuses": domain.AllStatuses()})
		return
	}

	order, err := s.store.TransitionOrder(
		r.Context(), principal.OrganizationID, orderID, principal.ID, principal.Role, next,
	)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, r, http.StatusNotFound, "not_found", "Order not found.", nil)
		return
	}
	var transitionErr *domain.TransitionError
	if errors.As(err, &transitionErr) {
		if errors.Is(err, domain.ErrForbidden) {
			writeError(w, r, http.StatusForbidden, "forbidden",
				"Your role is not allowed to change order status.", nil)
			return
		}
		writeError(w, r, http.StatusConflict, "invalid_transition",
			fmt.Sprintf("Cannot move order from %s to %s.", transitionErr.From, transitionErr.To),
			map[string]any{
				"current_status":   transitionErr.From,
				"requested_status": transitionErr.To,
				"allowed_next":     domain.NextStatuses(transitionErr.From),
			})
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, order)
}

func (s *server) handleListOrderAuditLogs(w http.ResponseWriter, r *http.Request) {
	principal, _ := principalFromContext(r.Context())
	orderID := chi.URLParam(r, "orderID")
	if !validUUID(orderID) {
		writeError(w, r, http.StatusBadRequest, "invalid_id", "Order ID must be a valid UUID.", nil)
		return
	}

	entries, err := s.store.ListOrderAuditLogs(r.Context(), principal.OrganizationID, orderID)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, r, http.StatusNotFound, "not_found", "Order not found.", nil)
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": entries})
}
