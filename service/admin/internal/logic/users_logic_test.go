package logic

import (
	"context"
	"testing"

	"github.com/wujunhui99/agents_im/service/admin/internal/svc"
	"github.com/wujunhui99/agents_im/service/auth/userclient"
	adminpb "github.com/wujunhui99/agents_im_protocol/admin/v1"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"
	"google.golang.org/grpc"
)

type fakeSearchUserRPC struct {
	userclient.User
	lastSearch *userpb.SearchAccountsRequest
	searchResp *userpb.SearchAccountsResponse
}

func (f *fakeSearchUserRPC) SearchAccounts(_ context.Context, in *userpb.SearchAccountsRequest, _ ...grpc.CallOption) (*userpb.SearchAccountsResponse, error) {
	f.lastSearch = in
	if f.searchResp != nil {
		return f.searchResp, nil
	}
	return &userpb.SearchAccountsResponse{}, nil
}

func TestSearchUsersForwardsAccountTypeFilter(t *testing.T) {
	userRPC := &fakeSearchUserRPC{searchResp: &userpb.SearchAccountsResponse{Users: []*userpb.UserEntity{
		{UserId: "u1", PublicUserId: "hum_AAAAAAAAAAAAAAAAAAAAAA", Email: "u1@example.test", AccountType: "user"},
	}}}
	logic := NewSearchUsersLogic(context.Background(), &svc.ServiceContext{UserRPC: userRPC})
	resp, err := logic.SearchUsers(&adminpb.UserSearchRequest{Query: "  alice  ", AccountType: "  user  ", Limit: 10})
	if err != nil {
		t.Fatalf("SearchUsers: %v", err)
	}
	if userRPC.lastSearch.GetQuery() != "alice" {
		t.Fatalf("user-rpc query = %q, want alice", userRPC.lastSearch.GetQuery())
	}
	if userRPC.lastSearch.GetAccountType() != "user" {
		t.Fatalf("user-rpc account_type = %q, want user", userRPC.lastSearch.GetAccountType())
	}
	if userRPC.lastSearch.GetLimit() != 10 {
		t.Fatalf("user-rpc limit = %d, want 10", userRPC.lastSearch.GetLimit())
	}
	if len(resp.GetUsers()) != 1 || resp.GetUsers()[0].GetAccountType() != "user" || resp.GetUsers()[0].GetUserId() != "hum_AAAAAAAAAAAAAAAAAAAAAA" {
		t.Fatalf("SearchUsers response = %+v", resp.GetUsers())
	}
}
