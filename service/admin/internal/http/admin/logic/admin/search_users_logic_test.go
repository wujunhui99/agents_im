package admin

import (
	"context"
	"testing"

	"github.com/wujunhui99/agents_im/service/admin/adminclient"
	"github.com/wujunhui99/agents_im/service/admin/internal/http/admin/svc"
	"github.com/wujunhui99/agents_im/service/admin/internal/http/admin/types"
	adminpb "github.com/wujunhui99/agents_im_protocol/admin/v1"
	"google.golang.org/grpc"
)

type fakeSearchAdminRPC struct {
	adminclient.Admin
	lastSearch *adminpb.UserSearchRequest
	searchResp *adminpb.UserSearchResponse
}

func (f *fakeSearchAdminRPC) SearchUsers(_ context.Context, in *adminpb.UserSearchRequest, _ ...grpc.CallOption) (*adminpb.UserSearchResponse, error) {
	f.lastSearch = in
	if f.searchResp != nil {
		return f.searchResp, nil
	}
	return &adminpb.UserSearchResponse{}, nil
}

func TestSearchUsersForwardsAccountTypeToAdminRPC(t *testing.T) {
	rpc := &fakeSearchAdminRPC{searchResp: &adminpb.UserSearchResponse{Users: []*adminpb.AdminUser{
		{UserId: "u1", PublicUserId: "hum_AAAAAAAAAAAAAAAAAAAAAA", Email: "u1@example.test", AccountType: "user"},
	}}}
	logic := NewSearchUsersLogic(context.Background(), &svc.ServiceContext{AdminRPC: rpc})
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
