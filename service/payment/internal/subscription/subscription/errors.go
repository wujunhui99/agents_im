package subscription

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

func unauthorized(code, message string) *APIError {
	return &APIError{Status: http.StatusUnauthorized, Code: code, Message: message}
}

func conflict(code, message string) *APIError {
	return &APIError{Status: http.StatusConflict, Code: code, Message: message}
}

func notFound(code, message string) *APIError {
	return &APIError{Status: http.StatusNotFound, Code: code, Message: message}
}

func paymentDeclined() *APIError {
	return &APIError{Status: http.StatusPaymentRequired, Code: "payment_declined", Message: "payment was declined"}
}

func badGateway(code, message string) *APIError {
	return &APIError{Status: http.StatusBadGateway, Code: code, Message: message}
}

func serviceUnavailable(code, message string) *APIError {
	return &APIError{Status: http.StatusServiceUnavailable, Code: code, Message: message}
}

func internalError() *APIError {
	return &APIError{Status: http.StatusInternalServerError, Code: "internal_error", Message: "internal server error"}
}
