// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.1

package user

import (
	"context"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/user/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/user/types"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type ExistsAccountLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewExistsAccountLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ExistsAccountLogic {
	return &ExistsAccountLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ExistsAccountLogic) ExistsAccount(req *types.ExistsReq) (resp *types.ExistsResp, err error) {
	if strings.TrimSpace(req.Identifier) != "" {
		return nil, apperror.InvalidArgument("identifier is no longer supported; use email")
	}
	email := strings.TrimSpace(req.Email)
	if email == "" {
		return nil, apperror.InvalidArgument("email is required")
	}
	result, err := l.svcCtx.UserRPC.ExistsByEmail(l.ctx, &userpb.ExistsByEmailRequest{
		Email: email,
	})
	if err != nil {
		return nil, apiError(err)
	}
	return &types.ExistsResp{
		Code:    string(apperror.CodeOK),
		Message: "ok",
		Data: types.ExistsData{
			Email: result.GetEmail(),
			// Deprecated alias：值恒等于 email。
			Identifier: result.GetEmail(),
			Exists:     result.GetExists(),
		},
	}, nil
}
