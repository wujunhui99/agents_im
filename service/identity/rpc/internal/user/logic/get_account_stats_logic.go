package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/user/svc"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

const (
	defaultAccountStatsDays = 30
	maxAccountStatsDays     = 90
)

type GetAccountStatsLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewGetAccountStatsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *GetAccountStatsLogic {
	return &GetAccountStatsLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

// GetAccountStats 返回管理后台 dashboard 的 human 账号总量与按 Asia/Shanghai
// 自然日聚合的每日新增（不含账号类型为 agent 的账号）。
func (l *GetAccountStatsLogic) GetAccountStats(in *userpb.GetAccountStatsRequest) (*userpb.GetAccountStatsResponse, error) {
	days := normalizeAccountStatsDays(int(in.GetDays()))
	total, err := l.svcCtx.Accounts.CountHumanAccounts(l.ctx)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	daily, err := l.svcCtx.Accounts.ListDailyNewHumanAccounts(l.ctx, days)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	out := make([]*userpb.DailyNewHumanAccounts, 0, len(daily))
	for _, row := range daily {
		out = append(out, &userpb.DailyNewHumanAccounts{Date: row.Date, Count: row.AccountCount})
	}
	return &userpb.GetAccountStatsResponse{HumanTotal: total, DailyNewHumans: out}, nil
}

func normalizeAccountStatsDays(days int) int {
	if days <= 0 {
		return defaultAccountStatsDays
	}
	if days > maxAccountStatsDays {
		return maxAccountStatsDays
	}
	return days
}
