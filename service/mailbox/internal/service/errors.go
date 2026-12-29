package service

import "fmt"

// Code is the stable machine-readable error code returned by the HTTP API.
type Code string

const (
	CodeInvalidArgument Code = "INVALID_ARGUMENT"
	CodeUnauthenticated Code = "UNAUTHENTICATED"
	CodeNotFound        Code = "NOT_FOUND"
	CodeAlreadyExists   Code = "ALREADY_EXISTS"
	CodeQuotaExceeded   Code = "QUOTA_EXCEEDED"
	CodeInternal        Code = "INTERNAL"
)

// Error is a domain/use-case error. HTTP adapters translate it to the unified
// JSON error envelope; storage errors stay plain wrapped errors.
type Error struct {
	Code    Code
	Message string
	Field   string
}

func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.Field != "" {
		return fmt.Sprintf("%s: %s (field %s)", e.Code, e.Message, e.Field)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func invalidArgument(field, message string) error {
	return &Error{Code: CodeInvalidArgument, Message: message, Field: field}
}

func notFound(message string) error {
	return &Error{Code: CodeNotFound, Message: message}
}

func alreadyExists(field, message string) error {
	return &Error{Code: CodeAlreadyExists, Message: message, Field: field}
}

func quotaExceeded(field, message string) error {
	return &Error{Code: CodeQuotaExceeded, Message: message, Field: field}
}
