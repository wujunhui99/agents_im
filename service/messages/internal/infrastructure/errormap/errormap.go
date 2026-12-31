// Package errormap translates infrastructure errors into the domain error
// taxonomy. It is the only place that knows both worlds, keeping apperror (a
// transport-oriented package) out of the application and domain layers.
package errormap

import (
	"errors"

	"github.com/wujunhui99/agents_im/pkg/apperror"

	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
	msgmodel "github.com/wujunhui99/agents_im/service/messages/internal/model"
)

// FromStorageError classifies a storage error:
//   - the goctl "not found" sentinel becomes domain ErrNotFound;
//   - an apperror keeps its class and message (the batcher uses AlreadyExists
//     for an idempotency conflict);
//   - anything else is wrapped as an internal failure with the original cause,
//     so the transport layer still degrades it to "internal server error" while
//     the trace-id interceptor can log the root cause.
func FromStorageError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, msgmodel.ErrNotFound) {
		return domainerrors.ErrNotFound
	}
	var appErr *apperror.Error
	if errors.As(err, &appErr) {
		return FromAppError(appErr)
	}
	return domainerrors.InternalWithCause(err)
}

// FromAppError converts a transport/legacy error to a domain error, preserving
// the class and message so the wire contract is unchanged.
func FromAppError(err error) error {
	if err == nil {
		return nil
	}
	var appErr *apperror.Error
	if !errors.As(err, &appErr) {
		return domainerrors.InternalWithCause(err)
	}
	switch appErr.Code {
	case apperror.CodeInvalidArgument:
		return domainerrors.InvalidArgument(appErr.Message)
	case apperror.CodeUnauthenticated:
		return domainerrors.Unauthenticated(appErr.Message)
	case apperror.CodeForbidden:
		return domainerrors.Forbidden(appErr.Message)
	case apperror.CodeNotFound:
		return domainerrors.NotFound(appErr.Message)
	case apperror.CodeAlreadyExists:
		return domainerrors.AlreadyExists(appErr.Message)
	case apperror.CodeRateLimited:
		return domainerrors.RateLimited(appErr.Message)
	case apperror.CodeServiceUnavailable:
		return domainerrors.Unavailable(appErr.Message)
	case apperror.CodeInternal:
		return domainerrors.Internal(appErr.Message)
	default:
		return domainerrors.Internal(appErr.Message)
	}
}
