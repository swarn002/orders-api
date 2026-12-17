package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5/middleware"
)

const (
	maxRequestBodyBytes = 1 << 20 // 1 MiB
	defaultPageSize     = 20
	maxPageSize         = 100
	maxPageNumber       = 1_000_000
)

type errorEnvelope struct {
	Error errorBody `json:"error"`
}

type errorBody struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Details   any    `json:"details,omitempty"`
	RequestID string `json:"request_id,omitempty"`
}

type paginationResponse struct {
	Page       int   `json:"page"`
	PerPage    int   `json:"per_page"`
	Total      int64 `json:"total"`
	TotalPages int   `json:"total_pages"`
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	body, err := json.Marshal(payload)
	if err != nil {
		// All response types are plain structs with supported field types; this is a
		// programming error rather than something a client can trigger.
		http.Error(w, `{"error":{"code":"internal_error","message":"Failed to encode response."}}`, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(append(body, '\n'))
}

func writeError(w http.ResponseWriter, r *http.Request, status int, code, message string, details any) {
	writeJSON(w, status, errorEnvelope{Error: errorBody{
		Code:      code,
		Message:   message,
		Details:   details,
		RequestID: middleware.GetReqID(r.Context()),
	}})
}

func (s *server) internalError(w http.ResponseWriter, r *http.Request, err error) {
	s.logger.Error("request failed",
		"error", err,
		"request_id", middleware.GetReqID(r.Context()),
		"method", r.Method,
		"path", r.URL.Path,
	)
	writeError(w, r, http.StatusInternalServerError, "internal_error", "An unexpected error occurred.", nil)
}

// decodeJSON reads exactly one JSON object, rejects unknown fields and caps body size.
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(dst); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("request body must contain a single JSON object")
		}
		return err
	}
	return nil
}

func handleDecodeError(w http.ResponseWriter, r *http.Request, err error) {
	var maxBytesErr *http.MaxBytesError
	if errors.As(err, &maxBytesErr) {
		writeError(w, r, http.StatusRequestEntityTooLarge, "payload_too_large", "Request body is too large.", nil)
		return
	}
	writeError(w, r, http.StatusBadRequest, "invalid_json",
		fmt.Sprintf("Request body must be a single valid JSON object: %v", err), nil)
}

func parsePagination(r *http.Request) (page, perPage, offset int, err error) {
	page = 1
	perPage = defaultPageSize

	if raw := strings.TrimSpace(r.URL.Query().Get("page")); raw != "" {
		page, err = strconv.Atoi(raw)
		if err != nil || page < 1 || page > maxPageNumber {
			return 0, 0, 0, fmt.Errorf("page must be an integer between 1 and %d", maxPageNumber)
		}
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("per_page")); raw != "" {
		perPage, err = strconv.Atoi(raw)
		if err != nil || perPage < 1 || perPage > maxPageSize {
			return 0, 0, 0, fmt.Errorf("per_page must be an integer between 1 and %d", maxPageSize)
		}
	}
	return page, perPage, (page - 1) * perPage, nil
}

func newPagination(page, perPage int, total int64) paginationResponse {
	totalPages := 0
	if total > 0 {
		totalPages = int((total + int64(perPage) - 1) / int64(perPage))
	}
	return paginationResponse{Page: page, PerPage: perPage, Total: total, TotalPages: totalPages}
}

// validUUID accepts canonical hyphenated UUIDs in either case.
func validUUID(value string) bool {
	if len(value) != 36 {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
				return false
			}
		}
	}
	return true
}

// clientIP deliberately ignores forwarding headers because the API is deployed without
// a trusted reverse proxy in this project. Ports are stripped so all clients on one
// host share a login rate-limit bucket for a given account.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err != nil {
		return strings.TrimSpace(r.RemoteAddr)
	}
	return host
}
