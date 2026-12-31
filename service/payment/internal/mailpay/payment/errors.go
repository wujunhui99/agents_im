package payment

import (
	"fmt"
	"net/http"
)

// APIError is an expected, safe-to-return service error. Messages never contain
// provider payloads, tokens or buyer PII.
type APIError struct {
	Status  int
	Code    string
	Message string
	Field   string
}

func (e *APIError) Error() string {
	if e.Field != "" {
		return fmt.Sprintf("%s: %s", e.Code, e.Field)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func badRequest(code, field, message string) *APIError {
	return &APIError{Status: http.StatusBadRequest, Code: code, Message: message, Field: field}
}

func unavailable(message string) *APIError {
	return &APIError{Status: http.StatusServiceUnavailable, Code: "provider_unavailable", Message: message, Field: "provider"}
}
