package api

import (
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"unicode/utf8"
)

const (
	maxNameLength     = 200
	maxEmailLength    = 254
	maxOrderItems     = 100
	maxItemQuantity   = 1_000_000
	maxUnitPriceCents = 1_000_000_000 // 10,000,000.00 in major units
	maxProductLength  = 200
)

type validationErrors map[string]string

func (v validationErrors) add(field, message string) {
	if _, exists := v[field]; !exists {
		v[field] = message
	}
}

func normalizeName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", errors.New("is required")
	}
	if utf8.RuneCountInString(name) > maxNameLength {
		return "", fmt.Errorf("must be at most %d characters", maxNameLength)
	}
	return name, nil
}

func normalizeEmail(raw string) (string, error) {
	email := strings.ToLower(strings.TrimSpace(raw))
	if email == "" {
		return "", errors.New("is required")
	}
	if len(email) > maxEmailLength {
		return "", fmt.Errorf("must be at most %d characters", maxEmailLength)
	}
	if strings.ContainsAny(email, " \t\r\n") {
		return "", errors.New("must be a valid email address")
	}
	parsed, err := mail.ParseAddress(email)
	if err != nil || parsed.Address != email {
		return "", errors.New("must be a valid email address")
	}
	at := strings.LastIndexByte(email, '@')
	if at <= 0 || at == len(email)-1 {
		return "", errors.New("must be a valid email address")
	}
	domainPart := email[at+1:]
	if !strings.Contains(domainPart, ".") ||
		strings.HasPrefix(domainPart, ".") ||
		strings.HasSuffix(domainPart, ".") ||
		strings.Contains(domainPart, "..") {
		return "", errors.New("must be a valid email address")
	}
	return email, nil
}
