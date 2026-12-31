package logic

import (
	"context"
	"testing"

	"github.com/wujunhui99/agents_im/service/admin/rpc/internal/svc"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	"github.com/wujunhui99/agents_im/service/msg/rpc/msgclient"
	adminpb "github.com/wujunhui99/agents_im_protocol/admin/v1"
	"google.golang.org/grpc"
)

type dashboardUserStatsStub struct {
	userclient.AccountStats
	resp *userclient.GetAccountStatsResponse
	days int32
}

func (s *dashboardUserStatsStub) GetAccountStats(_ context.Context, in *userclient.GetAccountStatsRequest, _ ...grpc.CallOption) (*userclient.GetAccountStatsResponse, error) {
	s.days = in.GetDays()
	return s.resp, nil
}

type dashboardMsgStub struct {
	msgclient.Msg
	stats  *msgclient.AdminGetMessageStatsResponse
	recent *msgclient.AdminListRecentConversationsResponse
	limit  int32
}

func (s *dashboardMsgStub) AdminGetMessageStats(context.Context, *msgclient.AdminGetMessageStatsRequest, ...grpc.CallOption) (*msgclient.AdminGetMessageStatsResponse, error) {
	return s.stats, nil
}

func (s *dashboardMsgStub) AdminListRecentConversations(_ context.Context, in *msgclient.AdminListRecentConversationsRequest, _ ...grpc.CallOption) (*msgclient.AdminListRecentConversationsResponse, error) {
	s.limit = in.GetLimit()
	return s.recent, nil
}

func TestGetDashboardReturnsHumanTotalsAndDailySeries(t *testing.T) {
	stats := &dashboardUserStatsStub{resp: &userclient.GetAccountStatsResponse{
		HumanTotal: 7,
		DailyNewHumans: []*userclient.DailyNewHumanAccounts{
			{Date: "2026-12-30", Count: 0},
			{Date: "2026-12-31", Count: 2},
			{Date: "2027-01-01", Count: 1},
		},
	}}
	msg := &dashboardMsgStub{
		stats:  &msgclient.AdminGetMessageStatsResponse{ConversationCount: 3, MessageCount: 4},
		recent: &msgclient.AdminListRecentConversationsResponse{},
	}
	svcCtx := &svc.ServiceContext{UserStats: stats, MsgRPC: msg}

	resp, err := NewGetDashboardLogic(context.Background(), svcCtx).GetDashboard(&adminpb.DashboardRequest{Limit: 5})
	if err != nil {
		t.Fatalf("GetDashboard: %v", err)
	}
	if stats.days != 30 {
		t.Fatalf("account stats days = %d, want 30", stats.days)
	}
	if msg.limit != 5 {
		t.Fatalf("recent conversations limit = %d, want 5", msg.limit)
	}
	if resp.GetTotals().GetUsers() != 7 || resp.GetTotals().GetConversations() != 3 || resp.GetTotals().GetMessages() != 4 {
		t.Fatalf("totals = %+v", resp.GetTotals())
	}
	daily := resp.GetDailyNewHumanUsers()
	if len(daily) != 3 {
		t.Fatalf("daily rows = %d, want 3", len(daily))
	}
	if daily[1].GetDate() != "2026-12-31" || daily[1].GetCount() != 2 || daily[2].GetDate() != "2027-01-01" || daily[2].GetCount() != 1 {
		t.Fatalf("daily = %+v", daily)
	}
}
