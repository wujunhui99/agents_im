package logic

import (
	"errors"
	"testing"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/passkey"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Passkey 登录的所有失败原因必须映射成同一条 Unauthenticated，避免枚举账号/凭证。
func TestPasskeyLoginErrorsAreUniform(t *testing.T) {
	cases := []error{
		passkey.ErrIneligibleAccount,
		passkey.ErrVerification,
		passkey.ErrCloneDetected,
		passkey.ErrCredentialNotFound,
		passkey.ErrCeremonyNotFound,
	}
	for _, input := range cases {
		out := passkeyLoginError(input)
		st, ok := status.FromError(out)
		if !ok {
			t.Fatalf("%v: not a gRPC status", input)
		}
		if st.Code() != codes.Unauthenticated {
			t.Fatalf("%v: code = %v, want Unauthenticated", input, st.Code())
		}
		if st.Message() != passkeyFailMessage {
			t.Fatalf("%v: message = %q, want uniform %q", input, st.Message(), passkeyFailMessage)
		}
	}
}

func TestPasskeyLoginDisabledAndRateLimitedStayDistinguishable(t *testing.T) {
	disabled, _ := status.FromError(passkeyLoginError(passkey.ErrDisabled))
	if disabled.Code() != codes.Unavailable {
		t.Fatalf("disabled code = %v", disabled.Code())
	}
	limited, _ := status.FromError(passkeyLoginError(passkey.ErrRateLimited))
	if limited.Code() != codes.ResourceExhausted {
		t.Fatalf("rate limited code = %v", limited.Code())
	}
}

func TestPasskeyLastCredentialCodeSurvivesRPCBoundary(t *testing.T) {
	out := passkeyRegistrationError(passkey.ErrLastCredential)
	st, ok := status.FromError(out)
	if !ok || st.Code() != codes.FailedPrecondition {
		t.Fatalf("status = %v, ok=%v", st, ok)
	}
	restored := rpcerror.FromStatus(out)
	appErr := apperror.From(restored)
	if appErr.Code != apperror.CodePasskeyLastCredential {
		t.Fatalf("restored code = %q", appErr.Code)
	}
	if apperror.HTTPStatus(restored) != 409 {
		t.Fatalf("http status = %d", apperror.HTTPStatus(restored))
	}
}

func TestPasskeyManagementErrors(t *testing.T) {
	cases := []struct {
		input error
		code  codes.Code
	}{
		{passkey.ErrCredentialNotFound, codes.NotFound},
		{passkey.ErrVerification, codes.InvalidArgument},
		{passkey.ErrIneligibleAccount, codes.PermissionDenied},
		{passkey.ErrDisabled, codes.Unavailable},
		{passkey.ErrRateLimited, codes.ResourceExhausted},
	}
	for _, tc := range cases {
		st, _ := status.FromError(passkeyRegistrationError(tc.input))
		if st.Code() != tc.code {
			t.Fatalf("%v: code = %v, want %v", tc.input, st.Code(), tc.code)
		}
	}
	if apperror.From(passkeyLastCredentialError()).Code != apperror.CodePasskeyLastCredential {
		t.Fatal("last credential app error is not preserved")
	}
}

func passkeyLastCredentialError() error {
	return rpcerror.FromStatus(passkeyRegistrationError(passkey.ErrLastCredential))
}

func TestPasskeyLoginErrorKeepsInternalCauseHidden(t *testing.T) {
	out := passkeyLoginError(errors.New("database password leaked in message"))
	st, _ := status.FromError(out)
	if st.Code() != codes.Internal || st.Message() != "internal server error" {
		t.Fatalf("raw error leaked: %v %q", st.Code(), st.Message())
	}
}
