package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/auth/token"
	sharemodel "github.com/wujunhui99/agents_im/pkg/model"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/svc"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	auth "github.com/wujunhui99/agents_im_protocol/auth/v1"
)

// issueToken 签发 JWT、写活跃会话，并用 user 域 返回的资料拼装 AuthResponse。
func issueToken(ctx context.Context, svcCtx *svc.ServiceContext, user *userclient.UserEntity, device string, loginIP string) (*auth.AuthResponse, error) {
	accountType, ok := sharemodel.NormalizeAccountType(user.GetAccountType())
	if !ok {
		accountType = sharemodel.AccountTypeUser
	}
	if sharemodel.AccountKindForType(accountType) == sharemodel.AccountKindAgent {
		if err := rejectSuspendedAgent(ctx, svcCtx, user.GetUserId()); err != nil {
			return nil, err
		}
	}
	rawToken, claims, err := svcCtx.Tokens.IssueForAccount(
		user.GetUserId(), user.GetPublicUserId(), user.GetEmail(),
		string(sharemodel.AccountKindForType(accountType)), device, loginIP)
	if err != nil {
		return nil, err
	}
	ttl := claims.ExpiresAt.Sub(claims.IssuedAt)
	if err := svcCtx.Sessions.SetActive(ctx, claims.UserID, claims.Device, claims.JTI, ttl); err != nil {
		return nil, err
	}
	publicUserID := claims.PublicUserID
	if publicUserID == "" {
		publicUserID = user.GetPublicUserId()
	}
	if publicUserID == "" {
		publicUserID = claims.UserID
	}
	return &auth.AuthResponse{
		UserId:              publicUserID,
		PublicUserId:        publicUserID,
		Email:               user.GetEmail(),
		DisplayName:         user.GetDisplayName(),
		Name:                user.GetName(),
		Gender:              user.GetGender(),
		BirthDate:           user.GetBirthDate(),
		Region:              user.GetRegion(),
		AccountType:         user.GetAccountType(),
		AvatarMediaId:       user.GetAvatarMediaId(),
		PublicAvatarMediaId: user.GetPublicAvatarMediaId(),
		AvatarUrl:           user.GetAvatarUrl(),
		Token:               rawToken,
		ExpiresAt:           formatTime(claims.ExpiresAt),
	}, nil
}

func toValidateTokenResponse(claims token.Claims) *auth.ValidateTokenResponse {
	publicUserID := claims.PublicUserID
	if publicUserID == "" {
		publicUserID = claims.UserID
	}
	return &auth.ValidateTokenResponse{
		Valid:        true,
		UserId:       publicUserID,
		PublicUserId: publicUserID,
		ExpiresAt:    formatTime(claims.ExpiresAt),
	}
}
