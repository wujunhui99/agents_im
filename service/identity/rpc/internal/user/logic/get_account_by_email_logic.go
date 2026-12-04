package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	sharemodel "github.com/wujunhui99/agents_im/pkg/model"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/user/svc"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type GetAccountByEmailLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewGetAccountByEmailLogic(ctx context.Context, svcCtx *svc.ServiceContext) *GetAccountByEmailLogic {
	return &GetAccountByEmailLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
		Logger: logx.WithContext(ctx),
	}
}

// GetAccountByEmail 按 (email, account_type) 取账号资料。account_type 必填，
// 因为同一邮箱可以同时存在 1 个人类 + 1 个 Agent。
func (l *GetAccountByEmailLogic) GetAccountByEmail(in *userpb.GetAccountByEmailRequest) (*userpb.UserResponse, error) {
	email, err := normalizeAccountEmail(in.GetEmail())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	kind, ok := parseAccountKind(in.GetAccountType())
	if !ok {
		return nil, rpcerror.ToStatus(apperror.InvalidArgument("account_type is required and must be human or agent"))
	}
	ap, err := l.svcCtx.Accounts.FindAccountProfileByEmailAndKind(l.ctx, email, kind)
	if err != nil {
		return nil, rpcerror.ToStatus(mapReadError(err))
	}
	return toUserResponse(ap), nil
}

// parseAccountKind 解析新 API 的逻辑账号类型；空值返回 ok=false（必填）。
func parseAccountKind(value string) (sharemodel.AccountKind, bool) {
	return sharemodel.NormalizeAccountKind(value)
}
