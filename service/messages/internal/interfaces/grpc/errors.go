// Package grpcapi is the messages context's gRPC adapter surface: the mapping
// from domain/application failures back to the transport error contract.
package grpcapi

import (
	"errors"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"

	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
)

// MapError converts any error crossing the gRPC boundary:
//   - a domain error keeps its class and message, so codes and messages are
//     identical to the pre-DDD implementation;
//   - an internal with a cause is handed to rpcerror as the bare cause, which
//     hides it from clients ("internal server error") while the trace-id
//     interceptor still logs it;
//   - anything else (apperror from an ACL client, raw storage error) is left to
//     rpcerror exactly as before.
func MapError(err error) error {
	if err == nil {
		return nil
	}
	var domainErr *domainerrors.Error
	if !errors.As(err, &domainErr) || domainErr == nil {
		return rpcerror.ToStatus(err)
	}
	switch domainErr.Code {
	case domainerrors.CodeInvalidArgument:
		return rpcerror.ToStatus(apperror.InvalidArgument(domainErr.Message))
	case domainerrors.CodeUnauthenticated:
		return rpcerror.ToStatus(apperror.Unauthenticated(domainErr.Message))
	case domainerrors.CodeForbidden:
		return rpcerror.ToStatus(apperror.Forbidden(domainErr.Message))
	case domainerrors.CodeNotFound:
		return rpcerror.ToStatus(apperror.NotFound(domainErr.Message))
	case domainerrors.CodeAlreadyExists:
		return rpcerror.ToStatus(apperror.AlreadyExists(domainErr.Message))
	case domainerrors.CodeRateLimited:
		return rpcerror.ToStatus(apperror.RateLimited(domainErr.Message))
	case domainerrors.CodeUnavailable:
		return rpcerror.ToStatus(apperror.ServiceUnavailable(domainErr.Message))
	case domainerrors.CodeNotImplemented:
		return status.Error(codes.Unimplemented, domainErr.Message)
	case domainerrors.CodeInternal:
		if cause := domainErr.Cause(); cause != nil {
			return rpcerror.ToStatus(cause)
		}
		return rpcerror.ToStatus(apperror.Internal(domainErr.Message))
	default:
		return rpcerror.ToStatus(apperror.Internal(domainErr.Message))
	}
}
