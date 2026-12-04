package logic

import (
	"context"
	"errors"

	sharemodel "github.com/wujunhui99/agents_im/pkg/model"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/user/model"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/user/svc"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type GetUserByEmailLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewGetUserByEmailLogic(ctx context.Context, svcCtx *svc.ServiceContext) *GetUserByEmailLogic {
	return &GetUserByEmailLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
		Logger: logx.WithContext(ctx),
	}
}

// GetUserByEmail 是兼容旧客户端的 email 查询：优先返回人类账号；只有 Agent
// 没有人类时才回退到 Agent。同邮箱 human+agent 并存时返回人类（旧行为）。
// 新调用方必须使用 GetAccountByEmail 并显式传 account_type。
func (l *GetUserByEmailLogic) GetUserByEmail(in *userpb.GetUserByEmailRequest) (*userpb.UserResponse, error) {
	email, err := normalizeAccountEmail(in.GetEmail())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	ap, err := l.svcCtx.Accounts.FindAccountProfileByEmail(l.ctx, email)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			// 兼容 Agent-only 邮箱：旧 API 在 032 之前也能查到该账号。
			ap, err = l.svcCtx.Accounts.FindAccountProfileByEmailAndKind(l.ctx, email, sharemodel.AccountKindAgent)
		}
		if err != nil {
			return nil, rpcerror.ToStatus(mapReadError(err))
		}
	}
	return toUserResponse(ap), nil
}
