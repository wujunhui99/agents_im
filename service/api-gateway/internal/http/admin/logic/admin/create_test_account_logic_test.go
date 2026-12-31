package admin

import (
	"context"
	"errors"
	"testing"

	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/types"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"

	"google.golang.org/grpc"
)

// --- fakes ---

type fakeUserRPC struct {
	createReq  *userpb.CreateTestAccountRequest
	createResp *userpb.CreateTestAccountResponse
	createErr  error
}

func (f *fakeUserRPC) CreateTestAccount(_ context.Context, in *userpb.CreateTestAccountRequest, _ ...grpc.CallOption) (*userpb.CreateTestAccountResponse, error) {
	f.createReq = in
	return f.createResp, f.createErr
}

func (f *fakeUserRPC) CreateUser(context.Context, *userpb.CreateUserRequest, ...grpc.CallOption) (*userpb.UserResponse, error) {
	panic("fakeUserRPC.CreateUser: unused")
}

func (f *fakeUserRPC) GetUserByEmail(context.Context, *userpb.GetUserByEmailRequest, ...grpc.CallOption) (*userpb.UserResponse, error) {
	panic("fakeUserRPC.GetUserByEmail: unused")
}

func (f *fakeUserRPC) ExistsByEmail(context.Context, *userpb.ExistsByEmailRequest, ...grpc.CallOption) (*userpb.ExistsByEmailResponse, error) {
	panic("fakeUserRPC.ExistsByEmail: unused")
}

func (f *fakeUserRPC) GetUserByID(context.Context, *userpb.GetUserByIDRequest, ...grpc.CallOption) (*userpb.UserResponse, error) {
	panic("fakeUserRPC.GetUserByID: unused")
}

func (f *fakeUserRPC) GetUsersByIDs(context.Context, *userpb.GetUsersByIDsRequest, ...grpc.CallOption) (*userpb.GetUsersByIDsResponse, error) {
	panic("fakeUserRPC.GetUsersByIDs: unused")
}

func (f *fakeUserRPC) SearchAccounts(context.Context, *userpb.SearchAccountsRequest, ...grpc.CallOption) (*userpb.SearchAccountsResponse, error) {
	panic("fakeUserRPC.SearchAccounts: unused")
}

func (f *fakeUserRPC) CountAccounts(context.Context, *userpb.CountAccountsRequest, ...grpc.CallOption) (*userpb.CountAccountsResponse, error) {
	panic("fakeUserRPC.CountAccounts: unused")
}

func (f *fakeUserRPC) UpdateUserProfile(context.Context, *userpb.UpdateUserProfileRequest, ...grpc.CallOption) (*userpb.UserResponse, error) {
	panic("fakeUserRPC.UpdateUserProfile: unused")
}

func (f *fakeUserRPC) UpdateUserAvatar(context.Context, *userpb.UpdateUserAvatarRequest, ...grpc.CallOption) (*userpb.UserResponse, error) {
	panic("fakeUserRPC.UpdateUserAvatar: unused")
}

func testUserEntity() *userpb.UserEntity {
	return &userpb.UserEntity{
		UserId:              "acct-9",
		PublicUserId:        "hum_AAAAAAAAAAAAAAAAAAAAAA",
		Email:               "tester@test.local",
		DisplayName:         "测试账户",
		Name:                "测试账户",
		AccountType:         "test",
		PublicAvatarMediaId: "med_BBBBBBBBBBBBBBBBBBBBBB",
	}
}

// --- tests ---

func TestCreateTestAccountOrchestratesUserRPCWithoutPassword(t *testing.T) {
	userRPC := &fakeUserRPC{createResp: &userpb.CreateTestAccountResponse{User: testUserEntity()}}
	logic := NewCreateTestAccountLogic(context.Background(), &svc.ServiceContext{UserRPC: userRPC})

	resp, err := logic.CreateTestAccount(&types.AdminTestAccountCreateReq{Email: "tester@test.local"})
	if err != nil {
		t.Fatalf("CreateTestAccount: %v", err)
	}
	if userRPC.createReq.GetEmail() != "tester@test.local" {
		t.Fatalf("user-rpc email = %q", userRPC.createReq.GetEmail())
	}
	if resp.Data.User.UserID != "hum_AAAAAAAAAAAAAAAAAAAAAA" || resp.Data.User.AccountID != "hum_AAAAAAAAAAAAAAAAAAAAAA" {
		t.Fatalf("response user id = %q, want public id", resp.Data.User.UserID)
	}
	if resp.Data.User.AvatarMediaID != "med_BBBBBBBBBBBBBBBBBBBBBB" {
		t.Fatalf("response avatar media id = %q, want public media id", resp.Data.User.AvatarMediaID)
	}
	if resp.Data.User.AccountType != "test" {
		t.Fatalf("account_type = %q, want test", resp.Data.User.AccountType)
	}
	if resp.Data.AlreadyExisted {
		t.Fatal("alreadyExisted should be false for a new account")
	}
}

func TestCreateTestAccountReportsExisting(t *testing.T) {
	userRPC := &fakeUserRPC{createResp: &userpb.CreateTestAccountResponse{User: testUserEntity(), AlreadyExists: true}}
	logic := NewCreateTestAccountLogic(context.Background(), &svc.ServiceContext{UserRPC: userRPC})

	resp, err := logic.CreateTestAccount(&types.AdminTestAccountCreateReq{Email: "tester@test.local"})
	if err != nil {
		t.Fatalf("CreateTestAccount: %v", err)
	}
	if !resp.Data.AlreadyExisted {
		t.Fatal("alreadyExisted should surface user-rpc already_exists")
	}
}

func TestCreateTestAccountPropagatesRPCErrors(t *testing.T) {
	logic := NewCreateTestAccountLogic(context.Background(), &svc.ServiceContext{
		UserRPC: &fakeUserRPC{createErr: errors.New("user rpc down")},
	})
	if _, err := logic.CreateTestAccount(&types.AdminTestAccountCreateReq{Email: "tester@test.local"}); err == nil {
		t.Fatal("user-rpc error should propagate")
	}
	if _, err := logic.CreateTestAccount(&types.AdminTestAccountCreateReq{Email: "   "}); err == nil {
		t.Fatal("blank email without display name should be rejected")
	}
}

func TestCreateTestAccountNormalizesBareNameToTestEmail(t *testing.T) {
	userRPC := &fakeUserRPC{createResp: &userpb.CreateTestAccountResponse{User: testUserEntity()}}
	logic := NewCreateTestAccountLogic(context.Background(), &svc.ServiceContext{UserRPC: userRPC})

	if _, err := logic.CreateTestAccount(&types.AdminTestAccountCreateReq{Email: "SmokeB3A1"}); err != nil {
		t.Fatalf("CreateTestAccount: %v", err)
	}
	if got := userRPC.createReq.GetEmail(); got != "smokeb3a1@test.local" {
		t.Fatalf("bare name mapped to %q, want smokeb3a1@test.local", got)
	}
}

func TestCreateTestAccountSynthesizesEmailFromDisplayName(t *testing.T) {
	userRPC := &fakeUserRPC{createResp: &userpb.CreateTestAccountResponse{User: testUserEntity()}}
	logic := NewCreateTestAccountLogic(context.Background(), &svc.ServiceContext{UserRPC: userRPC})

	if _, err := logic.CreateTestAccount(&types.AdminTestAccountCreateReq{DisplayName: "Tester"}); err != nil {
		t.Fatalf("CreateTestAccount: %v", err)
	}
	if got := userRPC.createReq.GetEmail(); got != "" {
		t.Fatalf("user-rpc should receive empty email and synthesize from display name, got %q", got)
	}
	if got := userRPC.createReq.GetDisplayName(); got != "Tester" {
		t.Fatalf("display name = %q", got)
	}
}
