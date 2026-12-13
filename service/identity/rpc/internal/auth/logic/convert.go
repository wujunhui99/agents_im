package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/auth/token"
	"github.com/wujunhui99/agents_im/pkg/middleware"
	sharemodel "github.com/wujunhui99/agents_im/pkg/model"
	"github.com/wujunhui99/agents_im/pkg/useragent"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/svc"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	auth "github.com/wujunhui99/agents_im_protocol/auth/v1"

	"google.golang.org/grpc/metadata"
)

// issueToken signs a JWT, records an independent login session and assembles the
// AuthResponse from the user domain profile.
//
// A new login never revokes another session: every successful login gets its own
// jti record, so the same account can stay signed in on multiple browsers and
// devices. Session metadata (device label/IP/UA) is display-only and never
// contains the token itself.
func issueToken(ctx context.Context, svcCtx *svc.ServiceContext, user *userclient.UserEntity, device string, loginIP string) (*auth.AuthResponse, error) {
	accountType, ok := sharemodel.NormalizeAccountType(user.GetAccountType())
	if !ok {
		accountType = sharemodel.AccountTypeUser
	}
	rawToken, claims, err := svcCtx.Tokens.IssueForAccount(
		user.GetUserId(), user.GetPublicUserId(), user.GetEmail(),
		string(sharemodel.AccountKindForType(accountType)), device, loginIP)
	if err != nil {
		return nil, err
	}
	ttl := claims.ExpiresAt.Sub(claims.IssuedAt)
	userAgent := clientUserAgent(ctx)
	session := middleware.Session{
		UserID:     claims.UserID,
		JTI:        claims.JTI,
		Device:     claims.Device,
		DeviceName: useragent.Describe(userAgent),
		UserAgent:  userAgent,
		IP:         claims.LoginIP,
		CreatedAt:  claims.IssuedAt,
		LastSeenAt: claims.IssuedAt,
		ExpiresAt:  claims.ExpiresAt,
	}
	if err := svcCtx.Sessions.Create(ctx, session, ttl, svcCtx.Config.SessionMaxPerUser); err != nil {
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

// clientUserAgent reads the browser User-Agent forwarded by the API gateway as
// gRPC metadata. It is empty for service-to-service logins (agent credentials,
// tests), in which case the device label stays empty and the Web renders its own
// localized fallback.
func clientUserAgent(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return ""
	}
	values := md.Get(useragent.MetadataKey)
	if len(values) == 0 {
		return ""
	}
	return useragent.RawUserAgent(values[0])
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
