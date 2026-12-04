package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/user/svc"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type ExistsAccountByEmailLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewExistsAccountByEmailLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ExistsAccountByEmailLogic {
	return &ExistsAccountByEmailLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
		Logger: logx.WithContext(ctx),
	}
}

// ExistsAccountByEmail 报告同一逻辑类型（human/agent）内 email 是否已存在。
func (l *ExistsAccountByEmailLogic) ExistsAccountByEmail(in *userpb.ExistsAccountByEmailRequest) (*userpb.ExistsAccountByEmailResponse, error) {
	email, err := normalizeAccountEmail(in.GetEmail())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	kind, ok := parseAccountKind(in.GetAccountType())
	if !ok {
		return nil, rpcerror.ToStatus(apperror.InvalidArgument("account_type is required and must be human or agent"))
	}
	exists, err := l.svcCtx.Accounts.ExistsByEmailAndKind(l.ctx, email, kind)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	return &userpb.ExistsAccountByEmailResponse{
		Email:       email,
		Exists:      exists,
		AccountType: string(kind),
	}, nil
}
