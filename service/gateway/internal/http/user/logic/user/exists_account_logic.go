// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.1

package user

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/gateway/internal/http/user/svc"
	"github.com/wujunhui99/agents_im/service/gateway/internal/http/user/types"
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
	result, err := l.svcCtx.UserRPC.ExistsByIdentifier(l.ctx, &userpb.ExistsByIdentifierRequest{
		Identifier: req.Identifier,
	})
	if err != nil {
		return nil, apiError(err)
	}
	return &types.ExistsResp{
		Code:    string(apperror.CodeOK),
		Message: "ok",
		Data: types.ExistsData{
			Identifier: result.GetIdentifier(),
			Exists:     result.GetExists(),
		},
	}, nil
}
