package auth

import (
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/types"
	authpb "github.com/wujunhui99/agents_im_protocol/auth/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func authResp(result *authpb.AuthResponse) (*types.AuthResp, error) {
	if result == nil {
		return nil, apperror.Internal("auth rpc returned empty auth response")
	}
	return &types.AuthResp{
		Code:    string(apperror.CodeOK),
		Message: "ok",
		Data: types.AuthData{
			UserID: publicOrInternal(result.GetPublicUserId(), result.GetUserId()),
			// Deprecated alias：一个发布周期内让旧客户端仍能显示账号（值 = email）。
			Identifier:    result.GetEmail(),
			Email:         result.GetEmail(),
			DisplayName:   result.GetDisplayName(),
			Name:          result.GetName(),
			Gender:        result.GetGender(),
			BirthDate:     result.GetBirthDate(),
			Region:        result.GetRegion(),
			AccountType:   result.GetAccountType(),
			AvatarMediaID: publicOrInternal(result.GetPublicAvatarMediaId(), result.GetAvatarMediaId()),
			AvatarURL:     result.GetAvatarUrl(),
			Token:         result.GetToken(),
			ExpiresAt:     result.GetExpiresAt(),
		},
	}, nil
}

func publicOrInternal(public, internal string) string {
	if v := strings.TrimSpace(public); v != "" {
		return v
	}
	return strings.TrimSpace(internal)
}

func apiError(err error) error {
	if err == nil {
		return nil
	}
	if appErr := apperror.From(err); appErr.Code != apperror.CodeInternal || strings.HasPrefix(err.Error(), string(apperror.CodeInternal)+":") {
		return err
	}
	st, ok := status.FromError(err)
	if !ok {
		return err
	}
	switch st.Code() {
	case codes.InvalidArgument:
		return apperror.InvalidArgument(st.Message())
	case codes.Unauthenticated:
		return apperror.Unauthenticated(st.Message())
	case codes.PermissionDenied:
		return apperror.Forbidden(st.Message())
	case codes.NotFound:
		return apperror.NotFound(st.Message())
	case codes.AlreadyExists:
		return apperror.AlreadyExists(st.Message())
	case codes.FailedPrecondition:
		if rest, ok := strings.CutPrefix(st.Message(), string(apperror.CodePasskeyLastCredential)+": "); ok {
			return apperror.New(apperror.CodePasskeyLastCredential, rest)
		}
		return apperror.Internal("internal server error")
	case codes.ResourceExhausted:
		return apperror.RateLimited(st.Message())
	case codes.Unavailable:
		return apperror.ServiceUnavailable(st.Message())
	default:
		return apperror.Internal("internal server error")
	}
}
