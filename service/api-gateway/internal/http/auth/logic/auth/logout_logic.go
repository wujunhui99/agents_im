package auth

import (
	"context"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/svc"
	"github.com/zeromicro/go-zero/core/logx"
)

type LogoutLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewLogoutLogic(ctx context.Context, svcCtx *svc.ServiceContext) *LogoutLogic {
	return &LogoutLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

// Logout revokes the active session for rawToken. Missing or already-stale
// tokens are a successful no-op so logout is idempotent.
func (l *LogoutLogic) Logout(rawToken string) error {
	rawToken = strings.TrimSpace(rawToken)
	if rawToken == "" {
		return nil
	}
	if l.svcCtx.SessionManager == nil {
		return apperror.ServiceUnavailable("shared session is not configured")
	}
	if err := l.svcCtx.SessionManager.Logout(l.ctx, rawToken); err != nil {
		return apiError(err)
	}
	return nil
}
