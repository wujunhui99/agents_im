package subscriptionbff

import (
	"encoding/json"
	"net/http"
	"strings"
)

const codeServiceUnavailable = "SERVICE_UNAVAILABLE"

// upstreamError is an error already translated to the public {code,message}
// envelope with an explicit HTTP status (for example 402 from the payment
// provider).
type upstreamError struct {
	status  int
	code    string
	message string
	field   string
}

func (e *upstreamError) Error() string {
	return e.code + ": " + e.message
}

func newUpstreamUnavailable(message string) *upstreamError {
	return &upstreamError{
		status:  http.StatusServiceUnavailable,
		code:    codeServiceUnavailable,
		message: message,
	}
}

func writeUpstreamError(w http.ResponseWriter, e *upstreamError) {
	payload := struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Data    any    `json:"data"`
		Field   string `json:"field,omitempty"`
	}{
		Code:    e.code,
		Message: e.message,
		Data:    nil,
		Field:   e.field,
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(e.status)
	_ = json.NewEncoder(w).Encode(payload)
}

// mapUpstreamHTTPError translates an internal service error envelope. Provider
// payment errors (402) keep their status and code so the UI can tell a declined
// upgrade from a generic failure. 409 conflicts keep their domain code as well.
// Internal authentication failures and upstream 5xx are gateway-side failures
// and collapse into a generic 503 so an internal token/config problem never
// looks like an expired browser login, and upstream internals are never echoed.
func mapUpstreamHTTPError(status int, payload []byte, unavailableMessage string) *upstreamError {
	var envelope struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Field   string `json:"field"`
		} `json:"error"`
	}
	_ = json.Unmarshal(payload, &envelope)

	code := strings.TrimSpace(envelope.Error.Code)
	message := strings.TrimSpace(envelope.Error.Message)
	field := strings.TrimSpace(envelope.Error.Field)

	if status < http.StatusBadRequest || status == http.StatusUnauthorized ||
		status == http.StatusForbidden || status >= http.StatusInternalServerError {
		return newUpstreamUnavailable(unavailableMessage)
	}

	if code == "" {
		code = defaultUpstreamCode(status)
	}
	if message == "" {
		message = defaultUpstreamMessage(status)
	}
	return &upstreamError{
		status:  status,
		code:    code,
		message: message,
		field:   field,
	}
}

func defaultUpstreamCode(status int) string {
	switch status {
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity:
		return "INVALID_ARGUMENT"
	case http.StatusPaymentRequired:
		return "PAYMENT_REQUIRED"
	case http.StatusNotFound:
		return "NOT_FOUND"
	case http.StatusConflict:
		return "CONFLICT"
	case http.StatusTooManyRequests:
		return "RATE_LIMITED"
	default:
		return "INVALID_ARGUMENT"
	}
}

func defaultUpstreamMessage(status int) string {
	switch status {
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity:
		return "invalid request"
	case http.StatusPaymentRequired:
		return "payment required"
	case http.StatusNotFound:
		return "not found"
	case http.StatusConflict:
		return "conflict"
	case http.StatusTooManyRequests:
		return "too many requests"
	default:
		return "request failed"
	}
}
