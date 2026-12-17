package api

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/swarn002/orders-api/internal/store"
)

type createCustomerRequest struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

type updateCustomerRequest struct {
	Name  *string `json:"name"`
	Email *string `json:"email"`
}

func (s *server) handleListCustomers(w http.ResponseWriter, r *http.Request) {
	principal, _ := principalFromContext(r.Context())
	page, perPage, offset, err := parsePagination(r)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_pagination", err.Error(), nil)
		return
	}

	customers, total, err := s.store.ListCustomers(r.Context(), principal.OrganizationID, perPage, offset)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"data":       customers,
		"pagination": newPagination(page, perPage, total),
	})
}

func (s *server) handleCreateCustomer(w http.ResponseWriter, r *http.Request) {
	principal, _ := principalFromContext(r.Context())

	var req createCustomerRequest
	if err := decodeJSON(w, r, &req); err != nil {
		handleDecodeError(w, r, err)
		return
	}

	details := validationErrors{}
	name, err := normalizeName(req.Name)
	if err != nil {
		details.add("name", err.Error())
	}
	email, err := normalizeEmail(req.Email)
	if err != nil {
		details.add("email", err.Error())
	}
	if len(details) > 0 {
		writeError(w, r, http.StatusBadRequest, "validation_error", "Request validation failed.", details)
		return
	}

	customer, err := s.store.CreateCustomer(r.Context(), principal.OrganizationID, name, email)
	if errors.Is(err, store.ErrConflict) {
		writeError(w, r, http.StatusConflict, "customer_email_exists",
			"A customer with this email already exists in your organisation.", nil)
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}

	w.Header().Set("Location", "/api/v1/customers/"+customer.ID)
	writeJSON(w, http.StatusCreated, customer)
}

func (s *server) handleGetCustomer(w http.ResponseWriter, r *http.Request) {
	principal, _ := principalFromContext(r.Context())
	customerID := chi.URLParam(r, "customerID")
	if !validUUID(customerID) {
		writeError(w, r, http.StatusBadRequest, "invalid_id", "Customer ID must be a valid UUID.", nil)
		return
	}

	customer, err := s.store.GetCustomer(r.Context(), principal.OrganizationID, customerID)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, r, http.StatusNotFound, "not_found", "Customer not found.", nil)
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, customer)
}

func (s *server) handleUpdateCustomer(w http.ResponseWriter, r *http.Request) {
	principal, _ := principalFromContext(r.Context())
	customerID := chi.URLParam(r, "customerID")
	if !validUUID(customerID) {
		writeError(w, r, http.StatusBadRequest, "invalid_id", "Customer ID must be a valid UUID.", nil)
		return
	}

	var req updateCustomerRequest
	if err := decodeJSON(w, r, &req); err != nil {
		handleDecodeError(w, r, err)
		return
	}
	if req.Name == nil && req.Email == nil {
		writeError(w, r, http.StatusBadRequest, "validation_error", "Request validation failed.",
			validationErrors{"body": "at least one of name or email is required"})
		return
	}

	details := validationErrors{}
	var nameArg, emailArg *string
	if req.Name != nil {
		name, err := normalizeName(*req.Name)
		if err != nil {
			details.add("name", err.Error())
		} else {
			nameArg = &name
		}
	}
	if req.Email != nil {
		email, err := normalizeEmail(*req.Email)
		if err != nil {
			details.add("email", err.Error())
		} else {
			emailArg = &email
		}
	}
	if len(details) > 0 {
		writeError(w, r, http.StatusBadRequest, "validation_error", "Request validation failed.", details)
		return
	}

	customer, err := s.store.UpdateCustomer(r.Context(), principal.OrganizationID, customerID, nameArg, emailArg)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, r, http.StatusNotFound, "not_found", "Customer not found.", nil)
	case errors.Is(err, store.ErrConflict):
		writeError(w, r, http.StatusConflict, "customer_email_exists",
			"A customer with this email already exists in your organisation.", nil)
	case err != nil:
		s.internalError(w, r, err)
	default:
		writeJSON(w, http.StatusOK, customer)
	}
}

func (s *server) handleDeleteCustomer(w http.ResponseWriter, r *http.Request) {
	principal, _ := principalFromContext(r.Context())
	customerID := chi.URLParam(r, "customerID")
	if !validUUID(customerID) {
		writeError(w, r, http.StatusBadRequest, "invalid_id", "Customer ID must be a valid UUID.", nil)
		return
	}

	err := s.store.DeleteCustomer(r.Context(), principal.OrganizationID, customerID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, r, http.StatusNotFound, "not_found", "Customer not found.", nil)
	case errors.Is(err, store.ErrInUse):
		writeError(w, r, http.StatusConflict, "customer_in_use", "Customer has orders and cannot be deleted.", nil)
	case err != nil:
		s.internalError(w, r, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
