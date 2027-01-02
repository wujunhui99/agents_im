package admin

import (
	"context"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/service/admin/adminclient"
	"github.com/wujunhui99/agents_im/service/admin/internal/http/admin/svc"
	"github.com/wujunhui99/agents_im/service/admin/internal/http/admin/types"
	"github.com/wujunhui99/agents_im/service/admin/internal/signupmetrics"
	adminpb "github.com/wujunhui99/agents_im_protocol/admin/v1"
	"google.golang.org/grpc"
)

type fakeSearchAdminRPC struct {
	adminclient.Admin
	lastSearch *adminpb.UserSearchRequest
	searchResp *adminpb.UserSearchResponse
	detailResp *adminpb.UserDetailResponse
	dashResp   *adminpb.DashboardResponse
}

func (f *fakeSearchAdminRPC) SearchUsers(_ context.Context, in *adminpb.UserSearchRequest, _ ...grpc.CallOption) (*adminpb.UserSearchResponse, error) {
	f.lastSearch = in
	if f.searchResp != nil {
		return f.searchResp, nil
	}
	return &adminpb.UserSearchResponse{}, nil
}

func (f *fakeSearchAdminRPC) GetUserDetail(_ context.Context, in *adminpb.UserDetailRequest, _ ...grpc.CallOption) (*adminpb.UserDetailResponse, error) {
	if f.detailResp != nil {
		return f.detailResp, nil
	}
	return &adminpb.UserDetailResponse{User: &adminpb.AdminUser{PublicUserId: in.GetAccountId(), AccountType: "user"}}, nil
}

func (f *fakeSearchAdminRPC) GetDashboard(_ context.Context, _ *adminpb.DashboardRequest, _ ...grpc.CallOption) (*adminpb.DashboardResponse, error) {
	if f.dashResp != nil {
		return f.dashResp, nil
	}
	return &adminpb.DashboardResponse{Totals: &adminpb.AdminDashboardTotals{}}, nil
}

type fakeSignupMetrics struct {
	attrs        map[string]signupmetrics.Attribution
	funnel       []signupmetrics.ChannelFunnel
	lastSince    time.Time
	lastUntil    time.Time
	attrRequests [][]string
}

func (f *fakeSignupMetrics) Attributions(_ context.Context, refs []string) (map[string]signupmetrics.Attribution, error) {
	f.attrRequests = append(f.attrRequests, refs)
	return f.attrs, nil
}

func (f *fakeSignupMetrics) ActivationFunnel(_ context.Context, since, until time.Time) ([]signupmetrics.ChannelFunnel, error) {
	f.lastSince = since
	f.lastUntil = until
	return f.funnel, nil
}

func TestSearchUsersForwardsAccountTypeToAdminRPC(t *testing.T) {
	rpc := &fakeSearchAdminRPC{searchResp: &adminpb.UserSearchResponse{Users: []*adminpb.AdminUser{
		{UserId: "u1", PublicUserId: "hum_AAAAAAAAAAAAAAAAAAAAAA", Email: "u1@example.test", AccountType: "user"},
	}}}
	logic := NewSearchUsersLogic(context.Background(), &svc.ServiceContext{
		AdminRPC:      rpc,
		SignupMetrics: &fakeSignupMetrics{},
	})
	resp, err := logic.SearchUsers(&types.AdminUserSearchReq{Query: "alice", AccountType: "user", Limit: 20})
	if err != nil {
		t.Fatalf("SearchUsers: %v", err)
	}
	if rpc.lastSearch.GetAccountType() != "user" {
		t.Fatalf("admin-rpc account_type = %q, want user", rpc.lastSearch.GetAccountType())
	}
	if rpc.lastSearch.GetQuery() != "alice" || rpc.lastSearch.GetLimit() != 20 {
		t.Fatalf("admin-rpc request = %+v", rpc.lastSearch)
	}
	if len(resp.Data.Users) != 1 || resp.Data.Users[0].AccountType != "user" {
		t.Fatalf("SearchUsers response = %+v", resp.Data.Users)
	}
}

func TestSearchUsersAttachesFirstTouchAttribution(t *testing.T) {
	publicID := "hum_AAAAAAAAAAAAAAAAAAAAAA"
	internalID := "1000000000000000001"
	metrics := &fakeSignupMetrics{attrs: map[string]signupmetrics.Attribution{
		publicID: {
			SignupOrigin: "mail.agtim.io",
			UTMSource:    "youtube",
			UTMMedium:    "launch",
			UTMCampaign:  "first-users-2027-01",
			Internal:     true,
		},
	}}
	rpc := &fakeSearchAdminRPC{searchResp: &adminpb.UserSearchResponse{Users: []*adminpb.AdminUser{
		{UserId: internalID, PublicUserId: publicID, AccountId: publicID, Email: "u1@example.test", AccountType: "user"},
	}}}
	logic := NewSearchUsersLogic(context.Background(), &svc.ServiceContext{AdminRPC: rpc, SignupMetrics: metrics})
	resp, err := logic.SearchUsers(&types.AdminUserSearchReq{Limit: 20})
	if err != nil {
		t.Fatalf("SearchUsers: %v", err)
	}
	user := resp.Data.Users[0]
	if user.SignupOrigin != "mail.agtim.io" || user.UTMSource != "youtube" || user.UTMCampaign != "first-users-2027-01" || !user.Internal {
		t.Fatalf("attribution not attached: %+v", user)
	}
}

func TestGetUserDetailAttachesAttribution(t *testing.T) {
	publicID := "hum_BBBBBBBBBBBBBBBBBBBBBB"
	metrics := &fakeSignupMetrics{attrs: map[string]signupmetrics.Attribution{
		publicID: {SignupOrigin: "agtim.io", UTMSource: "hackernews", UTMMedium: "launch"},
	}}
	rpc := &fakeSearchAdminRPC{detailResp: &adminpb.UserDetailResponse{User: &adminpb.AdminUser{
		PublicUserId: publicID, AccountId: publicID, AccountType: "user",
	}}}
	logic := NewGetUserLogic(context.Background(), &svc.ServiceContext{AdminRPC: rpc, SignupMetrics: metrics})
	resp, err := logic.GetUser(&types.AdminUserReq{AccountID: publicID})
	if err != nil {
		t.Fatalf("GetUser: %v", err)
	}
	if resp.Data.User.SignupOrigin != "agtim.io" || resp.Data.User.UTMSource != "hackernews" {
		t.Fatalf("detail attribution = %+v", resp.Data.User)
	}
}

func TestDashboardIncludesActivationFunnelWithWindow(t *testing.T) {
	metrics := &fakeSignupMetrics{funnel: []signupmetrics.ChannelFunnel{
		{SignupOrigin: "agtim.io", UTMSource: "producthunt", UTMMedium: "launch", UTMCampaign: "first-users-2027-01",
			Signups: 10, OwnsAgent: 6, FirstMessage: 5, MailboxClaimed: 4, FirstInboundEmail: 3, Activated: 5},
		{Signups: 2, OwnsAgent: 1, FirstMessage: 1, Activated: 1},
	}}
	rpc := &fakeSearchAdminRPC{}
	logic := NewDashboardLogic(context.Background(), &svc.ServiceContext{AdminRPC: rpc, SignupMetrics: metrics})
	resp, err := logic.Dashboard(&types.AdminDashboardReq{Days: 7})
	if err != nil {
		t.Fatalf("Dashboard: %v", err)
	}
	funnel := resp.Data.ActivationFunnel
	if funnel.WindowDays != 7 {
		t.Fatalf("windowDays = %d, want 7", funnel.WindowDays)
	}
	if got := metrics.lastUntil.Sub(metrics.lastSince); got != 7*24*time.Hour {
		t.Fatalf("funnel window = %v, want 7 days", got)
	}
	want := map[string]int64{"signup": 12, "owns_agent": 7, "first_message": 6, "mailbox_claimed": 4, "first_inbound_email": 3, "activated": 6}
	if len(funnel.Stages) != len(want) {
		t.Fatalf("stages = %+v", funnel.Stages)
	}
	for _, stage := range funnel.Stages {
		if stage.Count != want[stage.Key] {
			t.Errorf("stage %s = %d, want %d", stage.Key, stage.Count, want[stage.Key])
		}
	}
	if len(funnel.Channels) != 2 || funnel.Channels[0].UTMSource != "producthunt" {
		t.Fatalf("channels = %+v", funnel.Channels)
	}
}

func TestDashboardDefaultsFunnelWindowTo30Days(t *testing.T) {
	metrics := &fakeSignupMetrics{}
	logic := NewDashboardLogic(context.Background(), &svc.ServiceContext{AdminRPC: &fakeSearchAdminRPC{}, SignupMetrics: metrics})
	resp, err := logic.Dashboard(&types.AdminDashboardReq{})
	if err != nil {
		t.Fatalf("Dashboard: %v", err)
	}
	if resp.Data.ActivationFunnel.WindowDays != 30 {
		t.Fatalf("windowDays = %d, want 30", resp.Data.ActivationFunnel.WindowDays)
	}
	if got := metrics.lastUntil.Sub(metrics.lastSince); got != 30*24*time.Hour {
		t.Fatalf("funnel window = %v, want 30 days", got)
	}
}

func TestDashboardFailsVisiblyWithoutSignupMetricsStore(t *testing.T) {
	logic := NewDashboardLogic(context.Background(), &svc.ServiceContext{AdminRPC: &fakeSearchAdminRPC{}})
	if _, err := logic.Dashboard(&types.AdminDashboardReq{}); err == nil {
		t.Fatal("Dashboard must fail when the signup metrics store is not configured")
	}
}
