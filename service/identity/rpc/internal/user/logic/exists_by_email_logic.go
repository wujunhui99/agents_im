package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/user/svc"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type ExistsByEmailLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewExistsByEmailLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ExistsByEmailLogic {
	return &ExistsByEmailLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
		Logger: logx.WithContext(ctx),
	}
}

// ExistsByEmail 报告 email 是否已被账号占用（注册/加好友查重用）。
func (l *ExistsByEmailLogic) ExistsByEmail(in *userpb.ExistsByEmailRequest) (*userpb.ExistsByEmailResponse, error) {
	email, err := normalizeAccountEmail(in.GetEmail())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	exists, err := l.svcCtx.Accounts.ExistsByEmail(l.ctx, email)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	return &userpb.ExistsByEmailResponse{
		Email:  email,
		Exists: exists,
	}, nil
}
