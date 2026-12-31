package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/admin/rpc/internal/svc"
	"github.com/wujunhui99/agents_im_protocol/admin/v1"
	msgpb "github.com/wujunhui99/agents_im_protocol/msg/v1"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type GetDashboardLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewGetDashboardLogic(ctx context.Context, svcCtx *svc.ServiceContext) *GetDashboardLogic {
	return &GetDashboardLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

// GetDashboard 汇总跨域总量 + 最近会话状态。
func (l *GetDashboardLogic) GetDashboard(in *admin.DashboardRequest) (*admin.DashboardResponse, error) {
	// 看板用户指标只统计 human；Agent 归属于 human，不计入用户数。
	accountStats, err := l.svcCtx.UserStats.GetAccountStats(l.ctx, &userpb.GetAccountStatsRequest{Days: 30})
	if err != nil {
		return nil, rpcerror.ToStatus(rpcerror.FromStatus(err))
	}
	users := accountStats.GetHumanTotal()
	// 消息/会话总量经属主 msg-rpc（#618，脱 internal/repository AdminMessageRepository）。
	statsResp, err := l.svcCtx.MsgRPC.AdminGetMessageStats(l.ctx, &msgpb.AdminGetMessageStatsRequest{})
	if err != nil {
		return nil, rpcerror.ToStatus(rpcerror.FromStatus(err))
	}
	conversations := statsResp.GetConversationCount()
	messages := statsResp.GetMessageCount()
	limit := normalizeAdminLimit(int(in.GetLimit()), 10, 100)
	recentResp, err := l.svcCtx.MsgRPC.AdminListRecentConversations(l.ctx, &msgpb.AdminListRecentConversationsRequest{Limit: int32(limit)})
	if err != nil {
		return nil, rpcerror.ToStatus(rpcerror.FromStatus(err))
	}
	dailyNewHumanUsers := make([]*admin.DailyNewHumanUsers, 0, len(accountStats.GetDailyNewHumans()))
	for _, day := range accountStats.GetDailyNewHumans() {
		dailyNewHumanUsers = append(dailyNewHumanUsers, &admin.DailyNewHumanUsers{
			Date:  day.GetDate(),
			Count: day.GetCount(),
		})
	}
	return &admin.DashboardResponse{
		Totals: &admin.AdminDashboardTotals{
			Users:         users,
			Conversations: conversations,
			Messages:      messages,
		},
		DailyNewHumanUsers:  dailyNewHumanUsers,
		RecentConversations: adminConversationsPB(recentResp.GetStates()),
	}, nil
}
