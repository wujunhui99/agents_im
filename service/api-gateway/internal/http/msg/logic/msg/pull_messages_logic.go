// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.1

package msg

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/msg/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/msg/types"

	"github.com/zeromicro/go-zero/core/logx"
)

type PullMessagesLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewPullMessagesLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PullMessagesLogic {
	return &PullMessagesLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *PullMessagesLogic) PullMessages(req *types.PullMessagesReq) (resp *types.PullMessagesResp, err error) {
	userID, err := ctxuser.UserID(l.ctx)
	if err != nil {
		return nil, err
	}
	return pullMessagesForUser(l.ctx, l.svcCtx, userID, req)
}
