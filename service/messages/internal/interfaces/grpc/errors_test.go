package grpcapi_test

import (
	"errors"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/wujunhui99/agents_im/pkg/apperror"

	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
	grpcapi "github.com/wujunhui99/agents_im/service/messages/internal/interfaces/grpc"
)

// TestMapErrorPreservesContract pins the domain → gRPC mapping: codes and
// messages must stay identical to the pre-DDD apperror path.
func TestMapErrorPreservesContract(t *testing.T) {
	cases := []struct {
		name    string
		err     error
		code    codes.Code
		message string
	}{
		{name: "invalid argument", err: domainerrors.InvalidArgument("content is required"), code: codes.InvalidArgument, message: "content is required"},
		{name: "forbidden", err: domainerrors.Forbidden("single chat requires friendship"), code: codes.PermissionDenied, message: "single chat requires friendship"},
		{name: "not found", err: domainerrors.NotFound("conversation not found"), code: codes.NotFound, message: "conversation not found"},
		{name: "idempotency conflict", err: domainerrors.ErrIdempotentConflict, code: codes.AlreadyExists, message: "idempotency conflict"},
		{name: "unavailable", err: domainerrors.Unavailable("message pipeline is saturated, retry later"), code: codes.Unavailable, message: "message pipeline is saturated, retry later"},
		{name: "not implemented", err: domainerrors.NotImplemented("RevokeMessage"), code: codes.Unimplemented, message: "RevokeMessage"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			mapped := grpcapi.MapError(testCase.err)
			st, _ := status.FromError(mapped)
			if st.Code() != testCase.code {
				t.Fatalf("code = %v, want %v", st.Code(), testCase.code)
			}
			if st.Message() != testCase.message {
				t.Fatalf("message = %q, want %q", st.Message(), testCase.message)
			}
		})
	}
}

// TestMapErrorHidesInternalCause keeps the #628/#630 behaviour: an unexpected
// infrastructure failure is client-generic but the cause survives server-side.
func TestMapErrorHidesInternalCause(t *testing.T) {
	cause := errors.New("connection reset by peer")
	mapped := grpcapi.MapError(domainerrors.InternalWithCause(cause))
	st, _ := status.FromError(mapped)
	if st.Code() != codes.Internal {
		t.Fatalf("code = %v, want Internal", st.Code())
	}
	if st.Message() != "internal server error" {
		t.Fatalf("message = %q, want the generic internal message", st.Message())
	}
	if !errors.Is(mapped, cause) {
		t.Fatal("the mapped error must keep the cause for the trace-id interceptor")
	}
}

func TestMapErrorPassesThroughAppError(t *testing.T) {
	mapped := grpcapi.MapError(apperror.Forbidden("caller is not a conversation participant"))
	st, _ := status.FromError(mapped)
	if st.Code() != codes.PermissionDenied || st.Message() != "caller is not a conversation participant" {
		t.Fatalf("mapped = %v/%q", st.Code(), st.Message())
	}

	if grpcapi.MapError(nil) != nil {
		t.Fatal("nil must map to nil")
	}
}
