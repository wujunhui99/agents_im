package apperror

import (
	"errors"
	"net/http"
)

type Code string

const (
	CodeOK              Code = "OK"
	CodeInvalidArgument Code = "INVALID_ARGUMENT"
	CodeUnauthenticated Code = "UNAUTHENTICATED"
	CodeForbidden       Code = "FORBIDDEN"
	CodeNotFound        Code = "NOT_FOUND"
	CodeAlreadyExists   Code = "ALREADY_EXISTS"
	// CodeOrgMemberLimitReached is a domain-specific conflict: the organization
	// is at max_members. It is distinct from ALREADY_EXISTS so clients can show
	// "组织成员已满" instead of a generic duplicate error.
	CodeOrgMemberLimitReached Code = "ORG_MEMBER_LIMIT_REACHED"
	CodeRateLimited           Code = "RATE_LIMITED"
	// CodeInsufficientCredit is a spend/revoke that would take an account's
	// available balance below zero. It is distinct from a generic conflict so
	// clients can surface "余额不足" without string matching.
	CodeInsufficientCredit Code = "INSUFFICIENT_CREDIT"
	CodeServiceUnavailable Code = "SERVICE_UNAVAILABLE"
	CodeInternal           Code = "INTERNAL"
)

type Error struct {
	Code    Code
	Message string
}

func (e *Error) Error() string {
	return string(e.Code) + ": " + e.Message
}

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

// OrgMemberLimitReached reports that an organization reached its member cap.
func OrgMemberLimitReached(message string) *Error {
	return New(CodeOrgMemberLimitReached, message)
}

// InsufficientCredit reports that a credit debit exceeds the available balance.
func InsufficientCredit(message string) *Error {
	return New(CodeInsufficientCredit, message)
}

func RateLimited(message string) *Error {
	return New(CodeRateLimited, message)
}

func ServiceUnavailable(message string) *Error {
	return New(CodeServiceUnavailable, message)
}

func Internal(message string) *Error {
	return New(CodeInternal, message)
}

func From(err error) *Error {
	if err == nil {
		return nil
	}

	var appErr *Error
	if errors.As(err, &appErr) {
		return appErr
	}

	return Internal("internal server error")
}

func HTTPStatus(err error) int {
	appErr := From(err)
	if appErr == nil {
		return http.StatusOK
	}

	switch appErr.Code {
	case CodeInvalidArgument:
		return http.StatusBadRequest
	case CodeUnauthenticated:
		return http.StatusUnauthorized
	case CodeForbidden:
		return http.StatusForbidden
	case CodeNotFound:
		return http.StatusNotFound
	case CodeAlreadyExists, CodeOrgMemberLimitReached, CodeInsufficientCredit:
		return http.StatusConflict
	case CodeRateLimited:
		return http.StatusTooManyRequests
	case CodeServiceUnavailable:
		return http.StatusServiceUnavailable
	default:
		return http.StatusInternalServerError
	}
}
