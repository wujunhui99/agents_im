package auth

import (
	"context"
	"strings"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	sharemodel "github.com/wujunhui99/agents_im/pkg/model"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/types"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	"github.com/zeromicro/go-zero/core/logx"
)

type SessionLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewSessionLogic(ctx context.Context, svcCtx *svc.ServiceContext) *SessionLogic {
	return &SessionLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

// Session resolves the shared browser session cookie into the same AuthResponse
// shape /auth/login returns, so both SPAs can bootstrap from the SSO cookie.
func (l *SessionLogic) Session(rawToken string) (*types.AuthResp, error) {
	rawToken = strings.TrimSpace(rawToken)
	if rawToken == "" {
		return nil, apperror.Unauthenticated("no shared session")
	}
	if l.svcCtx.SessionManager == nil || l.svcCtx.UserProfiles == nil {
		return nil, apperror.ServiceUnavailable("shared session is not configured")
	}
	claims, err := l.svcCtx.SessionManager.Authenticate(l.ctx, rawToken)
	if err != nil {
		return nil, apiError(err)
	}
	if claims.Kind() != string(sharemodel.AccountKindHuman) {
		return nil, apperror.Unauthenticated("human session required")
	}
	userResp, err := l.svcCtx.UserProfiles.GetUserByID(l.ctx, &userclient.GetUserByIDRequest{UserId: claims.UserID})
	if err != nil {
		return nil, apiError(err)
	}
	user := userResp.GetUser()
	if user == nil {
		return nil, apperror.Internal("session profile is empty")
	}
	publicUserID := strings.TrimSpace(user.GetPublicUserId())
	if publicUserID == "" {
		publicUserID = strings.TrimSpace(claims.PublicUserID)
	}
	if publicUserID == "" {
		publicUserID = strings.TrimSpace(user.GetUserId())
	}
	expiresAt := claims.ExpiresAt.UTC().Format(time.RFC3339)
	return &types.AuthResp{
		Code:    string(apperror.CodeOK),
		Message: "ok",
		Data: types.AuthData{
			UserID:        publicUserID,
			Identifier:    user.GetEmail(),
			Email:         user.GetEmail(),
			DisplayName:   user.GetDisplayName(),
			Name:          user.GetName(),
			Gender:        user.GetGender(),
			BirthDate:     user.GetBirthDate(),
			Region:        user.GetRegion(),
			AccountType:   user.GetAccountType(),
			AvatarMediaID: publicOrInternal(user.GetPublicAvatarMediaId(), user.GetAvatarMediaId()),
			AvatarURL:     user.GetAvatarUrl(),
			Token:         rawToken,
			ExpiresAt:     expiresAt,
		},
	}, nil
}
