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
	// CodePasskeyLastCredential 表示撤销会删除账号最后一种登录方式。
	CodePasskeyLastCredential Code = "PASSKEY_LAST_CREDENTIAL"
	// CodeInsufficientCredit is a spend/revoke that would take an account's
	// available balance below zero. It is distinct from a generic conflict so
	// clients can surface "余额不足" without string matching.
	CodeInsufficientCredit Code = "INSUFFICIENT_CREDIT"
	// CodeAgentQuotaExceeded is returned when an owner already owns the maximum
	// number of free Agent identities and tries to provision another one.
	// The field is "quota" so clients can render the stable limit error.
	CodeAgentQuotaExceeded Code = "AGENT_QUOTA_EXCEEDED"
	CodeServiceUnavailable Code = "SERVICE_UNAVAILABLE"
	CodeInternal           Code = "INTERNAL"
)

type Error struct {
	Code    Code
	Message string
	// Field names the request field the error is about, when the caller can
	// point at one (e.g. "conversation_id"). It is excluded from Error() so the
	// wire text stays "<CODE>: <message>" for existing clients.
	Field string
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

// InvalidArgumentField is InvalidArgument with the offending request field, so
// structured tool errors can carry {code,message,field}. The argument order is
// (message, field) to match the other constructors.
func InvalidArgumentField(message, field string) *Error {
	return New(CodeInvalidArgument, message).WithField(field)
}

// WithField returns the same error with its field set (chainable).
func (e *Error) WithField(field string) *Error {
	if e != nil {
		e.Field = field
	}
	return e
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

// AgentQuotaExceeded reports that the human owner reached the free Agent quota.
func AgentQuotaExceeded(message string) *Error {
	return New(CodeAgentQuotaExceeded, message).WithField("quota")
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
	case CodeAlreadyExists, CodeOrgMemberLimitReached, CodeInsufficientCredit, CodeAgentQuotaExceeded:
		return http.StatusConflict
	case CodeRateLimited:
		return http.StatusTooManyRequests
	case CodePasskeyLastCredential:
		return http.StatusConflict
	case CodeServiceUnavailable:
		return http.StatusServiceUnavailable
	default:
		return http.StatusInternalServerError
	}
}
