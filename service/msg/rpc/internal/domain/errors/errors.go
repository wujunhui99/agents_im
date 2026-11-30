// Package errors is the messages context's domain error taxonomy.
//
// The domain (and the application layer above it) never imports transport
// packages: no gRPC status, no go-zero/apperror. Failures are expressed as an
// *Error carrying a domain Code plus the exact human-readable message the
// existing API contract exposes. The gRPC adapter (interfaces/grpc) maps the
// Code back to apperror/rpcerror, so protobuf error codes and messages stay
// byte-for-byte identical to the pre-DDD implementation.
package errors

import "errors"

// Code is the transport-neutral failure class.
type Code string

const (
	CodeInvalidArgument Code = "invalid_argument"
	CodeUnauthenticated Code = "unauthenticated"
	CodeForbidden       Code = "forbidden"
	CodeNotFound        Code = "not_found"
	CodeAlreadyExists   Code = "already_exists"
	CodeRateLimited     Code = "rate_limited"
	CodeUnavailable     Code = "unavailable"
	CodeNotImplemented  Code = "not_implemented"
	CodeInternal        Code = "internal"
)

// Error is a domain failure. Message is safe to surface to the caller; cause is
// the server-side root cause and is never sent over the wire (the gRPC mapper
// hands it to rpcerror, which keeps it for the trace-id error interceptor).
type Error struct {
	Code    Code
	Message string
	cause   error
}

// New builds a domain error.
func New(code Code, message string) *Error {
	return &Error{Code: code, Message: message}
}

func InvalidArgument(message string) *Error {
	return New(CodeInvalidArgument, message)
}

func Unauthenticated(message string) *Error {
	return New(CodeUnauthenticated, message)
}

func Forbidden(message string) *Error {
	return New(CodeForbidden, message)
}

func NotFound(message string) *Error {
	return New(CodeNotFound, message)
}

func AlreadyExists(message string) *Error {
	return New(CodeAlreadyExists, message)
}

func RateLimited(message string) *Error {
	return New(CodeRateLimited, message)
}

func Unavailable(message string) *Error {
	return New(CodeUnavailable, message)
}

func NotImplemented(message string) *Error {
	return New(CodeNotImplemented, message)
}

func Internal(message string) *Error {
	return New(CodeInternal, message)
}

// InternalWithCause wraps an infrastructure failure. Message stays empty so
// Error() reports the cause server-side, while the gRPC mapper degrades it to
// the generic "internal server error" exactly like the pre-DDD code did for a
// non-apperror error.
func InternalWithCause(cause error) *Error {
	return &Error{Code: CodeInternal, cause: cause}
}

// Cause returns the wrapped root cause (nil when there is none).
func (e *Error) Cause() error {
	if e == nil {
		return nil
	}
	return e.cause
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return e.Message
	}
	if e.cause != nil {
		return e.cause.Error()
	}
	return string(e.Code)
}

func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.cause
}

// Is matches by Code, and additionally by Message when the target names one.
// That lets call sites use the sentinels below (ErrNotFound, ...) or a specific
// error value (ErrIdempotentConflict) with the standard errors.Is.
func (e *Error) Is(target error) bool {
	var targetErr *Error
	if !errors.As(target, &targetErr) {
		return false
	}
	if targetErr == nil || e.Code != targetErr.Code {
		return false
	}
	return targetErr.Message == "" || e.Message == targetErr.Message
}

// Sentinels for call sites that only care about the failure class. They carry
// no message, so Is() matches any error of the same code.
var (
	ErrNotFound           = &Error{Code: CodeNotFound}
	ErrForbidden          = &Error{Code: CodeForbidden}
	ErrAlreadyExists      = &Error{Code: CodeAlreadyExists}
	ErrInvalidArgument    = &Error{Code: CodeInvalidArgument}
	ErrIdempotentConflict = &Error{Code: CodeAlreadyExists, Message: "idempotency conflict"}
)

// CodeOf returns the domain code of err, defaulting to CodeInternal for plain
// errors (which is how the transport layer treats unknown failures).
func CodeOf(err error) Code {
	var domainErr *Error
	if errors.As(err, &domainErr) && domainErr != nil {
		return domainErr.Code
	}
	return CodeInternal
}

// IsNotFound reports whether err is a domain not-found failure.
func IsNotFound(err error) bool { return errors.Is(err, ErrNotFound) }

// IsForbidden reports whether err is a domain forbidden failure.
func IsForbidden(err error) bool { return errors.Is(err, ErrForbidden) }
